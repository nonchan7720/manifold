package httphandler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/nonchan7720/manifold/pkg/infrastructure/store"
	"github.com/nonchan7720/manifold/pkg/internal/contexts"
	"github.com/nonchan7720/manifold/pkg/util"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"golang.org/x/oauth2"
)

// --- generateRandomString ---

func TestGenerateRandomString_Length(t *testing.T) {
	for _, n := range []int{8, 16, 32, 43} {
		s := generateRandomString(n)
		require.Len(t, s, n, "expected length %d", n)
	}
}

func TestGenerateRandomString_Uniqueness(t *testing.T) {
	s1 := generateRandomString(32)
	s2 := generateRandomString(32)
	require.NotEqual(t, s1, s2, "two random strings should not be equal")
}

// --- generateS256Challenge ---

func TestGenerateS256Challenge(t *testing.T) {
	verifier := "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	// RFC 7636 test vector
	challenge := generateS256Challenge(verifier)
	require.NotEmpty(t, challenge)
	// Base64URL エンコードのみ（padding なし）
	require.NotContains(t, challenge, "=")
}

func TestGenerateS256Challenge_Deterministic(t *testing.T) {
	verifier := "my-test-verifier-string"
	c1 := generateS256Challenge(verifier)
	c2 := generateS256Challenge(verifier)
	require.Equal(t, c1, c2, "same verifier should produce same challenge")
}

func TestGenerateS256Challenge_Different(t *testing.T) {
	c1 := generateS256Challenge("verifier-a")
	c2 := generateS256Challenge("verifier-b")
	require.NotEqual(t, c1, c2)
}

// --- OauthProtectedResource ---

func TestOauthProtectedResource(t *testing.T) {
	h := &AuthHandler{}
	srv := &config.Server{
		Name:   "myserver",
		OAuth2: &config.OAuth2{Scopes: []string{"read", "write"}},
	}

	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodGet,
		"/.well-known/oauth-protected-resource/mcp/myserver",
		nil,
	)
	req.Host = "gateway.example.com"
	ctx := contexts.ToServerContext(req.Context(), srv)
	req = req.WithContext(ctx)
	rw := httptest.NewRecorder()

	h.OauthProtectedResource(rw, req, srv)

	require.Equal(t, http.StatusOK, rw.Code)
	require.Equal(t, "application/json", rw.Header().Get("Content-Type"))

	var body map[string]any
	err := json.Unmarshal(rw.Body.Bytes(), &body)
	require.NoError(t, err)
	require.Contains(t, body, "resource")
	require.Contains(t, body, "authorization_servers")
	require.Contains(t, body, "scopes_supported")
}

func TestOauthProtectedResource_EscapesServerName(t *testing.T) {
	for name, want := range map[string]string{
		"myserver": "http://gateway.example.com/mcp/myserver",
		"a b":      "http://gateway.example.com/mcp/a%20b",
		"a/b":      "http://gateway.example.com/mcp/a%2Fb",
	} {
		t.Run(name, func(t *testing.T) {
			h := &AuthHandler{}
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
			req.Host = "gateway.example.com"
			rw := httptest.NewRecorder()

			h.OauthProtectedResource(rw, req, &config.Server{Name: name})

			require.Equal(t, http.StatusOK, rw.Code)
			var body map[string]any
			require.NoError(t, json.Unmarshal(rw.Body.Bytes(), &body))
			require.Equal(t, want, body["resource"])
		})
	}
}

func TestOauthProtectedResource_InvalidHost(t *testing.T) {
	// Host は外部から来る値。ベース URL として解析できない値でも panic せず 400 を返す。
	h := &AuthHandler{}
	srv := &config.Server{Name: "myserver"}

	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodGet,
		"/.well-known/oauth-protected-resource/mcp/myserver",
		nil,
	)
	req.Host = "gateway%zz.example.com"
	rw := httptest.NewRecorder()

	require.NotPanics(t, func() { h.OauthProtectedResource(rw, req, srv) })
	require.Equal(t, http.StatusBadRequest, rw.Code)
}

func TestOauthProtectedResource_NoOAuth2(t *testing.T) {
	h := &AuthHandler{}
	srv := &config.Server{
		Name:   "myserver",
		OAuth2: nil,
	}

	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodGet,
		"/.well-known/oauth-protected-resource/mcp/myserver",
		nil,
	)
	req.Host = "gateway.example.com"
	rw := httptest.NewRecorder()

	h.OauthProtectedResource(rw, req, srv)

	require.Equal(t, http.StatusOK, rw.Code)
	var body map[string]any
	err := json.Unmarshal(rw.Body.Bytes(), &body)
	require.NoError(t, err)
	_, hasScopes := body["scopes_supported"]
	require.False(t, hasScopes)
}

// --- MetadataEndpoint ---

func TestMetadataEndpoint(t *testing.T) {
	h := &AuthHandler{}
	srv := &config.Server{
		Name:   "testserver",
		OAuth2: &config.OAuth2{Scopes: []string{"openid"}},
	}

	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodGet,
		"/.well-known/oauth-authorization-server/mcp/testserver",
		nil,
	)
	req.Host = "gateway.example.com"
	rw := httptest.NewRecorder()

	h.MetadataEndpoint(rw, req, srv)

	require.Equal(t, http.StatusOK, rw.Code)

	var body map[string]any
	err := json.Unmarshal(rw.Body.Bytes(), &body)
	require.NoError(t, err)
	require.Equal(t, "http://gateway.example.com/mcp/testserver", body["issuer"])
	require.Contains(t, body, "authorization_endpoint")
	require.Contains(t, body, "token_endpoint")
	require.Contains(t, body, "registration_endpoint")
	require.Contains(t, body, "code_challenge_methods_supported")
	require.Equal(t, []any{"S256"}, body["code_challenge_methods_supported"])
	require.Contains(t, body, "scopes_supported")
}

func TestMetadataEndpoint_NoOAuth2(t *testing.T) {
	h := &AuthHandler{}
	srv := &config.Server{
		Name:   "testserver",
		OAuth2: nil,
	}

	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodGet,
		"/.well-known/oauth-authorization-server/mcp/testserver",
		nil,
	)
	req.Host = "gateway.example.com"
	rw := httptest.NewRecorder()

	h.MetadataEndpoint(rw, req, srv)

	require.Equal(t, http.StatusOK, rw.Code)
	var body map[string]any
	err := json.Unmarshal(rw.Body.Bytes(), &body)
	require.NoError(t, err)
	_, hasScopes := body["scopes_supported"]
	require.False(t, hasScopes)
}

func TestForwardCallerToken_ProtectedResource(t *testing.T) {
	tests := []struct {
		name       string
		srv        *config.Server
		wantServer []any
	}{
		{
			name: "no authorization_servers without auth.jwt",
			srv:  &config.Server{Name: "fwd", ForwardCallerToken: true},
		},
		{
			name: "auth.jwt issuer is advertised",
			srv: &config.Server{
				Name:               "fwd",
				ForwardCallerToken: true,
				Auth: &config.ServerAuth{
					JWT: &config.DownstreamJWT{Issuer: "https://idp.example.com"},
				},
			},
			wantServer: []any{"https://idp.example.com"},
		},
		{
			name:       "regular server still advertises Manifold",
			srv:        &config.Server{Name: "plain"},
			wantServer: []any{"https://gateway.example.com/mcp/plain"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := &AuthHandler{}
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
			req.Host = "gateway.example.com"
			req.Header.Set("X-Forwarded-Proto", "https")
			rw := httptest.NewRecorder()

			h.OauthProtectedResource(rw, req, tt.srv)

			require.Equal(t, http.StatusOK, rw.Code)
			var body map[string]any
			require.NoError(t, json.Unmarshal(rw.Body.Bytes(), &body))
			require.Contains(t, body, "resource")
			require.Contains(t, body, "bearer_methods_supported")
			if tt.wantServer == nil {
				require.NotContains(t, body, "authorization_servers")
				return
			}
			require.Equal(t, tt.wantServer, body["authorization_servers"])
		})
	}
}

func TestForwardCallerToken_AuthEndpointsNotFound(t *testing.T) {
	h := &AuthHandler{}
	srv := &config.Server{Name: "fwd", ForwardCallerToken: true}
	handlers := map[string]func(http.ResponseWriter, *http.Request, *config.Server){
		"metadata": h.MetadataEndpoint,
		"login":    ownAuthServerOnly(h.LoginEndpoint),
		"callback": ownAuthServerOnly(h.CallbackEndpoint),
		"token":    ownAuthServerOnly(h.TokenEndpoint),
		"clients":  ownAuthServerOnly(h.RegisterClientEndpoint),
	}
	for name, fn := range handlers {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
			rw := httptest.NewRecorder()
			fn(rw, req, srv)
			require.Equal(t, http.StatusNotFound, rw.Code)
		})
	}
}

func TestForwardCallerToken_ResolveLoginServerNotFound(t *testing.T) {
	h := &AuthHandler{servers: config.Servers{
		"fwd": {Name: "fwd", ForwardCallerToken: true},
	}}
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/authorize", nil)
	rw := httptest.NewRecorder()
	got := h.resolveLoginServer(
		t.Context(), rw, req, nil, &StoreClientRegistration{MCPServerName: "fwd"},
	)
	require.Nil(t, got)
	require.Equal(t, http.StatusNotFound, rw.Code)
}

func TestMetadataEndpoint_RegularServerUnchanged(t *testing.T) {
	h := &AuthHandler{}
	rw := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	req.Host = "gateway.example.com"
	h.MetadataEndpoint(rw, req, &config.Server{Name: "plain"})
	require.Equal(t, http.StatusOK, rw.Code)
}

// --- wrapMCPServer ---

func TestWrapMCPServer_WithServerContext(t *testing.T) {
	srv := &config.Server{Name: "wrapped-server"}
	var capturedSrv *config.Server

	inner := func(w http.ResponseWriter, r *http.Request, s *config.Server) {
		capturedSrv = s
		w.WriteHeader(http.StatusOK)
	}
	handler := wrapMCPServer(inner)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	ctx := contexts.ToServerContext(req.Context(), srv)
	req = req.WithContext(ctx)
	rw := httptest.NewRecorder()

	handler.ServeHTTP(rw, req)

	require.Equal(t, srv, capturedSrv)
	require.Equal(t, http.StatusOK, rw.Code)
}

func TestWrapMCPServer_NoServerContext(t *testing.T) {
	var capturedSrv *config.Server
	inner := func(w http.ResponseWriter, r *http.Request, s *config.Server) {
		capturedSrv = s
		w.WriteHeader(http.StatusOK)
	}
	handler := wrapMCPServer(inner)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	rw := httptest.NewRecorder()
	handler.ServeHTTP(rw, req)

	require.Nil(t, capturedSrv)
}

// --- NewAuthHandler ---

func TestNewAuthHandler(t *testing.T) {
	servers := config.Servers{"test": &config.Server{}}
	h := NewAuthHandler(nil, servers)
	require.NotNil(t, h)
}

// --- RegisterClientEndpoint ---

func TestRegisterClientEndpoint_InvalidJSON(t *testing.T) {
	h := &AuthHandler{}
	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/test/auth/clients",
		strings.NewReader("invalid json"),
	)
	rw := httptest.NewRecorder()

	h.RegisterClientEndpoint(rw, req, &config.Server{
		Name: "test",
	})

	require.Equal(t, http.StatusBadRequest, rw.Code)
	var body map[string]string
	err := json.Unmarshal(rw.Body.Bytes(), &body)
	require.NoError(t, err)
	require.Equal(t, "invalid_client_metadata", body["error"])
}

// 登録は未認証で受け付けて長く保存するので、大きな登録は保存しない。
func TestRegisterClientEndpoint_OversizedBody_Rejected(t *testing.T) {
	const valid = `{"redirect_uris":["https://client.example.com/cb"]}`
	for name, body := range map[string]string{
		"long value": `{"redirect_uris":["https://client.example.com/cb"],"client_name":"` +
			strings.Repeat("x", maxDCRBodyBytes) + `"}`,
		"trailing spaces": valid + strings.Repeat(" ", maxDCRBodyBytes),
		"trailing value":  valid + valid,
	} {
		t.Run(name, func(t *testing.T) {
			st := newMockStore(map[string]string{})
			h := &AuthHandler{store: st}
			req := httptest.NewRequestWithContext(
				t.Context(), http.MethodPost, "/myserver/auth/clients", strings.NewReader(body),
			)
			rw := httptest.NewRecorder()
			h.RegisterClientEndpoint(rw, req, &config.Server{Name: "myserver"})
			require.Equal(t, http.StatusBadRequest, rw.Code)
			require.Contains(t, rw.Body.String(), "invalid_client_metadata")
			require.Empty(t, st.data)
		})
	}
}

func TestRegisterClientEndpoint_NoRedirectURIs(t *testing.T) {
	h := &AuthHandler{}
	reqBody := `{"grant_types": ["authorization_code"]}`
	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/test/auth/clients",
		strings.NewReader(reqBody),
	)
	rw := httptest.NewRecorder()

	h.RegisterClientEndpoint(rw, req, &config.Server{
		Name: "test",
	})

	require.Equal(t, http.StatusBadRequest, rw.Code)
	var body map[string]string
	err := json.Unmarshal(rw.Body.Bytes(), &body)
	require.NoError(t, err)
	require.Equal(t, "invalid_redirect_uri", body["error"])
}

// --- LoginEndpoint ---

func TestLoginEndpoint_NilServer(t *testing.T) {
	h := &AuthHandler{}
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/test/auth/login", nil)
	rw := httptest.NewRecorder()

	h.LoginEndpoint(rw, req, nil)

	require.Equal(t, http.StatusBadRequest, rw.Code)
}

func TestLoginEndpoint_NoOAuth2_NotMCPBackend(t *testing.T) {
	h := &AuthHandler{}
	srv := &config.Server{
		Name:   "testserver",
		OAuth2: nil,
		Spec:   "local/spec.json", // OpenAPI mode, not MCP backend
	}
	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodGet,
		"/testserver/auth/login",
		nil,
	)
	rw := httptest.NewRecorder()

	h.LoginEndpoint(rw, req, srv)

	require.Equal(t, http.StatusBadRequest, rw.Code)
}

// authValue / tokenExchange / googleServiceAccount で上流を認証している HTTP MCP バックエンドに
// OAuth2.1 Auto-Discovery を走らせると srv.OAuth2 が後付けされ、設定した認証が置き換わる。
// ログインエンドポイントは検出を試みず、srv.OAuth2 も書き換えないこと。
func TestResolveLoginServer_NonOAuth2BackendAuth_DoesNotDiscover(t *testing.T) {
	cases := map[string]*config.Server{
		"googleServiceAccount": {
			GoogleServiceAccount: &config.GoogleServiceAccount{CredentialsJSON: "{}"},
		},
		"authValue":     {AuthValue: &config.AuthValue{}},
		"tokenExchange": {TokenExchange: &config.TokenExchange{URL: "https://sts.example.com"}},
	}
	for name, srv := range cases {
		t.Run(name, func(t *testing.T) {
			var probed bool
			backend := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					probed = true
					w.WriteHeader(http.StatusUnauthorized)
				}),
			)
			t.Cleanup(backend.Close)

			srv.Name = "testserver"
			srv.Transport = config.MCPTransportHTTP
			srv.URL = backend.URL
			h := &AuthHandler{
				servers:    map[string]*config.Server{srv.Name: srv},
				httpClient: backend.Client(),
			}
			req := httptest.NewRequestWithContext(
				t.Context(), http.MethodGet, "/testserver/auth/login", nil,
			)
			rw := httptest.NewRecorder()

			got := h.resolveLoginServer(t.Context(), rw, req, srv, &StoreClientRegistration{})

			require.Nil(t, got)
			require.Equal(t, http.StatusInternalServerError, rw.Code)
			require.False(t, probed, "must not probe the backend for OAuth metadata")
			require.Nil(t, srv.EffectiveOAuth2())
		})
	}
}

func TestLoginEndpoint_MissingPKCE(t *testing.T) {
	h := &AuthHandler{}
	srv := &config.Server{
		Name: "testserver",
		OAuth2: &config.OAuth2{
			ClientID: "client1",
			AuthURL:  "https://auth.example.com/auth",
			TokenURL: "https://auth.example.com/token",
		},
	}
	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodGet,
		"/testserver/auth/login?client_id=client1",
		nil,
	)
	rw := httptest.NewRecorder()

	h.LoginEndpoint(rw, req, srv)

	require.Equal(t, http.StatusBadRequest, rw.Code)
}

