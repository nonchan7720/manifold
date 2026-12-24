package httphandler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/nonchan7720/manifold/pkg/infrastructure/memory"
	"github.com/nonchan7720/manifold/pkg/interfaces/http/middleware"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
)

// ログインからコールバックまでの間、ストアに秘匿値を平文で置かない。
func TestAuthSession_IsEncryptedAtRest(t *testing.T) {
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"upstream-access","token_type":"Bearer"}`))
	}))
	defer tokenSrv.Close()
	srv := &config.Server{Name: "api", OAuth2: &config.OAuth2{
		ClientID: "upstream-client", ClientSecret: "upstream-secret",
		AuthURL: tokenSrv.URL + "/auth", TokenURL: tokenSrv.URL + "/token",
	}}
	regJSON, _ := json.Marshal(ClientRegistration{
		ClientID: "client1", RedirectURIs: []string{"http://localhost:3000/callback"},
	})
	st := newMockStore(map[string]string{"oauth_client:client1": string(regJSON)})
	h := NewAuthHandler(st, config.Servers{"api": srv}, WithEncryptKey(make([]byte, 32)))
	h.httpClient = http.DefaultClient

	login := httptest.NewRecorder()
	h.LoginEndpoint(login, httptest.NewRequestWithContext(t.Context(), http.MethodGet,
		"/api/auth/login?client_id=client1&redirect_uri=http://localhost:3000/callback"+
			"&code_challenge=abc&code_challenge_method=S256&state=downstream-state", nil), srv)
	require.Equal(t, http.StatusFound, login.Code, login.Body.String())

	session := storedAuthSession(t, h, st)
	require.Equal(t, "upstream-secret", session.OAuth2ClientSecret)
	for k, v := range st.data {
		for _, secret := range []string{
			"upstream-secret", "downstream-state", session.UpstreamCodeVerifier,
		} {
			require.NotContains(t, k+v, secret)
		}
	}

	callback := httptest.NewRecorder()
	h.CallbackEndpoint(callback, httptest.NewRequestWithContext(t.Context(), http.MethodGet,
		"/api/auth/callback?code=c&state="+
			url.QueryEscape(upstreamAuthQuery(t, login).Get("state")), nil), srv)
	require.Equal(t, http.StatusFound, callback.Code, callback.Body.String())
	require.Equal(t, "downstream-state", upstreamAuthQuery(t, callback).Get("state"))
}

// gateway.publicURL があれば、Host を偽った要求でも、上流へのコールバック URL は変わらない。
func TestLoginEndpoint_PublicURL_IgnoresHostHeader(t *testing.T) {
	srv := &config.Server{Name: "api", OAuth2: &config.OAuth2{
		ClientID: "upstream-client", AuthURL: "https://idp.example.com/auth",
		TokenURL: "https://idp.example.com/token",
	}}
	regJSON, _ := json.Marshal(ClientRegistration{
		ClientID: "client1", RedirectURIs: []string{"http://localhost:3000/callback"},
	})
	h := NewAuthHandler(
		newMockStore(map[string]string{"oauth_client:client1": string(regJSON)}),
		config.Servers{"api": srv},
	)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet,
		"/api/auth/login?client_id=client1&redirect_uri=http://localhost:3000/callback"+
			"&code_challenge=abc&code_challenge_method=S256", nil)
	req.Host = "attacker.example"
	login := httptest.NewRecorder()
	middleware.PublicURL(
		"https://gateway.example.com",
		http.HandlerFunc(
			func(w http.ResponseWriter, r *http.Request) { h.LoginEndpoint(w, r, srv) },
		),
	).ServeHTTP(login, req)
	require.Equal(t, http.StatusFound, login.Code, login.Body.String())
	require.Equal(t, "https://gateway.example.com/api/auth/callback",
		upstreamAuthQuery(t, login).Get("redirect_uri"))
}

// トークン交換の redirect_uri は、認可の開始時に上流へ渡した値と一致させる。途中で
// gateway.publicURL が変わっても（Pod の入れ替え中など）、コールバックの要求からは作り直さない。
func TestCallbackEndpoint_UsesRedirectURIFromLogin(t *testing.T) {
	for _, tt := range []struct {
		name  string
		saved bool
		want  string
	}{
		{"uses the value sent at login", true, "https://old.example.com/api/auth/callback"},
		{"session from an older version", false, "http://old-host.example.com/api/auth/callback"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var got string
			tokenSrv := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					got = r.FormValue("redirect_uri")
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"access_token":"a","token_type":"Bearer"}`))
				}),
			)
			defer tokenSrv.Close()
			srv := &config.Server{Name: "api", OAuth2: &config.OAuth2{
				ClientID: "upstream-client",
				AuthURL:  tokenSrv.URL + "/auth", TokenURL: tokenSrv.URL + "/token",
			}}
			regJSON, _ := json.Marshal(ClientRegistration{
				ClientID: "client1", RedirectURIs: []string{"http://localhost:3000/callback"},
			})
			st := newMockStore(map[string]string{"oauth_client:client1": string(regJSON)})
			h := NewAuthHandler(st, config.Servers{"api": srv}, WithEncryptKey(make([]byte, 32)))
			h.httpClient = http.DefaultClient
			serve := func(
				publicURL, target string,
				endpoint func(http.ResponseWriter, *http.Request, *config.Server),
			) *httptest.ResponseRecorder {
				rec := httptest.NewRecorder()
				req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
				req.Host = "old-host.example.com"
				middleware.PublicURL(publicURL, http.HandlerFunc(
					func(w http.ResponseWriter, r *http.Request) { endpoint(w, r, srv) },
				)).ServeHTTP(rec, req)
				require.Equal(t, http.StatusFound, rec.Code, rec.Body.String())
				return rec
			}

			login := serve("https://old.example.com",
				"/api/auth/login?client_id=client1&redirect_uri=http://localhost:3000/callback"+
					"&code_challenge=abc&code_challenge_method=S256", h.LoginEndpoint)
			state := upstreamAuthQuery(t, login).Get("state")
			if !tt.saved {
				session := storedAuthSession(t, h, st)
				session.UpstreamRedirectURI = ""
				sessionJSON, _ := json.Marshal(session)
				encrypted, err := h.encryptToken(sessionJSON)
				require.NoError(t, err)
				st.data[secretStoreKey(authSessionKeyPrefix, state)] = encrypted
			}
			serve("https://new.example.com",
				"/api/auth/callback?code=c&state="+url.QueryEscape(state), h.CallbackEndpoint)
			require.Equal(t, tt.want, got)
		})
	}
}

