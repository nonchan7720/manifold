package mcpsrv

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPromptSet_RestrictTemplates(t *testing.T) {
	restrict := func(t *testing.T, content string) error {
		t.Helper()
		set, err := parsePromptDocument(fmt.Appendf(nil,
			"prompts:\n  - name: p\n    messages:\n      - {role: user, content: %q}\n", content))
		require.NoError(t, err)
		return set.restrictTemplates()
	}
	for _, content := range []string{
		`plain`,
		`{{.a}} {{index . "pet-id"}}{{/* comment */}}`,
		`{{if and .a (eq .b "x")}}{{.a}}{{else if .b}}{{.b}}{{else}}none{{end}}`,
		`{{with .a}}{{.}}{{end}}`,
		`{{$x := .a}}{{if not .a}}{{$x = "default"}}{{end}}{{$x}}`,
		`{{if gt (len .a) 3}}{{slice .a 0 3}}{{end}}`,
	} {
		require.NoError(t, restrict(t, content), content)
	}
	for _, content := range []string{
		`{{range 100000000}}{{end}}`,
		`{{$x := "aaaa"}}{{range 40}}{{$x = printf "%s%s" $x $x}}{{end}}`,
		`{{define "a"}}{{template "a" .}}{{template "a" .}}{{end}}{{template "a" .}}`,
		`{{with print "aa" "aa"}}{{with print . .}}{{.}}{{end}}{{end}}`,
		`{{if .a}}x{{else}}{{.b | js | js}}{{end}}`,
		`{{if .a}}{{else}}{{range 1}}{{end}}{{end}}`,
		`{{len (print .a .a)}}`,
		`{{(html .a).b}}`,
	} {
		require.ErrorContains(t, restrict(t, content), "not allowed", content)
	}
}
