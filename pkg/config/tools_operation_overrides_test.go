package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestToolsConfig_Validate_OperationOverrides(t *testing.T) {
	text := func(s string) *string { return &s }
	tests := []struct {
		name    string
		cfg     ToolsConfig
		wantErr string
	}{
		{name: "valid", cfg: ToolsConfig{OperationOverrides: []OperationOverride{
			{OperationID: "getPetById", Summary: text("Get a pet")},
			{OperationID: "addPet", Description: text("Add a pet")},
			// 空文字列は「spec の値を消す」なので、設定したものとして扱う。
			{OperationID: "deletePet", Summary: text("")},
		}}},
		{
			name: "missing operationId",
			cfg: ToolsConfig{OperationOverrides: []OperationOverride{
				{Summary: text("x")},
			}},
			wantErr: "operationOverrides[0]: operationId is required",
		},
		{
			name: "nothing to override",
			cfg: ToolsConfig{OperationOverrides: []OperationOverride{
				{OperationID: "getPetById"},
			}},
			wantErr: `operationOverrides[0] ("getPetById"): set summary and/or description`,
		},
		{
			name: "duplicate operationId",
			cfg: ToolsConfig{OperationOverrides: []OperationOverride{
				{OperationID: "getPetById", Summary: text("a")},
				{OperationID: "addPet", Summary: text("b")},
				{OperationID: "getPetById", Description: text("c")},
			}},
			wantErr: `operationId "getPetById" is overridden more than once`,
		},
		{
			// operationId は大文字小文字を区別するので、表記の違うものは別の operation。
			name: "case differs",
			cfg: ToolsConfig{OperationOverrides: []OperationOverride{
				{OperationID: "getPet", Summary: text("a")},
				{OperationID: "GetPet", Summary: text("b")},
			}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.cfg.ValidateWithContext(t.Context())
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestOperationOverride_Apply(t *testing.T) {
	text := func(s string) *string { return &s }
	tests := []struct {
		name            string
		override        OperationOverride
		wantSummary     string
		wantDescription string
	}{
		{
			name:            "unset keeps the spec values",
			override:        OperationOverride{OperationID: "op"},
			wantSummary:     "spec summary",
			wantDescription: "spec description",
		},
		{
			name:            "summary only",
			override:        OperationOverride{Summary: text("new summary")},
			wantSummary:     "new summary",
			wantDescription: "spec description",
		},
		{
			name:            "both",
			override:        OperationOverride{Summary: text("s"), Description: text("d")},
			wantSummary:     "s",
			wantDescription: "d",
		},
		{
			name:            "empty clears",
			override:        OperationOverride{Summary: text(""), Description: text("d")},
			wantSummary:     "",
			wantDescription: "d",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			summary, description := tt.override.Apply("spec summary", "spec description")
			require.Equal(t, tt.wantSummary, summary)
			require.Equal(t, tt.wantDescription, description)
		})
	}
}

func TestLoadInternal_OperationOverrides(t *testing.T) {
	cfg, err := loadFromYAML(t, `
mcpServers:
  petstore:
    description: Swagger Petstore
    spec: https://petstore3.swagger.io/api/v3/openapi.json
    tools:
      operationOverrides:
        - operationId: getPetById
          summary: Look up a pet
        - operationId: findPetsByStatus
          summary: ""
          description: |
            Find pets by status.
            Use status=available for pets that can be adopted.
`)
	require.NoError(t, err)
	overrides := cfg.MCPServer["petstore"].Tools.OperationOverrides
	require.Len(t, overrides, 2)

	// operationId は値なので、viper がキーを小文字化しても表記は保たれる。
	require.Equal(t, "getPetById", overrides[0].OperationID)
	require.Equal(t, new("Look up a pet"), overrides[0].Summary)
	require.Nil(t, overrides[0].Description)

	// 空文字列は未設定（nil）と区別して読み込まれる。
	require.Equal(t, "findPetsByStatus", overrides[1].OperationID)
	require.Equal(t, new(""), overrides[1].Summary)
	require.Equal(t,
		new("Find pets by status.\nUse status=available for pets that can be adopted.\n"),
		overrides[1].Description,
	)
}

func TestLoadInternal_OperationOverrides_Invalid(t *testing.T) {
	_, err := loadFromYAML(t, `
mcpServers:
  petstore:
    description: Swagger Petstore
    spec: https://petstore3.swagger.io/api/v3/openapi.json
    tools:
      operationOverrides:
        - operationId: getPetById
`)
	require.ErrorContains(
		t,
		err,
		`operationOverrides[0] ("getPetById"): set summary and/or description`,
	)

	// spec を持たないサーバーでは意味を持たないので、黙って無視せずエラーにする。
	_, err = loadFromYAML(t, `
mcpServers:
  github:
    description: GitHub
    transport: http
    url: https://example.com/mcp
    tools:
      operationOverrides:
        - operationId: getIssue
          summary: Get an issue
`)
	require.ErrorContains(t, err, "is only supported in OpenAPI mode")
}

func writeOperationOverridesFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "operation-overrides.yaml")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

func TestLoadInternal_OperationOverridesFile(t *testing.T) {
	path := writeOperationOverridesFile(t, `
operationOverrides:
  - operationId: findPetsByStatus
    summary: ""
    description: Search pets by adoption status.
  - operationId: addPet
    summary: Register a new pet
`)
	cfg, err := loadFromYAML(t, `
mcpServers:
  petstore:
    description: Swagger Petstore
    spec: https://petstore3.swagger.io/api/v3/openapi.json
    tools:
      operationOverridesFile: `+path+`
      operationOverrides:
        - operationId: getPetById
          summary: Look up a pet
`)
	require.NoError(t, err)

	// 設定ファイルに直接書いたものが先、ファイルの分が後ろに足される。
	overrides := cfg.MCPServer["petstore"].Tools.OperationOverrides
	require.Equal(t, []OperationOverride{
		{OperationID: "getPetById", Summary: new("Look up a pet")},
		{
			OperationID: "findPetsByStatus",
			Summary:     new(""),
			Description: new("Search pets by adoption status."),
		},
		{OperationID: "addPet", Summary: new("Register a new pet")},
	}, overrides)
}

func TestLoadInternal_OperationOverridesFile_JSON(t *testing.T) {
	path := writeOperationOverridesFile(t,
		`{"operationOverrides": [{"operationId": "getPetById", "summary": "Look up a pet"}]}`)
	cfg, err := loadFromYAML(t, `
mcpServers:
  petstore:
    description: Swagger Petstore
    spec: https://petstore3.swagger.io/api/v3/openapi.json
    tools:
      operationOverridesFile: `+path+`
`)
	require.NoError(t, err)
	require.Equal(t, []OperationOverride{
		{OperationID: "getPetById", Summary: new("Look up a pet")},
	}, cfg.MCPServer["petstore"].Tools.OperationOverrides)
}

func TestLoadInternal_OperationOverridesFile_Invalid(t *testing.T) {
	config := func(path string) string {
		return `
mcpServers:
  petstore:
    description: Swagger Petstore
    spec: https://petstore3.swagger.io/api/v3/openapi.json
    tools:
      operationOverridesFile: ` + path + `
      operationOverrides:
        - operationId: getPetById
          summary: Look up a pet
`
	}
	tests := []struct {
		name    string
		content string
		wantErr string
	}{
		{
			name:    "unknown key",
			content: "operationOverrides:\n  - operationID: getPetById\n    summray: x\n",
			wantErr: "invalid keys",
		},
		{
			name:    "entry without a value",
			content: "operationOverrides:\n  - operationId: addPet\n",
			wantErr: `operationOverrides[0] ("addPet"): set summary and/or description`,
		},
		{
			name:    "duplicate within the file",
			content: "operationOverrides:\n  - {operationId: addPet, summary: a}\n  - {operationId: addPet, summary: b}\n",
			wantErr: `operationId "addPet" is overridden more than once`,
		},
		{
			// 設定ファイルに直接書いたものとファイルの分とで重なっていてもエラーにする。
			name:    "duplicate across inline and file",
			content: "operationOverrides:\n  - {operationId: getPetById, summary: b}\n",
			wantErr: `operationId "getPetById" is overridden more than once`,
		},
		{
			name:    "not YAML",
			content: "operationOverrides: [",
			wantErr: "parse ",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeOperationOverridesFile(t, tt.content)
			_, err := loadFromYAML(t, config(path))
			require.ErrorContains(t, err, tt.wantErr)
		})
	}

	t.Run("missing file", func(t *testing.T) {
		_, err := loadFromYAML(t, config(filepath.Join(t.TempDir(), "missing.yaml")))
		require.ErrorContains(t, err, "mcpServers.petstore.tools.operationOverridesFile: read ")
	})

	t.Run("not OpenAPI mode", func(t *testing.T) {
		_, err := loadFromYAML(t, `
mcpServers:
  github:
    description: GitHub
    transport: http
    url: https://example.com/mcp
    tools:
      operationOverridesFile: /nonexistent/operation-overrides.yaml
`)
		require.ErrorContains(t, err, "is only supported in OpenAPI mode")
	})
}

func TestReadOperationOverridesFile_YAMLDocuments(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    []string
		wantErr string
	}{
		{
			name:    "single document",
			content: "operationOverrides: [{operationId: a, summary: A}]\n",
			want:    []string{"a"},
		},
		{
			name:    "leading document marker",
			content: "---\noperationOverrides: [{operationId: a, summary: A}]\n",
			want:    []string{"a"},
		},
		{
			name:    "trailing document marker",
			content: "operationOverrides: [{operationId: a, summary: A}]\n---\n",
			want:    []string{"a"},
		},
		{
			name:    "empty file",
			content: "",
		},
		{
			// 2 つ目の文書を黙って捨てると、そこに書いた上書きが消えるのでエラーにする。
			name: "second document",
			content: "operationOverrides: [{operationId: a, summary: A}]\n---\n" +
				"operationOverrides: [{operationId: b, summary: B}]\n",
			wantErr: "found more than one YAML document",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := readOperationOverridesFile(writeOperationOverridesFile(t, tt.content))
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			ids := make([]string, 0, len(got))
			for _, o := range got {
				ids = append(ids, o.OperationID)
			}
			if len(tt.want) == 0 {
				require.Empty(t, ids)
				return
			}
			require.Equal(t, tt.want, ids)
		})
	}
}
