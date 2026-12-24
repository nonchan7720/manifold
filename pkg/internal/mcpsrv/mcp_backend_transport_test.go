package mcpsrv

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/nonchan7720/manifold/pkg/internal/contexts"
	"github.com/stretchr/testify/require"
)

// testConnCounter はテスト用バックエンドが受けた接続の開始・終了数と、リクエスト数。
type testConnCounter struct {
	opened   atomic.Int32
	closed   atomic.Int32
	requests atomic.Int32
}

// newTestMCPHTTPBackend は slow ツールを持つ MCP バックエンドを起動し、
// 接続数を数えるカウンタを返す。
func newTestMCPHTTPBackend(t *testing.T) (*httptest.Server, *testConnCounter) {
	t.Helper()
	srv := mcp.NewServer(&mcp.Implementation{Name: "backend", Version: "0.0.1"}, nil)
	mcp.AddTool(srv, &mcp.Tool{Name: "echo"}, func(
		_ context.Context, _ *mcp.CallToolRequest, _ map[string]any,
	) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil, nil
	})
	mcp.AddTool(srv, &mcp.Tool{Name: "slow"}, func(
		ctx context.Context, _ *mcp.CallToolRequest, _ map[string]any,
	) (*mcp.CallToolResult, any, error) {
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
		}
		return &mcp.CallToolResult{}, nil, nil
	})
	var conns testConnCounter
	handler := mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return srv },
		&mcp.StreamableHTTPOptions{Stateless: true},
	)
	hs := httptest.NewUnstartedServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			conns.requests.Add(1)
			handler.ServeHTTP(w, r)
		},
	))
	hs.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			conns.opened.Add(1)
		}
		if s == http.StateClosed || s == http.StateHijacked {
			conns.closed.Add(1)
		}
	}
	hs.Start()
	t.Cleanup(hs.Close)
	return hs, &conns
}

// countingRoundTripper は、base へ渡したリクエストを数える。
type countingRoundTripper struct {
	base     http.RoundTripper
	requests atomic.Int32
}

func (rt *countingRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	rt.requests.Add(1)
	return rt.base.RoundTrip(req)
}

// TestMCPBackendClient_HTTP_ReusesTransport は、呼び出しを繰り返しても、すべての
// リクエストが共有のトランスポート（コネクションプール）を通ることを検証する。
//
// 新規接続の数では確かめない。共有していても、応答を読み切る前に閉じた接続は再利用されず、
// その回数は負荷によって変わる。
func TestMCPBackendClient_HTTP_ReusesTransport(t *testing.T) {
	hs, conns := newTestMCPHTTPBackend(t)
	c := &MCPBackendClient{name: "b", cfg: &config.Server{
		Transport: config.MCPTransportHTTP,
		URL:       hs.URL,
	}}
	t.Cleanup(c.Close)
	base, _ := c.sharedTransport()
	shared := &countingRoundTripper{base: base}
	c.baseRT = shared

	for range 10 {
		_, err := c.ListTools(t.Context(), nil)
		require.NoError(t, err)
		_, err = c.CallTool(t.Context(), "echo", []byte(`{}`))
		require.NoError(t, err)
	}
	// 送る側を先に数えるので、共有のトランスポートだけを通るなら、届いた数は超えない。
	served := conns.requests.Load()
	require.GreaterOrEqual(t, served, int32(20))
	require.LessOrEqual(t, served, shared.requests.Load())

	after, _ := c.sharedTransport()
	require.Same(t, shared, after)
}

// TestMCPBackendClient_HTTP_CallTimeout は CallTimeout が MCP バックエンド
// 呼び出しに適用されることを検証する。
func TestMCPBackendClient_HTTP_CallTimeout(t *testing.T) {
	hs, _ := newTestMCPHTTPBackend(t)
	c := &MCPBackendClient{name: "b", cfg: &config.Server{
		Transport:   config.MCPTransportHTTP,
		URL:         hs.URL,
		CallTimeout: 200 * time.Millisecond,
	}}
	t.Cleanup(c.Close)

	start := time.Now()
	_, err := c.CallTool(t.Context(), "slow", []byte(`{}`))
	require.Error(t, err)
	require.Less(t, time.Since(start), 3*time.Second)
}

