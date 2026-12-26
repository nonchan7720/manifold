package mcpsrv

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/nonchan7720/manifold/pkg/internal/oastomcptool"
	"github.com/stretchr/testify/require"
)

// goldenSpec is a small (2-operation) OpenAPI 3 spec used to pin the exact
// YAML text a generated tools file gets, so a future yaml.v3 upgrade or an
// accidental field-order change shows up as a test failure (see the design
// memo's 判断事項 8).
const goldenSpec = `{
  "openapi": "3.0.0",
  "info": {"title": "Widget API", "version": "1.0.0"},
  "paths": {
    "/widgets/{id}": {
      "get": {
        "operationId": "getWidget",
        "summary": "Get a widget",
        "parameters": [
          {"name": "id", "in": "path", "required": true, "schema": {"type": "string"}}
        ],
        "responses": {"200": {"description": "ok"}}
      }
    },
    "/widgets": {
      "post": {
        "operationId": "createWidget",
        "summary": "Create a widget",
        "requestBody": {
          "required": true,
          "content": {
            "application/json": {
              "schema": {
                "type": "object",
                "properties": {"name": {"type": "string"}},
                "required": ["name"]
              }
            }
          }
        },
        "responses": {"200": {"description": "ok"}}
      }
    }
  }
}`

func newGeneratedCatalogFromSpec(t *testing.T, path string) *oastomcptool.GeneratedCatalog {
	t.Helper()
	source, err := oastomcptool.LoadSpecSource(t.Context(), path)
	require.NoError(t, err)

	registry, err := BuildCatalog(
		t.Context(), &http.Client{}, source, "https://api.example.com", nil,
	)
	require.NoError(t, err)

	fetchedAt := time.Date(2026, 9, 4, 0, 0, 0, 0, time.UTC)
	g, err := oastomcptool.NewGeneratedCatalog(
		t.Context(), source, GeneratedTools(registry.Definitions()), "manifold test", fetchedAt,
	)
	require.NoError(t, err)
	return g
}

func TestGeneratedCatalog_Golden(t *testing.T) {
	path := filepath.Join(t.TempDir(), "openapi.json")
	require.NoError(t, os.WriteFile(path, []byte(goldenSpec), 0o600))

	g := newGeneratedCatalogFromSpec(t, path)
	// source.spec 以外は決定的な入力なので、ここだけ差し替えて golden と比較する。
	g.Source.Spec = path

	var buf bytes.Buffer
	require.NoError(t, oastomcptool.WriteGeneratedCatalog(&buf, g))

	want := goldenYAML(path, fmt.Sprintf("%x", sha256.Sum256([]byte(goldenSpec))))
	require.Equal(t, want, buf.String())
}

// goldenYAML pins the exact YAML text produced for goldenSpec: field order
// (version, generatedBy, source{spec,sha256,fetchedAt}, format, tools,
// spec), 2-space indent, and sorted map keys under "spec". Any drift here
// (a yaml.v3 upgrade, a struct field reorder) should show up as a diff.
func goldenYAML(path, sha256Hex string) string {
	return fmt.Sprintf(`version: 1
generatedBy: manifold test
source:
  spec: %s
  sha256: %s
  fetchedAt: "2026-09-04T00:00:00Z"
format: openapi3
tools:
  - name: createwidget
    operation: POST /widgets
    description: Create a widget
    binaryResponse: false
    inputSchema:
      properties:
        body:
          description: "Request body. JSON object with fields: {name (string, required)}"
          properties:
            name:
              _meta: {}
              description: ""
              type: string
          required:
            - name
          type: object
      required:
        - body
      type: object
  - name: getwidget
    operation: GET /widgets/{id}
    description: Get a widget
    binaryResponse: false
    inputSchema:
      properties:
        id:
          description: ""
          type: string
      required:
        - id
      type: object
spec:
  info:
    title: Widget API
    version: 1.0.0
  openapi: 3.0.0
  paths:
    /widgets:
      post:
        operationId: createWidget
        requestBody:
          content:
            application/json:
              schema:
                properties:
                  name:
                    type: string
                required:
                  - name
                type: object
          required: true
        responses:
          "200":
            description: ok
        summary: Create a widget
    /widgets/{id}:
      get:
        operationId: getWidget
        parameters:
          - in: path
            name: id
            required: true
            schema:
              type: string
        responses:
          "200":
            description: ok
        summary: Get a widget
`, path, sha256Hex)
}

// httpRefPattern matches a "$ref" YAML value pointing at an http(s) URL —
// used to assert that a generated catalog's internalized spec never keeps
// an external reference.
var httpRefPattern = regexp.MustCompile(`\$ref:\s*['"]?https?://`)

// --- External $ref internalization ---

