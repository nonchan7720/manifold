package mcpsrv

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/nonchan7720/manifold/pkg/infrastructure/storage"
	"github.com/nonchan7720/manifold/pkg/internal/jmespath"
	"github.com/stretchr/testify/require"
)

// resultFilterMCPBackend は、outputSchema を広告し structuredContent を返す MCP バックエンド。
type resultFilterMCPBackend struct {
	mu   sync.Mutex
	args map[string]string
}

func (b *resultFilterMCPBackend) lastArgs(tool string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.args[tool]
}

const backendIssuesJSON = `{"total": 2, "items": [` +
	`{"id": 1, "title": "Fix login", "user": {"login": "alice"}}, ` +
	`{"id": 2, "title": "Add docs", "user": {"login": "bob"}}]}`

const backendAccountJSON = `{"id": 9007199254740993, "name": "alice"}`

func newResultFilterMCPBackend(t *testing.T) (*httptest.Server, *resultFilterMCPBackend) {
	t.Helper()
	b := &resultFilterMCPBackend{args: map[string]string{}}
	issues := func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		b.mu.Lock()
		b.args[req.Params.Name] = string(req.Params.Arguments)
		b.mu.Unlock()
		return &mcp.CallToolResult{
			Content:           []mcp.Content{&mcp.TextContent{Text: backendIssuesJSON}},
			StructuredContent: json.RawMessage(backendIssuesJSON),
		}, nil
	}
	// 結果が合わないと、検証するクライアントが拒否する形のスキーマ（required つき）。
	outputSchema := json.RawMessage(`{"type": "object", "required": ["total", "items"],
		"properties": {
			"total": {"type": "integer"},
			"items": {"type": "array", "items": {"$ref": "#/$defs/Issue"}}},
		"$defs": {"Issue": {"type": "object", "required": ["id", "title"], "properties": {
			"id": {"type": "integer"}, "title": {"type": "string"},
			"user": {"type": "object", "properties": {"login": {"type": "string"}}}}}}}`)
	inputSchema := map[string]any{
		"type":       "object",
		"properties": map[string]any{"state": map[string]any{"type": "string"}},
	}

	srv := mcp.NewServer(&mcp.Implementation{Name: "backend", Version: "0.0.1"}, nil)
	srv.AddTool(&mcp.Tool{
		Name: "list_issues", InputSchema: inputSchema, OutputSchema: outputSchema,
	}, issues)
	srv.AddTool(&mcp.Tool{
		Name: "export_issues", InputSchema: inputSchema, OutputSchema: outputSchema,
	}, issues)
	srv.AddTool(&mcp.Tool{
		Name: "show_issues", InputSchema: inputSchema, OutputSchema: outputSchema,
		Meta: mcp.Meta{"ui": map[string]any{"resourceUri": testAppResourceURI}},
	}, issues)
	// 2^53 を超える整数の ID を、テキストと structuredContent の両方で返す。
	srv.AddTool(&mcp.Tool{Name: "get_account", InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{
				Content:           []mcp.Content{&mcp.TextContent{Text: backendAccountJSON}},
				StructuredContent: json.RawMessage(backendAccountJSON),
			}, nil
		})
	srv.AddTool(&mcp.Tool{Name: "ping", InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "pong"}}}, nil
		})
	httpSrv := httptest.NewServer(mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return srv },
		&mcp.StreamableHTTPOptions{Stateless: true},
	))
	t.Cleanup(httpSrv.Close)
	return httpSrv, b
}

