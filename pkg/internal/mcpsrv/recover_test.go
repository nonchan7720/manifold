package mcpsrv

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/nonchan7720/manifold/pkg/domain/toolmetrics"
	"github.com/stretchr/testify/require"
)

func TestRecoverToError(t *testing.T) {
	err := recoverToError(t.Context(), "spec refresh", func() error {
		var spec *config.Server
		_ = spec.Name // nil 参照で panic する
		return nil
	})
	require.ErrorContains(t, err, "spec refresh: internal error (panic)")

	// panic の値は外部から来たデータを含み得るので、文言に含めない。
	err = recoverToError(t.Context(), "agent card", func() error {
		panic("backend sent secret-looking-data")
	})
	require.ErrorContains(t, err, "agent card")
	require.NotContains(t, err.Error(), "secret-looking-data")
	err = func() (rErr error) {
		defer recoverSpecPanic(t.Context(), "build openapi catalog", &rErr)
		panic("spec had secret-looking-data")
	}()
	require.ErrorContains(t, err, "build openapi catalog")
	require.NotContains(t, err.Error(), "secret-looking-data")

	wantErr := errors.New("boom")
	require.ErrorIs(t, recoverToError(t.Context(), "x", func() error { return wantErr }), wantErr)
	require.NoError(t, recoverToError(t.Context(), "x", func() error { return nil }))
}

func TestNewRecoverMiddleware_PanicBecomesInternalError(t *testing.T) {
	handler := newRecoverMiddleware("srv")(
		func(context.Context, string, mcp.Request) (mcp.Result, error) {
			panic("backend sent secret-looking-data")
		},
	)

	res, err := handler(t.Context(), "tools/call", nil)
	require.Nil(t, res)
	rpcErr, ok := errors.AsType[*jsonrpc.Error](err)
	require.True(t, ok)
	require.EqualValues(t, jsonrpc.CodeInternalError, rpcErr.Code)
	// panic の値（外部から来たデータを含み得る）は呼び出し元へ返さない。
	require.NotContains(t, err.Error(), "secret-looking-data")
}

func TestNewRecoverMiddleware_PassesThroughResultAndError(t *testing.T) {
	want := &mcp.CallToolResult{}
	wantErr := errors.New("boom")
	ok := newRecoverMiddleware("srv")(
		func(context.Context, string, mcp.Request) (mcp.Result, error) { return want, nil },
	)
	res, err := ok(t.Context(), "tools/call", nil)
	require.NoError(t, err)
	require.Same(t, want, res)

	failing := newRecoverMiddleware("srv")(
		func(context.Context, string, mcp.Request) (mcp.Result, error) { return nil, wantErr },
	)
	_, err = failing(t.Context(), "tools/call", nil)
	require.ErrorIs(t, err, wantErr)
}

// どのサーバーにも付くミドルウェア群は、内側の panic をエラーに変える。MCP のハンドラは
// SDK の jsonrpc2 のゴルーチンで動くので、ここで止めないとプロセスごと落ちる。
func TestServerToolMiddlewares_RecoversPanicFromInnerHandler(t *testing.T) {
	var handler mcp.MethodHandler = func(context.Context, string, mcp.Request) (mcp.Result, error) {
		panic("nil dereference in a backend response")
	}
	middlewares := ServerToolMiddlewares("srv", &config.Server{Name: "srv"}, nil, nil)
	for _, m := range slices.Backward(middlewares) {
		handler = m(handler)
	}

	for _, method := range []string{"tools/call", "tools/list", "prompts/list", "resources/read"} {
		_, err := handler(t.Context(), method, &mcp.CallToolRequest{
			Params: &mcp.CallToolParamsRaw{Name: "x"},
		})
		require.Error(t, err, method)
	}
}

// 取得した spec の形で panic しない（CLAUDE.md「外部から来る入力で panic させない」）。
// 以前はどれも nil 参照で panic し、起動時と spec の再取得（HTTP ハンドラの外）で
// プロセスごと落ちていた。
func TestRegisterOpenAPI_MalformedSpec_DoesNotPanic(t *testing.T) {
	const (
		oas3Head = "openapi: 3.0.0\ninfo: {title: t, version: '1'}\n"
		sw2Head  = "swagger: '2.0'\ninfo: {title: t, version: '1'}\n" +
			"host: api.example.com\nschemes: [https]\n"
		okResponse = "      responses: {'200': {description: ok}}\n"
	)
	tests := []struct {
		name string
		spec string
	}{
		{
			name: "swagger2 null path item",
			spec: sw2Head + "paths:\n  /x: null\n",
		},
		{
			name: "swagger2 null operation parameter",
			spec: sw2Head + "paths:\n  /x:\n    get:\n      parameters: [null]\n" + okResponse,
		},
		{
			name: "swagger2 null path-level parameter",
			spec: sw2Head + "paths:\n  /x:\n    parameters: [null]\n    get:\n" + okResponse,
		},
		{
			name: "openapi3 null server",
			spec: oas3Head + "servers: [null]\npaths: {}\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "spec.yaml")
			require.NoError(t, os.WriteFile(path, []byte(tt.spec), 0o600))

			require.NotPanics(t, func() {
				reg, err := RegisterOpenAPI(t.Context(), path, "", nil)
				if err == nil {
					dryRunRegistry(reg)
				}
			})
		})
	}
}

