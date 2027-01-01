package mcpsrv

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/stretchr/testify/require"
)

func TestAuditRedactor_Arguments(t *testing.T) {
	r, err := newAuditRedactor(config.AuditRedactConfig{
		Keys:     []string{"ssn"},
		Patterns: []string{`[\w.+-]+@[\w-]+\.[\w.]+`, `AKIA[0-9A-Z]{16}`},
	})
	require.NoError(t, err)

	got := r.redactArguments(json.RawMessage(`{
		"id": 42,
		"password": "hunter2",
		"githubToken": "ghp_x",
		"client_secret": "s",
		"X-Api-Key": "k",
		"max_tokens": 100,
		"user_ssn": "123-45-6789",
		"note": "mail a@example.com with AKIAABCDEFGHIJKLMNOP",
		"nested": [{"Authorization": "Bearer x", "name": "alice"}],
		"credentials": {"user": "u", "pass": "p"}
	}`))
	raw, err := json.Marshal(got)
	require.NoError(t, err)
	require.JSONEq(t, `{
		"id": 42,
		"password": "[REDACTED]",
		"githubToken": "[REDACTED]",
		"client_secret": "[REDACTED]",
		"X-Api-Key": "[REDACTED]",
		"max_tokens": 100,
		"user_ssn": "[REDACTED]",
		"note": "mail [REDACTED] with [REDACTED]",
		"nested": [{"Authorization": "[REDACTED]", "name": "alice"}],
		"credentials": "[REDACTED]"
	}`, string(raw))
	// 大きな数値の精度を落とさない。
	got = r.redactArguments(json.RawMessage(`{"n": 12345678901234567890}`))
	raw, err = json.Marshal(got)
	require.NoError(t, err)
	require.JSONEq(t, `{"n": 12345678901234567890}`, string(raw))

	// JSON として読めない引数は文字列として伏せる。
	require.Equal(
		t,
		"not json [REDACTED]",
		r.redactArguments(json.RawMessage(`not json a@example.com`)),
	)
}

// 保存したファイルは、ID を知っていれば認証なしで取得できるので、監査ログにも ID を残さない。
func TestAuditRedactor_StoredFileID(t *testing.T) {
	const id = "01931b1e-7c4a-7000-8000-0123456789ab.pdf"
	r, err := newAuditRedactor(config.AuditRedactConfig{})
	require.NoError(t, err)

	got := r.redactArguments(json.RawMessage(`{
		"file": "https://gw.example/media/download/` + id + `",
		"files": [{"url": "https://b.example/files/` + id + `?X-Amz-Algorithm=a&X-Amz-Expires=60"}],
		"order": "https://api.example/orders/` + id + `"
	}`))
	raw, err := json.Marshal(got)
	require.NoError(t, err)
	require.JSONEq(t, `{
		"file": "https://gw.example/media/download/REDACTED",
		"files": [{"url": "https://b.example/files/REDACTED?X-Amz-Algorithm=a&X-Amz-Expires=60"}],
		"order": "https://api.example/orders/`+id+`"
	}`, string(raw))

	require.Equal(
		t,
		"not json /media/download/REDACTED",
		r.redactArguments(json.RawMessage("not json /media/download/"+id)),
	)
}

// JSON のキーに入った URL の ID も伏せる。伏せて同じキーになっても、項目は減らさない。
func TestAuditRedactor_StoredFileID_InKeys(t *testing.T) {
	r, err := newAuditRedactor(config.AuditRedactConfig{})
	require.NoError(t, err)
	const (
		download = "https://gw.example/media/download/01931b1e-7c4a-7000-8000-"
		redacted = "https://gw.example/media/download/REDACTED"
	)
	got, err := json.Marshal(r.redactArguments(json.RawMessage(`{"files":{
		"` + download + `000000000001.png": 1, "` + download + `000000000002.png": 2,
		"` + redacted + ` (2)": 3, "password": "p", "n": 4
	}}`)))
	require.NoError(t, err)
	require.JSONEq(t, `{"files":{
		"`+redacted+`": 1, "`+redacted+` (3)": 2, "`+redacted+` (2)": 3, "password": "[REDACTED]", "n": 4
	}}`, string(got))
}