// TestGeneratedCatalog_ExternalRefInternalization serves a main spec and a
// separate schemas document from httptest, with the main spec referencing
// the separate document by an external $ref. It builds a generated catalog
// from that live source, closes the httptest server (so nothing after this
// point can reach the network), writes the catalog to a file, and checks
// that LoadGeneratedSpecSource / BuildCatalog on that file reproduce the
// exact same tool definitions as the live build did — proving the external
// $ref was internalized rather than merely deferred.
func TestGeneratedCatalog_ExternalRefInternalization(t *testing.T) {
	t.Setenv("TEST", "true") // client.HTTPClient() が httptest (127.0.0.1) を許可するために必要

	const schemasDoc = `{
  "components": {
    "schemas": {
      "Widget": {
        "type": "object",
        "properties": {"name": {"type": "string"}}
      }
    }
  }
}`

	var mainDocFn func() string
	mux := http.NewServeMux()
	mux.HandleFunc("/schemas.json", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(schemasDoc))
	})
	mux.HandleFunc("/openapi.json", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(mainDocFn()))
	})
	srv := httptest.NewServer(mux)
	mainDocFn = func() string {
		return fmt.Sprintf(`{
  "openapi": "3.0.0",
  "info": {"title": "Widget API", "version": "1.0.0"},
  "paths": {
    "/widgets/{id}": {
      "get": {
        "operationId": "getWidget",
        "parameters": [
          {"name": "id", "in": "path", "required": true, "schema": {"type": "string"}}
        ],
        "responses": {
          "200": {
            "description": "ok",
            "content": {
              "application/json": {
                "schema": {"$ref": "%s/schemas.json#/components/schemas/Widget"}
              }
            }
          }
        }
      }
    }
  }
}`, srv.URL)
	}

	source, err := oastomcptool.LoadSpecSource(t.Context(), srv.URL+"/openapi.json")
	require.NoError(t, err)

	liveRegistry, err := BuildCatalog(t.Context(), &http.Client{}, source, srv.URL, nil)
	require.NoError(t, err)
	liveDefs := liveRegistry.Definitions()
	require.Len(t, liveDefs, 1)

	g, err := oastomcptool.NewGeneratedCatalog(
		t.Context(), source, GeneratedTools(liveDefs), "manifold test", time.Now(),
	)
	require.NoError(t, err)

	var buf bytes.Buffer
	require.NoError(t, oastomcptool.WriteGeneratedCatalog(&buf, g))
	require.False(
		t, httpRefPattern.MatchString(buf.String()),
		"generated YAML must not keep an external $ref:\n%s", buf.String(),
	)

	srv.Close() // 以降ネットワークには一切アクセスできない

	path := filepath.Join(t.TempDir(), "generated.yaml")
	require.NoError(t, os.WriteFile(path, buf.Bytes(), 0o600))

	loadedSource, catalog, err := oastomcptool.LoadGeneratedSpecSource(t.Context(), path)
	require.NoError(t, err)

	loadedRegistry, err := BuildCatalog(t.Context(), &http.Client{}, loadedSource, srv.URL, nil)
	require.NoError(t, err)
	require.Equal(t, liveDefs, loadedRegistry.Definitions())
	require.NoError(t, VerifyGeneratedTools(loadedRegistry, catalog))
}

// --- VerifyGeneratedTools ---

func verifyTestRegistry(t *testing.T) *MCPToolRegistry {
	t.Helper()
	path := filepath.Join(t.TempDir(), "openapi.json")
	require.NoError(t, os.WriteFile(path, []byte(goldenSpec), 0o600))
	source, err := oastomcptool.LoadSpecSource(t.Context(), path)
	require.NoError(t, err)
	registry, err := BuildCatalog(
		t.Context(), &http.Client{}, source, "https://api.example.com", nil,
	)
	require.NoError(t, err)
	return registry
}

// TestGeneratedToolsFile_Exclude_RoundTrip pins that a file generated with
// tools.exclude loads back cleanly with the same exclude list, and that
// changing it makes the file stale rather than silently exposing (or
// hiding) a tool.
func TestGeneratedToolsFile_Exclude_RoundTrip(t *testing.T) {
	specPath := filepath.Join(t.TempDir(), "openapi.json")
	require.NoError(t, os.WriteFile(specPath, []byte(goldenSpec), 0o600))
	source, err := oastomcptool.LoadSpecSource(t.Context(), specPath)
	require.NoError(t, err)

	exclude := WithExcludeTools([]string{"createWidget"})
	registry, err := BuildCatalog(
		t.Context(), &http.Client{}, source, "https://api.example.com", nil, exclude,
	)
	require.NoError(t, err)
	tools := GeneratedTools(registry.Definitions())
	require.Len(t, tools, 1)
	require.Equal(t, "getwidget", tools[0].Name)

	g, err := oastomcptool.NewGeneratedCatalog(
		t.Context(), source, tools, "manifold test", time.Now(),
	)
	require.NoError(t, err)
	genPath := filepath.Join(t.TempDir(), "generated.yaml")
	f, err := os.Create(genPath)
	require.NoError(t, err)
	require.NoError(t, oastomcptool.WriteGeneratedCatalog(f, g))
	require.NoError(t, f.Close())

	// 同じ除外設定で読み戻せば検証を通り、除外した operation は無いまま。
	loaded, err := RegisterOpenAPI(
		t.Context(), "", "https://api.example.com", nil,
		WithGeneratedToolsFile(genPath), exclude,
	)
	require.NoError(t, err)
	require.Nil(t, findTool(t, loaded, "createwidget"))
	require.NotNil(t, findTool(t, loaded, "getwidget"))

	// 除外を外すと、埋め込み spec から再構築したカタログに createwidget が
	// 現れて生成物と食い違うので stale 扱いになる。
	_, err = RegisterOpenAPI(
		t.Context(), "", "https://api.example.com", nil, WithGeneratedToolsFile(genPath),
	)
	require.Error(t, err)
	require.ErrorContains(t, err, `"createwidget"`)
	require.ErrorContains(t, err, "missing from generated file")
}