// --- CallbackEndpoint ---

func TestCallbackEndpoint_MissingParams(t *testing.T) {
	h := &AuthHandler{}
	srv := &config.Server{Name: "testserver"}
	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodGet,
		"/testserver/auth/callback",
		nil,
	)
	rw := httptest.NewRecorder()

	h.CallbackEndpoint(rw, req, srv)

	require.Equal(t, http.StatusBadRequest, rw.Code)
}

// --- TokenEndpoint ---

func TestTokenEndpoint_WrongGrantType(t *testing.T) {
	h := &AuthHandler{}
	srv := &config.Server{Name: "testserver"}
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/testserver/auth/token",
		strings.NewReader("grant_type=client_credentials"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rw := httptest.NewRecorder()

	h.TokenEndpoint(rw, req, srv)

	require.Equal(t, http.StatusBadRequest, rw.Code)
}

func TestTokenEndpoint_MissingCodeOrVerifier(t *testing.T) {
	h := &AuthHandler{}
	srv := &config.Server{Name: "testserver"}
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/testserver/auth/token",
		strings.NewReader("grant_type=authorization_code"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rw := httptest.NewRecorder()

	h.TokenEndpoint(rw, req, srv)

	require.Equal(t, http.StatusBadRequest, rw.Code)
}

// --- sendProbeRequest ---

func TestSendProbeRequest_Returns401(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodPost, r.Method)
		require.Equal(t, "application/json", r.Header.Get("Content-Type"))
		w.Header().
			Set("Www-Authenticate", `Bearer resource_metadata="https://example.com/.well-known/oauth-protected-resource"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	headers, err := sendProbeRequest(context.Background(), srv.URL, nil, nil)
	require.NoError(t, err)
	require.NotEmpty(t, headers)
}

func TestSendProbeRequest_NonUnauthorized(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	_, err := sendProbeRequest(context.Background(), srv.URL, nil, nil)
	require.Error(t, err)
	require.Contains(t, err.Error(), "did not return 401")
}

func TestSendProbeRequest_InvalidURL(t *testing.T) {
	_, err := sendProbeRequest(context.Background(), "://invalid", nil, nil)
	require.Error(t, err)
}

// --- getResourceMetadata ---

func TestGetResourceMetadata_EmptyHeaders(t *testing.T) {
	_, err := getResourceMetadata([]string{})
	require.Error(t, err)
}

func TestGetResourceMetadata_ValidHeader(t *testing.T) {
	header := `Bearer resource_metadata="https://example.com/.well-known/oauth-protected-resource"`
	url, err := getResourceMetadata([]string{header})
	require.NoError(t, err)
	require.Equal(t, "https://example.com/.well-known/oauth-protected-resource", url)
}

func TestGetResourceMetadata_NoResourceMetadata(t *testing.T) {
	header := `Bearer error="unauthorized"`
	_, err := getResourceMetadata([]string{header})
	require.Error(t, err)
	require.Contains(t, err.Error(), "no resource_metadata")
}

// --- discoverOAuth2 cache ---

func TestDiscoverOAuth2_CacheHit(t *testing.T) {
	cachedOAuth2 := &config.OAuth2{
		ClientID: "cached-client",
		AuthURL:  "https://auth.example.com/auth",
		TokenURL: "https://auth.example.com/token",
	}
	servers := config.Servers{
		"myserver": &config.Server{
			Name:   "myserver",
			OAuth2: cachedOAuth2,
		},
	}
	h := &AuthHandler{servers: servers}

	srv := &config.Server{Name: "myserver"}
	result, err := h.discoverOAuth2(context.Background(), srv, "http://gateway.example.com")
	require.NoError(t, err)
	require.Equal(t, cachedOAuth2, result)
}

// --- getProtectedResourceMetadata ---

func TestGetProtectedResourceMetadata_Success(t *testing.T) {
	// Protected Resource Metadata エンドポイントのモック
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		json.NewEncoder(w).Encode(map[string]any{ //nolint: errcheck
			"resource":              "http://example.com/resource",
			"authorization_servers": []string{"https://auth.example.com"},
		})
	}))
	defer srv.Close()

	meta, err := getProtectedResourceMetadata(
		context.Background(),
		srv.URL,
		"http://example.com/resource",
		http.DefaultClient,
	)
	require.NoError(t, err)
	require.Contains(t, meta.AuthorizationServers, "https://auth.example.com")
}

func TestGetProtectedResourceMetadata_Empty(t *testing.T) {
	// authorization_servers が空のレスポンス
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		json.NewEncoder(w).Encode(map[string]any{ //nolint: errcheck
			"resource":              "http://example.com/resource",
			"authorization_servers": []string{},
		})
	}))
	defer srv.Close()

	_, err := getProtectedResourceMetadata(
		context.Background(),
		srv.URL,
		"http://example.com/resource",
		http.DefaultClient,
	)
	require.Error(t, err)
	require.Contains(t, err.Error(), "no authorization_servers")
}

// --- getAuthMetadata ---

func TestGetAuthMetadata_Success(t *testing.T) {
	// Authorization Server Metadata エンドポイントのモック
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		issuer := "http://" + r.Host
		json.NewEncoder(w).Encode(map[string]any{ //nolint: errcheck
			"issuer":                           issuer,
			"authorization_endpoint":           issuer + "/auth",
			"token_endpoint":                   issuer + "/token",
			"response_types_supported":         []string{"code"},
			"grant_types_supported":            []string{"authorization_code"},
			"code_challenge_methods_supported": []string{"S256"},
		})
	}))
	defer srv.Close()

	// mcpauth.GetAuthServerMetadata は .well-known/oauth-authorization-server を呼ぶ
	meta, err := getAuthMetadata(context.Background(), srv.URL, http.DefaultClient)
	require.NoError(t, err)
	require.NotNil(t, meta)
}

// --- mockStore ---

// mockStore はテスト用のインメモリ store.Client 実装。
// キーごとに返す値を事前に設定できる。
type mockStore struct {
	data map[string]string
}

func newMockStore(data map[string]string) *mockStore {
	return &mockStore{data: data}
}

func (m *mockStore) Set(_ context.Context, key string, value any, _ time.Duration) error {
	switch v := value.(type) {
	case string:
		m.data[key] = v
	case []byte:
		m.data[key] = string(v)
	default:
		m.data[key] = fmt.Sprintf("%v", v)
	}
	return nil
}

func (m *mockStore) SetIfAbsent(
	ctx context.Context, key string, value any, expiration time.Duration,
) (bool, error) {
	if _, err := m.Get(ctx, key); err == nil {
		return false, nil
	}
	err := m.Set(ctx, key, value, expiration)
	return err == nil, err
}

// Get はキー不存在を store.ErrNotFound をラップして返す。実装（memory / sqlite）と
// 同じ契約にしておかないと、呼び出し側の errors.Is による分岐をテストで検証できない。
func (m *mockStore) Get(_ context.Context, key string) (string, error) {
	v, ok := m.data[key]
	if !ok {
		return "", fmt.Errorf("key not found: %s: %w", key, store.ErrNotFound)
	}
	return v, nil
}

func (m *mockStore) Expire(_ context.Context, key string, _ time.Duration) error {
	if _, ok := m.data[key]; !ok {
		return fmt.Errorf("key not found: %s", key)
	}
	return nil
}

func (m *mockStore) Del(_ context.Context, key string) error {
	delete(m.data, key)
	return nil
}

func (m *mockStore) Close() error { return nil }

var _ store.Client = (*mockStore)(nil)

// --- CallbackEndpoint: json.Unmarshal エラーハンドリング ---

func TestCallbackEndpoint_InvalidSessionJSON(t *testing.T) {
	st := newMockStore(map[string]string{
		"auth_session:validstate": "THIS IS NOT JSON",
	})
	h := &AuthHandler{store: st, servers: config.Servers{}}
	srv := &config.Server{Name: "testserver"}

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet,
		"/testserver/auth/callback?state=validstate&code=somecode", nil)
	rw := httptest.NewRecorder()

	h.CallbackEndpoint(rw, req, srv)

	require.Equal(t, http.StatusInternalServerError, rw.Code)
}

// --- TokenEndpoint: json.Unmarshal エラーハンドリング ---

func TestTokenEndpoint_InvalidAuthCodeJSON(t *testing.T) {
	st := newMockStore(map[string]string{
		"auth_code:testcode": "THIS IS NOT JSON",
	})
	h := &AuthHandler{store: st, servers: config.Servers{}}
	srv := &config.Server{Name: "testserver"}

	body := "grant_type=authorization_code&code=testcode&code_verifier=verifier"
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost,
		"/testserver/auth/token", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rw := httptest.NewRecorder()

	h.TokenEndpoint(rw, req, srv)

	require.Equal(t, http.StatusInternalServerError, rw.Code)
}

func TestTokenEndpoint_InvalidUpstreamTokenJSON(t *testing.T) {
	// auth_code は正常（PKCE検証を通過できる値）
	verifier := generateRandomString(43)
	challenge := generateS256Challenge(verifier)
	authCodeData := AuthCodeData{
		CodeChallenge:    challenge,
		UpstreamTokenKey: "upstream_token:abc",
	}
	authCodeJSON, _ := json.Marshal(authCodeData)

	st := newMockStore(map[string]string{
		"auth_code:testcode": string(authCodeJSON),
		"upstream_token:abc": "THIS IS NOT JSON",
	})
	h := &AuthHandler{store: st, servers: config.Servers{}}
	srv := &config.Server{Name: "testserver"}

	body := fmt.Sprintf(
		"grant_type=authorization_code&code=testcode&code_verifier=%s", verifier,
	)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost,
		"/testserver/auth/token", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rw := httptest.NewRecorder()

	h.TokenEndpoint(rw, req, srv)

	require.Equal(t, http.StatusInternalServerError, rw.Code)
}

// --- discoverOAuth2: DCR の client_secret が保存される ---

func TestDiscoverOAuth2_DCR_StoresClientSecret(t *testing.T) {
	// auth server: .well-known と DCR エンドポイントを提供
	var authServerURL string
	authSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		issuer := authServerURL
		switch r.URL.Path {
		case "/.well-known/oauth-authorization-server":
			json.NewEncoder(w).Encode(map[string]any{ //nolint: errcheck
				"issuer":                           issuer,
				"authorization_endpoint":           issuer + "/auth",
				"token_endpoint":                   issuer + "/token",
				"registration_endpoint":            issuer + "/register",
				"response_types_supported":         []string{"code"},
				"grant_types_supported":            []string{"authorization_code"},
				"code_challenge_methods_supported": []string{"S256"},
			})
		case "/register":
			w.WriteHeader(http.StatusCreated)
			json.NewEncoder(w).Encode(map[string]any{ //nolint: errcheck
				"client_id":     "dcr-client-id",
				"client_secret": "dcr-client-secret",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer authSrv.Close()
	authServerURL = authSrv.URL

	// Protected Resource Metadata エンドポイント
	var metaServerURL, mcpServerURL string
	metaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{ //nolint: errcheck
			// RFC 9728 §3.3: resource はリクエスト先 URL (MCP バックエンド) と一致する
			"resource":              mcpServerURL,
			"authorization_servers": []string{authServerURL},
		})
	}))
	defer metaSrv.Close()
	metaServerURL = metaSrv.URL

	// MCP バックエンド: 401 + resource_metadata を返す
	mcpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Www-Authenticate",
			fmt.Sprintf(`Bearer resource_metadata="%s"`, metaServerURL))
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer mcpSrv.Close()
	mcpServerURL = mcpSrv.URL

	h := &AuthHandler{
		servers: config.Servers{
			"testsrv": &config.Server{Name: "testsrv"},
		},
	}
	srv := &config.Server{
		Name:      "testsrv",
		Transport: config.MCPTransportHTTP,
		URL:       mcpSrv.URL,
	}

	result, err := h.discoverOAuth2(t.Context(), srv, "http://gateway.example.com")
	require.NoError(t, err)
	require.Equal(t, "dcr-client-id", result.ClientID)
	require.Equal(t, "dcr-client-secret", result.ClientSecret)
	require.Equal(t, authServerURL+"/token", result.TokenURL)
	require.Equal(t, authServerURL+"/auth", result.AuthURL)
}

// --- validateRedirectURI ---

func TestValidateRedirectURI(t *testing.T) {
	tests := []struct {
		uri     string
		wantErr bool
	}{
		{"https://example.com/callback", false},
		{"https://app.example.com/cb", false},
		{"http://localhost/callback", false},
		{"http://localhost:3000/callback", false},
		{"http://127.0.0.1/callback", false},
		{"http://127.0.0.1:8080/callback", false},
		{"http://[::1]/callback", false},
		{"http://evil.com/callback", true},
		{"http://192.168.1.1/callback", true},
		{"ftp://example.com/callback", true},
		{"javascript:alert(1)", true},
		{"://invalid", true},
	}
	for _, tt := range tests {
		err := validateRedirectURI(tt.uri)
		if tt.wantErr {
			require.Error(t, err, "expected error for %q", tt.uri)
		} else {
			require.NoError(t, err, "unexpected error for %q", tt.uri)
		}
	}
}

// --- RegisterClientEndpoint: redirect_uri スキーム検証 ---

func TestRegisterClientEndpoint_InvalidRedirectURIScheme(t *testing.T) {
	h := &AuthHandler{}
	reqBody := `{"redirect_uris": ["http://evil.com/callback"]}`
	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/test/auth/clients",
		strings.NewReader(reqBody),
	)
	rw := httptest.NewRecorder()

	h.RegisterClientEndpoint(rw, req, &config.Server{
		Name: "test",
	})

	require.Equal(t, http.StatusBadRequest, rw.Code)
	var body map[string]string
	err := json.Unmarshal(rw.Body.Bytes(), &body)
	require.NoError(t, err)
	require.Equal(t, "invalid_redirect_uri", body["error"])
}

func TestRegisterClientEndpoint_StoresDCRSource(t *testing.T) {
	st := newMockStore(map[string]string{})
	h := NewAuthHandler(st, config.Servers{})
	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/test/auth/clients",
		strings.NewReader(`{"redirect_uris": ["https://app.example.com/callback"]}`),
	)
	rw := httptest.NewRecorder()

	h.RegisterClientEndpoint(rw, req, &config.Server{Name: "test"})
	require.Equal(t, http.StatusCreated, rw.Code)

	var reg ClientRegistration
	require.NoError(t, json.Unmarshal(rw.Body.Bytes(), &reg))
	stored, ok := st.data[dcrClientKeyPrefix+reg.ClientID]
	require.True(t, ok)
	var storeReg StoreClientRegistration
	require.NoError(t, json.Unmarshal([]byte(stored), &storeReg))
	require.Equal(t, ClientSourceDCR, storeReg.Source)
	require.Equal(t, "test", storeReg.MCPServerName)
}

func TestRegisterClientEndpoint_LocalhostAllowed(t *testing.T) {
	st := newMockStore(map[string]string{})
	h := NewAuthHandler(st, config.Servers{})
	reqBody := `{"redirect_uris": ["http://localhost:3000/callback"]}`
	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/test/auth/clients",
		strings.NewReader(reqBody),
	)
	rw := httptest.NewRecorder()

	h.RegisterClientEndpoint(rw, req, &config.Server{
		Name: "test",
	})

	require.Equal(t, http.StatusCreated, rw.Code)
}

// --- LoginEndpoint: client_id / redirect_uri 検証 ---

func TestLoginEndpoint_UnknownClientID(t *testing.T) {
	st := newMockStore(map[string]string{}) // 登録済みクライアントなし
	h := &AuthHandler{store: st, servers: config.Servers{}}
	srv := &config.Server{
		Name: "testserver",
		OAuth2: &config.OAuth2{
			ClientID: "upstream",
			AuthURL:  "https://auth.example.com/auth",
			TokenURL: "https://auth.example.com/token",
		},
	}
	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodGet,
		"/testserver/auth/login?client_id=unknown&redirect_uri=https://example.com/cb&code_challenge=abc&code_challenge_method=S256",
		nil,
	)
	rw := httptest.NewRecorder()

	h.LoginEndpoint(rw, req, srv)

	require.Equal(t, http.StatusUnauthorized, rw.Code)
}

func TestLoginEndpoint_MismatchedRedirectURI(t *testing.T) {
	clientReg := ClientRegistration{
		ClientID:     "client1",
		RedirectURIs: []string{"https://registered.example.com/callback"},
	}
	regJSON, _ := json.Marshal(clientReg)
	st := newMockStore(map[string]string{
		"oauth_client:client1": string(regJSON),
	})
	h := &AuthHandler{store: st, servers: config.Servers{}}
	srv := &config.Server{
		Name: "testserver",
		OAuth2: &config.OAuth2{
			ClientID: "upstream",
			AuthURL:  "https://auth.example.com/auth",
			TokenURL: "https://auth.example.com/token",
		},
	}
	// 登録されていない redirect_uri を指定
	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodGet,
		"/testserver/auth/login?client_id=client1&redirect_uri=https://evil.example.com/cb&code_challenge=abc&code_challenge_method=S256",
		nil,
	)
	rw := httptest.NewRecorder()

	h.LoginEndpoint(rw, req, srv)

	require.Equal(t, http.StatusBadRequest, rw.Code)
}

func TestLoginEndpoint_ValidClientAndRedirectURI(t *testing.T) {
	clientReg := ClientRegistration{
		ClientID:     "client1",
		RedirectURIs: []string{"https://app.example.com/callback"},
	}
	regJSON, _ := json.Marshal(clientReg)
	st := newMockStore(map[string]string{
		"oauth_client:client1": string(regJSON),
	})
	h := NewAuthHandler(st, config.Servers{})
	srv := &config.Server{
		Name: "testserver",
		OAuth2: &config.OAuth2{
			ClientID: "upstream",
			AuthURL:  "https://auth.example.com/auth",
			TokenURL: "https://auth.example.com/token",
		},
	}
	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodGet,
		"/testserver/auth/login?client_id=client1&redirect_uri=https://app.example.com/callback&code_challenge=abc&code_challenge_method=S256&state=st",
		nil,
	)
	req.Host = "gateway.example.com"
	rw := httptest.NewRecorder()

	h.LoginEndpoint(rw, req, srv)

	// 上流 OAuth2 サーバーへリダイレクトされる
	require.Equal(t, http.StatusFound, rw.Code)
}

// --- TokenEndpoint: client_id 不一致 ---

func TestTokenEndpoint_ClientIDMismatch(t *testing.T) {
	verifier := generateRandomString(43)
	challenge := generateS256Challenge(verifier)
	authCodeData := AuthCodeData{
		ClientID:         "client1",
		CodeChallenge:    challenge,
		UpstreamTokenKey: "upstream_token:abc",
	}
	authCodeJSON, _ := json.Marshal(authCodeData)

	st := newMockStore(map[string]string{
		"auth_code:testcode": string(authCodeJSON),
	})
	h := &AuthHandler{store: st, servers: config.Servers{}}
	srv := &config.Server{Name: "testserver"}

	body := fmt.Sprintf(
		"grant_type=authorization_code&code=testcode&code_verifier=%s&client_id=wrong_client",
		verifier,
	)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost,
		"/testserver/auth/token", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rw := httptest.NewRecorder()

	h.TokenEndpoint(rw, req, srv)

	require.Equal(t, http.StatusUnauthorized, rw.Code)
}

// --- encryptToken / decryptToken ---

func TestEncryptDecryptToken(t *testing.T) {
	h := NewAuthHandler(newMockStore(map[string]string{}), config.Servers{})
	plaintext := []byte(`{"access_token":"tok","token_type":"Bearer"}`)

	encrypted, err := h.encryptToken(plaintext)
	require.NoError(t, err)
	require.NotEmpty(t, encrypted)
	require.NotEqual(t, string(plaintext), encrypted)

	decrypted, err := h.decryptToken(encrypted)
	require.NoError(t, err)
	require.Equal(t, plaintext, decrypted)
}

func TestEncryptDecryptToken_TamperDetected(t *testing.T) {
	h := NewAuthHandler(newMockStore(map[string]string{}), config.Servers{})
	plaintext := []byte(`{"access_token":"tok"}`)

	encrypted, err := h.encryptToken(plaintext)
	require.NoError(t, err)

	// 改ざん: 末尾1バイト変更
	enc := []byte(encrypted)
	enc[len(enc)-1] ^= 0xFF
	_, err = h.decryptToken(string(enc))
	require.Error(t, err, "tampered ciphertext should fail decryption")
}

// --- resolveUpstreamClient ---

func TestResolveUpstreamClient(t *testing.T) {
	mapped := []config.OAuth2Client{{
		DownstreamClientID: "client1",
		ClientID:           "mapped-client",
		ClientSecret:       "mapped-secret",
	}}
	tests := []struct {
		name       string
		oauth2     *config.OAuth2
		downstream string
		wantID     string
		wantSecret string
		wantErr    bool
	}{
		{
			name:       "マッピング済み",
			oauth2:     &config.OAuth2{ClientID: "shared", Clients: mapped},
			downstream: "client1",
			wantID:     "mapped-client",
			wantSecret: "mapped-secret",
		},
		{
			name:       "未登録は既定で拒否",
			oauth2:     &config.OAuth2{ClientID: "shared", Clients: mapped},
			downstream: "other",
			wantErr:    true,
		},
		{
			name: "未登録でも default なら共用クライアント",
			oauth2: &config.OAuth2{
				ClientID:      "shared",
				ClientSecret:  "shared-secret",
				UnknownClient: config.OAuth2UnknownClientDefault,
				Clients:       mapped,
			},
			downstream: "other",
			wantID:     "shared",
			wantSecret: "shared-secret",
		},
		{
			name:       "clients 未設定なら共用クライアント",
			oauth2:     &config.OAuth2{ClientID: "shared", ClientSecret: "shared-secret"},
			downstream: "client1",
			wantID:     "shared",
			wantSecret: "shared-secret",
		},
		{
			name: "clients 未設定でも明示的に拒否できる",
			oauth2: &config.OAuth2{
				ClientID:      "shared",
				UnknownClient: config.OAuth2UnknownClientReject,
			},
			downstream: "client1",
			wantErr:    true,
		},
		{
			name:       "oauth2 未設定",
			oauth2:     nil,
			downstream: "client1",
			wantErr:    true,
		},
	}
	h := NewAuthHandler(newMockStore(map[string]string{}), config.Servers{})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := &config.Server{Name: "myserver", OAuth2: tt.oauth2}
			gotID, gotSecret, err := h.resolveUpstreamClient(srv, tt.downstream)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.wantID, gotID)
			require.Equal(t, tt.wantSecret, gotSecret)
		})
	}
}

// --- LoginEndpoint: 下流クライアント → 上流クライアントのマッピング ---

// newMappedLoginHandler は client1 を DCR 済みクライアントとして持つハンドラを返す。
func newMappedLoginHandler(t *testing.T) (*AuthHandler, *mockStore) {
	t.Helper()
	regJSON, err := json.Marshal(ClientRegistration{
		ClientID:     "client1",
		RedirectURIs: []string{"https://app.example.com/callback"},
	})
	require.NoError(t, err)
	st := newMockStore(map[string]string{"oauth_client:client1": string(regJSON)})
	return NewAuthHandler(st, config.Servers{}), st
}

func mappedLoginServer(oauth2 *config.OAuth2) *config.Server {
	return &config.Server{Name: "myserver", OAuth2: oauth2}
}

func mappedLoginRequest(t *testing.T) *http.Request {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet,
		"/myserver/auth/login?client_id=client1"+
			"&redirect_uri=https://app.example.com/callback"+
			"&code_challenge=abc&code_challenge_method=S256&state=st", nil)
	req.Host = "gateway.example.com"
	return req
}

// upstreamAuthQuery は Location ヘッダーの上流認可 URL のクエリを返す。
func upstreamAuthQuery(t *testing.T, rw *httptest.ResponseRecorder) url.Values {
	t.Helper()
	loc, err := url.Parse(rw.Header().Get("Location"))
	require.NoError(t, err)
	return loc.Query()
}

// hashedSecretKeyPrefix は secretStoreKey（store.SecretKey）のキーの先頭。ストアに永続化される
// 形式なので、実装の定数を参照せずリテラルで固定する（変わればアップグレードで既存の
// セッションとリフレッシュトークンが読めなくなる）。
const hashedSecretKeyPrefix = "sha256/"

// storedAuthSession は store に保存された唯一の認証セッションを返す。
func storedAuthSession(t *testing.T, h *AuthHandler, st *mockStore) AuthSession {
	t.Helper()
	for k, v := range st.data {
		if !strings.HasPrefix(k, hashedSecretKeyPrefix+authSessionKeyPrefix) {
			continue
		}
		session, err := h.decodeAuthSession(v)
		require.NoError(t, err)
		return session
	}
	t.Fatal("auth_session should be stored")
	return AuthSession{}
}

func TestLoginEndpoint_MappedUpstreamClient(t *testing.T) {
	h, st := newMappedLoginHandler(t)
	srv := mappedLoginServer(&config.OAuth2{
		ClientID:     "shared",
		ClientSecret: "shared-secret",
		AuthURL:      "https://auth.example.com/auth",
		TokenURL:     "https://auth.example.com/token",
		Clients: []config.OAuth2Client{{
			DownstreamClientID: "client1",
			ClientID:           "mapped-client",
			ClientSecret:       "mapped-secret",
		}},
	})
	rw := httptest.NewRecorder()

	h.LoginEndpoint(rw, mappedLoginRequest(t), srv)

	require.Equal(t, http.StatusFound, rw.Code)
	require.Equal(t, "mapped-client", upstreamAuthQuery(t, rw).Get("client_id"))

	session := storedAuthSession(t, h, st)
	require.Equal(t, "mapped-client", session.OAuth2ClientID)
	require.Equal(t, "mapped-secret", session.OAuth2ClientSecret)
}

func TestLoginEndpoint_UnmappedUpstreamClientRejected(t *testing.T) {
	h, _ := newMappedLoginHandler(t)
	srv := mappedLoginServer(&config.OAuth2{
		ClientID:     "shared",
		ClientSecret: "shared-secret",
		AuthURL:      "https://auth.example.com/auth",
		TokenURL:     "https://auth.example.com/token",
		Clients: []config.OAuth2Client{{
			DownstreamClientID: "other",
			ClientID:           "mapped-client",
		}},
	})
	rw := httptest.NewRecorder()

	h.LoginEndpoint(rw, mappedLoginRequest(t), srv)

	require.Equal(t, http.StatusUnauthorized, rw.Code)
}

func TestLoginEndpoint_UnmappedUpstreamClientDefault(t *testing.T) {
	h, _ := newMappedLoginHandler(t)
	srv := mappedLoginServer(&config.OAuth2{
		ClientID:      "shared",
		ClientSecret:  "shared-secret",
		AuthURL:       "https://auth.example.com/auth",
		TokenURL:      "https://auth.example.com/token",
		UnknownClient: config.OAuth2UnknownClientDefault,
		Clients: []config.OAuth2Client{{
			DownstreamClientID: "other",
			ClientID:           "mapped-client",
		}},
		AuthParams: map[string]string{"prompt": "consent"},
	})
	rw := httptest.NewRecorder()

	h.LoginEndpoint(rw, mappedLoginRequest(t), srv)

	require.Equal(t, http.StatusFound, rw.Code)
	q := upstreamAuthQuery(t, rw)
	require.Equal(t, "shared", q.Get("client_id"))
	require.Equal(t, "consent", q.Get("prompt"))
}

func TestLoginEndpoint_NoAuthParams(t *testing.T) {
	h, _ := newMappedLoginHandler(t)
	srv := mappedLoginServer(&config.OAuth2{
		ClientID:     "shared",
		ClientSecret: "shared-secret",
		AuthURL:      "https://auth.example.com/auth",
		TokenURL:     "https://auth.example.com/token",
	})
	rw := httptest.NewRecorder()

	h.LoginEndpoint(rw, mappedLoginRequest(t), srv)

	require.Equal(t, http.StatusFound, rw.Code)
	require.NotContains(t, upstreamAuthQuery(t, rw), "prompt")
}

// マッピングした上流クライアントは、コールバックで作られる refresh_session まで届く。
func TestLoginEndpoint_MappedUpstreamClientReachesRefreshSession(t *testing.T) {
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "upstream-access-token",
			"token_type":    "Bearer",
			"refresh_token": "upstream-refresh-token",
		})
	}))
	defer tokenSrv.Close()

	regJSON, err := json.Marshal(ClientRegistration{
		ClientID:     "client1",
		RedirectURIs: []string{"https://app.example.com/callback"},
	})
	require.NoError(t, err)
	st := newMockStore(map[string]string{"oauth_client:client1": string(regJSON)})
	h := NewAuthHandler(st, config.Servers{},
		WithEncryptKey(make([]byte, 32)), WithHTTPClient(http.DefaultClient))
	srv := mappedLoginServer(&config.OAuth2{
		ClientID:     "shared",
		ClientSecret: "shared-secret",
		AuthURL:      "https://auth.example.com/auth",
		TokenURL:     tokenSrv.URL + "/token",
		Clients: []config.OAuth2Client{{
			DownstreamClientID: "client1",
			ClientID:           "mapped-client",
			ClientSecret:       "mapped-secret",
		}},
	})

	rw := httptest.NewRecorder()
	h.LoginEndpoint(rw, mappedLoginRequest(t), srv)
	require.Equal(t, http.StatusFound, rw.Code)
	sessionID := upstreamAuthQuery(t, rw).Get("state")
	require.NotEmpty(t, sessionID)

	cbReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet,
		"/myserver/auth/callback?state="+sessionID+"&code=upstream-code", nil)
	cbReq.Host = "gateway.example.com"
	cbRW := httptest.NewRecorder()
	h.CallbackEndpoint(cbRW, cbReq, srv)
	require.Equal(t, http.StatusFound, cbRW.Code)

	encrypted, ok := st.data[secretStoreKey(refreshSessionKeyPrefix, "upstream-refresh-token")]
	require.True(t, ok, "refresh_session should be stored")
	rtSessionJSON, err := h.decryptToken(encrypted)
	require.NoError(t, err)
	var rtSession RefreshTokenSession
	require.NoError(t, json.Unmarshal(rtSessionJSON, &rtSession))
	require.Equal(t, "mapped-client", rtSession.OAuth2ClientID)
	require.Equal(t, "mapped-secret", rtSession.OAuth2ClientSecret)
}

// manifold 側に同意済みスキップの経路は無く、同じ client_id でも毎回上流へ送る。
func TestLoginEndpoint_AlwaysRedirectsUpstream(t *testing.T) {
	h, _ := newMappedLoginHandler(t)
	srv := mappedLoginServer(&config.OAuth2{
		ClientID:     "shared",
		ClientSecret: "shared-secret",
		AuthURL:      "https://auth.example.com/auth",
		TokenURL:     "https://auth.example.com/token",
	})

	for range 2 {
		rw := httptest.NewRecorder()
		h.LoginEndpoint(rw, mappedLoginRequest(t), srv)
		require.Equal(t, http.StatusFound, rw.Code)
		require.Contains(t, rw.Header().Get("Location"), "https://auth.example.com/auth")
	}
}

// --- LoginEndpoint: MCPServerName がセッションに保存される ---

func TestLoginEndpoint_SessionStoresMCPServerName(t *testing.T) {
	clientReg := ClientRegistration{
		ClientID:     "client1",
		RedirectURIs: []string{"https://app.example.com/callback"},
	}
	regJSON, _ := json.Marshal(clientReg)
	st := newMockStore(map[string]string{
		"oauth_client:client1": string(regJSON),
	})
	h := NewAuthHandler(st, config.Servers{})
	srv := &config.Server{
		Name: "myserver",
		OAuth2: &config.OAuth2{
			ClientID: "upstream",
			AuthURL:  "https://auth.example.com/auth",
			TokenURL: "https://auth.example.com/token",
		},
	}

	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodGet,
		"/myserver/auth/login?client_id=client1&redirect_uri=https://app.example.com/callback&code_challenge=abc&code_challenge_method=S256&state=st",
		nil,
	)
	req.Host = "gateway.example.com"
	rw := httptest.NewRecorder()

	h.LoginEndpoint(rw, req, srv)

	require.Equal(t, http.StatusFound, rw.Code)

	// 保存されたセッションに MCPServerName が設定されていることを確認
	require.Equal(t, "myserver", storedAuthSession(t, h, st).MCPServerName)
}

// --- CallbackEndpoint: MCPServerName が authCodeData に保存される ---

func TestCallbackEndpoint_AuthCodeStoresMCPServerName(t *testing.T) {
	// 上流トークンエンドポイントのモック
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{ //nolint: errcheck
			"access_token": "upstream-access-token",
			"token_type":   "Bearer",
			"expires_in":   3600,
		})
	}))
	defer tokenSrv.Close()

	session := AuthSession{
		ClientID:             "client1",
		RedirectURI:          "http://localhost:3000/callback",
		State:                "mystate",
		CodeChallenge:        "challenge",
		CodeChallengeMethod:  "S256",
		OAuth2ClientID:       "upstream-client",
		OAuth2ClientSecret:   "",
		OAuth2TokenURL:       tokenSrv.URL + "/token",
		UpstreamCodeVerifier: "verifier",
		MCPServerName:        "myserver",
	}
	sessionJSON, _ := json.Marshal(session)
	st := newMockStore(map[string]string{
		"auth_session:mystate": string(sessionJSON),
	})
	encKey := make([]byte, 32)
	h := NewAuthHandler(st, config.Servers{}, WithEncryptKey(encKey))
	h.httpClient = http.DefaultClient // テスト用にプライベートIP制限を無効化
	srv := &config.Server{
		Name: "myserver",
		OAuth2: &config.OAuth2{
			ClientID: "upstream-client",
			TokenURL: tokenSrv.URL + "/token",
		},
	}

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet,
		"/myserver/auth/callback?state=mystate&code=upstream-code", nil)
	req.Host = "gateway.example.com"
	rw := httptest.NewRecorder()

	h.CallbackEndpoint(rw, req, srv)

	require.Equal(t, http.StatusFound, rw.Code)

	// 保存された authCode に MCPServerName が設定されていることを確認
	var authCodeKey string
	for k := range st.data {
		if strings.HasPrefix(k, hashedSecretKeyPrefix+authCodeKeyPrefix) {
			authCodeKey = k
			break
		}
	}
	require.NotEmpty(t, authCodeKey, "auth_code should be stored")

	var authCodeData AuthCodeData
	require.NoError(t, json.Unmarshal([]byte(st.data[authCodeKey]), &authCodeData))
	require.Equal(t, "myserver", authCodeData.MCPServerName)
}

// --- discoverOAuth2: DCR に refresh_token が含まれる ---

func TestDiscoverOAuth2_DCR_GrantTypesIncludeRefreshToken(t *testing.T) {
	var receivedGrantTypes []string

	var authServerURL string
	authSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		issuer := authServerURL
		switch r.URL.Path {
		case "/.well-known/oauth-authorization-server":
			json.NewEncoder(w).Encode(map[string]any{ //nolint: errcheck
				"issuer":                           issuer,
				"authorization_endpoint":           issuer + "/auth",
				"token_endpoint":                   issuer + "/token",
				"registration_endpoint":            issuer + "/register",
				"response_types_supported":         []string{"code"},
				"grant_types_supported":            []string{"authorization_code", "refresh_token"},
				"code_challenge_methods_supported": []string{"S256"},
			})
		case "/register":
			var req struct {
				GrantTypes []string `json:"grant_types"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			receivedGrantTypes = req.GrantTypes
			w.WriteHeader(http.StatusCreated)
			json.NewEncoder(w).Encode(map[string]any{ //nolint: errcheck
				"client_id":     "new-client-id",
				"client_secret": "",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer authSrv.Close()
	authServerURL = authSrv.URL

	var metaServerURL, mcpServerURL string
	metaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{ //nolint: errcheck
			// RFC 9728 §3.3: resource はリクエスト先 URL (MCP バックエンド) と一致する
			"resource":              mcpServerURL,
			"authorization_servers": []string{authServerURL},
		})
	}))
	defer metaSrv.Close()
	metaServerURL = metaSrv.URL

	mcpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Www-Authenticate",
			fmt.Sprintf(`Bearer resource_metadata="%s"`, metaServerURL))
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer mcpSrv.Close()
	mcpServerURL = mcpSrv.URL

	h := &AuthHandler{
		servers: config.Servers{
			"testsrv": &config.Server{Name: "testsrv"},
		},
	}
	srv := &config.Server{
		Name:      "testsrv",
		Transport: config.MCPTransportHTTP,
		URL:       mcpSrv.URL,
	}

	_, err := h.discoverOAuth2(t.Context(), srv, "http://gateway.example.com")
	require.NoError(t, err)

	require.Contains(t, receivedGrantTypes, "authorization_code")
	require.Contains(t, receivedGrantTypes, "refresh_token")
}

