package cmd

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nonchan7720/manifold/pkg/config"
	domainedge "github.com/nonchan7720/manifold/pkg/domain/edge"
	"github.com/nonchan7720/manifold/pkg/infrastructure/memory"
	"github.com/nonchan7720/manifold/pkg/internal/client"
	"github.com/nonchan7720/manifold/pkg/services/agentaffinity"
	"github.com/nonchan7720/manifold/pkg/services/identity"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/metric/noop"
)

func newTestAgentScopedStdioServers() config.Servers {
	return config.Servers{
		"browser": {
			Name:      "browser",
			Transport: config.MCPTransportStdio,
			Command:   "browser-mcp",
			Session: &config.StdioSession{
				Scope:    config.StdioSessionScopeAgent,
				Identity: "agents",
			},
		},
		"shared": {
			Name:      "shared",
			Transport: config.MCPTransportStdio,
			Command:   "shared-mcp",
		},
	}
}

// newTestAgentIdentityMux は mcpAuthMiddleware の後ろに、ctx の identityKey を
// レスポンスヘッダーへ書き出すハンドラを置く。
func newTestAgentIdentityMux(
	t *testing.T, identityResolvers map[string]identity.Resolver,
) *httptest.Server {
	t.Helper()
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if key, ok := domainedge.IdentityKeyFromContext(r.Context()); ok {
			w.Header().Set("X-Test-Identity-Key", string(key))
		}
		w.WriteHeader(http.StatusOK)
	})
	mux := http.NewServeMux()
	mux.Handle("/mcp/{server_name}", mcpAuthMiddleware(
		newTestAgentScopedStdioServers(), nil, config.EdgeConfig{}.WithDefaults(),
		identityResolvers, nil, "server_name",
	)(next))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// doMCPRequest はリクエストを送り、ステータスコードと、後ろのハンドラが見た
// identityKey を返す。
func doMCPRequest(t *testing.T, url string, bearer bool) (status int, identityKey string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	require.NoError(t, err)
	if bearer {
		req.Header.Set("Authorization", "Bearer token")
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close() //nolint: errcheck
	return resp.StatusCode, resp.Header.Get("X-Test-Identity-Key")
}

func TestMCPAuthMiddleware_AgentScopedStdio_SetsIdentityKey(t *testing.T) {
	srv := newTestAgentIdentityMux(t, map[string]identity.Resolver{
		"agents": &fakeIdentityResolver{key: "agents:agent-a"},
	})

	status, key := doMCPRequest(t, srv.URL+"/mcp/browser", true)
	require.Equal(t, http.StatusOK, status)
	require.Equal(t, "agents:agent-a", key)

	// shared スコープの stdio はエージェントを識別しない
	status, key = doMCPRequest(t, srv.URL+"/mcp/shared", true)
	require.Equal(t, http.StatusOK, status)
	require.Empty(t, key)
}

func TestMCPAuthMiddleware_AgentScopedStdio_KeepsDownstreamAuth(t *testing.T) {
	// identity の解決より先に、従来の下流の認証（Bearer）を掛ける
	srv := newTestAgentIdentityMux(t, map[string]identity.Resolver{
		"agents": &fakeIdentityResolver{key: "agents:agent-a"},
	})

	status, key := doMCPRequest(t, srv.URL+"/mcp/browser", false)
	require.Equal(t, http.StatusUnauthorized, status)
	require.Empty(t, key)
}

func TestMCPAuthMiddleware_AgentScopedStdio_IdentityErrors(t *testing.T) {
	tests := []struct {
		name      string
		resolvers map[string]identity.Resolver
		want      int
	}{
		{
			name: "unauthenticated",
			resolvers: map[string]identity.Resolver{
				"agents": &fakeIdentityResolver{err: identity.ErrUnauthenticated},
			},
			want: http.StatusUnauthorized,
		},
		{
			name: "identity source unavailable",
			resolvers: map[string]identity.Resolver{
				"agents": &fakeIdentityResolver{err: identity.ErrUnavailable},
			},
			want: http.StatusServiceUnavailable,
		},
		{
			// 設定の検証が identity の参照先の存在を保証するので通常起きないが、
			// 配線ミスでエージェントを取り違えないよう 500 で止める。
			name:      "no resolver for profile",
			resolvers: map[string]identity.Resolver{},
			want:      http.StatusInternalServerError,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newTestAgentIdentityMux(t, tt.resolvers)
			status, key := doMCPRequest(t, srv.URL+"/mcp/browser", true)
			require.Equal(t, tt.want, status)
			require.Empty(t, key)
		})
	}
}

