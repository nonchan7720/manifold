package mcpsrv

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonchan7720/manifold/pkg/services/authz"
	"github.com/stretchr/testify/require"
)

// newResourceServer は、リソースを 2 つとテンプレートを 1 つ持つサーバーを返す。
// MCP バックエンドのリソース転送（newBackendResourcesMiddleware）の代わり。
func newResourceServer(t *testing.T) *mcp.Server {
	t.Helper()
	srv := mcp.NewServer(&mcp.Implementation{Name: "billing-svc", Version: "0.0.1"}, nil)
	read := func(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{
			{URI: req.Params.URI, Text: "TOP SECRET"},
		}}, nil
	}
	srv.AddResource(&mcp.Resource{URI: "file:///secrets/payroll.csv", Name: "payroll"}, read)
	srv.AddResource(&mcp.Resource{URI: "ui://billing/invoice.html", Name: "invoice-ui"}, read)
	srv.AddResourceTemplate(
		&mcp.ResourceTemplate{URITemplate: "file:///invoices/{id}", Name: "invoice"}, read,
	)
	return srv
}

func authzIdentityHeaders() http.Header {
	return http.Header{"X-User-Id": {"user-042"}, "X-User-Groups": {"team-finance"}}
}

// resources/read は URI に "resource:" を付けた名前で判定する。拒否されたら読めない。
func TestAuthzMiddleware_ResourcesRead_Denied(t *testing.T) {
	d := &fakeDecider{allowResult: false}
	session := newAuthzTestServer(t, newResourceServer(t), d, authzIdentityHeaders())

	_, err := session.ReadResource(
		t.Context(), &mcp.ReadResourceParams{URI: "file:///secrets/payroll.csv"},
	)
	require.ErrorContains(t, err, "tool not allowed by policy")

	require.Equal(t, 1, d.allowCallCount())
	require.Equal(t, authz.ToolRef{
		Server:  "billing-svc",
		Service: "billing",
		Name:    "resource:file:///secrets/payroll.csv",
	}, d.allowCalls[0].t)
}

func TestAuthzMiddleware_ResourcesRead_Allowed(t *testing.T) {
	d := &fakeDecider{allowResult: true}
	session := newAuthzTestServer(t, newResourceServer(t), d, authzIdentityHeaders())

	res, err := session.ReadResource(
		t.Context(), &mcp.ReadResourceParams{URI: "ui://billing/invoice.html"},
	)
	require.NoError(t, err)
	require.Len(t, res.Contents, 1)
	require.Equal(t, "TOP SECRET", res.Contents[0].Text)
	require.Equal(t, "private", res.CacheScope, "the result depends on the user")
}

// 識別ヘッダーの無い要求は、Decider に問い合わせずに拒否する（tools/call と同じ）。
func TestAuthzMiddleware_Resources_MissingIdentity_Denied(t *testing.T) {
	d := &fakeDecider{allowResult: true}
	session := newAuthzTestServer(t, newResourceServer(t), d, http.Header{})

	_, err := session.ReadResource(
		t.Context(), &mcp.ReadResourceParams{URI: "file:///secrets/payroll.csv"},
	)
	require.ErrorContains(t, err, "tool not allowed by policy")
	_, err = session.ListResources(t.Context(), nil)
	require.ErrorContains(t, err, "tool not allowed by policy")
	_, err = session.ListResourceTemplates(t.Context(), nil)
	require.ErrorContains(t, err, "tool not allowed by policy")

	require.Zero(t, d.allowCallCount())
	require.Zero(t, d.allowedToolsCallCount())
}

