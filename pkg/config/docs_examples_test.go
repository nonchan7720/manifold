package config

import (
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/go-viper/mapstructure/v2"
	"github.com/goccy/go-yaml"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	yamlFence = regexp.MustCompile("(?ms)^[ \t]*```ya?ml[ \t]*\n(.*?)^[ \t]*```")
	envRef    = regexp.MustCompile(`\$\{[^}:]+(:-([^}]*))?\}`)
)

// TestDocsYAMLExamples_KnownKeys は、文書の設定例にある項目が、設定の構造体に本当にあるかを確かめる。
// 項目の名前を変えたときの直し忘れや、その場所では使えない項目（agents の auth.jwt など）を見つける。
// 断片の例が多いので、必須項目がそろっているかや、値どうしの組み合わせは見ない。
func TestDocsYAMLExamples_KnownKeys(t *testing.T) {
	checked := 0
	for _, path := range docsMarkdownFiles(t) {
		raw, err := os.ReadFile(path)
		require.NoError(t, err)
		for _, block := range yamlFence.FindAllSubmatchIndex(raw, -1) {
			line := 1 + strings.Count(string(raw[:block[2]]), "\n")
			// 環境変数の参照は、既定値があればそれに、なければ空に置き換える。
			example := envRef.ReplaceAllStringFunc(
				string(raw[block[2]:block[3]]),
				func(ref string) string {
					if m := envRef.FindStringSubmatch(ref); m[1] != "" {
						return m[2]
					}
					return ""
				},
			)
			dec := yaml.NewDecoder(strings.NewReader(example))
			for {
				var doc any
				err := dec.Decode(&doc)
				if errors.Is(err, io.EOF) {
					break
				}
				require.NoError(t, err, "%s:%d: invalid YAML example", path, line)
				settings, ok := doc.(map[string]any)
				if !ok || isOtherDocument(settings) {
					continue
				}
				checked++
				delete(settings, includeKey)
				decoder, err := mapstructure.NewDecoder(&mapstructure.DecoderConfig{
					Result:           exampleTarget(settings),
					WeaklyTypedInput: true,
					ErrorUnused:      true,
					DecodeHook:       configDecodeHook(),
				})
				require.NoError(t, err)
				assert.NoError(t, decoder.Decode(settings), "%s:%d", path, line)
			}
		}
	}
	// 例を読み取れなくなったとき（フェンスの書き方が変わったなど）に、何も確かめずに通さない。
	require.Greater(t, checked, 50)
}

// otherDocuments は、文書に載せている Manifold の設定以外の YAML を、最上位の項目の組で表す。
// ここに無い例は設定とみなす。「知っている設定の項目が無い例」を除外すると、最上位の項目を
// 書き間違えた例まで確かめずに通してしまうため、除外する側を挙げる。
var otherDocuments = [][]string{
	{"bundles", "services"}, // OPA の設定
	{"paths"},               // OpenAPI の spec
	{"prompts"},             // tools.promptsFile の文書
	{"spec"},                // Kubernetes のマニフェストの一部
	{"containers", "volumes"},
	{"tools"}, // openapi generate が書くファイル
	{"format", "generatedBy", "source", "spec", "tools", "version"},
}

func isOtherDocument(example map[string]any) bool {
	if example["apiVersion"] != nil && example["kind"] != nil {
		return true
	}
	keys := slices.Sorted(maps.Keys(example))
	return slices.ContainsFunc(otherDocuments, func(other []string) bool {
		return slices.Equal(keys, other)
	})
}

// exampleTarget は、例を読み込む先を返す。設定の途中から書いた例は、その部分の構造体に読み込む。
func exampleTarget(example map[string]any) any {
	switch {
	case example["operationOverrides"] != nil:
		return &operationOverridesDocument{}
	case example["unknownClient"] != nil:
		return &OAuth2{}
	default:
		return &Config{}
	}
}

func TestIsOtherDocument(t *testing.T) {
	tests := []struct {
		name    string
		example map[string]any
		want    bool
	}{
		{"configuration", map[string]any{"gateway": nil}, false},
		{"misspelled top-level key", map[string]any{"fileFetchh": nil}, false},
		{"known document with an extra key", map[string]any{"spec": 1, "gatewai": 1}, false},
		{"kubernetes manifest", map[string]any{"apiVersion": "v1", "kind": "Pod", "spec": 1}, true},
		{"openapi spec", map[string]any{"paths": 1}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, isOtherDocument(tt.example))
		})
	}
}

func docsMarkdownFiles(t *testing.T) []string {
	t.Helper()
	root := filepath.Join("..", "..")
	var files []string
	for _, pattern := range []string{"README*.md", "docs/*.md", "examples/*/README*.md"} {
		matches, err := filepath.Glob(filepath.Join(root, pattern))
		require.NoError(t, err)
		require.NotEmpty(t, matches, pattern)
		files = append(files, matches...)
	}
	return files
}