// rawA2AAgent は Agent Card と message/send の応答を、生の JSON で返すスタブ。
func rawA2AAgent(t *testing.T, card func(base string) string, result string) *httptest.Server {
	t.Helper()
	t.Setenv("TEST", "true")
	var srv *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc(
		"GET /.well-known/agent-card.json",
		func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, card(srv.URL))
		},
	)
	mux.HandleFunc("POST /rpc", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID json.RawMessage `json:"id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":%s}`, req.ID, result)
	})
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func rawA2ACard(interfaces string) func(base string) string {
	return func(base string) string {
		return fmt.Sprintf(`{"name":"x","description":"d","version":"1",
"defaultInputModes":["text/plain"],"defaultOutputModes":["text/plain"],
"supportedInterfaces":[%s{"url":"%s/rpc","protocolBinding":"JSONRPC","protocolVersion":"1.0"}],
"skills":[{"id":"translate","name":"Translate","description":"t","tags":["a"]}]}`,
			interfaces, base)
	}
}

// A2A エージェントの応答に nil の artifact があっても panic しない。
func TestA2ABackendClient_CallTool_NilArtifact_DoesNotPanic(t *testing.T) {
	srv := rawA2AAgent(t, rawA2ACard(""), `{"task":{"id":"t1","contextId":"c1",`+
		`"status":{"state":"TASK_STATE_COMPLETED"},`+
		`"artifacts":[null,{"artifactId":"a1","parts":[{"text":"done"}]}]}}`)
	c := NewA2ABackendClient("x", (&config.Agent{Name: "x", URL: srv.URL}).Server(), nil)
	t.Cleanup(c.Close)

	var (
		res *mcp.CallToolResult
		err error
	)
	require.NotPanics(t, func() {
		res, err = c.CallTool(t.Context(), "translate",
			callArgs(t, map[string]any{"sessionId": "s", "message": "hi"}))
	})
	require.NoError(t, err)
	require.False(t, res.IsError)
	require.Len(t, res.Content, 1)
	require.Equal(t, "done", res.Content[0].(*mcp.TextContent).Text)
}

// Agent Card の supportedInterfaces に nil があっても panic せず、残りのエンドポイントを使う。
// EnsureCard は起動時（HTTP ハンドラの外）にも呼ぶので、panic すると起動のたびに落ちる。
func TestA2ABackendClient_EnsureCard_NilInterface_DoesNotPanic(t *testing.T) {
	srv := rawA2AAgent(t, rawA2ACard("null,"),
		`{"message":{"messageId":"m1","role":"ROLE_AGENT","parts":[{"text":"ok"}]}}`)
	c := NewA2ABackendClient("x", (&config.Agent{Name: "x", URL: srv.URL}).Server(), nil)
	t.Cleanup(c.Close)

	require.NotPanics(t, func() {
		_, err := c.EnsureCard(t.Context())
		require.NoError(t, err)
		res, err := c.CallTool(t.Context(), "translate",
			callArgs(t, map[string]any{"sessionId": "s", "message": "hi"}))
		require.NoError(t, err)
		require.False(t, res.IsError)
	})
}

func TestWithoutNilTools(t *testing.T) {
	tool := &mcp.Tool{Name: "echo"}
	shared := &mcp.ListToolsResult{Tools: []*mcp.Tool{nil, tool, nil}}

	got := withoutNilTools(shared)
	require.Equal(t, []*mcp.Tool{tool}, got.Tools)
	// 元の結果はバックエンドのクライアントと共有している可能性があるので書き換えない。
	require.Len(t, shared.Tools, 3)

	clean := &mcp.ListToolsResult{Tools: []*mcp.Tool{tool}}
	require.Same(t, clean, withoutNilTools(clean))
}

func TestWithoutNilPrompts(t *testing.T) {
	prompt := &mcp.Prompt{Name: "greet"}
	shared := &mcp.ListPromptsResult{Prompts: []*mcp.Prompt{nil, prompt}}

	got := withoutNilPrompts(shared)
	require.Equal(t, []*mcp.Prompt{prompt}, got.Prompts)
	require.Len(t, shared.Prompts, 2)

	clean := &mcp.ListPromptsResult{Prompts: []*mcp.Prompt{prompt}}
	require.Same(t, clean, withoutNilPrompts(clean))
}

// panic した tools/call も、失敗した呼び出しとしてイベント（toolMetrics のキュー）に残す。
// イベントの記録は next が戻った後なので、panic が通り抜けると 1 件欠ける。
func TestToolCallEventMiddleware_InnerPanic_RecordedAsError(t *testing.T) {
	rec := &fakeToolCallEventRecorder{}
	handler := NewToolCallEventMiddleware("srv", "svc", "", rec)(
		func(context.Context, string, mcp.Request) (mcp.Result, error) {
			panic("backend sent secret-looking-data")
		},
	)

	_, err := handler(t.Context(), authzMethodToolsCall, &mcp.CallToolRequest{
		Params: &mcp.CallToolParamsRaw{Name: "boom"},
	})
	require.ErrorIs(t, err, errInternalPanic)
	require.Len(t, rec.events, 1)
	require.Equal(t, "boom", rec.events[0].GetTool())
	require.Equal(t, toolmetrics.StatusError, rec.events[0].GetStatus())
	require.Equal(t, "internal error", rec.events[0].GetErrorMessage())
}
