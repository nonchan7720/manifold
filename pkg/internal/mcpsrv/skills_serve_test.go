package mcpsrv

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/nonchan7720/manifold/pkg/infrastructure/storage"
	"github.com/nonchan7720/manifold/pkg/internal/oastomcptool"
	"github.com/nonchan7720/manifold/pkg/internal/skills"
	"github.com/stretchr/testify/require"
)

const skillsTestSpec = `openapi: 3.0.3
info: {title: Petstore, version: 1.0.0}
servers: [{url: "https://petstore.example.com"}]
x-mcp:
  skills:
    - name: adopt-pet
      description: ペットを検索して注文まで進める手順
      instructions:
        $ref: ./skills/adopt-pet/SKILL.md
      files:
        references/status.md:
          $ref: ./skills/adopt-pet/status.md
      frontmatter:
        license: Apache-2.0
paths:
  /pet/findByStatus:
    get:
      operationId: findPetsByStatus
      responses: {"200": {description: ok}}
  /pet/{petId}:
    get:
      operationId: getPetById
      parameters: [{name: petId, in: path, required: true, schema: {type: integer}}]
      responses: {"200": {description: ok}}
    delete:
      operationId: deletePet
      parameters: [{name: petId, in: path, required: true, schema: {type: integer}}]
      responses: {"200": {description: ok}}
  /store/order:
    post:
      operationId: placeOrder
      responses: {"200": {description: ok}}
`

const skillsTestBody = `1. {{tool "findPetsByStatus"}} で available を探す
2. {{tool "getPetById"}} で詳細を確認する
3. {{tool "placeOrder"}} で注文する
`

// writeSkillsFixture は spec と、その $ref 先のファイルを dir に書き、spec のパスを返す。
func writeSkillsFixture(t *testing.T, spec, body string) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "openapi.yaml"), spec)
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "skills", "adopt-pet"), 0o750))
	writeFile(t, filepath.Join(dir, "skills", "adopt-pet", "SKILL.md"), body)
	writeFile(
		t,
		filepath.Join(dir, "skills", "adopt-pet", "status.md"),
		"# Status\n\navailable / pending / sold\n",
	)
	return filepath.Join(dir, "openapi.yaml")
}

// skillsClient は Skills 拡張のカスタムメソッドを呼べる MCP クライアントを作る。
func skillsClient(
	t *testing.T, endpoint string, protocolVersion string, headers ...http.Header,
) *mcp.ClientSession {
	t.Helper()
	transport := &mcp.StreamableClientTransport{Endpoint: endpoint}
	if len(headers) > 0 {
		transport.HTTPClient = &http.Client{
			Transport: &headerRoundTripper{headers: headers[0]},
		}
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "host", Version: "0.0.1"}, nil)
	require.NoError(
		t,
		mcp.AddSendingCustomMethod[*skillsListParams, *skillsRawResult](client, skillsMethodList),
	)
	require.NoError(
		t,
		mcp.AddSendingCustomMethod[*skillsGetParams, *skillsRawResult](client, skillsMethodGet),
	)
	cs, err := client.Connect(
		context.Background(),
		transport,
		&mcp.ClientSessionOptions{ProtocolVersion: protocolVersion},
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

// serveServers は servers を Stateless な Streamable HTTP で立て、name のエンドポイントの URL を返す。
func serveServers(
	t *testing.T, servers config.Servers, name string, opts ...Option,
) (*MCPServer, string) {
	t.Helper()
	u, _ := url.Parse("https://example.com")
	s := NewMCPServer(
		servers, storage.NewContentManagementService(u, storage.NewNoopUploader()), opts...,
	)
	require.NoError(t, s.Init(context.Background()))
	t.Cleanup(s.Close)
	srv, err := s.Server(name)
	require.NoError(t, err)
	gateway := httptest.NewServer(mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return srv },
		&mcp.StreamableHTTPOptions{Stateless: true},
	))
	t.Cleanup(gateway.Close)
	return s, gateway.URL
}

