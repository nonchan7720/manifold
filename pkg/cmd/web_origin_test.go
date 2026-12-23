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
				config.Servers{"svc": tt.server}, gateway, "server_name",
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