// 設定したパターンは、ID を伏せる前の値に当てる。先に ID を伏せると、URL 全体に一致するパターンが効かなく
// なり、署名などが残る。
func TestAuditRedactor_StoredFileID_KeepsPatternResults(t *testing.T) {
	const (
		uuid      = "01931b1e-7c4a-7000-8000-0123456789ab"
		presigned = "https://b.example/files/" + uuid + ".pdf?X-Amz-Date=1&X-Amz-Signature=SIG"
		download  = "https://gw.example/media/download/" + uuid + ".pdf"
	)
	for _, tt := range []struct {
		name     string
		patterns []string
		in, want string
	}{
		{
			"whole url", []string{`https://b\.example/files/[0-9a-f-]+\.pdf\?\S+`},
			"see " + presigned + " now", "see [REDACTED] now",
		},
		{"uuid", []string{`[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}\.pdf`}, download, "https://gw.example/media/download/[REDACTED]"},
		{"query", []string{`\?.*`}, presigned, "https://b.example/files/REDACTED[REDACTED]"},
		{"extension and query", []string{`\.pdf.*`}, presigned, "https://b.example/files/REDACTED[REDACTED]"},
		{"host and part of the id", []string{`https://b\.example/files/0193`}, presigned, "[REDACTED]REDACTED?X-Amz-Date=1&X-Amz-Signature=SIG"},
		{"inside the id", []string{`7000`}, download, "https://gw.example/media/download/REDACTED"},
		{"before and after", []string{`example`, `SIG`}, presigned, "https://b.[REDACTED]/files/REDACTED?X-Amz-Date=1&X-Amz-Signature=[REDACTED]"},
		{"consecutive patterns", []string{`01931b1e`, `\[REDACTED\]-7c4a-`}, download, "https://gw.example/media/download/[REDACTED]REDACTED"},
		{"empty match", []string{`x*`}, "ab", "[REDACTED]a[REDACTED]b[REDACTED]"},
		{
			"several", []string{`b\.example`}, download + "," + presigned,
			"https://gw.example/media/download/REDACTED,https://[REDACTED]/files/REDACTED?X-Amz-Date=1&X-Amz-Signature=SIG",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r, err := newAuditRedactor(config.AuditRedactConfig{Patterns: tt.patterns})
			require.NoError(t, err)
			require.Equal(t, tt.want, r.redactString(tt.in))
		})
	}
}

func TestAuditRedactor_InvalidPattern(t *testing.T) {
	_, err := newAuditRedactor(config.AuditRedactConfig{Patterns: []string{"("}})
	require.Error(t, err)
}

// リソースの URI はバックエンドが決めるので、秘匿値がどこに入るか分からない。URI にも、URI を含む
// エラーにも残さない。
func TestAuditMiddleware_RedactsResourceURI(t *testing.T) {
	for _, tc := range []struct{ name, uri, want string }{
		{"unknown query parameter", "https://b.example/r/1?secret=s3cret",
			"https://b.example/r/1?REDACTED"},
		{"credentials of a nested URL", "https://b.example/proxy/https://s3cret@c.example/x",
			"https://b.example/proxy/https:/REDACTED"},
		{"nested URL with backslashes", `https://b.example/proxy/https:\\s3cret@c.example/x`,
			`https://b.example/proxy/https:\REDACTED`},
		{"nested URL with escaped backslashes",
			"https://b.example/proxy/https%3A%5C%5Cs3cret@c.example/x",
			"https://b.example/proxy/https%3A%5CREDACTED"},
		{"no host", "db:user:s3cret@c.example/x", "db:REDACTED@c.example/x"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			logger := newAuditLoggerTo(&buf, config.AuthzHeaders{}, true)
			read := newAuditMiddleware("petstore", "pets", logger)(
				func(context.Context, string, mcp.Request) (mcp.Result, error) {
					return nil, fmt.Errorf("cannot read %q: %s is gone", tc.uri, tc.uri)
				},
			)
			_, err := read(t.Context(), authzMethodResourcesRead,
				&mcp.ReadResourceRequest{Params: &mcp.ReadResourceParams{URI: tc.uri}})
			require.ErrorContains(t, err, tc.uri, "the caller still gets the error as is")
			require.NotContains(t, buf.String(), "s3cret")
			lines := decodeAuditLines(t, &buf)
			require.Len(t, lines, 1)
			require.Equal(t, tc.want, lines[0]["resource"])
			require.Contains(t, lines[0]["error"], "cannot read")
		})
	}
}

