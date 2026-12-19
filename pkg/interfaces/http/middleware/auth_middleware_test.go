package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/nonchan7720/manifold/pkg/internal/contexts"
	"github.com/stretchr/testify/require"
)

func TestExtractBearerToken(t *testing.T) {
	tests := []struct {
		name     string
		header   string
		expected string
	}{
		{"valid bearer", "Bearer token123", "token123"},
		{"empty header", "", ""},
		{"basic auth", "Basic dXNlcjpwYXNz", ""},
		{"no space after Bearer", "Bearertoken", ""},
		{
			"bearer with complex token",
			"Bearer eyJhbGciOiJSUzI1NiJ9.payload.sig",
			"eyJhbGciOiJSUzI1NiJ9.payload.sig",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
			if tt.header != "" {
				r.Header.Set("Authorization", tt.header)
			}
			got := ExtractBearerToken(r)
			require.Equal(t, tt.expected, got)
		})
	}
}

func TestJWT_ServerNotFound(t *testing.T) {
	servers := config.Servers{
		"test": &config.Server{},
	}
	var called bool
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	})
	mux := http.NewServeMux()
	mux.Handle("/{server_name}/mcp", JWT(servers, "server_name")(next))

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/unknown/mcp", nil)
	rw := httptest.NewRecorder()
	mux.ServeHTTP(rw, req)
	require.True(t, called)
	require.Equal(t, http.StatusOK, rw.Code)
}

func TestJWT_NoOAuth2_WithToken(t *testing.T) {
	servers := config.Servers{
		"test": &config.Server{OAuth2: nil},
	}
	var capturedToken string
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedToken = contexts.FromRequestAuthHeader(r.Context())
		w.WriteHeader(http.StatusOK)
	})
	mux := http.NewServeMux()
	mux.Handle("/{server_name}/mcp", JWT(servers, "server_name")(next))

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/test/mcp", nil)
	req.Header.Set("Authorization", "Bearer my-token")
	rw := httptest.NewRecorder()
	mux.ServeHTTP(rw, req)
	require.Equal(t, http.StatusOK, rw.Code)
	require.Equal(t, "my-token", capturedToken)
}

func TestJWT_NoOAuth2_NoToken(t *testing.T) {
	servers := config.Servers{
		"test": &config.Server{OAuth2: nil},
	}
	var called bool
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	})
	mux := http.NewServeMux()
	mux.Handle("/{server_name}/mcp", JWT(servers, "server_name")(next))

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/test/mcp", nil)
	rw := httptest.NewRecorder()
	mux.ServeHTTP(rw, req)
	require.False(t, called)
	require.Equal(t, http.StatusUnauthorized, rw.Code)
}

func TestJWT_WithOAuth2_NoToken(t *testing.T) {
	servers := config.Servers{
		"test": &config.Server{OAuth2: &config.OAuth2{ClientID: "client1"}},
	}
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux := http.NewServeMux()
	mux.Handle("/{server_name}/mcp", JWT(servers, "server_name")(next))

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/test/mcp", nil)
	rw := httptest.NewRecorder()
	mux.ServeHTTP(rw, req)
	require.Equal(t, http.StatusUnauthorized, rw.Code)
	require.Contains(t, rw.Header().Get("WWW-Authenticate"), "Bearer resource_metadata=")
}

func TestJWT_WithOAuth2_WithToken(t *testing.T) {
	servers := config.Servers{
		"test": &config.Server{OAuth2: &config.OAuth2{ClientID: "client1"}},
	}
	var capturedToken string
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedToken = contexts.FromRequestAuthHeader(r.Context())
		w.WriteHeader(http.StatusOK)
	})
	mux := http.NewServeMux()
	mux.Handle("/{server_name}/mcp", JWT(servers, "server_name")(next))

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/test/mcp", nil)
	req.Header.Set("Authorization", "Bearer oauth-token")
	rw := httptest.NewRecorder()
	mux.ServeHTTP(rw, req)
	require.Equal(t, http.StatusOK, rw.Code)
	require.Equal(t, "oauth-token", capturedToken)
}

func TestJWT_WithOAuth2_XForwardedProto(t *testing.T) {
	servers := config.Servers{
		"test": &config.Server{OAuth2: &config.OAuth2{ClientID: "client1"}},
	}
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux := http.NewServeMux()
	mux.Handle("/{server_name}/mcp", JWT(servers, "server_name")(next))

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/test/mcp", nil)
	req.Header.Set("X-Forwarded-Proto", "https")
	rw := httptest.NewRecorder()
	mux.ServeHTTP(rw, req)
	require.Equal(t, http.StatusUnauthorized, rw.Code)
	wwwAuth := rw.Header().Get("WWW-Authenticate")
	require.Contains(t, wwwAuth, "https://")
}

func TestProtectedResourceMetadataURL(t *testing.T) {
	const base = "http://gateway.example.com/.well-known/oauth-protected-resource"
	tests := []struct {
		name string
		path string
		want string
	}{
		{"mcp server", "/mcp/foo", base + "/mcp/foo"},
		{"mcp server with trailing path", "/mcp/foo/x", base + "/mcp/foo"},
		{"other path", "/other", base},
		{"mcp without name", "/mcp/", base},
		{"name needing escape", "/mcp/a%20b", base + "/mcp/a%20b"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, tt.path, nil)
			req.Host = "gateway.example.com"
			require.Equal(t, tt.want, ProtectedResourceMetadataURL(req, ""))
		})
	}
}

func TestProtectedResourceMetadataURL_PublicURL(t *testing.T) {
	tests := []struct {
		name      string
		publicURL string
		path      string
		want      string
	}{
		{
			"public url", "https://mcp.example.com", "/mcp/foo",
			"https://mcp.example.com/.well-known/oauth-protected-resource/mcp/foo",
		},
		{
			"trailing slash", "https://mcp.example.com/", "/other",
			"https://mcp.example.com/.well-known/oauth-protected-resource",
		},
		{
			"unset uses request", "", "/mcp/foo",
			"http://evil.example.net/.well-known/oauth-protected-resource/mcp/foo",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, tt.path, nil)
			req.Host = "evil.example.net"
			req.Header.Set("X-Forwarded-Proto", "http")
			require.Equal(t, tt.want, ProtectedResourceMetadataURL(req, tt.publicURL))
		})
	}
}

func TestJWT_WithPublicURL_ResourceMetadataIgnoresForgedHost(t *testing.T) {
	servers := config.Servers{
		"test": &config.Server{OAuth2: &config.OAuth2{ClientID: "client1"}},
	}
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux := http.NewServeMux()
	mux.Handle("/mcp/{server_name}",
		JWT(servers, "server_name", WithJWTPublicURL("https://mcp.example.com"))(next))

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/mcp/test", nil)
	req.Host = "evil.example.net"
	req.Header.Set("X-Forwarded-Proto", "http")
	rw := httptest.NewRecorder()
	mux.ServeHTTP(rw, req)
	require.Equal(t, http.StatusUnauthorized, rw.Code)
	require.Equal(
		t,
		`Bearer resource_metadata="https://mcp.example.com/.well-known/oauth-protected-resource/mcp/test"`,
		rw.Header().Get("WWW-Authenticate"),
	)
}
