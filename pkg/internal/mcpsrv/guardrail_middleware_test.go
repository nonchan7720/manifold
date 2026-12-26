package mcpsrv

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/nonchan7720/manifold/pkg/infrastructure/storage"
	"github.com/nonchan7720/manifold/pkg/internal/oastomcptool"
	"github.com/nonchan7720/manifold/pkg/services/guardrail"
	"github.com/stretchr/testify/require"
)

// fakeGuardrail は呼び出しを記録し、入力の種類（request / response）ごとに
// fn の結果を返す Guardrail。
type fakeGuardrail struct {
	mu       sync.Mutex
	requests []guardrail.Request
	fn       func(req guardrail.Request) (guardrail.Result, error)
}

func (g *fakeGuardrail) Apply(_ context.Context, req guardrail.Request) (guardrail.Result, error) {
	g.mu.Lock()
	g.requests = append(g.requests, req)
	g.mu.Unlock()
	return g.fn(req)
}

// maskEmail は "@" を含むテキストのメールアドレスを [EMAIL] に書き換える。
func maskEmail(req guardrail.Request) (guardrail.Result, error) {
	out := make([]string, len(req.Texts))
	changed := false
	for i, text := range req.Texts {
		out[i] = strings.ReplaceAll(text, "a@example.com", "[EMAIL]")
		changed = changed || out[i] != text
	}
	if !changed {
		return guardrail.Result{Action: guardrail.ActionNone}, nil
	}
	return guardrail.Result{Action: guardrail.ActionIntervened, Texts: out}, nil
}

func guardrailTestClient(
	t *testing.T, g guardrail.Guardrail, preCall, postCall bool, calls *atomic.Int32,
) *mcp.ClientSession {
	t.Helper()
	srv := newToolTestServer(t, calls, "getpet")
	srv.AddReceivingMiddleware(NewGuardrailMiddleware("petstore", "pets", g,
		GuardrailOptions{PreCall: preCall, PostCall: postCall}))
	return connectTestClient(t, t.Context(), srv)
}

// pre_call: 書き換えた引数でバックエンドを呼ぶ。
func TestGuardrailMiddleware_PreCallRewritesArguments(t *testing.T) {
	g := &fakeGuardrail{fn: maskEmail}
	cs := guardrailTestClient(t, g, true, false, nil)

	got := callText(t, cs, "getpet", map[string]any{"email": "a@example.com"})
	require.Equal(t, `getpet:{"email":"[EMAIL]"}`, got)

	require.Len(t, g.requests, 1)
	require.Equal(t, guardrail.InputTypeRequest, g.requests[0].InputType)
	require.JSONEq(t, `{"email":"a@example.com"}`, g.requests[0].Texts[0])
	require.Equal(t, map[string]any{
		"server": "petstore", "service": "pets", "method": "tools/call", "tool": "getpet",
	}, g.requests[0].Params)
}

// post_call: 結果のテキストを書き換えて返す。
func TestGuardrailMiddleware_PostCallRewritesResult(t *testing.T) {
	g := &fakeGuardrail{fn: maskEmail}
	cs := guardrailTestClient(t, g, false, true, nil)

	got := callText(t, cs, "getpet", map[string]any{"email": "a@example.com"})
	require.Equal(t, `getpet:{"email":"[EMAIL]"}`, got)
	require.Len(t, g.requests, 1)
	require.Equal(t, guardrail.InputTypeResponse, g.requests[0].InputType)
}

// 変更が無ければそのまま通す。両方有効なら前後で1回ずつ呼ぶ。
func TestGuardrailMiddleware_None(t *testing.T) {
	g := &fakeGuardrail{fn: maskEmail}
	cs := guardrailTestClient(t, g, true, true, nil)
	require.Equal(t, `getpet:{"id":1}`, callText(t, cs, "getpet", map[string]any{"id": 1}))
	require.Len(t, g.requests, 2)
}

// BLOCKED は理由付きで拒否し、pre_call ならバックエンドを呼ばない。
func TestGuardrailMiddleware_Blocked(t *testing.T) {
	blocked := func(guardrail.Request) (guardrail.Result, error) {
		return guardrail.Result{
			Action:        guardrail.ActionBlocked,
			BlockedReason: "contains secrets",
		}, nil
	}
	for _, tc := range []struct {
		name              string
		preCall, postCall bool
		wantBackendCalls  int32
	}{
		{name: "pre_call", preCall: true, wantBackendCalls: 0},
		{name: "post_call", postCall: true, wantBackendCalls: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			cs := guardrailTestClient(
				t,
				&fakeGuardrail{fn: blocked},
				tc.preCall,
				tc.postCall,
				&calls,
			)
			_, err := cs.CallTool(t.Context(), &mcp.CallToolParams{
				Name: "getpet", Arguments: map[string]any{"id": 1},
			})
			require.Error(t, err)
			require.Contains(t, err.Error(), "blocked by guardrail: contains secrets")
			require.Equal(t, tc.wantBackendCalls, calls.Load())
		})
	}
}

