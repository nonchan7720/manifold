package middleware

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBaseURL(t *testing.T) {
	for _, tc := range []struct {
		name, publicURL, proto string
		tls                    bool
		want                   string
	}{
		{name: "host header", want: "http://attacker.example"},
		{name: "tls", tls: true, want: "https://attacker.example"},
		{name: "forwarded proto", proto: "https", want: "https://attacker.example"},
		{name: "forwarded proto list", proto: "https, http", want: "https://attacker.example"},
		{name: "forwarded proto keeps its case", proto: "HTTPS", want: "HTTPS://attacker.example"},
		{name: "unknown proto is ignored", proto: "javascript", want: "http://attacker.example"},
		{name: "proto cannot carry a host", proto: "https://x/", want: "http://attacker.example"},
		{
			name: "public url wins", publicURL: "https://gateway.example.com", proto: "http",
			want: "https://gateway.example.com",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/mcp/foo", nil)
			req.Host = "attacker.example"
			if tc.tls {
				req.TLS = &tls.ConnectionState{}
			}
			if tc.proto != "" {
				req.Header.Set("X-Forwarded-Proto", tc.proto)
			}
			var base, metadata string
			var fixed bool
			PublicURL(tc.publicURL, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				base, metadata = BaseURL(r), ProtectedResourceMetadataURL(r)
				fixed = HasPublicURL(r.Context())
			})).ServeHTTP(httptest.NewRecorder(), req)
			require.Equal(t, tc.want, base)
			require.Equal(t, tc.want+"/.well-known/oauth-protected-resource/mcp/foo", metadata)
			require.Equal(t, tc.publicURL != "", fixed)
		})
	}
}

// ServeMux が決めたルートは、外側のミドルウェア（otelhttp の http.route）からも見える。
func TestPublicURL_KeepsRoutePattern(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /mcp/{name}", func(http.ResponseWriter, *http.Request) {})
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/mcp/foo", nil)
	PublicURL("https://gateway.example.com", mux).ServeHTTP(httptest.NewRecorder(), req)
	require.Equal(t, "GET /mcp/{name}", req.Pattern)
}
