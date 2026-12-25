package mcpsrv

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/stretchr/testify/require"
)

func TestRegisterOpenAPI(t *testing.T) {
	r, err := RegisterOpenAPI(t.Context(), "fixtures/petstore_oas.json", "", nil)
	require.NoError(t, err)
	require.NotNil(t, r)

	// OAS3 fixture には 19 オペレーションが定義されている
	tools := r.ListTools()
	require.Len(t, tools, 19)
}

func TestRegisterSwagger(t *testing.T) {
	r, err := RegisterOpenAPI(t.Context(), "fixtures/petstore_swagger.json", "", nil)
	require.NoError(t, err)
	require.NotNil(t, r)

	// Swagger fixture には 20 オペレーションが定義されている
	tools := r.ListTools()
	require.Len(t, tools, 20)
}

func TestRegisterOpenAPI_Error_InvalidPath(t *testing.T) {
	_, err := RegisterOpenAPI(t.Context(), "fixtures/nonexistent.json", "", nil)
	require.Error(t, err)
}

func TestRegisterSwagger_Error_InvalidPath(t *testing.T) {
	_, err := RegisterOpenAPI(t.Context(), "fixtures/nonexistent_swagger.json", "", nil)
	require.Error(t, err)
}

func TestRegisterOpenAPI_ToolNaming(t *testing.T) {
	r, err := RegisterOpenAPI(t.Context(), "fixtures/petstore_oas.json", "", nil)
	require.NoError(t, err)

	// operationId を小文字化したものがツール名になる
	cases := []string{
		"updatepet",
		"addpet",
		"findpetsbystatus",
		"findpetsbytags",
		"getpetbyid",
		"updatepetwithform",
		"deletepet",
		"uploadfile",
		"getinventory",
		"placeorder",
		"getorderbyid",
		"deleteorder",
		"createuser",
		"createuserswithlistinput",
		"loginuser",
		"logoutuser",
		"getuserbyname",
		"updateuser",
		"deleteuser",
	}
	for _, name := range cases {
		t.Run(name, func(t *testing.T) {
			tool := findTool(t, r, name)
			require.NotNil(t, tool, "tool %q should be registered", name)
			require.Equal(t, name, tool.tool.Name)
		})
	}
}

func TestRegisterSwagger_ToolNaming(t *testing.T) {
	r, err := RegisterOpenAPI(t.Context(), "fixtures/petstore_swagger.json", "", nil)
	require.NoError(t, err)

	cases := []string{
		"uploadfile",
		"addpet",
		"updatepet",
		"findpetsbystatus",
		"findpetsbytags",
		"getpetbyid",
		"updatepetwithform",
		"deletepet",
		"getinventory",
		"placeorder",
		"getorderbyid",
		"deleteorder",
		"createuserswithlistinput",
		"getuserbyname",
		"updateuser",
		"deleteuser",
		"loginuser",
		"logoutuser",
		"createuserswitharrayinput",
		"createuser",
	}
	for _, name := range cases {
		t.Run(name, func(t *testing.T) {
			tool := findTool(t, r, name)
			require.NotNil(t, tool, "tool %q should be registered", name)
			require.Equal(t, name, tool.tool.Name)
		})
	}
}

func TestRegisterOpenAPI_Description_UsesSummary(t *testing.T) {
	r, err := RegisterOpenAPI(t.Context(), "fixtures/petstore_oas.json", "", nil)
	require.NoError(t, err)

	cases := []struct {
		toolName    string
		wantSummary string
	}{
		{"updatepet", "Update an existing pet."},
		{"addpet", "Add a new pet to the store."},
		{"getinventory", "Returns pet inventories by status."},
		{"loginuser", "Logs user into the system."},
		{"logoutuser", "Logs out current logged in user session."},
	}
	for _, tc := range cases {
		t.Run(tc.toolName, func(t *testing.T) {
			tool := findTool(t, r, tc.toolName)
			require.NotNil(t, tool)
			require.Equal(t, tc.wantSummary, tool.tool.Description)
		})
	}
}