// ガードレールが判定できなければ拒否する（fail closed）。理由は呼び出し元に返さない。
func TestGuardrailMiddleware_FailsClosed(t *testing.T) {
	for _, tc := range []struct {
		name string
		fn   func(guardrail.Request) (guardrail.Result, error)
	}{
		{name: "error", fn: func(guardrail.Request) (guardrail.Result, error) {
			return guardrail.Result{}, errors.New("guardrail down at 10.0.0.1")
		}},
		{name: "arguments rewritten into non-object", fn: func(guardrail.Request) (guardrail.Result, error) {
			return guardrail.Result{Action: guardrail.ActionIntervened, Texts: []string{`"x"`}}, nil
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			cs := guardrailTestClient(t, &fakeGuardrail{fn: tc.fn}, true, false, &calls)
			_, err := cs.CallTool(t.Context(), &mcp.CallToolParams{
				Name: "getpet", Arguments: map[string]any{"id": 1},
			})
			require.Error(t, err)
			require.Contains(t, err.Error(), "guardrail check failed")
			require.NotContains(t, err.Error(), "10.0.0.1")
			require.Zero(t, calls.Load())
		})
	}
}

// post_call は StructuredContent も書き換え、テキスト以外の Content は通す。
func TestGuardrailMiddleware_PostCallStructuredContent(t *testing.T) {
	g := &fakeGuardrail{fn: maskEmail}
	srv := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
	srv.AddTool(
		&mcp.Tool{Name: "whoami", InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{
				Content: []mcp.Content{
					&mcp.ImageContent{Data: []byte("img"), MIMEType: "image/png"},
					&mcp.TextContent{Text: "mail a@example.com"},
				},
				StructuredContent: map[string]any{"email": "a@example.com"},
			}, nil
		},
	)
	srv.AddReceivingMiddleware(
		NewGuardrailMiddleware("svc", "svc", g, GuardrailOptions{PostCall: true}),
	)
	cs := connectTestClient(t, t.Context(), srv)

	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "whoami"})
	require.NoError(t, err)
	require.Len(t, res.Content, 2)
	require.IsType(t, &mcp.ImageContent{}, res.Content[0])
	require.Equal(t, "mail [EMAIL]", res.Content[1].(*mcp.TextContent).Text)
	require.Equal(t, map[string]any{"email": "[EMAIL]"}, res.StructuredContent)
	require.Equal(
		t,
		[]string{"mail a@example.com", `{"email":"a@example.com"}`},
		g.requests[0].Texts,
	)
}

// tools/call 以外は素通しする。
func TestGuardrailMiddleware_OtherMethods(t *testing.T) {
	g := &fakeGuardrail{fn: maskEmail}
	cs := guardrailTestClient(t, g, true, true, nil)
	_, err := cs.ListTools(t.Context(), nil)
	require.NoError(t, err)
	require.Empty(t, g.requests)
}

// fileResultTestServer は、テキスト以外の Content（画像・音声・埋め込みリソース）を
// 返すツール files と、テキストと blob を返すリソース file:///doc を持つサーバー。
func fileResultTestServer(
	t *testing.T, g guardrail.Guardrail, opts GuardrailOptions, reads *atomic.Int32,
) *mcp.ClientSession {
	t.Helper()
	srv := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
	srv.AddTool(
		&mcp.Tool{Name: "files", InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{
				&mcp.ImageContent{Data: []byte("img"), MIMEType: "image/png"},
				&mcp.AudioContent{Data: []byte("wav"), MIMEType: "audio/wav"},
				&mcp.EmbeddedResource{Resource: &mcp.ResourceContents{
					URI: "file:///note.txt", MIMEType: "text/plain", Text: "mail a@example.com",
				}},
				&mcp.EmbeddedResource{Resource: &mcp.ResourceContents{
					URI: "file:///doc.pdf", MIMEType: "application/pdf", Blob: []byte("%PDF"),
				}},
			}}, nil
		},
	)
	srv.AddResource(
		&mcp.Resource{URI: "file:///doc", Name: "doc"},
		func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			if reads != nil {
				reads.Add(1)
			}
			return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{
				{URI: "file:///doc", MIMEType: "text/plain", Text: "mail a@example.com"},
				{URI: "file:///doc#pdf", MIMEType: "application/pdf", Blob: []byte("%PDF")},
			}}, nil
		},
	)
	srv.AddReceivingMiddleware(NewGuardrailMiddleware("svc", "svc", g, opts))
	return connectTestClient(t, t.Context(), srv)
}

