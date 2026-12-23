package cmd

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/stretchr/testify/require"
)

func TestWebOriginMiddleware(t *testing.T) {
	const page = "https://evil.example"
	fixedKey := &config.Server{Spec: "openapi.yaml", AuthValue: &config.AuthValue{}}
	tests := []struct {
		name    string
		server  *config.Server
		pairing config.PairingType
		allowed []string
		origin  string
		want    int
	}{
		{name: "fixed credentials", server: fixedKey, origin: page, want: http.StatusForbidden},
		{name: "opaque origin", server: fixedKey, origin: "null", want: http.StatusForbidden},
		{name: "no origin", server: fixedKey, want: http.StatusOK},
		{name: "extension", server: fixedKey, origin: "chrome-extension://id", want: http.StatusOK},
		{
			name: "allowed origin", server: fixedKey,
			allowed: []string{"https://chat.example.com"},
			origin:  "https://chat.example.com", want: http.StatusOK,
		},
		{
			name: "not in the allowed origins", server: fixedKey,
			allowed: []string{"https://chat.example.com"}, origin: page,
			want: http.StatusForbidden,
		},
		{
			name: "every origin allowed", server: fixedKey,
			allowed: []string{"*"}, origin: "null", want: http.StatusOK,
		},
		{
			name:   "stdio",
			server: &config.Server{Transport: config.MCPTransportStdio},
			origin: page, want: http.StatusForbidden,
		},
		{
			name:   "caller token forwarded",
			server: &config.Server{Spec: "openapi.yaml"}, origin: page, want: http.StatusOK,
		},
		{
			name:    "reverse with static pairing",
			server:  &config.Server{Transport: config.MCPTransportReverse},
			pairing: config.PairingTypeStatic, origin: page, want: http.StatusForbidden,
		},
		{
			name:    "reverse with remote pairing",
			server:  &config.Server{Transport: config.MCPTransportReverse},
			pairing: config.PairingTypeRemote, origin: page, want: http.StatusOK,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gateway := config.Gateway{
				AllowedOrigins: tt.allowed,
				Edge:           config.EdgeConfig{Pairing: config.PairingConfig{Type: tt.pairing}},
			}
			mux := http.NewServeMux()
			mux.Handle("/mcp/{server_name}", webOriginMiddleware(
				config.Servers{"svc": tt.server}, gateway, nil, "server_name",
			)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})))

			req := httptest.NewRequestWithContext(
				t.Context(), http.MethodPost, "/mcp/svc", strings.NewReader("{}"),
			)
			req.Header.Set("Authorization", "Bearer x")
			if tt.origin != "" {
				req.Header.Set("Origin", tt.origin)
			}
			rw := httptest.NewRecorder()
			mux.ServeHTTP(rw, req)
			require.Equal(t, tt.want, rw.Code)
		})
	}
}

// OAuth を自動検出するサーバーは、最初のログインまで検出の結果を持たない。ページがログインを
// 始められるように、トークンの無い要求には 401 を返す。
func TestWebOriginMiddleware_UndiscoveredOAuth_PageGetsLoginChallenge(t *testing.T) {
	servers := config.Servers{"svc": {Name: "svc", Transport: config.MCPTransportHTTP}}
	srv := newTestMCPAuthMux(t, servers, nil, config.EdgeConfig{}.WithDefaults(), nil)
	for token, want := range map[string]int{
		"":         http.StatusUnauthorized,
		"Bearer x": http.StatusForbidden,
	} {
		req, err := http.NewRequestWithContext(
			t.Context(), http.MethodPost, srv.URL+"/mcp/svc", strings.NewReader("{}"),
		)
		require.NoError(t, err)
		req.Header.Set("Origin", "https://chat.example.com")
		if token != "" {
			req.Header.Set("Authorization", token)
		}
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		require.Equal(t, want, resp.StatusCode, token)
	}
}

