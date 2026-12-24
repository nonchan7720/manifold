package client

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/nonchan7720/manifold/pkg/internal/contexts"
)

// hostAllowlist は呼び出し元のトークンを送ってよいホストの集合。
// callerTokenRoundTripper と oauth2RoundTripper で共有する。
type hostAllowlist struct {
	// hosts はトークンを送ってよいホスト（ホスト名 + 実効ポート）。値は、そのホストへ
	// 平文の http で送ってよいか（運用者が http:// の URL を設定した場合のみ true）。
	hosts map[string]bool
}

// newHostAllowlist は URL 群から許可ホストを作る。ホストを得られない URL は無視する。
// 同じホストに https と http の両方が設定された場合は、http を許す側に寄せる
// （運用者が平文を明示しているため）。
func newHostAllowlist(rawURLs []string) hostAllowlist {
	a := hostAllowlist{hosts: map[string]bool{}}
	for _, raw := range rawURLs {
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" {
			continue
		}
		key := hostKey(u)
		isHTTP := strings.EqualFold(u.Scheme, "http")
		a.hosts[key] = a.hosts[key] || isHTTP
		// http の既定ポートで設定したホストが、同じホストの https へリダイレクトするのは
		// よくある構成で、暗号化される分だけ安全になるので許す。
		if isHTTP && (u.Port() == "" || u.Port() == "80") {
			upgraded := hostKey(&url.URL{Scheme: "https", Host: strings.TrimSuffix(u.Host, ":80")})
			if _, ok := a.hosts[upgraded]; !ok {
				a.hosts[upgraded] = false
			}
		}
	}
	return a
}

// empty は許可ホストが 1 つも無いかを返す。
func (a hostAllowlist) empty() bool { return len(a.hosts) == 0 }

// allows は u へトークンを送ってよいかを返す。許可ホスト以外、および https で設定した
// ホストへの平文 http のホップは false。
func (a hostAllowlist) allows(u *url.URL) bool {
	allowHTTP, ok := a.hosts[hostKey(u)]
	return ok && (allowHTTP || strings.EqualFold(u.Scheme, "https"))
}

// SameCredentialDestination は、from のホストへ送る資格情報を to へも送ってよいかを返す。
// 規則は、資格情報を付ける RoundTripper がリダイレクト先を判定するときと同じ。
func SameCredentialDestination(from, to string) bool {
	u, err := url.Parse(to)
	return err == nil && newHostAllowlist([]string{from}).allows(u)
}

type callerTokenRoundTripper struct {
	base    http.RoundTripper
	allowed hostAllowlist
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
// hostKey はスキームを含まないため、https の URL を設定したホストに対しては、
// 同一ホスト・ポートの http:// へのリダイレクトなど平文のホップにも付けない
// （運用者が選んだ https を後続ホップまで維持する）。運用者が http:// の URL を
// 明示した場合だけ、そのホストへの平文送信を許す。
// allowedURLs からホストを 1 つも得られない場合は、安全側に倒して常に付けない。
func NewCallerTokenRoundTripper(base http.RoundTripper, allowedURLs ...string) http.RoundTripper {
	if base == nil {
		base = Transport()
	}
	return &callerTokenRoundTripper{base: base, allowed: newHostAllowlist(allowedURLs)}
}

func (t *callerTokenRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if !t.allowed.allows(req.URL) {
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