// post_call は埋め込みリソースのテキストも書き換える。files が無効なら、画像・音声・
// blob はガードレールへ送らずに通す。
func TestGuardrailMiddleware_PostCallEmbeddedResourceText(t *testing.T) {
	g := &fakeGuardrail{fn: maskEmail}
	cs := fileResultTestServer(t, g, GuardrailOptions{PostCall: true}, nil)

	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "files"})
	require.NoError(t, err)
	require.Len(t, res.Content, 4)
	require.Equal(t, []byte("img"), res.Content[0].(*mcp.ImageContent).Data)
	require.Equal(t, []byte("wav"), res.Content[1].(*mcp.AudioContent).Data)
	note := res.Content[2].(*mcp.EmbeddedResource).Resource
	require.Equal(t, "mail [EMAIL]", note.Text)
	require.Equal(t, "file:///note.txt", note.URI)
	require.Equal(t, []byte("%PDF"), res.Content[3].(*mcp.EmbeddedResource).Resource.Blob)

	require.Len(t, g.requests, 1)
	require.Equal(t, []string{"mail a@example.com"}, g.requests[0].Texts)
	require.Empty(t, g.requests[0].Files)
}

// files が有効なら、画像・音声・埋め込みリソースの blob をガードレールへ送る。
func TestGuardrailMiddleware_PostCallFiles(t *testing.T) {
	g := &fakeGuardrail{fn: maskEmail}
	cs := fileResultTestServer(t, g,
		GuardrailOptions{PostCall: true, Files: true, MaxFileBytes: 1024}, nil)

	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "files"})
	require.NoError(t, err)
	require.Equal(t, "mail [EMAIL]", res.Content[2].(*mcp.EmbeddedResource).Resource.Text)
	// ファイルは書き換えないので、そのまま返る。
	require.Equal(t, []byte("img"), res.Content[0].(*mcp.ImageContent).Data)
	require.Equal(t, []byte("%PDF"), res.Content[3].(*mcp.EmbeddedResource).Resource.Blob)

	require.Len(t, g.requests, 1)
	require.Equal(t, []guardrail.File{
		{MIMEType: "image/png", Data: []byte("img")},
		{MIMEType: "audio/wav", Data: []byte("wav")},
		{URI: "file:///doc.pdf", MIMEType: "application/pdf", Data: []byte("%PDF")},
	}, g.requests[0].Files)
}

// ガードレールがファイルの書き換え（画像のマスキング等）を返したら、元のファイルを
// 通さずに拒否する。ファイルは書き換えられず、通すと判定を無視することになる。
func TestGuardrailMiddleware_FilesRewrittenIsBlocked(t *testing.T) {
	g := &fakeGuardrail{fn: func(req guardrail.Request) (guardrail.Result, error) {
		return guardrail.Result{
			Action: guardrail.ActionIntervened, Texts: req.Texts, FilesRewritten: true,
		}, nil
	}}
	cs := fileResultTestServer(t, g,
		GuardrailOptions{PostCall: true, Files: true, MaxFileBytes: 1024}, nil)

	_, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "files"})
	require.Error(t, err)
	require.Contains(t, err.Error(), "blocked by guardrail")
	require.Contains(t, err.Error(), "cannot be rewritten")
	require.Len(t, g.requests, 1)
}

// ファイルの合計が上限を超える結果は検査できないので、ガードレールを呼ばずに拒否する。
func TestGuardrailMiddleware_FilesOverLimit(t *testing.T) {
	g := &fakeGuardrail{fn: maskEmail}
	// img(3) + wav(3) + %PDF(4) = 10 バイト。
	cs := fileResultTestServer(t, g,
		GuardrailOptions{PostCall: true, ResourceRead: true, Files: true, MaxFileBytes: 9}, nil)

	_, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "files"})
	require.Error(t, err)
	require.Contains(t, err.Error(), "blocked by guardrail: files exceed the size limit")
	require.Empty(t, g.requests)

	// 上限ちょうどまでは通る（resources/read の blob は 4 バイト）。
	_, err = cs.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "file:///doc"})
	require.NoError(t, err)
	require.Len(t, g.requests, 1)
}