func skillsTestServer(specPath string, tools *config.ToolsConfig) config.Servers {
	return config.Servers{"petstore": &config.Server{
		Name: "petstore", Spec: specPath, BaseURL: "https://petstore.example.com", Tools: tools,
	}}
}

func callSkills(t *testing.T, cs *mcp.ClientSession, method string, params any) map[string]any {
	t.Helper()
	var res *skillsRawResult
	var err error
	switch p := params.(type) {
	case *skillsListParams:
		res, err = mcp.CallCustomMethod[*skillsListParams, *skillsRawResult](
			context.Background(),
			cs,
			method,
			p,
		)
	case *skillsGetParams:
		res, err = mcp.CallCustomMethod[*skillsGetParams, *skillsRawResult](
			context.Background(),
			cs,
			method,
			p,
		)
	}
	require.NoError(t, err)
	return res.Body
}

const adoptPetURI = "skill://petstore/adopt-pet/SKILL.md"

func TestOpenAPISkills_Serve(t *testing.T) {
	spec := writeSkillsFixture(t, skillsTestSpec, skillsTestBody)
	_, url := serveServers(t, skillsTestServer(spec, &config.ToolsConfig{
		Exclude:   []string{"deletePet"},
		Overrides: map[string]config.ToolOverride{"findpetsbystatus": {Name: "search_pets"}},
	}), "petstore")
	// 旧プロトコルのホストでも、最新のホストでも同じ内容を返す。
	for _, protocolVersion := range []string{"2025-11-25", ""} {
		t.Run("protocol="+protocolVersion, func(t *testing.T) {
			cs := skillsClient(t, url, protocolVersion)
			ctx := context.Background()

			caps := cs.InitializeResult().Capabilities
			require.Contains(t, caps.Extensions, skills.Extension)
			require.NotNil(t, caps.Resources)

			// skills/list
			list := callSkills(t, cs, skillsMethodList, &skillsListParams{})
			entries, ok := list["skills"].([]any)
			require.True(t, ok)
			require.Len(t, entries, 1)
			entry := entries[0].(map[string]any)
			require.Equal(t, adoptPetURI, entry["uri"])
			fm := entry["frontmatter"].(map[string]any)
			require.Equal(t, map[string]any{
				"name": "adopt-pet", "description": "ペットを検索して注文まで進める手順",
				"license": "Apache-2.0",
			}, fm)
			resources := entry["resources"].([]any)
			require.Len(t, resources, 2)

			// resources/read は digest と size に一致する内容を返す。
			for _, r := range resources {
				res := r.(map[string]any)
				read, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: res["uri"].(string)})
				require.NoError(t, err)
				require.Len(t, read.Contents, 1)
				require.Equal(t, skills.Digest([]byte(read.Contents[0].Text)), res["digest"])
				require.Equal(t, json.Number(strconv.Itoa(len(read.Contents[0].Text))), res["size"])
			}
			read, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: adoptPetURI})
			require.NoError(t, err)
			text := read.Contents[0].Text
			require.Equal(t, "text/markdown", read.Contents[0].MIMEType)
			require.True(t, strings.HasPrefix(text, "---\nname: \"adopt-pet\"\n"))
			// tools.overrides 適用後のツール名にレンダリングされる。
			require.Contains(t, text, "1. search_pets で available を探す")
			require.Contains(t, text, "2. getpetbyid で詳細を確認する")
			require.Contains(t, text, "3. placeorder で注文する")
			// 公開しているツール名と一致する。
			tools, err := cs.ListTools(ctx, nil)
			require.NoError(t, err)
			var names []string
			for _, tool := range tools.Tools {
				names = append(names, tool.Name)
			}
			require.Contains(t, names, "search_pets")
			require.Contains(t, names, "getpetbyid")

			ref, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{
				URI: "skill://petstore/adopt-pet/references/status.md",
			})
			require.NoError(t, err)
			require.Contains(t, ref.Contents[0].Text, "available / pending / sold")

			// resources/list にも SKILL.md が載る。
			rl, err := cs.ListResources(ctx, nil)
			require.NoError(t, err)
			require.Len(t, rl.Resources, 2)
			var skillRes *mcp.Resource
			for _, r := range rl.Resources {
				if r.URI == adoptPetURI {
					skillRes = r
				}
			}
			require.NotNil(t, skillRes)
			require.Equal(t, "adopt-pet", skillRes.Name)
			require.Equal(t, "ペットを検索して注文まで進める手順", skillRes.Description)

			// skills/get
			got := callSkills(t, cs, skillsMethodGet, &skillsGetParams{URI: adoptPetURI})
			require.Equal(t, entry, got["skill"])
			if protocolVersion == "" {
				require.Equal(t, "complete", got["resultType"])
				require.Equal(t, "complete", list["resultType"])
				require.Equal(t, "public", list["cacheScope"])
			}

			// 未知のスキルは invalid params。
			_, err = mcp.CallCustomMethod[*skillsGetParams, *skillsRawResult](
				ctx, cs, skillsMethodGet, &skillsGetParams{URI: "skill://petstore/nope/SKILL.md"})
			require.ErrorContains(t, err, "unknown skill")
			_, err = cs.ReadResource(
				ctx,
				&mcp.ReadResourceParams{URI: "skill://petstore/nope/SKILL.md"},
			)
			require.Error(t, err)
		})
	}
}

