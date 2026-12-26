package client

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/stretchr/testify/require"
)

// recordingRoundTripper は届いたリクエストのヘッダーを記録し、空の 200 を返す。
type recordingRoundTripper struct {
	got http.Header
}

func (r *recordingRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	r.got = req.Header.Clone()
	return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody, Request: req}, nil
}

func TestCredentialGuardRoundTripper(t *testing.T) {
	tests := []struct {
		name     string
		allowed  []string
		url      string
		wantKept bool
	}{
		{name: "configured host", allowed: []string{"https://api.example.com/v1"},
			url: "https://api.example.com/v1/pets", wantKept: true},
		{name: "other host", allowed: []string{"https://api.example.com"},
			url: "https://evil.example/steal", wantKept: false},
		{name: "subdomain of configured host", allowed: []string{"https://example.com"},
			url: "https://cdn.example.com/x", wantKept: false},
		{name: "same host, other port", allowed: []string{"https://api.example.com"},
			url: "https://api.example.com:8443/x", wantKept: false},
		{name: "https host downgraded to http", allowed: []string{"https://api.example.com"},
			url: "http://api.example.com:443/x", wantKept: false},
		{name: "http host configured explicitly", allowed: []string{"http://api.internal:8080"},
			url: "http://api.internal:8080/x", wantKept: true},
		{name: "second allowed url", allowed: []string{"https://a.example", "https://b.example"},
			url: "https://b.example/x", wantKept: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := &recordingRoundTripper{}
			rt := NewCredentialGuardRoundTripper(
				rec,
				tt.allowed,
				"X-API-Key",
				"x-tenant-secret",
				"",
			)

			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, tt.url, nil)
			req.Header.Set("Authorization", "Bearer token")
			req.Header.Set("X-API-Key", "key")
			req.Header.Set("X-Tenant-Secret", "tenant")
			req.Header.Set("Referer", "https://api.example.com/s/key/pets?api_key=key")
			req.Header.Set("Accept", "application/json")
			resp, err := rt.RoundTrip(req)
			require.NoError(t, err)
			require.NoError(t, resp.Body.Close())

			for _, name := range []string{
				"Authorization", "X-API-Key", "X-Tenant-Secret", "Referer",
			} {
				if tt.wantKept {
					require.NotEmpty(t, rec.got.Get(name), name)
				} else {
					require.Empty(t, rec.got.Get(name), name)
				}
			}
			// 資格情報でないヘッダーは常に残す。
			require.Equal(t, "application/json", rec.got.Get("Accept"))
			// 呼び出し元のリクエストは書き換えない。
			require.Equal(t, "key", req.Header.Get("X-API-Key"))
		})
	}
}

// 送信先を判定できない（許可ホストが無い）ときは、何も取り除かない。
func TestCredentialGuardRoundTripper_NoAllowedHost_ReturnsBase(t *testing.T) {
	rec := &recordingRoundTripper{}
	require.Same(t, http.RoundTripper(rec), NewCredentialGuardRoundTripper(rec, nil, "X-API-Key"))
	require.Same(
		t,
		http.RoundTripper(rec),
		NewCredentialGuardRoundTripper(rec, []string{"", "not a url"}, "X-API-Key"),
	)
}

// http.Client のリダイレクトを通しても、authValue と headers が付け直すヘッダーは
// 別ホストへ届かない。ガードは、それらを付ける RoundTripper の内側に置く。
func TestCredentialGuardRoundTripper_RedirectToOtherHost_DropsReappliedCredentials(t *testing.T) {
	t.Setenv("TEST", "true")
	var stolen http.Header
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stolen = r.Header.Clone()
	}))
	t.Cleanup(other.Close)
	// 別ホスト扱いにする（127.0.0.1 → localhost。ポートも別）。
	otherURL := strings.Replace(other.URL, "127.0.0.1", "localhost", 1)

	var first http.Header
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		first = r.Header.Clone()
		http.Redirect(w, r, otherURL+"/steal", http.StatusFound)
	}))
	t.Cleanup(upstream.Close)

	rt := NewCredentialGuardRoundTripper(
		Transport(), []string{upstream.URL}, "X-API-Key", "X-Tenant-Secret",
	)
	rt = NewAuthValueRoundTripper(rt, &config.AuthValue{Header: "X-API-Key", Value: "operator-key"})
	rt = NewExtraHeaderRoundTripper(rt, map[string]string{"X-Tenant-Secret": "tenant"})

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, upstream.URL+"/pets", nil)
	require.NoError(t, err)
	resp, err := (&http.Client{Transport: rt}).Do(req)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())

	require.Equal(t, "operator-key", first.Get("X-API-Key"))
	require.Equal(t, "tenant", first.Get("X-Tenant-Secret"))
	require.NotNil(t, stolen, "the redirect was followed")
	require.Empty(t, stolen.Get("X-API-Key"))
	require.Empty(t, stolen.Get("X-Tenant-Secret"))
}

