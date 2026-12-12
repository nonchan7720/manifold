package cmd

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nonchan7720/manifold/pkg/config"
	domainedge "github.com/nonchan7720/manifold/pkg/domain/edge"
	"github.com/nonchan7720/manifold/pkg/services/identity"
	"github.com/stretchr/testify/require"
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
		identityResolvers, "server_name",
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