// x-mcp.skills の無い spec は従来どおり。拡張を広告せず、skills/list も method not found。
func TestOpenAPISkills_NoDeclarationIsUnchanged(t *testing.T) {
	_, url := serveServers(t, config.Servers{"petstore": &config.Server{
		Name:    "petstore",
		Spec:    "fixtures/petstore_oas.json",
		BaseURL: "https://petstore.example.com",
	}}, "petstore")
	cs := skillsClient(t, url, "")
	require.NotContains(t, cs.InitializeResult().Capabilities.Extensions, skills.Extension)
	require.Nil(t, cs.InitializeResult().Capabilities.Resources)
	_, err := mcp.CallCustomMethod[*skillsListParams, *skillsRawResult](
		context.Background(), cs, skillsMethodList, &skillsListParams{})
	require.Error(t, err)
}

func TestOpenAPISkills_InitFailsOnInvalidReferences(t *testing.T) {
	u, _ := url.Parse("https://example.com")
	initErr := func(t *testing.T, spec string, tools *config.ToolsConfig) error {
		t.Helper()
		path := writeSkillsFixture(t, spec, skillsTestBody)
		s := NewMCPServer(skillsTestServer(path, tools),
			storage.NewContentManagementService(u, storage.NewNoopUploader()))
		t.Cleanup(s.Close)
		return s.Init(context.Background())
	}

	// 全部の operationId が存在し、公開されていれば起動できる。
	require.NoError(t, initErr(t, skillsTestSpec, nil))

	// spec にない operationId。
	err := initErr(t, strings.Replace(skillsTestSpec, "getPetById", "getPetByIdX", 1), nil)
	require.ErrorContains(t, err, `unknown operationId "getPetById"`)

	// tools.exclude で除外した operationId。
	err = initErr(t, skillsTestSpec, &config.ToolsConfig{Exclude: []string{"placeOrder"}})
	require.ErrorContains(t, err, `operationId "placeOrder" is excluded by tools.exclude`)

	// tools.include に入らない operationId。
	err = initErr(t, skillsTestSpec, &config.ToolsConfig{Include: []string{"find*", "getpetbyid"}})
	require.ErrorContains(t, err, `operationId "placeOrder" is not exposed`)

	// 名前の規約違反。
	err = initErr(t, strings.Replace(skillsTestSpec, "name: adopt-pet", "name: Adopt_Pet", 1), nil)
	require.ErrorContains(t, err, "name")

	// $ref 先が無い。
	path := writeSkillsFixture(t, skillsTestSpec, skillsTestBody)
	require.NoError(
		t,
		os.Remove(filepath.Join(filepath.Dir(path), "skills", "adopt-pet", "status.md")),
	)
	s := NewMCPServer(skillsTestServer(path, nil),
		storage.NewContentManagementService(u, storage.NewNoopUploader()))
	t.Cleanup(s.Close)
	require.Error(t, s.Init(context.Background()))
}

// spec は変えず $ref 先のファイルだけ変えた場合も、リフレッシュで配信内容を入れ替える。
func TestOpenAPISkills_RefreshPicksUpChangedFiles(t *testing.T) {
	spec := writeSkillsFixture(t, skillsTestSpec, skillsTestBody)
	s, url := serveServers(t, skillsTestServer(spec, nil), "petstore")
	cs := skillsClient(t, url, "")
	before := callSkills(t, cs, skillsMethodGet, &skillsGetParams{URI: adoptPetURI})

	refreshed, err := s.refreshServer(context.Background(), "petstore")
	require.NoError(t, err)
	require.False(t, refreshed, "nothing changed")

	statusFile := filepath.Join(filepath.Dir(spec), "skills", "adopt-pet", "status.md")
	writeFile(t, statusFile, "# Status\n\nchanged\n")
	refreshed, err = s.refreshServer(context.Background(), "petstore")
	require.NoError(t, err)
	require.True(t, refreshed)

	after := callSkills(t, cs, skillsMethodGet, &skillsGetParams{URI: adoptPetURI})
	require.NotEqual(t, before, after)
	read, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{
		URI: "skill://petstore/adopt-pet/references/status.md",
	})
	require.NoError(t, err)
	require.Contains(t, read.Contents[0].Text, "changed")
}

// リモートの $ref の一時的な取得失敗は、起動を止めない。ツールは通常どおり登録し、スキルだけ
// 見送って警告を出す（警告に $ref のクエリの秘匿値は出さず、specRefresh が無効なら再起動まで
// 配信されないことを明示する）。リフレッシュで取得できたらスキルを載せ、その後の失敗では、
// そのリフレッシュ全体を不成立にして配信中のスキルを残す。
func TestOpenAPISkills_TransientRefFetchFailure(t *testing.T) {
	t.Setenv("TEST", "true") // httptest (127.0.0.1) への接続を許可する。
	var failRefs atomic.Bool
	failRefs.Store(true)
	mux := http.NewServeMux()
	mux.HandleFunc("/api/openapi.yaml", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(strings.Replace(skillsTestSpec,
			"./skills/adopt-pet/SKILL.md", "./skills/adopt-pet/SKILL.md?token=s3cret", 1)))
	})
	mux.HandleFunc("/api/skills/adopt-pet/", func(w http.ResponseWriter, r *http.Request) {
		if failRefs.Load() {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		if strings.HasSuffix(r.URL.Path, "SKILL.md") {
			_, _ = w.Write([]byte(skillsTestBody))
			return
		}
		_, _ = w.Write([]byte("# Status\n"))
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)

	logs := captureSkillLogs(t)
	s, url := serveServers(t, skillsTestServer(ts.URL+"/api/openapi.yaml", nil), "petstore")
	ctx := context.Background()

	// 警告は、specRefresh が無効なら再起動までスキルが配信されないことを伝え、秘匿値を含まない。
	require.Contains(t, logs.String(), "skills are not served")
	require.Contains(t, logs.String(), "specRefresh is disabled")
	require.Contains(t, logs.String(), "until the gateway restarts")
	require.NotContains(t, logs.String(), "s3cret")

	// 起動できて、ツールは登録済み。スキルはまだ配信しない。
	cs := skillsClient(t, url, "")
	tools, err := cs.ListTools(ctx, nil)
	require.NoError(t, err)
	require.NotEmpty(t, tools.Tools)
	require.NotContains(t, cs.InitializeResult().Capabilities.Extensions, skills.Extension)
	_, err = mcp.CallCustomMethod[*skillsListParams, *skillsRawResult](
		ctx, cs, skillsMethodList, &skillsListParams{})
	require.Error(t, err)

	// 取得できない間のリフレッシュは不成立（何も変えず、エラーで次回に持ち越す）。
	refreshed, err := s.refreshServer(ctx, "petstore")
	require.Error(t, err)
	require.NotContains(t, err.Error(), "s3cret")
	require.False(t, refreshed)

	// 取得できるようになれば、次回のリフレッシュでスキルが載る。
	failRefs.Store(false)
	refreshed, err = s.refreshServer(ctx, "petstore")
	require.NoError(t, err)
	require.True(t, refreshed)
	cs = skillsClient(t, url, "")
	require.Contains(t, cs.InitializeResult().Capabilities.Extensions, skills.Extension)
	require.Len(t, callSkills(t, cs, skillsMethodList, &skillsListParams{})["skills"], 1)

	// 配信中に取得が失敗しても、今のスキルは消さない。
	failRefs.Store(true)
	refreshed, err = s.refreshServer(ctx, "petstore")
	require.Error(t, err)
	require.False(t, refreshed)
	require.Len(t, callSkills(t, cs, skillsMethodList, &skillsListParams{})["skills"], 1)
}

// captureSkillLogs は slog の既定のロガーの出力を、テストの間だけ文字列に集める。
func captureSkillLogs(t *testing.T) *lockedBuffer {
	t.Helper()
	buf := &lockedBuffer{}
	prev := slog.Default()
	slog.SetDefault(
		slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})),
	)
	t.Cleanup(func() { slog.SetDefault(prev) })
	return buf
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// readAdoptPetSkillMD は新しいセッションで adopt-pet の SKILL.md の本文を読む。
func readAdoptPetSkillMD(t *testing.T, endpoint string) string {
	t.Helper()
	cs := skillsClient(t, endpoint, "")
	res, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: adoptPetURI})
	require.NoError(t, err)
	return res.Contents[0].Text
}

