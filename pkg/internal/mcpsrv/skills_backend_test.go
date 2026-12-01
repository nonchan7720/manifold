package mcpsrv

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/nonchan7720/manifold/pkg/internal/skills"
	"github.com/stretchr/testify/require"
)

const (
	upstreamSkillURI = "skill://pdf-processing/SKILL.md"
	upstreamFormsURI = "skill://pdf-processing/references/FORMS.md"
)

// newSkillsBackendServer は Skills 拡張を宣言し、スキルを 1 つ持つ上流の MCP サーバー。
func newSkillsBackendServer(t *testing.T, declareExtension bool) *httptest.Server {
	t.Helper()
	opts := &mcp.ServerOptions{}
	if declareExtension {
		caps := &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}}
		caps.AddExtension(skills.Extension, nil)
		opts.Capabilities = caps
	}
	srv := mcp.NewServer(&mcp.Implementation{Name: "upstream", Version: "0.0.1"}, opts)
	srv.AddTool(
		&mcp.Tool{Name: "noop", InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{}, nil
		},
	)
	entry := map[string]any{
		"uri": upstreamSkillURI,
		"frontmatter": map[string]any{
			"name":        "pdf-processing",
			"description": "PDF",
			"x-extra":     "kept",
		},
		"resources": []any{
			map[string]any{"uri": upstreamSkillURI, "digest": "sha256:aa", "size": 3},
			map[string]any{"uri": upstreamFormsURI, "digest": "sha256:bb", "size": 4},
		},
	}
	if declareExtension {
		require.NoError(t, mcp.AddReceivingCustomMethod(srv, skillsMethodList,
			func(context.Context, *mcp.ServerSession, *skillsListParams) (*skillsRawResult, error) {
				return &skillsRawResult{Body: map[string]any{
					"skills": []any{entry}, "resultType": "complete",
				}}, nil
			}))
		require.NoError(t, mcp.AddReceivingCustomMethod(
			srv,
			skillsMethodGet,
			func(_ context.Context, _ *mcp.ServerSession, p *skillsGetParams) (*skillsRawResult, error) {
				if p.URI != upstreamSkillURI {
					return nil, invalidParamsError("unknown skill")
				}
				return &skillsRawResult{
					Body: map[string]any{"skill": entry, "resultType": "complete"},
				}, nil
			},
		))
		for _, uri := range []string{upstreamSkillURI, upstreamFormsURI} {
			srv.AddResource(
				&mcp.Resource{URI: uri, Name: uri, MIMEType: "text/markdown"},
				func(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
					return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{
						{
							URI:      req.Params.URI,
							MIMEType: "text/markdown",
							Text:     "body of " + req.Params.URI,
						},
					}}, nil
				},
			)
		}
	}
	ts := httptest.NewServer(mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return srv }, nil))
	t.Cleanup(ts.Close)
	return ts
}

func connectSkillsBackendGateway(t *testing.T, upstream string) *mcp.ClientSession {
	t.Helper()
	_, url := serveServers(t, config.Servers{"backend": &config.Server{
		Name: "backend", Transport: config.MCPTransportHTTP, URL: upstream,
	}}, "backend")
	return skillsClient(t, url, "")
}

// 上流のスキルは、サーバー名の接頭辞を付けてパススルーする。
func TestMCPBackendSkills_PassThroughWithPrefix(t *testing.T) {
	t.Setenv("TEST", "true") // client.HTTPClient() が httptest (127.0.0.1) を許可するために必要
	cs := connectSkillsBackendGateway(t, newSkillsBackendServer(t, true).URL)
	ctx := context.Background()

	require.Contains(t, cs.InitializeResult().Capabilities.Extensions, skills.Extension)
	require.NotNil(t, cs.InitializeResult().Capabilities.Resources)

	const (
		skillURI = "skill://backend/pdf-processing/SKILL.md"
		formsURI = "skill://backend/pdf-processing/references/FORMS.md"
	)
	list := callSkills(t, cs, skillsMethodList, &skillsListParams{})
	entry := list["skills"].([]any)[0].(map[string]any)
	require.Equal(t, skillURI, entry["uri"])
	// 上流が付けた項目は落とさない。
	require.Equal(t, "kept", entry["frontmatter"].(map[string]any)["x-extra"])
	resources := entry["resources"].([]any)
	require.Equal(t, skillURI, resources[0].(map[string]any)["uri"])
	require.Equal(t, formsURI, resources[1].(map[string]any)["uri"])
	require.Equal(t, "sha256:bb", resources[1].(map[string]any)["digest"])
	require.Equal(t, "complete", list["resultType"])
	require.Equal(t, "public", list["cacheScope"])

	got := callSkills(t, cs, skillsMethodGet, &skillsGetParams{URI: skillURI})
	require.Equal(t, skillURI, got["skill"].(map[string]any)["uri"])

	// 接頭辞の無い URI や、別のサーバーの URI は公開していない。
	for _, uri := range []string{upstreamSkillURI, "skill://other/pdf-processing/SKILL.md"} {
		_, err := mcp.CallCustomMethod[*skillsGetParams, *skillsRawResult](
			ctx, cs, skillsMethodGet, &skillsGetParams{URI: uri})
		require.ErrorContains(t, err, "unknown skill", uri)
		_, err = cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: uri})
		require.Error(t, err, uri)
	}

	// resources/read も接頭辞を外して上流へ渡し、結果の URI は公開する URI に戻す。
	read, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: formsURI})
	require.NoError(t, err)
	require.Equal(t, formsURI, read.Contents[0].URI)
	require.Equal(t, "body of "+upstreamFormsURI, read.Contents[0].Text)

	rl, err := cs.ListResources(ctx, nil)
	require.NoError(t, err)
	var uris []string
	for _, r := range rl.Resources {
		uris = append(uris, r.URI)
	}
	require.ElementsMatch(t, []string{skillURI, formsURI}, uris)
}

// 上流が Skills 拡張を宣言していなければ、skills/list は空、skills/get は invalid params。
func TestMCPBackendSkills_UpstreamWithoutExtension(t *testing.T) {
	t.Setenv("TEST", "true")
	cs := connectSkillsBackendGateway(t, newSkillsBackendServer(t, false).URL)

	list := callSkills(t, cs, skillsMethodList, &skillsListParams{})
	require.Empty(t, list["skills"])
	_, err := mcp.CallCustomMethod[*skillsGetParams, *skillsRawResult](
		context.Background(), cs, skillsMethodGet,
		&skillsGetParams{URI: "skill://backend/pdf-processing/SKILL.md"})
	require.ErrorContains(t, err, "unknown skill")
}

func TestSkillURIMapper(t *testing.T) {
	m := newSkillURIMapper("my server")
	require.Equal(t, "skill://my%20server/a/SKILL.md", m.outbound("skill://a/SKILL.md"))
	require.Equal(t, "github://o/r/skills/a/SKILL.md", m.outbound("github://o/r/skills/a/SKILL.md"))

	up, ok := m.inbound("skill://my%20server/a/SKILL.md")
	require.True(t, ok)
	require.Equal(t, "skill://a/SKILL.md", up)
	_, ok = m.inbound("skill://a/SKILL.md")
	require.False(t, ok)
	up, ok = m.inbound("github://o/r/skills/a/SKILL.md")
	require.True(t, ok)
	require.Equal(t, "github://o/r/skills/a/SKILL.md", up)
}
