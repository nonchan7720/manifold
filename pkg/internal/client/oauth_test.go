package client

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nonchan7720/manifold/pkg/internal/contexts"
	"github.com/stretchr/testify/require"
)

func TestOAuth2RoundTripper_NoToken(t *testing.T) {
	rt := NewOAuth2RoundTripper(http.DefaultTransport)

	req, err := http.NewRequestWithContext(
		context.Background(),
		http.MethodGet,
		"http://example.com",
		nil,
	)
	require.NoError(t, err)

	resp, err := rt.RoundTrip(req)
	require.NoError(t, err)
	defer resp.Body.Close() //nolint:errcheck
	require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
}

func TestOAuth2RoundTripper_WithToken(t *testing.T) {
	var capturedAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	rt := NewOAuth2RoundTripper(http.DefaultTransport)

	// contexts.RequestAuthHeader にはプレフィックスなしの生トークンが保存される想定
	ctx := contexts.ToRequestAuthHeader(context.Background(), "my-token")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	require.NoError(t, err)

	resp, err := rt.RoundTrip(req)
	require.NoError(t, err)
	defer resp.Body.Close() //nolint:errcheck

	require.Equal(t, "Bearer my-token", capturedAuth)
}

func TestOAuth2RoundTripper_TokenAlreadyHasBearerPrefix(t *testing.T) {
	var capturedAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	rt := NewOAuth2RoundTripper(http.DefaultTransport)

	// "Bearer " が既に付いていても二重にならない
	ctx := contexts.ToRequestAuthHeader(context.Background(), "Bearer my-token")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	require.NoError(t, err)

	resp, err := rt.RoundTrip(req)
	require.NoError(t, err)
	defer resp.Body.Close() //nolint:errcheck

	require.Equal(t, "Bearer my-token", capturedAuth)
}

// oauth2AuthCapture は受け取った Authorization を記録するサーバーを立てる。
func oauth2AuthCapture(t *testing.T) (srv *httptest.Server, got *string) {
	t.Helper()
	got = new(string)
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*got = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	return srv, got
}

func oauth2Do(t *testing.T, rt http.RoundTripper, target, token, preset string) int {
	t.Helper()
	ctx := context.Background()
	if token != "" {
		ctx = contexts.ToRequestAuthHeader(ctx, token)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	require.NoError(t, err)
	if preset != "" {
		req.Header.Set("Authorization", preset)
	}
	resp, err := rt.RoundTrip(req)
	require.NoError(t, err)
	_ = resp.Body.Close()
	return resp.StatusCode
}

func TestOAuth2RoundTripper_AllowedHost_AttachesToken(t *testing.T) {
	srv, got := oauth2AuthCapture(t)
	rt := NewOAuth2RoundTripper(http.DefaultTransport, srv.URL+"/mcp")

	status := oauth2Do(t, rt, srv.URL+"/other", "tok", "")
	require.Equal(t, http.StatusOK, status)
	require.Equal(t, "Bearer tok", *got)
}

func TestOAuth2RoundTripper_OtherHost_StripsAuthorization(t *testing.T) {
	srv, got := oauth2AuthCapture(t)
	rt := NewOAuth2RoundTripper(http.DefaultTransport, "http://allowed.example.com/mcp")

	status := oauth2Do(t, rt, srv.URL, "tok", "Bearer preset")
	require.Equal(t, http.StatusOK, status)
	require.Empty(t, *got)
}

func TestOAuth2RoundTripper_OtherHost_NoTokenIsNot401(t *testing.T) {
	srv, got := oauth2AuthCapture(t)
	rt := NewOAuth2RoundTripper(http.DefaultTransport, "http://allowed.example.com/mcp")

	status := oauth2Do(t, rt, srv.URL, "", "")
	require.Equal(t, http.StatusOK, status)
	require.Empty(t, *got)
}

func TestOAuth2RoundTripper_HTTPSConfigured_RejectsPlainHTTPHop(t *testing.T) {
	srv, got := oauth2AuthCapture(t)
	// 同じホスト・ポートを https で設定した場合、http:// のホップには付けない。
	rt := NewOAuth2RoundTripper(
		http.DefaultTransport,
		"https://"+srv.Listener.Addr().String()+"/mcp",
	)

	status := oauth2Do(t, rt, srv.URL, "tok", "Bearer preset")
	require.Equal(t, http.StatusOK, status)
	require.Empty(t, *got)
}

func TestOAuth2RoundTripper_NoAllowedURLs_AttachesUnconditionally(t *testing.T) {
	srv, got := oauth2AuthCapture(t)
	rt := NewOAuth2RoundTripper(http.DefaultTransport)

	status := oauth2Do(t, rt, srv.URL, "tok", "")
	require.Equal(t, http.StatusOK, status)
	require.Equal(t, "Bearer tok", *got)
}

func TestOAuth2RoundTripper_AllowedHost_EmptyTokenIs401(t *testing.T) {
	srv, _ := oauth2AuthCapture(t)
	rt := NewOAuth2RoundTripper(http.DefaultTransport, srv.URL)

	status := oauth2Do(t, rt, srv.URL, "", "")
	require.Equal(t, http.StatusUnauthorized, status)
}
