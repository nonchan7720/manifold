package client

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

// newTestProxy は、届いたリクエストの宛先を記録して 200 を返す HTTP プロキシを立て、
// HTTP_PROXY に設定する。プロキシ自身のアドレスはループバック。
func newTestProxy(t *testing.T) *[]string {
	t.Helper()
	var targets []string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targets = append(targets, r.URL.Host)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(proxy.Close)
	for _, name := range []string{"HTTP_PROXY", "http_proxy"} {
		t.Setenv(name, proxy.URL)
	}
	for _, name := range []string{"NO_PROXY", "no_proxy", "REQUEST_METHOD"} {
		t.Setenv(name, "")
	}
	return &targets
}

// プロキシ経由でも、内部の宛先はプロキシへ渡す前に拒否する。
func TestFilteredHTTPClient_WithProxy_RejectsInternalTargets(t *testing.T) {
	t.Setenv("SKIP_SECURE_CLIENT", "true")
	targets := newTestProxy(t)
	for _, target := range []string{
		"http://169.254.169.254/latest/meta-data/",
		"http://[::ffff:169.254.169.254]/",
		"http://[fe80::1%25eth0]/",
		"http://127.0.0.1:8080/",
		"http://localhost./",
		"http://localhost../",
		"http://169.254.169.254../",
		"http://169.254..169.254/",
		"http://app.localhost/",
		"http://2130706433/",
		"http://0x7f.1/",
		"http://169.254.43518/",
		"http://１６９.２５４.１６９.２５４/",
	} {
		resp, err := doGet(t, NewCallerURLClient(nil), target)
		if resp != nil {
			_ = resp.Body.Close()
		}
		require.Error(t, err, target)
	}
	require.Empty(t, *targets, "no internal target may reach the proxy")
}

func TestFilteredHTTPClient_WithProxy_PrivateRangeFollowsPolicy(t *testing.T) {
	targets := newTestProxy(t)
	_, denied, err := net.ParseCIDR("10.42.0.0/16")
	require.NoError(t, err)

	t.Setenv("SKIP_SECURE_CLIENT", "true")
	resp, err := doGet(t, NewCallerURLClient([]*net.IPNet{denied}), "http://10.0.0.1/f")
	require.NoError(t, err)
	_ = resp.Body.Close()
	require.Equal(t, []string{"10.0.0.1"}, *targets)

	resp, err = doGet(t, NewCallerURLClient([]*net.IPNet{denied}), "http://10.42.0.1/f")
	if resp != nil {
		_ = resp.Body.Close()
	}
	require.ErrorContains(t, err, "deniedCIDRs")
	resp, err = doGet(t, StrictHTTPClient(), "http://10.0.0.1/f")
	if resp != nil {
		_ = resp.Body.Close()
	}
	require.ErrorContains(t, err, "connection to private IP")
	require.Len(t, *targets, 1)
}

// 運用者が設定したプロキシ自体は、内部のアドレスにあっても使える。ゲートウェイから解決
// できない名前は、プロキシに解決を任せる。
func TestFilteredHTTPClient_WithProxy_AllowsInternalProxyAndPublicTargets(t *testing.T) {
	t.Setenv("SKIP_SECURE_CLIENT", "false")
	targets := newTestProxy(t)
	for _, target := range []string{"http://203.0.113.10/f", "http://files.example.invalid/f"} {
		resp, err := doGet(t, StrictHTTPClient(), target)
		require.NoError(t, err, target)
		_ = resp.Body.Close()
	}
	require.Equal(t, []string{"203.0.113.10", "files.example.invalid"}, *targets)
}

// プロキシの宛先へリダイレクトされても、各ホップで検査する。
// 大文字と小文字の環境変数が両方あれば、http.ProxyFromEnvironment と同じく大文字を使う。
func TestProxyConfigFromEnvironment_PrefersUppercase(t *testing.T) {
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY"} {
		t.Setenv(name, "upper."+name)
		t.Setenv(strings.ToLower(name), "lower")
	}
	cfg := proxyConfigFromEnvironment()
	require.Equal(t, "upper.HTTP_PROXY", cfg.HTTPProxy)
	require.Equal(t, "upper.HTTPS_PROXY", cfg.HTTPSProxy)
	require.Equal(t, "upper.NO_PROXY", cfg.NoProxy)

	t.Setenv("NO_PROXY", "")
	require.Equal(t, "lower", proxyConfigFromEnvironment().NoProxy)
}

func TestFilteredHTTPClient_WithProxy_ChecksRedirectTarget(t *testing.T) {
	var targets []string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targets = append(targets, r.URL.Host)
		http.Redirect(w, r, "http://169.254.169.254/", http.StatusFound)
	}))
	t.Cleanup(proxy.Close)
	newTestProxy(t)
	t.Setenv("HTTP_PROXY", proxy.URL)
	t.Setenv("http_proxy", proxy.URL)

	resp, err := doGet(t, NewCallerURLClient(nil), "http://203.0.113.10/f")
	if resp != nil {
		_ = resp.Body.Close()
	}
	require.ErrorContains(t, err, "connection to private IP 169.254.169.254")
	require.Equal(t, []string{"203.0.113.10"}, targets)
}

func TestProxyAwareTransport_CheckTarget_ResolvedName(t *testing.T) {
	tr := newProxyAwareTransport(DialPolicy{}, CustomTransport())
	tr.proxyFor = func(*url.URL) (*url.URL, error) { return nil, errors.New("unused") }
	tr.lookup = func(_ context.Context, host string) ([]net.IPAddr, error) {
		switch host {
		case "mixed.example.com":
			return []net.IPAddr{
				{IP: net.ParseIP("203.0.113.10")}, {IP: net.ParseIP("169.254.169.254")},
			}, nil
		case "public.example.com":
			return []net.IPAddr{{IP: net.ParseIP("203.0.113.10")}}, nil
		}
		return nil, errors.New("no such host")
	}
	require.ErrorContains(t, tr.checkTarget(t.Context(), "Mixed.example.com."), "169.254.169.254")
	require.NoError(t, tr.checkTarget(t.Context(), "public.example.com"))
	require.NoError(t, tr.checkTarget(t.Context(), "unresolvable.example.com"))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, tr.checkTarget(ctx, "unresolvable.example.com"), context.Canceled)
}

// 応答しない DNS を待って、リクエストの期限を使い切らない。
func TestProxyAwareTransport_CheckTarget_SilentDNS_LetsTargetThrough(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := &proxyAwareTransport{
			lookup: func(ctx context.Context, _ string) ([]net.IPAddr, error) {
				<-ctx.Done()
				return nil, ctx.Err()
			},
		}
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		start := time.Now()
		require.NoError(t, tr.checkTarget(ctx, "files.example.com"))
		require.Equal(t, proxiedTargetLookupTimeout, time.Since(start))
	})
}
