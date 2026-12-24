package httphandler

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/stretchr/testify/require"
)

func TestRedirectURIRegistered(t *testing.T) {
	registered := []string{
		"http://127.0.0.1/callback", "http://localhost:3000/cb?app=1", "http://[::1]:1/cb",
		"https://app.example.com/cb", "https://127.0.0.1/cb",
	}
	for _, tt := range []struct {
		name, requested string
		want            bool
	}{
		{"exact", "https://app.example.com/cb", true},
		{"loopback port", "http://127.0.0.1:51234/callback", true},
		{"loopback name with another port", "http://localhost:51234/cb?app=1", true},
		{"loopback IPv6 with another port", "http://[::1]:51234/cb", true},
		{"https port must match", "https://app.example.com:8443/cb", false},
		{"https loopback port must match", "https://127.0.0.1:8443/cb", false},
		{"another path", "http://127.0.0.1:51234/other", false},
		{"encoded path", "http://127.0.0.1:51234/%63allback", false},
		{"another query", "http://localhost:51234/cb?app=2", false},
		{"another loopback host", "http://localhost:51234/callback", false},
		{"userinfo", "http://127.0.0.1:1@attacker.example/callback", false},
		{"userinfo on loopback", "http://x@127.0.0.1:51234/callback", false},
		{"host suffix", "http://127.0.0.1.attacker.example/callback", false},
		{"fragment", "http://127.0.0.1:51234/callback#x", false},
		{"empty", "", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, redirectURIRegistered(registered, tt.requested))
		})
	}
}

// 上流でログインを断ったことが、クライアントのリダイレクト先へ伝わる。
func TestCallbackEndpoint_ReturnsUpstreamErrorToClient(t *testing.T) {
	for upstream, want := range map[string]string{
		"access_denied":    "access_denied",
		"interaction%0Ax1": "server_error",
	} {
		t.Run(want, func(t *testing.T) {
			sessionJSON, _ := json.Marshal(AuthSession{
				RedirectURI: "http://localhost:3000/callback?app=1", State: "downstream&state",
				MCPServerName: "myserver",
			})
			st := newMockStore(map[string]string{"auth_session:sess": string(sessionJSON)})
			srv := &config.Server{Name: "myserver", OAuth2: &config.OAuth2{ClientID: "c"}}
			h := NewAuthHandler(
				st,
				config.Servers{"myserver": srv},
				WithEncryptKey(make([]byte, 32)),
			)
			call := func() *httptest.ResponseRecorder {
				rw := httptest.NewRecorder()
				h.CallbackEndpoint(rw, httptest.NewRequestWithContext(t.Context(), http.MethodGet,
					"/myserver/auth/callback?state=sess&error="+upstream+
						"&error_description=upstream-detail", nil), srv)
				return rw
			}
			rw := call()
			require.Equal(t, http.StatusFound, rw.Code, rw.Body.String())
			u, err := url.Parse(rw.Header().Get("Location"))
			require.NoError(t, err)
			require.Equal(t, "localhost:3000", u.Host)
			require.Equal(t, url.Values{
				"app": {"1"}, "error": {want}, "state": {"downstream&state"},
			}, u.Query())
			// セッションは使い切る。
			require.Equal(t, http.StatusBadRequest, call().Code)
		})
	}
}

// クライアントは error を読んで、ログインし直すか再試行するかを決める。
func TestTokenEndpoint_RefreshErrors(t *testing.T) {
	for _, tt := range []struct {
		name           string
		upstreamStatus int
		upstreamBody   string
		wantStatus     int
		wantError      string
	}{
		{"rejected", 400, `{"error":"invalid_grant"}`, 400, "invalid_grant"},
		{"rejected with 200", 200, `{"error":"bad_refresh_token"}`, 400, "invalid_grant"},
		{"rejected without a code", 401, `no`, 400, "invalid_grant"},
		{"rejected with another status", 403, `{"error":"invalid_grant"}`, 400, "invalid_grant"},
		{"rejected with a custom code", 403, `{"error":"token_expired"}`, 400, "invalid_grant"},
		{"client credentials changed", 401, `{"error":"invalid_client"}`, 400, "invalid_grant"},
		{"blocked by a proxy", 403, `<html>upstream-detail</html>`, 502, "server_error"},
		{"misrouted", 404, `{"error":"Not Found"}`, 502, "server_error"},
		{"upstream down", 503, `upstream-detail`, 502, "server_error"},
		{"rate limited", 429, `{"error":"slow_down"}`, 502, "server_error"},
		{"temporary", 400, `{"error":"temporarily_unavailable"}`, 502, "server_error"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(
				func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(tt.upstreamStatus)
					_, _ = w.Write([]byte(tt.upstreamBody))
				}))
			defer upstream.Close()
			st := newMockStore(map[string]string{})
			h := NewAuthHandler(st, config.Servers{}, WithEncryptKey(make([]byte, 32)))
			h.httpClient = http.DefaultClient
			sessionJSON, _ := json.Marshal(RefreshTokenSession{
				OAuth2ClientID: "c", OAuth2TokenURL: upstream.URL, ClientID: "client1",
			})
			encrypted, err := h.encryptToken(sessionJSON)
			require.NoError(t, err)
			key := secretStoreKey(refreshSessionKeyPrefix, "rt")
			st.data[key] = encrypted

			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/token",
				strings.NewReader("grant_type=refresh_token&refresh_token=rt&client_id=client1"))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			rw := httptest.NewRecorder()
			h.TokenEndpoint(rw, req, nil)

			require.Equal(t, tt.wantStatus, rw.Code)
			require.Equal(t, "application/json", rw.Header().Get("Content-Type"))
			require.Equal(t, "no-store", rw.Header().Get("Cache-Control"))
			require.NotContains(t, rw.Body.String(), "upstream-detail")
			var body map[string]string
			require.NoError(t, json.Unmarshal(rw.Body.Bytes(), &body))
			require.Equal(t, tt.wantError, body["error"])
			// 失敗しても、再試行できるようにセッションは残す。
			require.Contains(t, st.data, key)
		})
	}
}

// ストアの障害は、認可コードやリフレッシュトークンが無効なことと区別する。
func TestOAuthEndpoints_StoreFailureIsNotInvalidGrant(t *testing.T) {
	h := NewAuthHandler(&failingStore{
		mockStore: newMockStore(map[string]string{}),
		err:       errors.New("redis: connection refused"),
	}, config.Servers{})
	for _, form := range []string{
		"grant_type=refresh_token&refresh_token=rt",
		"grant_type=authorization_code&code=c&code_verifier=v",
	} {
		req := httptest.NewRequestWithContext(
			t.Context(), http.MethodPost, "/token", strings.NewReader(form),
		)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rw := httptest.NewRecorder()
		h.TokenEndpoint(rw, req, nil)
		require.Equal(t, http.StatusInternalServerError, rw.Code, form)
		require.JSONEq(t, `{"error":"server_error"}`, rw.Body.String(), form)
	}

	req := httptest.NewRequestWithContext(
		t.Context(), http.MethodGet, "/s/auth/callback?state=s&code=c", nil,
	)
	rw := httptest.NewRecorder()
	h.CallbackEndpoint(rw, req, &config.Server{Name: "s"})
	require.Equal(t, http.StatusInternalServerError, rw.Code)
}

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
			require.Equal(t, tt.want,
				upstreamScopes([]string{tt.challenge}, tt.resource, tt.authServer))
		})
	}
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
		{"not discovered yet", nil, http.StatusOK},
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