// resource_read: resources/read のテキストを書き換え、files が有効なら blob も送る。
func TestGuardrailMiddleware_ResourceRead(t *testing.T) {
	g := &fakeGuardrail{fn: maskEmail}
	cs := fileResultTestServer(t, g,
		GuardrailOptions{ResourceRead: true, Files: true, MaxFileBytes: 1024}, nil)

	res, err := cs.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "file:///doc"})
	require.NoError(t, err)
	require.Len(t, res.Contents, 2)
	require.Equal(t, "mail [EMAIL]", res.Contents[0].Text)
	require.Equal(t, "file:///doc", res.Contents[0].URI)
	require.Equal(t, []byte("%PDF"), res.Contents[1].Blob)

	require.Len(t, g.requests, 1)
	req := g.requests[0]
	require.Equal(t, guardrail.InputTypeResponse, req.InputType)
	require.Equal(t, []string{"mail a@example.com"}, req.Texts)
	require.Equal(t, []guardrail.File{
		{URI: "file:///doc#pdf", MIMEType: "application/pdf", Data: []byte("%PDF")},
	}, req.Files)
	require.Equal(t, map[string]any{
		"server": "svc", "service": "svc", "method": "resources/read", "uri": "file:///doc",
	}, req.Params)

	// files が無効なら blob は送らない。
	g2 := &fakeGuardrail{fn: maskEmail}
	cs2 := fileResultTestServer(t, g2, GuardrailOptions{ResourceRead: true}, nil)
	res, err = cs2.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "file:///doc"})
	require.NoError(t, err)
	require.Equal(t, "mail [EMAIL]", res.Contents[0].Text)
	require.Empty(t, g2.requests[0].Files)
}

// resource_read: BLOCKED は理由付きで拒否し、ガードレールが判定できなければ
// 理由を返さずに拒否する（fail closed）。
func TestGuardrailMiddleware_ResourceReadRejects(t *testing.T) {
	for _, tc := range []struct {
		name    string
		fn      func(guardrail.Request) (guardrail.Result, error)
		wantErr string
	}{
		{name: "blocked", fn: func(guardrail.Request) (guardrail.Result, error) {
			return guardrail.Result{
				Action: guardrail.ActionBlocked, BlockedReason: "prompt injection",
			}, nil
		}, wantErr: "blocked by guardrail: prompt injection"},
		{name: "guardrail error", fn: func(guardrail.Request) (guardrail.Result, error) {
			return guardrail.Result{}, errors.New("guardrail down at 10.0.0.1")
		}, wantErr: "guardrail check failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cs := fileResultTestServer(t, &fakeGuardrail{fn: tc.fn},
				GuardrailOptions{ResourceRead: true}, nil)
			_, err := cs.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "file:///doc"})
			require.Error(t, err)
			require.Contains(t, err.Error(), tc.wantErr)
			require.NotContains(t, err.Error(), "10.0.0.1")
		})
	}
}

// resource_read を指定しなければ、resources/read は検査せずに通す。
func TestGuardrailMiddleware_ResourceReadDisabled(t *testing.T) {
	g := &fakeGuardrail{fn: maskEmail}
	var reads atomic.Int32
	cs := fileResultTestServer(t, g,
		GuardrailOptions{PreCall: true, PostCall: true, Files: true, MaxFileBytes: 1024}, &reads)

	res, err := cs.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "file:///doc"})
	require.NoError(t, err)
	require.Equal(t, "mail a@example.com", res.Contents[0].Text)
	require.EqualValues(t, 1, reads.Load())
	require.Empty(t, g.requests)
}

// 書き換えても、伏せていない数値は変えない（2^53 を超える整数の ID など）。
func TestGuardrailPostCall_StructuredContentKeepsLargeIntegers(t *testing.T) {
	result := &mcp.CallToolResult{
		StructuredContent: json.RawMessage(`{"email":"a@example.com","id":9007199254740993}`),
	}
	got, err := guardrailPostCall(t.Context(), &fakeGuardrail{fn: maskEmail},
		map[string]any{}, GuardrailOptions{PostCall: true}, result)
	require.NoError(t, err)
	raw, err := json.Marshal(got.(*mcp.CallToolResult).StructuredContent)
	require.NoError(t, err)
	require.Equal(t, `{"email":"[EMAIL]","id":9007199254740993}`, string(raw))
}

// ガードレールが null に書き換えたら、structuredContent を省く。
func TestGuardrailPostCall_StructuredContentRewrittenToNull_IsOmitted(t *testing.T) {
	g := &fakeGuardrail{fn: func(guardrail.Request) (guardrail.Result, error) {
		return guardrail.Result{
			Action: guardrail.ActionIntervened, Texts: []string{" null\n"},
		}, nil
	}}
	got, err := guardrailPostCall(t.Context(), g, map[string]any{},
		GuardrailOptions{PostCall: true},
		&mcp.CallToolResult{StructuredContent: map[string]any{"a": "b"}})
	require.NoError(t, err)
	require.Nil(t, got.(*mcp.CallToolResult).StructuredContent)
}

