package config

import (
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
			wantErr: `operationOverrides[0] and [2] both target operationId "getPetById"`,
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
	require.ErrorContains(t, err, "operationOverrides is only supported in OpenAPI mode")
}