// TestMCPBackendClient_Close_ClosesIdleConnections は Close で共有
// トランスポートのアイドル接続が解放され、以降の接続が拒否されることを検証する。
func TestMCPBackendClient_Close_ClosesIdleConnections(t *testing.T) {
	hs, conns := newTestMCPHTTPBackend(t)
	c := &MCPBackendClient{name: "b", cfg: &config.Server{
		Transport: config.MCPTransportHTTP,
		URL:       hs.URL,
	}}
	_, err := c.ListTools(t.Context(), nil)
	require.NoError(t, err)
	require.NotNil(t, c.baseTransport)
	// ListTools の接続は、応答を読み切る前に閉じると再利用されずに終わる。応答を読み切って、
	// アイドル接続が必ず 1 本ある状態にする。
	base, _ := c.sharedTransport()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, hs.URL, nil)
	require.NoError(t, err)
	resp, err := base.RoundTrip(req)
	require.NoError(t, err)
	_, err = io.Copy(io.Discard, resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Positive(
		t,
		conns.opened.Load()-conns.closed.Load(),
		"keep-alive connection should stay open",
	)

	c.Close()
	// アイドル接続がクライアント側から閉じられ、サーバー側でも終了が観測される。
	require.Eventually(t, func() bool {
		return conns.opened.Load() == conns.closed.Load()
	}, 3*time.Second, 10*time.Millisecond)
	_, err = c.ListTools(t.Context(), nil)
	require.Error(t, err)
}

// TestMCPBackendClient_Stdio_ProcessDetachedFromRequestCtx は、stdio の
// プロセスが接続時のリクエスト ctx のキャンセルで kill されないことを検証する。
func TestMCPBackendClient_Stdio_ProcessDetachedFromRequestCtx(t *testing.T) {
	c := &MCPBackendClient{name: "s", cfg: &config.Server{
		Transport: config.MCPTransportStdio,
		Command:   "sleep",
		Args:      []string{"30"},
	}}
	ctx, cancel := context.WithCancel(t.Context())
	tr, err := c.buildTransport(ctx)
	require.NoError(t, err)
	cancel()

	cmd := tr.(*mcp.CommandTransport).Command //nolint: forcetypeassert
	require.NoError(t, cmd.Start())
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	t.Cleanup(func() { _ = cmd.Process.Kill(); <-done })
	select {
	case <-done:
		t.Fatal("process was killed by request context cancellation")
	case <-time.After(300 * time.Millisecond):
	}
}

// lastAuth はハンドラのゴルーチンが書き、テストが読む Authorization を保持する。
type lastAuth struct {
	mu sync.Mutex
	v  string
}

func (a *lastAuth) set(v string) { a.mu.Lock(); a.v = v; a.mu.Unlock() }

func (a *lastAuth) get() string { a.mu.Lock(); defer a.mu.Unlock(); return a.v }

// newTestMCPHTTPBackendWithAuth は、受けた最後のリクエストの Authorization を
// auth に記録する MCP バックエンドを起動する。
func newTestMCPHTTPBackendWithAuth(
	t *testing.T,
	auth *lastAuth,
) (*httptest.Server, *testConnCounter) {
	t.Helper()
	srv := mcp.NewServer(&mcp.Implementation{Name: "backend", Version: "0.0.1"}, nil)
	mcp.AddTool(srv, &mcp.Tool{Name: "echo"}, func(
		_ context.Context, _ *mcp.CallToolRequest, _ map[string]any,
	) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{}, nil, nil
	})
	h := mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return srv },
		&mcp.StreamableHTTPOptions{Stateless: true},
	)
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth.set(r.Header.Get("Authorization"))
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(hs.Close)
	return hs, &testConnCounter{}
}

// forwardCallerToken: 呼び出し元のトークンが http バックエンドへ届き、
// headers の Authorization より優先され、トークンが空なら headers の値が残る。
func TestMCPBackendClient_ForwardCallerToken(t *testing.T) {
	t.Setenv("TEST", "true")
	var gotAuth lastAuth
	hs, _ := newTestMCPHTTPBackendWithAuth(t, &gotAuth)
	c := &MCPBackendClient{name: "b", cfg: &config.Server{
		Transport:          config.MCPTransportHTTP,
		URL:                hs.URL,
		ForwardCallerToken: true,
		ExtraHeaders:       map[string]string{"Authorization": "Bearer fixed"},
	}}
	t.Cleanup(c.Close)

	ctx := contexts.ToRequestAuthHeader(t.Context(), "Bearer caller")
	_, err := c.ListTools(ctx, nil)
	require.NoError(t, err)
	require.Equal(t, "Bearer caller", gotAuth.get())

	_, err = c.ListTools(t.Context(), nil)
	require.NoError(t, err)
	require.Equal(t, "Bearer fixed", gotAuth.get())
}
