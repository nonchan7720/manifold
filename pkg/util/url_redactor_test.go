package util

import (
	"errors"
	"io"
	"net/url"
	"testing"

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
		{"configured query", "https://q.example.com/mcp?k=SECRETKEY", "https://q.example.com/mcp?REDACTED"},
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

// 正規表現の (?i) は "ſ"（U+017F）と "K"（U+212A）を "s"・"k" と同じとみなすが、strings.ToLower は
// "ſ" を変えない。どちらも IDNA では同じホストになる。
func TestURLRedactor_HostCaseFolding(t *testing.T) {
	r := NewURLRedactor("https://mcp.sentry.dev/SECRETKEY", "https://ſk.example/SECRETSUB?q=1")
	for in, want := range map[string]string{
		"mcp.ſentry.dev":            "mcp.ſentry.dev",
		"mcp.ſentry.dev/SECRETKEY":  "mcp.ſentry.dev/REDACTED",
		"MCP.SENTRY.DEV/SECRETKEY":  "MCP.SENTRY.DEV/REDACTED",
		"SK.example/SECRETSUB?q=1":  "SK.example/REDACTED?REDACTED",
		"s\u212a.example/SECRETSUB": "s\u212a.example/REDACTED",
	} {
		require.Equal(t, want, r.Text(in))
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
