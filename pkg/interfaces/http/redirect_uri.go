package httphandler

import (
	"net/url"
	"slices"
)

// redirectURIRegistered は、requested が登録済みの redirect_uri のどれかと一致するかを返す。
//
// 完全一致のほか、http の loopback では、ポートだけの違いを許す（RFC 8252 7.3）。ネイティブアプリは
// 待ち受けるポートをログインのたびに OS から割り当ててもらうので、CIMD のように事前に公開した
// redirect_uri とはポートが合わない。ポートが違っても届く先は同じ端末で、認可コードは PKCE で守る。
func redirectURIRegistered(registered []string, requested string) bool {
	if slices.Contains(registered, requested) {
		return true
	}
	want, ok := parseLoopbackURI(requested)
	return ok && slices.ContainsFunc(registered, func(uri string) bool {
		got, ok := parseLoopbackURI(uri)
		return ok && got == want
	})
}

// loopbackURI は、ポートを除いて比べるための loopback の redirect_uri。
type loopbackURI struct {
	host, path, query string
}

// parseLoopbackURI は、rawURI が http の loopback の URI なら、その部品を返す。
func parseLoopbackURI(rawURI string) (loopbackURI, bool) {
	u, err := url.Parse(rawURI)
	if err != nil || u.Scheme != "http" || u.User != nil || u.Fragment != "" ||
		!isLoopbackRedirectHost(u.Hostname()) {
		return loopbackURI{}, false
	}
	return loopbackURI{host: u.Hostname(), path: u.EscapedPath(), query: u.RawQuery}, true
}

// isLoopbackRedirectHost は、http の redirect_uri に使えるホストかを返す。
func isLoopbackRedirectHost(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}
