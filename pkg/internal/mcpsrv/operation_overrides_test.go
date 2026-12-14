package mcpsrv

import (
	"bytes"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/nonchan7720/manifold/pkg/internal/oastomcptool"
	"github.com/stretchr/testify/require"
)

func operationOverrides(overrides ...config.OperationOverride) RegisterOpenAPIOption {
	return WithToolsConfig(&config.ToolsConfig{OperationOverrides: overrides})
}

func TestRegisterOpenAPI_OperationOverrides_LiveSpec(t *testing.T) {
	// tools.file を使わず spec を直接読む構成でも、operationId ごとの上書きが効く。
	for name, specPath := range map[string]string{
		"openapi3": "fixtures/petstore_oas.json",
		"swagger2": "fixtures/petstore_swagger.json",
	} {
		t.Run(name, func(t *testing.T) {
			r, err := RegisterOpenAPI(t.Context(), specPath, "", nil, operationOverrides(
				config.OperationOverride{
					OperationID: "getPetById",
					Summary:     new("Look up a pet"),
					Description: new("Returns one pet. Use findPetsByStatus to search."),
				},
			))
			require.NoError(t, err)

			tool := findTool(t, r, "getpetbyid")
			require.NotNil(t, tool)
			// ツールの説明は上書き後の summary から作る。
			require.Equal(t, "Look up a pet", tool.tool.Description)
			// /mcp/list に出す summary / description も上書き後の値になる。
			require.Equal(t, "Look up a pet", tool.summary)
			require.Equal(t, "Returns one pet. Use findPetsByStatus to search.", tool.description)

			// 他の operation には影響しない。
			other := findTool(t, r, "findpetsbystatus")
			require.NotNil(t, other)
			require.Contains(t, other.tool.Description, "Finds Pets by status")
		})
	}
}

func TestRegisterOpenAPI_OperationOverrides_ClearSummaryUsesDescription(t *testing.T) {
	// summary を空文字列にすると、ツールの説明は description から作られる。
	r, err := RegisterOpenAPI(t.Context(), "fixtures/petstore_oas.json", "", nil,
		operationOverrides(config.OperationOverride{
			OperationID: "getPetById",
			Summary:     new(""),
			Description: new("Returns a single pet by its numeric ID."),
		}),
	)
	require.NoError(t, err)
	tool := findTool(t, r, "getpetbyid")
	require.NotNil(t, tool)
	require.Equal(t, "Returns a single pet by its numeric ID.", tool.tool.Description)
	require.Empty(t, tool.summary)
}

func TestRegisterOpenAPI_OperationOverrides_DescriptionOnlyKeepsSpecSummary(t *testing.T) {
	// description だけを上書きしても、spec の summary が残るのでツールの説明は summary のまま。
	r, err := RegisterOpenAPI(t.Context(), "fixtures/petstore_oas.json", "", nil,
		operationOverrides(config.OperationOverride{
			OperationID: "getPetById",
			Description: new("overridden"),
		}),
	)
	require.NoError(t, err)
	tool := findTool(t, r, "getpetbyid")
	require.NotNil(t, tool)
	require.Equal(t, "Find pet by ID.", tool.tool.Description)
	require.Equal(t, "Find pet by ID.", tool.summary)
	require.Equal(t, "overridden", tool.description)
}

func TestRegisterOpenAPI_OperationOverrides_MatchesOperationIDCaseSensitively(t *testing.T) {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(
		slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn})),
	)
	t.Cleanup(func() { slog.SetDefault(prev) })

	// ツール名（小文字）では当たらない。operationId をそのままの表記で書く。
	r, err := RegisterOpenAPI(t.Context(), "fixtures/petstore_oas.json", "", nil,
		operationOverrides(config.OperationOverride{
			OperationID: "getpetbyid",
			Summary:     new("never applied"),
		}),
	)
	require.NoError(t, err)
	tool := findTool(t, r, "getpetbyid")
	require.NotNil(t, tool)
	require.Equal(t, "Find pet by ID.", tool.tool.Description)

	// どの operation にも当たらない上書きは、書き間違いに気づけるよう警告する。
	require.Contains(t, logs.String(), "tools.operationOverrides entry matches no operation")
	require.Contains(t, logs.String(), "operationId=getpetbyid")
	require.Contains(t, logs.String(), "didYouMean=getPetById")

	// 当たらなかったものはレジストリからも取り出せる（manifold openapi validate が使う）。
	require.Equal(t, []UnmatchedOperationOverride{
		{OperationID: "getpetbyid", Suggestion: "getPetById"},
	}, r.UnmatchedOperationOverrides())
}

