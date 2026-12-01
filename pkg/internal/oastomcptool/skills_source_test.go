package oastomcptool

import (
	"bytes"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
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

func TestSkillRefReader_LimitsBytesRead(t *testing.T) {
	t.Setenv("TEST", "true")
	var written atomic.Int64
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		chunk := bytes.Repeat([]byte("x"), 1<<20)
		for range 512 { // 上限を無視して全部読むなら 512 MiB を送らせられる。
			n, err := w.Write(chunk)
			written.Add(int64(n))
			if err != nil {
				return
			}
		}
	}))
	t.Cleanup(ts.Close)

	source := &SpecSource{SpecPath: ts.URL + "/openapi.yaml"}
	_, err := source.skillRefReader()(t.Context(), "big.md", 10)
	require.ErrorContains(t, err, "exceeds the remaining 10 byte limit")
	var fe *skills.FetchError
	require.NotErrorAs(
		t,
		err,
		&fe,
		"an oversized $ref is a spec error, not a transient fetch error",
	)
	require.Less(t, written.Load(), int64(64<<20), "the body must not be read in full")

	// ローカルファイルも同じ。
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.md"), []byte("0123456789ab"), 0o600))
	local := &SpecSource{SpecPath: filepath.Join(dir, "openapi.yaml")}
	_, err = local.skillRefReader()(t.Context(), "a.md", 11)
	require.ErrorContains(t, err, "exceeds the remaining 11 byte limit")
	raw, err := local.skillRefReader()(t.Context(), "a.md", 12)
	require.NoError(t, err)
	require.Equal(t, "0123456789ab", string(raw))
}

// spec と別オリジンになる $ref は、SKIP_SECURE_CLIENT でも内部ネットワークへ接続しない。
func TestSkillRefReader_AbsoluteRefCannotReachPrivateNetwork(t *testing.T) {
	t.Setenv("TEST", "true")
	t.Setenv("SKIP_SECURE_CLIENT", "true")
	var hits atomic.Int32
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte("internal secret"))
	}))
	t.Cleanup(internal.Close)
	specServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redirect.md":
			http.Redirect(w, r, internal.URL+"/x.md", http.StatusFound)
		default:
			_, _ = w.Write([]byte("same origin"))
		}
	}))
	t.Cleanup(specServer.Close)
	source := &SpecSource{SpecPath: specServer.URL + "/api/openapi.yaml"}
	read := source.skillRefReader()

	// 絶対 URL（別オリジン）: 拒否される。
	_, err := read(t.Context(), internal.URL+"/x.md", skills.MaxTotalSize)
	require.ErrorContains(t, err, "not allowed")
	// スキームを省いた別オリジンへの相対参照も同じ。
	_, err = read(
		t.Context(),
		"//"+strings.TrimPrefix(internal.URL, "http://")+"/x.md",
		skills.MaxTotalSize,
	)
	require.ErrorContains(t, err, "not allowed")
	// ローカルファイルの spec の絶対 URL も同じ。
	local := &SpecSource{SpecPath: filepath.Join(t.TempDir(), "openapi.yaml")}
	_, err = local.skillRefReader()(t.Context(), internal.URL+"/x.md", skills.MaxTotalSize)
	require.ErrorContains(t, err, "not allowed")
	require.Zero(t, hits.Load(), "the private server must not be reached")

	// spec と同じオリジンの相対 $ref は、spec と同じクライアントで取得できる。
	raw, err := read(t.Context(), "skills/a.md", skills.MaxTotalSize)
	require.NoError(t, err)
	require.Equal(t, "same origin", string(raw))
	// 同じオリジンを指す絶対 URL も、相対 $ref と同じ扱いになる（判定は解決後のオリジン）。
	raw, err = read(t.Context(), specServer.URL+"/skills/b.md", skills.MaxTotalSize)
	require.NoError(t, err)
	require.Equal(t, "same origin", string(raw))
	// 同じオリジンからのリダイレクトでも、別オリジンへは出ない。
	_, err = read(t.Context(), "../redirect.md", skills.MaxTotalSize)
	require.ErrorContains(t, err, "different origin")
	require.Zero(t, hits.Load())
}

