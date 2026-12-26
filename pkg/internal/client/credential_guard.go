package client

import (
	"maps"
	"net/http"
)

type credentialGuardRoundTripper struct {
	base    http.RoundTripper
	allowed hostAllowlist
	headers []string
	// onlyContentHeaders は、headers に加えて、contentHeaders にないヘッダーもすべて取り除く。
	onlyContentHeaders bool
}

// contentHeaders は、本文と応答の形式を伝えるヘッダー。値はゲートウェイと net/http が決め、資格情報を
// 運ばないので、どのホストにも送ってよい。
//
// User-Agent や Accept-Language などは入れない。spec の in: header のパラメータにできるので、値は
// ツールの引数のことがある。
var contentHeaders = map[string]bool{
	"Accept":          true,
	"Accept-Encoding": true,
	"Content-Length":  true,
	"Content-Type":    true,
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
	guard := newCredentialGuard(base, allowedURLs, headerNames)
	if guard == nil {
		return base
	}
	return guard
}

// NewRequestHeaderGuardRoundTripper は NewCredentialGuardRoundTripper と同じだが、allowedURLs の
// ホスト以外へ向かうリクエストには contentHeaders だけを残す。
//
// OpenAPI のツールは、spec の in: header / in: cookie のパラメータ（X-Api-Key など）をリクエストに
// 付ける。名前は spec が決め、どれが資格情報かは分からないので、残すほうを列挙する。
func NewRequestHeaderGuardRoundTripper(
	base http.RoundTripper, allowedURLs []string, headerNames ...string,
) http.RoundTripper {
	guard := newCredentialGuard(base, allowedURLs, headerNames)
	if guard == nil {
		return base
	}
	guard.onlyContentHeaders = true
	return guard
}

// newCredentialGuard は、allowedURLs からホストを 1 つも得られなければ nil を返す。
func newCredentialGuard(
	base http.RoundTripper, allowedURLs, headerNames []string,
) *credentialGuardRoundTripper {
	allowed := newHostAllowlist(allowedURLs)
	if allowed.empty() {
		return nil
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
	if t.onlyContentHeaders {
		maps.DeleteFunc(req.Header, func(name string, _ []string) bool {
			return !contentHeaders[http.CanonicalHeaderKey(name)]
		})
	}
	return t.base.RoundTrip(req)
}