// newResultFilterGateway は、backendURL を MCP バックエンドに持ち、結果の絞り込みを有効に
// したゲートウェイを、本番と同じ Stateless な Streamable HTTP で立てる。
func newResultFilterGateway(t *testing.T, backendURL string) *httptest.Server {
	t.Helper()
	servers := config.Servers{
		"backend": &config.Server{
			Name:      "backend",
			Transport: config.MCPTransportHTTP,
			URL:       backendURL,
			Tools: &config.ToolsConfig{ResultFilter: &config.ResultFilterConfig{
				Enabled: true,
				Exclude: []string{"export_*"},
				Features: config.ResultFilterFeatures{
					Conditions: []string{"list_*"},
				},
			}},
		},
	}
	u, err := url.Parse("https://example.com")
	require.NoError(t, err)
	s := NewMCPServer(servers, storage.NewContentManagementService(u, storage.NewNoopUploader()))
	require.NoError(t, s.Init(context.Background()))
	t.Cleanup(s.Close)
	srv, err := s.Server("backend")
	require.NoError(t, err)
	gateway := httptest.NewServer(mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return srv },
		&mcp.StreamableHTTPOptions{Stateless: true},
	))
	t.Cleanup(gateway.Close)
	return gateway
}

// connectResultFilterGateway は、newResultFilterGateway のゲートウェイに接続する。
func connectResultFilterGateway(
	t *testing.T, backendURL string, uiCapable bool,
) *mcp.ClientSession {
	t.Helper()
	gateway := newResultFilterGateway(t, backendURL)

	var opts *mcp.ClientOptions
	if uiCapable {
		caps := &mcp.ClientCapabilities{}
		caps.AddExtension(mcpAppsExtension, defaultMCPAppsExtensionSettings())
		opts = &mcp.ClientOptions{Capabilities: caps}
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "host", Version: "0.0.1"}, opts).Connect(
		context.Background(), &mcp.StreamableClientTransport{Endpoint: gateway.URL}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

// MCP バックエンドのツールでも、対象のツールは outputSchema を外し、結果のフィールドを
// 引数の説明で伝え、structuredContent は返し続ける。
func TestResultFilter_MCPBackend(t *testing.T) {
	t.Setenv("TEST", "true") // client.HTTPClient() が httptest (127.0.0.1) を許可するために必要
	backend, b := newResultFilterMCPBackend(t)
	cs := connectResultFilterGateway(t, backend.URL, false)

	const name = config.DefaultResultFilterArgument
	const fields = "items[]{id, title, user{login}}, total"
	tools := listedTools(t, cs)

	// 対象のツール: 式の引数に結果のフィールド一覧が載り、outputSchema は無い。
	list := tools["list_issues"]
	require.Equal(t, map[string]any{
		"type":        "string",
		"description": resultFilterDescription(jmespath.Features{Conditions: true}, fields),
	}, toolProperties(t, list)[name])
	require.Contains(t, toolProperties(t, list), "state")
	require.Nil(t, list.OutputSchema)

	// exclude したツール: 引数は無く、outputSchema はバックエンドのまま。
	export := tools["export_issues"]
	require.NotContains(t, toolProperties(t, export), name)
	exportSchema, ok := export.OutputSchema.(map[string]any)
	require.True(t, ok)
	require.Equal(t, []any{"total", "items"}, exportSchema["required"])

	// outputSchema を持たないツールにも引数は足すが、一覧は無い。
	require.Equal(t, map[string]any{
		"type": "string", "description": resultFilterDescription(jmespath.Features{}, ""),
	}, toolProperties(t, tools["ping"])[name])

	// 式を渡すと、バックエンドには式の引数を除いた引数が届き、式の結果だけが返る。
	res := callTool(t, cs, "list_issues", map[string]any{
		"state": "open", name: "items[?id > `1`].{id: id, author: user.login}",
	})
	require.False(t, res.IsError, "%+v", res.Content)
	require.Equal(t, []string{`[{"id":2,"author":"bob"}]`}, contentTexts(t, res))
	// 元のスキーマ（total と items が必須）には合わない形でも、structuredContent で返る。
	require.JSONEq(t, `{"result": [{"id": 2, "author": "bob"}]}`, structuredJSON(t, res))
	require.JSONEq(t, `{"state": "open"}`, b.lastArgs("list_issues"))

	res = callTool(t, cs, "list_issues", map[string]any{name: "{count: total}"})
	require.Equal(t, []string{`{"count":2}`}, contentTexts(t, res))
	require.JSONEq(t, `{"count": 2}`, structuredJSON(t, res))

	// 式が無ければ、全体がそのまま返る。
	res = callTool(t, cs, "list_issues", map[string]any{"state": "open"})
	require.JSONEq(t, backendIssuesJSON, contentTexts(t, res)[0])
	require.JSONEq(t, backendIssuesJSON, structuredJSON(t, res))

	// このツールで有効にしていない構文は、バックエンドを呼ぶ前に断る。
	res = callTool(t, cs, "ping", map[string]any{name: "items[?id > `1`]"})
	require.True(t, res.IsError)
	require.Contains(t, contentTexts(t, res)[0], "The tool was not called.")

	// 対象外のツールでは、同じ名前の引数もバックエンドへそのまま渡る。
	res = callTool(t, cs, "export_issues", map[string]any{name: "total"})
	require.JSONEq(t, backendIssuesJSON, structuredJSON(t, res))
	require.JSONEq(t, `{"_jmespath": "total"}`, b.lastArgs("export_issues"))
}

// rawToolsCall は、ゲートウェイへ tools/call を HTTP で直接送り、応答の本文をそのまま返す
// （SDK のクライアントは structuredContent の数値を float64 に復号するので、桁を確かめる
// には応答の本文を見る）。
func rawToolsCall(t *testing.T, endpoint, tool string, args map[string]any) string {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": tool, "arguments": args},
	})
	require.NoError(t, err)
	req, err := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		endpoint,
		bytes.NewReader(body),
	)
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", "2025-06-18")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return string(raw)
}

