package client

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/nonchan7720/manifold/pkg/internal/contexts"
)

type callerTokenRoundTripper struct {
	base http.RoundTripper
	// hosts はトークンを送ってよいホスト（ホスト名 + 実効ポート）。
	hosts map[string]struct{}
}

// NewCallerTokenRoundTripper は呼び出し元の Authorization: Bearer のトークンを
// バックエンドへ転送する（mcpServers.<name>.forwardCallerToken）。
//
// NewOAuth2RoundTripper と違い、トークンが空でも 401 を合成せず、Authorization を
// 付けないまま送って上流に判断させる（このとき headers の Authorization は残る）。
//
// トークンの漏えいを防ぐため、allowedURLs のホスト以外（バックエンドのリダイレクト先
// など）には付けず、Authorization も外して転送する。リダイレクトの各ホップは
// RoundTripper を通るため、ここで固定しないと別ホストへトークンが渡る。
// allowedURLs からホストを 1 つも得られない場合は、安全側に倒して常に付けない。
func NewCallerTokenRoundTripper(base http.RoundTripper, allowedURLs ...string) http.RoundTripper {
	if base == nil {
		base = Transport()
	}
	t := &callerTokenRoundTripper{base: base, hosts: map[string]struct{}{}}
	for _, raw := range allowedURLs {
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" {
			continue
		}
		t.hosts[hostKey(u)] = struct{}{}
	}
	return t
}

func (t *callerTokenRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if _, ok := t.hosts[hostKey(req.URL)]; !ok {
		req = req.Clone(req.Context())
		req.Header.Del("Authorization")
		return t.base.RoundTrip(req)
	}
	token := strings.TrimPrefix(contexts.FromRequestAuthHeader(req.Context()), "Bearer ")
	if token == "" {
		return t.base.RoundTrip(req)
	}
	req = req.Clone(req.Context())
	req.Header.Set("Authorization", "Bearer "+token)
	return t.base.RoundTrip(req)
}
