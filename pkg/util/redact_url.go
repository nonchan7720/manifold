package util

import (
	"net/url"
	"regexp"
	"strings"
)

// urlInText は、文章（エラー文など）に含まれる絶対 URL に一致する。
var urlInText = regexp.MustCompile("(?i)\\b[a-z][a-z0-9+.-]*://[^\\s\"'<>`]+")

// RedactQuery は、クエリ文字列（先頭の "?" なし）の機密パラメータの値をマスクする。
func RedactQuery(rawQuery string) string {
	if rawQuery == "" {
		return rawQuery
	}
	return strings.TrimPrefix(RedactRequestURI("?"+rawQuery), "?")
}

// RedactURL は、URL（絶対 URL、またはパスとクエリ）の機密パラメータの値と userinfo を
// マスクする。
func RedactURL(rawURL string) string {
	rawURL = redactUserinfo(rawURL)
	// フラグメントはクエリの一部ではないので、分けてからマスクする。OAuth の implicit flow の
	// ようにフラグメントにトークンが載る場合だけ、クエリと同じ規則で置き換える。
	base, fragment, hasFragment := strings.Cut(rawURL, "#")
	if strings.Contains(base, "?") {
		base = RedactRequestURI(base)
	}
	if !hasFragment {
		return base
	}
	if redacted := RedactQuery(fragment); addsRedaction(fragment, redacted) {
		fragment = redacted
	}
	return base + "#" + fragment
}

// redactUserinfo は、URL の userinfo をまとめてマスクする。ユーザー名だけを残さないのは、
// "https://TOKEN@host" や "https://TOKEN:x-oauth-basic@host" のように、ユーザー名の側が
// トークンの形式があるため。
func redactUserinfo(rawURL string) string {
	scheme, rest, ok := strings.Cut(rawURL, "://")
	if !ok {
		return rawURL
	}
	// 解析できない URL では userinfo の範囲を決められないので、最後の "@" までをマスクする。
	authority := rest
	if _, err := url.Parse(rawURL); err == nil {
		if end := strings.IndexAny(rest, "/?#"); end >= 0 {
			authority = rest[:end]
		}
	}
	at := strings.LastIndex(authority, "@")
	if at <= 0 {
		return rawURL
	}
	return scheme + "://" + redactedValue + rest[at:]
}

// RedactText は、文章に含まれる絶対 URL の秘匿値をマスクする。秘匿値の無い URL は、
// 前後の記号を巻き込んで書き換えないようにそのまま残す。
func RedactText(text string) string {
	if !strings.Contains(text, "://") {
		return text
	}
	return urlInText.ReplaceAllStringFunc(text, func(rawURL string) string {
		if redacted := RedactURL(rawURL); addsRedaction(rawURL, redacted) {
			return redacted
		}
		return rawURL
	})
}

// addsRedaction は、after でマスクした値が before より増えたかを返す。
func addsRedaction(before, after string) bool {
	return strings.Count(after, redactedValue) > strings.Count(before, redactedValue)
}