// --- handleRefreshTokenGrant (TokenEndpoint 経由) ---

func TestTokenEndpoint_RefreshToken_MissingToken(t *testing.T) {
	h := NewAuthHandler(newMockStore(map[string]string{}), config.Servers{})
	srv := &config.Server{Name: "testserver"}

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost,
		"/testserver/auth/token", strings.NewReader("grant_type=refresh_token"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rw := httptest.NewRecorder()

	h.TokenEndpoint(rw, req, srv)

	require.Equal(t, http.StatusBadRequest, rw.Code)
}

func TestTokenEndpoint_RefreshToken_SessionNotFound(t *testing.T) {
	h := NewAuthHandler(newMockStore(map[string]string{}), config.Servers{})
	srv := &config.Server{Name: "testserver"}

	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/testserver/auth/token",
		strings.NewReader("grant_type=refresh_token&refresh_token=unknown"),
	)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rw := httptest.NewRecorder()

	h.TokenEndpoint(rw, req, srv)

	require.Equal(t, http.StatusBadRequest, rw.Code)
}

func TestTokenEndpoint_RefreshToken_InvalidSessionData(t *testing.T) {
	st := newMockStore(map[string]string{
		"refresh_session:bad-token": "not-valid-encrypted-data",
	})
	h := NewAuthHandler(st, config.Servers{})
	srv := &config.Server{Name: "testserver"}

	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/testserver/auth/token",
		strings.NewReader("grant_type=refresh_token&refresh_token=bad-token"),
	)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rw := httptest.NewRecorder()

	h.TokenEndpoint(rw, req, srv)

	require.Equal(t, http.StatusUnauthorized, rw.Code)
}