func TestVerifyGeneratedTools_Matching(t *testing.T) {
	registry := verifyTestRegistry(t)
	g := &oastomcptool.GeneratedCatalog{Tools: GeneratedTools(registry.Definitions())}
	require.NoError(t, VerifyGeneratedTools(registry, g))
}

func TestVerifyGeneratedTools_ChangedDescription(t *testing.T) {
	registry := verifyTestRegistry(t)
	tools := GeneratedTools(registry.Definitions())
	for i := range tools {
		if tools[i].Name == "getwidget" {
			tools[i].Description = "stale description"
		}
	}
	err := VerifyGeneratedTools(registry, &oastomcptool.GeneratedCatalog{Tools: tools})
	require.Error(t, err)
	require.ErrorContains(t, err, `"getwidget"`)
	require.ErrorContains(t, err, "description differs")
}

func TestVerifyGeneratedTools_ChangedInputSchema(t *testing.T) {
	registry := verifyTestRegistry(t)
	tools := GeneratedTools(registry.Definitions())
	for i := range tools {
		if tools[i].Name == "getwidget" {
			tools[i].InputSchema = map[string]any{"type": "object", "properties": map[string]any{}}
		}
	}
	err := VerifyGeneratedTools(registry, &oastomcptool.GeneratedCatalog{Tools: tools})
	require.Error(t, err)
	require.ErrorContains(t, err, `"getwidget"`)
	require.ErrorContains(t, err, "inputSchema differs")
}

func TestVerifyGeneratedTools_MissingFromGeneratedFile(t *testing.T) {
	registry := verifyTestRegistry(t)
	tools := GeneratedTools(registry.Definitions())
	// "createwidget" を生成物の tools から落とし、spec 側にしか無い状態にする。
	trimmed := tools[:0]
	for _, tool := range tools {
		if tool.Name != "createwidget" {
			trimmed = append(trimmed, tool)
		}
	}
	err := VerifyGeneratedTools(registry, &oastomcptool.GeneratedCatalog{Tools: trimmed})
	require.Error(t, err)
	require.ErrorContains(t, err, `"createwidget"`)
	require.ErrorContains(t, err, "missing from generated file")
}

func TestVerifyGeneratedTools_ExtraToolNotProducedBySpec(t *testing.T) {
	registry := verifyTestRegistry(t)
	tools := GeneratedTools(registry.Definitions())
	tools = append(tools, oastomcptool.GeneratedTool{
		Name: "deletedwidget", Operation: "DELETE /widgets/{id}",
	})
	err := VerifyGeneratedTools(registry, &oastomcptool.GeneratedCatalog{Tools: tools})
	require.Error(t, err)
	require.ErrorContains(t, err, `"deletedwidget"`)
	require.ErrorContains(t, err, "not produced by spec")
}

func TestVerifyGeneratedTools_DuplicateToolName(t *testing.T) {
	registry := verifyTestRegistry(t)
	tools := GeneratedTools(registry.Definitions())
	// "getwidget" をもう一つ同名で追加し、手編集で二重登録された生成物を模す。
	var dup oastomcptool.GeneratedTool
	for _, tool := range tools {
		if tool.Name == "getwidget" {
			dup = tool
			break
		}
	}
	tools = append(tools, dup)
	err := VerifyGeneratedTools(registry, &oastomcptool.GeneratedCatalog{Tools: tools})
	require.Error(t, err)
	require.ErrorContains(t, err, `"getwidget"`)
	require.ErrorContains(t, err, "duplicate tool")
}

// --- DiffGeneratedTools ---

func TestDiffGeneratedTools_Identical_Empty(t *testing.T) {
	tools := []oastomcptool.GeneratedTool{
		{
			Name: "getwidget", Operation: "GET /widgets/{id}", Description: "Get a widget",
			InputSchema: map[string]any{"type": "object"},
		},
		{Name: "createwidget", Operation: "POST /widgets", Description: "Create a widget"},
	}
	diff := DiffGeneratedTools(tools, slices.Clone(tools))
	require.True(t, diff.Empty())
	require.Empty(t, diff.Added)
	require.Empty(t, diff.Removed)
	require.Empty(t, diff.Changed)
}

func TestDiffGeneratedTools_Added(t *testing.T) {
	current := []oastomcptool.GeneratedTool{{Name: "getwidget", Operation: "GET /widgets/{id}"}}
	next := []oastomcptool.GeneratedTool{
		{Name: "getwidget", Operation: "GET /widgets/{id}"},
		{Name: "createwidget", Operation: "POST /widgets"},
	}
	diff := DiffGeneratedTools(current, next)
	require.False(t, diff.Empty())
	require.Empty(t, diff.Removed)
	require.Empty(t, diff.Changed)
	require.Len(t, diff.Added, 1)
	require.Equal(t, "createwidget", diff.Added[0].Name)
	require.Equal(t, "POST /widgets", diff.Added[0].Operation)
}

func TestDiffGeneratedTools_Removed(t *testing.T) {
	current := []oastomcptool.GeneratedTool{
		{Name: "getwidget", Operation: "GET /widgets/{id}"},
		{Name: "deletewidget", Operation: "DELETE /widgets/{id}"},
	}
	next := []oastomcptool.GeneratedTool{{Name: "getwidget", Operation: "GET /widgets/{id}"}}
	diff := DiffGeneratedTools(current, next)
	require.False(t, diff.Empty())
	require.Empty(t, diff.Added)
	require.Empty(t, diff.Changed)
	require.Len(t, diff.Removed, 1)
	require.Equal(t, "deletewidget", diff.Removed[0].Name)
	require.Equal(t, "DELETE /widgets/{id}", diff.Removed[0].Operation)
}

func TestDiffGeneratedTools_Changed_EachFieldKind(t *testing.T) {
	current := []oastomcptool.GeneratedTool{
		{
			Name: "operationchanged", Operation: "GET /widgets/{id}", Description: "same",
			InputSchema: map[string]any{"type": "object"},
		},
		{
			Name: "descriptionchanged", Operation: "GET /widgets", Description: "old description",
			InputSchema: map[string]any{"type": "object"},
		},
		{
			Name: "binarychanged", Operation: "GET /widgets/download", Description: "same",
			BinaryResponse: false,
		},
		{
			Name: "schemachanged", Operation: "POST /widgets", Description: "same",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name: "multiplechanged", Operation: "GET /old", Description: "old",
			InputSchema: map[string]any{"type": "object"},
		},
	}
	next := []oastomcptool.GeneratedTool{
		{
			Name: "operationchanged", Operation: "GET /widgets/{widgetId}", Description: "same",
			InputSchema: map[string]any{"type": "object"},
		},
		{
			Name: "descriptionchanged", Operation: "GET /widgets", Description: "new description",
			InputSchema: map[string]any{"type": "object"},
		},
		{
			Name: "binarychanged", Operation: "GET /widgets/download", Description: "same",
			BinaryResponse: true,
		},
		{
			Name: "schemachanged", Operation: "POST /widgets", Description: "same",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name": map[string]any{"type": "string"},
				},
			},
		},
		{
			Name: "multiplechanged", Operation: "GET /new", Description: "new",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
	}

	diff := DiffGeneratedTools(current, next)
	require.False(t, diff.Empty())
	require.Empty(t, diff.Added)
	require.Empty(t, diff.Removed)
	require.Len(t, diff.Changed, 5)

	byName := make(map[string]GeneratedToolChange, len(diff.Changed))
	for _, c := range diff.Changed {
		byName[c.Name] = c
	}
	require.Equal(t, []string{"operation"}, byName["operationchanged"].Fields)
	require.Equal(t, []string{"description"}, byName["descriptionchanged"].Fields)
	require.Equal(t, []string{"binaryResponse"}, byName["binarychanged"].Fields)
	require.Equal(t, []string{"inputSchema"}, byName["schemachanged"].Fields)
	require.Equal(
		t, []string{"operation", "description", "inputSchema"}, byName["multiplechanged"].Fields,
	)
}

func TestDiffGeneratedTools_InputSchema_NumericTypeMismatchIsNotAChange(t *testing.T) {
	// YAML decodes small integers as int; encoding/json decodes them as
	// float64. EqualAsJSON (canonical JSON) must treat these as equal.
	current := []oastomcptool.GeneratedTool{
		{Name: "t", InputSchema: map[string]any{"minimum": int(1)}},
	}
	next := []oastomcptool.GeneratedTool{
		{Name: "t", InputSchema: map[string]any{"minimum": float64(1)}},
	}
	diff := DiffGeneratedTools(current, next)
	require.True(t, diff.Empty())
}

// 実物に近い Petstore fixture で「生成 → 書き出し → tools.file から起動」を往復させ、
// 突き合わせが通ることを確認する。required の順序が map 走査に依存していた頃は
// ここが確率的に失敗していたため、複数回繰り返す。
func TestGeneratedCatalog_RoundTrip_PetstoreFixture(t *testing.T) {
	for range 5 {
		src, err := oastomcptool.LoadSpecSource(t.Context(), "fixtures/petstore_oas.json")
		require.NoError(t, err)
		reg, err := BuildCatalog(t.Context(), &http.Client{}, src, "http://backend", nil)
		require.NoError(t, err)

		g, err := oastomcptool.NewGeneratedCatalog(
			t.Context(), src, GeneratedTools(reg.Definitions()), "manifold test", time.Time{},
		)
		require.NoError(t, err)
		var buf bytes.Buffer
		require.NoError(t, oastomcptool.WriteGeneratedCatalog(&buf, g))
		path := filepath.Join(t.TempDir(), "petstore.yaml")
		require.NoError(t, os.WriteFile(path, buf.Bytes(), 0o600))

		reg2, err := RegisterOpenAPI(
			t.Context(), "unused", "http://backend", nil, WithGeneratedToolsFile(path),
		)
		require.NoError(t, err)
		require.Equal(t, len(reg.Definitions()), len(reg2.Definitions()))
	}
}

