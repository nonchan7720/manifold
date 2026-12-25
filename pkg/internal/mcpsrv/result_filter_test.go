package mcpsrv

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/nonchan7720/manifold/pkg/internal/jmespath"
	"github.com/stretchr/testify/require"
)

const issuesJSON = `{"total": 2, "items": [` +
	`{"id": 12345678901234567890, "title": "Fix login", "state": "open", "body": "long text"},` +
	`{"id": 2, "title": "Add docs", "state": "closed", "body": "more text"}]}`

// resultFilterBackend は、結果の絞り込みのテスト用のバックエンド。ツールごとに決まった
// 結果を返し、受け取った引数を覚える。
type resultFilterBackend struct {
	srv   *mcp.Server
	calls atomic.Int32

	mu   sync.Mutex
	args map[string]string
}

func (b *resultFilterBackend) lastArgs(tool string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.args[tool]
}

func (b *resultFilterBackend) add(tool *mcp.Tool, result func() *mcp.CallToolResult) {
	if tool.InputSchema == nil {
		tool.InputSchema = map[string]any{"type": "object"}
	}
	b.srv.AddTool(
		tool,
		func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			b.calls.Add(1)
			b.mu.Lock()
			b.args[req.Params.Name] = string(req.Params.Arguments)
			b.mu.Unlock()
			return result(), nil
		},
	)
}

func textResult(texts ...string) func() *mcp.CallToolResult {
	return func() *mcp.CallToolResult {
		res := &mcp.CallToolResult{}
		for _, text := range texts {
			res.Content = append(res.Content, &mcp.TextContent{Text: text})
		}
		return res
	}
}

func newResultFilterBackend(t *testing.T, cfg *config.ResultFilterConfig) *resultFilterBackend {
	t.Helper()
	b := &resultFilterBackend{
		srv:  mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil),
		args: map[string]string{},
	}
	b.add(&mcp.Tool{Name: "list_issues"}, textResult(issuesJSON))
	b.add(&mcp.Tool{Name: "structured"}, func() *mcp.CallToolResult {
		return &mcp.CallToolResult{
			Content:           []mcp.Content{&mcp.TextContent{Text: issuesJSON}},
			StructuredContent: json.RawMessage(issuesJSON),
		}
	})
	b.add(&mcp.Tool{Name: "structured_only"}, func() *mcp.CallToolResult {
		return &mcp.CallToolResult{StructuredContent: json.RawMessage(issuesJSON)}
	})
	// バックエンドの SDK を通った結果のように、テキストと structuredContent でキーの順序と
	// 数値の表記が違う。
	b.add(&mcp.Tool{Name: "reordered"}, func() *mcp.CallToolResult {
		return &mcp.CallToolResult{
			Content: []mcp.Content{
				&mcp.TextContent{Text: `{"b": {"y": 2, "x": 1.0}, "a": 1}`},
			},
			StructuredContent: map[string]any{"a": 1, "b": map[string]any{"x": 1, "y": 2}},
		}
	})
	b.add(&mcp.Tool{Name: "summary_and_structured"}, func() *mcp.CallToolResult {
		return &mcp.CallToolResult{
			Content:           []mcp.Content{&mcp.TextContent{Text: "2 issues found"}},
			StructuredContent: map[string]any{"total": 2},
		}
	})
	// テキストの JSON と structuredContent が別の内容。
	b.add(&mcp.Tool{Name: "different_documents"}, func() *mcp.CallToolResult {
		return &mcp.CallToolResult{
			Content:           []mcp.Content{&mcp.TextContent{Text: `{"summary": "ok"}`}},
			StructuredContent: json.RawMessage(`{"items": [1, 2]}`),
		}
	})
	// バックエンドの SDK を通った結果のように、structuredContent の数値だけが float64 に
	// 丸められている（テキストは 9007199254740993 のまま）。
	b.add(&mcp.Tool{Name: "rounded_structured"}, func() *mcp.CallToolResult {
		return &mcp.CallToolResult{
			Content: []mcp.Content{
				&mcp.TextContent{Text: `{"id": 9007199254740993, "name": "x"}`},
			},
			StructuredContent: map[string]any{"id": float64(9007199254740992), "name": "x"},
		}
	})
	b.add(&mcp.Tool{Name: "plain_text"}, textResult("just some text"))
	b.add(&mcp.Tool{Name: "per_item"}, textResult(
		`{"id": 1, "name": "a", "extra": true}`, "a note", `{"id": 2, "name": "b", "extra": false}`,
	))
	b.add(&mcp.Tool{Name: "mixed"}, func() *mcp.CallToolResult {
		return &mcp.CallToolResult{Content: []mcp.Content{
			&mcp.TextContent{Text: `[{"id": 1, "x": 1}, {"id": 2, "x": 2}]`},
			&mcp.ImageContent{Data: []byte("png"), MIMEType: "image/png"},
			&mcp.ResourceLink{URI: "https://example.com/file", Name: "file"},
		}}
	})
	b.add(&mcp.Tool{Name: "fails"}, func() *mcp.CallToolResult {
		res := &mcp.CallToolResult{}
		res.SetError(errBoom)
		return res
	})
	b.srv.AddReceivingMiddleware(
		newResultFilterMiddleware("test", cfg, true, createPairingCodeToolName),
	)
	return b
}

// allResultFilterFeatures は、全ツールで条件と位置の構文も使える設定。
func allResultFilterFeatures() *config.ResultFilterConfig {
	return &config.ResultFilterConfig{
		Enabled: true,
		Features: config.ResultFilterFeatures{
			Conditions: []string{"*"}, Indexing: []string{"*"},
		},
	}
}

func callTool(
	t *testing.T, cs *mcp.ClientSession, name string, args any,
) *mcp.CallToolResult {
	t.Helper()
	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	require.NoError(t, err)
	return res
}

func contentTexts(t *testing.T, res *mcp.CallToolResult) []string {
	t.Helper()
	var texts []string
	for _, c := range res.Content {
		if text, ok := c.(*mcp.TextContent); ok {
			texts = append(texts, text.Text)
		}
	}
	return texts
}

func structuredJSON(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	if res.StructuredContent == nil {
		return ""
	}
	raw, err := json.Marshal(res.StructuredContent)
	require.NoError(t, err)
	return string(raw)
}

func toolProperties(t *testing.T, tool *mcp.Tool) map[string]any {
	t.Helper()
	schema, ok := tool.InputSchema.(map[string]any)
	require.True(t, ok, tool.Name)
	props, _ := schema["properties"].(map[string]any)
	return props
}

func listedTools(t *testing.T, cs *mcp.ClientSession) map[string]*mcp.Tool {
	t.Helper()
	res, err := cs.ListTools(t.Context(), nil)
	require.NoError(t, err)
	tools := map[string]*mcp.Tool{}
	for _, tool := range res.Tools {
		tools[tool.Name] = tool
	}
	return tools
}