func TestRegisterSwagger_Description_UsesSummary(t *testing.T) {
	r, err := RegisterOpenAPI(t.Context(), "fixtures/petstore_swagger.json", "", nil)
	require.NoError(t, err)

	cases := []struct {
		toolName    string
		wantSummary string
	}{
		{"addpet", "Add a new pet to the store"},
		{"updatepet", "Update an existing pet"},
		{"getinventory", "Returns pet inventories by status"},
		{"loginuser", "Logs user into the system"},
	}
	for _, tc := range cases {
		t.Run(tc.toolName, func(t *testing.T) {
			tool := findTool(t, r, tc.toolName)
			require.NotNil(t, tool)
			require.Equal(t, tc.wantSummary, tool.tool.Description)
		})
	}
}

// TestRegisterOpenAPI_Docs_KeepsSummaryAndDescriptionVerbatim: the raw
// operation summary/description are retained separately from the derived
// MCP description, and each is "" when the spec omits it.
func TestRegisterOpenAPI_Docs_KeepsSummaryAndDescriptionVerbatim(t *testing.T) {
	r, err := RegisterOpenAPI(t.Context(), "fixtures/petstore_oas.json", "", nil)
	require.NoError(t, err)

	tool := findTool(t, r, "getpetbyid")
	require.NotNil(t, tool)
	require.Equal(t, "Find pet by ID.", tool.summary)
	require.Equal(t, "Returns a single pet.", tool.description)
}

func TestRegisterSwagger_Docs_KeepsSummaryAndDescriptionVerbatim(t *testing.T) {
	r, err := RegisterOpenAPI(t.Context(), "fixtures/petstore_swagger.json", "", nil)
	require.NoError(t, err)

	tool := findTool(t, r, "getpetbyid")
	require.NotNil(t, tool)
	require.Equal(t, "Find pet by ID", tool.summary)
	require.Equal(t, "Returns a single pet", tool.description)
}

func TestRegisterOpenAPI_Docs_EmptyWhenSpecOmitsThem(t *testing.T) {
	dir := t.TempDir()
	specPath := filepath.Join(dir, "spec.json")
	require.NoError(t, os.WriteFile(specPath, []byte(`{
  "openapi": "3.0.0",
  "info": {"title": "t", "version": "1"},
  "paths": {
    "/only-desc": {"get": {"operationId": "onlyDesc", "description": "desc only",
      "responses": {"200": {"description": "ok"}}}},
    "/none": {"get": {"operationId": "none", "responses": {"200": {"description": "ok"}}}}
  }
}`), 0o600))

	r, err := RegisterOpenAPI(t.Context(), specPath, "", nil)
	require.NoError(t, err)

	onlyDesc := findTool(t, r, "onlydesc")
	require.NotNil(t, onlyDesc)
	require.Equal(t, "", onlyDesc.summary)
	require.Equal(t, "desc only", onlyDesc.description)
	require.Equal(t, "desc only", onlyDesc.tool.Description)

	none := findTool(t, r, "none")
	require.NotNil(t, none)
	require.Equal(t, "", none.summary)
	require.Equal(t, "", none.description)
	require.Equal(t, "GET /none", none.tool.Description)
}

func TestRegisterOpenAPI_InputSchema(t *testing.T) {
	r, err := RegisterOpenAPI(t.Context(), "fixtures/petstore_oas.json", "", nil)
	require.NoError(t, err)

	// getPetById はパスパラメータ petId を持つ
	tool := findTool(t, r, "getpetbyid")
	require.NotNil(t, tool)

	schema, ok := tool.tool.InputSchema.(map[string]any)
	require.True(t, ok, "InputSchema should be map[string]any")
	require.Equal(t, "object", schema["type"])

	props, propsOk := schema["properties"].(map[string]any)
	require.True(t, propsOk, "properties should be map[string]any")
	require.Contains(t, props, "petId")
}

func TestRegisterSwagger_InputSchema(t *testing.T) {
	r, err := RegisterOpenAPI(t.Context(), "fixtures/petstore_swagger.json", "", nil)
	require.NoError(t, err)

	// getPetById はパスパラメータ petId を持つ
	tool := findTool(t, r, "getpetbyid")
	require.NotNil(t, tool)

	schema, ok := tool.tool.InputSchema.(map[string]any)
	require.True(t, ok, "InputSchema should be map[string]any")
	require.Equal(t, "object", schema["type"])

	props, propsOk := schema["properties"].(map[string]any)
	require.True(t, propsOk, "properties should be map[string]any")
	require.Contains(t, props, "petId")
}