func TestTokenEndpoint_RefreshToken_ClientIDMismatch(t *testing.T) {
	encKey := make([]byte, 32)
	st := newMockStore(map[string]string{})
	h := NewAuthHandler(st, config.Servers{}, WithEncryptKey(encKey))

	rtSession := RefreshTokenSession{
		ClientID:       "registered-client",
		OAuth2TokenURL: "https://auth.example.com/token",
	}
	rtSessionJSON, _ := json.Marshal(rtSession)
	encrypted, err := h.encryptToken(rtSessionJSON)
	require.NoError(t, err)
	st.data["refresh_session:mytoken"] = encrypted

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost,
		"/testserver/auth/token",
		strings.NewReader("grant_type=refresh_token&refresh_token=mytoken&client_id=other-client"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rw := httptest.NewRecorder()

	h.TokenEndpoint(rw, req, &config.Server{Name: "testserver"})

	require.Equal(t, http.StatusUnauthorized, rw.Code)
}

func TestTokenEndpoint_RefreshToken_UpstreamFails(t *testing.T) {
	upstreamSrv := httptest.NewServer(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "invalid_grant"})
		}),
	)
	defer upstreamSrv.Close()

	encKey := make([]byte, 32)
	st := newMockStore(map[string]string{})
	h := NewAuthHandler(st, config.Servers{}, WithEncryptKey(encKey))
	h.httpClient = http.DefaultClient

	rtSession := RefreshTokenSession{
		OAuth2ClientID: "upstream-client",
		OAuth2TokenURL: upstreamSrv.URL + "/token",
	}
	rtSessionJSON, _ := json.Marshal(rtSession)
	encrypted, err := h.encryptToken(rtSessionJSON)
	require.NoError(t, err)
	st.data["refresh_session:mytoken"] = encrypted

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost,
		"/testserver/auth/token",
		strings.NewReader("grant_type=refresh_token&refresh_token=mytoken"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rw := httptest.NewRecorder()

	h.TokenEndpoint(rw, req, &config.Server{Name: "testserver"})

	require.Equal(t, http.StatusUnauthorized, rw.Code)
}

func TestTokenEndpoint_RefreshToken_Success(t *testing.T) {
	upstreamSrv := httptest.NewServer(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			require.NoError(t, r.ParseForm())
			require.Equal(t, "refresh_token", r.FormValue("grant_type"))
			require.Equal(t, "old-refresh-token", r.FormValue("refresh_token"))
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "new-access-token",
				"token_type":    "Bearer",
				"expires_in":    3600,
				"refresh_token": "new-refresh-token",
			})
		}),
	)
	defer upstreamSrv.Close()

	encKey := make([]byte, 32)
	st := newMockStore(map[string]string{})
	h := NewAuthHandler(st, config.Servers{}, WithEncryptKey(encKey))
	h.httpClient = http.DefaultClient

	rtSession := RefreshTokenSession{
		ClientID:       "client1",
		OAuth2ClientID: "upstream-client",
		OAuth2TokenURL: upstreamSrv.URL + "/token",
	}
	rtSessionJSON, _ := json.Marshal(rtSession)
	encrypted, err := h.encryptToken(rtSessionJSON)
	require.NoError(t, err)
	st.data["refresh_session:old-refresh-token"] = encrypted

	body := "grant_type=refresh_token&refresh_token=old-refresh-token&client_id=client1"
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost,
		"/testserver/auth/token", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rw := httptest.NewRecorder()

	h.TokenEndpoint(rw, req, &config.Server{Name: "testserver"})

	require.Equal(t, http.StatusOK, rw.Code)
	require.Equal(t, "application/json", rw.Header().Get("Content-Type"))

	var resp map[string]any
	require.NoError(t, json.Unmarshal(rw.Body.Bytes(), &resp))
	require.Equal(t, "new-access-token", resp["access_token"])
	require.Equal(t, "new-refresh-token", resp["refresh_token"])

	// 古いセッションが削除され、新しいセッションが保存されていることを確認
	_, oldExists := st.data["refresh_session:old-refresh-token"]
	require.False(t, oldExists, "old refresh session should be deleted")
	_, newExists := st.data[secretStoreKey(refreshSessionKeyPrefix, "new-refresh-token")]
	require.True(t, newExists, "new refresh session should be stored")
}

// --- CallbackEndpoint: 上流が refresh_token を返す場合 ---

func TestCallbackEndpoint_StoresRefreshSession(t *testing.T) {
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "upstream-access-token",
			"token_type":    "Bearer",
			"expires_in":    3600,
			"refresh_token": "upstream-refresh-token",
		})
	}))
	defer tokenSrv.Close()

	session := AuthSession{
		ClientID:             "client1",
		RedirectURI:          "http://localhost:3000/callback",
		State:                "mystate",
		CodeChallenge:        "challenge",
		CodeChallengeMethod:  "S256",
		OAuth2ClientID:       "upstream-client",
		OAuth2ClientSecret:   "upstream-secret",
		OAuth2TokenURL:       tokenSrv.URL + "/token",
		UpstreamCodeVerifier: "verifier",
		MCPServerName:        "myserver",
	}
	sessionJSON, _ := json.Marshal(session)
	st := newMockStore(map[string]string{
		"auth_session:mystate": string(sessionJSON),
	})
	encKey := make([]byte, 32)
	h := NewAuthHandler(st, config.Servers{}, WithEncryptKey(encKey))
	h.httpClient = http.DefaultClient
	srv := &config.Server{
		Name: "myserver",
		OAuth2: &config.OAuth2{
			ClientID: "upstream-client",
			TokenURL: tokenSrv.URL + "/token",
		},
	}

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet,
		"/myserver/auth/callback?state=mystate&code=upstream-code", nil)
	req.Host = "gateway.example.com"
	rw := httptest.NewRecorder()

	h.CallbackEndpoint(rw, req, srv)

	require.Equal(t, http.StatusFound, rw.Code)

	// refresh_session が暗号化されて保存されていることを確認
	encryptedRTSession, exists := st.data[secretStoreKey(refreshSessionKeyPrefix, "upstream-refresh-token")]
	require.True(t, exists, "refresh_session should be stored when upstream returns refresh_token")

	// 復号して内容を確認
	rtSessionJSON, err := h.decryptToken(encryptedRTSession)
	require.NoError(t, err)
	var rtSession RefreshTokenSession
	require.NoError(t, json.Unmarshal(rtSessionJSON, &rtSession))
	require.Equal(t, "upstream-client", rtSession.OAuth2ClientID)
	require.Equal(t, "upstream-secret", rtSession.OAuth2ClientSecret)
	require.Equal(t, tokenSrv.URL+"/token", rtSession.OAuth2TokenURL)
	require.Equal(t, "client1", rtSession.ClientID)
	require.Equal(t, "myserver", rtSession.MCPServerName)
}

// --- resourceURLFromMetaURL ---

func TestResourceURLFromMetaURL(t *testing.T) {
	tests := []struct {
		name    string
		metaURL string
		want    string
	}{
		{
			name:    "パスなし（ルートリソース）",
			metaURL: "https://example.com/.well-known/oauth-protected-resource",
			want:    "https://example.com",
		},
		{
			name:    "パスあり（/mcp）",
			metaURL: "https://mcp.notion.com/.well-known/oauth-protected-resource/mcp",
			want:    "https://mcp.notion.com/mcp",
		},
		{
			name:    "パスあり（/mcp/notion）",
			metaURL: "https://host/.well-known/oauth-protected-resource/mcp/notion",
			want:    "https://host/mcp/notion",
		},
		{
			name:    "HTTP スキーム",
			metaURL: "http://localhost:9999/.well-known/oauth-protected-resource/mcp/srv",
			want:    "http://localhost:9999/mcp/srv",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := resourceURLFromMetaURL(tt.metaURL)
			require.Equal(t, tt.want, got)
		})
	}
}

// --- RegisterRoutes ---

func TestRegisterRoutes(t *testing.T) {
	mux := http.NewServeMux()
	h := NewAuthHandler(nil, config.Servers{})
	middleware := func(next http.HandlerFunc) http.HandlerFunc {
		return next
	}
	// RegisterRoutesがパニックしないことを確認
	require.NotPanics(t, func() {
		h.RegisterRoutes(mux, "server_name", middleware)
	})
}

// --- スパン記録テスト用ヘルパー ---

func setupTracerProvider(t *testing.T) *tracetest.InMemoryExporter {
	t.Helper()
	exporter := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	original := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	t.Cleanup(func() {
		otel.SetTracerProvider(original)
		exporter.Reset()
	})
	return exporter
}

func spanByNameSuffix(spans tracetest.SpanStubs, suffix string) (tracetest.SpanStub, bool) {
	for _, s := range spans {
		if strings.HasSuffix(s.Name, suffix) {
			return s, true
		}
	}
	return tracetest.SpanStub{}, false
}

// --- RegisterClientEndpoint: スパンのエラー記録 ---

func TestRegisterClientEndpoint_InvalidJSON_SpanRecordsError(t *testing.T) {
	exporter := setupTracerProvider(t)

	h := &AuthHandler{}
	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/test/auth/clients",
		strings.NewReader("invalid json"),
	)
	rw := httptest.NewRecorder()

	h.RegisterClientEndpoint(rw, req, &config.Server{Name: "test"})

	require.Equal(t, http.StatusBadRequest, rw.Code)
	spans := exporter.GetSpans()
	span, found := spanByNameSuffix(spans, "httphandler/AuthHandler/RegisterClientEndpoint")
	require.True(t, found, "span not found")
	require.Equal(t, codes.Error, span.Status.Code)
}

func TestRegisterClientEndpoint_InvalidRedirectURIScheme_SpanRecordsError(t *testing.T) {
	exporter := setupTracerProvider(t)

	h := &AuthHandler{}
	reqBody := `{"redirect_uris": ["http://evil.com/callback"]}`
	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/test/auth/clients",
		strings.NewReader(reqBody),
	)
	rw := httptest.NewRecorder()

	h.RegisterClientEndpoint(rw, req, &config.Server{Name: "test"})

	require.Equal(t, http.StatusBadRequest, rw.Code)
	spans := exporter.GetSpans()
	span, found := spanByNameSuffix(spans, "httphandler/AuthHandler/RegisterClientEndpoint")
	require.True(t, found, "span not found")
	require.Equal(t, codes.Error, span.Status.Code)
}

func TestRegisterClientEndpoint_Success_SpanNoError(t *testing.T) {
	exporter := setupTracerProvider(t)

	st := newMockStore(map[string]string{})
	h := NewAuthHandler(st, config.Servers{})
	reqBody := `{"redirect_uris": ["http://localhost:3000/callback"]}`
	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/test/auth/clients",
		strings.NewReader(reqBody),
	)
	rw := httptest.NewRecorder()

	h.RegisterClientEndpoint(rw, req, &config.Server{Name: "test"})

	require.Equal(t, http.StatusCreated, rw.Code)
	spans := exporter.GetSpans()
	span, found := spanByNameSuffix(spans, "httphandler/AuthHandler/RegisterClientEndpoint")
	require.True(t, found, "span not found")
	require.Equal(t, codes.Unset, span.Status.Code)
}