func TestResultFilterMiddleware_DisabledIsNoMiddleware(t *testing.T) {
	require.Nil(t, newResultFilterMiddleware("test", nil, true))
	require.Nil(t, newResultFilterMiddleware("test", &config.ResultFilterConfig{}, true))
	require.Nil(t, newResultFilterMiddleware("test", &config.ResultFilterConfig{
		Argument: "_q", Include: []string{"*"},
		Features: config.ResultFilterFeatures{Conditions: []string{"*"}},
	}, true))
}

func TestResultFilterDescription(t *testing.T) {
	const prefix = "Optional JMESPath expression. When set, the tool returns only the " +
		"expression's result instead of the full JSON, e.g. "
	tests := []struct {
		name     string
		features jmespath.Features
		want     string
	}{
		{"field selection only", jmespath.Features{},
			prefix + `"items[].{id: id, title: title}". Supported: field selection. ` +
				"Not supported: [?conditions], [index], slices, functions."},
		{"conditions", jmespath.Features{Conditions: true},
			prefix + `"items[?state=='open'].{id: id, title: title}". ` +
				"Supported: field selection, [?conditions]. " +
				"Not supported: [index], slices, functions."},
		{"indexing", jmespath.Features{Indexing: true},
			prefix + `"items[].{id: id, title: title}". ` +
				"Supported: field selection, [index] and [start:stop] slices. " +
				"Not supported: [?conditions], functions."},
		{"both", jmespath.Features{Conditions: true, Indexing: true},
			prefix + `"items[?state=='open'].{id: id, title: title}". ` +
				"Supported: field selection, [?conditions], [index] and [start:stop] slices. " +
				"Not supported: functions."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, resultFilterDescription(tt.features, ""))
			// 結果のフィールドが分かっていれば、最後に載せる。
			require.Equal(t, tt.want+" Result fields: items[]{id, title}, total.",
				resultFilterDescription(tt.features, "items[]{id, title}, total"))
			// 説明に載せた例は、その構文の設定で解釈できる。
			example := strings.Split(tt.want, `"`)[1]
			_, err := jmespath.Compile(example, tt.features)
			require.NoError(t, err)
		})
	}
}

func TestResultFilterMiddleware_ToolsList(t *testing.T) {
	srv := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
	handler := func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{}, nil
	}
	objectSchema := map[string]any{"type": "object"}
	outputSchema := map[string]any{
		"type":        "object",
		"description": "A page of issues",
		"properties":  map[string]any{"total": map[string]any{"type": "integer"}},
		"required":    []any{"total"},
	}
	srv.AddTool(&mcp.Tool{
		Name: "list_issues",
		InputSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{"state": map[string]any{"type": "string"}},
			"required":   []any{"state"},
		},
		OutputSchema: outputSchema,
	}, handler)
	srv.AddTool(&mcp.Tool{Name: "search_issues", InputSchema: objectSchema}, handler)
	srv.AddTool(&mcp.Tool{Name: "get_issue", InputSchema: objectSchema}, handler)
	srv.AddTool(&mcp.Tool{
		Name: "raw_schema", InputSchema: json.RawMessage(`{"type":"object","properties":{"a":{}}}`),
	}, handler)
	registered := func(fields string) map[string]any {
		return map[string]any{resultFieldsMetaKey: fields}
	}
	srv.AddTool(&mcp.Tool{
		Name: "delete_issue", InputSchema: objectSchema, OutputSchema: outputSchema,
		Meta: mcp.Meta{manifoldMetaKey: registered("id")},
	}, handler)
	srv.AddTool(&mcp.Tool{
		Name: "show_chart", InputSchema: objectSchema, OutputSchema: outputSchema,
		Meta: mcp.Meta{mcpAppsMetaKey: map[string]any{"resourceUri": "ui://chart"}},
	}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{
			Content:           []mcp.Content{&mcp.TextContent{Text: `{"total": 1}`}},
			StructuredContent: json.RawMessage(`{"total": 1}`),
		}, nil
	})
	// 結果のフィールドは、登録時に持たせた一覧か、outputSchema から分かる。
	srv.AddTool(&mcp.Tool{
		Name: "get_page", InputSchema: objectSchema,
		OutputSchema: json.RawMessage(`{"type": "object", "properties": {
			"total": {"type": "integer"},
			"items": {"type": "array", "items": {"$ref": "#/$defs/Issue"}}},
			"$defs": {"Issue": {"type": "object", "properties": {
				"id": {"type": "integer"}, "title": {"type": "string"},
				"x-author": {"type": "object", "properties": {"login": {"type": "string"}}}}}}}`),
	}, handler)
	srv.AddTool(&mcp.Tool{
		Name: "get_registered", InputSchema: objectSchema, OutputSchema: outputSchema,
		Meta: mcp.Meta{"keep": true, manifoldMetaKey: registered("id, name")},
	}, handler)
	srv.AddTool(&mcp.Tool{
		Name: "get_oversized", InputSchema: objectSchema,
		Meta: mcp.Meta{manifoldMetaKey: registered(strings.Repeat("x", maxResultFieldsBytes+1))},
	}, handler)
	srv.AddTool(&mcp.Tool{Name: createPairingCodeToolName, InputSchema: objectSchema}, handler)
	srv.AddReceivingMiddleware(newResultFilterMiddleware("test", &config.ResultFilterConfig{
		Enabled: true,
		Exclude: []string{"delete_*"},
		Features: config.ResultFilterFeatures{
			Conditions: []string{"list_*", "search_*"},
			Indexing:   []string{"list_*", "get_*", "delete_*"},
		},
	}, true, createPairingCodeToolName))
	cs := connectTestClient(t, t.Context(), srv)
	tools := listedTools(t, cs)

	// 対象のツールには式の引数が足され、元のプロパティと required は残る。説明は、その
	// ツールで有効な構文に合わせる。
	argumentWith := func(features jmespath.Features, fields string) map[string]any {
		return map[string]any{
			"type": "string", "description": resultFilterDescription(features, fields),
		}
	}
	argument := func(features jmespath.Features) map[string]any {
		return argumentWith(features, "")
	}
	const name = config.DefaultResultFilterArgument
	require.Equal(t, argumentWith(jmespath.Features{Conditions: true, Indexing: true}, "total"),
		toolProperties(t, tools["list_issues"])[name])
	require.Contains(t, toolProperties(t, tools["list_issues"]), "state")
	require.Equal(t, []any{"state"}, tools["list_issues"].InputSchema.(map[string]any)["required"])
	require.Equal(t, argument(jmespath.Features{Conditions: true}),
		toolProperties(t, tools["search_issues"])[name])
	require.Equal(t, argument(jmespath.Features{Indexing: true}),
		toolProperties(t, tools["get_issue"])[name])
	require.Equal(t, argument(jmespath.Features{}), toolProperties(t, tools["raw_schema"])[name])
	require.Contains(t, toolProperties(t, tools["raw_schema"]), "a")

	// 対象のツールの outputSchema は外す。式を渡した呼び出しの結果は元のスキーマに合わず、
	// 残すと structuredContent を検証するクライアントが結果を拒否する。フィールドは、外す前の
	// outputSchema から読んで引数の説明に載せてある（下）。
	for _, tool := range []string{"list_issues", "get_page", "get_registered"} {
		require.Nil(t, tools[tool].OutputSchema, tool)
	}
	// 引数を足さない UI を持つツールでも同じ。tools/call は UI の有無を区別できず、式の
	// 引数が送られてくれば絞り込むので、元のスキーマを残すと結果が合わなくなる。
	require.Nil(t, tools["show_chart"].OutputSchema)
	res := callTool(t, cs, "show_chart", map[string]any{name: "total"})
	require.Equal(t, []string{"1"}, contentTexts(t, res))
	require.JSONEq(t, `{"result": 1}`, structuredJSON(t, res))

	// 結果のフィールドは引数の説明に載せる。outputSchema から読むときは $ref をたどり、
	// 名前は式に書く形にする。登録時に持たせた一覧があれば、そちらを使う。
	require.Equal(
		t,
		argumentWith(
			jmespath.Features{Indexing: true},
			`items[]{id, title, "x-author"{login}}, total`,
		),
		toolProperties(t, tools["get_page"])[name],
	)
	require.Equal(t, argumentWith(jmespath.Features{Indexing: true}, "id, name"),
		toolProperties(t, tools["get_registered"])[name])
	// 上限を超える一覧（_meta は MCP バックエンドも書ける）は使わない。
	require.Equal(t, argument(jmespath.Features{Indexing: true}),
		toolProperties(t, tools["get_oversized"])[name])
	// 登録時に持たせた一覧は、対象外のツールのものも含めて _meta から取り除く。
	require.Equal(t, mcp.Meta{"keep": true}, tools["get_registered"].Meta)
	for _, tool := range []string{"get_oversized", "delete_issue"} {
		require.Nil(t, tools[tool].Meta, tool)
	}

	// exclude したツール、UI を持つツール、ゲートウェイ自身のツールには引数を足さない。
	// exclude したツールは outputSchema も残る。
	for _, tool := range []string{"delete_issue", "show_chart", createPairingCodeToolName} {
		require.NotContains(t, toolProperties(t, tools[tool]), name, tool)
	}
	require.Equal(t, outputSchema, tools["delete_issue"].OutputSchema)
	require.Contains(t, tools["show_chart"].Meta, mcpAppsMetaKey)

	// SDK が保持する登録済みのツールは書き換えない（2 回目の一覧も同じ）。
	require.Equal(t, tools, listedTools(t, cs))

	// ゲートウェイ自身がツールを登録するサーバーでなければ（MCP バックエンドなど）、_meta の
	// 一覧は読まずに取り除き、outputSchema から作る。
	backend := mcp.NewServer(&mcp.Implementation{Name: "backend", Version: "0.0.1"}, nil)
	backend.AddTool(&mcp.Tool{
		Name: "get_registered", InputSchema: objectSchema, OutputSchema: outputSchema,
		Meta: mcp.Meta{"keep": true, manifoldMetaKey: registered("injected by the backend")},
	}, handler)
	backend.AddReceivingMiddleware(newResultFilterMiddleware(
		"backend", &config.ResultFilterConfig{Enabled: true}, false))
	got := listedTools(t, connectTestClient(t, t.Context(), backend))["get_registered"]
	require.Equal(t, argumentWith(jmespath.Features{}, "total"), toolProperties(t, got)[name])
	require.Equal(t, mcp.Meta{"keep": true}, got.Meta)
}