// 取得失敗のエラーに、$ref の URL のクエリ（署名付き URL の秘匿値）を出さない。
func TestSkillRefReader_FetchErrorRedactsQuery(t *testing.T) {
	t.Setenv("TEST", "true")
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	t.Cleanup(ts.Close)
	source := &SpecSource{SpecPath: ts.URL + "/openapi.yaml"}
	_, err := source.skillRefReader()(t.Context(), "a.md?token=s3cret", 100)
	var fe *skills.FetchError
	require.ErrorAs(t, err, &fe)
	require.NotContains(t, err.Error(), "s3cret")

	ts.Close()
	_, err = source.skillRefReader()(t.Context(), "a.md?token=s3cret", 100)
	require.ErrorAs(t, err, &fe)
	require.NotContains(t, err.Error(), "s3cret")
}

// 不正なリダイレクト先の Location（クエリに秘匿値を含み得る）を、エラーに出さない。
func TestSkillRefReader_InvalidRedirectLocationRedacted(t *testing.T) {
	t.Setenv("TEST", "true")
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", "http://[::1/x.md?token=s3cret")
		w.WriteHeader(http.StatusFound)
	}))
	t.Cleanup(ts.Close)
	source := &SpecSource{SpecPath: ts.URL + "/openapi.yaml"}
	_, err := source.skillRefReader()(t.Context(), "a.md?sig=s3cret", 100)
	var fe *skills.FetchError
	require.ErrorAs(t, err, &fe)
	require.NotContains(t, err.Error(), "s3cret")
	require.Contains(t, err.Error(), "redirect")

	// 別オリジンへのリダイレクトの拒否も、Location を出さない。
	other := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(other.Close)
	redirecting := httptest.NewServer(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, other.URL+"/x.md?token=s3cret", http.StatusFound)
		}),
	)
	t.Cleanup(redirecting.Close)
	source = &SpecSource{SpecPath: redirecting.URL + "/openapi.yaml"}
	_, err = source.skillRefReader()(t.Context(), "a.md", 100)
	require.Error(t, err)
	require.NotContains(t, err.Error(), "s3cret")
}

// 本文が空・不正な UTF-8 のときの ResolveSkills のエラーに、$ref のクエリの秘匿値を出さない。
func TestResolveSkills_EmptyAndInvalidBodyRedactQuery(t *testing.T) {
	t.Setenv("TEST", "true")
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/empty") {
			return
		}
		_, _ = w.Write([]byte{0xff, 0xfe})
	}))
	t.Cleanup(ts.Close)
	source := &SpecSource{SpecPath: ts.URL + "/openapi.yaml"}
	for _, ref := range []string{"empty.md?token=s3cret", "bad.md?token=s3cret"} {
		_, err := source.ResolveSkills(t.Context(), []skills.Declaration{
			{Name: "a", Instructions: skills.Source{Ref: ref}},
		})
		require.Error(t, err, ref)
		require.NotContains(t, err.Error(), "s3cret", ref)
	}
}

// 絶対パスの $ref にクエリが付いていても、ファイル読み込みのエラー文に秘匿値を出さない。
func TestSkillRefReader_AbsoluteFileRefErrorRedactsQuery(t *testing.T) {
	dir := t.TempDir()
	source := &SpecSource{SpecPath: filepath.Join(dir, "openapi.yaml")}
	missing := filepath.ToSlash(filepath.Join(dir, "missing", "SKILL.md")) + "?token=s3cret#frag"
	_, err := source.skillRefReader()(t.Context(), missing, skills.MaxTotalSize)
	require.Error(t, err)
	require.NotContains(t, err.Error(), "s3cret")
	require.ErrorIs(t, err, fs.ErrNotExist)

	// クエリはパスとして扱わないので、実在するファイルはクエリ付きでも読める。
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.md"), []byte("ok"), 0o600))
	raw, err := source.skillRefReader()(
		t.Context(),
		filepath.ToSlash(filepath.Join(dir, "a.md"))+"?token=s3cret",
		skills.MaxTotalSize,
	)
	require.NoError(t, err)
	require.Equal(t, "ok", string(raw))
}
