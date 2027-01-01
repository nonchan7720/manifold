package client

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestHTTPClientsSetTransport は、本番コードが Transport を指定せずに http.Client を作っていないかを確かめる。
// Transport が nil の http.Client は http.DefaultTransport を使い、内部ネットワークへの接続を防がない。
// http.DefaultClient などの名前での利用は、golangci-lint の forbidigo が止める。
func TestHTTPClientsSetTransport(t *testing.T) {
	root := filepath.Join("..", "..")
	parsed := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") ||
			strings.HasSuffix(path, "_test.go") {
			return err
		}
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		parsed++
		for _, pos := range clientsWithoutTransport(file) {
			assert.Failf(t, "http.Client without Transport",
				"%s: use a client of pkg/internal/client", fset.Position(pos))
		}
		return nil
	})
	require.NoError(t, err)
	require.Greater(t, parsed, 100)
}

func TestClientsWithoutTransport(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want int
	}{
		{"empty literal", `import "net/http"; var c = &http.Client{}`, 1},
		{"other fields only", `import "net/http"; var c = http.Client{Timeout: 1}`, 1},
		{"nil transport", `import "net/http"; var c = http.Client{Transport: nil}`, 1},
		{"new", `import "net/http"; var c = new(http.Client)`, 1},
		{"zero value", `import "net/http"; var c http.Client`, 1},
		{"renamed import", `import h "net/http"; var c = h.Client{}`, 1},
		{"with transport", `import "net/http"; var c = http.Client{Transport: rt}`, 0},
		{"pointer variable", `import "net/http"; var c *http.Client`, 0},
		{"assigned variable", `import "net/http"; var c http.Client = d`, 0},
		{"another package", `import "example.com/http"; var c = http.Client{}`, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			file, err := parser.ParseFile(token.NewFileSet(), "x.go", "package x; "+tt.src, 0)
			require.NoError(t, err)
			assert.Len(t, clientsWithoutTransport(file), tt.want)
		})
	}
}

func clientsWithoutTransport(file *ast.File) []token.Pos {
	pkg := ""
	for _, spec := range file.Imports {
		if path, err := strconv.Unquote(spec.Path.Value); err == nil && path == "net/http" {
			pkg = "http"
			if spec.Name != nil {
				pkg = spec.Name.Name
			}
		}
	}
	isClient := func(e ast.Expr) bool {
		sel, ok := e.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Client" {
			return false
		}
		x, ok := sel.X.(*ast.Ident)
		return ok && pkg != "" && x.Name == pkg
	}

	var found []token.Pos
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CompositeLit:
			if isClient(n.Type) && !setsTransport(n) {
				found = append(found, n.Pos())
			}
		case *ast.CallExpr:
			if fn, ok := n.Fun.(*ast.Ident); ok && fn.Name == "new" && len(n.Args) == 1 &&
				isClient(n.Args[0]) {
				found = append(found, n.Pos())
			}
		case *ast.ValueSpec:
			if isClient(n.Type) && len(n.Values) == 0 {
				found = append(found, n.Pos())
			}
		}
		return true
	})
	return found
}

func setsTransport(lit *ast.CompositeLit) bool {
	for _, elt := range lit.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		key, ok := kv.Key.(*ast.Ident)
		if !ok || key.Name != "Transport" {
			continue
		}
		value, ok := kv.Value.(*ast.Ident)
		return !ok || value.Name != "nil"
	}
	return false
}