// リフレッシュ中にスキルの $ref の取得に失敗したら、そのリフレッシュ全体を不成立にする。
// ツールが改名されていても、ツールもスキルも前回のまま（スキルが存在しないツール名を
// 参照しない）。前回の成功を記録する指紋は更新しないので、次回の成功で両方が新しくなる。
func TestOpenAPISkills_RefreshFetchFailureKeepsToolsAndSkillsConsistent(t *testing.T) {
	t.Setenv("TEST", "true") // httptest (127.0.0.1) への接続を許可する。
	var (
		failRefs atomic.Bool
		renamed  atomic.Bool
	)
	mux := http.NewServeMux()
	mux.HandleFunc("/api/openapi.yaml", func(w http.ResponseWriter, _ *http.Request) {
		spec := skillsTestSpec
		if renamed.Load() {
			spec = strings.ReplaceAll(spec, "getPetById", "getPet")
		}
		_, _ = w.Write([]byte(spec))
	})
	mux.HandleFunc("/api/skills/adopt-pet/", func(w http.ResponseWriter, r *http.Request) {
		if failRefs.Load() {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		if strings.HasSuffix(r.URL.Path, "SKILL.md") {
			body := skillsTestBody
			if renamed.Load() {
				body = strings.ReplaceAll(body, "getPetById", "getPet")
			}
			_, _ = w.Write([]byte(body))
			return
		}
		_, _ = w.Write([]byte("# Status\n"))
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)

	s, url := serveServers(t, skillsTestServer(ts.URL+"/api/openapi.yaml", nil), "petstore")
	ctx := context.Background()
	skillText := func() string { return readAdoptPetSkillMD(t, url) }
	toolNames := func() []string {
		srv, err := s.Server("petstore")
		require.NoError(t, err)
		return listToolNames(t, srv)
	}
	require.Contains(t, toolNames(), "getpetbyid")
	require.Contains(t, skillText(), "getpetbyid")

	// ツールの改名と $ref の失敗が同時に起きる。
	renamed.Store(true)
	failRefs.Store(true)
	refreshed, err := s.refreshServer(ctx, "petstore")
	require.Error(t, err)
	require.False(t, refreshed)
	require.Contains(t, toolNames(), "getpetbyid", "the old tools are kept")
	require.NotContains(t, toolNames(), "getpet")
	require.Contains(t, skillText(), "getpetbyid", "the old skill is kept")
	// 失敗を繰り返しても同じ（指紋・ハッシュを更新していない）。
	_, err = s.refreshServer(ctx, "petstore")
	require.Error(t, err)

	// 取得できれば、次回で両方が新しくなる。
	failRefs.Store(false)
	refreshed, err = s.refreshServer(ctx, "petstore")
	require.NoError(t, err)
	require.True(t, refreshed)
	require.Contains(t, toolNames(), "getpet")
	require.NotContains(t, toolNames(), "getpetbyid")
	require.Contains(t, skillText(), "getpet")
	require.NotContains(t, skillText(), "getpetbyid")
}

// 一度スキルを配信した後、リフレッシュで全スキルが消えても、広告済みのセッションに対して
// skills/list は空の一覧、skills/get は未知の URI（invalid params）を返す。
func TestOpenAPISkills_RefreshRemovingAllSkillsKeepsMethods(t *testing.T) {
	spec := writeSkillsFixture(t, skillsTestSpec, skillsTestBody)
	s, url := serveServers(t, skillsTestServer(spec, nil), "petstore")
	cs := skillsClient(t, url, "")
	require.Len(t, callSkills(t, cs, skillsMethodList, &skillsListParams{})["skills"], 1)

	head, rest, _ := strings.Cut(skillsTestSpec, "x-mcp:")
	_, tail, _ := strings.Cut(rest, "paths:")
	writeFile(t, spec, head+"paths:"+tail)
	refreshed, err := s.refreshServer(context.Background(), "petstore")
	require.NoError(t, err)
	require.True(t, refreshed)

	list := callSkills(t, cs, skillsMethodList, &skillsListParams{})
	skillsList, ok := list["skills"].([]any)
	require.True(t, ok, "skills must be an empty array, not null")
	require.Empty(t, skillsList)
	_, err = mcp.CallCustomMethod[*skillsGetParams, *skillsRawResult](
		context.Background(), cs, skillsMethodGet, &skillsGetParams{URI: adoptPetURI})
	require.ErrorContains(t, err, "unknown skill")
	_, err = cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: adoptPetURI})
	require.Error(t, err)
}

