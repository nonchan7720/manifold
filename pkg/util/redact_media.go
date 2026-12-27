package util

import (
	"net/url"
	"regexp"
	"strings"
)

// MediaDownloadPath は、保存したメディアを配信するパス。後ろにファイルの ID が続く。
const MediaDownloadPath = "/media/download"

// mediaID は、MediaDownloadPath に続くファイルの ID に一致する。"/" は、エスケープされたもの（何重でも）と、
// JSON の "\/" も含む。
var mediaID = func() *regexp.Regexp {
	const separator = `(?:\\?/|%(?:25)*2[Ff])+`
	prefix := strings.ReplaceAll(regexp.QuoteMeta(MediaDownloadPath), "/", separator)
	return regexp.MustCompile(`(` + prefix + separator + `)[\w.~%-]+`)
}()

// RedactMediaID は、text に含まれるダウンロード URL のファイルの ID を伏せる。ID を知っていれば、認証なしで
// ファイルを取得できるため。
//
// ログとトレースにだけ使う。ダウンロード URL は、ツールの結果として呼び出し元に渡すもので、応答の中では
// 伏せない。
func RedactMediaID(text string) string {
	return mediaID.ReplaceAllString(text, "${1}"+redactedValue)
}

// redactMediaPath は、リクエストの URL のパス（エスケープされたまま）のファイルの ID を伏せる。
// "/medi%61/download/..." のような表記でも配信されるので、エスケープを解いた形でも確かめる。
func redactMediaPath(escapedPath string) string {
	escapedPath = RedactMediaID(escapedPath)
	unescaped, err := url.PathUnescape(escapedPath)
	if err != nil {
		return escapedPath
	}
	if redacted := RedactMediaID(unescaped); redacted != unescaped {
		return redacted
	}
	return escapedPath
}
