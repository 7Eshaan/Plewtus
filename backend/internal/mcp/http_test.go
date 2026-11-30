package mcp

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func newHTTPTest(t *testing.T, opts HTTPOptions) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(NewHTTPHandler(NewServer(&mockSearcher{}, mockExtractor{}, nil), opts))
	t.Cleanup(ts.Close)
	return ts
}

func connectHTTP(t *testing.T, url, version string) *sdk.ClientSession {
	t.Helper()
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil).Connect(context.Background(),
		&sdk.StreamableClientTransport{Endpoint: url, DisableStandaloneSSE: true, MaxRetries: -1},
		&sdk.ClientSessionOptions{ProtocolVersion: version})
	if err != nil {
		t.Fatalf("connect at %s: %v", version, err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

// rawPost sends one JSON-RPC message the way a handshake-era client does.
func rawPost(t *testing.T, url, body string, headers map[string]string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

const legacyCall = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search","arguments":{"query":"go"}}}`

// Every protocol revision, the stateless 2026-07-28 one and the four
// handshake-era ones, connects, lists the tools, and calls one.
func TestHTTP_EveryProtocolVersionWorks(t *testing.T) {
	ts := newHTTPTest(t, HTTPOptions{})
	for _, version := range sdk.SupportedProtocolVersions() {
		t.Run(version, func(t *testing.T) {
			cs := connectHTTP(t, ts.URL, version)
			tools, err := cs.ListTools(context.Background(), nil)
			if err != nil || len(tools.Tools) != 2 {
				t.Fatalf("list tools: %v (%d tools)", err, len(tools.Tools))
			}
			text, isErr := call(t, cs, "search", map[string]any{"query": "go"})
			if isErr || !strings.Contains(text, "https://go.dev") {
				t.Fatalf("search (error=%v): %s", isErr, text)
			}
		})
	}
	if versions := sdk.SupportedProtocolVersions(); versions[0] != "2026-07-28" {
		t.Errorf("expected the SDK to support 2026-07-28 first, got %v", versions)
	}
}

func TestHTTP_StatelessJSONEndpoint(t *testing.T) {
	ts := newHTTPTest(t, HTTPOptions{})

	resp := rawPost(t, ts.URL, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`, nil)
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		t.Fatalf("initialize: status %d, content type %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	if resp.Header.Get("Mcp-Session-Id") != "" {
		t.Error("a stateless endpoint must not assign a session")
	}
	if resp := rawPost(t, ts.URL, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, nil); resp.StatusCode != http.StatusAccepted {
		t.Errorf("notification: status %d", resp.StatusCode)
	}
	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		req, _ := http.NewRequest(method, ts.URL, nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("%s: status %d", method, resp.StatusCode)
		}
	}
	// An unknown version is refused (the SDK answers with the versions it supports).
	if resp := rawPost(t, ts.URL, legacyCall, map[string]string{"Mcp-Protocol-Version": "1999-01-01"}); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("unknown protocol version: status %d", resp.StatusCode)
	}
}

func TestHTTP_Origins(t *testing.T) {
	ts := newHTTPTest(t, HTTPOptions{AllowedOrigins: []string{"https://Allowed.example/"}})
	cases := map[string]int{"": http.StatusOK, "https://allowed.example": http.StatusOK, "https://evil.example": http.StatusForbidden}
	for origin, want := range cases {
		headers := map[string]string{}
		if origin != "" {
			headers["Origin"] = origin
		}
		if resp := rawPost(t, ts.URL, legacyCall, headers); resp.StatusCode != want {
			t.Errorf("origin %q: status %d, want %d", origin, resp.StatusCode, want)
		}
	}
}

type stubGate struct {
	mu                sync.Mutex
	authErr, admitErr error
	admitted          int
}

func (g *stubGate) Authenticate(*http.Request) error { return g.authErr }

func (g *stubGate) AdmitCall(*http.Request) (http.Header, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.admitted++
	h := http.Header{}
	h.Set("X-RateLimit-Remaining", "0")
	return h, g.admitErr
}

func TestHTTP_GateChargesOnlyToolCalls(t *testing.T) {
	for _, version := range []string{"2026-07-28", "2025-11-25"} {
		t.Run(version, func(t *testing.T) {
			gate := &stubGate{}
			ts := newHTTPTest(t, HTTPOptions{Gate: gate})
			cs := connectHTTP(t, ts.URL, version)
			if _, err := cs.ListTools(context.Background(), nil); err != nil {
				t.Fatal(err)
			}
			if gate.admitted != 0 {
				t.Fatalf("connecting and listing tools must not be charged (charged %d)", gate.admitted)
			}
			gate.admitErr = errors.New("rate limit exceeded")
			text, isErr := call(t, cs, "search", map[string]any{"query": "go"})
			if gate.admitted != 1 || !isErr || !strings.Contains(text, "rate limit exceeded") {
				t.Fatalf("a refused call should be a failed tool result, got (error=%v) %s", isErr, text)
			}
		})
	}
}

func TestHTTP_RateLimitHeadersAndAuth(t *testing.T) {
	gate := &stubGate{}
	ts := newHTTPTest(t, HTTPOptions{Gate: gate})
	if resp := rawPost(t, ts.URL, legacyCall, nil); resp.Header.Get("X-RateLimit-Remaining") != "0" {
		t.Errorf("rate-limit headers should reach the response, got %v", resp.Header)
	}

	gate.authErr = errors.New("invalid or unrecognized API key")
	resp := rawPost(t, ts.URL, legacyCall, nil)
	if resp.StatusCode != http.StatusUnauthorized || resp.Header.Get("WWW-Authenticate") == "" {
		t.Fatalf("bad key: status %d", resp.StatusCode)
	}
}

func TestHTTP_BodyLimit(t *testing.T) {
	ts := newHTTPTest(t, HTTPOptions{MaxBodyBytes: 64})
	if resp := rawPost(t, ts.URL, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search","arguments":{"query":"`+strings.Repeat("x", 200)+`"}}}`, nil); resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized body: status %d", resp.StatusCode)
	}
}

// Behind a reverse proxy (Render, nginx) requests reach the app over a
// loopback connection while keeping the public Host header. The endpoint
// must serve them; DNS-rebinding protection comes from the Origin check.
func TestHTTP_ServesPublicHostBehindLocalProxy(t *testing.T) {
	ts := newHTTPTest(t, HTTPOptions{})
	for _, origin := range []string{"", "https://evil.example"} {
		req, _ := http.NewRequest(http.MethodPost, ts.URL, strings.NewReader(legacyCall))
		req.Host = "plewtus.onrender.com"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		want := http.StatusOK
		if origin != "" {
			want = http.StatusForbidden // a browser page on another site
		}
		if resp.StatusCode != want {
			t.Errorf("Host plewtus.onrender.com via loopback, Origin %q: status %d, want %d", origin, resp.StatusCode, want)
		}
	}
}
