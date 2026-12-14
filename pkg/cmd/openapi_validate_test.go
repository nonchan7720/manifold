package cmd

import (
	"slices"
	"strings"
	"testing"

	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/stretchr/testify/require"
)

func TestOpenAPIValidate_OK(t *testing.T) {
	path := writeSpecFile(t, "petstore.json", petstoreSpecJSON)
	withGlobalConfig(t, &config.Config{
		MCPServer: config.Servers{
			"petstore": &config.Server{
				Spec: path, BaseURL: "http://example.local",
				Tools: &config.ToolsConfig{OperationOverrides: []config.OperationOverride{
					{OperationID: "getPetById", Summary: new("Look up a pet")},
				}},
			},
			"legacy": &config.Server{
				Spec: writeSpecFile(
					t,
					"legacy.json",
					swagger2SpecJSON,
				),
				BaseURL: "http://example.local",
			},
		},
	})

	stdout, _, err := execOpenAPITools(t, "validate")
	require.NoError(t, err)
	require.Equal(t, "legacy: ok\npetstore: ok\n", stdout)
}

func TestOpenAPIValidate_UnmatchedOperationOverride_Fails(t *testing.T) {
	path := writeSpecFile(t, "petstore.json", petstoreSpecJSON)
	withGlobalConfig(t, &config.Config{
		MCPServer: config.Servers{
			"petstore": &config.Server{
				Spec: path, BaseURL: "http://example.local",
				Tools: &config.ToolsConfig{OperationOverrides: []config.OperationOverride{
					{OperationID: "getpetbyid", Summary: new("tool-name casing")},
					{OperationID: "deletePet", Summary: new("not in the spec")},
					{OperationID: "addPet", Summary: new("fine")},
				}},
			},
			"other": &config.Server{
				Spec: writeSpecFile(
					t,
					"legacy.json",
					swagger2SpecJSON,
				),
				BaseURL: "http://example.local",
			},
		},
	})

	stdout, _, err := execOpenAPITools(t, "validate")
	require.EqualError(t, err, "openapi validate: 1 of 2 server(s) have problems")
	want := strings.Join([]string{
		"other: ok",
		"petstore: 2 problem(s)",
		`  - tools.operationOverrides: operationId "getpetbyid" matches no operation in the spec ` +
			`(did you mean "getPetById"? operationId is case-sensitive)`,
		`  - tools.operationOverrides: operationId "deletePet" matches no operation in the spec`,
		"",
	}, "\n")
	require.Equal(t, want, stdout)
}

func TestOpenAPIValidate_SpecLoadFailure_Fails(t *testing.T) {
	withGlobalConfig(t, &config.Config{
		MCPServer: config.Servers{
			"broken": &config.Server{
				Spec:    "/nonexistent/openapi.json",
				BaseURL: "http://example.local",
			},
		},
	})

	stdout, _, err := execOpenAPITools(t, "validate")
	require.EqualError(t, err, "openapi validate: 1 of 1 server(s) have problems")
	require.Contains(t, stdout, "broken: 1 problem(s)\n  - ")
}

func TestOpenAPIValidate_GeneratedToolsFile(t *testing.T) {
	specPath := writeSpecFile(t, "petstore.json", petstoreSpecJSON)
	toolsFile := writeSpecFile(t, "tools.yaml", "")
	overrides := []config.OperationOverride{
		{OperationID: "getPetById", Summary: new("Look up a pet")},
	}
	srv := &config.Server{
		Spec: specPath, BaseURL: "http://example.local",
		Tools: &config.ToolsConfig{File: toolsFile, OperationOverrides: overrides},
	}
	withGlobalConfig(t, &config.Config{MCPServer: config.Servers{"petstore": srv}})
	_, _, err := execOpenAPITools(t, "generate")
	require.NoError(t, err)

	// tools.file から作ったカタログで検査する。
	stdout, _, err := execOpenAPITools(t, "validate")
	require.NoError(t, err)
	require.Equal(t, "petstore: ok\n", stdout)

	// 当たらない上書きを足すと、tools.file の検査でも失敗する。
	srv.Tools.OperationOverrides = append(slices.Clone(overrides),
		config.OperationOverride{OperationID: "removedOperation", Summary: new("x")})
	for _, args := range [][]string{{"validate"}, {"validate", "--from-spec"}} {
		stdout, _, err = execOpenAPITools(t, args...)
		require.Error(t, err, args)
		require.Contains(t, stdout, `operationId "removedOperation" matches no operation`, args)
	}
}

func TestOpenAPIValidate_NoOpenAPIServers(t *testing.T) {
	withGlobalConfig(t, &config.Config{MCPServer: config.Servers{
		"github": &config.Server{
			Transport: config.MCPTransportHTTP,
			URL:       "https://example.com/mcp",
		},
	}})
	stdout, _, err := execOpenAPITools(t, "validate")
	require.NoError(t, err)
	require.Equal(t, "no OpenAPI-mode servers in the config\n", stdout)
}

func TestOpenAPIValidate_UnresolvableBaseURL_Fails(t *testing.T) {
	// servers の無い spec を baseURL 無しで使うと、ゲートウェイは起動を拒否する。validate も
	// 同じ判定で失敗させる（configmap:// の spec では設定の検証を通ってしまうため）。
	path := writeSpecFile(t, "petstore.json", petstoreSpecJSON)
	withGlobalConfig(t, &config.Config{
		MCPServer: config.Servers{"petstore": &config.Server{Spec: path}},
	})

	stdout, _, err := execOpenAPITools(t, "validate")
	require.EqualError(t, err, "openapi validate: 1 of 1 server(s) have problems")
	require.Contains(
		t,
		stdout,
		"petstore: 1 problem(s)\n  - baseURL is not set and could not be derived",
	)
}