// TestMCPAuthMiddleware_AgentScopedStdio_ForwardsToOwnerReplica は、2 つの
// レプリカが共有ストアで持ち主を決め、どちらに届いたリクエストも持ち主の
// レプリカで（同じ identityKey で）処理されることを確認する。shared スコープの
// サーバーは転送しない。
func TestMCPAuthMiddleware_AgentScopedStdio_ForwardsToOwnerReplica(t *testing.T) {
	t.Setenv("TEST", "true") // httptest（127.0.0.1）へ転送するため
	storeClient, err := memory.NewClient(t.Context())
	require.NoError(t, err)
	resolvers := map[string]identity.Resolver{"agents": &headerIdentityResolver{}}

	type replica struct {
		srv      *httptest.Server
		registry *agentaffinity.Registry
	}
	newReplica := func(name string) *replica {
		rep := &replica{}
		next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			key, _ := domainedge.IdentityKeyFromContext(r.Context())
			w.Header().Set("X-Test-Replica", name)
			w.Header().Set("X-Test-Identity-Key", string(key))
			w.WriteHeader(http.StatusOK)
		})
		var handler http.Handler
		rep.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			handler.ServeHTTP(w, r)
		}))
		t.Cleanup(rep.srv.Close)
		rep.registry = agentaffinity.NewRegistry(storeClient, agentaffinity.Peer{
			Instance: name, URL: rep.srv.URL,
		})
		require.NoError(t, rep.registry.Start(t.Context()))
		t.Cleanup(func() { rep.registry.Stop(context.Background()) })
		forwarder := agentaffinity.NewForwarder(
			rep.registry,
			[]byte("0123456789abcdef0123456789abcdef"),
			client.PeerTransport(),
			noop.NewMeterProvider(),
		)
		mux := http.NewServeMux()
		mux.Handle("/mcp/{server_name}", mcpAuthMiddleware(
			newTestAgentScopedStdioServers(), nil, config.EdgeConfig{}.WithDefaults(),
			resolvers, forwarder, "server_name",
		)(next))
		handler = mux
		return rep
	}
	a, b := newReplica("a"), newReplica("b")

	call := func(rep *replica, server, agent string) (replicaName, identityKey string) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost,
			rep.srv.URL+"/mcp/"+server, nil)
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer token")
		req.Header.Set("X-Agent-Id", agent)
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close() //nolint: errcheck
		require.Equal(t, http.StatusOK, resp.StatusCode)
		return resp.Header.Get("X-Test-Replica"), resp.Header.Get("X-Test-Identity-Key")
	}

	got, key := call(a, "browser", "alice")
	require.Equal(t, "a", got)
	require.Equal(t, "agents:alice", key)
	got, key = call(b, "browser", "alice")
	require.Equal(t, "a", got, "alice's process lives on replica a")
	require.Equal(t, "agents:alice", key)

	got, _ = call(b, "browser", "bob")
	require.Equal(t, "b", got)
	got, _ = call(a, "browser", "bob")
	require.Equal(t, "b", got)

	// shared スコープはレプリカごとに処理する
	got, _ = call(b, "shared", "alice")
	require.Equal(t, "b", got)

	// 持ち主のレプリカがシャットダウンを始めたら、もう一方が引き継ぐ
	a.registry.Stop(t.Context())
	got, _ = call(b, "browser", "alice")
	require.Equal(t, "b", got)
}

// headerIdentityResolver は X-Agent-Id ヘッダーからエージェントを識別する。
type headerIdentityResolver struct{}

func (headerIdentityResolver) Resolve(
	_ context.Context, r *http.Request,
) (domainedge.IdentityKey, error) {
	v := r.Header.Get("X-Agent-Id")
	if v == "" {
		return "", identity.ErrUnauthenticated
	}
	return domainedge.IdentityKey("agents:" + v), nil
}