// 空のファイルも resources/read で本文のフィールド（"blob": ""）を持つ。
func TestSkillServer_ReadEmptyFileHasBody(t *testing.T) {
	srv := mcp.NewServer(&mcp.Implementation{Name: "t", Version: "0"}, nil)
	ss := newSkillServer("petstore", srv)
	const uri = "skill://petstore/a/empty.txt"
	ss.set(context.Background(), []SkillBundle{{Rendered: &skills.Rendered{
		Name: "a",
		Files: []skills.RenderedFile{
			{Path: "SKILL.md", Content: []byte("x"), MIMEType: "text/markdown"},
			{Path: "empty.txt", Content: nil, MIMEType: "text/plain"},
		},
	}}})
	res, err := ss.read(context.Background(), &mcp.ReadResourceRequest{
		Params: &mcp.ReadResourceParams{URI: uri},
	})
	require.NoError(t, err)
	raw, err := json.Marshal(res.Contents)
	require.NoError(t, err)
	require.JSONEq(t, `[{"uri":"`+uri+`","mimeType":"text/plain","blob":""}]`, string(raw))
}

// generateSkillsFile は spec から tools.file を作る（"manifold openapi generate" と同じ手順）。
func generateSkillsFile(t *testing.T, specPath string, tools *config.ToolsConfig) string {
	t.Helper()
	ctx := context.Background()
	source, err := oastomcptool.LoadSpecSource(ctx, specPath)
	require.NoError(t, err)
	registry, err := BuildCatalog(ctx, &http.Client{}, source, "", nil, WithToolsConfig(tools))
	require.NoError(t, err)
	bundles, err := BuildSkills(ctx, registry, source, tools, nil)
	require.NoError(t, err)
	g, err := oastomcptool.NewGeneratedCatalog(
		ctx, source, GeneratedTools(registry.Definitions()), "test", time.Time{},
	)
	require.NoError(t, err)
	g.Skills = GeneratedSkills(bundles)

	out := filepath.Join(t.TempDir(), "tools.yaml")
	f, err := os.Create(out)
	require.NoError(t, err)
	require.NoError(t, oastomcptool.WriteGeneratedCatalog(f, g))
	require.NoError(t, f.Close())
	return out
}

