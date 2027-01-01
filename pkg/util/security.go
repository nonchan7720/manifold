package util

import (
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"strings"
)

// SanitizeLog removes or escapes control characters like CRLF to prevent log injection.
func SanitizeLog(s string) string {
	s = strings.ReplaceAll(s, "\n", "")
	s = strings.ReplaceAll(s, "\r", "")
	return s
}

// redactedValue はログ上でマスクした値の置き換え文字列。
const redactedValue = "REDACTED"

// sensitiveQueryParams はログに残してはいけないクエリパラメータ名（小文字）。
// OAuth の認可コード・state・PKCE・各種トークン・クライアント資格情報と、署名付き URL
// （S3・GCS・CloudFront・Azure Blob）の署名を含む。key は Google の API などの API キー。
var sensitiveQueryParams = map[string]struct{}{
	"code":             {},
	"state":            {},
	"code_challenge":   {},
	"code_verifier":    {},
	"client_secret":    {},
	"client_assertion": {},
	"access_token":     {},
	"refresh_token":    {},
	"id_token":         {},
	"id_token_hint":    {},
	"token":            {},
	"device_code":      {},
	"user_code":        {},
	"password":         {},
	"key":              {},

	"x-amz-signature":      {},
	"x-amz-credential":     {},
	"x-amz-security-token": {},
	"x-goog-signature":     {},
	"x-goog-credential":    {},
	"signature":            {},
	"sig":                  {},
}

// isSensitiveQueryParam は、クエリパラメータ name の値をマスクするかを返す。API キーの表記は
// API ごとに違うので（api_key、apikey、X-Api-Key など）、区切りを無視して末尾で判定する。
func isSensitiveQueryParam(name string) bool {
	name = strings.ToLower(name)
	if _, ok := sensitiveQueryParams[name]; ok {
		return true
	}
	return strings.HasSuffix(strings.NewReplacer("-", "", "_", "").Replace(name), "apikey")
}

// RedactRequestURI は RequestURI のクエリ文字列のうち機密パラメータの値を
// マスクした文字列を返す。パスとその他のパラメータは、保存したファイルの ID（RedactMediaID）を除いて
// そのまま残す（値が絶対 URL なら、その中の機密値もマスクする）。クエリが解析できない場合はクエリ全体を
// マスクする。
func RedactRequestURI(requestURI string) string {
	rawPath, rawQuery, found := strings.Cut(requestURI, "?")
	path := redactMediaPath(rawPath)
	if !found {
		return SanitizeLog(path)
	}
	query, _ := redactQuery(RedactMediaID(rawQuery), 0)
	// パスの末尾の ID は、クエリとつなげないと、署名付き URL のものと分からない。また、パスとクエリの
	// 一方の URL にある ID が、もう一方にも書かれていることがあるので、伏せる前の形でも ID を調べる。
	redacted := path + "?" + query
	sources := []string{requestURI}
	if unescaped, err := url.PathUnescape(rawPath); err == nil {
		sources = append(sources, unescaped)
	}
	return SanitizeLog(RedactRanges(redacted, MediaIDs(redacted, sources...)))
}

// Fingerprint は機密値そのものを記録せずにログ上で相関を取るための識別子を返す。
// SHA-256 の先頭 12 桁（hex）。空文字列には空文字列を返す。
func Fingerprint(s string) string {
	if s == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:12]
}
