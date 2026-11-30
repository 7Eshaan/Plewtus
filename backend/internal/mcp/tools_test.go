package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"plewtus/internal/model"
)

type mockSearcher struct {
	mu      sync.Mutex
	lastReq *model.SearchRequest
}

func (m *mockSearcher) Search(ctx context.Context, req *model.SearchRequest) (*model.SearchResponse, error) {
	m.mu.Lock()
	m.lastReq = req
	m.mu.Unlock()
	resp := model.NewSearchResponse(req.Query)
	resp.Results = []model.SearchResult{{ID: "res_1", Title: "Go Programming", URL: "https://go.dev", Rank: 1, Score: 0.016393}}
	resp.Metadata.TotalResults = 1
	return resp, nil
}

type panickingSearcher struct{}

func (panickingSearcher) Search(context.Context, *model.SearchRequest) (*model.SearchResponse, error) {
	panic("boom")
}

type mockExtractor struct{}

func (mockExtractor) Extract(ctx context.Context, u string, opts *model.ExtractOptions) (*model.ExtractedContent, error) {
	if strings.Contains(u, "127.0.0.1") {
		return nil, errors.New("url validation failed: access to restricted IP address")
	}
	return &model.ExtractedContent{Markdown: "# Extracted Header\nContent text.", ExtractedAt: "2026-11-03T10:00:00Z"}, nil
}

func (mockExtractor) ExtractBatch(ctx context.Context, results []model.SearchResult, opts *model.ExtractOptions) []model.SearchResult {
	return results
}

// connect starts srv in memory and returns a connected SDK client session.
func connect(t *testing.T, srv *Server) *sdk.ClientSession {
	t.Helper()
	ctx := context.Background()
	clientT, serverT := sdk.NewInMemoryTransports()
	ss, err := srv.SDK().Connect(ctx, serverT, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, clientT, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { cs.Close(); ss.Close() })
	return cs
}

func toolsByName(tools []*sdk.Tool) map[string]*sdk.Tool {
	m := make(map[string]*sdk.Tool, len(tools))
	for _, tool := range tools {
		m[tool.Name] = tool
	}
	return m
}

func call(t *testing.T, cs *sdk.ClientSession, name string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if len(res.Content) == 0 {
		t.Fatalf("%s: empty result", name)
	}
	return res.Content[0].(*sdk.TextContent).Text, res.IsError
}

func TestTools_ListedWithSchemasAndHints(t *testing.T) {
	cs := connect(t, NewServer(&mockSearcher{}, mockExtractor{}, nil).WithProviderNames([]string{"bing", "yahoo"}))
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	tools := toolsByName(res.Tools)
	if len(res.Tools) != 2 || tools["search"] == nil || tools["extract"] == nil {
		t.Fatalf("expected the search and extract tools, got %d tools", len(res.Tools))
	}
	for _, tool := range res.Tools {
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint || tool.Title == "" {
			t.Errorf("%s: missing title or read-only hint", tool.Name)
		}
	}
	schema, _ := json.Marshal(tools["search"].InputSchema)
	if !strings.Contains(string(schema), `"enum":["bing","yahoo"]`) || !strings.Contains(string(schema), `"required":["query"]`) {
		t.Errorf("search schema: %s", schema)
	}
}

func TestTools_SearchPassesArgumentsAndFormats(t *testing.T) {
	searcher := &mockSearcher{}
	cs := connect(t, NewServer(searcher, mockExtractor{}, nil))

	text, isErr := call(t, cs, "search", map[string]any{"query": "go concurrency", "limit": 5, "freshness": "week"})
	if isErr || !strings.Contains(text, "1. Go Programming") || !strings.Contains(text, "https://go.dev") {
		t.Fatalf("text format (error=%v):\n%s", isErr, text)
	}
	if searcher.lastReq.Query != "go concurrency" || searcher.lastReq.Limit != 5 || searcher.lastReq.Freshness != "week" {
		t.Errorf("arguments not passed through: %+v", searcher.lastReq)
	}

	text, _ = call(t, cs, "search", map[string]any{"query": "go", "format": "json"})
	var parsed model.SearchResponse
	if err := json.Unmarshal([]byte(text), &parsed); err != nil || len(parsed.Results) != 1 {
		t.Fatalf("json format should be the API response: %v", err)
	}
}