// MCP バックエンドの structuredContent は、ゲートウェイに届くまでに数値が float64 に丸め
// られる（SDK が any に復号する）。絞り込んだ結果は、桁を失っていないテキストから作り、
// 丸めた ID を別のテキストとして足さない。
func TestResultFilter_MCPBackend_LargeIntegers(t *testing.T) {
	t.Setenv("TEST", "true")
	backend, _ := newResultFilterMCPBackend(t)
	gateway := newResultFilterGateway(t, backend.URL)
	const name = config.DefaultResultFilterArgument

	for _, tt := range []struct {
		expression string
		text       string
		structured string
	}{
		{"id", `9007199254740993`, `"structuredContent":{"result":9007199254740993}`},
		{"{id: id}", `{\"id\":9007199254740993}`, `"structuredContent":{"id":9007199254740993}`},
	} {
		raw := rawToolsCall(t, gateway.URL, "get_account", map[string]any{name: tt.expression})
		require.Contains(t, raw, `"content":[{"type":"text","text":"`+tt.text+`"}]`, raw)
		require.Contains(t, raw, tt.structured, raw)
		require.NotContains(t, raw, "9007199254740992", raw)
	}
}

// MCP Apps の UI を持つツールは、UI を描画するホストには引数を足さない。それでも式の引数が
// 送られてくれば絞り込むので、outputSchema は外す。UI を描画しないホストには UI の指定が
// 届かないので、他のツールと同じく絞り込みを勧める。
func TestResultFilter_MCPBackend_UITool(t *testing.T) {
	t.Setenv("TEST", "true")
	backend, _ := newResultFilterMCPBackend(t)
	const name = config.DefaultResultFilterArgument

	t.Run("a host that renders the UI", func(t *testing.T) {
		cs := connectResultFilterGateway(t, backend.URL, true)
		show := listedTools(t, cs)["show_issues"]
		require.Contains(t, show.Meta, mcpAppsMetaKey)
		require.NotContains(t, toolProperties(t, show), name)
		require.Nil(t, show.OutputSchema)

		res := callTool(t, cs, "show_issues", map[string]any{name: "items[].title"})
		require.False(t, res.IsError, "%+v", res.Content)
		require.Equal(t, []string{`["Fix login","Add docs"]`}, contentTexts(t, res))
	})

	t.Run("a host that does not", func(t *testing.T) {
		cs := connectResultFilterGateway(t, backend.URL, false)
		show := listedTools(t, cs)["show_issues"]
		require.NotContains(t, show.Meta, mcpAppsMetaKey)
		require.Contains(t, toolProperties(t, show), name)
		require.Nil(t, show.OutputSchema)
	})
}