// 保存したファイルの URL は、resources/read の URI としても渡される。クエリを伏せたあとでは署名付き URL と
// 分からないので、伏せる前に見分ける。拡張子は秘匿値ではないので、残ってよい。
func TestAuditMiddleware_ResourceURI_OmitsStoredFileID(t *testing.T) {
	const id = "01931b1e-7c4a-7000-8000-0123456789ab.pdf"
	for _, tc := range []struct {
		name, uri string
		patterns  []string
		want      string
	}{
		{"pre-signed URL", "https://b.example/files/" + id + "?X-Amz-Date=1", nil, "https://b.example/files/REDACTED.pdf?REDACTED"},
		{"ID twice in the path", "https://b.example/" + id + "/" + id + "?X-Amz-Date=1", nil, "https://b.example/REDACTED.pdf/REDACTED.pdf?REDACTED"},
		{
			"download URL and pre-signed URL",
			"https://b.example/media/download/x/" + id + "?X-Amz-Date=1", nil,
			"https://b.example/media/download/REDACTED/REDACTED.pdf?REDACTED",
		},
		{"download URL", "https://gw.example/media/download/" + id, nil, "https://gw.example/media/download/REDACTED"},
		{
			"pattern matching the ID", "https://b.example/files/" + id + "?X-Amz-Date=1",
			[]string{`https://b\.example/files/[0-9a-f-]+\.pdf`}, "[REDACTED]?REDACTED",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			logger := newAuditLoggerTo(&buf, config.AuthzHeaders{}, true)
			redactor, err := newAuditRedactor(config.AuditRedactConfig{Patterns: tc.patterns})
			require.NoError(t, err)
			logger.redactor = redactor
			read := newAuditMiddleware("petstore", "pets", logger)(
				func(context.Context, string, mcp.Request) (mcp.Result, error) {
					return nil, fmt.Errorf(
						"cannot read %q: %s is gone",
						tc.uri,
						url.QueryEscape(tc.uri),
					)
				},
			)
			_, err = read(t.Context(), authzMethodResourcesRead,
				&mcp.ReadResourceRequest{Params: &mcp.ReadResourceParams{URI: tc.uri}})
			require.Error(t, err)
			require.NotContains(t, buf.String(), id[:36])
			lines := decodeAuditLines(t, &buf)
			require.Len(t, lines, 1)
			require.Equal(t, tc.want, lines[0]["resource"])
		})
	}
}

// 伏せるものの無い URI は、エラーでもそのまま残す。短い URI を呼び出し元が送っても、エラーは読める。
func TestAuditMiddleware_ShortResourceURI_KeepsErrorReadable(t *testing.T) {
	var buf bytes.Buffer
	read := newAuditMiddleware("petstore", "pets",
		newAuditLoggerTo(&buf, config.AuthzHeaders{}, true))(
		func(context.Context, string, mcp.Request) (mcp.Result, error) {
			return nil, errors.New("resource not found")
		},
	)
	_, err := read(t.Context(), authzMethodResourcesRead,
		&mcp.ReadResourceRequest{Params: &mcp.ReadResourceParams{URI: "e"}})
	require.Error(t, err)
	lines := decodeAuditLines(t, &buf)
	require.Len(t, lines, 1)
	require.Equal(t, "resource not found", lines[0]["error"])
}

// パターンで resource から伏せたものは、エラーにエスケープした形で含まれていても残さない。
func TestAuditMiddleware_ResourceURIPattern_CoversEscapedError(t *testing.T) {
	const uri = "https://b.example/s/k3y/doc"
	for _, escaped := range []string{uri, url.QueryEscape(uri), url.PathEscape(uri)} {
		var buf bytes.Buffer
		logger := newAuditLoggerTo(&buf, config.AuthzHeaders{}, true)
		redactor, err := newAuditRedactor(config.AuditRedactConfig{Patterns: []string{`/s/[^/?]+`}})
		require.NoError(t, err)
		logger.redactor = redactor
		read := newAuditMiddleware("petstore", "pets", logger)(
			func(context.Context, string, mcp.Request) (mcp.Result, error) {
				return nil, errors.New("GET /fetch?u=" + escaped + " 404")
			},
		)
		_, err = read(t.Context(), authzMethodResourcesRead,
			&mcp.ReadResourceRequest{Params: &mcp.ReadResourceParams{URI: uri}})
		require.Error(t, err)
		require.Contains(t, buf.String(), "GET /fetch")
		require.NotContains(t, buf.String(), "k3y")
	}
}

// 監査ログには、伏せた引数とエラーメッセージが書かれる。
func TestAuditMiddleware_Redacts(t *testing.T) {
	var buf bytes.Buffer
	logger := newAuditLoggerTo(&buf, config.AuthzHeaders{}, true)
	redactor, err := newAuditRedactor(config.AuditRedactConfig{
		Patterns: []string{`[\w.+-]+@[\w-]+\.[\w.]+`},
	})
	require.NoError(t, err)
	logger.redactor = redactor
	fail := func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method == authzMethodToolsCall {
				return nil, errors.New("backend rejected a@example.com")
			}
			return next(ctx, method, req)
		}
	}
	srv := newToolTestServer(t, nil, "getpet")
	srv.AddReceivingMiddleware(newAuditMiddleware("petstore", "pets", logger), fail)
	cs := connectTestClient(t, t.Context(), srv)
	_, err = cs.CallTool(t.Context(), &mcp.CallToolParams{
		Name: "getpet", Arguments: map[string]any{"token": "t", "email": "a@example.com"},
	})
	require.Error(t, err)

	lines := decodeAuditLines(t, &buf)
	require.Len(t, lines, 1)
	require.Equal(
		t,
		map[string]any{"token": "[REDACTED]", "email": "[REDACTED]"},
		lines[0]["arguments"],
	)
	require.Equal(t, "backend rejected [REDACTED]", lines[0]["error"])
	require.NotContains(t, buf.String(), "a@example.com")
}