// あるサーバーで始めたログインを、別のサーバーのコールバックでは完了できない。
func TestCallbackEndpoint_RejectsSessionOfAnotherServer(t *testing.T) {
	exchanged := false
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		exchanged = true
	}))
	defer tokenSrv.Close()
	sessionJSON, _ := json.Marshal(AuthSession{
		OAuth2TokenURL: tokenSrv.URL, MCPServerName: "a",
		UpstreamRedirectURI: "https://gateway.example.com/a/auth/callback",
	})
	h := NewAuthHandler(
		newMockStore(map[string]string{"auth_session:st": string(sessionJSON)}),
		config.Servers{}, WithEncryptKey(make([]byte, 32)),
	)
	h.httpClient = http.DefaultClient
	rec := httptest.NewRecorder()
	h.CallbackEndpoint(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet,
		"/b/auth/callback?code=c&state=st", nil),
		&config.Server{Name: "b", OAuth2: &config.OAuth2{ClientID: "b"}})
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Contains(t, rec.Body.String(), "invalid or expired session")
	require.False(t, exchanged)
}

func TestAuthCodeRedirectURL(t *testing.T) {
	for _, tt := range []struct{ name, redirectURI, state, want string }{
		{"plain", "https://app.example.com/cb", "st", "https://app.example.com/cb?code=C&state=st"},
		{
			"keeps the query", "https://app.example.com/cb?tenant=a%2Fb", "st",
			"https://app.example.com/cb?tenant=a%2Fb&code=C&state=st",
		},
		{
			"state cannot add parameters", "https://app.example.com/cb", "x&code=evil#frag",
			"https://app.example.com/cb?code=C&state=x%26code%3Devil%23frag",
		},
		{"custom scheme", "cursor://auth/cb", "st", "cursor://auth/cb?code=C&state=st"},
		{"custom scheme without slashes", "app:cb", "st", "app:cb?code=C&state=st"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := authCodeRedirectURL(tt.redirectURI, "C", tt.state)
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

// 同じ認可コードの要求が同時に来ても、トークンを受け取れるのは 1 つだけ。
func TestTokenEndpoint_CodeIsSingleUseUnderConcurrency(t *testing.T) {
	st, err := memory.NewClient(t.Context())
	require.NoError(t, err)
	h := NewAuthHandler(st, config.Servers{}, WithEncryptKey(make([]byte, 32)))
	tokenJSON, _ := json.Marshal(
		oauth2.Token{AccessToken: "upstream-access", TokenType: "Bearer"},
	)
	encrypted, err := h.encryptToken(tokenJSON)
	require.NoError(t, err)
	const tokenKey = "upstream_token:abc"
	require.NoError(t, st.Set(t.Context(), tokenKey, encrypted, authCodeTTL))
	verifier := strings.Repeat("v", 43)
	codeJSON, _ := json.Marshal(AuthCodeData{
		ClientID:         "client1",
		CodeChallenge:    generateS256Challenge(verifier),
		UpstreamTokenKey: tokenKey,
	})
	require.NoError(t, st.Set(t.Context(),
		secretStoreKey(authCodeKeyPrefix, "code1"), codeJSON, authCodeTTL))

	form := url.Values{
		"grant_type": {"authorization_code"}, "code": {"code1"},
		"code_verifier": {verifier}, "client_id": {"client1"},
	}.Encode()
	codes := make([]int, 20)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range codes {
		wg.Go(func() {
			<-start
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/token",
				strings.NewReader(form))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			rw := httptest.NewRecorder()
			h.TokenEndpoint(rw, req, nil)
			codes[i] = rw.Code
		})
	}
	close(start)
	wg.Wait()

	counts := map[int]int{}
	for _, c := range codes {
		counts[c]++
	}
	require.Equal(t, map[int]int{http.StatusOK: 1, http.StatusBadRequest: 19}, counts)
	_, err = st.Get(t.Context(), tokenKey)
	require.Error(t, err, "the upstream token must not stay in the store")
}
