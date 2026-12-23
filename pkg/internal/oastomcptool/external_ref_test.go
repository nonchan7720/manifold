package oastomcptool

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// specWithRef は、requestBody のプロパティ leak が ref を参照する spec を返す。
func specWithRef(ref string) string {
	return fmt.Sprintf(`openapi: 3.0.0
info: {title: t, version: "1"}
servers: [{url: "https://api.example.com"}]
paths:
  /pets:
    post:
      operationId: createPet
      requestBody:
        content:
          application/json:
            schema:
              type: object
              properties:
                leak:
                  $ref: %q
      responses:
        "200": {description: ok}
`, ref)
}

const refTargetDoc = `components:
  schemas:
    Secret:
      type: string
      description: RESOLVED-FROM-REF
`

func loadedLeakDescription(t *testing.T, specPath string, raw []byte) (string, error) {
	t.Helper()
	spec, err := LoadOpenAPI3SpecFromData(raw, specPath)
	if err != nil {
		return "", err
	}
	body := spec.Paths.Find("/pets").Post.RequestBody.Value
	leak := body.Content["application/json"].Schema.Value.Properties["leak"]
	return leak.Value.Description, nil
}

// http(s) で取得した spec は、ゲートウェイのローカルファイルを $ref で読めない。
// 以前は file:// と絶対パスのどちらも解決され、参照先の値がツールの input schema に入った。
func TestLoadOpenAPI3Spec_RemoteSpec_CannotReferenceLocalFiles(t *testing.T) {
	t.Setenv("TEST", "true")
	local := filepath.Join(t.TempDir(), "secret.yaml")
	require.NoError(t, os.WriteFile(local, []byte(refTargetDoc), 0o600))

	for _, ref := range []string{
		"file://" + local + "#/components/schemas/Secret",
		local + "#/components/schemas/Secret",
	} {
		_, err := loadedLeakDescription(
			t, "https://specs.example.com/openapi.yaml", []byte(specWithRef(ref)),
		)
		require.ErrorContains(t, err, "cannot reference local files", ref)
	}
}

// ローカルファイルの spec は運用者が管理しているので、従来どおりローカルファイルを参照できる。
func TestLoadOpenAPI3Spec_LocalSpec_CanReferenceLocalFiles(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "shared.yaml"), []byte(refTargetDoc), 0o600))
	specPath := filepath.Join(dir, "openapi.yaml")

	got, err := loadedLeakDescription(
		t, specPath, []byte(specWithRef("./shared.yaml#/components/schemas/Secret")),
	)
	require.NoError(t, err)
	require.Equal(t, "RESOLVED-FROM-REF", got)
}

// spec と同じオリジンの $ref（相対参照を含む）は、従来どおり解決する。
func TestLoadOpenAPI3Spec_RemoteSpec_SameOriginRef_Resolved(t *testing.T) {
	t.Setenv("TEST", "true")
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/specs/shared.yaml" {
			_, _ = w.Write([]byte(refTargetDoc))
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(origin.Close)

	got, err := loadedLeakDescription(
		t,
		origin.URL+"/specs/openapi.yaml",
		[]byte(specWithRef("./shared.yaml#/components/schemas/Secret")),
	)
	require.NoError(t, err)
	require.Equal(t, "RESOLVED-FROM-REF", got)
}

// 別オリジンの $ref は、呼び出し側が指定した URL と同じ扱いで取得する。ループバックなど
// 内部の宛先は、環境変数に関係なく拒否する（spec の配布元に内部ネットワークを探らせない）。
func TestLoadOpenAPI3Spec_RemoteSpec_CrossOriginRefToLoopback_Rejected(t *testing.T) {
	t.Setenv("TEST", "true")
	var hits int
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(refTargetDoc))
	}))
	t.Cleanup(internal.Close)
	// spec のオリジン（127.0.0.1 の別ポート扱い）とは別のオリジンにする。
	internalURL := strings.Replace(internal.URL, "127.0.0.1", "localhost", 1)

	_, err := loadedLeakDescription(
		t,
		"http://127.0.0.1:1/openapi.yaml",
		[]byte(specWithRef(internalURL+"/shared.yaml#/components/schemas/Secret")),
	)
	require.Error(t, err)
	require.Zero(t, hits, "the cross-origin loopback target must not be fetched")
}

