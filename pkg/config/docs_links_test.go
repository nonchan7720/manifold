package config

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	codeFence    = regexp.MustCompile("(?ms)^[ \t]*```.*?^[ \t]*```[ \t]*$")
	markdownLink = regexp.MustCompile(`\]\(([^)\s]+)\)`)
	markdownHead = regexp.MustCompile(`(?m)^#{1,6} +(.+?) *$`)
	headingLink  = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
)

// TestDocsLinks は、文書の相対リンクの先のファイルと見出しが、本当にあるかを確かめる。
// 見出しを変えたときに、ほかのページや日本語版からのリンクを直し忘れるのを見つける。
func TestDocsLinks(t *testing.T) {
	anchors := map[string]map[string]bool{}
	checked := 0
	for _, path := range docsMarkdownFiles(t) {
		for _, m := range markdownLink.FindAllStringSubmatch(readMarkdown(t, path), -1) {
			link := m[1]
			if strings.Contains(link, "://") || strings.HasPrefix(link, "mailto:") {
				continue
			}
			file, fragment, hasFragment := strings.Cut(link, "#")
			target := path
			if file != "" {
				target = filepath.Join(filepath.Dir(path), file)
			}
			if _, err := os.Stat(target); !assert.NoErrorf(t, err, "%s: %s", path, link) {
				continue
			}
			if !hasFragment || filepath.Ext(target) != ".md" {
				continue
			}
			if anchors[target] == nil {
				anchors[target] = headingAnchors(readMarkdown(t, target))
			}
			checked++
			assert.Truef(t, anchors[target][fragment], "%s: no heading for %s", path, link)
		}
	}
	require.Greater(t, checked, 50)
}

func TestHeadingAnchors(t *testing.T) {
	got := headingAnchors("# `tools.file` (v1)\n## 設定、例（任意）\n## Same\n## Same\n## a [b](c.md)\n")
	require.Equal(t, map[string]bool{
		"toolsfile-v1": true, "設定例任意": true, "same": true, "same-1": true, "a-b": true,
	}, got)
}

// headingAnchors は、GitHub が見出しに付けるアンカーを返す。
func headingAnchors(markdown string) map[string]bool {
	anchors := map[string]bool{}
	seen := map[string]int{}
	for _, m := range markdownHead.FindAllStringSubmatch(markdown, -1) {
		text := strings.ToLower(headingLink.ReplaceAllString(m[1], "$1"))
		slug := strings.Map(func(r rune) rune {
			switch {
			case r == ' ':
				return '-'
			case r == '-' || r == '_' || unicode.In(r, unicode.L, unicode.M, unicode.N):
				return r
			default:
				return -1
			}
		}, text)
		if n := seen[slug]; n > 0 {
			anchors[slug+"-"+strconv.Itoa(n)] = true
		} else {
			anchors[slug] = true
		}
		seen[slug]++
	}
	return anchors
}

func readMarkdown(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	return codeFence.ReplaceAllString(string(raw), "")
}