func TestRegisterOpenAPI_Handler_NotNil(t *testing.T) {
	r, err := RegisterOpenAPI(t.Context(), "fixtures/petstore_oas.json", "", nil)
	require.NoError(t, err)

	tool := findTool(t, r, "updatepet")
	require.NotNil(t, tool)
	require.NotNil(t, tool.handler)
}

func TestRegisterOpenAPI_BaseUrl_Override(t *testing.T) {
	customBaseUrl := "https://example.com/api"
	// baseUrl を上書きしてもエラーにならず、ツールが登録されること
	r, err := RegisterOpenAPI(t.Context(), "fixtures/petstore_oas.json", customBaseUrl, nil)
	require.NoError(t, err)
	require.NotNil(t, r)

	tools := r.ListTools()
	require.Len(t, tools, 19)
}

func TestRegisterOpenAPI_SpecHash(t *testing.T) {
	raw, err := os.ReadFile("fixtures/petstore_oas.json")
	require.NoError(t, err)
	want := fmt.Sprintf("%x", sha256.Sum256(raw))

	r, err := RegisterOpenAPI(t.Context(), "fixtures/petstore_oas.json", "", nil)
	require.NoError(t, err)
	require.Equal(t, want, r.SpecHash())
}

func TestRegisterOpenAPI_SpecHash_DiffersBetweenSpecs(t *testing.T) {
	oas, err := RegisterOpenAPI(t.Context(), "fixtures/petstore_oas.json", "", nil)
	require.NoError(t, err)
	swagger, err := RegisterOpenAPI(t.Context(), "fixtures/petstore_swagger.json", "", nil)
	require.NoError(t, err)

	require.NotEqual(t, oas.SpecHash(), swagger.SpecHash())
}

func TestRegisterOpenAPI_Exclude_SkipsOperations(t *testing.T) {
	r, err := RegisterOpenAPI(
		t.Context(), "fixtures/petstore_oas.json", "", nil,
		WithExcludeTools([]string{"delete*", "getInventory"}),
	)
	require.NoError(t, err)

	// tools.exclude のパターンに一致した operation はツール自体が作られない。
	for _, name := range []string{"deletepet", "deleteorder", "deleteuser", "getinventory"} {
		require.Nil(t, findTool(t, r, name), "tool %q should be excluded", name)
	}
	for _, name := range []string{"getpetbyid", "addpet", "placeorder", "createuser"} {
		require.NotNil(t, findTool(t, r, name), "tool %q should still be registered", name)
	}
}

func TestRegisterOpenAPI_Exclude_MatchesOperationIDAndToolName(t *testing.T) {
	// operationId（大文字小文字そのまま）でも、そこから導出した小文字の
	// ツール名でも書ける。
	for _, pattern := range []string{"deletePet", "deletepet"} {
		t.Run(pattern, func(t *testing.T) {
			r, err := RegisterOpenAPI(
				t.Context(), "fixtures/petstore_oas.json", "", nil,
				WithExcludeTools([]string{pattern}),
			)
			require.NoError(t, err)
			require.Nil(t, findTool(t, r, "deletepet"))
			require.NotNil(t, findTool(t, r, "deleteorder"))
		})
	}
}

func TestRegisterOpenAPI_Exclude_ViaToolsConfig(t *testing.T) {
	r, err := RegisterOpenAPI(
		t.Context(), "fixtures/petstore_oas.json", "", nil,
		WithToolsConfig(&config.ToolsConfig{
			// include は公開時の絞り込みで、カタログ構築には影響しない
			Include: []string{"get*"},
			Exclude: []string{"uploadFile"},
		}),
	)
	require.NoError(t, err)
	require.Nil(t, findTool(t, r, "uploadfile"))
	require.NotNil(t, findTool(t, r, "getpetbyid"))
	require.NotNil(t, findTool(t, r, "addpet"))

	// nil の tools 設定は何も除外しない
	r, err = RegisterOpenAPI(
		t.Context(), "fixtures/petstore_oas.json", "", nil, WithToolsConfig(nil),
	)
	require.NoError(t, err)
	require.NotNil(t, findTool(t, r, "uploadfile"))
}