// resources/list は、許可されたリソースだけを返す。
func TestAuthzMiddleware_ResourcesList_FiltersToAllowed(t *testing.T) {
	d := &fakeDecider{allowedToolsResult: []authz.ToolRef{
		{Server: "billing-svc", Name: "resource:ui://billing/invoice.html"},
	}}
	session := newAuthzTestServer(t, newResourceServer(t), d, authzIdentityHeaders())

	res, err := session.ListResources(t.Context(), nil)
	require.NoError(t, err)
	require.Len(t, res.Resources, 1)
	require.Equal(t, "ui://billing/invoice.html", res.Resources[0].URI)
	require.Equal(t, "private", res.CacheScope, "the result depends on the user")

	require.Equal(t, 1, d.allowedToolsCallCount())
	var names []string
	for _, ref := range d.allowedToolsCalls[0] {
		require.Equal(t, "billing-svc", ref.Server)
		require.Equal(t, "billing", ref.Service)
		names = append(names, ref.Name)
	}
	require.ElementsMatch(t, []string{
		"resource:file:///secrets/payroll.csv",
		"resource:ui://billing/invoice.html",
	}, names)
}

// 一覧は resources/read と同じ基準で絞る。読めないリソースの名前や説明を見せない。
func TestAuthzMiddleware_ResourcesList_DecidesLikeRead(t *testing.T) {
	const encoded = "file:///reports/private%2Fsalary.csv"
	read := func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		return &mcp.ReadResourceResult{}, nil
	}
	list := func(t *testing.T, allowed ...string) ([]*mcp.Resource, *fakeDecider) {
		srv := mcp.NewServer(&mcp.Implementation{Name: "files", Version: "0.0.1"}, nil)
		for _, uri := range []string{encoded, "file:///reports/../secrets/x"} {
			srv.AddResource(&mcp.Resource{URI: uri, Name: uri}, read)
		}
		d := &fakeDecider{}
		for _, uri := range allowed {
			d.allowedToolsResult = append(d.allowedToolsResult, authz.ToolRef{
				Server: "billing-svc", Name: "resource:" + uri,
			})
		}
		session := newAuthzTestServer(t, srv, d, authzIdentityHeaders())
		res, err := session.ListResources(t.Context(), nil)
		require.NoError(t, err)
		return res.Resources, d
	}

	got, d := list(t, encoded, "file:///reports/../secrets/x")
	require.Empty(t, got)
	require.Len(t, d.allowedToolsCalls[0], 2) // 元の表記と戻した表記。".." の URI は問い合わせない。

	got, _ = list(t, encoded, "file:///reports/private/salary.csv")
	require.Len(t, got, 1)
	require.Equal(t, encoded, got[0].URI)
}

// resources/templates/list は、URI テンプレートに "resource:" を付けた名前で絞る。
func TestAuthzMiddleware_ResourceTemplatesList_FiltersToAllowed(t *testing.T) {
	d := &fakeDecider{}
	session := newAuthzTestServer(t, newResourceServer(t), d, authzIdentityHeaders())

	res, err := session.ListResourceTemplates(t.Context(), nil)
	require.NoError(t, err)
	require.Empty(t, res.ResourceTemplates)

	require.Equal(t, 1, d.allowedToolsCallCount())
	require.Equal(t, []authz.ToolRef{{
		Server:  "billing-svc",
		Service: "billing",
		Name:    "resource:file:///invoices/{id}",
	}}, d.allowedToolsCalls[0])
}

// バイパスヘッダー付きの要求は、tools と同じく判定を省く。
func TestAuthzMiddleware_Resources_Bypass(t *testing.T) {
	d := &fakeDecider{allowResult: false}
	headers := http.Header{"X-Authz-Bypass": {"true"}}
	session := newAuthzTestServer(t, newResourceServer(t), d, headers)

	res, err := session.ListResources(t.Context(), nil)
	require.NoError(t, err)
	require.Len(t, res.Resources, 2)
	_, err = session.ReadResource(
		t.Context(), &mcp.ReadResourceParams{URI: "file:///secrets/payroll.csv"},
	)
	require.NoError(t, err)
	require.Zero(t, d.allowCallCount())
}

