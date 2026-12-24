package util

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestURLRedactor(t *testing.T) {
	r := NewURLRedactor(
		"https://mcp.example.com/s/SECRETKEY/mcp",
		"https://api.example.com/botSECRETKEY/",
		"https://api.example.com/botSECRETKEY/v2/SECRETSUB",
		"https://q.example.com/mcp?k=SECRETKEY",
		"https://plain.example.com/api/v1",
		"https://root.example.com",
		"./openapi/SECRETKEY.yaml",
		"",
		"configmap://ns/longname/key",
		"https://esc.example/k/SECRETSHORT", "https://esc.example.com/k/SECRET=KEY",
	)
	for _, tt := range []struct{ name, in, want string }{
		{"backend url", "https://mcp.example.com/s/SECRETKEY/mcp", "https://mcp.example.com/s/REDACTED/mcp"},
		{
			"operation path is kept", "https://api.example.com/botSECRETKEY/sendMessage?chat=1",
			"https://api.example.com/REDACTED/sendMessage?chat=1",
		},
		{
			"longest configured url wins", "https://api.example.com/botSECRETKEY/v2/SECRETSUB/x",
			"https://api.example.com/REDACTED/v2/REDACTED/x",
		},
		{"configured query", "https://q.example.com/mcp?k=SECRETKEY", "https://q.example.com/mcp?k=REDACTED"},
		{"plain path", "https://plain.example.com/api/v1/users", "https://plain.example.com/api/v1/users"},
		{"another path", "https://api.example.com/botSECRETKEY2/x", "https://api.example.com/botSECRETKEY2/x"},
		{
			"in a message", `Post "https://mcp.example.com/s/SECRETKEY/mcp": EOF (https://mcp.example.com/s/SECRETKEY/mcp)`,
			`Post "https://mcp.example.com/s/REDACTED/mcp": EOF (https://mcp.example.com/s/REDACTED/mcp)`,
		},
		{
			"sensitive query of any url", "https://other.example.com/x?token=abc",
			"https://other.example.com/x?token=REDACTED",
		},
		{"no url", "plain text", "plain text"},
		{
			"well-known url built from the configured path",
			"https://mcp.example.com/.well-known/oauth-protected-resource/s/SECRETKEY/mcp",
			"https://mcp.example.com/.well-known/oauth-protected-resource/s/REDACTED/mcp",
		},
		{
			"sibling path", "https://mcp.example.com/s/SECRETKEY/api/items",
			"https://mcp.example.com/s/REDACTED/api/items",
		},
		{
			"another port and case", "https://MCP.example.com:443/s/SECRETKEY",
			"https://MCP.example.com:443/s/REDACTED",
		},
		{
			"escaped differently", "https://esc.example.com/k/SECRET%3DKEY/x",
			"https://esc.example.com/k/REDACTED/x",
		},
		{
			"host that starts with another configured host", "https://esc.example/k/SECRETSHORT",
			"https://esc.example/k/REDACTED",
		},
		{
			"same segment on another host", "https://other.example.com/s/SECRETKEY",
			"https://other.example.com/s/SECRETKEY",
		},
		{
			"trailing punctuation", "see https://api.example.com/botSECRETKEY.",
			"see https://api.example.com/REDACTED.",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, r.Text(tt.in))
			require.Equal(t, tt.want, r.Text(r.Text(tt.in)), "redacting twice changes nothing")
		})
	}
}