func TestRegisterSwagger_Exclude_SkipsOperations(t *testing.T) {
	r, err := RegisterOpenAPI(
		t.Context(), "fixtures/petstore_swagger.json", "", nil,
		WithExcludeTools([]string{"uploadFile", "find*"}),
	)
	require.NoError(t, err)
	for _, name := range []string{"uploadfile", "findpetsbystatus", "findpetsbytags"} {
		require.Nil(t, findTool(t, r, name), "tool %q should be excluded", name)
	}
	require.NotNil(t, findTool(t, r, "addpet"))
	require.NotNil(t, findTool(t, r, "updatepet"))
}

func TestRegisterOpenAPI_Exclude_DerivedIDWhenOperationIdMissing(t *testing.T) {
	spec := `{
  "openapi": "3.0.0",
  "info": {"title": "t", "version": "1"},
  "servers": [{"url": "https://api.example.com"}],
  "paths": {
    "/widgets": {
      "get": {"responses": {"200": {"description": "ok"}}},
      "post": {"responses": {"200": {"description": "ok"}}}
    }
  }
}`
	path := filepath.Join(t.TempDir(), "openapi.json")
	require.NoError(t, os.WriteFile(path, []byte(spec), 0o600))

	// operationId が無い operation は、ツール名の元になる "method_path" の
	// 導出 ID（= ツール名）に照合する。
	r, err := RegisterOpenAPI(
		t.Context(), path, "", nil, WithExcludeTools([]string{"get__widgets"}),
	)
	require.NoError(t, err)
	require.Nil(t, findTool(t, r, "get__widgets"))
	require.NotNil(t, findTool(t, r, "post__widgets"))
}

func TestRegisterOpenAPI_GetTool_NotFound(t *testing.T) {
	r, err := RegisterOpenAPI(t.Context(), "fixtures/petstore_oas.json", "", nil)
	require.NoError(t, err)

	tool := findTool(t, r, "nonexistenttool")
	require.Nil(t, tool)
}

// ツール名が重なる operation は、map の走査順ではなく、パスとメソッドの順で先のものを残す。
func TestBuildCatalog_ToolNameCollision_IsDeterministic(t *testing.T) {
	specs := map[string]string{
		"openapi3": `{"openapi":"3.0.3","info":{"title":"t","version":"1"},
			"servers":[{"url":"https://api.example.com"}],"paths":{
			"/a":{"get":{"operationId":"getItem","responses":{"200":{"description":"ok"}}}},
			"/b":{"delete":{"operationId":"getitem","responses":{"200":{"description":"ok"}}}}}}`,
		"swagger2": `{"swagger":"2.0","info":{"title":"t","version":"1"},
			"host":"api.example.com","paths":{
			"/a":{"get":{"operationId":"getItem","responses":{"200":{"description":"ok"}}}},
			"/b":{"delete":{"operationId":"getitem","responses":{"200":{"description":"ok"}}}}}}`,
	}
	for name, spec := range specs {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "spec.json")
			require.NoError(t, os.WriteFile(path, []byte(spec), 0o600))
			for range 30 {
				r, err := RegisterOpenAPI(t.Context(), path, "", nil)
				require.NoError(t, err)
				defs := r.Definitions()
				require.Len(t, defs, 1)
				require.Equal(t, "GET", defs[0].Method)
				require.Equal(t, []toolNameCollision{{
					tool: "getitem", operationID: "getitem", kept: "GET /a", dropped: "DELETE /b",
				}}, r.toolNameCollisions)
			}

			// 片方を除外すれば、もう片方が公開される。
			r, err := RegisterOpenAPI(
				t.Context(), path, "", nil, WithExcludeTools([]string{"getItem"}),
			)
			require.NoError(t, err)
			defs := r.Definitions()
			require.Len(t, defs, 1)
			require.Equal(t, "DELETE", defs[0].Method)
			require.Empty(t, r.toolNameCollisions)

			// ツール名と同じものを書くと、両方が除外される（docs/openapi.md に書いている）。
			r, err = RegisterOpenAPI(
				t.Context(), path, "", nil, WithExcludeTools([]string{"getitem"}),
			)
			require.NoError(t, err)
			require.Empty(t, r.Definitions())
		})
	}
}
