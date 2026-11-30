package server

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"plewtus/internal/config"
	"plewtus/internal/mcp"
)

func newMCPTestServer(cfg *config.Config) http.Handler {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	searcher := &mockSearcher{}
	return New(cfg, logger, searcher).WithMCP(mcp.NewServer(searcher, nil, logger)).Handler()
}

func mcpPost(h http.Handler, body, apiKey string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream") // required by MCP's HTTP transport
	req.RemoteAddr = "203.0.113.7:4000"
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

const mcpSearchCall = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search","arguments":{"query":"go"}}}`

func isToolError(t *testing.T, rec *httptest.ResponseRecorder) (bool, string) {
	t.Helper()
	var resp struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || len(resp.Result.Content) == 0 {
		t.Fatalf("not a tool result (status %d): %s", rec.Code, rec.Body.String())
	}
	return resp.Result.IsError, resp.Result.Content[0].Text
}

func TestMCPEndpoint_AnonymousCallsAreRateLimited(t *testing.T) {
	cfg := config.Load()
	cfg.MCPAuthRequired = false
	cfg.MCPFreeRateLimit = 2
	h := newMCPTestServer(cfg)

	for i := 0; i < 2; i++ {
		rec := mcpPost(h, mcpSearchCall, "")
		if failed, text := isToolError(t, rec); failed {
			t.Fatalf("call %d should be admitted: %s", i+1, text)
		}
		if rec.Header().Get("X-RateLimit-Limit") != "2" {
			t.Errorf("X-RateLimit-Limit = %q", rec.Header().Get("X-RateLimit-Limit"))
		}
	}
	rec := mcpPost(h, mcpSearchCall, "")
	if failed, text := isToolError(t, rec); !failed || !strings.Contains(text, "rate limit") {
		t.Fatalf("third call should be refused with a rate-limit message, got %q", text)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Error("a refused call should carry Retry-After")
	}

	// The handshake and tool listing are never charged.
	if rec := mcpPost(h, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`, ""); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), `"error"`) {
		t.Fatalf("tools/list after the limit: %d %s", rec.Code, rec.Body.String())
	}
}

func TestMCPEndpoint_AuthAndKeys(t *testing.T) {
	cfg := config.Load()
	cfg.MCPAuthRequired = true
	cfg.APIKeys = map[string]string{"test-pro-key": "pro"}
	h := newMCPTestServer(cfg)

	if rec := mcpPost(h, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing key: status %d", rec.Code)
	}
	if rec := mcpPost(h, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, "wrong"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unknown key: status %d", rec.Code)
	}
	rec := mcpPost(h, mcpSearchCall, "test-pro-key")
	if failed, text := isToolError(t, rec); failed {
		t.Fatalf("pro key should be admitted: %s", text)
	}
	if rec.Header().Get("X-RateLimit-Limit") != "60" {
		t.Errorf("pro key should get pro limits, X-RateLimit-Limit = %q", rec.Header().Get("X-RateLimit-Limit"))
	}
}

func TestMCPEndpoint_OnlyWhenEnabled(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := New(config.Load(), logger, &mockSearcher{}).Handler()
	if rec := mcpPost(h, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("/mcp without WithMCP: status %d", rec.Code)
	}
}
