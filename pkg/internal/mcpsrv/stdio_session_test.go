package mcpsrv

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonchan7720/manifold/pkg/config"
	domainedge "github.com/nonchan7720/manifold/pkg/domain/edge"
	"github.com/nonchan7720/manifold/pkg/infrastructure/storage"
	"github.com/nonchan7720/manifold/pkg/services/agentaffinity"
	"github.com/stretchr/testify/require"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

// stdioTestServerEnv が "1" のとき、テストバイナリは TestMain から
// runStdioTestServerIfRequested に入り、状態を持つ stdio MCP サーバーとして
// 振る舞う（stdio バックエンドのテスト用に自分自身を子プロセスとして起動する）。
const stdioTestServerEnv = "MANIFOLD_MCPSRV_TEST_STDIO_SERVER"

// runStdioTestServerIfRequested は、プロセスごとにカウンタを持つ stdio MCP
// サーバーを動かして終了する。環境変数が無ければ何もしない。
//
//   - increment: プロセス内のカウンタを 1 増やして値を返す（状態の確認用）
//   - sleep: ms ミリ秒待ってから返す（処理中の呼び出しの確認用）
//   - spawn: 子プロセス（sleep）を起動して pid を返す（プロセスツリーの停止の確認用）
//   - tmpdir: 一時ディレクトリにファイルを書いてそのパスを返す
//   - exit: プロセスを終了する（プロセスが落ちた場合の確認用）
func runStdioTestServerIfRequested() {
	if os.Getenv(stdioTestServerEnv) != "1" {
		return
	}
	srv := mcp.NewServer(&mcp.Implementation{Name: "stateful", Version: "0.0.1"}, nil)
	var count atomic.Int64
	text := func(s string) *mcp.CallToolResult {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: s}}}
	}
	mcp.AddTool(srv, &mcp.Tool{Name: "increment"},
		func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
			return text(strconv.FormatInt(count.Add(1), 10)), nil, nil
		})
	type sleepIn struct {
		MS int `json:"ms"`
	}
	mcp.AddTool(
		srv,
		&mcp.Tool{Name: "sleep"},
		func(_ context.Context, _ *mcp.CallToolRequest, in sleepIn) (*mcp.CallToolResult, any, error) {
			time.Sleep(time.Duration(in.MS) * time.Millisecond)
			return text("slept"), nil, nil
		},
	)
	mcp.AddTool(
		srv,
		&mcp.Tool{Name: "spawn"},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
			// 呼び出しの終了で止めない（stdio バックエンドの停止で止まることを確かめる）
			child := exec.CommandContext(context.WithoutCancel(ctx), "sleep", "300")
			if err := child.Start(); err != nil {
				return nil, nil, err
			}
			return text(strconv.Itoa(child.Process.Pid)), nil, nil
		},
	)
	mcp.AddTool(srv, &mcp.Tool{Name: "tmpdir"},
		func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
			dir := os.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "state"), []byte("x"), 0o600); err != nil {
				return nil, nil, err
			}
			return text(dir), nil, nil
		})
	mcp.AddTool(srv, &mcp.Tool{Name: "exit"},
		func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
			os.Exit(0)
			return nil, nil, nil
		})
	_ = srv.Run(context.Background(), &mcp.StdioTransport{})
	os.Exit(0)
}

// newStdioTestServerConfig は、このテストバイナリ自身を stdio MCP サーバーとして
// 起動する設定を返す。session が nil なら shared スコープ。
func newStdioTestServerConfig(name string, session *config.StdioSession) *config.Server {
	return &config.Server{
		Name:      name,
		Transport: config.MCPTransportStdio,
		Command:   os.Args[0],
		Args:      []string{"-test.run=^$"},
		Env:       map[string]string{stdioTestServerEnv: "1"},
		Session:   session,
	}
}

type stdioTestClient struct {
	*MCPBackendClient
	reader *sdkmetric.ManualReader
}

type stdioTestClientOption func(*MCPBackendClient)

func withGatewayLimit(l *processLimiter) stdioTestClientOption {
	return func(c *MCPBackendClient) { c.gatewayLimit = l }
}