// 設定の URL は、別の URL の中に入ったり、クエリを組み立て直したりした形でも記録される。
func TestURLRedactor_RewrittenURLs(t *testing.T) {
	const backend = "https://b.example:8080/s/SECRETKEY/mcp"
	r := NewURLRedactor(
		backend,
		"https://a.example/bot/SECRETSUB",
		"https://q.example/mcp?k=SECRET%4bEY&z=SECRETSUB",
		"https://flag.example/mcp?SECRET%4bEY",
		"https://[2001:db8::1]:8080/SECRETKEY",
		"http://:8181/v1/SECRETKEY",
		"https://plus.example/SECRET+KEY",
		"https://short.example/mcp?v=1",
		"https://dot.example.:8080/SECRETKEY",
		"https://f2.example/mcp?key=SECRETKEY",
	)
	nest := func(base, inner string) string { return base + "?u=" + url.QueryEscape(inner) }
	hidden := "https://b.example:8080/s/REDACTED/mcp"
	for _, tt := range []struct{ name, in, want string }{
		{"in the query of another host", nest("https://f.example/", backend), nest("https://f.example/", hidden)},
		{"nested twice", nest("https://f.example/", nest("https://g.example/", backend)),
			nest("https://f.example/", nest("https://g.example/", hidden))},
		{"in a relative URL", nest("/authorize", backend), nest("/authorize", hidden)},
		{"in the query of the same host", nest("https://b.example/x", backend), nest("https://b.example/x", hidden)},
		{"in the query of a configured host", nest("https://a.example/x", backend), nest("https://a.example/x", hidden)},
		{"not escaped in a query", "https://b.example/x?u=" + backend, "https://b.example/x?u=" + hidden},
		{"not escaped in a path", "https://a.example/x/" + backend, "https://a.example/x/" + hidden},
		{"escaped in a path", "https://b.example/x/" + url.QueryEscape(backend) + "/y",
			"https://b.example/x/" + url.QueryEscape(hidden) + "/y"},
		{"in a comma-separated list", "https://a.example/x," + backend, "https://a.example/x," + hidden},
		{"IPv6 host", nest("https://f.example/", "https://[2001:db8::1]:8080/SECRETKEY"),
			nest("https://f.example/", "https://[2001:db8::1]:8080/REDACTED")},
		{"IPv6 host nested twice",
			nest("https://f.example/", nest("https://g.example/", "https://[2001:db8::1]:8080/SECRETKEY")),
			nest("https://f.example/", nest("https://g.example/", "https://[2001:db8::1]:8080/REDACTED"))},
		{"broken escape", "f?u=b.example%2FSECRETKEY%2", "f?u=b.exampleREDACTED"},
		{"re-encoded query", "https://q.example/mcp?k=SECRETKEY&z=SECRETSUB",
			"https://q.example/mcp?k=REDACTED&z=REDACTED"},
		{"re-encoded query with other parameters", "https://q.example/mcp?a=1&k=SECRETKEY&m=2&z=SECRETSUB.",
			"https://q.example/mcp?a=1&k=REDACTED&m=2&z=REDACTED."},
		{"path appended to the query", "https://q.example/mcp?k=SECRETKEY&z=SECRETSUB%2Fitems",
			"https://q.example/mcp?k=REDACTED&z=REDACTED"},
		{"query parameter without a value", "https://flag.example/mcp?SECRETKEY=&a=1",
			"https://flag.example/mcp?REDACTED&a=1"},
		{"re-encoded query in another URL", nest("https://f.example/", "https://q.example/mcp?k=SECRETKEY"),
			nest("https://f.example/", "https://q.example/mcp?k=REDACTED")},
		{"other values of the same parameter", "https://q.example/mcp?k=SECRETKEY2", "https://q.example/mcp?k=SECRETKEY2"},
		{"host that ends with a configured host", "https://ab.example/SECRETKEY", "https://ab.example/SECRETKEY"},
		{"subdomain of a configured host", "https://x.b.example/SECRETKEY", "https://x.b.example/SECRETKEY"},
		{"no scheme", "xb.example/SECRETKEY", "xb.example/REDACTED"},
		{"list of backends", "https://b.example/SECRETKEY,https://q.example/mcp?k=SECRETKEY,https://a.example/SECRETSUB",
			"https://b.example/REDACTED,https://q.example/mcp?k=REDACTED"},
		{"secret of the outer host after another host", "https://a.example/x/https://b.example/SECRETKEY/SECRETSUB?u=1",
			"https://a.example/x/https://b.example/REDACTED/REDACTED?u=1"},
		{"printed as a list", "[https://b.example/SECRETKEY]", "[https://b.example/REDACTED]"},
		{"not escaped before another parameter", "https://f.example/?u=https://b.example/SECRETKEY&v=1",
			"https://f.example/?u=https://b.example/REDACTED&v=1"},
		{"escaped slash after the secret", "https://b.example/SECRETKEY%2Fitems", "https://b.example/REDACTED%2Fitems"},
		{"longer segment", "https://b.example/SECRETKEY-2/SECRETKEY_2", "https://b.example/SECRETKEY-2/SECRETKEY_2"},
		{"plus sign in a path-escaped URL", "https://f.example/" + url.PathEscape("https://plus.example/SECRET+KEY"),
			"https://f.example/https:%2F%2Fplus.example%2FREDACTED"},
		{"space in an escaped message", "/x?m=" + url.QueryEscape("https://b.example/SECRETKEY was bad"),
			"/x?m=" + url.QueryEscape("https://b.example/REDACTED") + "%2Bwas%2Bbad"},
		{"later parameters of a URL that is not escaped", "https://a.example/x?u=https://q.example/mcp?a=1&k=SECRETKEY",
			"https://a.example/x?u=https://q.example/mcp?a=1&k=REDACTED"},
		{"short configured query", "https://short.example/mcp?x=1&rev=12&v=1", "https://short.example/mcp?x=1&rev=12&v=REDACTED"},
		{"short configured query in JSON", `{"url":"https://short.example/mcp?x=1\u0026v=1\u0026v=1\u0026rev=1"}`,
			`{"url":"https://short.example/mcp?x=1\u0026REDACTED\u0026REDACTED\u0026rev=1"}`},
		{"text right after a short configured query", "https://short.example/mcp?v=1を取得できません",
			"https://short.example/mcp?REDACTEDを取得できません"},
		{"longer value than a short configured query", `https://short.example/mcp?x=1\u0026v=12`,
			`https://short.example/mcp?x=1\u0026v=12`},
		{"another host in an escaped URL", nest("https://f.example/", nest("https://g.example/", "https://ab.example/SECRETKEY")),
			nest("https://f.example/", nest("https://g.example/", "https://ab.example/SECRETKEY"))},
		{"escaped slashes in JSON", `"https:\/\/b.example\/s\/SECRETKEY\/mcp"`, `"https:\/\/b.example\/s\/REDACTED\/mcp"`},
		{"escaped URL followed by a plain path", "a.example%2Fx%2Chttps%3A%2F%2Fb.example/SECRETKEY/SECRETSUB",
			"a.example%2Fx%2Chttps%3A%2F%2Fb.example/REDACTED/REDACTED"},
		{"parameters separated in another way", `{"url":"https://f2.example/mcp?a=1\u0026key=SECRETKEY"}`,
			`{"url":"https://f2.example/mcp?a=1\u0026REDACTED"}`},
		{"text right after the query", "https://f2.example/mcp?key=SECRETKEYを取得できません",
			"https://f2.example/mcp?REDACTEDを取得できません"},
		{"another host in a path", "https://a.example/x/https://ab.example/SECRETKEY",
			"https://a.example/x/https://ab.example/SECRETKEY"},
		{"absolute host name", "https://b.example.:8080/SECRETKEY", "https://b.example.:8080/REDACTED"},
		{"configured absolute host name", "https://dot.example:8080/SECRETKEY https://dot.example.:8080/SECRETKEY",
			"https://dot.example:8080/REDACTED https://dot.example.:8080/REDACTED"},
		{"no host name", "Post \"http://:8181/v1/SECRETKEY\": EOF", "Post \"http://:8181/v1/REDACTED\": EOF"},
		{"port of another host", "http://other.example:8181/SECRETKEY", "http://other.example:8181/SECRETKEY"},
		{"message without a URL", "http request method=POST", "http request method=POST"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, r.Text(tt.in))
			require.Equal(t, tt.want, r.Text(r.Text(tt.in)), "redacting twice changes nothing")
		})
	}
	require.Equal(
		t,
		"resource="+url.QueryEscape(hidden),
		r.Query("resource="+url.QueryEscape(backend)),
	)
}

