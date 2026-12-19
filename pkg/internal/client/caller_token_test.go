package client

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nonchan7720/manifold/pkg/internal/contexts"
	"github.com/stretchr/testify/require"
)

func doCallerTokenRequest(
	t *testing.T,
	rt http.RoundTripper,
	target, token string,
	hdr map[string]string,
) {
	t.Helper()
	ctx := t.Context()
	if token != "" {
		ctx = contexts.ToRequestAuthHeader(ctx, token)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	require.NoError(t, err)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := rt.RoundTrip(req)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
}

func TestCallerTokenRoundTripper(t *testing.T) {
	var gotAuth string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
	}))
	t.Cleanup(backend.Close)
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
	}))
	t.Cleanup(other.Close)

	rt := NewCallerTokenRoundTripper(http.DefaultTransport, backend.URL)

	t.Run("same host gets the token", func(t *testing.T) {
		doCallerTokenRequest(t, rt, backend.URL, "Bearer abc", nil)
		require.Equal(t, "Bearer abc", gotAuth)
	})
	t.Run("raw token without prefix", func(t *testing.T) {
		doCallerTokenRequest(t, rt, backend.URL, "abc", nil)
		require.Equal(t, "Bearer abc", gotAuth)
	})
	t.Run("other host does not get the token", func(t *testing.T) {
		doCallerTokenRequest(
			t,
			rt,
			other.URL,
			"Bearer abc",
			map[string]string{"Authorization": "Bearer fixed"},
		)
		require.Empty(t, gotAuth)
	})
	t.Run("empty token keeps the configured header", func(t *testing.T) {
		doCallerTokenRequest(
			t,
			rt,
			backend.URL,
			"",
			map[string]string{"Authorization": "Bearer fixed"},
		)
		require.Equal(t, "Bearer fixed", gotAuth)
	})
	t.Run("empty token sends no Authorization", func(t *testing.T) {
		doCallerTokenRequest(t, rt, backend.URL, "", nil)
		require.Empty(t, gotAuth)
	})
	t.Run("no allowed host never sends the token", func(t *testing.T) {
		doCallerTokenRequest(
			t,
			NewCallerTokenRoundTripper(http.DefaultTransport),
			backend.URL,
			"Bearer abc",
			nil,
		)
		require.Empty(t, gotAuth)
	})
}

type captureRoundTripper struct{ auth string }

func (c *captureRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	c.auth = req.Header.Get("Authorization")
	return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody, Request: req}, nil
}

// https を設定したホストでは、同一ホスト・実効ポートの平文 http のホップ
// （https → http のリダイレクトなど）にトークンを付けず、Authorization も外す。
// http を明示したホストには、平文でも付ける。
func TestCallerTokenRoundTripper_SchemeDowngrade(t *testing.T) {
	tests := []struct {
		name       string
		configured string
		target     string
		wantAuth   string
	}{
		{
			"https configured, https hop",
			"https://tools.example.com/mcp",
			"https://tools.example.com/mcp",
			"Bearer caller",
		},
		{
			"https configured, http hop on 443",
			"https://tools.example.com/mcp",
			"http://tools.example.com:443/mcp",
			"",
		},
		{
			"http configured, http hop",
			"http://backend:8087/mcp",
			"http://backend:8087/mcp",
			"Bearer caller",
		},
		{
			"http configured, https hop",
			"http://backend:8087/mcp",
			"https://backend:8087/mcp",
			"Bearer caller",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			base := &captureRoundTripper{}
			rt := NewCallerTokenRoundTripper(base, tt.configured)
			doCallerTokenRequest(t, rt, tt.target, "Bearer caller",
				map[string]string{"Authorization": "Bearer fixed"})
			require.Equal(t, tt.wantAuth, base.auth)
		})
	}
}