func newAgentStdioTestClient(
	t *testing.T, session *config.StdioSession, opts ...stdioTestClientOption,
) *stdioTestClient {
	t.Helper()
	if session == nil {
		session = &config.StdioSession{}
	}
	if session.Scope == "" {
		session.Scope = config.StdioSessionScopeAgent
	}
	if session.Scope == config.StdioSessionScopeAgent && session.Identity == "" {
		session.Identity = "agents"
	}
	reader := sdkmetric.NewManualReader()
	c := &MCPBackendClient{
		name:    "stateful",
		cfg:     newStdioTestServerConfig("stateful", session),
		metrics: newStdioMetrics(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))),
	}
	if session.Scope == config.StdioSessionScopeAgent {
		c.serverLimit = newProcessLimiter(session.MaxProcesses)
	}
	for _, opt := range opts {
		opt(c)
	}
	t.Cleanup(c.Close)
	return &stdioTestClient{MCPBackendClient: c, reader: reader}
}

// metricValue は名前と属性（server / limit）で絞ったデータポイントの値を返す。
func (c *stdioTestClient) metricValue(t *testing.T, name, limit string) int64 {
	t.Helper()
	var rm metricdata.ResourceMetrics
	require.NoError(t, c.reader.Collect(t.Context(), &rm))
	var total int64
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != name {
				continue
			}
			d, ok := m.Data.(metricdata.Sum[int64])
			require.True(t, ok)
			for _, dp := range d.DataPoints {
				server, _ := dp.Attributes.Value("server")
				require.Equal(t, c.name, server.AsString())
				if l, ok := dp.Attributes.Value("limit"); ok && l.AsString() != limit {
					continue
				}
				total += dp.Value
			}
		}
	}
	return total
}

func (c *stdioTestClient) processes(t *testing.T) int64 {
	return c.metricValue(t, "manifold.stdio.processes", "")
}

func agentCtx(t *testing.T, agent string) context.Context {
	t.Helper()
	return domainedge.WithIdentityKey(t.Context(), domainedge.IdentityKey("agents:"+agent))
}

func stdioResultText(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	require.NotNil(t, res)
	require.False(t, res.IsError)
	require.Len(t, res.Content, 1)
	tc, ok := res.Content[0].(*mcp.TextContent)
	require.True(t, ok)
	return tc.Text
}

func (c *stdioTestClient) increment(t *testing.T, ctx context.Context) string {
	t.Helper()
	res, err := c.CallTool(ctx, "increment", json.RawMessage(`{}`))
	require.NoError(t, err)
	return stdioResultText(t, res)
}

func TestMCPBackendClient_AgentScope_IsolatesStatePerAgent(t *testing.T) {
	c := newAgentStdioTestClient(t, nil)
	a, b := agentCtx(t, "a"), agentCtx(t, "b")

	require.Equal(t, "1", c.increment(t, a))
	require.Equal(t, "2", c.increment(t, a))
	// 別のエージェントは別のプロセスなので、カウンタを共有しない
	require.Equal(t, "1", c.increment(t, b))
	require.Equal(t, "3", c.increment(t, a))
	require.Equal(t, "2", c.increment(t, b))
	require.Equal(t, int64(2), c.processes(t))
	require.False(t, c.IsPersistent(), "agent scope must not be pre-connected per request")
}

func TestMCPBackendClient_SharedScope_SharesStateAcrossAgents(t *testing.T) {
	c := newAgentStdioTestClient(t, &config.StdioSession{Scope: config.StdioSessionScopeShared})

	require.Equal(t, "1", c.increment(t, agentCtx(t, "a")))
	require.Equal(t, "2", c.increment(t, agentCtx(t, "b")))
	require.Equal(t, "3", c.increment(t, t.Context()))
	require.Equal(t, int64(1), c.processes(t))
	require.True(t, c.IsPersistent())
}

func TestMCPBackendClient_AgentScope_RejectsUnresolvedIdentity(t *testing.T) {
	c := newAgentStdioTestClient(t, nil)

	_, err := c.CallTool(t.Context(), "increment", json.RawMessage(`{}`))
	require.ErrorContains(t, err, "agent identity is not resolved")
	_, err = c.ListTools(t.Context(), nil)
	require.ErrorContains(t, err, "agent identity is not resolved")
	require.Equal(t, int64(0), c.processes(t))
}

