package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/nonchan7720/manifold/pkg/internal/oastomcptool"
	"github.com/nonchan7720/manifold/pkg/internal/skills"
	"github.com/stretchr/testify/require"
)

const skillsSpecYAML = `openapi: 3.0.0
info: {title: Petstore, version: 1.0.0}
x-mcp:
  skills:
    - name: adopt-pet
      description: Find a pet and order it
      instructions:
        $ref: ./adopt-pet/SKILL.md
      files:
        references/status.md:
          $ref: ./adopt-pet/status.md
paths:
  /pet/{petId}:
    get:
      operationId: getPetById
      parameters: [{name: petId, in: path, required: true, schema: {type: integer}}]
      responses: {"200": {description: ok}}
  /pet:
    post:
      operationId: addPet
      responses: {"200": {description: ok}}
`

// setupSkillsServer は x-mcp.skills を持つ spec と、その $ref 先を書き、"petstore" の設定を作る。
func setupSkillsServer(t *testing.T, tools config.ToolsConfig) (dir, outPath string) {
	t.Helper()
	dir = t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "adopt-pet"), 0o750))
	write := func(name, content string) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600))
	}
	write("openapi.yaml", skillsSpecYAML)
	write("adopt-pet/SKILL.md", "Use {{tool \"getPetById\"}} then {{tool \"addPet\"}}.\n")
	write("adopt-pet/status.md", "# Status\n")
	outPath = filepath.Join(dir, "out", "petstore.yaml")
	tools.File = outPath
	withGlobalConfig(t, &config.Config{MCPServer: config.Servers{
		"petstore": &config.Server{
			Spec: filepath.Join(
				dir,
				"openapi.yaml",
			),
			BaseURL: "http://example.local",
			Tools:   &tools,
		},
	}})
	return dir, outPath
}

func readGenerated(t *testing.T, path string) *oastomcptool.GeneratedCatalog {
	t.Helper()
	f, err := os.Open(path)
	require.NoError(t, err)
	defer f.Close()
	g, err := oastomcptool.ReadGeneratedCatalog(f)
	require.NoError(t, err)
	return g
}

func TestOpenAPIGenerate_Skills(t *testing.T) {
	_, outPath := setupSkillsServer(t, config.ToolsConfig{
		Overrides: map[string]config.ToolOverride{"getpetbyid": {Name: "get_pet"}},
	})

	stdout, stderr, err := execOpenAPITools(t, "generate")
	require.NoError(t, err)
	require.Empty(t, stderr)
	require.Contains(t, stdout, "wrote "+outPath+" (2 tools, 1 skills)")

	g := readGenerated(t, outPath)
	require.Equal(t, 1, g.Version, "tools.file version stays 1")
	require.Len(t, g.Skills, 1)
	skill := g.Skills[0]
	require.Equal(t, "adopt-pet", skill.Name)
	require.Equal(t, `Use {{tool "getPetById"}} then {{tool "addPet"}}.`+"\n", skill.Instructions)
	require.Len(t, skill.Files, 2)
	require.Equal(t, "SKILL.md", skill.Files[0].Path)
	require.Equal(t, "references/status.md", skill.Files[1].Path)
	require.Equal(t, skills.Digest([]byte("# Status\n")), skill.Files[1].Digest)
	require.EqualValues(t, len("# Status\n"), skill.Files[1].Size)
	require.Equal(t, "# Status\n", skill.Files[1].Content)

	// SKILL.md の digest は tools.overrides 適用後のツール名でレンダリングした内容のもの。
	rendered, err := (skills.Skill{
		Name: "adopt-pet", Description: "Find a pet and order it",
		Instructions: skill.Instructions,
	}).Render(func(id string) (string, error) {
		return map[string]string{"getPetById": "get_pet", "addPet": "addpet"}[id], nil
	})
	require.NoError(t, err)
	require.Equal(t, rendered.Files[0].Digest, skill.Files[0].Digest)

	// 生成物は --check で最新と判定される。
	stdout, _, err = execOpenAPITools(t, "generate", "--check")
	require.NoError(t, err)
	require.Contains(t, stdout, "up to date")
}