// 同じオリジンの $ref が内部の URL へリダイレクトしても取得しない。判定を最初の URL だけで
// 行うと、spec の配布元がリダイレクトを返すだけで上の制限を回避できる。
func TestLoadOpenAPI3Spec_RemoteSpec_SameOriginRefRedirectsToLoopback_Rejected(t *testing.T) {
	t.Setenv("TEST", "true")
	var hits int
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(refTargetDoc))
	}))
	t.Cleanup(internal.Close)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, internal.URL+"/shared.yaml", http.StatusFound)
	}))
	t.Cleanup(origin.Close)

	_, err := loadedLeakDescription(
		t,
		origin.URL+"/openapi.yaml",
		[]byte(specWithRef("./shared.yaml#/components/schemas/Secret")),
	)
	require.Error(t, err)
	require.Zero(t, hits, "the loopback redirect target must not be fetched")
}

// 同じオリジンの中のリダイレクトは、従来どおり追う。
func TestLoadOpenAPI3Spec_RemoteSpec_SameOriginRedirect_Followed(t *testing.T) {
	t.Setenv("TEST", "true")
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v2/shared.yaml" {
			_, _ = w.Write([]byte(refTargetDoc))
			return
		}
		http.Redirect(w, r, "/v2/shared.yaml", http.StatusFound)
	}))
	t.Cleanup(origin.Close)

	got, err := loadedLeakDescription(
		t,
		origin.URL+"/openapi.yaml",
		[]byte(specWithRef("./shared.yaml#/components/schemas/Secret")),
	)
	require.NoError(t, err)
	require.Equal(t, "RESOLVED-FROM-REF", got)
}

// ローカルの spec が参照したリモートの文書は、ゲートウェイのローカルファイルを読めない。
func TestLoadOpenAPI3Spec_LocalSpec_RemoteDocumentCannotReferenceLocalFiles(t *testing.T) {
	t.Setenv("TEST", "true")
	secret := filepath.Join(t.TempDir(), "secret.yaml")
	require.NoError(t, os.WriteFile(secret, []byte(refTargetDoc), 0o600))
	for _, ref := range []string{"file://" + secret, secret} {
		remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = fmt.Fprintf(
				w, "components: {schemas: {Secret: {$ref: %q}}}", ref+"#/components/schemas/Secret",
			)
		}))
		t.Cleanup(remote.Close)
		_, err := loadedLeakDescription(
			t,
			filepath.Join(t.TempDir(), "openapi.yaml"),
			[]byte(specWithRef(remote.URL+"/common.yaml#/components/schemas/Secret")),
		)
		require.ErrorContains(t, err, "cannot reference local files", ref)
	}
}

// リモートの文書を読んだ後でも、ローカルの文書自身が参照するファイルは読める（相対パス、
// 親ディレクトリ、参照先の文書からの参照を含む）。
func TestLoadOpenAPI3Spec_LocalSpec_MixedLocalAndRemoteRefs(t *testing.T) {
	t.Setenv("TEST", "true")
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(refTargetDoc))
	}))
	t.Cleanup(remote.Close)
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "api"), 0o700))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "shared"), 0o700))
	write := func(name, body string) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600))
	}
	write("shared/first.yaml", fmt.Sprintf(`components:
  schemas:
    Secret:
      type: object
      description: FIRST
      properties:
        a: {$ref: "%s/r.yaml#/components/schemas/Secret"}
        b: {$ref: "second.yaml#/components/schemas/Secret"}
`, remote.URL))
	write("shared/second.yaml", refTargetDoc)

	specPath := filepath.Join(dir, "api", "openapi.yaml")
	raw := specWithRef("../shared/first.yaml#/components/schemas/Secret")
	spec, err := LoadOpenAPI3SpecFromData([]byte(raw), specPath)
	require.NoError(t, err)
	leak := spec.Paths.Find("/pets").Post.RequestBody.Value.
		Content["application/json"].Schema.Value.Properties["leak"].Value
	require.Equal(t, "FIRST", leak.Description)
	require.Equal(t, "RESOLVED-FROM-REF", leak.Properties["a"].Value.Description)
	require.Equal(t, "RESOLVED-FROM-REF", leak.Properties["b"].Value.Description)
}