// --- RegisterClientEndpointByClaudeCode: スパンのエラー記録 ---

func TestRegisterClientEndpointByClaudeCode_InvalidJSON_SpanRecordsError(t *testing.T) {
	exporter := setupTracerProvider(t)

	h := &AuthHandler{}
	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/register",
		strings.NewReader("invalid json"),
	)
	rw := httptest.NewRecorder()

	h.RegisterClientEndpointByClaudeCode(rw, req)

	require.Equal(t, http.StatusBadRequest, rw.Code)
	spans := exporter.GetSpans()
	span, found := spanByNameSuffix(
		spans,
		"httphandler/AuthHandler/RegisterClientEndpointByClaudeCode",
	)
	require.True(t, found, "span not found")
	require.Equal(t, codes.Error, span.Status.Code)
}

// --- CallbackEndpoint: スパンのエラー記録 ---

func TestCallbackEndpoint_InvalidSessionJSON_SpanRecordsError(t *testing.T) {
	exporter := setupTracerProvider(t)

	st := newMockStore(map[string]string{
		"auth_session:validstate": "THIS IS NOT JSON",
	})
	h := &AuthHandler{store: st, servers: config.Servers{}}
	srv := &config.Server{Name: "testserver"}

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet,
		"/testserver/auth/callback?state=validstate&code=somecode", nil)
	rw := httptest.NewRecorder()

	h.CallbackEndpoint(rw, req, srv)

	require.Equal(t, http.StatusInternalServerError, rw.Code)
	spans := exporter.GetSpans()
	span, found := spanByNameSuffix(spans, "httphandler/AuthHandler/CallbackEndpoint")
	require.True(t, found, "span not found")
	require.Equal(t, codes.Error, span.Status.Code)
}

// --- TokenEndpoint: スパンのエラー記録 ---

func TestTokenEndpoint_InvalidAuthCodeJSON_SpanRecordsError(t *testing.T) {
	exporter := setupTracerProvider(t)

	st := newMockStore(map[string]string{
		"auth_code:testcode": "THIS IS NOT JSON",
	})
	h := &AuthHandler{store: st, servers: config.Servers{}}
	srv := &config.Server{Name: "testserver"}

	body := "grant_type=authorization_code&code=testcode&code_verifier=verifier"
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost,
		"/testserver/auth/token", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rw := httptest.NewRecorder()

	h.TokenEndpoint(rw, req, srv)

	require.Equal(t, http.StatusInternalServerError, rw.Code)
	spans := exporter.GetSpans()
	span, found := spanByNameSuffix(spans, "httphandler/AuthHandler/TokenEndpoint")
	require.True(t, found, "span not found")
	require.Equal(t, codes.Error, span.Status.Code)
}

// --- handleRefreshTokenGrant: スパンのエラー記録 ---

func TestTokenEndpoint_RefreshToken_SessionNotFound_SpanRecordsError(t *testing.T) {
	exporter := setupTracerProvider(t)

	h := NewAuthHandler(newMockStore(map[string]string{}), config.Servers{})
	srv := &config.Server{Name: "testserver"}

	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/testserver/auth/token",
		strings.NewReader("grant_type=refresh_token&refresh_token=unknown"),
	)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rw := httptest.NewRecorder()

	h.TokenEndpoint(rw, req, srv)

	require.Equal(t, http.StatusBadRequest, rw.Code)
	spans := exporter.GetSpans()
	// TokenEndpoint から handleRefreshTokenGrant が呼ばれ、そちらにエラーが記録される
	span, found := spanByNameSuffix(spans, "httphandler/AuthHandler/handleRefreshTokenGrant")
	require.True(t, found, "span not found")
	require.Equal(t, codes.Error, span.Status.Code)
}

// --- sendProbeRequest: スパンのエラー記録 ---

func TestSendProbeRequest_NonUnauthorized_SpanRecordsError(t *testing.T) {
	exporter := setupTracerProvider(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	_, err := sendProbeRequest(context.Background(), srv.URL, nil, nil)
	require.Error(t, err)

	spans := exporter.GetSpans()
	span, found := spanByNameSuffix(spans, "httphandler/AuthHandler/sendProbeRequest")
	require.True(t, found, "span not found")
	require.Equal(t, codes.Error, span.Status.Code)
}

func TestSendProbeRequest_Returns401_SpanNoError(t *testing.T) {
	exporter := setupTracerProvider(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().
			Set("Www-Authenticate", `Bearer resource_metadata="https://example.com/.well-known/oauth-protected-resource"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	_, err := sendProbeRequest(context.Background(), srv.URL, nil, nil)
	require.NoError(t, err)

	spans := exporter.GetSpans()
	span, found := spanByNameSuffix(spans, "httphandler/AuthHandler/sendProbeRequest")
	require.True(t, found, "span not found")
	require.Equal(t, codes.Unset, span.Status.Code)
}

// --- getProtectedResourceMetadata: スパンのエラー記録 ---

func TestGetProtectedResourceMetadata_Empty_SpanRecordsError(t *testing.T) {
	exporter := setupTracerProvider(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{ //nolint: errcheck
			"resource":              "http://example.com/resource",
			"authorization_servers": []string{},
		})
	}))
	defer srv.Close()

	_, err := getProtectedResourceMetadata(
		context.Background(),
		srv.URL,
		"http://example.com/resource",
		http.DefaultClient,
	)
	require.Error(t, err)

	spans := exporter.GetSpans()
	span, found := spanByNameSuffix(spans, "httphandler/AuthHandler/getProtectedResourceMetadata")
	require.True(t, found, "span not found")
	require.Equal(t, codes.Error, span.Status.Code)
}

func TestGetProtectedResourceMetadata_Success_SpanNoError(t *testing.T) {
	exporter := setupTracerProvider(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{ //nolint: errcheck
			"resource":              "http://example.com/resource",
			"authorization_servers": []string{"https://auth.example.com"},
		})
	}))
	defer srv.Close()

	_, err := getProtectedResourceMetadata(
		context.Background(),
		srv.URL,
		"http://example.com/resource",
		http.DefaultClient,
	)
	require.NoError(t, err)

	spans := exporter.GetSpans()
	span, found := spanByNameSuffix(spans, "httphandler/AuthHandler/getProtectedResourceMetadata")
	require.True(t, found, "span not found")
	require.Equal(t, codes.Unset, span.Status.Code)
}

// --- getAuthMetadata: スパンのエラー記録 ---

func TestGetAuthMetadata_Failure_SpanRecordsError(t *testing.T) {
	exporter := setupTracerProvider(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	_, err := getAuthMetadata(context.Background(), srv.URL, http.DefaultClient)
	require.Error(t, err)

	spans := exporter.GetSpans()
	span, found := spanByNameSuffix(spans, "httphandler/AuthHandler/getAuthMetadata")
	require.True(t, found, "span not found")
	require.Equal(t, codes.Error, span.Status.Code)
}

func TestGetAuthMetadata_Success_SpanNoError(t *testing.T) {
	exporter := setupTracerProvider(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		issuer := "http://" + r.Host
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{ //nolint: errcheck
			"issuer":                           issuer,
			"authorization_endpoint":           issuer + "/auth",
			"token_endpoint":                   issuer + "/token",
			"response_types_supported":         []string{"code"},
			"grant_types_supported":            []string{"authorization_code"},
			"code_challenge_methods_supported": []string{"S256"},
		})
	}))
	defer srv.Close()

	_, err := getAuthMetadata(context.Background(), srv.URL, http.DefaultClient)
	require.NoError(t, err)

	spans := exporter.GetSpans()
	span, found := spanByNameSuffix(spans, "httphandler/AuthHandler/getAuthMetadata")
	require.True(t, found, "span not found")
	require.Equal(t, codes.Unset, span.Status.Code)
}

// --- DCR クライアントと登録元 MCP サーバーの束縛 ---

func TestClientAllowedForServer(t *testing.T) {
	tests := []struct {
		name          string
		source        string
		mcpServerName string
		srv           *config.Server
		want          bool
	}{
		{"dcr client on its own server", ClientSourceDCR, "server-a",
			&config.Server{Name: "server-a"}, true},
		{"dcr client on another server", ClientSourceDCR, "server-a",
			&config.Server{Name: "server-b"}, false},
		{"cimd client", ClientSourceCIMD, "",
			&config.Server{Name: "server-b"}, true},
		{"dcr client without a recorded server", ClientSourceDCR, "",
			&config.Server{Name: "server-b"}, true},
		{"server resolved from the registration", ClientSourceDCR, "server-a", nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reg := &StoreClientRegistration{Source: tt.source, MCPServerName: tt.mcpServerName}
			require.Equal(t, tt.want, clientAllowedForServer(reg, tt.srv))
		})
	}
}

// --- LoginEndpoint: DCR クライアントと登録元 MCP サーバーの束縛 ---

// newBoundClientHandler は server-a で DCR 登録された client1 を持つハンドラを返す。
func newBoundClientHandler(t *testing.T, source string) (*AuthHandler, *mockStore) {
	t.Helper()
	regJSON, err := json.Marshal(StoreClientRegistration{
		ClientID:      "client1",
		ClientName:    "Client One",
		RedirectURIs:  []string{"https://app.example.com/callback"},
		MCPServerName: "server-a",
		Source:        source,
	})
	require.NoError(t, err)
	st := newMockStore(map[string]string{"oauth_client:client1": string(regJSON)})
	return NewAuthHandler(st, config.Servers{}), st
}

func boundClientServer(name string) *config.Server {
	return &config.Server{
		Name: name,
		OAuth2: &config.OAuth2{
			ClientID:     "upstream",
			ClientSecret: "upstream-secret",
			AuthURL:      "https://auth.example.com/auth",
			TokenURL:     "https://auth.example.com/token",
		},
	}
}

func boundClientLoginRequest(t *testing.T, serverName string) *http.Request {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet,
		fmt.Sprintf("/%s/auth/login?client_id=client1"+
			"&redirect_uri=https://app.example.com/callback"+
			"&code_challenge=abc&code_challenge_method=S256&state=st", serverName), nil)
	req.Host = "gateway.example.com"
	return req
}

func TestLoginEndpoint_DCRClientRejectedOnAnotherServer(t *testing.T) {
	h, _ := newBoundClientHandler(t, ClientSourceDCR)
	rw := httptest.NewRecorder()

	h.LoginEndpoint(rw, boundClientLoginRequest(t, "server-b"), boundClientServer("server-b"))

	require.Equal(t, http.StatusUnauthorized, rw.Code)
	require.Contains(t, rw.Body.String(), "invalid_client")
	require.Empty(t, rw.Header().Get("Location"),
		"登録元以外のサーバーの上流認可エンドポイントへ進んではいけない")
}

func TestLoginEndpoint_DCRClientAllowedOnRegisteringServer(t *testing.T) {
	h, st := newBoundClientHandler(t, ClientSourceDCR)
	rw := httptest.NewRecorder()

	h.LoginEndpoint(rw, boundClientLoginRequest(t, "server-a"), boundClientServer("server-a"))

	require.Equal(t, http.StatusFound, rw.Code)
	require.Contains(t, rw.Header().Get("Location"), "https://auth.example.com/auth")
	require.Equal(t, "server-a", storedAuthSession(t, h, st).MCPServerName)
}

// 束縛の検証は redirect_uri の照合より前に行うため、未登録の redirect_uri でも
// 400 invalid_redirect_uri ではなく 401 invalid_client になる。
func TestLoginEndpoint_DCRClientBindingCheckedBeforeRedirectURI(t *testing.T) {
	h, _ := newBoundClientHandler(t, ClientSourceDCR)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet,
		"/server-b/auth/login?client_id=client1"+
			"&redirect_uri=https://evil.example.com/cb"+
			"&code_challenge=abc&code_challenge_method=S256&state=st", nil)
	req.Host = "gateway.example.com"
	rw := httptest.NewRecorder()

	h.LoginEndpoint(rw, req, boundClientServer("server-b"))

	require.Equal(t, http.StatusUnauthorized, rw.Code)
	require.Contains(t, rw.Body.String(), "invalid_client")
}

// Source を持たない古い登録レコードは resolveClient が DCR とみなすため、束縛も効く。
func TestLoginEndpoint_LegacyRegistrationWithoutSourceIsBound(t *testing.T) {
	h, _ := newBoundClientHandler(t, "")
	rw := httptest.NewRecorder()

	h.LoginEndpoint(rw, boundClientLoginRequest(t, "server-b"), boundClientServer("server-b"))

	require.Equal(t, http.StatusUnauthorized, rw.Code)
	require.Contains(t, rw.Body.String(), "invalid_client")
}

// CIMD で解決したクライアントは MCPServerName を持たず、MCP サーバーを横断して使える。
func TestLoginEndpoint_CIMDClientIsNotBoundToServer(t *testing.T) {
	h, _, _ := newCIMDTestHandler(t, cimdEnabled(), cimdDocumentHandler(validCIMDDocument()))
	rw := httptest.NewRecorder()

	h.LoginEndpoint(
		rw,
		cimdLoginRequest(t, testCIMDClientID, testCIMDRedirectURI),
		boundClientServer("server-b"),
	)

	require.Equal(t, http.StatusFound, rw.Code)
	require.Contains(t, rw.Header().Get("Location"), "https://auth.example.com/auth")
}

// --- LoginEndpoint: client_id 必須・サーバー解決 ---

func TestLoginEndpoint_EmptyClientID(t *testing.T) {
	h := NewAuthHandler(newMockStore(map[string]string{}), config.Servers{})
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet,
		"/server-a/auth/login?redirect_uri=https://app.example.com/callback"+
			"&code_challenge=abc&code_challenge_method=S256&state=st", nil)
	req.Host = "gateway.example.com"
	rw := httptest.NewRecorder()

	h.LoginEndpoint(rw, req, boundClientServer("server-a"))

	require.Equal(t, http.StatusBadRequest, rw.Code)
	require.Contains(t, rw.Body.String(), "invalid_client_id")
}

func TestLoginEndpoint_ServerResolvedFromRegistration(t *testing.T) {
	h, _ := newBoundClientHandler(t, ClientSourceDCR)
	h.servers = config.Servers{"server-a": boundClientServer("server-a")}
	rw := httptest.NewRecorder()

	h.LoginEndpoint(rw, boundClientLoginRequest(t, "server-a"), nil)

	require.Equal(t, http.StatusFound, rw.Code)
	require.Contains(t, rw.Header().Get("Location"), "https://auth.example.com/auth")
}

func TestLoginEndpoint_OAuth2NotConfiguredForOpenAPIServer(t *testing.T) {
	h, _ := newBoundClientHandler(t, ClientSourceDCR)
	rw := httptest.NewRecorder()

	h.LoginEndpoint(
		rw,
		boundClientLoginRequest(t, "server-a"),
		&config.Server{Name: "server-a", Spec: "local/spec.json"},
	)

	require.Equal(t, http.StatusInternalServerError, rw.Code)
	require.Contains(t, rw.Body.String(), "oauth2 not configured for this server")
}

// headers の Authorization で上流を認証している http バックエンドは、未認証の
// /auth/login で oauth2 に切り替わってはならない。切り替わると、設定した静的な認証が
// 呼び出し元のトークンで上書きされる。probe も送らない。
func TestLoginEndpoint_StaticAuthorizationHeaderDisablesDiscovery(t *testing.T) {
	t.Setenv("TEST", "true")
	probed := false
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		probed = true
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer backend.Close()

	srv := &config.Server{
		Name:         "server-a",
		Transport:    config.MCPTransportHTTP,
		URL:          backend.URL,
		ExtraHeaders: map[string]string{"authorization": "Bearer static-pat"},
	}
	h, _ := newBoundClientHandler(t, ClientSourceDCR)
	rw := httptest.NewRecorder()

	h.LoginEndpoint(rw, boundClientLoginRequest(t, "server-a"), srv)

	require.Equal(t, http.StatusInternalServerError, rw.Code)
	require.Contains(t, rw.Body.String(), "oauth2 not configured for this server")
	require.False(t, probed, "the backend must not be probed")
	require.Nil(t, srv.EffectiveOAuth2())
	require.False(t, srv.RequiresCallerAuth())
}

// probe は設定済みの headers を付けて送る。X-Api-Key のような静的ヘッダーで認証できる
// バックエンドは 401 を返さないので、OAuth が必要だと誤検出しない。
func TestSendProbeRequest_SendsConfiguredHeaders(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "static-key" {
			w.Header().Set("Www-Authenticate", `Bearer resource_metadata="https://example.com/prm"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	// 設定ローダーが小文字にしたキーでも届く。
	_, err := sendProbeRequest(
		context.Background(), srv.URL, nil, map[string]string{"x-api-key": "static-key"},
	)
	require.Error(t, err)
	require.Contains(t, err.Error(), "did not return 401")

	// 設定したヘッダーは probe 自身の Content-Type / Accept を上書きしない。
	var gotContentType string
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotContentType = r.Header.Get("Content-Type")
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer echo.Close()
	_, err = sendProbeRequest(
		context.Background(), echo.URL, nil, map[string]string{"content-type": "text/plain"},
	)
	require.NoError(t, err)
	require.Equal(t, "application/json", gotContentType)
}

// 未設定の環境変数で "Bearer" だけになった Authorization は付けない。付けると 400 を返す
// バックエンドで検出に失敗する。
func TestSendProbeRequest_OmitsAuthorizationWithoutCredentials(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := r.Header["Authorization"]; ok {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	_, err := sendProbeRequest(
		t.Context(), srv.URL, nil, map[string]string{"authorization": "Bearer "},
	)
	require.NoError(t, err)
}

// --- discoverOAuth2: resource の検証 (RFC 9728 §3.3) ---

// newDiscoverTestAuthServer は DCR 可能な認可サーバーを起動してその URL を返す。
func newDiscoverTestAuthServer(t *testing.T) string {
	t.Helper()
	var authURL string
	authSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/oauth-authorization-server":
			json.NewEncoder(w).Encode(map[string]any{ //nolint: errcheck
				"issuer":                           authURL,
				"authorization_endpoint":           authURL + "/auth",
				"token_endpoint":                   authURL + "/token",
				"registration_endpoint":            authURL + "/register",
				"response_types_supported":         []string{"code"},
				"grant_types_supported":            []string{"authorization_code"},
				"code_challenge_methods_supported": []string{"S256"},
			})
		case "/register":
			w.WriteHeader(http.StatusCreated)
			json.NewEncoder(w).Encode(map[string]any{"client_id": "cid"}) //nolint: errcheck
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(authSrv.Close)
	authURL = authSrv.URL
	return authURL
}

// newDiscoverTestBackend は path 配下で MCP を提供するバックエンドを起動する。
// wwwAuth が空でなければ 401 に WWW-Authenticate を付与する。
// resource は PRM が返す resource (空なら srv.URL)、metaPaths は PRM を提供する well-known パス。
func newDiscoverTestBackend(
	t *testing.T,
	authURL, mcpPath, resource string,
	metaPaths []string,
	withResourceMetadata bool,
) *config.Server {
	t.Helper()
	var baseURL string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if slices.Contains(metaPaths, r.URL.Path) {
			res := resource
			if res == "" {
				res = baseURL + mcpPath
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{ //nolint: errcheck
				"resource":              res,
				"authorization_servers": []string{authURL},
			})
			return
		}
		if r.URL.Path == mcpPath {
			if withResourceMetadata {
				w.Header().Set("Www-Authenticate", fmt.Sprintf(
					`Bearer resource_metadata="%s/.well-known/oauth-protected-resource"`, baseURL))
			}
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(backend.Close)
	baseURL = backend.URL
	return &config.Server{
		Name:      "testsrv",
		Transport: config.MCPTransportHTTP,
		URL:       baseURL + mcpPath,
	}
}

func newDiscoverTestHandler() *AuthHandler {
	return &AuthHandler{
		servers: config.Servers{"testsrv": &config.Server{Name: "testsrv"}},
	}
}

// WWW-Authenticate がパス無しの well-known を指し、resource が srv.URL (パス付き) の場合は成功する
func TestDiscoverOAuth2_WWWAuthenticateRootMetaWithPathResource(t *testing.T) {
	authURL := newDiscoverTestAuthServer(t)
	srv := newDiscoverTestBackend(t, authURL, "/mcp", "",
		[]string{"/.well-known/oauth-protected-resource"}, true)

	result, err := newDiscoverTestHandler().discoverOAuth2(t.Context(), srv, "http://gateway.example.com")
	require.NoError(t, err)
	require.Equal(t, "cid", result.ClientID)
	require.Equal(t, authURL+"/token", result.TokenURL)
}

// WWW-Authenticate 由来で resource が srv.URL と一致しない場合は失敗する (なりすまし防止)
func TestDiscoverOAuth2_WWWAuthenticateResourceMismatch(t *testing.T) {
	authURL := newDiscoverTestAuthServer(t)
	srv := newDiscoverTestBackend(t, authURL, "/mcp", "https://evil.example.com/mcp",
		[]string{"/.well-known/oauth-protected-resource"}, true)

	_, err := newDiscoverTestHandler().discoverOAuth2(t.Context(), srv, "http://gateway.example.com")
	require.Error(t, err)
}

// resource_metadata 無し: パス挿入 well-known (RFC 9728 §3.1) で検出できる
func TestDiscoverOAuth2_FallbackPathInsertedWellKnown(t *testing.T) {
	authURL := newDiscoverTestAuthServer(t)
	srv := newDiscoverTestBackend(t, authURL, "/mcp", "",
		[]string{"/.well-known/oauth-protected-resource/mcp"}, false)

	result, err := newDiscoverTestHandler().discoverOAuth2(t.Context(), srv, "http://gateway.example.com")
	require.NoError(t, err)
	require.Equal(t, "cid", result.ClientID)
}

// resource_metadata 無し: ホスト直下の well-known にフォールバックし、従来どおり逆変換 (ホストのみ) で検証する
func TestDiscoverOAuth2_FallbackRootWellKnown(t *testing.T) {
	authURL := newDiscoverTestAuthServer(t)
	// ルート直下の well-known の resource は逆変換結果 (ホストのみ) と一致する必要がある
	var baseURL string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/oauth-protected-resource":
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{ //nolint: errcheck
				"resource":              baseURL,
				"authorization_servers": []string{authURL},
			})
		case "/mcp":
			w.WriteHeader(http.StatusUnauthorized)
		default:
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()
	baseURL = backend.URL
	srv := &config.Server{
		Name:      "testsrv",
		Transport: config.MCPTransportHTTP,
		URL:       baseURL + "/mcp",
	}

	result, err := newDiscoverTestHandler().discoverOAuth2(t.Context(), srv, "http://gateway.example.com")
	require.NoError(t, err)
	require.Equal(t, "cid", result.ClientID)
}

// resource_metadata 無し: resource が逆変換結果と異なる場合は従来どおり失敗する
func TestDiscoverOAuth2_FallbackResourceMismatch(t *testing.T) {
	authURL := newDiscoverTestAuthServer(t)
	srv := newDiscoverTestBackend(t, authURL, "/mcp", "https://evil.example.com/mcp",
		[]string{"/.well-known/oauth-protected-resource"}, false)

	_, err := newDiscoverTestHandler().discoverOAuth2(t.Context(), srv, "http://gateway.example.com")
	require.Error(t, err)
}

// --- 秘匿値（リフレッシュトークン・認可コード・state）がログ・スパンに漏れないこと ---

// captureLogs はテスト中の slog 出力をバッファに集め、終了時に元のロガーへ戻す。
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(
		slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}),
	))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

// spanErrorTexts はスパンに記録されたエラー関連の文字列（ステータス説明・イベント属性）を返す。
func spanErrorTexts(span tracetest.SpanStub) []string {
	texts := []string{span.Status.Description}
	for _, ev := range span.Events {
		texts = append(texts, ev.Name)
		for _, kv := range ev.Attributes {
			texts = append(texts, kv.Value.String())
		}
	}
	return texts
}

func requireSpanErrorWithoutSecret(t *testing.T, span tracetest.SpanStub, secret string) {
	t.Helper()
	require.Equal(t, codes.Error, span.Status.Code)
	require.NotEmpty(t, span.Status.Description)
	for _, text := range spanErrorTexts(span) {
		require.NotContains(t, text, secret, "span must not contain the secret value")
	}
}

func TestTokenEndpoint_RefreshToken_SessionNotFound_DoesNotLeakToken(t *testing.T) {
	logs := captureLogs(t)
	exporter := setupTracerProvider(t)

	const refreshToken = "dummy-upstream-refresh-token-AAAABBBBCCCC"
	h := NewAuthHandler(newMockStore(map[string]string{}), config.Servers{})
	srv := &config.Server{Name: "testserver"}

	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/testserver/auth/token",
		strings.NewReader("grant_type=refresh_token&refresh_token="+refreshToken),
	)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rw := httptest.NewRecorder()

	h.TokenEndpoint(rw, req, srv)

	require.Equal(t, http.StatusBadRequest, rw.Code)

	logText := logs.String()
	require.Contains(t, logText, "refresh session not found")
	require.Contains(t, logText, "refresh_token_fp="+util.Fingerprint(refreshToken))
	require.NotContains(t, logText, refreshToken)

	span, found := spanByNameSuffix(
		exporter.GetSpans(),
		"httphandler/AuthHandler/handleRefreshTokenGrant",
	)
	require.True(t, found, "span not found")
	requireSpanErrorWithoutSecret(t, span, refreshToken)
	require.Contains(t, span.Status.Description, store.ErrNotFound.Error())
}