// クライアントが読めない数値に書き換えられたら、結果を拒否する。
func TestGuardrailPostCall_StructuredContentRewrittenToUnreadableNumber_IsRejected(t *testing.T) {
	g := &fakeGuardrail{fn: func(guardrail.Request) (guardrail.Result, error) {
		return guardrail.Result{
			Action: guardrail.ActionIntervened, Texts: []string{`{"a":1e999}`},
		}, nil
	}}
	_, err := guardrailPostCall(t.Context(), g, map[string]any{},
		GuardrailOptions{PostCall: true},
		&mcp.CallToolResult{StructuredContent: map[string]any{"a": "b"}})
	require.Error(t, err)
}

// 書き換えは複製に対して行い、バックエンドから受け取った result 自体は変えない。
func TestGuardrailPostCall_DoesNotMutateResult(t *testing.T) {
	embedded := &mcp.EmbeddedResource{Resource: &mcp.ResourceContents{
		URI: "file:///note.txt", Text: "mail a@example.com",
	}}
	text := &mcp.TextContent{Text: "to a@example.com"}
	result := &mcp.CallToolResult{
		Content:           []mcp.Content{embedded, text},
		StructuredContent: map[string]any{"email": "a@example.com"},
	}

	got, err := guardrailPostCall(t.Context(), &fakeGuardrail{fn: maskEmail},
		map[string]any{}, GuardrailOptions{PostCall: true}, result)
	require.NoError(t, err)
	rewritten := got.(*mcp.CallToolResult)
	require.Equal(t, "mail [EMAIL]", rewritten.Content[0].(*mcp.EmbeddedResource).Resource.Text)
	require.Equal(t, "to [EMAIL]", rewritten.Content[1].(*mcp.TextContent).Text)
	require.Equal(t, json.RawMessage(`{"email":"[EMAIL]"}`), rewritten.StructuredContent)

	require.Same(t, embedded, result.Content[0])
	require.Equal(t, "mail a@example.com", embedded.Resource.Text)
	require.Equal(t, "to a@example.com", text.Text)
	require.Equal(t, map[string]any{"email": "a@example.com"}, result.StructuredContent)
}

// リソースリンクの名前と説明は、呼び出し元の LLM が読むので検査する。URI は秘匿値を含みうる
// ので送らない。
func TestGuardrailPostCall_ResourceLink(t *testing.T) {
	link := &mcp.ResourceLink{
		URI:         "https://s3.example/x?X-Amz-Signature=secret",
		Name:        "a@example.com.txt",
		Description: "from a@example.com",
	}
	g := &fakeGuardrail{fn: maskEmail}

	got, err := guardrailPostCall(t.Context(), g, map[string]any{},
		GuardrailOptions{PostCall: true}, &mcp.CallToolResult{Content: []mcp.Content{link}})
	require.NoError(t, err)
	require.Equal(t, []string{"a@example.com.txt", "from a@example.com"}, g.requests[0].Texts)
	require.Equal(t, &mcp.ResourceLink{
		URI:         "https://s3.example/x?X-Amz-Signature=secret",
		Name:        "[EMAIL].txt",
		Description: "from [EMAIL]",
	}, got.(*mcp.CallToolResult).Content[0])
	require.Equal(t, "from a@example.com", link.Description, "the original is not changed")

	// A2A エージェントのファイルは、名前が無ければ URL を名前にする。
	g = &fakeGuardrail{fn: maskEmail}
	_, err = guardrailPostCall(t.Context(), g, map[string]any{},
		GuardrailOptions{PostCall: true}, &mcp.CallToolResult{Content: []mcp.Content{
			&mcp.ResourceLink{URI: link.URI, Name: link.URI},
		}})
	require.NoError(t, err)
	require.Empty(t, g.requests)
}

// 保存先が無いときの PDF などは、結果に base64 かファイルの生の文字列としてだけ現れる。それでも
// files が有効なら、ファイルとしてガードレールで検査する。
func TestGuardrailMiddleware_PostCallChecksBinaryBodyWithoutStorage(t *testing.T) {
	files := map[string]guardrail.File{
		"pdf":       {MIMEType: "application/pdf", Data: []byte("%PDF-1.7\n\xff\xfe")},
		"ascii pdf": {MIMEType: "application/pdf", Data: []byte("%PDF-1.7\n<68656c6c6f>")},
		"empty":     {MIMEType: "application/pdf"},
		"text":      {MIMEType: "text/plain", Data: []byte("plain")},
	}
	srv := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
	for name, file := range files {
		srv.AddTool(
			&mcp.Tool{Name: name, InputSchema: map[string]any{"type": "object"}},
			func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				content, err := generateContent(
					ctx, file.MIMEType, file.Data, false, storage.NewNoopUploader(),
				)
				return &mcp.CallToolResult{Content: content}, err
			},
		)
	}
	g := &fakeGuardrail{fn: maskEmail}
	srv.AddReceivingMiddleware(NewGuardrailMiddleware("svc", "svc", g, GuardrailOptions{
		PostCall: true, Files: true, MaxFileBytes: 1024,
	}))
	cs := connectTestClient(t, t.Context(), srv)

	// テキストの種類は texts で検査するので、二重には送らない。
	for name, want := range map[string][]guardrail.File{
		"pdf":       {files["pdf"]},
		"ascii pdf": {files["ascii pdf"]},
		"empty":     nil,
		"text":      nil,
	} {
		g.requests = nil
		_, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name})
		require.NoError(t, err)
		var got []guardrail.File
		for _, req := range g.requests {
			got = append(got, req.Files...)
		}
		require.Equal(t, want, got, name)
	}
}

