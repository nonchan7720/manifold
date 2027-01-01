package config

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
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
	topLevel := map[string]bool{includeKey: true}
	for field := range reflect.TypeFor[Config]().Fields() {
		topLevel[strings.ToLower(field.Tag.Get("mapstructure"))] = true
	}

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
				if !ok || !isConfigExample(settings, topLevel) {
					continue
				}
				checked++
				delete(settings, includeKey)
				var cfg Config
				decoder, err := mapstructure.NewDecoder(&mapstructure.DecoderConfig{
					Result:           &cfg,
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

// isConfigExample は、例が Manifold の設定かを返す。Kubernetes のマニフェストや OpenAPI の spec の
// 例は、最上位に設定の項目が 1 つも無いことで見分ける。
func isConfigExample(example map[string]any, topLevel map[string]bool) bool {
	for key := range example {
		if topLevel[strings.ToLower(key)] {
			return true
		}
	}
	return false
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
