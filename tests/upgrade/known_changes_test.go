package upgrade

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// knownChange は、直前のリリースから意図して変えた動作。
type knownChange struct {
	// check は、対象の確認の名前（全体に一致する正規表現）。
	check string
	// reason は、変えた理由。docs/upgrading_ja.md に書いた内容の要約。
	reason string
	// expect は、直前のリリースの結果から、新しいコードで期待する結果を作る。
	expect func(baseline string) string
}

// knownChanges は、直前のリリースのタグごとの、意図した変更の一覧。直前のリリースが変わると、
// それより前の分は使われなくなるので、気付いたときに消す。
//
// 確認が落ちたら、まずデグレを疑う。意図した変更だと確かめて docs/upgrading.md と
// docs/upgrading_ja.md に書いたものだけを、ここに足す。
var knownChanges = map[string][]knownChange{
	"v1.32.1": {
		{
			check:  `responses/.*`,
			reason: "Access-Control-Allow-Credentials を付けない",
			expect: replaceAll("Access-Control-Allow-Credentials: true\n", ""),
		},
		{
			check:  `login/.*-metadata`,
			reason: "Access-Control-Allow-Credentials を付けない",
			expect: replaceAll("Access-Control-Allow-Credentials: true\n", ""),
		},
		{
			check:  `responses/(http.*|stdio)/(list-.*|read-resource)`,
			reason: "MCP バックエンドが cacheScope を省略したら private を補う",
			expect: replaceAll(`"cacheScope": "public"`, `"cacheScope": "private"`),
		},
		{
			check:  `responses/agent/list-tools`,
			reason: "A2A エージェントのツールの一覧は、共有キャッシュに残さない",
			expect: replaceAll(`"cacheScope": "public"`, `"cacheScope": "private"`),
		},
		{
			check:  `responses/openapi/image`,
			reason: "画像が二重の base64 になっていたのを直した",
			expect: decodeImageData,
		},
		{
			check:  `login/discovered/upstream-requests`,
			reason: "自動検出では、バックエンドが求めるスコープだけを要求する",
			expect: replaceAll("scope=read+write+admin", "scope=read+write"),
		},
		{
			check:  `login/discovered/.*-metadata`,
			reason: "自動検出では、バックエンドが求めるスコープだけを広告する",
			expect: func(s string) string {
				return regexp.MustCompile(`"write",\s*"admin"`).ReplaceAllString(s, `"write"`)
			},
		},
		{
			check:  `responses/openapi(-bearer)?/get`,
			reason: "OpenAPI のヘッダーのパラメータを、上流へ送る",
			expect: strings.NewReplacer(
				`\"tag\":\"\"`,
				`\"tag\":\"t\"`,
				`"tag": ""`,
				`"tag": "t"`,
			).Replace,
		},
		{
			check:  `responses/unreachable/call`,
			reason: "接続できなかったバックエンドの URL は、パスとクエリを伏せて返す",
			expect: replaceAll("http://127.0.0.1:1/v1/items/1", "http://127.0.0.1:1"),
		},
		{
			check:  `files/.*/getpng`,
			reason: "ファイルをガードレールで検査するので、読めない種類は拒否される",
			expect: blockedForType("image/png"),
		},
		{
			check:  `files/.*/getbinary`,
			reason: "ファイルをガードレールで検査するので、読めない種類は拒否される",
			expect: blockedForType("application/octet-stream"),
		},
		{
			check:  `files/.*/getpdf`,
			reason: "ファイルをガードレールで検査するので、読めない種類は拒否される",
			expect: blockedForType("application/pdf"),
		},
		{
			check:  `stored/.*/(rollback|mixed-new-to-old)/.*/callback-of-started-login`,
			reason: "ログイン中のデータを暗号化したので、直前のリリースは読めない",
			expect: replaceAll("ok", "status 500"),
		},
		{
			check:  `stored/.*/(rollback|mixed-new-to-old)/edge/token`,
			reason: "edge token のキーをハッシュにしたので、直前のリリースは読めない",
			expect: replaceAll("ok", "closed with 4401"),
		},
	},
}

func replaceAll(old, replacement string) func(string) string {
	return func(s string) string { return strings.ReplaceAll(s, old, replacement) }
}

// blockedForType は、manifold-guardrail が検査できない種類のファイルを返したときの応答。
func blockedForType(mimeType string) func(string) string {
	return func(string) string {
		return indentJSON(
			fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"error":{"code":-32603,"message":%q}}`,
				"blocked by guardrail: the guardrail cannot check files of type "+mimeType),
		)
	}
}

func decodeImageData(s string) string {
	return regexp.MustCompile(`"data": "[^"]+"`).ReplaceAllStringFunc(s, func(field string) string {
		data, err := base64.StdEncoding.DecodeString(strings.Split(field, `"`)[3])
		if err != nil {
			return field
		}
		return fmt.Sprintf(
			`"data": %q`,
			strings.NewReplacer("-", "+", "_", "/").Replace(string(data)),
		)
	})
}

// expectSame は、check の結果が直前のリリースと同じか、knownChanges のとおりに変わったことを確かめる。
func expectSame(t *testing.T, check, baseline, current string) {
	t.Helper()
	want := baseline
	var reasons []string
	for _, change := range knownChanges[baselineVersion()] {
		if !regexp.MustCompile("^(" + change.check + ")$").MatchString(check) {
			continue
		}
		if expected := change.expect(want); expected != want {
			want = expected
			reasons = append(reasons, change.reason)
		}
	}
	switch current {
	case want:
		for _, reason := range reasons {
			t.Logf("%s changed on purpose since %s: %s", check, baselineVersion(), reason)
		}
	case baseline:
		t.Errorf("%s: a known change (%s) did not happen; update knownChanges",
			check, strings.Join(reasons, ", "))
	default:
		assert.Equal(t, digest(want), digest(current),
			"%s differs from %s: fix the regression, or document the change in docs/upgrading*.md "+
				"and add it to knownChanges", check, baselineVersion())
	}
}

// digest は、差分を表示できないほど長い結果を、長さとハッシュに置き換える。
func digest(s string) string {
	const maxDiffBytes = 64 << 10
	if len(s) <= maxDiffBytes {
		return s
	}
	return fmt.Sprintf("%s... (%d bytes, sha256 %x)", s[:200], len(s), sha256.Sum256([]byte(s)))
}