// 判定には URI をそのまま渡すが、ログでは userinfo とクエリの秘匿値を伏せる。
func TestAuthzMiddleware_ResourcesRead_RedactsURISecretsInLog(t *testing.T) {
	var buf bytes.Buffer
	prevLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prevLogger) })

	for _, uri := range []string{
		"https://user:SECRET@files.example.com/r.csv?token=SECRET&limit=10",
		"https://files.example.com/r.csv?X-Amz-Signature=SECRET&sig=SECRET",
		"https://files.example.com/r.csv#key=SECRET",
		"https://files.example.com/r.csv%3Ftoken=SECRET",
	} {
		d := &fakeDecider{allowResult: false}
		session := newAuthzTestServer(t, newResourceServer(t), d, authzIdentityHeaders())
		_, err := session.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: uri})
		require.Error(t, err)
		require.Equal(t, "resource:"+uri, d.allowCalls[0].t.Name)
	}
	require.Contains(t, buf.String(), "files.example.com/r.csv")
	require.NotContains(t, buf.String(), "SECRET")
}

// "public/**" の許可に一致する URI でも、dot segment で許可の外を指し得るものは、判定にも
// バックエンドにも渡さずに拒否する。
func TestAuthzMiddleware_ResourcesRead_DotSegment_Denied(t *testing.T) {
	d := &fakeDecider{allowResult: true}
	session := newAuthzTestServer(t, newResourceServer(t), d, authzIdentityHeaders())
	_, err := session.ReadResource(t.Context(), &mcp.ReadResourceParams{
		URI: "file:///public/../secrets/payroll.csv",
	})
	require.ErrorContains(t, err, "tool not allowed by policy")
	require.Zero(t, d.allowCallCount())
}

func TestCanonicalResourceURI(t *testing.T) {
	for uri, want := range map[string]string{
		"file:///reports/private%2Fsalary.csv":     "file:///reports/private/salary.csv",
		"file:///reports/private%25252fsalary.csv": "file:///reports/private/salary.csv",
		"file:///%73ecrets/x":                      "file:///secrets/x",
		"file:///%25%37%33ecrets/x":                "file:///secrets/x",
		"file:///public/a%5Cb":                     "file:///public/a/b",
		`file:///public/a\b`:                       "file:///public/a/b",
		"file:///My%20Docs/100%25.csv":             "file:///My%20Docs/100%25.csv",
		"db://t/%E3%81%82?q=a%26b":                 "db://t/%E3%81%82?q=a%26b",
		"file:///public/%":                         "file:///public/%",
		"memo:today":                               "memo:today",
	} {
		got, ok := canonicalResourceURI(uri)
		require.True(t, ok, uri)
		require.Equal(t, want, got, uri)
	}
}

// エンコードを戻すと許可の外を指す URI は、元の表記が許可されていても読めない。
func TestAuthzMiddleware_ResourcesRead_PercentEncoded_ChecksCanonicalURI(t *testing.T) {
	for _, uri := range []string{
		"file:///invoices/private%2Fsalary",
		"file:///invoices/private%5Csalary",
		`file:///invoices/private\salary`,
	} {
		d := &denyingDecider{denied: "resource:file:///invoices/private/salary"}
		session := newAuthzTestServer(t, newResourceServer(t), d, authzIdentityHeaders())
		_, err := session.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: uri})
		require.ErrorContains(t, err, "tool not allowed by policy", uri)
		require.Equal(t, 2, d.allowCallCount(), uri)
		require.Equal(t, "resource:"+uri, d.allowCalls[0].t.Name)
	}
}

// denyingDecider は、denied という名前だけを拒否する。
type denyingDecider struct {
	fakeDecider
	denied string
}

func (d *denyingDecider) Allow(
	ctx context.Context, p authz.Principal, t authz.ToolRef,
) (bool, error) {
	_, err := d.fakeDecider.Allow(ctx, p, t)
	return t.Name != d.denied, err
}

