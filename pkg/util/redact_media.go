package util

import (
	"iter"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// MediaDownloadPath は、保存したメディアを配信するパス。後ろにファイルの ID が続く。
const MediaDownloadPath = "/media/download"

// urlSeparator は、URL の "/" に一致する。エスケープされたもの（何重でも）と、JSON の "\/" も含む。
const urlSeparator = `(?:\\*/|%(?:25)*2[Ff])+`

// presignedParamPrefix は、S3 の署名付き URL の、署名の引数の名前の先頭。
const presignedParamPrefix = "X-Amz-"

// mediaUUID は、保存するファイルに付ける UUID に一致する。
const mediaUUID = `[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}`

const mediaUUIDLen = 36

var mediaUUIDPattern = regexp.MustCompile(mediaUUID)

// mediaDownloadPattern は、MediaDownloadPath に一致する。
var mediaDownloadPattern = strings.ReplaceAll(
	regexp.QuoteMeta(MediaDownloadPath),
	"/",
	urlSeparator,
)

// mediaID は、MediaDownloadPath に続くファイルの ID に一致する。MediaDownloadPath が続けて現れても、
// 最後のものに続く部分を ID とする。エスケープされた URL では、後ろの引数まで一致することがある。
var mediaID = regexp.MustCompile(`(?:` + mediaDownloadPattern + `)+` + urlSeparator + `([\w.~%-]+)`)

// mediaDownloadUUID は、MediaDownloadPath に続くファイルの ID の、UUID に一致する。
var mediaDownloadUUID = regexp.MustCompile(
	mediaDownloadPattern + urlSeparator + `(` + mediaUUID + `)`,
)

// presignedMediaID は、S3 の署名付き URL の末尾にあるファイルの ID（UUID と拡張子）に一致する。
// バケットとキーのプレフィックスは設定によって変わるので、直後に署名の引数（"X-Amz-..."）が続くことで見分ける。
// SDK は引数を名前の順に並べるので、署名の引数が先頭になる。
var presignedMediaID = regexp.MustCompile(
	urlSeparator + `(` + mediaUUID + `[\w.-]*)(?:\?|%(?:25)*3[Ff])` + presignedParamPrefix,
)

// TextRange は、文字列の Start から End の手前までの範囲（バイト）。
type TextRange struct{ Start, End int }

// MediaIDs は、text に含まれるファイルの ID の範囲を、重ならない形で、位置の順に返す。対象は、ダウンロード
// URL と、storage.hostURL が未設定のときに返す S3 の署名付き URL。それらの ID と同じ UUID が、text の
// ほかの部分にあれば、それも含める。
//
// クエリを消すなどして、text だけでは署名付き URL と分からないときは、元の文字列を sources に渡す。
func MediaIDs(text string, sources ...string) []TextRange {
	ids := mediaURLIDs(text)
	if len(ids) == 0 && len(sources) == 0 {
		return nil
	}
	known := map[string]bool{}
	for _, source := range append([]string{text}, sources...) {
		for _, re := range []*regexp.Regexp{mediaDownloadUUID, presignedMediaID} {
			for _, match := range re.FindAllStringSubmatchIndex(source, -1) {
				known[source[match[2]:match[2]+mediaUUIDLen]] = true
			}
		}
	}
	if len(known) > 0 {
		for uuid, start := range mediaUUIDs(text) {
			if known[uuid] {
				ids = append(ids, TextRange{Start: start, End: start + len(uuid)})
			}
		}
	}
	return mergeRanges(ids)
}

// mediaUUIDs は、text に含まれる UUID と、その位置を順に返す。前の UUID と重なるものも返す。
func mediaUUIDs(text string) iter.Seq2[string, int] {
	return func(yield func(string, int) bool) {
		for from := 0; ; {
			match := mediaUUIDPattern.FindStringIndex(text[from:])
			if match == nil || !yield(text[from+match[0]:from+match[1]], from+match[0]) {
				return
			}
			from += match[0] + 1
		}
	}
}

// mediaURLIDs は、text に含まれるダウンロード URL と署名付き URL の、ID の範囲を返す。
func mediaURLIDs(text string) []TextRange {
	var ids []TextRange
	for _, re := range []*regexp.Regexp{mediaID, presignedMediaID} {
		for _, match := range re.FindAllStringSubmatchIndex(text, -1) {
			ids = append(ids, TextRange{Start: match[2], End: match[3]})
		}
	}
	return ids
}

// mergeRanges は、ids を位置の順に並べ、重なるものをまとめる。
func mergeRanges(ids []TextRange) []TextRange {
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