func TestTokenEndpoint_AuthCodeNotFound_DoesNotLeakCode(t *testing.T) {
	logs := captureLogs(t)
	exporter := setupTracerProvider(t)

	const code = "dummy-authorization-code-AAAABBBBCCCC"
	h := NewAuthHandler(newMockStore(map[string]string{}), config.Servers{})
	srv := &config.Server{Name: "testserver"}

	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/testserver/auth/token",
		strings.NewReader("grant_type=authorization_code&code="+code+"&code_verifier=verifier"),
	)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rw := httptest.NewRecorder()

	h.TokenEndpoint(rw, req, srv)

	require.Equal(t, http.StatusBadRequest, rw.Code)

	logText := logs.String()
	require.Contains(t, logText, "code_fp="+util.Fingerprint(code))
	require.NotContains(t, logText, code)

	span, found := spanByNameSuffix(exporter.GetSpans(), "httphandler/AuthHandler/TokenEndpoint")
	require.True(t, found, "span not found")
	requireSpanErrorWithoutSecret(t, span, code)
}

func TestCallbackEndpoint_SessionNotFound_DoesNotLeakState(t *testing.T) {
	logs := captureLogs(t)
	exporter := setupTracerProvider(t)

	const state = "dummy-oauth-state-AAAABBBBCCCC"
	h := NewAuthHandler(newMockStore(map[string]string{}), config.Servers{})
	srv := &config.Server{Name: "testserver"}

	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodGet,
		"/testserver/auth/callback?state="+state+"&code=somecode",
		nil,
	)
	rw := httptest.NewRecorder()

	h.CallbackEndpoint(rw, req, srv)

	require.Equal(t, http.StatusBadRequest, rw.Code)

	logText := logs.String()
	require.Contains(t, logText, "state_fp="+util.Fingerprint(state))
	require.NotContains(t, logText, state)

	span, found := spanByNameSuffix(exporter.GetSpans(), "httphandler/AuthHandler/CallbackEndpoint")
	require.True(t, found, "span not found")
	requireSpanErrorWithoutSecret(t, span, state)
}

func TestSanitizeStoreErr(t *testing.T) {
	const secret = "refresh_session:super-secret-token"
	notFound := fmt.Errorf("key not found: %s: %w", secret, store.ErrNotFound)

	got := sanitizeStoreErr("refresh session not found", notFound)
	require.ErrorIs(t, got, store.ErrNotFound)
	require.NotContains(t, got.Error(), secret)
	require.Equal(t, "refresh session not found: "+store.ErrNotFound.Error(), got.Error())

	other := fmt.Errorf("sqlite Get: %w", context.DeadlineExceeded)
	got = sanitizeStoreErr("refresh session not found", other)
	require.ErrorIs(t, got, context.DeadlineExceeded)
	require.NotErrorIs(t, got, store.ErrNotFound)
}

// --- discoverOAuth2: 上流 CIMD ---

const testUpstreamCIMDClientID = "https://cdn.example.com/manifold/github.json"

// newCIMDDiscoverFixture は認可サーバー（メタデータのみ、registration endpoint は
// withRegistration のときだけ）と、それを指す MCP バックエンドを立てる。
// DCR が呼ばれた回数を dcrCalls に数える。
func newCIMDDiscoverFixture(
	t *testing.T,
	cimdSupported, withRegistration bool,
) (srv *config.Server, dcrCalls *atomic.Int64) {
	t.Helper()
	dcrCalls = &atomic.Int64{}
	var authServerURL string
	authSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/oauth-authorization-server":
			meta := map[string]any{
				"issuer":                           authServerURL,
				"authorization_endpoint":           authServerURL + "/auth",
				"token_endpoint":                   authServerURL + "/token",
				"response_types_supported":         []string{"code"},
				"code_challenge_methods_supported": []string{"S256"},
			}
			if cimdSupported {
				meta["client_id_metadata_document_supported"] = true
			}
			if withRegistration {
				meta["registration_endpoint"] = authServerURL + "/register"
			}
			json.NewEncoder(w).Encode(meta) //nolint: errcheck
		case "/register":
			dcrCalls.Add(1)
			w.WriteHeader(http.StatusCreated)
			json.NewEncoder(w).Encode(map[string]any{ //nolint: errcheck
				"client_id":     "dcr-client-id",
				"client_secret": "dcr-client-secret",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(authSrv.Close)
	authServerURL = authSrv.URL
	return newDiscoverTestBackendFor(t, []string{authServerURL}), dcrCalls
}

// newDiscoverTestBackendFor は authorization_servers を返す PRM と、それを指す
// 401 の MCP バックエンドを立てて、バックエンド向けの config.Server を返す。
func newDiscoverTestBackendFor(t *testing.T, authServers []string) *config.Server {
	t.Helper()
	var mcpURL string
	metaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{ //nolint: errcheck
			"resource":              mcpURL,
			"authorization_servers": authServers,
		})
	}))
	t.Cleanup(metaSrv.Close)
	mcpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().
			Set("Www-Authenticate", fmt.Sprintf(`Bearer resource_metadata="%s"`, metaSrv.URL))
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(mcpSrv.Close)
	mcpURL = mcpSrv.URL
	return &config.Server{Name: "testsrv", Transport: config.MCPTransportHTTP, URL: mcpURL}
}

func newCIMDDiscoverHandler() *AuthHandler {
	return &AuthHandler{servers: config.Servers{"testsrv": &config.Server{Name: "testsrv"}}}
}

// 上流が CIMD 対応なら registration endpoint が無くても cimdClientID が使われ、secret は空になる
func TestDiscoverOAuth2_CIMD_NoRegistrationEndpoint(t *testing.T) {
	srv, dcrCalls := newCIMDDiscoverFixture(t, true, false)
	srv.CIMDClientID = testUpstreamCIMDClientID

	result, err := newCIMDDiscoverHandler().discoverOAuth2(t.Context(), srv, "http://gateway.example.com")
	require.NoError(t, err)
	require.Equal(t, testUpstreamCIMDClientID, result.ClientID)
	require.Empty(t, result.ClientSecret)
	require.Zero(t, dcrCalls.Load())
	// secret が空でも config の検証を通る
	require.NoError(t, result.ValidateWithContext(t.Context()))
}

// 上流が CIMD 対応で DCR も可能なら CIMD を優先する
func TestDiscoverOAuth2_CIMD_PreferredOverDCR(t *testing.T) {
	srv, dcrCalls := newCIMDDiscoverFixture(t, true, true)
	srv.CIMDClientID = testUpstreamCIMDClientID

	result, err := newCIMDDiscoverHandler().discoverOAuth2(t.Context(), srv, "http://gateway.example.com")
	require.NoError(t, err)
	require.Equal(t, testUpstreamCIMDClientID, result.ClientID)
	require.Empty(t, result.ClientSecret)
	require.Zero(t, dcrCalls.Load())
}

// cimdClientID 未指定なら上流が CIMD 対応でも DCR にフォールバックする
func TestDiscoverOAuth2_CIMD_UnsetFallsBackToDCR(t *testing.T) {
	srv, dcrCalls := newCIMDDiscoverFixture(t, true, true)

	result, err := newCIMDDiscoverHandler().discoverOAuth2(t.Context(), srv, "http://gateway.example.com")
	require.NoError(t, err)
	require.Equal(t, "dcr-client-id", result.ClientID)
	require.Equal(t, "dcr-client-secret", result.ClientSecret)
	require.EqualValues(t, 1, dcrCalls.Load())
}