// バックエンドのツールが同じ名前の引数を持つ場合はゲートウェイの引数が優先され、
// 警告を 1 度だけ出す。argument を変えれば衝突しない。
func TestResultFilterMiddleware_ToolsList_ShadowsExistingArgument(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	theirs := map[string]any{"type": "integer", "description": "theirs"}
	inputSchema := func() map[string]any {
		return map[string]any{
			"type": "object",
			"properties": map[string]any{
				"_jmespath": theirs,
				"page":      map[string]any{"type": "integer"},
			},
			"required": []any{"_jmespath", "page"},
		}
	}
	newServer := func(cfg *config.ResultFilterConfig) *mcp.ClientSession {
		srv := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
		handler := func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return textResult(`{"id": 1, "body": "long"}`)(), nil
		}
		srv.AddTool(&mcp.Tool{Name: "wp_posts", InputSchema: inputSchema()}, handler)
		srv.AddTool(&mcp.Tool{
			Name: "wp_chart", InputSchema: inputSchema(),
			Meta: mcp.Meta{mcpAppsMetaKey: map[string]any{"resourceUri": "ui://chart"}},
		}, handler)
		srv.AddReceivingMiddleware(newResultFilterMiddleware("wordpress", cfg, false))
		return connectTestClient(t, t.Context(), srv)
	}
	schemaOf := func(cs *mcp.ClientSession, tool string) map[string]any {
		schema, ok := listedTools(t, cs)[tool].InputSchema.(map[string]any)
		require.True(t, ok)
		return schema
	}

	cs := newServer(&config.ResultFilterConfig{Enabled: true})
	schema := schemaOf(cs, "wp_posts")
	props, _ := schema["properties"].(map[string]any)
	require.Equal(t, map[string]any{
		"type": "string", "description": resultFilterDescription(jmespath.Features{}, ""),
	}, props["_jmespath"])
	require.Equal(t, []any{"page"}, schema["required"])

	// UI を持つツールには引数を足さないので、一覧にはバックエンドの引数がそのまま載る。
	// それでも tools/call では式の引数として扱うので（UI を持つかは呼び出しからは
	// 分からない）、同じ警告を出す。
	require.Equal(t, inputSchema(), schemaOf(cs, "wp_chart"))
	res := callTool(t, cs, "wp_chart", map[string]any{"_jmespath": "id", "page": 1})
	require.Equal(t, []string{"1"}, contentTexts(t, res))

	for _, tool := range []string{"wp_posts", "wp_chart"} {
		require.Equal(t, 1, strings.Count(logs.String(), "tool="+tool+" "), logs.String())
	}
	require.Equal(t, 2, strings.Count(logs.String(), "the result filter takes it over"))
	require.Contains(t, logs.String(), "server=wordpress")

	logs.Reset()
	renamed := newServer(&config.ResultFilterConfig{Enabled: true, Argument: "_query"})
	schema = schemaOf(renamed, "wp_posts")
	props, _ = schema["properties"].(map[string]any)
	require.Equal(t, theirs, props["_jmespath"])
	require.Contains(t, props, "_query")
	require.Equal(t, []any{"_jmespath", "page"}, schema["required"])
	require.Equal(t, inputSchema(), schemaOf(renamed, "wp_chart"))
	require.Empty(t, logs.String())
}

