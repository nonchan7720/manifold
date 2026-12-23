package util

import (
	"errors"
	"net/url"
	"strconv"
	"strings"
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
// *url.Error の URL は自動で見つける。SDK が文字列にして包み直したエラーからは見つけられないので、
// 接続先が分かっているなら urls に渡す。それ以外の URL は、RedactText と同じ規則で伏せる。
func RedactError(err error, urls ...string) error {
	if err == nil {
		return nil
	}
	text := err.Error()
	if urlErr, ok := errors.AsType[*url.Error](err); ok {
		urls = append([]string{urlErr.URL}, urls...)
	}
	redacted := text
	for _, rawURL := range urls {
		redacted = replaceWithOrigin(redacted, rawURL)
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
	origin, forms := redactedValue, []string{rawURL}
	if u, err := url.Parse(rawURL); err == nil && u.Host != "" {
		origin = u.Scheme + "://" + u.Host
		// net/http は、解析し直した URL のパスワードを "***" にしてエラーに入れる。
		forms = append(forms, u.String(), strings.Replace(u.Redacted(), ":xxxxx@", ":***@", 1))
	}
	for _, form := range forms {
		// *url.Error は URL を %q で書くので、エスケープされた形も置き換える。
		quoted := strconv.Quote(form)
		text = strings.ReplaceAll(text, quoted, strconv.Quote(origin))
		text = strings.ReplaceAll(text, form, origin)
	}
	return text
}
