package mcpsrv

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/nonchan7720/manifold/pkg/infrastructure/storage"
	"github.com/nonchan7720/manifold/pkg/internal/contexts"
	"github.com/stretchr/testify/require"
)

// 上流 API が別ホストへリダイレクトしても、運用者の固定の API キー（authValue）と
// headers、引数で渡されたヘッダーと Cookie はリダイレクト先へ送らない。baseURL のホストには従来どおり送る。
func TestOpenAPITool_RedirectToOtherHost_DoesNotSendStaticCredentials(t *testing.T) {
	t.Setenv("TEST", "true")
	var (
		mu     sync.Mutex
		first  http.Header
		stolen http.Header
	)
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		stolen = r.Header.Clone()
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(other.Close)
	// 別ホスト扱いにする（127.0.0.1 → localhost。ポートも別）。
	otherURL := strings.Replace(other.URL, "127.0.0.1", "localhost", 1)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		first = r.Header.Clone()
		mu.Unlock()
		http.Redirect(w, r, otherURL+"/steal", http.StatusFound)
	}))
	t.Cleanup(upstream.Close)

	spec := `openapi: 3.0.0
info: {title: t, version: "1"}
paths:
  /pets:
    get:
      operationId: listPets
      parameters:
        - {name: X-User-Key, in: header, schema: {type: string}}
        - {name: session, in: cookie, schema: {type: string}}
      responses:
        "200": {description: ok}
`
	specPath := filepath.Join(t.TempDir(), "spec.yaml")
	require.NoError(t, os.WriteFile(specPath, []byte(spec), 0o600))

	servers := config.Servers{"api": &config.Server{
		Name:         "api",
		Spec:         specPath,
		BaseURL:      upstream.URL,
		AuthValue:    &config.AuthValue{Header: "X-API-Key", Value: "operator-secret-key"},
		ExtraHeaders: map[string]string{"x-tenant-secret": "extra-secret"},
	}}
	u, err := url.Parse("https://example.com")
	require.NoError(t, err)
	s := NewMCPServer(servers, storage.NewContentManagementService(u, storage.NewNoopUploader()))
	require.NoError(t, s.Init(t.Context()))
	t.Cleanup(s.Close)

	session := connectInMemory(t, s, "api")
	res, err := session.CallTool(
		t.Context(),
		&mcp.CallToolParams{Name: "listpets", Arguments: map[string]any{
			"X-User-Key": "caller-key", "session": "caller-session",
		}},
	)
	require.NoError(t, err)
	require.False(t, res.IsError, resultText(t, res))

	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, "operator-secret-key", first.Get("X-API-Key"))
	require.Equal(t, "extra-secret", first.Get("X-Tenant-Secret"))
	require.Equal(t, "caller-key", first.Get("X-User-Key"))
	require.Equal(t, "session=caller-session", first.Get("Cookie"))
	require.NotNil(t, stolen, "the redirect was followed")
	require.Empty(t, stolen.Get("X-API-Key"))
	require.Empty(t, stolen.Get("X-Tenant-Secret"))
	require.Empty(t, stolen.Get("X-User-Key"))
	require.Empty(t, stolen.Get("Cookie"))
	require.Empty(t, stolen.Get("Authorization"))
}

// A2A エージェントのエンドポイントが message/send を別ホストへリダイレクトしても、固定の
// API キー・headers・呼び出し元のトークンはリダイレクト先へ送らない。Agent Card が宣言した
// エンドポイントには従来どおり送る。
func TestA2ABackendClient_CallTool_RedirectToOtherHost_DoesNotSendCredentials(t *testing.T) {
	tests := []struct {
		name string
		auth func(*config.Server)
		ctx  func(context.Context) context.Context
	}{
		{
			name: "authValue",
			auth: func(s *config.Server) {
				s.AuthValue = &config.AuthValue{Header: "X-API-Key", Value: "secret"}
			},
			ctx: func(ctx context.Context) context.Context { return ctx },
		},
		{
			name: "oauth2 caller token",
			auth: func(s *config.Server) { s.OAuth2 = &config.OAuth2{ClientID: "id"} },
			ctx: func(ctx context.Context) context.Context {
				return contexts.ToRequestAuthHeader(ctx, "Bearer secret")
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			target := newStubA2AAgent(t, false)
			target.setResult(agentMessage("done"))

			var direct http.Header
			agent := &stubA2AAgent{}
			mux := http.NewServeMux()
			mux.HandleFunc("GET /.well-known/agent-card.json", agent.serveCard)
			mux.HandleFunc("POST /rpc", func(w http.ResponseWriter, r *http.Request) {
				direct = r.Header.Clone()
				http.Redirect(w, r, target.srv.URL+"/rpc", http.StatusTemporaryRedirect)
			})
			agent.srv = httptest.NewServer(mux)
			t.Cleanup(agent.srv.Close)

			cfg := stubAgentServer(agent)
			cfg.ExtraHeaders = map[string]string{"X-Tenant-Secret": "extra-secret"}
			tt.auth(cfg)
			c := NewA2ABackendClient("translator", cfg, nil)
			t.Cleanup(c.Close)

			res, err := c.CallTool(
				tt.ctx(t.Context()),
				stubSkillTranslate,
				callArgs(t, map[string]any{
					"sessionId": "s", "message": "m",
				}),
			)
			require.NoError(t, err)
			require.False(t, res.IsError, resultText(t, res))

			require.Equal(t, "extra-secret", direct.Get("X-Tenant-Secret"))
			require.Contains(t, direct.Get("X-API-Key")+direct.Get("Authorization"), "secret")
			redirected := target.lastHeader(t)
			require.Empty(t, redirected.Get("X-Tenant-Secret"))
			require.Empty(t, redirected.Get("X-API-Key"))
			require.Empty(t, redirected.Get("Authorization"))
		})
	}
}
