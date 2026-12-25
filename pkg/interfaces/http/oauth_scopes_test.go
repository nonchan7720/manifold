package httphandler

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/stretchr/testify/require"
)

func TestUpstreamScopes(t *testing.T) {
	authServer := []string{"admin", "read", "offline_access"}
	for _, tt := range []struct {
		name                 string
		challenge            string
		resource, authServer []string
		want                 []string
	}{
		{
			"challenge and resource", `Bearer scope="read list"`, []string{"read", "call"},
			authServer, []string{"read", "list", "call", "offline_access"},
		},
		{"resource only", `Bearer`, []string{"read"}, []string{"admin"}, []string{"read"}},
		{
			"another scheme is ignored", `Basic scope="x"`, []string{"read"},
			[]string{"admin"}, []string{"read"},
		},
		{"falls back to the auth server", `Bearer`, nil, authServer, authServer},
		{"nothing advertised", `Bearer`, nil, nil, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			challenged := challengeScopes(t.Context(), "backend", []string{tt.challenge})
			require.Equal(t, tt.want, upstreamScopes(challenged, tt.resource, tt.authServer))
		})
	}
}

// 読めないヘッダーは、値を出さずに警告する。
func TestChallengeScopes_MalformedHeader_WarnsWithoutValue(t *testing.T) {
	var logs bytes.Buffer
	original := slog.Default()
	t.Cleanup(func() { slog.SetDefault(original) })
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))

	header := `Bearer scope="read", error="s3cret`
	require.Empty(t, challengeScopes(t.Context(), "backend", []string{header}))
	require.Contains(t, logs.String(), "server=backend")
	require.NotContains(t, logs.String(), "s3cret")
}

// 認可サーバーが広告する無関係なスコープまで要求しない。
func TestDiscoverOAuth2_RequestsOnlyBackendScopes(t *testing.T) {
	var base string
	writeJSON := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Www-Authenticate", fmt.Sprintf(
			`Bearer resource_metadata="%s/prm", scope="tools:list"`, base))
		w.WriteHeader(http.StatusUnauthorized)
	})
	mux.HandleFunc("/prm", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, map[string]any{
			"resource": base + "/mcp", "authorization_servers": []string{base},
			"scopes_supported": []string{"tools:call"},
		})
	})
	mux.HandleFunc("/.well-known/oauth-authorization-server",
		func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, map[string]any{
				"issuer": base, "authorization_endpoint": base + "/auth",
				"token_endpoint": base + "/token", "registration_endpoint": base + "/register",
				"response_types_supported":         []string{"code"},
				"code_challenge_methods_supported": []string{"S256"},
				"scopes_supported":                 []string{"tools:list", "admin:all"},
			})
		})
	mux.HandleFunc("/register", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"client_id":"cid","redirect_uris":["https://gw.example.com/cb"]}`))
	})
	backend := httptest.NewServer(mux)
	defer backend.Close()
	base = backend.URL

	srv := &config.Server{
		Name: "testsrv", Transport: config.MCPTransportHTTP, URL: base + "/mcp",
	}
	got, err := newDiscoverTestHandler().discoverOAuth2(
		t.Context(), srv, "https://gateway.example.com")
	require.NoError(t, err)
	require.Equal(t, []string{"tools:list", "tools:call"}, got.Scopes)
}