func TestMCPBackendClient_AgentScope_ServerProcessLimit(t *testing.T) {
	c := newAgentStdioTestClient(t, &config.StdioSession{MaxProcesses: 1})
	var released []string
	withRelease := func(agent string) context.Context {
		return agentaffinity.WithOwnershipRelease(agentCtx(t, agent), func(context.Context) {
			released = append(released, agent)
		})
	}

	require.Equal(t, "1", c.increment(t, withRelease("a")))
	_, err := c.CallTool(withRelease("b"), "increment", json.RawMessage(`{}`))
	require.ErrorIs(t, err, ErrProcessLimitReached)
	require.ErrorContains(t, err, "server limit: 1")
	// 複数レプリカでは、起動できなかったエージェントの持ち主を手放す
	// （次のリクエストを空きのある Pod が受けられるように）
	require.Equal(t, []string{"b"}, released)
	// 上限に達しても、既に動いているエージェントのプロセスは止めない
	require.Equal(t, "2", c.increment(t, agentCtx(t, "a")))
	require.Equal(t, int64(1), c.processes(t))
	require.Equal(t, int64(1), c.metricValue(t, "manifold.stdio.process_rejections", "server"))
}

func TestMCPBackendClient_GatewayProcessLimit_SharedAcrossServers(t *testing.T) {
	gateway := newProcessLimiter(1)
	shared := newAgentStdioTestClient(t,
		&config.StdioSession{Scope: config.StdioSessionScopeShared}, withGatewayLimit(gateway))
	agent := newAgentStdioTestClient(t, nil, withGatewayLimit(gateway))

	require.Equal(t, "1", shared.increment(t, t.Context()))
	_, err := agent.CallTool(agentCtx(t, "a"), "increment", json.RawMessage(`{}`))
	require.ErrorIs(t, err, ErrProcessLimitReached)
	require.ErrorContains(t, err, "gateway limit: 1")
	require.Equal(t, int64(1), agent.metricValue(t, "manifold.stdio.process_rejections", "gateway"))

	// 枠が空けば起動できる
	shared.Close()
	require.Equal(t, "1", agent.increment(t, agentCtx(t, "a")))
}

func TestMCPBackendClient_AgentScope_ReapsIdleSessions(t *testing.T) {
	c := newAgentStdioTestClient(t, &config.StdioSession{
		MaxProcesses: 1,
		IdleTimeout:  100 * time.Millisecond,
	})
	c.reapInterval = 10 * time.Millisecond

	require.Equal(t, "1", c.increment(t, agentCtx(t, "a")))
	require.Equal(t, "2", c.increment(t, agentCtx(t, "a")))
	require.Eventually(t, func() bool { return c.processes(t) == 0 },
		5*time.Second, 10*time.Millisecond, "idle process should be reaped")

	// 回収で枠が空くので、別のエージェントが起動できる。回収されたエージェントは
	// 新しいプロセスで最初からやり直す。
	require.Equal(t, "1", c.increment(t, agentCtx(t, "b")))
	require.Eventually(t, func() bool { return c.processes(t) == 0 },
		5*time.Second, 10*time.Millisecond)
	require.Equal(t, "1", c.increment(t, agentCtx(t, "a")))
}

func TestMCPBackendClient_AgentScope_DoesNotReapInflightSession(t *testing.T) {
	c := newAgentStdioTestClient(t, &config.StdioSession{IdleTimeout: 50 * time.Millisecond})
	c.reapInterval = 10 * time.Millisecond
	a := agentCtx(t, "a")

	require.Equal(t, "1", c.increment(t, a))
	// アイドル時間より長い呼び出しの途中で回収されない
	res, err := c.CallTool(a, "sleep", json.RawMessage(`{"ms":300}`))
	require.NoError(t, err)
	require.Equal(t, "slept", stdioResultText(t, res))
}

func TestMCPBackendClient_AgentScope_ProcessExitReleasesSlot(t *testing.T) {
	c := newAgentStdioTestClient(t, &config.StdioSession{MaxProcesses: 1})

	require.Equal(t, "1", c.increment(t, agentCtx(t, "a")))
	_, err := c.CallTool(agentCtx(t, "a"), "exit", json.RawMessage(`{}`))
	require.Error(t, err)
	// プロセスが落ちたら、次の呼び出しを待たずに枠を返す
	require.Eventually(t, func() bool { return c.processes(t) == 0 },
		5*time.Second, 10*time.Millisecond, "exited process should release its slot")
	require.Equal(t, "1", c.increment(t, agentCtx(t, "b")))
}

func TestMCPBackendClient_AgentScope_CatalogUsesDedicatedSession(t *testing.T) {
	c := newAgentStdioTestClient(t, nil)

	// /mcp/list はエージェントに紐づかないので、identity が無くても引ける
	infos, err := c.ListToolInfos(t.Context())
	require.NoError(t, err)
	names := make([]string, 0, len(infos))
	for _, info := range infos {
		names = append(names, info.Name)
	}
	require.ElementsMatch(t, []string{"increment", "sleep", "spawn", "tmpdir", "exit"}, names)
	// カタログ用のセッションはエージェントのセッションと状態を共有しない
	require.Equal(t, "1", c.increment(t, agentCtx(t, "a")))
}

