package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// MCP over Streamable HTTP. The SDK's stateless handler does the protocol:
// every revision from 2024-11-05 (initialize handshake) to 2026-07-28
// (no handshake; server/discover and per-request metadata), JSON responses
// instead of event streams, 202 for notifications, 405 for GET and DELETE,
// no sessions. This wrapper adds what the SDK leaves to the application:
// which browser origins may call, API keys, per-caller rate limits charged per
// tool call, a time limit per call, and a cap on calls running at once.

// HTTPGate authenticates HTTP clients and admits their tool calls, so the
// endpoint can share API keys, rate limits, and quotas with the REST API.
type HTTPGate interface {
	// Authenticate rejects a request with a missing (when required) or
	// unknown API key. It is checked for every POST.
	Authenticate(r *http.Request) error
	// AdmitCall charges one tool call against the caller's limits. The
	// returned headers (rate-limit status) are sent with the response; an
	// error is shown to the agent as a failed tool call.
	AdmitCall(r *http.Request) (http.Header, error)
}

// HTTPOptions configures the Streamable HTTP endpoint.
type HTTPOptions struct {
	// AllowedOrigins lists browser origins ("https://example.com") that may
	// call the endpoint. Requests without an Origin header (MCP clients that
	// are not browsers) are always accepted; "*" accepts every origin. The MCP
	// spec requires this check to stop DNS-rebinding attacks.
	AllowedOrigins []string
	// Gate authenticates requests and admits tool calls; nil admits all.
	Gate HTTPGate
	// CallTimeout bounds one tool call (default DefaultHTTPCallTimeout).
	CallTimeout time.Duration
	// MaxConcurrentCalls bounds tool calls running at once across all
	// clients (default 8). Further calls wait until CallTimeout.
	MaxConcurrentCalls int
	// MaxBodyBytes bounds a request body (default 1 MiB).
	MaxBodyBytes int64
}

// DefaultHTTPCallTimeout bounds one tool call over HTTP.
const DefaultHTTPCallTimeout = 25 * time.Second

type httpHandler struct {
	inner       http.Handler
	gate        HTTPGate
	origins     map[string]bool
	anyOrigin   bool
	callTimeout time.Duration
	sem         chan struct{}
}

// NewHTTPHandler returns the http.Handler for the MCP endpoint.
func NewHTTPHandler(srv *Server, opts HTTPOptions) http.Handler {
	h := &httpHandler{
		gate:        opts.Gate,
		origins:     make(map[string]bool),
		callTimeout: opts.CallTimeout,
	}
	for _, o := range opts.AllowedOrigins {
		if o = NormalizeOrigin(o); o == "*" {
			h.anyOrigin = true
		} else if o != "" {
			h.origins[o] = true
		}
	}
	if h.callTimeout <= 0 {
		h.callTimeout = DefaultHTTPCallTimeout
	}
	concurrent := opts.MaxConcurrentCalls
	if concurrent <= 0 {
		concurrent = 8
	}
	h.sem = make(chan struct{}, concurrent)
	maxBody := opts.MaxBodyBytes
	if maxBody <= 0 {
		maxBody = 1 << 20
	}

	server := srv.SDK()
	h.inner = sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return server }, &sdk.StreamableHTTPOptions{
		Stateless:           true,
		JSONResponse:        true,
		MaxRequestBodyBytes: maxBody,
		// A 2026-07-28 call stops when its HTTP request goes away; for older
		// revisions the call timeout below bounds it.
		PropagateRequestCancellation: true,
		// The SDK's own DNS-rebinding guard rejects requests that arrive over
		// a loopback connection with a non-localhost Host header. Reverse
		// proxies (Render, nginx) deliver every request that way, so it would
		// refuse all of them. The Origin allowlist in ServeHTTP is the guard
		// instead: a rebinding attack runs in a browser, and browsers send
		// Origin on every POST.
		DisableLocalhostProtection: true,
	})
	return h
}

// NormalizeOrigin lower-cases an origin and drops a trailing slash, the form
// browsers send in the Origin header.
func NormalizeOrigin(origin string) string {
	return strings.TrimRight(strings.ToLower(strings.TrimSpace(origin)), "/")
}

func (h *httpHandler) originAllowed(origin string) bool {
	if origin == "" || h.anyOrigin {
		return true
	}
	return h.origins[NormalizeOrigin(origin)]
}

func (h *httpHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !h.originAllowed(r.Header.Get("Origin")) {
		writeRPCError(w, http.StatusForbidden, -32600, "Origin not allowed for this MCP endpoint")
		return
	}
	if r.Method == http.MethodPost && h.gate != nil {
		if err := h.gate.Authenticate(r); err != nil {
			w.Header().Set("WWW-Authenticate", `Bearer realm="plewtus"`)
			writeRPCError(w, http.StatusUnauthorized, -32600, "Unauthorized: "+err.Error())
			return
		}
	}

	c := &caller{r: r, gate: h.gate, timeout: h.callTimeout, sem: h.sem, header: http.Header{}}
	ctx := context.WithValue(r.Context(), callerKey{}, c)
	h.inner.ServeHTTP(&headerWriter{ResponseWriter: w, c: c}, r.WithContext(ctx))
}

// caller carries an HTTP request's identity and the endpoint's limits to the
// tool handler (the SDK passes request context values through).
type caller struct {
	r       *http.Request
	gate    HTTPGate
	timeout time.Duration
	sem     chan struct{}

	mu     sync.Mutex
	header http.Header // rate-limit headers to send with the response
}

type callerKey struct{}

func callerFrom(ctx context.Context) *caller {
	c, _ := ctx.Value(callerKey{}).(*caller)
	return c
}

// admit charges one tool call and bounds it in time and concurrency. It
// returns the context to run the call with, a release function, and a failed
// tool result when the call must not run.
func (c *caller) admit(ctx context.Context) (context.Context, func(), *sdk.CallToolResult) {
	noop := func() {}
	if c.gate != nil {
		hdr, err := c.gate.AdmitCall(c.r)
		c.mu.Lock()
		for k, v := range hdr {
			c.header[k] = v
		}
		c.mu.Unlock()
		if err != nil {
			return ctx, noop, toolError("Error: %s", err.Error())
		}
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	select {
	case c.sem <- struct{}{}:
		return ctx, func() { <-c.sem; cancel() }, nil
	case <-ctx.Done():
		cancel()
		return ctx, noop, toolError("Error: the server is busy; retry shortly")
	}
}

// headerWriter adds the caller's rate-limit headers to the response just
// before the SDK writes it (after the tool call has run).
type headerWriter struct {
	http.ResponseWriter
	c     *caller
	ready bool
}

func (w *headerWriter) addHeaders() {
	if w.ready {
		return
	}
	w.ready = true
	w.c.mu.Lock()
	defer w.c.mu.Unlock()
	for k, v := range w.c.header {
		w.ResponseWriter.Header()[k] = v
	}
}

func (w *headerWriter) WriteHeader(code int) {
	w.addHeaders()
	w.ResponseWriter.WriteHeader(code)
}

func (w *headerWriter) Write(b []byte) (int, error) {
	w.addHeaders()
	return w.ResponseWriter.Write(b)
}

func (w *headerWriter) Flush() {
	w.addHeaders()
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *headerWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// writeRPCError answers with a JSON-RPC error object (id null), the form the
// spec suggests for requests rejected before they are processed.
func writeRPCError(w http.ResponseWriter, status, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"jsonrpc": "2.0",
		"id":      nil,
		"error":   map[string]any{"code": code, "message": msg},
	})
}