func TestTools_InvalidArgumentsAreToolErrors(t *testing.T) {
	cs := connect(t, NewServer(&mockSearcher{}, mockExtractor{}, nil))
	for _, tc := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{"search", map[string]any{"query": "  "}, "query is required"},
		{"search", map[string]any{"query": "go", "format": "xml"}, "format must be"},
		{"search", map[string]any{"query": "go", "freshness": "decade"}, "freshness"},
		{"search", map[string]any{"query": 42}, "Invalid search arguments"},
		{"extract", map[string]any{"urls": []string{}}, "urls array is required"},
	} {
		text, isErr := call(t, cs, tc.tool, tc.args)
		if !isErr || !strings.Contains(text, tc.want) {
			t.Errorf("%s %v: want a tool error containing %q, got (error=%v) %s", tc.tool, tc.args, tc.want, isErr, text)
		}
	}
}

func TestTools_ExtractReportsPerURLErrors(t *testing.T) {
	cs := connect(t, NewServer(&mockSearcher{}, mockExtractor{}, nil))
	text, isErr := call(t, cs, "extract", map[string]any{"urls": []string{"https://ok.example", "http://127.0.0.1/"}})
	if isErr || !strings.Contains(text, "Extracted Header") || !strings.Contains(text, "restricted IP") {
		t.Fatalf("expected content and a per-URL error, not a failed call (error=%v):\n%s", isErr, text)
	}
	text, isErr = call(t, cs, "extract", map[string]any{"urls": []string{"http://127.0.0.1/"}})
	if !isErr {
		t.Fatalf("all URLs failing should be a failed call:\n%s", text)
	}
}

func TestTools_ExtractURLCap(t *testing.T) {
	cs := connect(t, NewServer(&mockSearcher{}, mockExtractor{}, nil).WithMaxExtractURLs(2))
	text, isErr := call(t, cs, "extract", map[string]any{"urls": []string{"https://a.com", "https://b.com", "https://c.com"}})
	if !isErr || !strings.Contains(text, "at most 2") {
		t.Fatalf("expected the URL cap to apply, got (error=%v) %s", isErr, text)
	}
	res, _ := cs.ListTools(context.Background(), nil)
	schema, _ := json.Marshal(toolsByName(res.Tools)["extract"].InputSchema)
	if !strings.Contains(string(schema), `"maxItems":2`) {
		t.Errorf("extract schema should advertise the cap: %s", schema)
	}
}

func TestTools_PanicBecomesToolError(t *testing.T) {
	cs := connect(t, NewServer(panickingSearcher{}, mockExtractor{}, nil))
	text, isErr := call(t, cs, "search", map[string]any{"query": "go"})
	if !isErr || !strings.Contains(text, "internal error") {
		t.Fatalf("a panic should become a failed tool call, got (error=%v) %s", isErr, text)
	}
	// The server keeps working.
	if _, err := cs.ListTools(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
}

// The tool schemas advertise a 100-character minimum; smaller positive limits
// are raised to it, while zero still selects the default.
func TestRaiseToMinChars(t *testing.T) {
	cases := map[int]int{-5: -5, 0: 0, 1: minMaxChars, 99: minMaxChars, 100: 100, 4000: 4000}
	for in, want := range cases {
		if got := raiseToMinChars(in); got != want {
			t.Errorf("raiseToMinChars(%d) = %d, want %d", in, got, want)
		}
	}
}

// Serve speaks newline-delimited JSON-RPC (the stdio transport), answers a
// handshake-era client, and returns when the input ends.
func TestServe_StdioStreams(t *testing.T) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	srv := NewServer(&mockSearcher{}, mockExtractor{}, nil)
	done := make(chan error, 1)
	go func() { done <- srv.Serve(context.Background(), inR, outW) }()

	dec := json.NewDecoder(outR)
	send := func(line string) {
		if _, err := io.WriteString(inW, line+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	read := func() map[string]any {
		var msg map[string]any
		if err := dec.Decode(&msg); err != nil {
			t.Fatal(err)
		}
		return msg
	}

	send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`)
	init := read()["result"].(map[string]any)
	if init["protocolVersion"] != "2025-11-25" || init["serverInfo"].(map[string]any)["name"] != "plewtus" {
		t.Fatalf("initialize: %+v", init)
	}
	send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	send(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"search","arguments":{"query":"go"}}}`)
	if text := read()["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string); !strings.Contains(text, "go.dev") {
		t.Fatalf("search over stdio: %s", text)
	}

	inW.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve should end cleanly when input ends: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return after the input ended")
	}
}

func TestServe_StopsOnContextCancel(t *testing.T) {
	inR, inW := io.Pipe()
	defer inW.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- NewServer(&mockSearcher{}, mockExtractor{}, nil).Serve(ctx, inR, nopWriteCloser{io.Discard})
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not stop when its context was cancelled")
	}
}

type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }
