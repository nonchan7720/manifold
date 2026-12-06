package skills

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
	"github.com/stretchr/testify/require"
)

func TestValidateName(t *testing.T) {
	for _, name := range []string{"a", "adopt-pet", "pdf2-text", strings.Repeat("a", 64)} {
		require.NoError(t, ValidateName(name), name)
	}
	for _, name := range []string{
		"", "Adopt", "-a", "a-", "a--b", "a_b", "a b", "ペット", strings.Repeat("a", 65),
	} {
		require.Error(t, ValidateName(name), name)
	}
}

func TestValidateFilePath(t *testing.T) {
	for _, p := range []string{"a.md", "references/status.md", "a/b/c.txt", "..a", "a..", "a/..b.md"} {
		require.NoError(t, ValidateFilePath(p), p)
	}
	for _, p := range []string{
		"", "SKILL.md", "/abs.md", "../x.md", "a/../b.md", "./a.md", "a//b.md", "a\\b.md", ".", "a/", "..", "a/..",
	} {
		require.Error(t, ValidateFilePath(p), p)
	}
}

func TestParseDeclarations(t *testing.T) {
	xmcp := map[string]any{"skills": []any{
		map[string]any{
			"name":         "adopt-pet",
			"description":  "ペットを探す",
			"instructions": map[string]any{"$ref": "./SKILL.md"},
			"files": map[string]any{
				"references/status.md": map[string]any{"$ref": "./status.md"},
				"a.md":                 map[string]any{"$ref": "./a.md"},
			},
			"frontmatter": map[string]any{"license": "Apache-2.0"},
		},
		map[string]any{"name": "inline", "description": "d", "instructions": "do it"},
	}}
	decls, err := ParseDeclarations(xmcp)
	require.NoError(t, err)
	require.Len(t, decls, 2)
	require.Equal(t, "./SKILL.md", decls[0].Instructions.Ref)
	require.Equal(t, "do it", decls[1].Instructions.Text)
	// files はパスの昇順。
	require.Equal(t, "a.md", decls[0].Files[0].Path)
	require.Equal(t, map[string]any{"license": "Apache-2.0"}, decls[0].Frontmatter)

	// skills が無ければ nil。
	decls, err = ParseDeclarations(map[string]any{"other": 1})
	require.NoError(t, err)
	require.Nil(t, decls)
	decls, err = ParseDeclarations(nil)
	require.NoError(t, err)
	require.Nil(t, decls)
}

func TestParseDeclarations_Invalid(t *testing.T) {
	base := func(mut func(map[string]any)) any {
		d := map[string]any{"name": "a", "description": "d", "instructions": "x"}
		mut(d)
		return map[string]any{"skills": []any{d}}
	}
	files := func(n int) map[string]any {
		m := map[string]any{}
		for i := range n {
			m[fmt.Sprintf("f%d.md", i)] = map[string]any{"$ref": "x"}
		}
		return m
	}
	for _, tc := range []struct {
		name    string
		xmcp    any
		wantErr string
	}{
		{"skills not array", map[string]any{"skills": "x"}, "must be an array"},
		{"not object", map[string]any{"skills": []any{"x"}}, "must be an object"},
		{"bad name", base(func(d map[string]any) { d["name"] = "Bad_Name" }), "name"},
		{"missing name", base(func(d map[string]any) { delete(d, "name") }), "name is required"},
		{"missing description", base(func(d map[string]any) { delete(d, "description") }), "description is required"},
		{"empty description", base(func(d map[string]any) { d["description"] = "  " }), "description is required"},
		{"long description", base(func(d map[string]any) { d["description"] = strings.Repeat("あ", 1025) }), "description exceeds"},
		{"missing instructions", base(func(d map[string]any) { delete(d, "instructions") }), "instructions: is required"},
		{"unknown field", base(func(d map[string]any) { d["extra"] = 1 }), `unknown field "extra"`},
		{"bad file path", base(func(d map[string]any) {
			d["files"] = map[string]any{"../x": map[string]any{"$ref": "x"}}
		}), "clean relative path"},
		{"reserved file path", base(func(d map[string]any) {
			d["files"] = map[string]any{"SKILL.md": map[string]any{"$ref": "x"}}
		}), "reserved"},
		{"file without ref", base(func(d map[string]any) {
			d["files"] = map[string]any{"a.md": map[string]any{}}
		}), "$ref must be a non-empty string"},
		{"too many files", base(func(d map[string]any) { d["files"] = files(MaxFiles) }), "at most"},
		{"reserved frontmatter", base(func(d map[string]any) {
			d["frontmatter"] = map[string]any{"name": "x"}
		}), "must be set on the skill itself"},
		{"duplicate", map[string]any{"skills": []any{
			map[string]any{"name": "a", "description": "d", "instructions": "x"},
			map[string]any{"name": "a", "description": "d", "instructions": "x"},
		}}, "duplicate skill name"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseDeclarations(tc.xmcp)
			require.Error(t, err)
			require.Contains(t, err.Error(), tc.wantErr)
		})
	}
	// 上限ちょうど（511 ファイル + SKILL.md）は通る。
	_, err := ParseDeclarations(base(func(d map[string]any) { d["files"] = files(MaxFiles - 1) }))
	require.NoError(t, err)
}

func mapReader(files map[string]string) RefReader {
	return func(_ context.Context, ref string, _ int64) ([]byte, error) {
		s, ok := files[ref]
		if !ok {
			return nil, errors.New("not found: " + ref)
		}
		return []byte(s), nil
	}
}

func identityTool(id string) (string, error) { return "tool_" + id, nil }

func TestResolveAndRender(t *testing.T) {
	decls, err := ParseDeclarations(map[string]any{"skills": []any{map[string]any{
		"name":         "adopt-pet",
		"description":  `ペットを "探す" & 注文する`,
		"instructions": map[string]any{"$ref": "body.md"},
		"files":        map[string]any{"references/status.md": map[string]any{"$ref": "status.md"}},
		"frontmatter": map[string]any{
			"license":  "Apache-2.0",
			"metadata": map[string]any{"version": 2, "tags": []any{"a", "b"}},
		},
	}}})
	require.NoError(t, err)
	resolved, err := Resolve(context.Background(), decls, mapReader(map[string]string{
		"body.md":   "1. {{tool \"findPetsByStatus\"}} で探す\n2. {{tool \"placeOrder\"}}\n",
		"status.md": "# status\n",
	}))
	require.NoError(t, err)

	r, err := resolved[0].Render(identityTool)
	require.NoError(t, err)
	require.Len(t, r.Files, 2)
	require.Equal(t, SkillFile, r.Files[0].Path)
	require.Equal(t, "references/status.md", r.Files[1].Path)

	skillMD := string(r.Files[0].Content)
	require.Contains(t, skillMD, "1. tool_findPetsByStatus で探す\n2. tool_placeOrder\n")
	require.True(t, strings.HasPrefix(skillMD, "---\nname: \"adopt-pet\"\n"))

	// frontmatter は YAML として読め、listing 用の frontmatter と一致する。
	parts := strings.SplitN(skillMD, "---\n", 3)
	require.Len(t, parts, 3)
	var parsed map[string]any
	require.NoError(t, yaml.Unmarshal([]byte(parts[1]), &parsed))
	normalized, err := NormalizeFrontmatter(parsed)
	require.NoError(t, err)
	require.Equal(t, r.Frontmatter, normalized)
	require.Equal(t, `ペットを "探す" & 注文する`, r.Frontmatter["description"])

	// digest と size は内容のもの。
	for _, f := range r.Files {
		require.Equal(t, Digest(f.Content), f.Digest)
		require.Equal(t, int64(len(f.Content)), f.Size)
	}
	require.Equal(t, "text/markdown", r.Files[0].MIMEType)

	// 同じ入力は同じ digest になる。
	r2, err := resolved[0].Render(identityTool)
	require.NoError(t, err)
	require.Equal(t, r.Files[0].Digest, r2.Files[0].Digest)
}

func TestRender_ToolErrors(t *testing.T) {
	s := Skill{Name: "a", Description: "d", Instructions: `use {{tool "missing"}}`}
	_, err := s.Render(
		func(id string) (string, error) { return "", fmt.Errorf("unknown operationId %q", id) },
	)
	require.Error(t, err)
	require.Contains(t, err.Error(), `unknown operationId "missing"`)
	require.Contains(t, err.Error(), `skill "a"`)

	for _, text := range []string{"{{tool}}", "{{.foo}}", "{{ if }}"} {
		_, err := Skill{Name: "a", Description: "d", Instructions: text}.Render(identityTool)
		require.Error(t, err, text)
	}
	// 波括弧を文字として出したいときは {{"{{"}} と書ける。
	r, err := Skill{
		Name:         "a",
		Description:  "d",
		Instructions: `literal {{"{{"}} ok`,
	}.Render(
		identityTool,
	)
	require.NoError(t, err)
	require.Contains(t, string(r.Files[0].Content), "literal {{ ok")
}

func TestRender_Limits(t *testing.T) {
	files := make([]ResourceFile, MaxFiles) // SKILL.md と合わせて 513 個
	for i := range files {
		files[i] = ResourceFile{Path: fmt.Sprintf("f%d.md", i), Content: []byte("x")}
	}
	_, err := Skill{
		Name:         "a",
		Description:  "d",
		Instructions: "x",
		Files:        files,
	}.Render(
		identityTool,
	)
	require.ErrorContains(t, err, "exceed the limit of 512")
	_, err = Skill{
		Name:         "a",
		Description:  "d",
		Instructions: "x",
		Files:        files[:MaxFiles-1],
	}.Render(
		identityTool,
	)
	require.NoError(t, err)

	big := []ResourceFile{{Path: "big.bin", Content: bytes.Repeat([]byte("x"), MaxTotalSize)}}
	_, err = Skill{Name: "a", Description: "d", Instructions: "x", Files: big}.Render(identityTool)
	require.ErrorContains(t, err, "exceeds the limit")
}

// Resolve は残りの合計サイズの予算（スキルごとに MaxTotalSize から始まる）を read に渡す。
func TestResolve_PassesRemainingBudgetToReader(t *testing.T) {
	decls, err := ParseDeclarations(map[string]any{"skills": []any{map[string]any{
		"name": "a", "description": "d",
		"instructions": map[string]any{"$ref": "i.md"},
		"files": map[string]any{
			"a.bin": map[string]any{"$ref": "a"},
			"b.bin": map[string]any{"$ref": "b"},
		},
	}, map[string]any{
		"name": "b", "description": "d",
		"instructions": map[string]any{"$ref": "i.md"},
	}}})
	require.NoError(t, err)
	var limits []int64
	read := func(_ context.Context, ref string, limit int64) ([]byte, error) {
		limits = append(limits, limit)
		return bytes.Repeat([]byte("x"), map[string]int{"i.md": 10, "a": 100, "b": 1000}[ref]), nil
	}
	_, err = Resolve(context.Background(), decls, read)
	require.NoError(t, err)
	require.Equal(t, []int64{
		MaxTotalSize, MaxTotalSize - 10, MaxTotalSize - 110, // 1 つ目のスキル
		MaxTotalSize, // 2 つ目のスキルは予算が戻る
	}, limits)
}

func TestResolve_ReadError(t *testing.T) {
	decls, err := ParseDeclarations(map[string]any{"skills": []any{map[string]any{
		"name": "a", "description": "d",
		"instructions": map[string]any{"$ref": "missing.md"},
	}}})
	require.NoError(t, err)
	_, err = Resolve(context.Background(), decls, mapReader(nil))
	require.ErrorContains(t, err, "not found: missing.md")

	decls[0].Instructions = Source{Ref: "empty.md"}
	_, err = Resolve(context.Background(), decls, mapReader(map[string]string{"empty.md": "  \n"}))
	require.ErrorContains(t, err, "is empty")
}

func TestGenerated_RoundTrip(t *testing.T) {
	skill := Skill{
		Name:         "a",
		Description:  "d",
		Frontmatter:  map[string]any{"license": "MIT", "metadata": map[string]any{"n": float64(1)}},
		Instructions: "step {{tool \"x\"}}\r\nwith CRLF\n\n  \n",
		Files: []ResourceFile{
			{Path: "plain.md", Content: []byte("# plain\n")},
			{Path: "crlf.txt", Content: []byte("a\r\nb\r\n")},
			{Path: "bin/data.bin", Content: []byte{0xff, 0xfe, 0x00}},
		},
	}
	rendered, err := skill.Render(identityTool)
	require.NoError(t, err)
	g := NewGenerated(skill, rendered)

	// YAML を経由しても内容が変わらない。
	raw, err := yaml.Marshal(struct {
		Skills []Generated `yaml:"skills"`
	}{[]Generated{g}})
	require.NoError(t, err)
	var back struct {
		Skills []Generated `yaml:"skills"`
	}
	require.NoError(t, yaml.Unmarshal(raw, &back))

	restored, err := back.Skills[0].Skill()
	require.NoError(t, err)
	require.Equal(t, skill.Instructions, restored.Instructions)
	require.ElementsMatch(t, skill.Files, restored.Files)

	again, err := restored.Render(identityTool)
	require.NoError(t, err)
	require.NoError(t, back.Skills[0].Verify(again))

	// ツール名が変わると digest が合わなくなる（tools.overrides の変更など）。
	renamed, err := restored.Render(func(id string) (string, error) { return "renamed_" + id, nil })
	require.NoError(t, err)
	require.ErrorContains(t, back.Skills[0].Verify(renamed), "SKILL.md")

	// plain なテキストはそのまま書く。
	require.Equal(t, "# plain\n", g.Files[3].Content) // SKILL.md の後はパスの昇順（bin, crlf, plain）
}

// 空の本文・不正な UTF-8 のエラーに、$ref のクエリ・ユーザー情報（署名付き URL の秘匿値）を出さない。
func TestResolve_ErrorsRedactRef(t *testing.T) {
	const ref = "https://user:pw@example.com/SKILL.md?token=s3cret#frag"
	decls := []Declaration{{Name: "a", Instructions: Source{Ref: ref}}}
	for name, body := range map[string][]byte{
		"empty body":    []byte("  \n"),
		"invalid UTF-8": {0xff, 0xfe},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Resolve(
				t.Context(),
				decls,
				func(context.Context, string, int64) ([]byte, error) {
					return body, nil
				},
			)
			require.Error(t, err)
			for _, secret := range []string{"s3cret", "pw", "frag"} {
				require.NotContains(t, err.Error(), secret)
			}
			require.Contains(t, err.Error(), "https://example.com/SKILL.md")
		})
	}
}
