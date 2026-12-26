package client

import (
	"net/http"
)

type credentialGuardRoundTripper struct {
	base    http.RoundTripper
	allowed hostAllowlist
	headers []string
}

// NewCredentialGuardRoundTripper は、allowedURLs のホスト以外へ向かうリクエストから
// 資格情報のヘッダー（Authorization と headerNames）と Referer を取り除く。
//
// http.Client はリダイレクトの各ホップを RoundTripper に通す。認証用の RoundTripper
// （authValue、tokenExchange、headers）はホップごとにヘッダーを付け直し、net/http 自身も
// リクエストに付けた独自ヘッダー（X-API-Key など）をリダイレクト先へ引き継ぐ。そのため
// 送信先を固定しないと、上流が別ホストへリダイレクトしたとき、運用者の固定の API キーが
// そのホストへ渡る。Referer は net/http がリダイレクト元の URL から付けるので、URL のパスや
// クエリに置いた鍵が渡る。
//
// この RoundTripper は、ヘッダーを付ける RoundTripper よりも内側（実際のトランスポートの
// 直前）に置く。外側に置くと、内側が付け直したヘッダーを取り除けない。
//
// 規則は NewCallerTokenRoundTripper と共通で、https で設定したホストへの平文 http の
// ホップにも送らない。allowedURLs からホストを 1 つも得られない場合は送信先を判定できない
// ので、何も取り除かない（base をそのまま返す）。
func NewCredentialGuardRoundTripper(
	base http.RoundTripper, allowedURLs []string, headerNames ...string,
) http.RoundTripper {
	if base == nil {
		base = Transport()
	}
	allowed := newHostAllowlist(allowedURLs)
	if allowed.empty() {
		return base
	}
	headers := make([]string, 0, len(headerNames)+2)
	headers = append(headers, "Authorization", "Referer")
	for _, name := range headerNames {
		if name != "" {
			headers = append(headers, name)
		}
	}
	return &credentialGuardRoundTripper{base: base, allowed: allowed, headers: headers}
}

func (t *credentialGuardRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.allowed.allows(req.URL) {
		return t.base.RoundTrip(req)
	}
	req = req.Clone(req.Context())
	for _, name := range t.headers {
		req.Header.Del(name)
	}
	return t.base.RoundTrip(req)
}
