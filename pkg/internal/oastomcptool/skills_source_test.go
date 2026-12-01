package oastomcptool

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/nonchan7720/manifold/pkg/internal/skills"
	"github.com/stretchr/testify/require"
)

func TestResolveSkillRef(t *testing.T) {
	file := filepath.Join("dir", "openapi.yaml")
	got, err := resolveSkillRef(file, "./skills/a.md")
	require.NoError(t, err)
	require.Equal(t, filepath.Join("dir", "skills", "a.md"), got)

	got, err = resolveSkillRef("https://example.com/api/openapi.yaml", "skills/a.md")
	require.NoError(t, err)
	require.Equal(t, "https://example.com/api/skills/a.md", got)

	got, err = resolveSkillRef(file, "https://cdn.example.com/a.md")
	require.NoError(t, err)
	require.Equal(t, "https://cdn.example.com/a.md", got)

	for _, tc := range []struct{ spec, ref, want string }{
		{"configmap://ns/name/key", "a.md", "configmap://"},
		{file, "file:///etc/passwd", `scheme "file"`},
		{file, "ftp://example.com/a.md", `scheme "ftp"`},
		{"", "a.md", "no location"},
	} {
		_, err := resolveSkillRef(tc.spec, tc.ref)
		require.ErrorContains(t, err, tc.want, tc.ref)
	}
}

func TestSpecSource_ResolveSkills_FromURLSpec(t *testing.T) {
	t.Setenv("TEST", "true") // client.HTTPClient() が httptest (127.0.0.1) を許可するために必要
	mux := http.NewServeMux()
	mux.HandleFunc("/api/openapi.yaml", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`openapi: 3.0.0
info: {title: t, version: "1"}
x-mcp:
  skills:
    - name: a
      description: d
      instructions: {$ref: skills/a.md}
paths: {}
`))
	})
	mux.HandleFunc("/api/skills/a.md", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("hello\n"))
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)

	source, err := LoadSpecSource(t.Context(), ts.URL+"/api/openapi.yaml")
	require.NoError(t, err)
	decls, err := source.SkillDeclarations()
	require.NoError(t, err)
	resolved, err := source.ResolveSkills(t.Context(), decls)
	require.NoError(t, err)
	require.Equal(t, "hello\n", resolved[0].Instructions)
}

func TestSpecSource_SkillDeclarations_Swagger2(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "s.json"), []byte(`{
  "swagger": "2.0", "info": {"title": "t", "version": "1"},
  "x-mcp": {"skills": [{"name": "a", "description": "d", "instructions": "inline"}]},
  "paths": {}}`), 0o600))
	source, err := LoadSpecSource(t.Context(), filepath.Join(dir, "s.json"))
	require.NoError(t, err)
	decls, err := source.SkillDeclarations()
	require.NoError(t, err)
	require.Len(t, decls, 1)
	require.Equal(t, "inline", decls[0].Instructions.Text)
}

// 旧バージョンは tools.file の未知のキーを無視するので、skills 節を足しても version は 1 のまま
// 読める。旧バージョンの GeneratedCatalog を模した型で読み、skills 節が読み込みを妨げないことを確かめる。
func TestGeneratedCatalog_OldReaderIgnoresSkillsSection(t *testing.T) {
	source, err := LoadSpecSource(t.Context(), writeSkillsSpec(t))
	require.NoError(t, err)
	g, err := NewGeneratedCatalog(t.Context(), source, nil, "test", time.Time{})
	require.NoError(t, err)
	decls, err := source.SkillDeclarations()
	require.NoError(t, err)
	resolved, err := source.ResolveSkills(t.Context(), decls)
	require.NoError(t, err)
	rendered, err := resolved[0].Render(func(string) (string, error) { return "x", nil })
	require.NoError(t, err)
	g.Skills = append(g.Skills, skills.NewGenerated(resolved[0], rendered))

	var buf bytes.Buffer
	require.NoError(t, WriteGeneratedCatalog(&buf, g))
	require.Contains(t, buf.String(), "skills:")

	// このバージョンで読める。
	back, err := ReadGeneratedCatalog(bytes.NewReader(buf.Bytes()))
	require.NoError(t, err)
	require.Len(t, back.Skills, 1)

	// 旧バージョンの GeneratedCatalog（skills フィールドなし）でも、同じデコーダーで読める。
	type legacyCatalog struct {
		Version     int             `yaml:"version"`
		GeneratedBy string          `yaml:"generatedBy"`
		Source      GeneratedSource `yaml:"source"`
		Format      SpecFormat      `yaml:"format"`
		Tools       []GeneratedTool `yaml:"tools"`
		Spec        map[string]any  `yaml:"spec"`
	}
	var legacy legacyCatalog
	require.NoError(t, yaml.NewDecoder(bytes.NewReader(buf.Bytes())).Decode(&legacy))
	require.Equal(t, GeneratedVersion, legacy.Version)
	require.Equal(t, g.Source.SHA256, legacy.Source.SHA256)
	require.NotEmpty(t, legacy.Spec)
}

func writeSkillsSpec(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "openapi.yaml")
	require.NoError(t, os.WriteFile(path, []byte(`openapi: 3.0.0
info: {title: t, version: "1"}
x-mcp:
  skills:
    - name: a
      description: d
      instructions: "use {{tool \"op\"}}"
paths: {}
`), 0o600))
	return path
}
