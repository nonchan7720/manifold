package util

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// MediaDownloadPath は、保存したメディアを配信するパス。後ろにファイルの ID が続く。
const MediaDownloadPath = "/media/download"

// urlSeparator は、URL の "/" に一致する。エスケープされたもの（何重でも）と、JSON の "\/" も含む。
const urlSeparator = `(?:\\?/|%(?:25)*2[Ff])+`

// mediaID は、MediaDownloadPath に続くファイルの ID に一致する。
var mediaID = func() *regexp.Regexp {
	prefix := strings.ReplaceAll(regexp.QuoteMeta(MediaDownloadPath), "/", urlSeparator)
	return regexp.MustCompile(prefix + urlSeparator + `([\w.~%-]+)`)
}()

// presignedMediaID は、S3 の署名付き URL の末尾にあるファイルの ID（UUID と拡張子）に一致する。
// バケットとキーのプレフィックスは設定によって変わるので、直後に署名の引数（"X-Amz-..."）が続くことで見分ける。
// SDK は引数を名前の順に並べるので、署名の引数が先頭になる。
var presignedMediaID = regexp.MustCompile(
	urlSeparator + `([0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}[\w.-]*)` +
		`(?:\?|%(?:25)*3[Ff])X-Amz-`,
)

// TextRange は、文字列の Start から End の手前までの範囲（バイト）。
type TextRange struct{ Start, End int }

// MediaIDs は、text に含まれるファイルの ID の範囲を、重ならない形で、位置の順に返す。対象は、ダウンロード
// URL と、storage.hostURL が未設定のときに返す S3 の署名付き URL。
func MediaIDs(text string) []TextRange {
	var ids []TextRange
	for _, re := range []*regexp.Regexp{mediaID, presignedMediaID} {
		for _, match := range re.FindAllStringSubmatchIndex(text, -1) {
			ids = append(ids, TextRange{Start: match[2], End: match[3]})
		}
	}
	slices.SortFunc(ids, func(a, b TextRange) int { return a.Start - b.Start })
	merged := ids[:0]
	for _, id := range ids {
		if last := len(merged) - 1; last >= 0 && id.Start < merged[last].End {
			merged[last].End = max(merged[last].End, id.End)
			continue
		}
		merged = append(merged, id)
	}
	return merged
}

// RedactRanges は、text のうち ranges（重ならず、位置の順）を伏せる。空の範囲は無視する。
func RedactRanges(text string, ranges []TextRange) string {
	if len(ranges) == 0 {
		return text
	}
	var out strings.Builder
	written := 0
	for _, r := range ranges {
		if r.Start >= r.End {
			continue
		}
		out.WriteString(text[written:r.Start])
		out.WriteString(redactedValue)
		written = r.End
	}
	out.WriteString(text[written:])
	return out.String()
}

// RedactMediaID は、text に含まれるファイルの ID（MediaIDs）を伏せる。ID を知っていれば、認証なしで
// MediaDownloadPath からファイルを取得できるため。
//
// ログとトレースにだけ使う。どちらの URL も、ツールの結果として呼び出し元に渡すもので、応答の中では
// 伏せない。
func RedactMediaID(text string) string {
	return RedactRanges(text, MediaIDs(text))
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