func TestResourceURIForLog(t *testing.T) {
	for uri, want := range map[string]string{
		"file:///reports/q1.csv":                          "file:///reports/q1.csv",
		"file:///C:/reports/q1.csv":                       "file:///C:/reports/q1.csv",
		"memo:today":                                      "memo:today",
		"https://a.example/r?sig=SECRET#x":                "https://a.example/r?REDACTED",
		"https://a.example/https://SECRET@h/r.csv":        "https://a.example/https:/REDACTED",
		"https://a.example/https://u:SEC/RET@h/r":         "https://a.example/https:/REDACTED",
		"https://a.example/https%3A%2F%2Fu%3ASECRET%40h/": "https://a.example/https%3A%2FREDACTED",
		`https://a.example/https:\\SECRET@h/r`:            `https://a.example/https:\REDACTED`,
		"https://a.example/https%3A%5C%5CSECRET@h/r":      "https://a.example/https%3A%5CREDACTED",
		"mysql:user:SECRET@h/db":                          "mysql:REDACTED@h/db",
		"https://b.example/files/01931b1e-7c4a-7000-8000-0123456789ab.pdf?X-Amz-Date=1": "https://b.example/files/REDACTED?REDACTED",
	} {
		require.Equal(t, want, resourceURIForLog(uri), uri)
	}
}

func TestResourceURIForms(t *testing.T) {
	for uri, want := range map[string][]string{
		"file:///r/a.csv":            nil,
		"file:///r/a.xlsx?.csv":      {"file:///r/a.xlsx"},
		"FILE:///r/a.xlsx#.csv":      {"FILE:///r/a.xlsx"},
		"file:///r/a%23b.csv":        nil,
		"file:///r/c%23%2Fx.txt":     {"file:///r/c%23/x.txt"},
		"file:///r/c#%2Fx.txt":       {"file:///r/c#/x.txt", "file:///r/c"},
		"https://a.example/r?q=.csv": nil,
	} {
		got, ok := resourceURIForms(uri)
		require.True(t, ok, uri)
		require.Equal(t, append([]string{uri}, want...), got, uri)
	}
}

func TestAuthzResourceTemplateNames(t *testing.T) {
	const template = "file:///logs/{name}.log{?tail}"
	require.Equal(t, []string{"resource:" + template}, authzResourceTemplateNames(template))
	require.Empty(t, authzResourceTemplateNames("file:///logs/../{name}"))
}

func TestCanonicalResourceURI_Ambiguous(t *testing.T) {
	for _, uri := range []string{
		"file:///public/../secrets/x",
		"file:///public/%2e%2e/secrets/x",
		"file:///public/%2E./secrets/x",
		"file:///public/%252e%252e/secrets/x",
		"file:///public/..%2fsecrets/x",
		`file:///public/..\secrets\x`,
		"file:///public/..%5Csecrets",
		"file:///public/./x",
		"file:///public/..",
		"file:///public/..?q=1",
		"memo:../x",
		"file:///public/..;/secrets/x",
		"file:///public/..%3Bv=1/secrets/x",
		"file:///public/.\t./secrets/x",
		"file:///public/.\n./secrets/x",
		"file:///public/.. ",
		"file:///public/.%09./secrets/x",
		"file:///public/.%250A./secrets/x",
		"file:///public/.%25%30%39./secrets/x",
		"file:///public/..%20/secrets/x",
		"file:///public/.. /secrets/x",
		"file:///public/..%00/x",
		"https://a.example/public/..%3Fx",
		"fs://read?path=public/..&y=1",
		"fs://read?dir=public&file=../secrets/x",
		"fs://read?path=public/..%26y%3D1",
		"\x00file:///public/x",
		"file:///public/%" + strings.Repeat("25", 1<<20) + "2e/x",
		// エンコードの文字自体をエンコードした多重は、戻し切らずに拒否する。
		"file:///" + percentEncodeAll("a", maxPercentDecodePasses+2),
	} {
		_, ok := canonicalResourceURI(uri)
		require.False(t, ok, uri)
	}
	for _, uri := range []string{
		"file:///public/a..b/x.csv",
		"file:///public/.hidden/...",
		"file:///reports/100%25.csv",
		"ui://billing/invoice.html",
		"memo:today",
		"",
	} {
		_, ok := canonicalResourceURI(uri)
		require.True(t, ok, uri)
	}
}

// percentEncodeAll は、s のすべての文字のパーセントエンコードを times 回繰り返す。
func percentEncodeAll(s string, times int) string {
	for range times {
		var b strings.Builder
		for i := range len(s) {
			fmt.Fprintf(&b, "%%%02X", s[i])
		}
		s = b.String()
	}
	return s
}
