package upgrade

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// encryptKey は、すべてのゲートウェイで共通の gateway.encryptKey（32 バイトの base64）。
const encryptKey = "a2tra2tra2tra2tra2tra2tra2tra2tra2tra2tra2s="

// responsesConfig は、応答を比べるときの設定。資格情報の渡し方と、バックエンドの種類を一通り含む。
const responsesConfig = `
gateway:
  port: {{port}}
  encryptKey: ` + encryptKey + `
mcpServers:
  openapi:
    description: OpenAPI backend
    spec: {{upstream}}/openapi.json
    baseURL: {{upstream}}/api
    headers: {X-Api-Key: fixed-key}
  openapi-bearer:
    description: OpenAPI backend with a fixed token
    spec: {{upstream}}/openapi.json
    baseURL: {{upstream}}/api
    authValue: {header: Authorization, prefix: "Bearer ", value: fixed-token}
  unreachable:
    description: OpenAPI backend that is down
    spec: {{upstream}}/openapi.json
    baseURL: http://127.0.0.1:1/v1
  http:
    description: MCP backend
    transport: http
    url: {{upstream}}/open
    headers: {X-Api-Key: fixed-key}
  http-bearer:
    description: MCP backend with a fixed token
    transport: http
    url: {{upstream}}/open
    headers: {Authorization: Bearer fixed-token}
  http-forward:
    description: MCP backend that receives the token of the caller
    transport: http
    url: {{upstream}}/protected
    forwardCallerToken: true
  stdio:
    description: stdio backend
    transport: stdio
    command: {{executable}}
    args: ["-test.run=^TestStdioBackend$"]
    env: {` + stdioBackendEnv + `: "1"}
  explicit:
    description: MCP backend with an explicit OAuth client
    transport: http
    url: {{upstream}}/protected
    oauth2:
      clientID: gateway-client
      clientSecret: gateway-secret
      authURL: {{upstream}}/authorize
      tokenURL: {{upstream}}/token
      scopes: [read, write]
  discovered:
    description: MCP backend whose authorization server is discovered
    transport: http
    url: {{upstream}}/protected
agents:
  agent:
    description: A2A agent
    url: {{upstream}}/agent
    agentCardPath: /.well-known/agent-card.json
    authValue: {header: Authorization, prefix: "Bearer ", value: agent-token}
sqlite:
  path: ./responses.db
`

// side は、比べる片方。上流を分けて、記録と採番が混ざらないようにする。
type side struct {
	gateway  *gatewayProcess
	upstream *fakeUpstream
}

// gatewayVersion は、応答の serverInfo に載るゲートウェイの版。
var gatewayVersion = regexp.MustCompile(`"version": "v\d+\.\d+\.\d+[^"]*"`)

// normalize は、起動のたびに変わる URL と、リリースのたびに変わる版番号を、決まった名前に置き換える。
func (s side) normalize(text string) string {
	text = gatewayVersion.ReplaceAllString(text, `"version": "GATEWAY"`)
	for name, address := range map[string]string{
		"gateway.invalid":  strings.TrimPrefix(s.gateway.url, "http://"),
		"upstream.invalid": strings.TrimPrefix(s.upstream.url, "http://"),
	} {
		text = strings.ReplaceAll(text, address, name)
		text = strings.ReplaceAll(text, url.QueryEscape(address), name)
	}
	return text
}

// bothSides は、同じ設定で両方のバージョンを起動する。
func bothSides(t *testing.T, config string) (baseline, current side) {
	t.Helper()
	executable, err := os.Executable()
	require.NoError(t, err)
	start := func(r release) side {
		upstream := newFakeUpstream(t)
		filled := strings.NewReplacer(
			"{{upstream}}", upstream.url, "{{executable}}", executable,
		).Replace(config)
		return side{startGateway(t, r, t.TempDir(), filled), upstream}
	}
	old, now := releases(t)
	return start(old), start(now)
}

