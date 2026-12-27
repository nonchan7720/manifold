package oastomcptool

import (
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/ast"
)

// encodeCatalogYAML は v を YAML で w に書く。
//
// go-yaml は、文中のタブや "\r"、".inf"、"1e+06" などを、読み戻すと別の値になる形で書く。
// tools.file は埋め込んだ spec からツールを作り直すので、値が変わると起動できなかったり、
// 違う内容のツールを配信したりする。そうした値だけ書き方を変え、ほかの出力は変えない
// （コミット済みのファイルに余計な差分を出さないため）。
func encodeCatalogYAML(w io.Writer, v any) error {
	enc := yaml.NewEncoder(w, yaml.Indent(2), yaml.IndentSequence(true))
	node, err := enc.EncodeToNode(v)
	if err != nil {
		return err
	}
	ast.Walk(yamlScalarFixer{}, node)
	_, err = fmt.Fprintln(w, strings.TrimRight(node.String(), "\n"))
	return err
}

// yamlScalarFixer は、読み戻せない書き方のスカラーを直す ast.Visitor。
type yamlScalarFixer struct{}

func (f yamlScalarFixer) Visit(node ast.Node) ast.Visitor {
	switch n := node.(type) {
	case *ast.MappingValueNode:
		if key, ok := n.Key.(*ast.StringNode); ok {
			quoteUnless(key, yamlKeyRoundTrips)
		}
		if n.Value != nil {
			ast.Walk(f, n.Value)
		}
		return nil // キーは上で済ませたので、値として見直さない。
	case *ast.StringNode:
		quoteUnless(n, yamlValueRoundTrips)
	case *ast.FloatNode:
		// go-yaml は、小数点の無い指数表記（"1e+06"）を文字列として読む。
		if mantissa, exponent, ok := strings.Cut(n.Token.Value, "e"); ok &&
			!strings.Contains(mantissa, ".") {
			n.Token.Value = mantissa + ".0e" + exponent
		}
	}
	return f
}

// quoteUnless は、n をそのまま書くと読み戻せないとき（roundTrips が false）に、二重引用符で囲む。
// go-yaml が囲んだ文字列は、n.Value も引用符から始まる。
func quoteUnless(n *ast.StringNode, roundTrips func(string) bool) {
	if strings.HasPrefix(n.Value, `"`) || plainYAMLWords.MatchString(n.Value) ||
		roundTrips(n.Value) {
		return
	}
	n.Value = strconv.Quote(n.Value)
}

// plainYAMLWords は、引用符が要らないと分かっている、よくある文字列。読み戻しの確認を省く。
var plainYAMLWords = regexp.MustCompile(`^[A-Za-z/][A-Za-z0-9_/{}.,()-]*( [A-Za-z0-9_/{}.,()]+)*$`)

func yamlValueRoundTrips(s string) bool {
	// 末尾が 2 つ以上の改行だと、置く位置によって改行の数が変わる。
	if strings.HasSuffix(s, "\n\n") {
		return false
	}
	// ネストした位置と同じ書き方で確かめる（複数行の文字列は字下げが付く）。
	raw, err := yaml.MarshalWithOptions(
		map[string][]map[string]string{"k": {{"a": s, "b": "end"}}},
		yaml.Indent(2), yaml.IndentSequence(true),
	)
	if err != nil {
		return false
	}
	var got map[string][]map[string]any
	if err := yaml.Unmarshal(raw, &got); err != nil || len(got["k"]) != 1 {
		return false
	}
	return got["k"][0]["a"] == s && got["k"][0]["b"] == "end"
}

func yamlKeyRoundTrips(s string) bool {
	raw, err := yaml.Marshal(map[string]map[string]string{"k": {s: "v"}})
	if err != nil {
		return false
	}
	var got map[string]map[string]any
	if err := yaml.Unmarshal(raw, &got); err != nil {
		return false
	}
	return len(got["k"]) == 1 && got["k"][s] == "v"
}
