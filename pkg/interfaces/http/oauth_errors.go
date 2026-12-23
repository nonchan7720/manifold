package httphandler

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"

	"github.com/nonchan7720/manifold/pkg/infrastructure/store"
	"golang.org/x/oauth2"
)

// OAuth のエラーコード（RFC 6749 4.1.2.1 と 5.2、RFC 8707）。
const (
	oauthErrInvalidRequest         = "invalid_request"
	oauthErrInvalidClient          = "invalid_client"
	oauthErrInvalidGrant           = "invalid_grant"
	oauthErrInvalidTarget          = "invalid_target"
	oauthErrUnsupportedGrantType   = "unsupported_grant_type"
	oauthErrServerError            = "server_error"
	oauthErrTemporarilyUnavailable = "temporarily_unavailable"
)

// writeTokenError は、トークンエンドポイントの失敗の応答を書き出す（RFC 6749 5.2）。
//
// クライアントはこの JSON の error を見て、ログインし直すか再試行するかを決める。
func writeTokenError(w http.ResponseWriter, status int, code, description string) {
	body := map[string]string{"error": code}
	if description != "" {
		body["error_description"] = description
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// writeGrantLookupError は、認可コードやリフレッシュトークンをストアから引けなかったときの応答を
// 書き出す。無効だと分かったとき（store.ErrNotFound）だけ invalid_grant にする理由は
// writeRefreshError と同じで、ストアの一時的な障害でログインを捨てさせないため。
func writeGrantLookupError(w http.ResponseWriter, err error, description string) {
	if errors.Is(err, store.ErrNotFound) {
		writeTokenError(w, http.StatusBadRequest, oauthErrInvalidGrant, description)
		return
	}
	writeTokenError(w, http.StatusInternalServerError, oauthErrServerError, "")
}

// writeRefreshError は、上流でのリフレッシュの失敗 err をクライアントへ返す。
//
// invalid_grant を受け取ったクライアントは、リフレッシュトークンを捨ててログインし直す。上流の
// 一時的な障害でそうさせないよう、上流が要求を拒否したときだけ invalid_grant にする。
func writeRefreshError(w http.ResponseWriter, err error) {
	if refreshRejected(err) {
		writeTokenError(w, http.StatusBadRequest, oauthErrInvalidGrant, "")
		return
	}
	writeTokenError(w, http.StatusBadGateway, oauthErrServerError, "upstream refresh failed")
}

// upstreamErrorCode は、OAuth のエラーコードの形（unauthorized_client、独自の token_expired など）に
// 一致する。API ゲートウェイが返す {"error": "Not Found"} のような文言には一致しない。
var upstreamErrorCode = regexp.MustCompile(`^[a-z0-9_]+$`)

// refreshRejected は、err が一時的な障害ではなく、上流の認可サーバーによる拒否かを返す。
//
// 独自のコードを返す（GitHub の bad_refresh_token など）、200 でエラーを返す、コードを付けない認可
// サーバーもあるので、invalid_grant だけを拒否とはみなさない。それ以外の 4xx は、上流の手前に
// いるプロキシや WAF も返すので、認可サーバーのコード（upstreamErrorCode）があるときだけ拒否と
// みなす。拒否を障害と取り違えると、クライアントは使えないトークンで再試行を続けてしまう。
//
// invalid_client も拒否に含める。リフレッシュはログイン時に保存したクライアントの資格情報で行うので、
// 資格情報が変わったあとは、ログインし直すまで成功しない。
func refreshRejected(err error) bool {
	retrieveErr, ok := errors.AsType[*oauth2.RetrieveError](err)
	if !ok || retrieveErr.Response == nil {
		return false
	}
	switch retrieveErr.ErrorCode {
	case oauthErrServerError, oauthErrTemporarilyUnavailable:
		return false
	case oauthErrInvalidGrant, oauthErrInvalidClient:
		return true
	}
	switch status := retrieveErr.Response.StatusCode; status {
	case http.StatusOK, http.StatusBadRequest, http.StatusUnauthorized:
		return true
	case http.StatusRequestTimeout, http.StatusTooManyRequests:
		return false
	default:
		return status < http.StatusInternalServerError &&
			upstreamErrorCode.MatchString(retrieveErr.ErrorCode)
	}
}

// authErrorCode は、上流の認可サーバーがコールバックに付けた error を、クライアントへ返す
// エラーコードにする。知らない値は server_error にし、上流の文言（error_description を含む）は
// 渡さない。
func authErrorCode(upstream string) string {
	switch upstream {
	case "access_denied", oauthErrTemporarilyUnavailable, "invalid_scope", oauthErrServerError:
		return upstream
	}
	return oauthErrServerError
}

// authErrorRedirectURL は、認可の失敗 code と state を付けたクライアントのリダイレクト先を返す
// （RFC 6749 4.1.2.1）。
func authErrorRedirectURL(redirectURI, code, state string) (string, error) {
	params := url.Values{"error": {code}}
	if state != "" {
		params.Set("state", state)
	}
	return addRedirectParams(redirectURI, params)
}

// addRedirectParams は redirectURI のクエリを変えずに残し、params を足す（RFC 6749 3.1.2）。
func addRedirectParams(redirectURI string, params url.Values) (string, error) {
	u, err := url.Parse(redirectURI)
	if err != nil {
		return "", errors.New("parse redirect_uri")
	}
	query := params.Encode()
	if u.RawQuery != "" {
		query = u.RawQuery + "&" + query
	}
	u.RawQuery = query
	return u.String(), nil
}