func TestRegisterOpenAPI_OperationOverrides_Unmatched(t *testing.T) {
	r, err := RegisterOpenAPI(t.Context(), "fixtures/petstore_swagger.json", "", nil,
		operationOverrides(
			config.OperationOverride{OperationID: "getPetById", Summary: new("hit")},
			config.OperationOverride{OperationID: "removedOperation", Summary: new("miss")},
			config.OperationOverride{OperationID: "ADDPET", Summary: new("case")},
		),
	)
	require.NoError(t, err)
	// 設定に書いた順に、当たったものを除いて返す。大文字小文字だけが違う operationId が
	// 無ければ候補は空。
	require.Equal(t, []UnmatchedOperationOverride{
		{OperationID: "removedOperation"},
		{OperationID: "ADDPET", Suggestion: "addPet"},
	}, r.UnmatchedOperationOverrides())

	// 上書きを設定しなければ空。
	r, err = RegisterOpenAPI(t.Context(), "fixtures/petstore_swagger.json", "", nil)
	require.NoError(t, err)
	require.Empty(t, r.UnmatchedOperationOverrides())
}

func TestRegisterOpenAPI_OperationOverrides_ExcludedOperationIsNotWarned(t *testing.T) {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(
		slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn})),
	)
	t.Cleanup(func() { slog.SetDefault(prev) })

	r, err := RegisterOpenAPI(t.Context(), "fixtures/petstore_oas.json", "", nil,
		WithToolsConfig(&config.ToolsConfig{
			Exclude: []string{"deletePet"},
			OperationOverrides: []config.OperationOverride{
				{OperationID: "deletePet", Summary: new("Delete a pet")},
			},
		}),
	)
	require.NoError(t, err)
	require.Nil(t, findTool(t, r, "deletepet"))
	// spec には存在するので、書き間違いではない。
	require.NotContains(t, logs.String(), "matches no operation")
}

func TestRegisterOpenAPI_OperationOverrides_DerivedIDWhenOperationIdMissing(t *testing.T) {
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

	r, err := RegisterOpenAPI(t.Context(), path, "", nil, operationOverrides(
		config.OperationOverride{OperationID: "get__widgets", Summary: new("List widgets")},
	))
	require.NoError(t, err)
	require.Equal(t, "List widgets", findTool(t, r, "get__widgets").tool.Description)
	require.Equal(t, "POST /widgets", findTool(t, r, "post__widgets").tool.Description)
}

// TestGeneratedToolsFile_OperationOverrides_RoundTrip は、tools.operationOverrides 付きで
// 生成した tools.file が同じ設定で読み戻せること、設定を変えると stale として検出される
// ことを確かめる。
func TestGeneratedToolsFile_OperationOverrides_RoundTrip(t *testing.T) {
	specPath := filepath.Join(t.TempDir(), "openapi.json")
	require.NoError(t, os.WriteFile(specPath, []byte(goldenSpec), 0o600))
	source, err := oastomcptool.LoadSpecSource(t.Context(), specPath)
	require.NoError(t, err)

	overrides := operationOverrides(
		config.OperationOverride{OperationID: "getWidget", Summary: new("Fetch one widget")},
	)
	registry, err := BuildCatalog(
		t.Context(), &http.Client{}, source, "https://api.example.com", nil, overrides,
	)
	require.NoError(t, err)
	tools := GeneratedTools(registry.Definitions())

	g, err := oastomcptool.NewGeneratedCatalog(
		t.Context(), source, tools, "manifold test", time.Now(),
	)
	require.NoError(t, err)
	genPath := filepath.Join(t.TempDir(), "generated.yaml")
	f, err := os.Create(genPath)
	require.NoError(t, err)
	require.NoError(t, oastomcptool.WriteGeneratedCatalog(f, g))
	require.NoError(t, f.Close())

	loaded, err := RegisterOpenAPI(
		t.Context(), "", "https://api.example.com", nil,
		WithGeneratedToolsFile(genPath), overrides,
	)
	require.NoError(t, err)
	require.Equal(t, "Fetch one widget", findTool(t, loaded, "getwidget").tool.Description)

	// 上書きを外すと、埋め込み spec から作り直した説明と食い違うので stale 扱いになる。
	_, err = RegisterOpenAPI(
		t.Context(), "", "https://api.example.com", nil, WithGeneratedToolsFile(genPath),
	)
	require.ErrorContains(t, err, `tool "getwidget" description differs`)
}

func TestRegisterOpenAPI_OperationOverrides_WarningNamesServer(t *testing.T) {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(
		slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn})),
	)
	t.Cleanup(func() { slog.SetDefault(prev) })

	_, err := RegisterOpenAPI(t.Context(), "fixtures/petstore_oas.json", "", nil,
		WithServerName("petstore"),
		operationOverrides(config.OperationOverride{OperationID: "missing", Summary: new("x")}),
	)
	require.NoError(t, err)
	// 複数のサーバーがあってもどのサーバーの設定か分かるよう、サーバー名を書く。
	require.Contains(t, logs.String(), "server=petstore operationId=missing")
}
