package mcpsrv

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/nonchan7720/manifold/pkg/services/authz"
	"github.com/stretchr/testify/require"
)

// authzSkillsGateway は、authz を有効にしたゲートウェイと、そのスキルの URI。
type authzSkillsGateway struct {
	server   string
	url      string
	skillURI string
	fileURI  string
}

// authzSkillsModes は、OpenAPI モードと MCP バックエンドのそれぞれで、スキル 1 件
// （SKILL.md ともう 1 ファイル）を配信するゲートウェイを作る。
var authzSkillsModes = map[string]func(t *testing.T, d authz.Decider) authzSkillsGateway{
	"openapi": func(t *testing.T, d authz.Decider) authzSkillsGateway {
		spec := writeSkillsFixture(t, skillsTestSpec, skillsTestBody)
		_, url := serveServers(t, skillsTestServer(spec, nil), "petstore", withTestAuthz(d))
		return authzSkillsGateway{
			server:   "petstore",
			url:      url,
			skillURI: adoptPetURI,
			fileURI:  "skill://petstore/adopt-pet/references/status.md",
		}
	},
	"mcp backend": func(t *testing.T, d authz.Decider) authzSkillsGateway {
		upstream := newSkillsBackendServer(t, true)
		_, url := serveServers(t, config.Servers{"backend": &config.Server{
			Name: "backend", Transport: config.MCPTransportHTTP, URL: upstream.URL,
		}}, "backend", withTestAuthz(d))
		return authzSkillsGateway{
			server:   "backend",
			url:      url,
			skillURI: "skill://backend/pdf-processing/SKILL.md",
			fileURI:  "skill://backend/pdf-processing/references/FORMS.md",
		}
	},
}

func withTestAuthz(d authz.Decider) Option {
	return WithServerMiddleware(func(name string) []mcp.Middleware {
		return []mcp.Middleware{NewAuthzMiddleware(name, name, d, testAuthzHeaders(), nil)}
	})
}

// forEachAuthzSkillsMode は test を両方のモードで実行する。
func forEachAuthzSkillsMode(
	t *testing.T, test func(t *testing.T, d *fakeDecider, gw authzSkillsGateway),
) {
	t.Helper()
	// client.HTTPClient() が httptest (127.0.0.1) を許可するために必要。
	t.Setenv("TEST", "true")
	for mode, newGateway := range authzSkillsModes {
		t.Run(mode, func(t *testing.T) {
			d := &fakeDecider{}
			test(t, d, newGateway(t, d))
		})
	}
}

// allow は list の判定で uris だけを許可する。
func (gw authzSkillsGateway) allow(d *fakeDecider, uris ...string) {
	d.allowedToolsResult = nil
	for _, uri := range uris {
		d.allowedToolsResult = append(d.allowedToolsResult, authz.ToolRef{
			Server: gw.server, Name: "resource:" + uri,
		})
	}
}

func resourceURIs(entry any) []string {
	uris := []string{}
	for _, r := range entry.(map[string]any)["resources"].([]any) {
		uris = append(uris, r.(map[string]any)["uri"].(string))
	}
	return uris
}

func getSkillError(t *testing.T, cs *mcp.ClientSession, uri string) error {
	t.Helper()
	_, err := mcp.CallCustomMethod[*skillsGetParams, *skillsRawResult](
		context.Background(), cs, skillsMethodGet, &skillsGetParams{URI: uri})
	return err
}

func listSkillsError(t *testing.T, cs *mcp.ClientSession) error {
	t.Helper()
	_, err := mcp.CallCustomMethod[*skillsListParams, *skillsRawResult](
		context.Background(), cs, skillsMethodList, &skillsListParams{})
	return err
}

// 許可されたスキルは、呼び出し元に見える URI で判定したうえで返す。
func TestAuthzSkills_Allowed(t *testing.T) {
	forEachAuthzSkillsMode(t, func(t *testing.T, d *fakeDecider, gw authzSkillsGateway) {
		d.allowResult = true
		gw.allow(d, gw.skillURI, gw.fileURI)
		cs := skillsClient(t, gw.url, "", authzIdentityHeaders())

		list := callSkills(t, cs, skillsMethodList, &skillsListParams{})
		entries := list["skills"].([]any)
		require.Len(t, entries, 1)
		require.ElementsMatch(t, []string{gw.skillURI, gw.fileURI}, resourceURIs(entries[0]))
		require.Equal(t, "private", list["cacheScope"], "the result depends on the user")

		require.Equal(t, 1, d.allowedToolsCallCount())
		for _, ref := range d.allowedToolsCalls[0] {
			require.Equal(t, gw.server, ref.Server)
			require.Contains(t, []string{
				"resource:" + gw.skillURI, "resource:" + gw.fileURI,
			}, ref.Name)
		}

		got := callSkills(t, cs, skillsMethodGet, &skillsGetParams{URI: gw.skillURI})
		require.ElementsMatch(t, []string{gw.skillURI, gw.fileURI}, resourceURIs(got["skill"]))
		require.Equal(t, 1, d.allowCallCount())
		require.Equal(t, authz.ToolRef{
			Server: gw.server, Service: gw.server, Name: "resource:" + gw.skillURI,
		}, d.allowCalls[0].t)
	})
}

// SKILL.md が拒否されたスキルは、他のファイルが許可されていても一覧に出ず、取得もできない。
func TestAuthzSkills_Denied(t *testing.T) {
	forEachAuthzSkillsMode(t, func(t *testing.T, d *fakeDecider, gw authzSkillsGateway) {
		gw.allow(d, gw.fileURI)
		cs := skillsClient(t, gw.url, "", authzIdentityHeaders())

		list := callSkills(t, cs, skillsMethodList, &skillsListParams{})
		require.Equal(t, []any{}, list["skills"])
		require.ErrorContains(t, getSkillError(t, cs, gw.skillURI), "tool not allowed by policy")
	})
}

