package client

import "net/http"

// maxSameHostRedirects は SameHostRedirect がたどるリダイレクトの最大数（net/http の既定と同じ）。
const maxSameHostRedirects = 10

// SameHostRedirect は http.Client の CheckRedirect で、最初の要求と同じホストへの
// リダイレクトだけをたどる。規則は SameCredentialDestination と同じ。
//
// ガードレールや OPA のように、本文そのものが秘匿すべきデータで、応答を信頼して判定に使う
// 相手に使う。307 / 308 では本文も送り直されるので、ヘッダーを外すだけでは足りない。
// 301 / 302 / 303 で POST が本文の無い GET に変わる場合もたどらない。本文を見ていない応答を
// 判定に使ってしまうため。
//
// たどらないときは 3xx の応答をそのまま返す。エラーにすると、リダイレクト先の URL が
// エラー文に載るため。
func SameHostRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= maxSameHostRedirects || req.Method != via[0].Method ||
		!SameCredentialDestination(via[0].URL.String(), req.URL.String()) {
		return http.ErrUseLastResponse
	}
	return nil
}

// WithSameHostRedirect は、SameHostRedirect を設定した c の複製を返す。
func WithSameHostRedirect(c *http.Client) *http.Client {
	copied := *c
	copied.CheckRedirect = SameHostRedirect
	return &copied
}