// 記録する文字列には、呼び出し元が決める長いもの（User-Agent など）も含まれる。
func TestURLRedactor_LongInput(t *testing.T) {
	backends := []string{"https://a.example/SECRETKEY?k=SECRETSUB", "https://b.example/SECRETKEY"}
	manyHosts := ""
	for i := range 50 {
		backends = append(backends, fmt.Sprintf("https://h%d.example/SECRETKEY", i))
		manyHosts += fmt.Sprintf("h%d.example%%2F", i)
	}
	r := NewURLRedactor(backends...)
	for _, unit := range []string{
		manyHosts,
		"a.example", "a.example/", "a.example?u=", "a.example/?b.example%2F", "%25", "a.example%25",
		"a.example%2F", "https://a.example/x?u=https%3A%2F%2F",
		"a.example/?" + strings.Repeat("%2B", 1<<10), "a.example/" + strings.Repeat("x/", 1<<10),
	} {
		start := time.Now()
		out := r.Text(strings.Repeat(unit, (16<<10)/len(unit)) + "a.example/SECRETKEY")
		require.Less(t, time.Since(start), 10*time.Second, unit)
		require.NotContains(t, out, "SECRETKEY", unit)
	}
}

// 時間は、文章に現れるホストの数にも、設定されたホストの数にも、ほとんどよらない。
func TestURLRedactor_ManyHosts(t *testing.T) {
	const hosts = 50
	var backends []string
	manyHosts := ""
	for i := range hosts {
		host := fmt.Sprintf("%c%c.example", 'a'+i%26, 'a'+i*7%26)
		backends = append(backends, "https://"+host+"/SECRETKEY")
		manyHosts += host + "/x "
	}
	r := NewURLRedactor(backends...)
	fastest := func(r *URLRedactor, text string) time.Duration {
		best := time.Hour
		for range 5 {
			start := time.Now()
			r.Text(text)
			best = min(best, time.Since(start))
		}
		return best
	}
	text := strings.Repeat("aa.example/x ", 20*hosts)
	oneHost := fastest(r, text)
	require.Less(t, fastest(r, strings.Repeat(manyHosts, 20)), 3*oneHost)
	require.Less(t, oneHost, 3*fastest(NewURLRedactor(backends[0]), text))
}