func TestOpenAPISkills_GeneratedToolsFile(t *testing.T) {
	tools := &config.ToolsConfig{
		Overrides: map[string]config.ToolOverride{"findpetsbystatus": {Name: "search_pets"}},
	}
	spec := writeSkillsFixture(t, skillsTestSpec, skillsTestBody)
	file := generateSkillsFile(t, spec, tools)

	raw, err := os.ReadFile(file)
	require.NoError(t, err)
	require.Contains(t, string(raw), "skills:")
	require.Contains(t, string(raw), "digest: sha256:")
	require.Contains(t, string(raw), "version: 1")

	// tools.file から起動すると、spec と $ref 先が無くても同じスキルを配信する。
	servers := config.Servers{"petstore": &config.Server{
		Name: "petstore", BaseURL: "https://petstore.example.com", Tools: &config.ToolsConfig{
			File: file, Overrides: tools.Overrides,
		},
	}}
	require.NoError(t, os.RemoveAll(filepath.Dir(spec)))
	_, url := serveServers(t, servers, "petstore")
	cs := skillsClient(t, url, "")
	read, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: adoptPetURI})
	require.NoError(t, err)
	require.Contains(t, read.Contents[0].Text, "1. search_pets で available を探す")
	got := callSkills(t, cs, skillsMethodGet, &skillsGetParams{URI: adoptPetURI})
	entry := got["skill"].(map[string]any)
	require.Len(t, entry["resources"], 2)
	require.Equal(t, skills.Digest([]byte(read.Contents[0].Text)),
		entry["resources"].([]any)[0].(map[string]any)["digest"])
}

// 生成後に tools.overrides を変えると、レンダリング結果が変わるので古い tools.file として拒否する。
func TestOpenAPISkills_GeneratedToolsFileStale(t *testing.T) {
	spec := writeSkillsFixture(t, skillsTestSpec, skillsTestBody)
	file := generateSkillsFile(t, spec, &config.ToolsConfig{
		Overrides: map[string]config.ToolOverride{"findpetsbystatus": {Name: "search_pets"}},
	})
	u, _ := url.Parse("https://example.com")
	init := func(tools *config.ToolsConfig) error {
		tools.File = file
		s := NewMCPServer(config.Servers{"petstore": &config.Server{
			Name: "petstore", BaseURL: "https://petstore.example.com", Tools: tools,
		}}, storage.NewContentManagementService(u, storage.NewNoopUploader()))
		t.Cleanup(s.Close)
		return s.Init(context.Background())
	}
	require.NoError(t, init(&config.ToolsConfig{
		Overrides: map[string]config.ToolOverride{"findpetsbystatus": {Name: "search_pets"}},
	}))
	err := init(&config.ToolsConfig{
		Overrides: map[string]config.ToolOverride{"findpetsbystatus": {Name: "other_name"}},
	})
	require.ErrorContains(t, err, "generated skills are stale")
	require.ErrorContains(t, err, `run "manifold openapi generate"`)
}