func TestMCPBackendClient_AgentScope_CloseTerminatesAllProcesses(t *testing.T) {
	c := newAgentStdioTestClient(t, nil)

	require.Equal(t, "1", c.increment(t, agentCtx(t, "a")))
	require.Equal(t, "1", c.increment(t, agentCtx(t, "b")))
	require.Equal(t, int64(2), c.processes(t))

	c.Close()
	require.Equal(t, int64(0), c.processes(t))
	_, err := c.CallTool(agentCtx(t, "a"), "increment", json.RawMessage(`{}`))
	require.ErrorContains(t, err, "client closed")
	// 2 回目の Close は何もしない
	require.NotPanics(t, c.Close)
}

func TestMCPBackendClient_AgentScope_ConcurrentFirstCallsStartOneProcess(t *testing.T) {
	c := newAgentStdioTestClient(t, nil)
	a := agentCtx(t, "a")

	const callers = 8
	errs := make(chan error, callers)
	for range callers {
		go func() {
			_, err := c.CallTool(a, "increment", json.RawMessage(`{}`))
			errs <- err
		}()
	}
	for range callers {
		require.NoError(t, <-errs)
	}
	require.Equal(t, int64(1), c.processes(t))
	require.Equal(t, strconv.Itoa(callers+1), c.increment(t, a))
}

// TestMCPServer_AgentScopedStdio_ServedOverHTTP は、下流の Streamable HTTP
// （Stateless）経由でも、リクエストの ctx に載せた identityKey ごとに別の
// プロセスへ振り分けられることを確認する（mcpAuthMiddleware が載せる ctx が
// SDK のハンドラまで届くこと）。
func TestMCPServer_AgentScopedStdio_ServedOverHTTP(t *testing.T) {
	servers := config.Servers{
		"stateful": newStdioTestServerConfig("stateful", &config.StdioSession{
			Scope:    config.StdioSessionScopeAgent,
			Identity: "agents",
		}),
	}
	u, _ := url.Parse("https://example.com")
	s := NewMCPServer(servers, storage.NewContentManagementService(u, storage.NewNoopUploader()),
		WithStdioConfig(config.StdioGatewayConfig{MaxProcesses: 2}))
	require.NoError(t, s.Init(t.Context()))
	t.Cleanup(s.Close)
	gwSrv, err := s.Server("stateful")
	require.NoError(t, err)

	handler := mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return gwSrv },
		&mcp.StreamableHTTPOptions{Stateless: true},
	)
	// mcpAuthMiddleware の代わりに、ヘッダーからエージェントを識別する
	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := domainedge.IdentityKey("agents:" + r.Header.Get("x-agent"))
		handler.ServeHTTP(w, r.WithContext(domainedge.WithIdentityKey(r.Context(), key)))
	}))
	t.Cleanup(httpSrv.Close)

	connect := func(agent string) *mcp.ClientSession {
		t.Helper()
		headers := http.Header{}
		headers.Set("x-agent", agent)
		client := mcp.NewClient(&mcp.Implementation{Name: "agent", Version: "0.0.1"}, nil)
		session, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{
			Endpoint:   httpSrv.URL,
			HTTPClient: &http.Client{Transport: &headerRoundTripper{headers: headers}},
		}, nil)
		require.NoError(t, err)
		t.Cleanup(func() { _ = session.Close() })
		return session
	}
	call := func(session *mcp.ClientSession) (string, error) {
		res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "increment"})
		if err != nil {
			return "", err
		}
		return stdioResultText(t, res), nil
	}

	a, b, c := connect("a"), connect("b"), connect("c")
	for i, want := range []string{"1", "2", "3"} {
		got, err := call(a)
		require.NoError(t, err, "call %d", i)
		require.Equal(t, want, got)
	}
	got, err := call(b)
	require.NoError(t, err)
	require.Equal(t, "1", got)

	// gateway.stdio.maxProcesses: 2 を超える 3 つ目のエージェントは拒否される
	_, err = call(c)
	require.ErrorContains(t, err, ErrProcessLimitReached.Error())
	require.ErrorContains(t, err, fmt.Sprintf("gateway limit: %d", 2))
}