// 正規表現の (?i) は "ſ"（U+017F）と "K"（U+212A）を "s"・"k" と同じとみなすが、strings.ToLower は
// "ſ" を変えない。どちらも IDNA では同じホストになる。
func TestURLRedactor_HostCaseFolding(t *testing.T) {
	r := NewURLRedactor("https://mcp.sentry.dev/SECRETKEY", "https://ſk.example/SECRETSUB?q=1")
	for in, want := range map[string]string{
		"mcp.ſentry.dev":            "mcp.ſentry.dev",
		"mcp.ſentry.dev/SECRETKEY":  "mcp.ſentry.dev/REDACTED",
		"MCP.SENTRY.DEV/SECRETKEY":  "MCP.SENTRY.DEV/REDACTED",
		"SK.example/SECRETSUB?q=1":  "SK.example/REDACTED?q=REDACTED",
		"s\u212a.example/SECRETSUB": "s\u212a.example/REDACTED",
	} {
		require.Equal(t, want, r.Text(in))
	}
}

// net/http は、ASCII でないホスト名を、設定に書かれた大文字小文字のままエスケープして記録する。
func TestURLRedactor_NonASCIIHost(t *testing.T) {
	for _, host := range []string{
		"bücher.example", "BÜCHER.example", "Пример.example", "日本語.example", "ſk.example",
		"b%C3%BCcher.example",
	} {
		t.Run(host, func(t *testing.T) {
			backend := "https://" + host + ":8080/s/SECRETKEY/mcp"
			r := NewURLRedactor(backend)
			u, err := url.Parse(backend)
			require.NoError(t, err)
			for _, in := range []string{
				backend, u.String(), "https://f.example/?u=" + url.QueryEscape(backend),
				"https://f.example/?u=" + url.QueryEscape(u.String()),
				"https://f.example/?u=" + url.QueryEscape("https://g.example/?u="+url.QueryEscape(u.String())),
			} {
				require.Equal(t, strings.ReplaceAll(in, "SECRETKEY", "REDACTED"), r.Text(in))
			}
		})
	}
}

func TestURLRedactor_Nil(t *testing.T) {
	var r *URLRedactor
	require.Equal(t, "https://h/longpath?token=REDACTED", r.URL("https://h/longpath?token=abc"))
	require.NoError(t, r.Error(nil))
}

func TestURLRedactor_Error_KeepsChain(t *testing.T) {
	r := NewURLRedactor("https://mcp.example.com/s/SECRETKEY/mcp")
	err := r.Error(
		&url.Error{Op: "Get", URL: "https://mcp.example.com/s/SECRETKEY/mcp", Err: io.EOF},
	)
	require.NotContains(t, err.Error(), "SECRETKEY")
	require.ErrorIs(t, err, io.EOF)
	plain := errors.New("plain")
	require.Same(t, plain, r.Error(plain))
}