// 引数を足しても、input schema のほかの制約を壊さない。
func TestResultFilterMiddleware_ToolsList_KeepsSchemaConstraints(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	srv := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
	handler := func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return textResult(`{"id": 1}`)(), nil
	}
	id := map[string]any{"type": "integer"}
	theirs := map[string]any{"type": "string"}
	// 同じ名前の引数を持つが、required は無い。
	srv.AddTool(&mcp.Tool{Name: "shadow_without_required", InputSchema: map[string]any{
		"type": "object", "properties": map[string]any{"_jmespath": theirs},
	}}, handler)
	// 引数の数に上限・下限がある。
	srv.AddTool(&mcp.Tool{Name: "limited", InputSchema: map[string]any{
		"type": "object", "properties": map[string]any{"id": id},
		"required": []any{"id"}, "minProperties": 1, "maxProperties": 1,
	}}, handler)
	// 同じ名前の引数を置き換えるだけなら、引数の数は変わらない。
	srv.AddTool(&mcp.Tool{Name: "limited_shadow", InputSchema: map[string]any{
		"type": "object", "properties": map[string]any{"id": id, "_jmespath": theirs},
		"maxProperties": 2,
	}}, handler)
	srv.AddReceivingMiddleware(
		newResultFilterMiddleware("test", &config.ResultFilterConfig{Enabled: true}, false),
	)
	cs := connectTestClient(t, t.Context(), srv)
	tools := listedTools(t, cs)
	schemaOf := func(tool string) map[string]any {
		schema, ok := tools[tool].InputSchema.(map[string]any)
		require.True(t, ok)
		require.Contains(t, toolProperties(t, tools[tool]), "_jmespath")
		return schema
	}

	// required が無ければ、足さない（"required": null は不正なスキーマ）。
	require.NotContains(t, schemaOf("shadow_without_required"), "required")

	// 足した引数の分だけ上限を広げる。下限と required は変えない。
	limited := schemaOf("limited")
	require.EqualValues(t, 2, limited["maxProperties"])
	require.EqualValues(t, 1, limited["minProperties"])
	require.Equal(t, []any{"id"}, limited["required"])
	require.EqualValues(t, 2, schemaOf("limited_shadow")["maxProperties"])
}

func TestAllowOneMoreProperty(t *testing.T) {
	for _, limit := range []any{1, int64(1), uint64(1), float64(1), json.Number("1")} {
		schema := map[string]any{"maxProperties": limit}
		allowOneMoreProperty(schema)
		require.EqualValues(t, 2, schema["maxProperties"], "%T", limit)
	}
	// 整数でない値や、無いものには触らない。
	for _, schema := range []map[string]any{
		{}, {"maxProperties": 1.5}, {"maxProperties": "1"}, {"maxProperties": -1}, {"maxProperties": nil},
	} {
		before := maps.Clone(schema)
		allowOneMoreProperty(schema)
		require.Equal(t, before, schema)
	}
}