// TestResponses は、同じ要求に、直前のリリースと同じ応答を返すことを確かめる。
func TestResponses(t *testing.T) {
	baseline, current := bothSides(t, responsesConfig)
	compare := func(name string, request func(t *testing.T, g *gatewayProcess) reply) {
		t.Run(name, func(t *testing.T) {
			expectSame(t, "responses/"+name,
				baseline.normalize(request(t, baseline.gateway).String()),
				current.normalize(request(t, current.gateway).String()))
		})
	}
	compareCall := func(name string, call mcpCall) {
		compare(name, func(t *testing.T, g *gatewayProcess) reply { return callMCP(t, g, call) })
	}
	const caller = upstreamTokenPrefix + "caller"
	tool := func(server, name string, arguments map[string]any) mcpCall {
		return mcpCall{server: server, method: "tools/call", token: caller, params: map[string]any{
			"name": name, "arguments": arguments,
		}}
	}

	for _, server := range []string{
		"openapi", "openapi-bearer", "http", "http-bearer", "http-forward", "stdio",
	} {
		compareCall(server+"/without-token", mcpCall{server: server, method: "initialize"})
		compareCall(
			server+"/initialize",
			mcpCall{server: server, method: "initialize", token: caller},
		)
		for name, method := range map[string]string{
			"list-tools": "tools/list", "list-prompts": "prompts/list", "list-resources": "resources/list",
			"list-resource-templates": "resources/templates/list",
		} {
			compareCall(server+"/"+name, mcpCall{server: server, method: method, token: caller})
		}
	}
	for _, server := range []string{"http", "http-bearer", "http-forward", "stdio"} {
		compareCall(server+"/call", tool(server, "whoami", map[string]any{"x": "1"}))
		compareCall(server+"/image", tool(server, "image", nil))
		compareCall(server+"/unknown-tool", tool(server, "missing", nil))
		compareCall(server+"/read-resource", mcpCall{
			server: server,
			method: "resources/read",
			token:  caller,
			params: map[string]any{"uri": "mem://a"},
		})
		compareCall(server+"/get-prompt", mcpCall{
			server: server,
			method: "prompts/get",
			token:  caller,
			params: map[string]any{"name": "p"},
		})
	}
	for _, protocol := range []string{"2024-11-05", "2025-03-26", "2025-11-25"} {
		compareCall("http-"+protocol+"/list-tools", mcpCall{
			server: "http", method: "tools/list", token: caller, protocol: protocol,
		})
	}

	item := map[string]any{"id": "a b", "q": []string{"x", "y&z"}, "limit": 5, "X-Tag": "t"}
	compareCall("unreachable/call", tool("unreachable", "getitem", map[string]any{"id": "1"}))
	compareCall("openapi-bearer/get", tool("openapi-bearer", "getitem", item))
	for name, call := range map[string]mcpCall{
		"get":              tool("openapi", "getitem", item),
		"path-separator":   tool("openapi", "getitem", map[string]any{"id": "../secret"}),
		"missing-argument": tool("openapi", "getitem", nil),
		"delete":           tool("openapi", "deleteitem", map[string]any{"id": "1"}),
		"json-body": tool("openapi", "createitem", map[string]any{
			"name": "n", "n": 3, "nested": map[string]any{"a": "b"},
		}),
		"form-body":   tool("openapi", "submitform", map[string]any{"a": "1 & 2", "b": "é"}),
		"upload":      tool("openapi", "uploadfile", map[string]any{"title": "t", "file": "aGVsbG8="}),
		"image":       tool("openapi", "getpng", nil),
		"csv":         tool("openapi", "getcsv", nil),
		"binary":      tool("openapi", "getbinary", nil),
		"pdf":         tool("openapi", "getpdf", nil),
		"text":        tool("openapi", "gettext", nil),
		"error":       tool("openapi", "geterror", nil),
		"redirect":    tool("openapi", "getredirect", nil),
		"large":       tool("openapi", "getlarge", nil),
		"unknowntool": tool("openapi", "missing", nil),
	} {
		compareCall("openapi/"+name, call)
	}

	compareCall("agent/list-tools", mcpCall{server: "agent", method: "tools/list", token: caller})
	compareCall("agent/call", tool("agent", "translate", map[string]any{
		"sessionId": "s", "message": "hello", "data": map[string]any{"to": "ja"},
	}))
	compareCall("agent/without-session", tool("agent", "translate", map[string]any{"message": "a"}))

	for name, target := range map[string]string{
		"healthz":            "GET /healthz",
		"catalog":            "GET /mcp/list",
		"catalog-with-tools": "GET /mcp/list?tools=true",
		"unknown-server":     "POST /mcp/missing",
		"preflight":          "OPTIONS /mcp/http",
		"not-found":          "GET /missing",
		"bare-login":         "GET /explicit/auth/login",
	} {
		compare("endpoints/"+name, func(t *testing.T, g *gatewayProcess) reply {
			method, target, _ := strings.Cut(target, " ")
			return send(t, method, g.url+target, nil, "")
		})
	}
}

// checkedFilesConfig は、応答のファイルをガードレールで検査する設定。
const checkedFilesConfig = `
gateway: {port: {{port}}, encryptKey: ` + encryptKey + `}
mcpServers:
  openapi:
    description: OpenAPI backend
    spec: {{upstream}}/openapi.json
    baseURL: {{upstream}}/api
guardrail:
  enabled: true
  url: {{guardrail}}/beta/litellm_basic_guardrail_api
  files: {enabled: true}
`

