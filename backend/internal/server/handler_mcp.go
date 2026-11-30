package server

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"plewtus/internal/mcp"
	"plewtus/internal/usage"
)

// WithMCP serves the MCP tools over Streamable HTTP at /mcp, so MCP clients
// (Claude Code, Cursor, Claude connectors) can use this instance by URL.
//
// The endpoint shares API keys with /search but has its own usage counters:
// anonymous and free-tier callers get PLEWTUS_MCP_FREE_* limits, pro keys the
// pro tier's. Only tool calls are charged; the handshake and tool listing are
// free. Its auth requirement is PLEWTUS_MCP_AUTH_REQUIRED (which defaults to
// PLEWTUS_AUTH_REQUIRED).
func (s *Server) WithMCP(m *mcp.Server) *Server {
	gate := &mcpGate{usage: usage.NewManager(usage.Options{
		AuthRequired: s.cfg.MCPAuthRequired,
		Tiers: map[string]usage.Tier{
			"free": {Name: "free", RateLimitPerMin: s.cfg.MCPFreeRateLimit, DailyQuota: s.cfg.MCPFreeDailyQuota},
			"pro":  {Name: "pro", RateLimitPerMin: s.cfg.ProTierRateLimit, DailyQuota: s.cfg.ProTierDailyQuota},
		},
		APIKeys:        s.cfg.APIKeys,
		TrustedProxies: s.cfg.TrustedProxies,
	})}
	// A tool call must finish before the server's write timeout cuts the
	// response off.
	callTimeout := writeTimeout(s.cfg) - 5*time.Second
	s.mux.Handle("/mcp", mcp.NewHTTPHandler(m, mcp.HTTPOptions{
		AllowedOrigins: s.cfg.MCPAllowedOrigins,
		Gate:           gate,
		CallTimeout:    callTimeout,
	}))
	s.mcpEnabled = true
	return s
}

// mcpGate applies API keys, rate limits, and daily quotas to /mcp.
type mcpGate struct {
	usage *usage.Manager
}

func (g *mcpGate) Authenticate(r *http.Request) error {
	return g.usage.Authenticate(r)
}

func (g *mcpGate) AdmitCall(r *http.Request) (http.Header, error) {
	res, err := g.usage.Check(r)
	h := http.Header{}
	if res != nil {
		h.Set("X-RateLimit-Limit", strconv.Itoa(res.RateLimitLimit))
		h.Set("X-RateLimit-Remaining", strconv.Itoa(res.RateLimitRemaining))
		h.Set("X-RateLimit-Reset", strconv.Itoa(res.RateLimitResetSec))
		if res.QuotaLimit > 0 {
			h.Set("X-Quota-Limit", strconv.Itoa(res.QuotaLimit))
			h.Set("X-Quota-Remaining", strconv.Itoa(res.QuotaRemaining))
			h.Set("X-Quota-Reset", strconv.Itoa(res.QuotaResetSec))
		}
		if err != nil && res.RetryAfterSec > 0 {
			h.Set("Retry-After", strconv.Itoa(res.RetryAfterSec))
		}
	}
	if err == nil {
		return h, nil
	}
	if errors.Is(err, usage.ErrRateLimitExceeded) || errors.Is(err, usage.ErrQuotaExceeded) {
		return h, fmt.Errorf("%v. This endpoint limits tool calls per client; wait and retry, or use an API key", err)
	}
	return h, err
}
