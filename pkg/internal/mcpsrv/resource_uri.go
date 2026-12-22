package mcpsrv

import "strings"

// percentDecoder は、パスの区切りと "." に関わる文字のパーセントエンコードだけを戻す。
var percentDecoder = strings.NewReplacer(
	"%25", "%",
	"%2e", ".", "%2E", ".",
	"%2f", "/", "%2F", "/",
	"%5c", `\`, "%5C", `\`,
)

// hasDotSegment は、uri に "." か ".." だけのセグメントがあるかを返す（パーセントエンコード
// されたもの、二重にエンコードされたものを含む）。
//
// authz の判定は URI の文字列をポリシーのパターンと照合する。"file:///public/**" の許可に
// "file:///public/../secrets/x" が一致し、パスを解決するバックエンドが許可の外のリソースを
// 返し得るので、こうした URI は判定の前に拒否する。正規化して判定しないのは、バックエンドの
// 解釈と一致する保証がないため。
func hasDotSegment(uri string) bool {
	for {
		decoded := percentDecoder.Replace(uri)
		if decoded == uri {
			break
		}
		uri = decoded
	}
	for segment := range strings.FieldsFuncSeq(uri, isURISegmentDelimiter) {
		if segment == "." || segment == ".." {
			return true
		}
	}
	return false
}

func isURISegmentDelimiter(r rune) bool {
	return r == '/' || r == '\\' || r == '?' || r == '#' || r == ':'
}