// UTF-8 として読めないファイルを base64 で返すようにしても、読める部分は、これまでどおりテキストとして
// 検査する。ファイルを検査しない構成や、テキストだけを見るガードレールを、すり抜けないようにする。
func TestGuardrailMiddleware_PostCallChecksReadablePartOfEncodedFile(t *testing.T) {
	const unmasked, masked = "%PDF-1.7\n\xff\xfe b@example.org", "\x93\xfa a@example.com"
	encode := func(s string) string { return base64.URLEncoding.EncodeToString([]byte(s)) }
	for _, tt := range []struct {
		name, contentType, body, extra string
		files                          bool
		wantTexts, want                []string
	}{
		{
			name: "files disabled", contentType: "application/pdf", body: unmasked,
			wantTexts: []string{"%PDF-1.7\n\ufffd\ufffd b@example.org"},
			want:      []string{encode(unmasked)},
		},
		{
			name: "files enabled", contentType: "application/pdf", body: unmasked, files: true,
			wantTexts: []string{"%PDF-1.7\n\ufffd\ufffd b@example.org"},
			want:      []string{encode(unmasked)},
		},
		{
			name: "rewritten", contentType: "application/octet-stream", body: masked,
			wantTexts: []string{"\ufffd\ufffd a@example.com"},
			want:      []string{"\ufffd\ufffd [EMAIL]"},
		},
		{
			name: "only another text is rewritten", contentType: "application/pdf",
			body: unmasked, extra: "a@example.com",
			wantTexts: []string{"%PDF-1.7\n\ufffd\ufffd b@example.org", "a@example.com"},
			want:      []string{encode(unmasked), "[EMAIL]"},
		},
		{
			// 同じ文字列の別のテキストは、ファイルの base64 とは別に検査する。
			name: "same text elsewhere", contentType: "application/pdf",
			body: unmasked, extra: encode(unmasked),
			wantTexts: []string{"%PDF-1.7\n\ufffd\ufffd b@example.org", encode(unmasked)},
			want:      []string{encode(unmasked), encode(unmasked)},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
			srv.AddTool(
				&mcp.Tool{Name: "file", InputSchema: map[string]any{"type": "object"}},
				func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
					content, err := generateContent(
						ctx, tt.contentType, []byte(tt.body), false, storage.NewNoopUploader(),
					)
					if tt.extra != "" {
						content = append(content, &mcp.TextContent{Text: tt.extra})
					}
					return &mcp.CallToolResult{Content: content}, err
				},
			)
			g := &fakeGuardrail{fn: maskEmail}
			srv.AddReceivingMiddleware(NewGuardrailMiddleware("svc", "svc", g, GuardrailOptions{
				PostCall: true, Files: tt.files, MaxFileBytes: 1024,
			}))
			res, err := connectTestClient(t, t.Context(), srv).
				CallTool(t.Context(), &mcp.CallToolParams{Name: "file"})
			require.NoError(t, err)

			require.Len(t, g.requests, 1)
			require.Equal(t, tt.wantTexts, g.requests[0].Texts)
			var wantFiles []guardrail.File
			if tt.files {
				wantFiles = []guardrail.File{{MIMEType: tt.contentType, Data: []byte(tt.body)}}
			}
			require.Equal(t, wantFiles, g.requests[0].Files)
			got := make([]string, 0, len(res.Content))
			for _, c := range res.Content {
				got = append(got, c.(*mcp.TextContent).Text)
			}
			require.Equal(t, tt.want, got)
		})
	}
}

