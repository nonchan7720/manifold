package httphandler

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/stretchr/testify/require"
)

const forgedHost = "attacker.example.net"

func forgedRequest(t *testing.T, target string) *http.Request {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
	req.Host = forgedHost
	req.Header.Set("X-Forwarded-Proto", "http")
	return req
}

func TestGetBaseURL_PublicURL(t *testing.T) {
	tests := []struct {
		name      string
		publicURL string
		want      string
	}{
		{"unset uses request", "", "http://" + forgedHost},
		{"public url wins", "https://mcp.example.com", "https://mcp.example.com"},
		{"trailing slash trimmed", "https://mcp.example.com/", "https://mcp.example.com"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := &AuthHandler{}
			WithPublicURL(tt.publicURL)(h)
			require.Equal(t, tt.want, h.getBaseURL(forgedRequest(t, "/")))
		})
	}
}

func TestMetadataEndpoints_PublicURLIgnoresForgedHost(t *testing.T) {
	srv := &config.Server{Name: "testsrv", OAuth2: &config.OAuth2{ClientID: "c"}}
	tests := []struct {
		name       string
		publicURL  string
		wantOrigin string
	}{
		{"public url", "https://mcp.example.com", "https://mcp.example.com"},
		{"unset (regression)", "", "http://" + forgedHost},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := &AuthHandler{}
			WithPublicURL(tt.publicURL)(h)

			rw := httptest.NewRecorder()
			h.MetadataEndpoint(rw, forgedRequest(t, "/.well-known/oauth-authorization-server"), srv)
			var as map[string]any
			require.NoError(t, json.Unmarshal(rw.Body.Bytes(), &as))
			require.Equal(t, tt.wantOrigin+"/mcp/testsrv", as["issuer"])
			require.Equal(t, tt.wantOrigin+"/testsrv/auth/login", as["authorization_endpoint"])
			require.Equal(t, tt.wantOrigin+"/testsrv/auth/token", as["token_endpoint"])
			require.Equal(t, tt.wantOrigin+"/testsrv/auth/clients", as["registration_endpoint"])

			rw = httptest.NewRecorder()
			h.OauthProtectedResource(
				rw,
				forgedRequest(t, "/.well-known/oauth-protected-resource"),
				srv,
			)
			var pr map[string]any
			require.NoError(t, json.Unmarshal(rw.Body.Bytes(), &pr))
			require.Equal(t, tt.wantOrigin+"/mcp/testsrv", pr["resource"])
			require.Equal(t, []any{tt.wantOrigin + "/mcp/testsrv"}, pr["authorization_servers"])
		})
	}
}

// newDCRCaptureAuthServer は DCR の /register 本文を captured に書き出す認可サーバーを起動する。
func newDCRCaptureAuthServer(t *testing.T, captured *[]byte) string {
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
			*captured, _ = io.ReadAll(r.Body)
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

func TestResolveLoginServer_DCRRedirectURIUsesPublicURL(t *testing.T) {
	t.Setenv("TEST", "true")
	tests := []struct {
		name      string
		publicURL string
		want      string
	}{
		{"public url", "https://mcp.example.com", "https://mcp.example.com/testsrv/auth/callback"},
		{"unset (regression)", "", "http://" + forgedHost + "/testsrv/auth/callback"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var body []byte
			authURL := newDCRCaptureAuthServer(t, &body)
			srv := newDiscoverTestBackend(t, authURL, "/mcp",
				"", []string{"/.well-known/oauth-protected-resource"}, true)
			h := newDiscoverTestHandler()
			WithPublicURL(tt.publicURL)(h)

			rw := httptest.NewRecorder()
			got := h.resolveLoginServer(
				t.Context(), rw, forgedRequest(t, "/testsrv/auth/login"), srv,
				&StoreClientRegistration{MCPServerName: "testsrv"},
			)
			require.NotNil(t, got, "body=%s", rw.Body.String())

			var reg struct {
				RedirectURIs []string `json:"redirect_uris"`
			}
			require.NoError(t, json.Unmarshal(body, &reg))
			require.Equal(t, []string{tt.want}, reg.RedirectURIs)
		})
	}
}

func TestWriteListUnauthorized_PublicURL(t *testing.T) {
	tests := []struct {
		name      string
		publicURL string
		want      string
	}{
		{
			"public url",
			"https://mcp.example.com",
			`Bearer resource_metadata="https://mcp.example.com/.well-known/oauth-protected-resource/mcp/foo"`,
		},
		{
			"unset (regression)",
			"",
			`Bearer resource_metadata="http://` + forgedHost + `/.well-known/oauth-protected-resource/mcp/foo"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rw := httptest.NewRecorder()
			writeListUnauthorized(rw, forgedRequest(t, "/mcp/list"), "foo", tt.publicURL)
			require.Equal(t, http.StatusUnauthorized, rw.Code)
			require.Equal(t, tt.want, rw.Header().Get("WWW-Authenticate"))
		})
	}
}
