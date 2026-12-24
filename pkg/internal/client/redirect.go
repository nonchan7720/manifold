package client

import "net/http"

// maxSameHostRedirects は SameHostRedirect がたどるリダイレクトの最大数（net/http の既定と同じ）。
const maxSameHostRedirects = 10

// SameHostRedirect は http.Client の CheckRedirect で、最初の要求と同じホストへの
// リダイレクトだけをたどる。規則は SameCredentialDestination と同じ。
//
// ガードレールや OPA のように、本文そのものが秘匿すべきデータで、応答を信頼して判定に使う
// 相手に使う。307 / 308 では本文も送り直されるので、ヘッダーを外すだけでは足りない。
// たどらないときは 3xx の応答をそのまま返す。エラーにすると、リダイレクト先の URL が
// エラー文に載るため。
func SameHostRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= maxSameHostRedirects ||
		!SameCredentialDestination(via[0].URL.String(), req.URL.String()) {
		return http.ErrUseLastResponse
	}
	return nil
}