// 上流が CIMD 非対応なら cimdClientID を設定していても DCR にフォールバックする
func TestDiscoverOAuth2_CIMD_UnsupportedUpstreamFallsBackToDCR(t *testing.T) {
	srv, dcrCalls := newCIMDDiscoverFixture(t, false, true)
	srv.CIMDClientID = testUpstreamCIMDClientID

	result, err := newCIMDDiscoverHandler().discoverOAuth2(t.Context(), srv, "http://gateway.example.com")
	require.NoError(t, err)
	require.Equal(t, "dcr-client-id", result.ClientID)
	require.Equal(t, "dcr-client-secret", result.ClientSecret)
	require.EqualValues(t, 1, dcrCalls.Load())
}

// clientRegistration=cimd: 上流が CIMD 非対応なら DCR が可能でもエラーになる
func TestDiscoverOAuth2_ClientRegistrationCIMD_NoFallbackToDCR(t *testing.T) {
	srv, dcrCalls := newCIMDDiscoverFixture(t, false, true)
	srv.CIMDClientID = testUpstreamCIMDClientID
	srv.ClientRegistration = config.ClientRegistrationCIMD

	h := newCIMDDiscoverHandler()
	_, err := h.discoverOAuth2(t.Context(), srv, "http://gateway.example.com")
	require.Error(t, err)
	require.Contains(t, err.Error(), "clientRegistration is cimd")
	require.Zero(t, dcrCalls.Load())
	require.Nil(t, h.servers["testsrv"].EffectiveOAuth2())
}

// clientRegistration=cimd: 上流が CIMD 対応なら DCR も可能でも CIMD を使う
func TestDiscoverOAuth2_ClientRegistrationCIMD_Used(t *testing.T) {
	srv, dcrCalls := newCIMDDiscoverFixture(t, true, true)
	srv.CIMDClientID = testUpstreamCIMDClientID
	srv.ClientRegistration = config.ClientRegistrationCIMD

	result, err := newCIMDDiscoverHandler().discoverOAuth2(t.Context(), srv, "http://gateway.example.com")
	require.NoError(t, err)
	require.Equal(t, testUpstreamCIMDClientID, result.ClientID)
	require.Zero(t, dcrCalls.Load())
}

// clientRegistration=cimd: 1 件目が CIMD 非対応（DCR のみ）、2 件目が CIMD 対応なら 2 件目を使う
func TestDiscoverOAuth2_ClientRegistrationCIMD_SkipsNonCIMDServer(t *testing.T) {
	first := newMetaOnlyAuthServer(t, true, "dcr-client")
	second := newCIMDAuthServer(t, true, false)

	srv := newDiscoverTestBackendFor(t, []string{first, second})
	srv.CIMDClientID = testUpstreamCIMDClientID
	srv.ClientRegistration = config.ClientRegistrationCIMD
	result, err := newCIMDDiscoverHandler().discoverOAuth2(t.Context(), srv, "http://gateway.example.com")
	require.NoError(t, err)
	require.Equal(t, second+"/token", result.TokenURL)
	require.Equal(t, testUpstreamCIMDClientID, result.ClientID)
}

// clientRegistration=dcr: 上流が CIMD 対応でも DCR を使う
func TestDiscoverOAuth2_ClientRegistrationDCR_IgnoresCIMD(t *testing.T) {
	srv, dcrCalls := newCIMDDiscoverFixture(t, true, true)
	srv.ClientRegistration = config.ClientRegistrationDCR

	result, err := newCIMDDiscoverHandler().discoverOAuth2(t.Context(), srv, "http://gateway.example.com")
	require.NoError(t, err)
	require.Equal(t, "dcr-client-id", result.ClientID)
	require.Equal(t, "dcr-client-secret", result.ClientSecret)
	require.EqualValues(t, 1, dcrCalls.Load())
}

// clientRegistration=dcr: registration_endpoint が無ければ CIMD 対応でもエラーになる
func TestDiscoverOAuth2_ClientRegistrationDCR_NoRegistrationEndpointFails(t *testing.T) {
	srv, _ := newCIMDDiscoverFixture(t, true, false)
	srv.ClientRegistration = config.ClientRegistrationDCR

	h := newCIMDDiscoverHandler()
	_, err := h.discoverOAuth2(t.Context(), srv, "http://gateway.example.com")
	require.Error(t, err)
	require.Contains(t, err.Error(), "clientRegistration is dcr")
	require.Nil(t, h.servers["testsrv"].EffectiveOAuth2())
}

// newCIMDAuthServer は CIMD 対応を広告する認可サーバーを立てて URL を返す。
func newCIMDAuthServer(t *testing.T, cimd, withRegistration bool) string {
	t.Helper()
	var u string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/.well-known/oauth-authorization-server" {
			http.NotFound(w, r)
			return
		}
		meta := map[string]any{
			"issuer":                           u,
			"authorization_endpoint":           u + "/auth",
			"token_endpoint":                   u + "/token",
			"response_types_supported":         []string{"code"},
			"code_challenge_methods_supported": []string{"S256"},
		}
		if cimd {
			meta["client_id_metadata_document_supported"] = true
		}
		if withRegistration {
			meta["registration_endpoint"] = u + "/register"
		}
		json.NewEncoder(w).Encode(meta) //nolint: errcheck
	}))
	t.Cleanup(s.Close)
	u = s.URL
	return u
}

// newMetaOnlyAuthServer は認可サーバーのメタデータを返すサーバーを立てて URL を返す。
// withRegistration のときだけ registration endpoint を広告し、DCR は clientID を返す。
func newMetaOnlyAuthServer(t *testing.T, withRegistration bool, clientID string) string {
	t.Helper()
	var u string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/oauth-authorization-server":
			meta := map[string]any{
				"issuer":                           u,
				"authorization_endpoint":           u + "/auth",
				"token_endpoint":                   u + "/token",
				"response_types_supported":         []string{"code"},
				"code_challenge_methods_supported": []string{"S256"},
			}
			if withRegistration {
				meta["registration_endpoint"] = u + "/register"
			}
			json.NewEncoder(w).Encode(meta) //nolint: errcheck
		case "/register":
			w.WriteHeader(http.StatusCreated)
			json.NewEncoder(w).Encode(map[string]any{"client_id": clientID}) //nolint: errcheck
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(s.Close)
	u = s.URL
	return u
}

// 1 件目の認可サーバーが失敗し 2 件目が成功すれば成功扱いになる
func TestDiscoverOAuth2_FirstAuthServerFailsSecondSucceeds(t *testing.T) {
	authServerURL := newMetaOnlyAuthServer(t, true, "second-client")
	broken := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(broken.Close)

	srv := newDiscoverTestBackendFor(t, []string{broken.URL, authServerURL})
	result, err := newCIMDDiscoverHandler().discoverOAuth2(t.Context(), srv, "http://gateway.example.com")
	require.NoError(t, err)
	require.Equal(t, authServerURL+"/token", result.TokenURL)
	require.Equal(t, "second-client", result.ClientID)
}

// 1 件目は取得できても登録手段が無ければ、DCR 可能な 2 件目を使う
func TestDiscoverOAuth2_SkipsAuthServerWithoutRegistration(t *testing.T) {
	first := newMetaOnlyAuthServer(t, false, "")
	second := newMetaOnlyAuthServer(t, true, "second-client")

	srv := newDiscoverTestBackendFor(t, []string{first, second})
	result, err := newCIMDDiscoverHandler().discoverOAuth2(t.Context(), srv, "http://gateway.example.com")
	require.NoError(t, err)
	require.Equal(t, second+"/token", result.TokenURL)
	require.Equal(t, "second-client", result.ClientID)
}

// すべての認可サーバーに登録手段が無ければエラーを返し、キャッシュしない
func TestDiscoverOAuth2_NoRegistrationMethodFails(t *testing.T) {
	first := newMetaOnlyAuthServer(t, false, "")
	second := newMetaOnlyAuthServer(t, false, "")

	srv := newDiscoverTestBackendFor(t, []string{first, second})
	h := newCIMDDiscoverHandler()
	_, err := h.discoverOAuth2(t.Context(), srv, "http://gateway.example.com")
	require.Error(t, err)
	require.Contains(t, err.Error(), "neither cimd nor dynamic client registration")
	require.Nil(t, h.servers["testsrv"].EffectiveOAuth2())
}

// すべての認可サーバーが失敗すれば、最後のエラーを返す
func TestDiscoverOAuth2_AllAuthServersFail(t *testing.T) {
	broken := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(broken.Close)
	srv := newDiscoverTestBackendFor(t, []string{broken.URL})

	_, err := newCIMDDiscoverHandler().discoverOAuth2(t.Context(), srv, "http://gateway.example.com")
	require.Error(t, err)
	require.Contains(t, err.Error(), "auth server metadata")
}

// probe リクエストは h.httpClient を通る（SSRF 対策済みクライアントの差し替えが効く）
func TestDiscoverOAuth2_ProbeUsesHandlerHTTPClient(t *testing.T) {
	var used atomic.Int64
	h := NewAuthHandler(
		newMockStore(map[string]string{}),
		config.Servers{},
		WithHTTPClient(
			&http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				used.Add(1)
				return nil, errors.New("blocked")
			})},
		),
	)
	_, err := h.discoverOAuth2(t.Context(),
		&config.Server{Name: "x", URL: "http://mcp.example.com/mcp"}, "http://gateway.example.com")
	require.Error(t, err)
	require.EqualValues(t, 1, used.Load())
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// --- discoverOAuth2: DCR の登録リクエストもハンドラの httpClient を通る ---

func TestDiscoverOAuth2_DCR_RegistrationUsesHandlerHTTPClient(t *testing.T) {
	var authServerURL string
	authSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		issuer := authServerURL
		switch r.URL.Path {
		case "/.well-known/oauth-authorization-server":
			json.NewEncoder(w).Encode(map[string]any{ //nolint: errcheck
				"issuer":                           issuer,
				"authorization_endpoint":           issuer + "/auth",
				"token_endpoint":                   issuer + "/token",
				"registration_endpoint":            issuer + "/register",
				"response_types_supported":         []string{"code"},
				"grant_types_supported":            []string{"authorization_code"},
				"code_challenge_methods_supported": []string{"S256"},
			})
		case "/register":
			w.WriteHeader(http.StatusCreated)
			json.NewEncoder(w).Encode(map[string]any{ //nolint: errcheck
				"client_id":     "dcr-client-id",
				"client_secret": "dcr-client-secret",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer authSrv.Close()
	authServerURL = authSrv.URL

	var metaServerURL, mcpServerURL string
	metaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{ //nolint: errcheck
			"resource":              mcpServerURL,
			"authorization_servers": []string{authServerURL},
		})
	}))
	defer metaSrv.Close()
	metaServerURL = metaSrv.URL

	mcpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Www-Authenticate",
			fmt.Sprintf(`Bearer resource_metadata="%s"`, metaServerURL))
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer mcpSrv.Close()
	mcpServerURL = mcpSrv.URL

	// ハンドラの httpClient を通ったリクエストのパスを記録する
	var mu sync.Mutex
	var seenPaths []string
	h := NewAuthHandler(
		newMockStore(map[string]string{}),
		config.Servers{"testsrv": &config.Server{Name: "testsrv"}},
		WithHTTPClient(
			&http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				mu.Lock()
				seenPaths = append(seenPaths, r.URL.Path)
				mu.Unlock()
				return http.DefaultTransport.RoundTrip(r)
			})},
		),
	)
	srv := &config.Server{
		Name:      "testsrv",
		Transport: config.MCPTransportHTTP,
		URL:       mcpSrv.URL,
	}

	result, err := h.discoverOAuth2(t.Context(), srv, "http://gateway.example.com")
	require.NoError(t, err)
	require.Equal(t, "dcr-client-id", result.ClientID)

	mu.Lock()
	defer mu.Unlock()
	require.Contains(t, seenPaths, "/register",
		"DCR registration must go through the handler's SSRF-safe httpClient, got %v", seenPaths)
}

// --- upstreamAuthStyle ---

func TestUpstreamAuthStyle(t *testing.T) {
	require.Equal(t, oauth2.AuthStyleInParams, upstreamAuthStyle(""))
	require.Equal(t, oauth2.AuthStyleAutoDetect, upstreamAuthStyle("secret"))
}

// --- CallbackEndpoint: client_secret 空（CIMD などのパブリッククライアント）---

func TestCallbackEndpoint_PublicClientSendsClientIDInParams(t *testing.T) {
	const upstreamClientID = "https://cdn.example.com/manifold/client.json"
	var calls atomic.Int64
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		// Basic 認証ヘッダを送られたらパブリッククライアント非対応の AS と同じく拒否する
		if r.Header.Get("Authorization") != "" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "invalid_client"})
			return
		}
		require.NoError(t, r.ParseForm())
		require.Equal(t, upstreamClientID, r.FormValue("client_id"))
		require.Empty(t, r.FormValue("client_secret"))
		require.Equal(t, "upstream-code", r.FormValue("code"))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "upstream-access-token",
			"token_type":   "Bearer",
			"expires_in":   3600,
		})
	}))
	defer tokenSrv.Close()

	session := AuthSession{
		ClientID:             "client1",
		RedirectURI:          "http://localhost:3000/callback",
		State:                "mystate",
		CodeChallenge:        "challenge",
		CodeChallengeMethod:  "S256",
		OAuth2ClientID:       upstreamClientID,
		OAuth2ClientSecret:   "",
		OAuth2TokenURL:       tokenSrv.URL + "/token",
		UpstreamCodeVerifier: "verifier",
		MCPServerName:        "myserver",
	}
	sessionJSON, _ := json.Marshal(session)
	st := newMockStore(map[string]string{"auth_session:mystate": string(sessionJSON)})
	h := NewAuthHandler(st, config.Servers{}, WithEncryptKey(make([]byte, 32)))
	h.httpClient = http.DefaultClient
	srv := &config.Server{
		Name:   "myserver",
		OAuth2: &config.OAuth2{ClientID: upstreamClientID, TokenURL: tokenSrv.URL + "/token"},
	}

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet,
		"/myserver/auth/callback?state=mystate&code=upstream-code", nil)
	req.Host = "gateway.example.com"
	rw := httptest.NewRecorder()

	h.CallbackEndpoint(rw, req, srv)

	require.Equal(t, http.StatusFound, rw.Code, rw.Body.String())
	// 認可コードは 1 回しか送られない（Basic → params の再送が起きない）
	require.EqualValues(t, 1, calls.Load())
}

// --- CallbackEndpoint: client_secret あり（DCR）は従来どおり Basic 認証から試す ---

func TestCallbackEndpoint_ConfidentialClientKeepsBasicAuth(t *testing.T) {
	var calls atomic.Int64
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		user, pass, ok := r.BasicAuth()
		require.True(t, ok, "expected Basic auth header")
		require.Equal(t, "upstream-client", user)
		require.Equal(t, "upstream-secret", pass)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "upstream-access-token",
			"token_type":   "Bearer",
			"expires_in":   3600,
		})
	}))
	defer tokenSrv.Close()

	session := AuthSession{
		ClientID:             "client1",
		RedirectURI:          "http://localhost:3000/callback",
		State:                "mystate",
		CodeChallenge:        "challenge",
		CodeChallengeMethod:  "S256",
		OAuth2ClientID:       "upstream-client",
		OAuth2ClientSecret:   "upstream-secret",
		OAuth2TokenURL:       tokenSrv.URL + "/token",
		UpstreamCodeVerifier: "verifier",
		MCPServerName:        "myserver",
	}
	sessionJSON, _ := json.Marshal(session)
	st := newMockStore(map[string]string{"auth_session:mystate": string(sessionJSON)})
	h := NewAuthHandler(st, config.Servers{}, WithEncryptKey(make([]byte, 32)))
	h.httpClient = http.DefaultClient
	srv := &config.Server{
		Name:   "myserver",
		OAuth2: &config.OAuth2{ClientID: "upstream-client", TokenURL: tokenSrv.URL + "/token"},
	}

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet,
		"/myserver/auth/callback?state=mystate&code=upstream-code", nil)
	req.Host = "gateway.example.com"
	rw := httptest.NewRecorder()

	h.CallbackEndpoint(rw, req, srv)

	require.Equal(t, http.StatusFound, rw.Code, rw.Body.String())
	require.EqualValues(t, 1, calls.Load())
}

// --- TokenEndpoint refresh_token: client_secret 空のときは client_id をボディで送る ---

