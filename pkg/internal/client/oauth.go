package client

import (
	"net/http"
	"strings"

	"github.com/nonchan7720/manifold/pkg/internal/contexts"
)

// oauth2RoundTripper は middleware 層で解決されている OAuth2トークンをそのまま転送する
type oauth2RoundTripper struct {
	base http.RoundTripper
	// allowed が空でなければ、トークンを送るホストをこれに限る。
	allowed hostAllowlist
}

// NewOAuth2RoundTripper は呼び出し元の OAuth2 トークンを Authorization: Bearer で転送する。
//
// allowedURLs を渡すと、そのホスト以外（バックエンドのリダイレクト先など）にはトークンを
// 付けず、Authorization も外して転送する。https で設定したホストへの平文 http のホップにも
// 付けない（規則は NewCallerTokenRoundTripper と共通）。許可ホストへのリクエストでトークンが
// 空なら 401 を合成する。
//
// allowedURLs が 1 つも無い（ホストを得られない場合を含む）ときは、互換のため従来どおり
// 宛先を問わず付ける（A2A の messageHTTPClient は URL を渡さない）。これは
// NewCallerTokenRoundTripper が「許可ホストが無ければ付けない」のとは逆。
func NewOAuth2RoundTripper(base http.RoundTripper, allowedURLs ...string) http.RoundTripper {
	if base == nil {
		base = Transport()
	}
	return &oauth2RoundTripper{
		base:    base,
		allowed: newHostAllowlist(allowedURLs),
	}
}

func (rt *oauth2RoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx := req.Context()
	if !rt.allowed.empty() && !rt.allowed.allows(req.URL) {
		// 対象外のホストにはトークンも、呼び出し元由来の Authorization も送らない。
		req = req.Clone(ctx)
		req.Header.Del("Authorization")
		return rt.base.RoundTrip(req)
	}
	token := contexts.FromRequestAuthHeader(ctx)
	if token == "" {
		return unauthorizedResponse("token is empty"), nil
	}
	bearerToken := strings.TrimPrefix(token, "Bearer ")
	req = req.Clone(ctx)
	req.Header.Set("Authorization", "Bearer "+bearerToken)
	return rt.base.RoundTrip(req)
}
