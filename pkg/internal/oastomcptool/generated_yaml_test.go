package oastomcptool

import (
	"bytes"
	"math/rand"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
	"github.com/stretchr/testify/require"
)

// roundTripCatalog は spec を持つカタログを書いて読み戻し、書いた YAML と読んだ spec を返す。
func roundTripCatalog(t *testing.T, spec map[string]any) (string, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, WriteGeneratedCatalog(&buf, &GeneratedCatalog{
		Version: GeneratedVersion, Format: SpecFormatOpenAPI3, Spec: spec,
	}))
	got, err := ReadGeneratedCatalog(strings.NewReader(buf.String()))
	require.NoError(t, err, buf.String())
	return buf.String(), got.Spec
}

// nestedSpec は s を、キー・値・配列の要素の各位置に置いた spec を返す。
func nestedSpec(s string) map[string]any {
	return map[string]any{
		"value": s,
		"list":  []any{s, "x", s},
		"deep": map[string]any{"list": []any{
			map[string]any{"a": s, "b": []any{[]any{s}, map[string]any{s: s, "z": "end"}}},
		}},
		s + "": map[string]any{s: s},
	}
}

func TestWriteGeneratedCatalog_StringsRoundTrip(t *testing.T) {
	for _, s := range []string{
		"tab\there", "\tlead", "a\r\nb", "a\rb", "\n", "\n\n", "\n  indented", "  indented\nb",
		"a\n  b\n", "a\n\n\n", "a\n \n", ".inf", "-.Inf", ".nan", "? a", "?", "<<", "1e+06", "1e-7",
		"0x1F", "1_000", "true", "null", "~", "", " ", "a: b", "a #b", "- a", "---", "...", "a\n---\nb",
		"%x", "@a", "`a`", "'a'", `"a"`, `a"b\c`, "{a}", "[a]", "a\u0085b", "a\u2028b", "\ufeffa",
		"\u0000", "\u001b[0m", "日本語: 説明\n次の行", "😀", "2020-01-01", "12:30:45", "!tag", "&a", "*a",
		"|", ">", "a:", "key:\tvalue", "a\n\tb", "a\n# b", "=",
	} {
		spec := nestedSpec(s)
		text, got := roundTripCatalog(t, spec)
		require.Equal(t, spec, got, "%q\n%s", s, text)
	}
}

func TestWriteGeneratedCatalog_RandomStringsRoundTrip(t *testing.T) {
	alphabet := []rune("ab1 0.-+:#?<>|&*!%@`'\"\\{}[],=~e_\t\n\n\r日\u0085\u2028")
	rnd := rand.New(rand.NewSource(1)) // 再現できる入力を作るため、種を固定する
	for range 3000 {
		s := make([]rune, 1+rnd.Intn(8))
		for i := range s {
			s[i] = alphabet[rnd.Intn(len(alphabet))]
		}
		spec := nestedSpec(string(s))
		text, got := roundTripCatalog(t, spec)
		require.Equal(t, spec, got, "%q\n%s", string(s), text)
	}
}

func TestWriteGeneratedCatalog_NumbersRoundTrip(t *testing.T) {
	for _, n := range []float64{
		0, 1, -1, 0.5, 999999, 1000000, 1e+20, 1e+21, 1.5e+21, 1e-7, -1e-7, 2147483647,
		9007199254740991, 5e-324, 1.7976931348623157e+308,
	} {
		text, got := roundTripCatalog(t, map[string]any{"n": n, "l": []any{n}})
		require.InDelta(t, n, got["n"], 0, text)
		require.InDelta(t, n, got["l"].([]any)[0], 0, text)
	}
}

// 読み戻せる値の書き方は変えない。変えると、コミット済みの tools.file に余計な差分が出る。
func TestWriteGeneratedCatalog_KeepsReadableOutput(t *testing.T) {
	g := &GeneratedCatalog{
		Version:     GeneratedVersion,
		Format:      SpecFormatOpenAPI3,
		GeneratedBy: "manifold test",
		Tools: []GeneratedTool{
			{Name: "a", Description: "line 1\n\n  line 2: x\n", InputSchema: map[string]any{
				"type": "object", "required": []string{}, "properties": map[string]any{},
			}},
		},
		Spec: map[string]any{
			"summary": "It's (a) test, ok?", "text": "a\nb", "ja": "説明: です", "n": 1.5, "t": true,
			"nil": nil, "200": map[string]any{"$ref": "#/components/x"}, "list": []any{"a", 1.0},
		},
	}
	var want, got bytes.Buffer
	enc := yaml.NewEncoder(&want, yaml.Indent(2), yaml.IndentSequence(true))
	require.NoError(t, enc.Encode(g))
	require.NoError(t, WriteGeneratedCatalog(&got, g))
	require.Equal(t, want.String(), got.String())
}