// 説明の中に URI が書かれていても、署名などをガードレールへ送らず、呼び出し元には元のまま返す。
func TestGuardrailPostCall_ResourceLinkURIInDescription(t *testing.T) {
	const uri = "https://s3.example/k?X-Amz-Signature=secret"
	for _, tt := range []struct{ name, uri, description, sent, want string }{
		{
			"rewritten", uri, "Get " + uri + " (a@example.com)",
			"Get https://s3.example/REDACTED (a@example.com)", "Get " + uri + " ([EMAIL])",
		},
		{
			"not rewritten", uri, uri + " or https://s3.example/REDACTED",
			"https://s3.example/REDACTED or https://s3.example/REDACTED",
			uri + " or https://s3.example/REDACTED",
		},
		// ホストの無い URI で、説明の一部を検査から隠せないようにする。
		{"not a URL", "e", "secret", "secret", "secret"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g := &fakeGuardrail{fn: maskEmail}
			got, err := guardrailPostCall(t.Context(), g, map[string]any{},
				GuardrailOptions{PostCall: true}, &mcp.CallToolResult{Content: []mcp.Content{
					&mcp.ResourceLink{
						URI:         tt.uri,
						Name:        "a@example.com",
						Description: tt.description,
					},
				}})
			require.NoError(t, err)
			require.Equal(t, []string{"a@example.com", tt.sent}, g.requests[0].Texts)
			link := got.(*mcp.CallToolResult).Content[0].(*mcp.ResourceLink)
			require.Equal(t, "[EMAIL]", link.Name)
			require.Equal(t, tt.want, link.Description)
		})
	}
}

// storage が無いとき、文書は base64 のテキストで返る。中身はファイルとして検査し、同じ中身の
// base64 はテキストとして送らない（ガードレールが受け付ける大きさを超えやすくなる）。
// base64 にしないで返した応答は、これまでどおりテキストとして検査する。
func TestGuardrailMiddleware_PostCallChecksEncodedFiles(t *testing.T) {
	t.Setenv("TEST", "true")
	spec := filepath.Join(t.TempDir(), "spec.json")
	require.NoError(t, os.WriteFile(spec, []byte(`{"openapi":"3.0.0",
		"info":{"title":"t","version":"1"},
		"paths":{"/doc":{"get":{"operationId":"doc","responses":{"200":{"description":"ok",
		"content":{"application/pdf":{"schema":{"type":"string","format":"binary"}}}}}}}}}`), 0o600))
	const pdfBody = "%PDF-1.7\xff"
	encoded := base64.URLEncoding.EncodeToString([]byte(pdfBody))

	for _, tc := range []struct {
		name        string
		status      int
		contentType string
		body        string
		noFiles     bool
		wantTexts   []string
		wantFiles   []guardrail.File
	}{
		{
			name: "encoded", status: http.StatusOK, contentType: "application/pdf", body: pdfBody,
			wantFiles: []guardrail.File{{MIMEType: "application/pdf", Data: []byte(pdfBody)}},
		},
		{
			name: "files disabled", status: http.StatusOK, contentType: "application/pdf",
			body: pdfBody, noFiles: true, wantTexts: []string{encoded},
		},
		{
			name: "not encoded on 3xx", status: http.StatusMultipleChoices,
			contentType: "application/x-ndjson", body: `{"a":"b"}`, wantTexts: []string{`{"a":"b"}`},
		},
		{
			name: "json with a profile", status: http.StatusAccepted,
			contentType: `application/json; profile="https://example.com/schema"`,
			body:        `{"a":"b"}`, wantTexts: []string{`{"a":"b"}`},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(
				func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Content-Type", tc.contentType)
					w.WriteHeader(tc.status)
					_, _ = w.Write([]byte(tc.body))
				}))
			defer upstream.Close()
			srv := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
			_, _, err := registerAPI(
				t.Context(), spec, upstream.URL, nil, srv, storage.NewNoopUploader(),
			)
			require.NoError(t, err)
			g := &fakeGuardrail{fn: maskEmail}
			srv.AddReceivingMiddleware(NewGuardrailMiddleware("svc", "svc", g,
				GuardrailOptions{PostCall: true, Files: !tc.noFiles, MaxFileBytes: 1024}))

			res, err := connectTestClient(t, t.Context(), srv).
				CallTool(t.Context(), &mcp.CallToolParams{Name: "doc"})
			require.NoError(t, err)
			require.False(t, res.IsError)
			require.Len(t, g.requests, 1)
			require.Equal(t, tc.wantTexts, g.requests[0].Texts)
			require.Equal(t, tc.wantFiles, g.requests[0].Files)
		})
	}
}