func TestTokenEndpoint_RefreshToken_PublicClientSendsClientIDInParams(t *testing.T) {
	const upstreamClientID = "https://cdn.example.com/manifold/client.json"
	var calls atomic.Int64
	upstreamSrv := httptest.NewServer(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			if r.Header.Get("Authorization") != "" {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": "invalid_client"})
				return
			}
			require.NoError(t, r.ParseForm())
			require.Equal(t, "refresh_token", r.FormValue("grant_type"))
			require.Equal(t, upstreamClientID, r.FormValue("client_id"))
			require.Empty(t, r.FormValue("client_secret"))
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "new-access-token",
				"token_type":    "Bearer",
				"expires_in":    3600,
				"refresh_token": "new-refresh-token",
			})
		}),
	)
	defer upstreamSrv.Close()

	st := newMockStore(map[string]string{})
	h := NewAuthHandler(st, config.Servers{}, WithEncryptKey(make([]byte, 32)))
	h.httpClient = http.DefaultClient

	rtSession := RefreshTokenSession{
		ClientID:       "client1",
		OAuth2ClientID: upstreamClientID,
		OAuth2TokenURL: upstreamSrv.URL + "/token",
	}
	rtSessionJSON, _ := json.Marshal(rtSession)
	encrypted, err := h.encryptToken(rtSessionJSON)
	require.NoError(t, err)
	st.data["refresh_session:old-refresh-token"] = encrypted

	body := "grant_type=refresh_token&refresh_token=old-refresh-token&client_id=client1"
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost,
		"/testserver/auth/token", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rw := httptest.NewRecorder()

	h.TokenEndpoint(rw, req, &config.Server{Name: "testserver"})

	require.Equal(t, http.StatusOK, rw.Code, rw.Body.String())
	require.EqualValues(t, 1, calls.Load())
}

// 秘匿値（state・認可コード・リフレッシュトークン）はストアキーに平文で現れない。
// キーはストア層のスパンや Redis のコマンド、永続化データにそのまま残るため。
func TestSecretStoreKey_DoesNotContainSecret(t *testing.T) {
	const secret = "upstream-refresh-token"
	key := secretStoreKey(refreshSessionKeyPrefix, secret)
	require.True(t, strings.HasPrefix(key, hashedSecretKeyPrefix+refreshSessionKeyPrefix))
	require.NotContains(t, key, secret)
	require.Equal(t, key, secretStoreKey(refreshSessionKeyPrefix, secret))
	require.NotEqual(t, key, secretStoreKey(authCodeKeyPrefix, secret))
}

// 旧形式（秘匿値をそのままキーにしたもの）で保存された値も引けて、削除では両形式とも消える。
func TestGetSecretKeyed_FallsBackToLegacyKey(t *testing.T) {
	st := newMockStore(map[string]string{"refresh_session:legacy": "old"})
	h := &AuthHandler{store: st}

	v, err := h.getSecretKeyed(t.Context(), refreshSessionKeyPrefix, "legacy")
	require.NoError(t, err)
	require.Equal(t, "old", v)

	require.NoError(
		t,
		st.Set(t.Context(), secretStoreKey(refreshSessionKeyPrefix, "legacy"), "new", 0),
	)
	v, err = h.getSecretKeyed(t.Context(), refreshSessionKeyPrefix, "legacy")
	require.NoError(t, err)
	require.Equal(t, "new", v)

	h.delSecretKeyed(t.Context(), refreshSessionKeyPrefix, "legacy")
	require.Empty(t, st.data)

	_, err = h.getSecretKeyed(t.Context(), refreshSessionKeyPrefix, "missing")
	require.ErrorIs(t, err, store.ErrNotFound)
}

// ハッシュ済みキーを知っていても、その一部を秘匿値として送って旧形式のフォールバックで
// 引き当てたり、消したりできないこと（キーが漏れても秘匿値の代わりにならない）。
func TestGetSecretKeyed_HashedKeyIsNotUsableAsSecret(t *testing.T) {
	const secret = "upstream-refresh-token"
	key := secretStoreKey(refreshSessionKeyPrefix, secret)
	st := newMockStore(map[string]string{key: "session"})
	h := &AuthHandler{store: st}

	for _, forged := range []string{
		key,
		strings.TrimPrefix(key, refreshSessionKeyPrefix),
		strings.TrimPrefix(key, hashedSecretKeyPrefix+refreshSessionKeyPrefix),
		strings.TrimPrefix(key, hashedSecretKeyPrefix),
	} {
		_, err := h.getSecretKeyed(t.Context(), refreshSessionKeyPrefix, forged)
		require.ErrorIs(t, err, store.ErrNotFound, forged)
		h.delSecretKeyed(t.Context(), refreshSessionKeyPrefix, forged)
	}
	require.Equal(t, map[string]string{key: "session"}, st.data)
}

// DCR の応答を decode できないとき、go-sdk はエラー文に応答本文を埋め込む。2xx の本文には
// 発行された client_secret が含まれ得るので、sanitizeDCRError を通した後のエラーに残らないこと。
func TestSanitizeDCRError_OmitsResponseBody(t *testing.T) {
	const secret = "issued-client-secret-value"
	cases := map[string]struct {
		status int
		body   string
	}{
		"undecodable 2xx": {
			status: http.StatusCreated,
			body:   `{"client_id":"c","client_secret":"` + secret + `","client_id_issued_at":"not-a-number"}`,
		},
		"unexpected status": {
			status: http.StatusInternalServerError,
			body:   `{"client_secret":"` + secret + `"}`,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			as := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(as.Close)

			_, rawErr := oauthex.RegisterClient(
				t.Context(),
				as.URL,
				&oauthex.ClientRegistrationMetadata{
					RedirectURIs: []string{"https://gw.example.com/cb"},
				},
				as.Client(),
			)
			require.Error(t, rawErr)
			require.Contains(t, rawErr.Error(), secret, "precondition: the SDK embeds the body")

			err := sanitizeDCRError(rawErr)
			require.Error(t, err)
			require.NotContains(t, err.Error(), secret)
		})
	}
}

// RFC 7591 のエラー応答はそのまま返す（error / error_description は運用者の調査に要る）。
func TestSanitizeDCRError_KeepsRegistrationError(t *testing.T) {
	as := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_redirect_uri","error_description":"bad uri"}`))
	}))
	t.Cleanup(as.Close)

	_, rawErr := oauthex.RegisterClient(t.Context(), as.URL,
		&oauthex.ClientRegistrationMetadata{RedirectURIs: []string{"https://gw.example.com/cb"}},
		as.Client())
	require.Error(t, rawErr)

	var regErr *oauthex.ClientRegistrationError
	require.ErrorAs(t, sanitizeDCRError(rawErr), &regErr)
	require.Equal(t, "invalid_redirect_uri", regErr.ErrorCode)
}

// forwardCallerToken へ切り替えたサーバーの旧認可経路が、共通の /token・/callback で拒否されること
func TestTokenEndpoint_AuthCode_RejectedAfterSwitchToForwardCallerToken(t *testing.T) {
	verifier := generateRandomString(43)
	authCodeJSON, _ := json.Marshal(AuthCodeData{
		CodeChallenge:    generateS256Challenge(verifier),
		UpstreamTokenKey: "upstream_token:abc",
		MCPServerName:    "switched",
	})
	st := newMockStore(map[string]string{"auth_code:testcode": string(authCodeJSON)})
	h := &AuthHandler{store: st, servers: config.Servers{
		"switched": &config.Server{Name: "switched", ForwardCallerToken: true},
	}}

	body := "grant_type=authorization_code&code=testcode&code_verifier=" + verifier
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/token",
		strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rw := httptest.NewRecorder()

	h.TokenEndpoint(rw, req, nil)

	require.Equal(t, http.StatusBadRequest, rw.Code)
	require.Contains(t, rw.Body.String(), "invalid_grant")
	_, exists := st.data["auth_code:testcode"]
	require.False(t, exists, "rejected code should be deleted")
}

func TestTokenEndpoint_AuthCode_OrdinaryServerStillWorksAfterGuard(t *testing.T) {
	verifier := generateRandomString(43)
	authCodeJSON, _ := json.Marshal(AuthCodeData{
		CodeChallenge:    generateS256Challenge(verifier),
		UpstreamTokenKey: "upstream_token:abc",
		MCPServerName:    "normal",
	})
	st := newMockStore(map[string]string{
		"auth_code:testcode": string(authCodeJSON),
		"upstream_token:abc": "THIS IS NOT JSON",
	})
	h := &AuthHandler{store: st, servers: config.Servers{
		"normal": &config.Server{Name: "normal"},
	}}

	body := "grant_type=authorization_code&code=testcode&code_verifier=" + verifier
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/token",
		strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rw := httptest.NewRecorder()

	h.TokenEndpoint(rw, req, nil)

	// 拒否されず、後続の処理（壊れた上流トークン）まで進む
	require.Equal(t, http.StatusInternalServerError, rw.Code)
}

func TestTokenEndpoint_RefreshToken_RejectedAfterSwitchToForwardCallerToken(t *testing.T) {
	upstreamCalled := false
	upstreamSrv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		upstreamCalled = true
	}))
	defer upstreamSrv.Close()

	st := newMockStore(map[string]string{})
	h := NewAuthHandler(st, config.Servers{
		"switched": &config.Server{Name: "switched", ForwardCallerToken: true},
	}, WithEncryptKey(make([]byte, 32)))
	h.httpClient = http.DefaultClient

	rtJSON, _ := json.Marshal(RefreshTokenSession{
		OAuth2ClientID: "upstream-client",
		OAuth2TokenURL: upstreamSrv.URL + "/token",
		MCPServerName:  "switched",
	})
	encrypted, err := h.encryptToken(rtJSON)
	require.NoError(t, err)
	st.data["refresh_session:mytoken"] = encrypted

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/token",
		strings.NewReader("grant_type=refresh_token&refresh_token=mytoken"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rw := httptest.NewRecorder()

	h.TokenEndpoint(rw, req, nil)

	require.Equal(t, http.StatusBadRequest, rw.Code)
	require.Contains(t, rw.Body.String(), "invalid_grant")
	require.False(t, upstreamCalled, "upstream must not be called")
}

func TestCallbackEndpoint_RejectedAfterSwitchToForwardCallerToken(t *testing.T) {
	upstreamCalled := false
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		upstreamCalled = true
	}))
	defer tokenSrv.Close()

	sessionJSON, _ := json.Marshal(AuthSession{
		ClientID:       "client1",
		RedirectURI:    "http://localhost:3000/callback",
		State:          "mystate",
		OAuth2ClientID: "upstream-client",
		OAuth2TokenURL: tokenSrv.URL + "/token",
		MCPServerName:  "switched",
	})
	st := newMockStore(map[string]string{"auth_session:mystate": string(sessionJSON)})
	h := NewAuthHandler(st, config.Servers{
		"switched": &config.Server{Name: "switched", ForwardCallerToken: true},
	}, WithEncryptKey(make([]byte, 32)))
	h.httpClient = http.DefaultClient

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet,
		"/callback?state=mystate&code=upstream-code", nil)
	req.Host = "gateway.example.com"
	rw := httptest.NewRecorder()

	h.CallbackEndpoint(rw, req, nil)

	require.Equal(t, http.StatusBadRequest, rw.Code)
	require.False(t, upstreamCalled, "upstream token exchange must not run")
	for k := range st.data {
		require.False(t, strings.Contains(k, authCodeKeyPrefix), "no auth code should be issued")
	}
}

// あるサーバーに発行した認可コードとリフレッシュトークンは、別のサーバーの /token では使えない。
func TestTokenEndpoint_RejectsGrantOfAnotherServer(t *testing.T) {
	refreshed := false
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		refreshed = true
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"new","token_type":"Bearer"}`))
	}))
	defer upstream.Close()
	h := NewAuthHandler(
		newMockStore(map[string]string{}),
		config.Servers{},
		WithEncryptKey(make([]byte, 32)),
	)
	h.httpClient = http.DefaultClient
	put := func(key string, value any, encrypt bool) {
		raw, err := json.Marshal(value)
		require.NoError(t, err)
		stored := string(raw)
		if encrypt {
			stored, err = h.encryptToken(raw)
			require.NoError(t, err)
		}
		require.NoError(t, h.store.Set(t.Context(), key, stored, time.Hour))
	}
	verifier := strings.Repeat("v", 43)
	put("upstream_token:k", map[string]string{"access_token": "at", "token_type": "Bearer"}, true)
	put(secretStoreKey(authCodeKeyPrefix, "code"), AuthCodeData{
		CodeChallenge: generateS256Challenge(verifier), UpstreamTokenKey: "upstream_token:k",
		MCPServerName: "a",
	}, false)
	put(secretStoreKey(refreshSessionKeyPrefix, "rt"), RefreshTokenSession{
		OAuth2ClientID: "c", OAuth2TokenURL: upstream.URL, MCPServerName: "a",
	}, true)
	oauth2For := func(clientID string) *config.OAuth2 {
		return &config.OAuth2{ClientID: clientID, TokenURL: upstream.URL}
	}
	post := func(server, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost,
			"/"+server+"/auth/token", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		h.TokenEndpoint(rec, req, &config.Server{Name: server, OAuth2: oauth2For(
			map[string]string{"a": "c", "b": "other", "same-client": "c"}[server])})
		return rec
	}
	for _, body := range []string{
		"grant_type=authorization_code&code=code&code_verifier=" + verifier,
		"grant_type=refresh_token&refresh_token=rt",
	} {
		rec := post("b", body)
		require.Equal(t, http.StatusBadRequest, rec.Code, body)
		require.Contains(t, rec.Body.String(), "invalid_grant")
		require.False(t, refreshed)

		rec = post("a", body)
		require.Equal(t, http.StatusOK, rec.Code, "%s: %s", body, rec.Body.String())
	}
}

// 上流が同じリフレッシュトークンを使い回すと、保存データは最後にログインしたサーバーの名前になる。
// 同じ上流のクライアントを使うサーバーなら、どちらでも更新できる。
func TestTokenEndpoint_RefreshAcceptsServerWithSameUpstreamClient(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"new","token_type":"Bearer"}`))
	}))
	defer upstream.Close()
	for _, tt := range []struct {
		name   string
		oauth2 *config.OAuth2
		status int
	}{
		{"same upstream client", &config.OAuth2{ClientID: "c", TokenURL: upstream.URL}, http.StatusOK},
		{"no upstream oauth2", nil, http.StatusBadRequest},
		{
			"another client",
			&config.OAuth2{ClientID: "d", TokenURL: upstream.URL}, http.StatusBadRequest,
		},
		{
			"another authorization server",
			&config.OAuth2{ClientID: "c", TokenURL: "https://idp.example.com/token"},
			http.StatusBadRequest,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := NewAuthHandler(newMockStore(map[string]string{}), config.Servers{},
				WithEncryptKey(make([]byte, 32)))
			h.httpClient = http.DefaultClient
			raw, err := json.Marshal(RefreshTokenSession{
				OAuth2ClientID: "c", OAuth2TokenURL: upstream.URL, MCPServerName: "b",
			})
			require.NoError(t, err)
			stored, err := h.encryptToken(raw)
			require.NoError(t, err)
			require.NoError(t, h.store.Set(
				t.Context(), secretStoreKey(refreshSessionKeyPrefix, "rt"), stored, time.Hour))
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/a/auth/token",
				strings.NewReader("grant_type=refresh_token&refresh_token=rt"))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			rec := httptest.NewRecorder()
			h.TokenEndpoint(rec, req, &config.Server{Name: "a", OAuth2: tt.oauth2})
			require.Equal(t, tt.status, rec.Code, rec.Body.String())
		})
	}
}

// 上流のトークンエンドポイントが別のホストへリダイレクトしても、client_secret などを送らない。
func TestExchangeUpstreamToken_DoesNotFollowRedirectToAnotherHost(t *testing.T) {
	leaked := false
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		leaked = true
	}))
	defer other.Close()
	upstream := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusTemporaryRedirect))
	defer upstream.Close()
	h := NewAuthHandler(newMockStore(map[string]string{}), config.Servers{})
	h.httpClient = http.DefaultClient
	_, err := h.exchangeUpstreamToken(t.Context(), AuthSession{
		OAuth2ClientID: "c", OAuth2ClientSecret: "s", OAuth2TokenURL: upstream.URL,
	}, "code", "https://gateway.example.com/cb")
	require.Error(t, err)
	require.False(t, leaked)
	require.Nil(t, http.DefaultClient.CheckRedirect)
}