func TestOpenAPIGenerate_NoSkillsLeavesFileWithoutSection(t *testing.T) {
	_, outPath := setupCheckServer(t) // x-mcp.skills の無い spec
	raw, err := os.ReadFile(outPath)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "skills:")
}

func TestOpenAPIGenerate_SkillsInvalidOperationID(t *testing.T) {
	dir, outPath := setupSkillsServer(t, config.ToolsConfig{})
	require.NoError(t, os.WriteFile(
		filepath.Join(dir, "adopt-pet", "SKILL.md"), []byte(`Use {{tool "nope"}}.`), 0o600))

	_, stderr, err := execOpenAPITools(t, "generate")
	require.Error(t, err)
	require.Contains(t, stderr, `unknown operationId "nope"`)
	_, statErr := os.Stat(outPath)
	require.True(t, os.IsNotExist(statErr), "nothing is written on failure")

	// tools.exclude で除外した operation を参照してもエラー。
	setupSkillsServer(t, config.ToolsConfig{Exclude: []string{"addPet"}})
	_, stderr, err = execOpenAPITools(t, "generate")
	require.Error(t, err)
	require.Contains(t, stderr, `operationId "addPet" is excluded by tools.exclude`)
}

func TestOpenAPIGenerateCheck_SkillsDrift(t *testing.T) {
	dir, _ := setupSkillsServer(t, config.ToolsConfig{})
	_, _, err := execOpenAPITools(t, "generate")
	require.NoError(t, err)

	// $ref 先のファイルだけ変えても検出する（spec 本体は同じ）。
	require.NoError(t, os.WriteFile(
		filepath.Join(dir, "adopt-pet", "status.md"), []byte("# Changed\n"), 0o600))
	stdout, _, err := execOpenAPITools(t, "generate", "--check")
	require.Error(t, err)
	require.Contains(t, stdout, "drift detected")
	require.Contains(t, stdout, "~ changed skill: adopt-pet")

	_, _, err = execOpenAPITools(t, "generate")
	require.NoError(t, err)
	stdout, _, err = execOpenAPITools(t, "generate", "--check")
	require.NoError(t, err)
	require.Contains(t, stdout, "up to date")

	// 宣言を消すと removed。
	require.NoError(t, os.WriteFile(
		filepath.Join(dir, "openapi.yaml"),
		[]byte(
			strings.Split(skillsSpecYAML, "x-mcp:")[0]+"paths:"+strings.Split(skillsSpecYAML, "paths:")[1],
		),
		0o600,
	))
	stdout, _, err = execOpenAPITools(t, "generate", "--check")
	require.Error(t, err)
	require.Contains(t, stdout, "- removed skill: adopt-pet")

	// 古い tools.file（skills 節なし）に宣言を足した spec は added。
	_, _, err = execOpenAPITools(t, "generate")
	require.NoError(t, err)
	require.NoError(
		t,
		os.WriteFile(filepath.Join(dir, "openapi.yaml"), []byte(skillsSpecYAML), 0o600),
	)
	stdout, _, err = execOpenAPITools(t, "generate", "--check")
	require.Error(t, err)
	require.Contains(t, stdout, "+ added skill: adopt-pet")
}

func TestOpenAPIDiff_ReportsSkillChanges(t *testing.T) {
	dir, _ := setupSkillsServer(t, config.ToolsConfig{})
	_, _, err := execOpenAPITools(t, "generate")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(
		filepath.Join(dir, "adopt-pet", "status.md"), []byte("# Changed\n"), 0o600))

	// スキルの変更は API の破壊的変更ではないので、既定の --fail-on では失敗しない。
	stdout, _, err := execOpenAPITools(t, "diff")
	require.NoError(t, err)
	require.Contains(t, stdout, "skill changed: adopt-pet")

	stdout, _, err = execOpenAPITools(t, "diff", "--format", "json")
	require.NoError(t, err)
	var out map[string]struct {
		Skills *struct {
			Changed []string `json:"changed"`
		} `json:"skills"`
	}
	require.NoError(t, json.Unmarshal([]byte(stdout), &out))
	require.Equal(t, []string{"adopt-pet"}, out["petstore"].Skills.Changed)

	stdout, _, err = execOpenAPITools(t, "diff", "--format", "markdown")
	require.NoError(t, err)
	require.Contains(t, stdout, "- skill changed: `adopt-pet`")
}
