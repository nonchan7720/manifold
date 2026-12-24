package client

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/nonchan7720/manifold/pkg/util"
	"golang.org/x/net/http/httpproxy"
	"golang.org/x/net/idna"
)

// proxyAwareTransport は、環境変数のプロキシ（HTTP_PROXY / HTTPS_PROXY / NO_PROXY）が
// 適用されるリクエストを、宛先ホストを policy で検査してからプロキシへ渡す RoundTripper。
//
// プロキシ経由では、dialer が見る接続先はプロキシのアドレスで、宛先ではない。dialer の検査
// だけに頼ると、宛先が 169.254.169.254 でもそのままプロキシへ渡る。一方で、運用者が設定した
// プロキシ自体は内部のアドレスにあるのが普通なので、そこへの接続は検査しない。
type proxyAwareTransport struct {
	policy   DialPolicy
	proxyFor func(*url.URL) (*url.URL, error)
	lookup   func(ctx context.Context, host string) ([]net.IPAddr, error)
	// direct はプロキシを使わない。dialer が接続先 IP を検査する。
	direct http.RoundTripper
	// proxied は常にプロキシを使う。dialer は検査しない。
	proxied http.RoundTripper
}

func newProxyAwareTransport(policy DialPolicy, direct *http.Transport) *proxyAwareTransport {
	proxyFor := proxyConfigFromEnvironment().ProxyFunc()
	direct.Proxy = nil
	proxied := CustomTransport()
	proxied.Proxy = func(req *http.Request) (*url.URL, error) { return proxyFor(req.URL) }
	return &proxyAwareTransport{
		policy:   policy,
		proxyFor: proxyFor,
		lookup:   net.DefaultResolver.LookupIPAddr,
		direct:   direct,
		proxied:  proxied,
	}
}

// proxyConfigFromEnvironment は、環境変数のプロキシ設定を、http.ProxyFromEnvironment と同じ
// 優先順位（大文字が先）で読む。httpproxy.FromEnvironment は小文字を先に見るので、両方に違う
// 値があると、バックエンドを呼ぶクライアントと別のプロキシを使ってしまう。
// http.ProxyFromEnvironment を使わないのは、最初に読んだ値をプロセスの終わりまで使い回すため。
func proxyConfigFromEnvironment() *httpproxy.Config {
	cfg := httpproxy.FromEnvironment()
	for name, value := range map[string]*string{
		"HTTP_PROXY": &cfg.HTTPProxy, "HTTPS_PROXY": &cfg.HTTPSProxy, "NO_PROXY": &cfg.NoProxy,
	} {
		if v := os.Getenv(name); v != "" {
			*value = v
		}
	}
	return cfg
}

func (t *proxyAwareTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	proxy, err := t.proxyFor(req.URL)
	if err == nil && proxy == nil {
		return t.direct.RoundTrip(req)
	}
	if err == nil {
		err = t.checkTarget(req.Context(), req.URL.Hostname())
	}
	if err != nil {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, err
	}
	return t.proxied.RoundTrip(req)
}

// proxiedTargetLookupTimeout は、プロキシへ渡す宛先を検査するための名前解決の上限。
const proxiedTargetLookupTimeout = 2 * time.Second

// numericHostPattern は、最後のラベルが数値のホスト（"2130706433"、"0x7f.1" など）に一致する。
// inet_aton 形式の IPv4 アドレスとして解釈するプロキシがある。
var numericHostPattern = regexp.MustCompile(`(?:^|\.)(?:[0-9]+|0[xX][0-9a-fA-F]*)$`)

// checkTarget は、プロキシへ渡す宛先ホストを検査する。
//
// 名前はゲートウェイ側で解決して検査する。解決できない名前は通す: 外部の名前を引けるのが
// プロキシだけという構成があり、拒否するとその環境ではどこへも届かなくなる。実際の接続先は
// プロキシが解決するので、名前の検査は（DNS が変わる場合も含めて）完全ではない。
// 応答を遅らせて検査を外すこともできるが、拒否しても、検査のときだけ公開アドレスを返す方法が
// 残るので守りは増えない。内部アドレスの最終的な拒否はプロキシ側に委ねる。
func (t *proxyAwareTransport) checkTarget(ctx context.Context, host string) error {
	// net/http は ASCII でないホストを IDNA で変換してから送る（全角の数字は ASCII の
	// 数字になる）。同じ変換をしてから検査する。
	for i := range len(host) {
		if host[i] < 0x80 {
			continue
		}
		ascii, err := idna.Lookup.ToASCII(host)
		if err != nil {
			return fmt.Errorf("invalid host %q: %w", host, err)
		}
		host = ascii
		break
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if addr, err := netip.ParseAddr(host); err == nil {
		return t.policy.check(net.IP(addr.AsSlice()))
	}
	// 空のラベルを含む名前（"169.254.169.254.." など）は DNS では引けず、「解決できない名前」
	// として通ってしまう。余分なドットを取り除いて接続するプロキシに備えて拒否する。
	if strings.Contains("."+host+".", "..") {
		return fmt.Errorf("invalid host %q: empty label", host)
	}
	if numericHostPattern.MatchString(host) {
		return fmt.Errorf("host %q is not a valid IP address", host)
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return t.policy.check(net.IPv6loopback)
	}
	// 外向きの DNS が破棄される環境では、応答を待つ間にリクエストの期限を使い切る。検査の
	// ための解決は短く打ち切り、「解決できない」と同じに扱う。
	lookupCtx, cancel := context.WithTimeout(ctx, proxiedTargetLookupTimeout)
	defer cancel()
	addrs, err := t.lookup(lookupCtx, host)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		slog.InfoContext(
			ctx,
			"proxied target could not be resolved; passing it to the proxy unchecked",
			slog.String("host", util.SanitizeLog(host)),
			slog.Any("error", err),
		)
		return nil
	}
	for _, addr := range addrs {
		if err := t.policy.check(addr.IP); err != nil {
			return err
		}
	}
	return nil
}
