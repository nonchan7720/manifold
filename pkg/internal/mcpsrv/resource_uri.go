package mcpsrv

import "strings"

// percentDecoder は、パスの区切りと "." に関わる文字のパーセントエンコードだけを戻す。
var percentDecoder = strings.NewReplacer(
	"%25", "%",
	"%2e", ".", "%2E", ".",
	"%2f", "/", "%2F", "/",
	"%5c", `\`, "%5C", `\`,
	"%3b", ";", "%3B", ";",
)

// maxPercentDecodePasses は、多重のパーセントエンコードを戻す回数の上限。"%252525..." は
// 1 回に 1 段しか戻らないので、上限が無いと長い URI の計算量が長さの 2 乗になる。
const maxPercentDecodePasses = 4

// isAmbiguousResourceURI は、uri の文字列での照合と、uri を解決した結果が食い違い得るかを返す。
//
// authz の判定は URI の文字列をポリシーのパターンと照合する。"file:///public/**" の許可に
// "file:///public/../secrets/x" が一致し、パスを解決するバックエンドが許可の外のリソースを
// 返し得るので、こうした URI は判定の前に拒否する。正規化して判定しないのは、バックエンドの
// 解釈と一致する保証がないため。次のものを対象にする。
//
//   - "." か ".." だけのセグメント（パーセントエンコードされたもの、多重にエンコードされたものを含む）。
//     ";" も区切りとして扱う。"..;" の ";" 以降をパスパラメータとして捨てる実装がある。
//   - 制御文字と、前後の空白。URL のパーサーには、これらを取り除いてからパスを解決するものが
//     ある（".<TAB>." が ".." になる）。正しい URI には現れない。
//   - maxPercentDecodePasses 回で戻し切れない多重のエンコード。
func isAmbiguousResourceURI(uri string) bool {
	if strings.TrimSpace(uri) != uri || strings.ContainsFunc(uri, isControl) {
		return true
	}
	for pass := 0; ; pass++ {
		decoded := percentDecoder.Replace(uri)
		if decoded == uri {
			break
		}
		if pass == maxPercentDecodePasses {
			return true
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

func isControl(r rune) bool { return r < 0x20 || r == 0x7f }

func isURISegmentDelimiter(r rune) bool {
	return r == '/' || r == '\\' || r == '?' || r == '#' || r == ':' || r == ';'
}