// writeGoldenToolsFile は goldenSpec のカタログを opts で構築し、mutate でツールを
// 書き換えたうえで tools.file として書き出す。
func writeGoldenToolsFile(
	t *testing.T,
	mutate func([]oastomcptool.GeneratedTool),
	opts ...RegisterOpenAPIOption,
) string {
	t.Helper()
	return writeToolsFileForSpec(t, goldenSpec, mutate, opts...)
}

// writeToolsFileForSpec は writeGoldenToolsFile と同じことを spec に対して行う。
func writeToolsFileForSpec(
	t *testing.T,
	spec string,
	mutate func([]oastomcptool.GeneratedTool),
	opts ...RegisterOpenAPIOption,
) string {
	t.Helper()
	specPath := filepath.Join(t.TempDir(), "openapi.json")
	require.NoError(t, os.WriteFile(specPath, []byte(spec), 0o600))
	source, err := oastomcptool.LoadSpecSource(t.Context(), specPath)
	require.NoError(t, err)
	registry, err := BuildCatalog(
		t.Context(), &http.Client{}, source, "https://api.example.com", nil, opts...,
	)
	require.NoError(t, err)
	tools := GeneratedTools(registry.Definitions())
	if mutate != nil {
		mutate(tools)
	}
	g, err := oastomcptool.NewGeneratedCatalog(
		t.Context(), source, tools, "manifold test", time.Now(),
	)
	require.NoError(t, err)
	genPath := filepath.Join(t.TempDir(), "generated.yaml")
	f, err := os.Create(genPath)
	require.NoError(t, err)
	require.NoError(t, oastomcptool.WriteGeneratedCatalog(f, g))
	require.NoError(t, f.Close())
	return genPath
}

// TestGeneratedToolsFile_GeneratedWithoutExclude_StillLoads は、"openapi generate" が
// tools.exclude を適用しなかったリリースからのアップグレードを固定する。除外対象を
// 含む tools.file でも起動を止めず、除外対象はカタログに入れないこと。
func TestGeneratedToolsFile_GeneratedWithoutExclude_StillLoads(t *testing.T) {
	genPath := writeGoldenToolsFile(t, nil)

	loaded, err := RegisterOpenAPI(
		t.Context(), "", "https://api.example.com", nil,
		WithGeneratedToolsFile(genPath), WithExcludeTools([]string{"createWidget"}),
	)
	require.NoError(t, err)
	require.Nil(t, findTool(t, loaded, "createwidget"))
	require.NotNil(t, findTool(t, loaded, "getwidget"))
}

const pathLevelParamsSpec = `{
  "openapi": "3.0.3",
  "info": {"title": "t", "version": "1"},
  "servers": [{"url": "https://api.example.com"}],
  "paths": {
    "/users/{id}": {
      "parameters": [
        {"name": "id", "in": "path", "required": true, "schema": {"type": "string"}}
      ],
      "get": {"operationId": "getUser", "responses": {"200": {"description": "ok"}}},
      "delete": {"operationId": "deleteUser", "responses": {"200": {"description": "ok"}}}
    }
  }
}`

// 1.32.x までの "openapi generate" は、パスに書かれた parameters を読まなかった。その tools.file でも
// 起動を止めず、パラメータのあるツールを配信する。
func TestGeneratedToolsFile_GeneratedWithoutPathLevelParameters_StillLoads(t *testing.T) {
	for _, tt := range []struct {
		name      string
		generated []RegisterOpenAPIOption
		exclude   []string
	}{
		{name: "same options"},
		{name: "exclude applied", generated: []RegisterOpenAPIOption{
			WithExcludeTools([]string{"deleteUser"}),
		}, exclude: []string{"deleteUser"}},
		{name: "exclude not applied", exclude: []string{"deleteUser"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			genPath := writeToolsFileForSpec(t, pathLevelParamsSpec, nil,
				append(tt.generated, withLegacyParameters())...)
			loaded, err := RegisterOpenAPI(
				t.Context(), "", "https://api.example.com", nil,
				WithGeneratedToolsFile(genPath), WithExcludeTools(tt.exclude),
			)
			require.NoError(t, err)
			tool := findTool(t, loaded, "getuser")
			require.NotNil(t, tool)
			schema, ok := tool.tool.InputSchema.(map[string]any)
			require.True(t, ok)
			require.Contains(t, schema["properties"], "id")
			require.Equal(t, []string{"id"}, schema["required"])
			require.Equal(t, len(tt.exclude) == 0, findTool(t, loaded, "deleteuser") != nil)
		})
	}

	t.Run("otherwise stale is rejected", func(t *testing.T) {
		genPath := writeToolsFileForSpec(t, pathLevelParamsSpec,
			func(tools []oastomcptool.GeneratedTool) { tools[0].Description = "stale" },
			withLegacyParameters())
		_, err := RegisterOpenAPI(
			t.Context(), "", "https://api.example.com", nil, WithGeneratedToolsFile(genPath),
		)
		require.ErrorContains(t, err, "generated tools are stale")
	})
}