// TestCheckedFiles は、リリース済みの manifold-guardrail でファイルを検査するとき、通すものと拒否する
// ものが直前のリリースと同じことを確かめる。manifold-guardrail は本体と別にリリースするので、本体だけを
// 上げる利用者がいる。
func TestCheckedFiles(t *testing.T) {
	old, now := releases(t)
	guardrailBinary := os.Getenv("MANIFOLD_GUARDRAIL_BIN")
	if guardrailBinary == "" {
		t.Skip("run tests/upgrade/run.sh")
	}
	// 保存先の ID と署名付き URL のクエリは、毎回変わる。
	storedID := regexp.MustCompile(`[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}`)
	signature := regexp.MustCompile(`\?X-Amz-[^"]*`)

	for _, tt := range []struct{ name, config string }{
		{"without-storage", checkedFilesConfig},
		{"with-storage", checkedFilesConfig + "storage: {type: s3, s3: {bucket: bucket, keyPrefix: files}}\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			start := func(r release) side {
				dir, upstream, port := t.TempDir(), newFakeUpstream(t), unusedPort(t)
				checker := startProcess(t, port, "/healthz", nil, dir, guardrailBinary, "file",
					"--host", "127.0.0.1", "--port", strconv.Itoa(port),
					"--downstream-url", upstream.url+"/text-guardrail")
				filled := strings.NewReplacer(
					"{{upstream}}", upstream.url, "{{guardrail}}", checker.url,
				).Replace(tt.config)
				return side{startGateway(t, r, dir, filled,
					"AWS_ENDPOINT_URL="+upstream.url, "AWS_S3_FORCE_PATH_STYLE=true",
					"AWS_REGION=us-east-1", "AWS_ACCESS_KEY_ID=id", "AWS_SECRET_ACCESS_KEY=secret",
				), upstream}
			}
			baseline, current := start(old), start(now)
			for tool, arguments := range map[string]map[string]any{
				"getitem": {"id": "1"}, "deleteitem": {"id": "1"},
				"gettext": nil, "getcsv": nil, "getpng": nil, "getbinary": nil, "getpdf": nil, "geterror": nil,
			} {
				call := func(s side) string {
					r := callMCP(t, s.gateway, mcpCall{
						server: "openapi", method: "tools/call", token: "caller",
						params: map[string]any{"name": tool, "arguments": arguments},
					})
					text := signature.ReplaceAllString(indentJSON(r.body), "")
					return s.normalize(storedID.ReplaceAllString(text, "ID"))
				}
				t.Run(tool, func(t *testing.T) {
					expectSame(t, "files/"+tt.name+"/"+tool, call(baseline), call(current))
				})
			}
		})
	}
}

// TestLogin は、OAuth のメタデータと、上流の認可サーバーへ送る要求が、直前のリリースと同じことを確かめる。
func TestLogin(t *testing.T) {
	baseline, current := bothSides(t, responsesConfig)
	for _, server := range []string{"explicit", "discovered"} {
		t.Run(server, func(t *testing.T) {
			login := func(s side) string {
				l := newOAuthLogin(server)
				for _, step := range []struct {
					name string
					run  func(*testing.T, *gatewayProcess) string
				}{
					{"register", l.register},
					{"start", l.start},
					{"callback", l.callback},
					{"redeem", l.redeem},
					{"call", l.call},
					{"refresh", l.refresh},
					{"call after refresh", l.call},
				} {
					require.Equal(t, "ok", step.run(t, s.gateway), step.name)
				}
				return s.normalize(s.upstream.takeReceived())
			}
			expectSame(t, "login/"+server+"/upstream-requests", login(baseline), login(current))

			// 検出の結果はメタデータにも載るので、ログインした後に比べる。
			for _, document := range []string{"oauth-authorization-server", "oauth-protected-resource"} {
				get := func(s side) string {
					target := fmt.Sprintf(
						"%s/.well-known/%s/mcp/%s",
						s.gateway.url,
						document,
						server,
					)
					header := http.Header{"X-Forwarded-Proto": {"https"}}
					return s.normalize(send(t, http.MethodGet, target, header, "").String())
				}
				expectSame(t, "login/"+server+"/"+document+"-metadata", get(baseline), get(current))
			}
		})
	}
}

// TestGeneratedCatalog は、片方のバージョンが生成した tools.file を、もう片方も同じように読めることを
// 確かめる。
func TestGeneratedCatalog(t *testing.T) {
	baseline, current := releases(t)
	for _, tt := range []struct {
		name              string
		generator, reader release
	}{
		{"upgrade", baseline, current},
		{"rollback", current, baseline},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			upstream := newFakeUpstream(t)
			config := strings.ReplaceAll(`
gateway: {port: {{port}}, encryptKey: `+encryptKey+`, shutdown: {drainDelay: 1ms}}
mcpServers:
  openapi:
    description: OpenAPI backend
    spec: {{upstream}}/openapi.json
    baseURL: {{upstream}}/api
    tools: {file: ./catalog.yaml}
`, "{{upstream}}", upstream.url)
			require.NoError(t, os.WriteFile(
				filepath.Join(dir, "generate.yaml"),
				[]byte(strings.ReplaceAll(config, "{{port}}", "9999")), 0o600,
			))
			generate := exec.CommandContext(
				t.Context(), tt.generator.binary, "openapi", "generate", "-c", "generate.yaml",
			)
			generate.Dir, generate.Env = dir, releaseEnv()
			output, err := generate.CombinedOutput()
			require.NoError(t, err, string(output))

			tools := func(r release) string {
				g := startGateway(t, r, dir, config)
				defer g.stop()
				return callMCP(t, g, mcpCall{
					server: "openapi", method: "tools/list", token: "caller",
				}).body
			}
			want := tools(tt.generator)
			require.Contains(t, want, `"getitem"`)
			expectSame(t, "catalog/"+tt.name, indentJSON(want), indentJSON(tools(tt.reader)))
		})
	}
}