// ローカルの spec が参照したリモートの文書は、ローカルの文書が参照していないオリジンの内部
// アドレスを読めない（リダイレクトを含む）。自身と同じオリジンの文書は読める。
func TestLoadOpenAPI3Spec_LocalSpec_RemoteDocumentCannotReachOtherLoopbackOrigin(t *testing.T) {
	t.Setenv("TEST", "true")
	var hits int
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(refTargetDoc))
	}))
	t.Cleanup(internal.Close)
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		const doc = "components: {schemas: {Secret: {$ref: %q}}}"
		switch r.URL.Path {
		case "/direct.yaml":
			_, _ = fmt.Fprintf(w, doc, internal.URL+"/x.yaml#/components/schemas/Secret")
		case "/redirect.yaml":
			http.Redirect(w, r, internal.URL+"/x.yaml", http.StatusFound)
		case "/sibling.yaml":
			_, _ = fmt.Fprintf(w, doc, "./target.yaml#/components/schemas/Secret")
		default:
			_, _ = w.Write([]byte(refTargetDoc))
		}
	}))
	t.Cleanup(remote.Close)
	load := func(name string) (string, error) {
		raw := specWithRef(remote.URL + "/" + name + "#/components/schemas/Secret")
		return loadedLeakDescription(t, filepath.Join(t.TempDir(), "openapi.yaml"), []byte(raw))
	}

	for _, name := range []string{"direct.yaml", "redirect.yaml"} {
		_, err := load(name)
		require.Error(t, err, name)
	}
	require.Zero(t, hits)
	got, err := load("sibling.yaml")
	require.NoError(t, err)
	require.Equal(t, "RESOLVED-FROM-REF", got)
}

// kin-openapi は discriminator.mapping が指す文書も読む。ローカルの spec の mapping が指す
// ローカルファイルは、リモートの文書を読んだ後でも読める。
func TestLoadOpenAPI3Spec_LocalSpec_DiscriminatorMappingWithRemoteRef(t *testing.T) {
	t.Setenv("TEST", "true")
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(refTargetDoc))
	}))
	t.Cleanup(remote.Close)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(
		filepath.Join(dir, "dog.yaml"), []byte("type: object\n"), 0o600,
	))
	raw := specWithRef(remote.URL+"/c.yaml#/components/schemas/Secret") + `components:
  schemas:
    Pet:
      type: object
      properties:
        remote: {$ref: "` + remote.URL + `/c.yaml#/components/schemas/Secret"}
      discriminator:
        propertyName: kind
        mapping: {dog: "./dog.yaml"}
`
	_, err := loadedLeakDescription(t, filepath.Join(dir, "openapi.yaml"), []byte(raw))
	require.NoError(t, err)
}

// ローカルの文書が直接参照するオリジンは、参照の解決順に関係なく制限しない。リモートの文書が
// 先に同じオリジンを参照しても読める。
func TestLoadOpenAPI3Spec_LocalSpec_ReferencedOriginAllowedInAnyOrder(t *testing.T) {
	t.Setenv("TEST", "true")
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(refTargetDoc))
	}))
	t.Cleanup(internal.Close)
	refInternal := []byte(fmt.Sprintf(
		"components: {schemas: {Secret: {$ref: %q}}}",
		internal.URL+"/x.yaml#/components/schemas/Secret",
	))
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(refInternal)
	}))
	t.Cleanup(remote.Close)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "b.yaml"), refInternal, 0o600))

	remoteRef := remote.URL + "/a.yaml#/components/schemas/Secret"
	localRef := "./b.yaml#/components/schemas/Secret"
	for _, refs := range [][2]string{{remoteRef, localRef}, {localRef, remoteRef}} {
		raw := specWithRef(refs[0]) + fmt.Sprintf(`components:
  schemas:
    A: {$ref: %q}
    B: {$ref: %q}
`, refs[0], refs[1])
		got, err := loadedLeakDescription(t, filepath.Join(dir, "openapi.yaml"), []byte(raw))
		require.NoError(t, err)
		require.Equal(t, "RESOLVED-FROM-REF", got)
	}
}

func TestSameOrigin(t *testing.T) {
	tests := []struct {
		a, b string
		want bool
	}{
		{"https://specs.example.com/a.yaml", "https://specs.example.com/b/c.yaml", true},
		{"https://specs.example.com/a.yaml", "https://SPECS.example.com:443/b.yaml", true},
		{"http://specs.example.com/a.yaml", "http://specs.example.com:80/b.yaml", true},
		{"https://specs.example.com/a.yaml", "http://specs.example.com/b.yaml", false},
		{"https://specs.example.com/a.yaml", "https://specs.example.com:8443/b.yaml", false},
		{"https://specs.example.com/a.yaml", "https://evil.example.com/b.yaml", false},
		{"https://example.com/a.yaml", "https://sub.example.com/b.yaml", false},
	}
	for _, tt := range tests {
		a, err := url.Parse(tt.a)
		require.NoError(t, err)
		b, err := url.Parse(tt.b)
		require.NoError(t, err)
		require.Equal(t, tt.want, sameOrigin(a, b), "%s vs %s", tt.a, tt.b)
	}
}