// 1.32.x までの "openapi generate" は、"+json" などのリクエストボディを読まなかった。その tools.file でも
// 起動を止めず、ボディのあるツールを配信する。
func TestGeneratedToolsFile_GeneratedWithoutJSONSuffixBody_StillLoads(t *testing.T) {
	const spec = `{
  "openapi": "3.0.3",
  "info": {"title": "t", "version": "1"},
  "servers": [{"url": "https://api.example.com"}],
  "paths": {"/users": {"post": {
    "operationId": "createUser",
    "requestBody": {"content": {"application/vnd.api+json": {"schema": {
      "type": "object", "properties": {"name": {"type": "string"}}
    }}}},
    "responses": {"200": {"description": "ok"}}
  }}}
}`
	genPath := writeToolsFileForSpec(t, spec, func(tools []oastomcptool.GeneratedTool) {
		require.Empty(t, tools[0].InputSchema["properties"])
	}, withLegacyParameters())
	loaded, err := RegisterOpenAPI(
		t.Context(), "", "https://api.example.com", nil, WithGeneratedToolsFile(genPath),
	)
	require.NoError(t, err)
	tool := findTool(t, loaded, "createuser")
	require.NotNil(t, tool)
	schema, ok := tool.tool.InputSchema.(map[string]any)
	require.True(t, ok)
	require.Contains(t, schema["properties"], "body")
}

// "body" という名前のパラメータがあれば、1.32.x までと同じく、ツールの引数 body はパラメータだけを指す。
func TestRegisterOpenAPI_BodyParameter_IsNotShadowedByRequestBody(t *testing.T) {
	const spec = `{
  "openapi": "3.0.3",
  "info": {"title": "t", "version": "1"},
  "servers": [{"url": "https://api.example.com"}],
  "paths": {"/users": {
    "parameters": [{"name": "body", "in": "query", "schema": {"type": "string"}}],
    "post": {
      "operationId": "createUser",
      "requestBody": {"content": {"application/vnd.api+json": {"schema": {
        "type": "object", "properties": {"name": {"type": "string"}}
      }}}},
      "responses": {"200": {"description": "ok"}}
    }
  }}
}`
	specPath := filepath.Join(t.TempDir(), "openapi.json")
	require.NoError(t, os.WriteFile(specPath, []byte(spec), 0o600))
	loaded, err := RegisterOpenAPI(t.Context(), specPath, "https://api.example.com", nil)
	require.NoError(t, err)
	tool := findTool(t, loaded, "createuser")
	require.NotNil(t, tool)
	schema, ok := tool.tool.InputSchema.(map[string]any)
	require.True(t, ok)
	properties, ok := schema["properties"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "string", properties["body"].(map[string]any)["type"])
}

const unsentHeadersOpenAPISpec = `{
  "openapi": "3.0.3",
  "info": {"title": "t", "version": "1"},
  "servers": [{"url": "https://api.example.com"}],
  "paths": {"/users": {
    "parameters": [
      {"name": "authorization", "in": "header", "required": true, "schema": {"type": "string"}}
    ],
    "get": {
      "operationId": "listUsers",
      "parameters": [
        {"name": "Accept", "in": "header", "required": true, "schema": {"type": "string"}},
        {"name": "X-Tenant", "in": "header", "required": true, "schema": {"type": "string"}}
      ],
      "responses": {"200": {"description": "ok"}}
    }
  }}
}`

const unsentHeadersSwaggerSpec = `{
  "swagger": "2.0",
  "info": {"title": "t", "version": "1"},
  "host": "api.example.com",
  "schemes": ["https"],
  "parameters": {
    "auth": {"name": "authorization", "in": "header", "required": true, "type": "string"}
  },
  "paths": {"/users": {
    "parameters": [{"$ref": "#/parameters/auth"}],
    "get": {
      "operationId": "listUsers",
      "parameters": [
        {"name": "Accept", "in": "header", "required": true, "type": "string"},
        {"name": "X-Tenant", "in": "header", "required": true, "type": "string"}
      ],
      "responses": {"200": {"description": "ok"}}
    }
  }}
}`

