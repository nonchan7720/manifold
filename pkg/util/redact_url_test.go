package util

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRedactURL(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			"no secrets",
			"https://api.example.com/pets?limit=10",
			"https://api.example.com/pets?limit=10",
		},
		{"query", "https://api.example.com/x?token=S", "https://api.example.com/x?token=REDACTED"},
		{
			"fragment is not a query",
			"https://a.example.com/?limit=10#details",
			"https://a.example.com/?limit=10#details",
		},
		{
			"token in fragment",
			"https://a.example.com/cb#access_token=S",
			"https://a.example.com/cb#access_token=REDACTED",
		},
		{"password", "postgres://user:hunter2@db/x/schema", "postgres://REDACTED@db/x/schema"},
		{"password only", "redis://:S@cache:6379/0", "redis://REDACTED@cache:6379/0"},
		{
			"token as username",
			"https://ghp_S@git.example.com/spec.yaml",
			"https://REDACTED@git.example.com/spec.yaml",
		},
		{
			"token as username with a dummy password",
			"https://S:x-oauth-basic@git.example.com/a",
			"https://REDACTED@git.example.com/a",
		},
		{
			"at sign outside the authority",
			"https://example.com/@scope/pkg?q=a@b",
			"https://example.com/@scope/pkg?q=a%40b",
		},
		{"unparsable", "https://user:p%zz/x@example.com/", "https://REDACTED@example.com/"},
		{
			"userinfo and an at sign in the query",
			"https://user:pass@as.example/token?login_hint=a@b.example&code=S",
			"https://REDACTED",
		},
		{
			"unparsable with an at sign in the query",
			"https://h/%zz?email=a@b.example&code=S",
			"https://REDACTED",
		},
		{"unescaped slash in password", "https://user:12/34@host/x", "https://REDACTED@host/x"},
		{
			"unescaped at sign and slash in password",
			"https://user:p@ss/word@host/x",
			"https://REDACTED@host/x",
		},
		{
			"port with an at sign in the query",
			"http://svc:8080/x?email=a@b",
			"http://svc:8080/x?email=a%40b",
		},
		{"IPv6 host", "http://[::1]:8080/@scope", "http://[::1]:8080/@scope"},
		{
			"URL nested in a query value",
			"https://h/x?next=https://u:S@h2/&a=1",
			"https://h/x?a=1&next=https%3A%2F%2FREDACTED%40h2%2F",
		},
		{
			"secret query of a nested URL",
			"https://h/x?next=https%3A%2F%2Fh2%2F%3Ftoken%3DS",
			"https://h/x?next=https%3A%2F%2Fh2%2F%3Ftoken%3DREDACTED",
		},
		{
			"secret containing the marker",
			"https://h/x?token=aREDACTEDb",
			"https://h/x?token=REDACTED",
		},
		{"opaque URI", "urn:doc:1?token=S", "urn:doc:1?token=REDACTED"},
		{"no scheme", "memo:today", "memo:today"},
		{"path and query", "/cb?code=S", "/cb?code=REDACTED"},
		{"unparsable query", "/x?a=%zz", "/x?REDACTED"},
		{
			"secret query with fragment",
			"https://api.example.com/pets?api_key=S#details",
			"https://api.example.com/pets?api_key=REDACTED#details",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, RedactURL(tt.in))
		})
	}
}

func TestRedactQuery(t *testing.T) {
	require.Empty(t, RedactQuery(""))
	require.Equal(t, "limit=10", RedactQuery("limit=10"))
	require.Equal(t, "code=REDACTED&server=a", RedactQuery("server=a&code=xyz"))
	require.Equal(t, "REDACTED", RedactQuery("a=%zz"))
}

func TestRedactText(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"no URL", "code=abc is not a URL", "code=abc is not a URL"},
		{
			"url.Error",
			`Post "https://mcp.example.com/mcp?api_key=SECRET": dial tcp: refused`,
			`Post "https://mcp.example.com/mcp?api_key=REDACTED": dial tcp: refused`,
		},
		{
			"apostrophe before the secret",
			"timeout: https://h/f?rscd=filename%3D'a.pdf'&token=SECRET: EOF",
			"timeout: https://h/f?rscd=filename%3D%27a.pdf%27&token=REDACTED: EOF",
		},
		{
			"single-quoted URL",
			"open 'https://h/x?token=SECRET', retrying",
			"open 'https://h/x?token=REDACTED', retrying",
		},
		{
			"secret containing the marker",
			"failed: https://h/x?token=aREDACTEDb",
			"failed: https://h/x?token=REDACTED",
		},
		{
			"token as username",
			`Get "https://ghp_TOKEN@git.example.com/spec.yaml": dial tcp: refused`,
			`Get "https://REDACTED@git.example.com/spec.yaml": dial tcp: refused`,
		},
		{
			"presigned URL",
			`Get "https://b.s3.amazonaws.com/k?X-Amz-Signature=SECRET": dial tcp: refused`,
			`Get "https://b.s3.amazonaws.com/k?X-Amz-Signature=REDACTED": dial tcp: refused`,
		},
		{
			"URL without secrets keeps surrounding punctuation",
			"fetch failed (https://api.example.com/pets?limit=10), retrying",
			"fetch failed (https://api.example.com/pets?limit=10), retrying",
		},
		{
			"multiple URLs",
			"https://a.example.com/?token=S1 then redis://:S2@cache:6379/0",
			"https://a.example.com/?token=REDACTED then redis://REDACTED@cache:6379/0",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, RedactText(tt.in))
		})
	}
}

// 深く入れ子になった URL は途中で打ち切り、残りを丸ごとマスクする。
func TestRedactURL_DeeplyNested_MasksRemainder(t *testing.T) {
	got := RedactURL(strings.Repeat("https://h/?a=", 1<<17) + "https://u:SECRET@h/")
	require.NotContains(t, got, "SECRET")
	require.Less(t, len(got), 1024)
}

func TestRedactQuery_APIKeySpellings(t *testing.T) {
	for _, name := range []string{"key", "Key", "api_key", "apikey", "api-key", "X-Api-Key", "apiKey"} {
		require.Equal(t, name+"=REDACTED", RedactQuery(name+"=SECRET"))
	}
	for _, name := range []string{"keyword", "sort_key", "monkey"} {
		require.Equal(t, name+"=v", RedactQuery(name+"=v"))
	}
}

func TestRedactURL_QueryInFragment(t *testing.T) {
	require.Equal(t, "https://app.example/#/cb?code=REDACTED",
		RedactURL("https://app.example/#/cb?code=SECRET"))
	require.Equal(
		t,
		"https://app.example/#/docs?tab=1",
		RedactURL("https://app.example/#/docs?tab=1"),
	)
}