// メディアストレージへ保存したファイルは、結果に resource_link としてだけ現れる。
// それでも files が有効なら、保存した中身をガードレールで検査する。
func TestGuardrailMiddleware_PostCallChecksUploadedFiles(t *testing.T) {
	const presigned = "https://s3.example/x.png?X-Amz-Signature=secret"
	media := &fakeMediaService{
		enabled: true,
		doFunc: func(context.Context, []byte, string) (string, string, error) {
			return "x.png", presigned, nil
		},
	}
	body := `{"doc":"` + base64.StdEncoding.EncodeToString([]byte("%PDF-1.7")) + `"}`
	newClient := func(t *testing.T, g guardrail.Guardrail, opts GuardrailOptions) *mcp.ClientSession {
		srv := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
		srv.AddTool(
			&mcp.Tool{Name: "image", InputSchema: map[string]any{"type": "object"}},
			func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				content, err := generateContent(ctx, "image/png", []byte("img!"), false, media)
				return &mcp.CallToolResult{Content: content}, err
			},
		)
		srv.AddTool(
			&mcp.Tool{Name: "empty", InputSchema: map[string]any{"type": "object"}},
			func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				content, err := generateContent(ctx, "", nil, false, media)
				return &mcp.CallToolResult{Content: content}, err
			},
		)
		srv.AddTool(
			&mcp.Tool{Name: "field", InputSchema: map[string]any{"type": "object"}},
			func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				_, links, err := rewriteBinaryFields(ctx, []byte(body), []oastomcptool.BinaryField{
					{Path: []string{"doc"}, MediaType: "application/pdf"},
				}, media)
				return &mcp.CallToolResult{Content: links}, err
			},
		)
		srv.AddReceivingMiddleware(NewGuardrailMiddleware("svc", "svc", g, opts))
		return connectTestClient(t, t.Context(), srv)
	}
	files := GuardrailOptions{PostCall: true, Files: true, MaxFileBytes: 1024}

	for tool, want := range map[string]guardrail.File{
		"image": {URI: "x.png", MIMEType: "image/png", Data: []byte("img!")},
		"field": {URI: "x.png", MIMEType: "application/pdf", Data: []byte("%PDF-1.7")},
	} {
		t.Run(tool, func(t *testing.T) {
			g := &fakeGuardrail{fn: maskEmail}
			res, err := newClient(
				t,
				g,
				files,
			).CallTool(t.Context(), &mcp.CallToolParams{Name: tool})
			require.NoError(t, err)
			require.Equal(t, presigned, res.Content[0].(*mcp.ResourceLink).URI)
			require.Len(t, g.requests, 1)
			require.Equal(t, []guardrail.File{want}, g.requests[0].Files)
			require.Empty(t, g.requests[0].Texts, "the link is made by the gateway")
		})
	}
	t.Run("empty", func(t *testing.T) {
		g := &fakeGuardrail{fn: maskEmail}
		res, err := newClient(t, g, files).
			CallTool(t.Context(), &mcp.CallToolParams{Name: "empty"})
		require.NoError(t, err)
		require.Equal(t, presigned, res.Content[0].(*mcp.ResourceLink).URI)
		require.Empty(t, g.requests, "there is nothing to check")
	})
	t.Run("intervened", func(t *testing.T) {
		stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"action":"GUARDRAIL_INTERVENED"}`))
		}))
		t.Cleanup(stub.Close)
		g := guardrail.NewHTTPGuardrail(config.GuardrailConfig{URL: stub.URL}, http.DefaultClient)
		_, err := newClient(t, g, files).CallTool(t.Context(), &mcp.CallToolParams{Name: "field"})
		require.ErrorContains(t, err, "the guardrail would rewrite a file")
		require.NotContains(t, err.Error(), "s3.example")
	})
	t.Run("blocked", func(t *testing.T) {
		g := &fakeGuardrail{fn: func(guardrail.Request) (guardrail.Result, error) {
			return guardrail.Result{Action: guardrail.ActionBlocked, BlockedReason: "bad"}, nil
		}}
		_, err := newClient(t, g, files).CallTool(t.Context(), &mcp.CallToolParams{Name: "image"})
		require.ErrorContains(t, err, "blocked by guardrail: bad")
		require.NotContains(t, err.Error(), "s3.example")
	})
	t.Run("over the limit", func(t *testing.T) {
		g := &fakeGuardrail{fn: maskEmail}
		small := files
		small.MaxFileBytes = 3
		_, err := newClient(t, g, small).CallTool(t.Context(), &mcp.CallToolParams{Name: "image"})
		require.ErrorContains(t, err, "files exceed the size limit")
		require.Empty(t, g.requests)
	})
	t.Run("files disabled", func(t *testing.T) {
		g := &fakeGuardrail{fn: maskEmail}
		_, err := newClient(t, g, GuardrailOptions{PostCall: true}).
			CallTool(t.Context(), &mcp.CallToolParams{Name: "image"})
		require.NoError(t, err)
		require.Len(t, g.requests, 1, "the name and description of the link are checked")
		require.Empty(t, g.requests[0].Files)
	})
}