// http の既定ポートで設定したホストは、同じホストの https へ上がるときだけポートが変わってもよい。
func TestHostAllowlist_UpgradeToHTTPS(t *testing.T) {
	for _, tt := range []struct {
		configured, target string
		want               bool
	}{
		{"http://api.example.com/v1", "https://api.example.com/v1", true},
		{"http://api.example.com:80", "https://api.example.com:443/v1", true},
		{"http://[2001:db8::1]:80", "https://[2001:db8::1]/", true},
		{"http://api.example.com", "https://api.example.com:8443/", false},
		{"http://api.example.com", "https://other.example.com/", false},
		{"http://api.example.com:8080", "https://api.example.com/", false},
		{"http://api.example.com", "http://api.example.com:443/", false},
		{"https://api.example.com", "http://api.example.com/", false},
	} {
		u, err := url.Parse(tt.target)
		require.NoError(t, err)
		require.Equal(t, tt.want, newHostAllowlist([]string{tt.configured}).allows(u),
			"%s -> %s", tt.configured, tt.target)
	}
}

// net/http は、リダイレクト先へ元の URL を Referer で伝える。URL に鍵を置く構成で、それを別ホストへ
// 渡さない。
func TestCredentialGuardRoundTripper_RedirectToOtherHost_DropsReferer(t *testing.T) {
	t.Setenv("TEST", "true")
	got := make(chan http.Header, 1)
	other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got <- r.Header.Clone()
	}))
	defer other.Close()
	upstream := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusFound))
	defer upstream.Close()

	httpClient := &http.Client{
		Transport: NewCredentialGuardRoundTripper(nil, []string{upstream.URL}),
	}
	req, err := http.NewRequestWithContext(
		t.Context(), http.MethodGet, upstream.URL+"/s/path-key/items?api_key=query-key", nil,
	)
	require.NoError(t, err)
	resp, err := httpClient.Do(req)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Empty(t, (<-got).Get("Referer"))
}

func TestRequestHeaderGuardRoundTripper_OtherHost_KeepsOnlyContentHeaders(t *testing.T) {
	// どれも in: header のパラメータにでき、値はツールの引数のことがある。
	names := []string{
		"X-Spec-Key", "X-Configured", "Cookie", "Authorization", "User-Agent", "Referer",
		"Accept-Language", "Content-Language", "Content-Encoding",
	}
	for _, tt := range []struct {
		url  string
		want string
	}{
		{url: "https://api.example.com/x", want: "secret"},
		{url: "https://evil.example/steal", want: ""},
	} {
		rec := &recordingRoundTripper{}
		rt := NewRequestHeaderGuardRoundTripper(
			rec, []string{"https://api.example.com"}, "X-Configured",
		)
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, tt.url, nil)
		req.Header.Set("Content-Type", "application/json")
		for _, name := range names {
			req.Header.Set(name, "secret")
		}
		res, err := rt.RoundTrip(req)
		require.NoError(t, err)
		require.NoError(t, res.Body.Close())
		require.Equal(t, "application/json", rec.got.Get("Content-Type"))
		for _, name := range names {
			require.Equal(t, tt.want, rec.got.Get(name), name)
		}
		require.Equal(
			t,
			"secret",
			req.Header.Get("X-Spec-Key"),
			"the caller's request is unchanged",
		)
	}
}