func TestMCPListWebOriginMiddleware(t *testing.T) {
	servers := config.Servers{
		"stdio":  {Transport: config.MCPTransportStdio},
		"caller": {Spec: "openapi.yaml"},
		"both": {
			Spec: "openapi.yaml", ForwardCallerToken: true,
			ExtraHeaders: map[string]string{"x-api-key": "k"},
		},
	}
	gateway := config.Gateway{AllowedOrigins: []string{"https://portal.example.com"}}
	handler := mcpListWebOriginMiddleware(
		servers, gateway, nil, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}),
	)
	const page = "https://evil.example"
	for _, tt := range []struct {
		name, query, origin string
		want                int
	}{
		{"all tools", "?tools=true", page, http.StatusForbidden},
		{"tools of a server", "?tools=true&server=stdio", page, http.StatusForbidden},
		{"tools of an unknown server", "?tools=true&server=none", page, http.StatusForbidden},
		{"tools with the caller token", "?tools=true&server=caller", page, http.StatusOK},
		{"fixed headers without a token", "?tools=true&server=both", page, http.StatusForbidden},
		{"allowed origin", "?tools=true", "https://portal.example.com", http.StatusOK},
		{"no origin", "?tools=true", "", http.StatusOK},
		{"without tools", "", page, http.StatusOK},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(
				t.Context(), http.MethodGet, "/mcp/list"+tt.query, nil,
			)
			if tt.origin != "" {
				req.Header.Set("Origin", tt.origin)
			}
			rw := httptest.NewRecorder()
			handler.ServeHTTP(rw, req)
			require.Equal(t, tt.want, rw.Code)
		})
	}
}

// DNS rebinding で同じオリジンになったページの GET には、Origin が付かない。
func TestMCPListWebOriginMiddleware_DNSRebinding(t *testing.T) {
	servers := config.Servers{"caller": {Spec: "openapi.yaml"}}
	srv := httptest.NewServer(mcpListWebOriginMiddleware(
		servers,
		config.Gateway{},
		nil,
		http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}),
	))
	defer srv.Close()
	for _, tt := range []struct {
		name, host, query string
		want              int
	}{
		{"rebound host", "evil.example:8081", "?tools=true", http.StatusForbidden},
		{"rebound host without tools", "evil.example:8081", "", http.StatusOK},
		{"rebound host with the caller token", "evil.example", "?tools=true&server=caller", 200},
		{"localhost", "localhost:8081", "?tools=true", http.StatusOK},
		{"IPv6 loopback", "[::1]:8081", "?tools=true", http.StatusOK},
		{"loopback address", "", "?tools=true", http.StatusOK},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req, err := http.NewRequestWithContext(
				t.Context(), http.MethodGet, srv.URL+"/mcp/list"+tt.query, nil,
			)
			require.NoError(t, err)
			req.Host = tt.host
			resp, err := http.DefaultClient.Do(req)
			require.NoError(t, err)
			require.NoError(t, resp.Body.Close())
			require.Equal(t, tt.want, resp.StatusCode)
		})
	}
}

// source: header の identity は、hash が無ければページが推測して付けられる。
func TestAcceptsUnverifiedCaller_ReverseIdentity(t *testing.T) {
	identities := map[string]*config.IdentityProfile{
		"jwt":     {Source: config.IdentitySourceJWT},
		"user-id": {Source: config.IdentitySourceHeader, Header: "X-User-Id"},
		"api-key": {Source: config.IdentitySourceHeader, Header: "X-Api-Key", Hash: true},
	}
	for identity, want := range map[string]bool{"jwt": false, "user-id": true, "api-key": false} {
		srv := &config.Server{Transport: config.MCPTransportReverse, Identity: identity}
		require.Equal(t, want, acceptsUnverifiedCaller(srv, false, identities), identity)
		require.True(t, acceptsUnverifiedCaller(srv, true, identities), identity)
	}
}