// 送らないヘッダーは引数として公開しない。1.32.x までは公開していたので、そのときに生成した
// tools.file も読める。
func TestUnsentHeaderParameters_AreNotInInputSchema(t *testing.T) {
	for name, spec := range map[string]string{
		"openapi 3": unsentHeadersOpenAPISpec, "swagger 2": unsentHeadersSwaggerSpec,
	} {
		for source, opts := range map[string][]RegisterOpenAPIOption{
			"current tools.file": nil,
			"older tools.file":   {withLegacyParameters()},
		} {
			t.Run(name+"/"+source, func(t *testing.T) {
				genPath := writeToolsFileForSpec(t, spec, nil, opts...)
				raw, err := os.ReadFile(genPath)
				require.NoError(t, err)
				generated, err := oastomcptool.ReadGeneratedCatalog(bytes.NewReader(raw))
				require.NoError(t, err)
				_, listed := generated.Tools[0].InputSchema["properties"].(map[string]any)["Accept"]
				require.Equal(t, opts != nil, listed)

				loaded, err := RegisterOpenAPI(
					t.Context(), "", "https://api.example.com", nil,
					WithGeneratedToolsFile(genPath),
				)
				require.NoError(t, err)
				schema, ok := findTool(t, loaded, "listusers").tool.InputSchema.(map[string]any)
				require.True(t, ok)
				require.Equal(t, []string{"X-Tenant"}, schema["required"])
				require.Len(t, schema["properties"], 1)
			})
		}
	}
}

// 許容するのは tools.exclude による差分だけ。それ以外の理由で古いファイルは
// 引き続き拒否する。
func TestGeneratedToolsFile_GeneratedWithoutExclude_OtherwiseStale_Rejected(t *testing.T) {
	genPath := writeGoldenToolsFile(t, func(tools []oastomcptool.GeneratedTool) {
		for i := range tools {
			if tools[i].Name == "getwidget" {
				tools[i].Description = "stale description"
			}
		}
	})

	_, err := RegisterOpenAPI(
		t.Context(), "", "https://api.example.com", nil,
		WithGeneratedToolsFile(genPath), WithExcludeTools([]string{"createWidget"}),
	)
	require.Error(t, err)
	require.ErrorContains(t, err, "generated tools are stale")
}

// 配信するツール（除外後の registry）は、ファイル側の同名ツールと一致していなければならない。
// ファイルにだけあるツール（除外対象）は無視する。
func TestVerifyServedTools(t *testing.T) {
	registry := verifyTestRegistry(t)
	tools := GeneratedTools(registry.Definitions())

	withExtra := append(slices.Clone(tools), oastomcptool.GeneratedTool{
		Name: "excludedtool", Operation: "DELETE /widgets/{id}",
	})
	require.NoError(
		t,
		verifyServedTools(registry, &oastomcptool.GeneratedCatalog{Tools: withExtra}),
	)

	mismatched := slices.Clone(tools)
	for i := range mismatched {
		if mismatched[i].Name == "getwidget" {
			mismatched[i].Operation = "DELETE /widgets/{id}"
		}
	}
	err := verifyServedTools(registry, &oastomcptool.GeneratedCatalog{Tools: mismatched})
	require.ErrorContains(t, err, `"getwidget" operation differs`)

	missing := slices.DeleteFunc(slices.Clone(tools), func(gt oastomcptool.GeneratedTool) bool {
		return gt.Name == "getwidget"
	})
	err = verifyServedTools(registry, &oastomcptool.GeneratedCatalog{Tools: missing})
	require.ErrorContains(t, err, `"getwidget" missing from generated file`)
}

// swagger2EdgeSpec exercises the parts of a Swagger 2.x document that are
// easiest to lose in the generated file's JSON → YAML → JSON round trip:
// a boolean "required" on a property schema (dropped by normalization),
// numeric defaults / enums, vendor extensions, type: file form parameters,
// a shared #/parameters/ ref, allOf over #/definitions/ and a binary
// response.
const swagger2EdgeSpec = `{
  "swagger": "2.0",
  "info": {"title": "Legacy API", "version": "1.0.0"},
  "host": "legacy.example.com",
  "basePath": "/v1",
  "schemes": ["https"],
  "x-api-owner": "team-legacy",
  "parameters": {
    "Limit": {"name": "limit", "in": "query", "type": "integer", "default": 10, "maximum": 100}
  },
  "definitions": {
    "Base": {
      "type": "object",
      "properties": {"id": {"type": "integer", "format": "int64", "required": true}}
    },
    "Item": {
      "allOf": [
        {"$ref": "#/definitions/Base"},
        {
          "type": "object",
          "required": ["name"],
          "properties": {
            "name": {"type": "string"},
            "ratio": {"type": "number", "default": 1.5},
            "level": {"type": "integer", "enum": [1, 2, 3]}
          }
        }
      ]
    }
  },
  "paths": {
    "/items": {
      "get": {
        "operationId": "listItems",
        "summary": "List items",
        "parameters": [{"$ref": "#/parameters/Limit"}],
        "x-mcp": {"annotations": {"title": "List all items", "idempotentHint": true}},
        "responses": {"200": {"description": "ok", "schema": {"type": "array", "items": {"$ref": "#/definitions/Item"}}}}
      },
      "post": {
        "operationId": "createItem",
        "parameters": [{"name": "body", "in": "body", "required": true, "schema": {"$ref": "#/definitions/Item"}}],
        "responses": {"201": {"description": "created"}}
      }
    },
    "/items/{id}/image": {
      "parameters": [{"name": "id", "in": "path", "required": true, "type": "integer"}],
      "post": {
        "operationId": "uploadImage",
        "consumes": ["multipart/form-data"],
        "parameters": [
          {"name": "file", "in": "formData", "required": true, "type": "file"},
          {"name": "caption", "in": "formData", "type": "string"}
        ],
        "responses": {"200": {"description": "ok"}}
      },
      "get": {
        "operationId": "downloadImage",
        "produces": ["image/png"],
        "responses": {"200": {"description": "ok", "schema": {"type": "file"}}}
      }
    }
  }
}`

