package mcpsrv

import (
	"regexp"
	"strconv"
	"strings"
)

// percentEncoded は、多重を含むパーセントエンコード 1 文字分に一致する（"%2F" も
// "%25252F" も一致する）。
var percentEncoded = regexp.MustCompile(`%(?:25)*[0-9A-Fa-f]{2}`)

// maxPercentDecodePasses は、パーセントエンコードを戻す回数の上限。"%25%32%46" のように
// エンコードの文字自体をエンコードした多重は、1 回に 1 段しか戻らない。
const maxPercentDecodePasses = 4

// canonicalResourceURI は、uri の中の、エンコードしても意味の変わらない文字（RFC 3986 の
// unreserved）とパスの区切りのパーセントエンコードを戻し、"\\" を "/" にそろえた URI を返す。
//
// authz の判定は URI の文字列をポリシーのパターンと照合する。バックエンドがエンコードを戻して
// パスを解決すると、照合した文字列とは別のリソースを返し得るので（"*" は "/" をまたがないが
// "%2F" には一致する）、呼び出し側は元の URI とこの URI の両方を判定する。"\\" も同じで、WHATWG の
// URL パーサー（Node.js など）は file: や https: のパスの "\\" を "/" とみなし、Windows では
// パスの区切りになる。
//
// ok が false の URI は、どう解決されるかが決まらないので、判定の前に拒否する。
//
//   - "." か ".." だけのセグメント（"file:///public/../secrets/x" は "file:///public/**" の
//     許可に一致する）。";" も区切りとして扱う。"..;" の ";" 以降をパスパラメータとして
//     捨てる実装がある。
//   - 制御文字と、前後の空白。URL のパーサーには、これらを取り除いてからパスを解決するものが
//     ある（".<TAB>." が ".." になる）。正しい URI には現れない。
//   - maxPercentDecodePasses 回で戻し切れない多重のエンコード。
func canonicalResourceURI(uri string) (canonical string, ok bool) {
	if strings.TrimSpace(uri) != uri || strings.ContainsFunc(uri, isControl) {
		return "", false
	}
	for pass := 0; ; pass++ {
		decoded := percentEncoded.ReplaceAllStringFunc(uri, decodePercentEncoded)
		if decoded == uri {
			break
		}
		if pass == maxPercentDecodePasses {
			return "", false
		}
		uri = decoded
	}
	for segment := range strings.FieldsFuncSeq(uri, isURISegmentDelimiter) {
		if segment == "." || segment == ".." {
			return "", false
		}
	}
	return strings.ReplaceAll(uri, `\`, "/"), true
}

// decodePercentEncoded は、percentEncoded に一致した encoded を 1 文字に戻す。戻す対象で
// ない文字（"%20" や "%25" など）はそのまま返す。
func decodePercentEncoded(encoded string) string {
	n, err := strconv.ParseUint(encoded[len(encoded)-2:], 16, 8)
	if err != nil {
		return encoded
	}
	c := byte(n)
	switch {
	case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9',
		strings.IndexByte(`-._~/\;`, c) >= 0:
		return string(rune(c))
	}
	return encoded
}

func isControl(r rune) bool { return r < 0x20 || r == 0x7f }

func isURISegmentDelimiter(r rune) bool {
	return r == '/' || r == '\\' || r == '?' || r == '#' || r == ':' || r == ';'
}