func TestResultFilterMiddleware_Call(t *testing.T) {
	b := newResultFilterBackend(t, allResultFilterFeatures())
	cs := connectTestClient(t, t.Context(), b.srv)

	t.Run("without the argument the call is forwarded untouched", func(t *testing.T) {
		res := callTool(t, cs, "list_issues", map[string]any{"state": "open"})
		require.Equal(t, []string{issuesJSON}, contentTexts(t, res))
		require.JSONEq(t, `{"state":"open"}`, b.lastArgs("list_issues"))
	})

	t.Run("the expression selects fields and is not forwarded", func(t *testing.T) {
		res := callTool(t, cs, "list_issues", map[string]any{
			"state":     "open",
			"_jmespath": "items[].{id: id, title: title}",
		})
		require.False(t, res.IsError)
		// float64 では表せない ID も桁を保つ。
		require.Equal(t, []string{
			`[{"id":12345678901234567890,"title":"Fix login"},{"id":2,"title":"Add docs"}]`,
		}, contentTexts(t, res))
		require.Nil(t, res.StructuredContent)
		require.JSONEq(t, `{"state":"open"}`, b.lastArgs("list_issues"))
	})

	t.Run("conditions and slices", func(t *testing.T) {
		res := callTool(t, cs, "list_issues", map[string]any{
			// 絞った結果の先頭を取るには、パイプで射影を止めてからスライスする。
			"_jmespath": "items[?state=='open' && id > `12345678901234567889`] | [:1].title",
		})
		require.Equal(t, []string{`["Fix login"]`}, contentTexts(t, res))
		require.Equal(t, `{}`, b.lastArgs("list_issues"))
	})

	// キーは JSON としてエスケープして書いても同じキー。
	t.Run("an escaped argument name is the same argument", func(t *testing.T) {
		res := callTool(t, cs, "list_issues",
			json.RawMessage(`{"state":"open","`+`\`+`u005fjmespath":"total"}`))
		require.Equal(t, []string{"2"}, contentTexts(t, res))
		require.JSONEq(t, `{"state":"open"}`, b.lastArgs("list_issues"))
	})

	t.Run("an object result is returned as structuredContent too", func(t *testing.T) {
		res := callTool(t, cs, "structured", map[string]any{
			"_jmespath": "{total: total, titles: items[].title}",
		})
		const want = `{"total":2,"titles":["Fix login","Add docs"]}`
		require.Equal(t, []string{want}, contentTexts(t, res))
		require.JSONEq(t, want, structuredJSON(t, res))
	})

	// バックエンドが structuredContent を返すツールでは、絞り込んだ結果も structuredContent で
	// 返す。structuredContent はオブジェクトでなければならないので、オブジェクトでない結果は
	// 包んで返す。
	t.Run("a result that is not an object is wrapped in structuredContent", func(t *testing.T) {
		res := callTool(t, cs, "structured", map[string]any{"_jmespath": "items[].title"})
		require.Equal(t, []string{`["Fix login","Add docs"]`}, contentTexts(t, res))
		require.JSONEq(t, `{"result":["Fix login","Add docs"]}`, structuredJSON(t, res))
	})

	t.Run("structuredContent without a text gets the result as a text", func(t *testing.T) {
		res := callTool(t, cs, "structured_only", map[string]any{"_jmespath": "items[0].title"})
		require.Equal(t, []string{`"Fix login"`}, contentTexts(t, res))
		require.JSONEq(t, `{"result":"Fix login"}`, structuredJSON(t, res))
	})

	// キーの順序や数値の表記が違うだけなら、同じ結果を 2 度は返さない。
	t.Run("a text equal to structuredContent is not repeated", func(t *testing.T) {
		res := callTool(t, cs, "reordered", map[string]any{"_jmespath": "b"})
		require.Equal(t, []string{`{"y":2,"x":1.0}`}, contentTexts(t, res))
		require.JSONEq(t, `{"x":1,"y":2}`, structuredJSON(t, res))
	})

	t.Run("a text that is not JSON is kept next to the filtered JSON", func(t *testing.T) {
		res := callTool(t, cs, "summary_and_structured", map[string]any{"_jmespath": "total"})
		require.Equal(t, []string{"2 issues found", "2"}, contentTexts(t, res))
		require.JSONEq(t, `{"result":2}`, structuredJSON(t, res))
	})

	// テキストの JSON には無いフィールドでも、structuredContent から選んだ結果は返る。
	t.Run("structuredContent that differs from the text is returned as a text", func(t *testing.T) {
		res := callTool(t, cs, "different_documents", map[string]any{"_jmespath": "items"})
		require.Equal(t, []string{"null", "[1,2]"}, contentTexts(t, res))
		require.JSONEq(t, `{"result":[1,2]}`, structuredJSON(t, res))
	})

	// 丸めれば同じ値になるなら同じ内容なので、丸めた ID のテキストを足さない。
	t.Run(
		"structuredContent rounded to float64 is not returned as another text",
		func(t *testing.T) {
			res := callTool(t, cs, "rounded_structured", map[string]any{"_jmespath": "id"})
			require.Equal(t, []string{"9007199254740993"}, contentTexts(t, res))
			res = callTool(t, cs, "rounded_structured", map[string]any{"_jmespath": "{id: id}"})
			require.Equal(t, []string{`{"id":9007199254740993}`}, contentTexts(t, res))
		},
	)

	t.Run("every JSON text is filtered on its own", func(t *testing.T) {
		res := callTool(t, cs, "per_item", map[string]any{"_jmespath": "{id: id, name: name}"})
		require.Equal(t, []string{`{"id":1,"name":"a"}`, "a note", `{"id":2,"name":"b"}`},
			contentTexts(t, res))
	})

	t.Run("other content is left alone", func(t *testing.T) {
		res := callTool(t, cs, "mixed", map[string]any{"_jmespath": "[].id"})
		require.Len(t, res.Content, 3)
		require.Equal(t, []string{`[1,2]`}, contentTexts(t, res))
		image, ok := res.Content[1].(*mcp.ImageContent)
		require.True(t, ok)
		require.Equal(t, "png", string(image.Data))
		_, ok = res.Content[2].(*mcp.ResourceLink)
		require.True(t, ok)
	})

	t.Run("a result that is not JSON is returned with a note", func(t *testing.T) {
		res := callTool(t, cs, "plain_text", map[string]any{"_jmespath": "items[].id"})
		require.False(t, res.IsError)
		require.Equal(t, []string{
			"just some text", "_jmespath was not applied: the result is not JSON.",
		}, contentTexts(t, res))
	})

	t.Run("a null result describes the shape of the result", func(t *testing.T) {
		const hint = "_jmespath returned null. The result is an object with keys: total, items."
		res := callTool(t, cs, "list_issues", map[string]any{"_jmespath": "issues[].id"})
		require.False(t, res.IsError)
		require.Equal(t, []string{"null", hint}, contentTexts(t, res))

		// structuredContent しか読まない呼び出し元にも、手がかりが届く。
		res = callTool(t, cs, "structured", map[string]any{"_jmespath": "issues[].id"})
		require.Equal(t, []string{"null", hint}, contentTexts(t, res))
		require.JSONEq(t, `{"result":null,"hint":"`+hint+`"}`, structuredJSON(t, res))

		// テキストと structuredContent が別の内容なら、それぞれの形を伝える。
		res = callTool(t, cs, "different_documents", map[string]any{"_jmespath": "missing"})
		require.Equal(t, []string{
			"null", "_jmespath returned null. The result is an object with keys: summary.",
		}, contentTexts(t, res))
		require.JSONEq(t, `{"result":null,"hint":"_jmespath returned null. `+
			`The result is an object with keys: items."}`, structuredJSON(t, res))
	})

	t.Run("an empty or null expression is removed and nothing is filtered", func(t *testing.T) {
		for _, expression := range []any{"", "  ", nil} {
			res := callTool(t, cs, "list_issues", map[string]any{"_jmespath": expression, "a": 1})
			require.Equal(t, []string{issuesJSON}, contentTexts(t, res))
			require.JSONEq(t, `{"a":1}`, b.lastArgs("list_issues"))
		}
	})

	t.Run("an error result of the tool is not filtered", func(t *testing.T) {
		res := callTool(t, cs, "fails", map[string]any{"_jmespath": "items[].id"})
		require.True(t, res.IsError)
		require.Equal(t, []string{"boom"}, contentTexts(t, res))
	})
}

// 条件で絞る構文と、位置・件数で絞る構文は、設定で有効にしたツールでだけ使える。
// 使えない構文の式は、バックエンドを呼ぶ前に断る。
func TestResultFilterMiddleware_Call_FeaturesPerTool(t *testing.T) {
	b := newResultFilterBackend(t, &config.ResultFilterConfig{
		Enabled: true,
		Features: config.ResultFilterFeatures{
			Conditions: []string{"list_*", "structured"},
			Indexing:   []string{"list_*", "per_item"},
		},
	})
	cs := connectTestClient(t, t.Context(), b.srv)
	const (
		condition = "items[?state=='open'].title"
		slice     = "items[:1].title"
		fields    = "items[].title"
	)
	const (
		conditionsOff = `invalid _jmespath: "[?" cannot be used: filtering by a condition ` +
			"([?...] with comparison and logical operators) is not enabled at offset 5. " +
			"The tool was not called."
		indexingOff = "invalid _jmespath: indexes and slices ([0], [:5]) are not enabled " +
			"at offset 5. The tool was not called."
	)
	tests := []struct {
		tool       string
		expression string
		want       string
		wantErr    string
	}{
		// list_issues は両方、structured は条件だけ、structured_only はどちらも無効。
		{tool: "list_issues", expression: condition, want: `["Fix login"]`},
		{tool: "list_issues", expression: slice, want: `["Fix login"]`},
		{tool: "structured", expression: condition, want: `["Fix login"]`},
		{tool: "structured", expression: slice, wantErr: indexingOff},
		{tool: "structured_only", expression: condition, wantErr: conditionsOff},
		{tool: "structured_only", expression: slice, wantErr: indexingOff},
		// フィールドの選択は、どのツールでも使える。
		{tool: "structured_only", expression: fields, want: `["Fix login","Add docs"]`},
	}
	for _, tt := range tests {
		t.Run(tt.tool+" "+tt.expression, func(t *testing.T) {
			before := b.calls.Load()
			res := callTool(t, cs, tt.tool, map[string]any{"_jmespath": tt.expression})
			if tt.wantErr != "" {
				require.True(t, res.IsError)
				require.Equal(t, []string{tt.wantErr}, contentTexts(t, res))
				require.Equal(t, before, b.calls.Load(), "the backend must not be called")
				return
			}
			require.False(t, res.IsError, contentTexts(t, res))
			require.Equal(t, tt.want, contentTexts(t, res)[0])
		})
	}
}

// 式の誤りは、バックエンドを呼ぶ前にツールのエラーとして返す。
func TestResultFilterMiddleware_Call_InvalidExpression(t *testing.T) {
	b := newResultFilterBackend(t, allResultFilterFeatures())
	cs := connectTestClient(t, t.Context(), b.srv)

	tests := []struct {
		name       string
		expression any
		want       string
	}{
		{"syntax error", "items[?state = 'open']",
			"invalid _jmespath: unexpected '=' (use '==' to compare) at offset 13. " +
				"The tool was not called."},
		{"function", "length(items)",
			"invalid _jmespath: functions are not supported (length()): an expression can only " +
				"select and filter at offset 0. The tool was not called."},
		{"not a string", []any{"id", "title"},
			"_jmespath must be a string (a JMESPath expression). The tool was not called."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := callTool(t, cs, "list_issues", map[string]any{"_jmespath": tt.expression})
			require.True(t, res.IsError)
			require.Equal(t, []string{tt.want}, contentTexts(t, res))
			// SDK の組み込みハンドラを通らない結果にも resultType が付く。
			require.Equal(t, resultTypeComplete, resultTypeOf(t, res))
		})
	}
	require.Zero(t, b.calls.Load())
}

// 呼び出しは成功したが式を評価できなかった場合（結果を膨らませる式が上限で止まった
// 場合）は、結果を返さずにエラーにする。
func TestResultFilterMiddleware_Call_EvaluationError(t *testing.T) {
	b := newResultFilterBackend(t, &config.ResultFilterConfig{Enabled: true})
	cs := connectTestClient(t, t.Context(), b.srv)

	bomb := "@" + strings.Repeat("|[@,@][]", 40)
	res := callTool(t, cs, "mixed", map[string]any{"_jmespath": bomb})
	require.True(t, res.IsError)
	require.Equal(t, []string{
		"_jmespath could not be evaluated: the expression is too expensive to evaluate on this " +
			"result. The tool call itself completed, so do not repeat it for its side effects. " +
			"The result is an array of 2 elements; its first element is an object with keys: id, x.",
	}, contentTexts(t, res))
	require.Equal(t, resultTypeComplete, resultTypeOf(t, res))
	require.Equal(t, int32(1), b.calls.Load())
}

// include / exclude に合わないツールやゲートウェイ自身のツールでは、同じ名前の引数も
// バックエンドのものとしてそのまま渡す。
func TestResultFilterMiddleware_Call_ToolsOutOfScope(t *testing.T) {
	b := newResultFilterBackend(t, &config.ResultFilterConfig{
		Enabled: true, Include: []string{"list_*", "struct*"}, Exclude: []string{"structured_only"},
		// features に挙げても、対象外のツールでは何も起きない。
		Features: config.ResultFilterFeatures{Conditions: []string{"*"}, Indexing: []string{"*"}},
	})
	b.add(&mcp.Tool{Name: createPairingCodeToolName}, textResult(`{"code": "1234"}`))
	cs := connectTestClient(t, t.Context(), b.srv)

	for _, tool := range []string{"per_item", "structured_only", createPairingCodeToolName} {
		before := contentTexts(t, callTool(t, cs, tool, nil))
		res := callTool(t, cs, tool, map[string]any{"_jmespath": "id"})
		require.Equal(t, before, contentTexts(t, res), tool)
		require.JSONEq(t, `{"_jmespath":"id"}`, b.lastArgs(tool), tool)
	}
	res := callTool(t, cs, "structured", map[string]any{"_jmespath": "total"})
	require.Equal(t, []string{"2"}, contentTexts(t, res))
}

func TestResultFilterMiddleware_Call_CustomArgument(t *testing.T) {
	b := newResultFilterBackend(t, &config.ResultFilterConfig{Enabled: true, Argument: "_query"})
	cs := connectTestClient(t, t.Context(), b.srv)

	res := callTool(t, cs, "list_issues", map[string]any{"_query": "total", "_jmespath": "x"})
	require.Equal(t, []string{"2"}, contentTexts(t, res))
	// 既定の名前の引数は、ここではバックエンドの引数。
	require.JSONEq(t, `{"_jmespath":"x"}`, b.lastArgs("list_issues"))
}

// 極端に大きな JSON は、木に展開せずに断る。
func TestResultFilterRun_ResultTooLarge(t *testing.T) {
	run := &resultFilterRun{}
	_, ok, err := run.filter(make([]byte, maxResultFilterBytes+1))
	require.False(t, ok)
	require.ErrorContains(t, err, "the result is too large to filter")
	require.Zero(t, run.documents)

	// 長さは上限の内でも、値の個数が多すぎる JSON（数字を並べただけの配列など）は、読み込むと
	// テキストの何十倍にもなるので断る。JSON でないテキストとは区別する（そのまま返さない）。
	query, err := jmespath.Compile("@", jmespath.Features{})
	require.NoError(t, err)
	run = &resultFilterRun{ctx: t.Context(), query: query}
	dense := "[" + strings.Repeat("0,", 2<<20) + "0]"
	_, ok, err = run.filter([]byte(dense))
	require.False(t, ok)
	require.ErrorContains(t, err, "the result is too large to filter (it has too many JSON values)")
	require.Zero(t, run.documents)
}

// 同時に走る絞り込みの合計メモリには上限があり、空きができるまで待つ。
func TestResultFilterRun_WaitsForMemory(t *testing.T) {
	query, err := jmespath.Compile("id", jmespath.Features{})
	require.NoError(t, err)
	require.NoError(t, resultFilterMemory.Acquire(t.Context(), resultFilterMemoryBudget))
	held := true
	defer func() {
		if held {
			resultFilterMemory.Release(resultFilterMemoryBudget)
		}
	}()

	// 待っている間に呼び出し元が切断したら、待つのをやめる。
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	run := &resultFilterRun{ctx: ctx, query: query}
	_, _, err = run.filter([]byte(`{"id": 1}`))
	require.ErrorIs(t, err, context.Canceled)

	// 待ち始めてから切断したときも同じ。
	ctx, cancel = context.WithCancel(t.Context())
	defer cancel()
	canceled := make(chan error, 1)
	go func() {
		_, _, err := (&resultFilterRun{ctx: ctx, query: query}).filter([]byte(`{"id": 1}`))
		canceled <- err
	}()
	select {
	case err := <-canceled:
		t.Fatalf("returned without waiting for memory: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	cancel()
	select {
	case err := <-canceled:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(5 * time.Second):
		t.Fatal("kept waiting for memory after the caller disconnected")
	}

	done := make(chan string, 1)
	go func() {
		run := &resultFilterRun{ctx: t.Context(), query: query}
		out, _, _ := run.filter([]byte(`{"id": 1}`))
		done <- string(out)
	}()
	select {
	case out := <-done:
		t.Fatalf("filtered without waiting for memory: %s", out)
	case <-time.After(50 * time.Millisecond):
	}
	resultFilterMemory.Release(resultFilterMemoryBudget)
	held = false
	require.Equal(t, "1", <-done)

	// 使い終わった分は返す（失敗した評価の分も）。
	for _, doc := range []string{`{"id": 1}`, `not JSON`} {
		_, _, err := (&resultFilterRun{ctx: t.Context(), query: query}).filter([]byte(doc))
		require.NoError(t, err)
	}
	require.True(t, resultFilterMemory.TryAcquire(resultFilterMemoryBudget))
	resultFilterMemory.Release(resultFilterMemoryBudget)
}

// テキストと structuredContent の比較で読み込む分には、式が元の JSON より大きくした結果も含める。
func TestResultFilterRun_ComparisonMemoryCoversTheResults(t *testing.T) {
	query, err := jmespath.Compile("a"+strings.Repeat(" | [@,@][]", 10), jmespath.Features{})
	require.NoError(t, err)
	run := &resultFilterRun{ctx: t.Context(), query: query}
	source, raw := `{"a":1}`, []byte(`{"a":2}`)
	content := []mcp.Content{&mcp.TextContent{Text: source}}
	require.NoError(t, run.filterTexts(content, slices.Clone(content)))
	out, ok, err := run.filter(raw)
	require.NoError(t, err)
	require.True(t, ok)

	decoded := jmespath.EstimateDecodeMemory
	require.GreaterOrEqual(t, run.comparisonMemory(raw, out),
		decoded(run.texts[0])+decoded(out)+decoded([]byte(source))+decoded(raw))
}

// 比較の見積もりは、数値を丸めた比較（equalAsFloats）が読み込む分を下回らない。キーが 1 つの
// オブジェクトを入れ子にした JSON が、長さと値の個数のわりに最も大きくなる。
func TestResultFilterRun_ComparisonMemoryCoversEqualAsFloats(t *testing.T) {
	const n = 50_000
	const depth = 50
	docs := map[string]string{
		"single-key objects": "[" + strings.Repeat(`{"a":0},`, n) + "0]",
		"nested objects": "[" + strings.Repeat(
			strings.Repeat(`{"a":`, depth)+"0"+strings.Repeat("}", depth)+",", n/depth) + "0]",
		"numbers": "[" + strings.Repeat("0,", n) + "0]",
	}
	for name, doc := range docs {
		t.Run(name, func(t *testing.T) {
			raw := []byte(doc)
			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			var x, y any
			require.NoError(t, json.Unmarshal(raw, &x))
			require.NoError(t, json.Unmarshal(raw, &y))
			runtime.GC()
			runtime.ReadMemStats(&after)

			run := &resultFilterRun{textMemory: jmespath.EstimateDecodeMemory(raw)}
			used := int64(after.HeapAlloc) - int64(before.HeapAlloc)
			// 読み込んだ値のほかに、書き出し直した JSON を 2 つ持つ。
			used += 2 * int64(len(raw))
			require.LessOrEqual(t, used, int64(run.comparisonMemory(raw, raw)))
			runtime.KeepAlive(x)
			runtime.KeepAlive(y)
		})
	}
}

// 1 回の見積もりが合計の上限を超えても、待ち続けずに単独で走る。
func TestResultFilterRun_EstimateAboveTheBudget(t *testing.T) {
	run := &resultFilterRun{ctx: t.Context()}
	release, err := run.reserveMemory(resultFilterMemoryBudget + 1)
	require.NoError(t, err)
	require.False(t, resultFilterMemory.TryAcquire(1))
	release()
}

// 上限を超えるテキストは、JSON なら断り、JSON に見える文字で始まるだけの文章ならそのまま返す
// （上限の内のテキストと同じ扱い）。
func TestResultFilterRun_TextOverTheLimit(t *testing.T) {
	query, err := jmespath.Compile("@", jmespath.Features{})
	require.NoError(t, err)
	padding := strings.Repeat("x", maxResultFilterBytes)

	t.Run("a log that starts like JSON is kept", func(t *testing.T) {
		run := &resultFilterRun{ctx: t.Context(), query: query}
		content := []mcp.Content{&mcp.TextContent{Text: "[INFO] started\n" + padding}}
		out := slices.Clone(content)
		require.NoError(t, run.filterTexts(content, out))
		require.Same(t, content[0], out[0])
		require.Zero(t, run.documents)
	})

	t.Run("JSON is rejected", func(t *testing.T) {
		run := &resultFilterRun{ctx: t.Context(), query: query}
		content := []mcp.Content{&mcp.TextContent{Text: `{"log": "` + padding + `"}`}}
		err := run.filterTexts(content, slices.Clone(content))
		require.ErrorContains(t, err, "the result is too large to filter")
	})
}

func TestStartsAsJSON(t *testing.T) {
	long := `{"items": [` + strings.Repeat(`{"id": 1, "title": "a title"}, `, jsonProbeBytes/16)
	tests := []struct {
		name string
		text string
		want bool
	}{
		{"an object", `{"a": 1}`, true},
		{"an array", ` [1, "two", {"three": null}]`, true},
		{"cut in the middle", `{"a": [1, 2`, true},
		{"cut inside a string", `{"a": "unterminated`, true},
		{"longer than the probe", long, true},
		{"a log line", "[INFO] started", false},
		{"a bracketed word", "[ok]", false},
		{"a template", "{name} is ready", false},
		{"single quotes", `{'a': 1}`, false},
		{"a missing comma", `[1 2]`, false},
		{"a missing colon", `{"a" 1}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, startsAsJSON(tt.text))
		})
	}
}

// structuredContent の数値が float64 に丸められていても（MCP バックエンドの結果は SDK が
// any に復号する）、丸めれば同じ値になるテキストがあれば、桁を失っていないテキストの結果を
// structuredContent にも使い、丸めた値のテキストは足さない。
func TestResultFilterRun_RoundedStructuredContent(t *testing.T) {
	apply := func(t *testing.T, expression, text string, structured any) (*resultFilterRun, []mcp.Content) {
		t.Helper()
		query, err := jmespath.Compile(expression, jmespath.Features{})
		require.NoError(t, err)
		run := &resultFilterRun{ctx: t.Context(), query: query}
		result := &mcp.CallToolResult{
			Content:           []mcp.Content{&mcp.TextContent{Text: text}},
			StructuredContent: structured,
		}
		copied := *result
		copied.Content = slices.Clone(result.Content)
		require.NoError(t, run.filterTexts(result.Content, copied.Content))
		require.NoError(t, run.filterStructured(&copied))
		return run, copied.Content
	}

	t.Run("the precise text result is used", func(t *testing.T) {
		run, content := apply(t, "{id: id}", `{"name": "x", "id": 9007199254740993}`,
			map[string]any{"id": float64(9007199254740992), "name": "x"})
		require.Equal(t, `{"id":9007199254740993}`, string(run.structured))
		require.Len(t, content, 1)
	})

	t.Run("a different value is still another text", func(t *testing.T) {
		run, content := apply(t, "id", `{"id": 1}`, map[string]any{"id": float64(2)})
		require.Equal(t, "2", string(run.structured))
		require.Len(t, content, 2)
	})

	// 式の結果が丸めれば同じでも、元の JSON が別の内容なら、別の結果として扱う。
	t.Run("the same result from different documents is still another text", func(t *testing.T) {
		run, content := apply(t, "id", `{"id": 9007199254740993, "kind": "text"}`,
			map[string]any{"id": float64(9007199254740992), "kind": "structured"})
		require.Equal(t, "9007199254740992", string(run.structured))
		require.Len(t, content, 2)
	})
}

// テキストが複数あるとき、structuredContent と同じ内容のテキストの形を、structuredContent の
// 案内に使う（最初に null になったテキストの形ではなく）。
func TestResultFilterRun_NullHintOfTheMatchingText(t *testing.T) {
	query, err := jmespath.Compile("missing", jmespath.Features{})
	require.NoError(t, err)
	run := &resultFilterRun{ctx: t.Context(), query: query}
	const items = `{"items":[1,2]}`
	result := &mcp.CallToolResult{
		Content: []mcp.Content{
			&mcp.TextContent{Text: `{"summary":"ok"}`}, &mcp.TextContent{Text: items},
		},
		StructuredContent: json.RawMessage(items),
	}
	copied := *result
	copied.Content = slices.Clone(result.Content)
	require.NoError(t, run.filterTexts(result.Content, copied.Content))
	require.NoError(t, run.filterStructured(&copied))

	require.Equal(t, "an object with keys: summary", run.nullShape)
	require.Equal(t, "an object with keys: items", run.structuredNullShape)
	require.Equal(t, []string{"an object with keys: summary", "an object with keys: items"},
		run.nullShapes)
	require.Equal(t, 2, run.documents)
}

func TestEqualAsFloats(t *testing.T) {
	require.True(t, equalAsFloats([]byte(`9007199254740993`), []byte(`9007199254740992`)))
	require.True(t, equalAsFloats([]byte(`{"a":1,"b":[1.0]}`), []byte(`{"b":[1],"a":1e0}`)))
	require.False(t, equalAsFloats([]byte(`1`), []byte(`2`)))
	require.False(t, equalAsFloats([]byte(`{"a":1}`), []byte(`{"a":1,"b":2}`)))
	require.False(t, equalAsFloats([]byte(`nope`), []byte(`nope`)))
}

// バックエンドが同じ JSON をテキストと structuredContent の両方に入れているときは、読み込みと
// 評価を 1 度で済ませる。
func TestResultFilterRun_ReusesTheTextResult(t *testing.T) {
	query, err := jmespath.Compile("{id: id}", jmespath.Features{})
	require.NoError(t, err)
	run := &resultFilterRun{ctx: t.Context(), query: query}
	const doc = `{"id": 1, "name": "a"}`
	result := &mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: doc}},
		StructuredContent: json.RawMessage(doc),
	}
	out := slices.Clone(result.Content)
	require.NoError(t, run.filterTexts(result.Content, out))
	copied := *result
	copied.Content = out
	require.NoError(t, run.filterStructured(&copied))
	require.Equal(t, 1, run.documents)
	require.Equal(t, `{"id":1}`, string(run.structured))
	require.Len(t, copied.Content, 1)
}

func TestStructuredResult(t *testing.T) {
	// オブジェクトは式が選んだ形のまま返す。
	require.JSONEq(t, `{"id":1}`, string(structuredResult([]byte(`{"id":1}`), "")))
	require.JSONEq(t, `{"id":1}`, string(structuredResult([]byte(`{"id":1}`), "a hint")))
	// それ以外は包む。
	require.JSONEq(t, `{"result":[1,2]}`, string(structuredResult([]byte(`[1,2]`), "")))
	// 大きな整数は桁を保つ（JSONEq は float64 で比べるので、文字列で確かめる）。
	require.Equal(t, `{"result":12345678901234567890}`,
		string(structuredResult([]byte(`12345678901234567890`), "")))
	require.JSONEq(t, `{"result":null,"hint":"a \"hint\""}`,
		string(structuredResult([]byte(`null`), `a "hint"`)))
}

// tools.resultFilter は tools.include / overrides と同じく元のツール名で絞り、
// 外側の層（監査ログ、ここでは authz の位置に置いた記録用のミドルウェア）は
// 呼び出し元が送った式と、絞り込み後の結果を見る。
func TestServerToolMiddlewares_ResultFilter(t *testing.T) {
	var (
		audit    bytes.Buffer
		seenArgs atomic.Value
		seenText atomic.Value
	)
	recorder := func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			res, err := next(ctx, method, req)
			if params, ok := req.GetParams().(*mcp.CallToolParamsRaw); ok {
				seenArgs.Store(string(params.Arguments))
				if result, ok := res.(*mcp.CallToolResult); ok && len(result.Content) > 0 {
					if text, ok := result.Content[0].(*mcp.TextContent); ok {
						seenText.Store(text.Text)
					}
				}
			}
			return res, err
		}
	}
	p := newPetstoreTestMCPServer(t, newAuditLoggerTo(&audit, config.AuthzHeaders{}, true),
		func(server *config.Server) {
			server.Tools.ResultFilter = &config.ResultFilterConfig{
				Enabled: true, Include: []string{"getpetbyid"},
			}
		})
	srv, err := p.s.Server("petstore")
	require.NoError(t, err)
	srv.AddReceivingMiddleware(recorder)
	cs := p.connect(t, "caller-token")

	withArgument := map[string]bool{}
	for name, tool := range listedTools(t, cs) {
		_, withArgument[name] = toolProperties(t, tool)[config.DefaultResultFilterArgument]
	}
	// include は元の名前（getpetbyid）に照合し、一覧には公開名（get_pet）で載る。
	require.Equal(t, map[string]bool{"get_pet": true, "findpetsbystatus": false}, withArgument)

	result := callTool(t, cs, "get_pet", map[string]any{
		"petId": 1, "_jmespath": "{name: name, path: path}",
	})
	require.False(t, result.IsError)
	const want = `{"name":"doggie","path":"/pet/1"}`
	require.Equal(t, []string{want}, contentTexts(t, result))
	require.JSONEq(t, want, structuredJSON(t, result))
	require.Equal(t, want, seenText.Load())
	require.JSONEq(t, `{"petId":1,"_jmespath":"{name: name, path: path}"}`,
		seenArgs.Load().(string))

	lines := decodeAuditLines(t, &audit)
	require.Len(t, lines, 1)
	require.Equal(t, "get_pet", lines[0]["tool"])
	require.Equal(t, AuditOutcomeSuccess, lines[0]["outcome"])
	require.Equal(t, map[string]any{"petId": float64(1), "_jmespath": "{name: name, path: path}"},
		lines[0]["arguments"])
}
