package util

import (
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// brokenResponseHeader は、上流の応答ヘッダーを読めなかったときに net/http が返す文言。後ろに
// ヘッダーの値（リダイレクト先の URL など）がそのまま続く。値は相対 URL のことも、途中で切れた
// ものもあり、URL としては見つけられない。
var brokenResponseHeader = regexp.MustCompile(
	`(failed to parse Location header|malformed MIME header(?: line)?):? .*`,
)

// redactedError は、文言だけを伏せたエラー。errors.Is / errors.As は元のエラーに届く。
type redactedError struct {
	text string
	err  error
}

func (e *redactedError) Error() string { return e.text }
func (e *redactedError) Unwrap() error { return e.err }

// RedactError は、err の文言にある接続先の URL を、スキームとホストだけにして返す。
//
// net/http のエラーは呼び出した URL を丸ごと含む。運用者が設定した URL のパスやクエリには API
// キーが入ることがあり（"https://host/s/<キー>/mcp"、"?api_key=..." など）、エラーは呼び出し元
// への応答や監査ログに載る。パスのどこが秘匿値かは分からないので、パスごと落とす。
//
// *url.Error の URL は自動で見つける。中のエラーに別の URL（トークンエンドポイントなど）があれば、
// それも接続先なので、同じくスキームとホストだけにする。SDK が文字列にして包み直したエラーからは見つけられないので、
// 接続先が分かっているなら urls に渡す。それ以外の URL は、RedactText と同じ規則で伏せる。
func RedactError(err error, urls ...string) error {
	if err == nil {
		return nil
	}
	text := err.Error()
	urlErr, isURLError := errors.AsType[*url.Error](err)
	if isURLError {
		urls = append([]string{urlErr.URL}, urls...)
	}
	redacted := brokenResponseHeader.ReplaceAllString(text, "$1")
	for _, rawURL := range urls {
		redacted = replaceWithOrigin(redacted, rawURL)
	}
	if isURLError {
		redacted = urlInText.ReplaceAllStringFunc(redacted, func(match string) string {
			rawURL := strings.TrimRight(match, urlTrailingPunctuation)
			return URLOrigin(rawURL) + match[len(rawURL):]
		})
	}
	redacted = RedactText(redacted)
	if redacted == text {
		return err
	}
	return &redactedError{text: redacted, err: err}
}

// replaceWithOrigin は、text にある rawURL を、スキームとホストだけに置き換える。
func replaceWithOrigin(text, rawURL string) string {
	if rawURL == "" {
		return text
	}
	origin, forms := URLOrigin(rawURL), []string{rawURL}
	if u, err := url.Parse(rawURL); err == nil && u.Host != "" {
		// net/http は、解析し直した URL のパスワードを "***" にしてエラーに入れる。
		forms = append(forms, u.String(), strings.Replace(u.Redacted(), ":xxxxx@", ":***@", 1))
	}
	for _, form := range forms {
		// *url.Error は URL を %q で書くので、エスケープされた形も置き換える。
		quoted := strconv.Quote(form)
		text = strings.ReplaceAll(text, quoted, strconv.Quote(origin))
		text = strings.ReplaceAll(text, form, origin)
		// 別の URL の引数やパスに入れた形。
		for _, escape := range []func(string) string{
			url.QueryEscape, url.PathEscape, escapeComponent,
		} {
			text = strings.ReplaceAll(text, escape(form), escape(origin))
		}
	}
	return text
}

// escapeComponent は、空白を "%20" にする QueryEscape（JavaScript の encodeURIComponent など）。
func escapeComponent(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

// URLOrigin は、rawURL のスキームとホストだけを返す。ホストを読み取れなければ、丸ごと伏せる。
func URLOrigin(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return redactedValue
	}
	return u.Scheme + "://" + u.Host
}