// resources は、拒否された URI だけを除く。
func TestAuthzSkills_PartiallyFiltersResources(t *testing.T) {
	forEachAuthzSkillsMode(t, func(t *testing.T, d *fakeDecider, gw authzSkillsGateway) {
		d.allowResult = true
		gw.allow(d, gw.skillURI)
		cs := skillsClient(t, gw.url, "", authzIdentityHeaders())

		list := callSkills(t, cs, skillsMethodList, &skillsListParams{})
		require.Equal(t, []string{gw.skillURI}, resourceURIs(list["skills"].([]any)[0]))
		got := callSkills(t, cs, skillsMethodGet, &skillsGetParams{URI: gw.skillURI})
		require.Equal(t, []string{gw.skillURI}, resourceURIs(got["skill"]))

		// 絞り込みは配信中の内容を書き換えない。
		gw.allow(d, gw.skillURI, gw.fileURI)
		list = callSkills(t, cs, skillsMethodList, &skillsListParams{})
		require.Len(t, resourceURIs(list["skills"].([]any)[0]), 2)
	})
}

// 識別ヘッダーの無い要求は、Decider に問い合わせずに拒否する。
func TestAuthzSkills_MissingIdentity_Denied(t *testing.T) {
	forEachAuthzSkillsMode(t, func(t *testing.T, d *fakeDecider, gw authzSkillsGateway) {
		d.allowResult = true
		cs := skillsClient(t, gw.url, "")

		require.ErrorContains(t, listSkillsError(t, cs), "tool not allowed by policy")
		require.ErrorContains(t, getSkillError(t, cs, gw.skillURI), "tool not allowed by policy")
		require.Zero(t, d.allowCallCount())
		require.Zero(t, d.allowedToolsCallCount())
	})
}

func TestAuthzSkills_DeciderError_Denied(t *testing.T) {
	forEachAuthzSkillsMode(t, func(t *testing.T, d *fakeDecider, gw authzSkillsGateway) {
		d.allowResult = true
		d.allowErr = errors.New("opa down")
		d.allowedToolsErr = errors.New("opa down")
		cs := skillsClient(t, gw.url, "", authzIdentityHeaders())

		require.ErrorContains(t, listSkillsError(t, cs), "tool not allowed by policy")
		require.ErrorContains(t, getSkillError(t, cs, gw.skillURI), "tool not allowed by policy")
	})
}

// どう解決されるかが決まらない URI の skills/get は、resources/read と同じく問い合わせずに拒否する。
func TestAuthzSkills_Get_AmbiguousURI_Denied(t *testing.T) {
	forEachAuthzSkillsMode(t, func(t *testing.T, d *fakeDecider, gw authzSkillsGateway) {
		d.allowResult = true
		cs := skillsClient(t, gw.url, "", authzIdentityHeaders())

		uri := "skill://" + gw.server + "/a/../SKILL.md"
		require.ErrorContains(t, getSkillError(t, cs, uri), "tool not allowed by policy")
		require.Zero(t, d.allowCallCount())
	})
}

// バイパスヘッダー付きの要求は、resources/* と同じく判定を省く。
func TestAuthzSkills_Bypass(t *testing.T) {
	forEachAuthzSkillsMode(t, func(t *testing.T, d *fakeDecider, gw authzSkillsGateway) {
		cs := skillsClient(t, gw.url, "", http.Header{"X-Authz-Bypass": {"true"}})

		list := callSkills(t, cs, skillsMethodList, &skillsListParams{})
		require.Len(t, resourceURIs(list["skills"].([]any)[0]), 2)
		require.Equal(t, "private", list["cacheScope"])
		got := callSkills(t, cs, skillsMethodGet, &skillsGetParams{URI: gw.skillURI})
		require.Len(t, resourceURIs(got["skill"]), 2)
		require.Zero(t, d.allowCallCount())
		require.Zero(t, d.allowedToolsCallCount())
	})
}

// 上流の応答が判定できない形でも、絞らずに返さない。
func TestFilterSkills_MalformedBackendResult(t *testing.T) {
	keep := func(uri string) bool { return uri == "skill://b/a/SKILL.md" }

	for _, body := range []map[string]any{
		{"skills": map[string]any{"uri": "skill://b/x/SKILL.md"}},
		{"skill": []any{}},
	} {
		_, _, _, err := filterSkills(&skillsRawResult{Body: body}, keep)
		require.ErrorContains(t, err, "invalid backend response")
	}

	res, _, _, err := filterSkills(&skillsRawResult{Body: map[string]any{"skills": []any{
		nil,
		map[string]any{"frontmatter": map[string]any{}},
		map[string]any{"uri": "skill://b/a/SKILL.md", "resources": "dynamic"},
		map[string]any{
			"uri":       "skill://b/a/SKILL.md",
			"resources": []any{nil, "skill://b/secret", map[string]any{"digest": "x"}},
		},
		map[string]any{
			"uri":       "skill://b/a/SKILL.md",
			"resources": map[string]any{"uri": "skill://b/secret"},
		},
	}}}, keep)
	require.NoError(t, err)
	require.Equal(t, []any{
		map[string]any{"uri": "skill://b/a/SKILL.md", "resources": "dynamic"},
		map[string]any{"uri": "skill://b/a/SKILL.md", "resources": []any{}},
		map[string]any{"uri": "skill://b/a/SKILL.md", "resources": []any{}},
	}, res.(*skillsRawResult).Body["skills"])
}