// writeGeneratedCatalogFile builds the generated tools file for the spec at
// specPath (as "manifold openapi generate" does) and writes it to a temp
// file, returning its path.
func writeGeneratedCatalogFile(t *testing.T, specPath string) string {
	t.Helper()
	source, err := oastomcptool.LoadSpecSource(t.Context(), specPath)
	require.NoError(t, err)
	registry, err := BuildCatalog(t.Context(), &http.Client{}, source, "", nil)
	require.NoError(t, err)
	g, err := oastomcptool.NewGeneratedCatalog(
		t.Context(), source, GeneratedTools(registry.Definitions()), "manifold test", time.Now(),
	)
	require.NoError(t, err)

	genPath := filepath.Join(t.TempDir(), "generated.yaml")
	f, err := os.Create(genPath)
	require.NoError(t, err)
	require.NoError(t, oastomcptool.WriteGeneratedCatalog(f, g))
	require.NoError(t, f.Close())
	return genPath
}

// TestGeneratedToolsFile_Swagger2_ServesSameToolsAsSpec pins that a tools.file
// generated from a Swagger 2.x spec passes the startup check and serves
// exactly the tools (and base URL) the gateway builds from the spec itself.
func TestGeneratedToolsFile_Swagger2_ServesSameToolsAsSpec(t *testing.T) {
	edgePath := filepath.Join(t.TempDir(), "swagger.json")
	require.NoError(t, os.WriteFile(edgePath, []byte(swagger2EdgeSpec), 0o600))

	for name, specPath := range map[string]string{
		"petstore fixture": "fixtures/petstore_swagger.json",
		"edge cases":       edgePath,
	} {
		t.Run(name, func(t *testing.T) {
			fromSpec, err := RegisterOpenAPI(t.Context(), specPath, "", nil)
			require.NoError(t, err)

			genPath := writeGeneratedCatalogFile(t, specPath)
			raw, err := os.ReadFile(genPath)
			require.NoError(t, err)
			require.Contains(t, string(raw), "format: swagger2")

			fromFile, err := RegisterOpenAPI(
				t.Context(), "unused", "", nil, WithGeneratedToolsFile(genPath),
			)
			require.NoError(t, err, "a freshly generated swagger2 file must pass the startup check")

			require.Equal(t, fromSpec.BaseURL(), fromFile.BaseURL())
			// handler 以外（annotations・_meta・binaryFields・summary など）がすべて一致する。
			require.Equal(t, comparableTools(fromSpec), comparableTools(fromFile))
		})
	}

	// edge cases の x-mcp.annotations が生成ファイル経由でも効いている。
	genPath := writeGeneratedCatalogFile(t, edgePath)
	fromFile, err := RegisterOpenAPI(
		t.Context(),
		"unused",
		"",
		nil,
		WithGeneratedToolsFile(genPath),
	)
	require.NoError(t, err)
	tool := findTool(t, fromFile, "listitems")
	require.NotNil(t, tool)
	require.NotNil(t, tool.tool.Annotations)
	require.Equal(t, "List all items", tool.tool.Annotations.Title)
	require.True(t, tool.tool.Annotations.IdempotentHint)
	require.Equal(t, "https://legacy.example.com/v1", fromFile.BaseURL())
}

// comparableTools returns r's tools with the handler (a func, which never
// compares equal) cleared.
func comparableTools(r *MCPToolRegistry) []Tool {
	tools := r.ListTools()
	for i := range tools {
		tools[i].handler = nil
	}
	return tools
}

// TestGeneratedToolsFile_Swagger2_StaleDetected pins that editing the tools
// section of a swagger2 file is caught at startup, as for openapi3.
func TestGeneratedToolsFile_Swagger2_StaleDetected(t *testing.T) {
	specPath := filepath.Join(t.TempDir(), "swagger.json")
	require.NoError(t, os.WriteFile(specPath, []byte(swagger2EdgeSpec), 0o600))
	genPath := writeGeneratedCatalogFile(t, specPath)

	raw, err := os.ReadFile(genPath)
	require.NoError(t, err)
	edited := bytes.Replace(
		raw,
		[]byte("description: List items"),
		[]byte("description: edited"),
		1,
	)
	require.NotEqual(t, raw, edited)
	require.NoError(t, os.WriteFile(genPath, edited, 0o600))

	_, err = RegisterOpenAPI(t.Context(), "unused", "", nil, WithGeneratedToolsFile(genPath))
	require.Error(t, err)
	require.ErrorContains(t, err, "generated tools are stale")
	require.ErrorContains(t, err, `"listitems"`)
}