// spec に宣言があるのに tools.file に skills 節が無い（機能追加前に生成した）ファイルは古いとみなす。
func TestOpenAPISkills_GeneratedToolsFileWithoutSkillsSection(t *testing.T) {
	spec := writeSkillsFixture(t, skillsTestSpec, skillsTestBody)
	file := generateSkillsFile(t, spec, nil)
	raw, err := os.ReadFile(file)
	require.NoError(t, err)
	start := strings.Index(string(raw), "skills:\n")
	end := strings.Index(string(raw), "spec:\n")
	require.True(t, start > 0 && end > start)
	require.NoError(t, os.WriteFile(file, []byte(string(raw[:start])+string(raw[end:])), 0o600))

	u, _ := url.Parse("https://example.com")
	s := NewMCPServer(config.Servers{"petstore": &config.Server{
		Name: "petstore", BaseURL: "https://petstore.example.com",
		Tools: &config.ToolsConfig{File: file},
	}}, storage.NewContentManagementService(u, storage.NewNoopUploader()))
	t.Cleanup(s.Close)
	require.ErrorContains(t, s.Init(context.Background()), "generated skills are stale")
}

func TestDiffGeneratedSkills(t *testing.T) {
	mk := func(name, digest string) skills.Generated {
		return skills.Generated{Name: name, Description: "d", Files: []skills.GeneratedFile{
			{Path: "SKILL.md", Digest: digest, Size: 1},
		}}
	}
	diff := DiffGeneratedSkills(
		[]skills.Generated{mk("keep", "a"), mk("gone", "a"), mk("edit", "a")},
		[]skills.Generated{mk("keep", "a"), mk("new", "a"), mk("edit", "b")},
	)
	require.Equal(t, []string{"new"}, diff.Added)
	require.Equal(t, []string{"gone"}, diff.Removed)
	require.Equal(t, []string{"edit"}, diff.Changed)
	require.True(t, DiffGeneratedSkills(nil, nil).Empty())
}

func TestDiffGeneratedSkills_DetectsContentOnlyEdits(t *testing.T) {
	mk := func(instructions, content string) skills.Generated {
		return skills.Generated{
			Name: "s", Description: "d", Instructions: instructions,
			Files: []skills.GeneratedFile{
				{Path: "SKILL.md", Digest: "sha256:a", Size: 1},
				{Path: "a.md", Digest: "sha256:b", Size: 2, Content: content},
			},
		}
	}
	base := []skills.Generated{mk("body", "x")}
	require.True(t, DiffGeneratedSkills(base, []skills.Generated{mk("body", "x")}).Empty())
	// digest と size はそのままで content だけ違う（手編集）。
	require.Equal(t, []string{"s"},
		DiffGeneratedSkills(base, []skills.Generated{mk("body", "y")}).Changed)
	// instructions だけ違う。
	require.Equal(t, []string{"s"},
		DiffGeneratedSkills(base, []skills.Generated{mk("edited", "x")}).Changed)
}

func TestSkillToolNamer_RejectsExcludedOperationIDWithSameNormalizedName(t *testing.T) {
	spec := `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      operationId: Foo
      responses: {"200": {description: ok}}
  /b:
    get:
      operationId: foo
      responses: {"200": {description: ok}}
`
	path := filepath.Join(t.TempDir(), "openapi.yaml")
	writeFile(t, path, spec)
	source, err := oastomcptool.LoadSpecSource(context.Background(), path)
	require.NoError(t, err)
	cfg := &config.ToolsConfig{Exclude: []string{"Foo"}}
	registry, err := BuildCatalog(
		context.Background(), http.DefaultClient, source, "https://example.com", nil,
		WithToolsConfig(cfg),
	)
	require.NoError(t, err)
	namer := newSkillToolNamer(source, registry, cfg)

	_, err = namer("Foo")
	require.ErrorContains(t, err, `operationId "Foo" is excluded by tools.exclude`)
	name, err := namer("foo")
	require.NoError(t, err)
	require.Equal(t, "foo", name)
}
