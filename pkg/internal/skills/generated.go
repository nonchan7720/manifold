package skills

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"unicode/utf8"

	"github.com/goccy/go-yaml"
)

// Generated は tools.file の "skills" 節の 1 要素。生成時に $ref を解決した内容を持つので、
// 起動時に spec の外のファイルや URL を読まずに済む。
//
// SKILL.md は instructions（テンプレート）から起動時に組み立て直し、各ファイルの
// digest と size はそれと照合する。tools.overrides や include などツール名に効く設定が
// 生成時から変わっていれば、digest が合わなくなり、古いファイルとして検出できる。
type Generated struct {
	Name        string         `yaml:"name"`
	Description string         `yaml:"description"`
	Frontmatter map[string]any `yaml:"frontmatter,omitempty"`
	// Instructions は {{tool "..."}} を含む、レンダリング前の本文。
	Instructions string `yaml:"instructions"`
	// InstructionsEncoding は Instructions の符号化（GeneratedFile.Encoding と同じ）。
	InstructionsEncoding string `yaml:"instructionsEncoding,omitempty"`
	// Files は SKILL.md を先頭に、残りはパスの昇順。
	Files []GeneratedFile `yaml:"files"`
}

// GeneratedFile は tools.file のスキルのファイル 1 つ。
type GeneratedFile struct {
	Path string `yaml:"path"`
	// Digest と Size はレンダリング後の内容のもの。
	Digest string `yaml:"digest"`
	Size   int64  `yaml:"size"`
	// Encoding は Content の符号化。空なら UTF-8 のテキスト、"base64" ならバイナリ。
	Encoding string `yaml:"encoding,omitempty"`
	// Content は SKILL.md 以外のファイルの内容。SKILL.md は Generated.Instructions から組み立てる。
	Content string `yaml:"content,omitempty"`
}

const encodingBase64 = "base64"

// NewGenerated は s と、それをレンダリングした r から tools.file 用の要素を作る。
func NewGenerated(s Skill, r *Rendered) Generated {
	g := Generated{
		Name:        s.Name,
		Description: s.Description,
		Frontmatter: s.Frontmatter,
	}
	g.Instructions, g.InstructionsEncoding = encodeContent([]byte(s.Instructions))
	contents := make(map[string][]byte, len(s.Files))
	for _, f := range s.Files {
		contents[f.Path] = f.Content
	}
	for _, rf := range r.Files {
		gf := GeneratedFile{Path: rf.Path, Digest: rf.Digest, Size: rf.Size}
		if rf.Path != SkillFile {
			gf.Content, gf.Encoding = encodeContent(contents[rf.Path])
		}
		g.Files = append(g.Files, gf)
	}
	return g
}

// encodeContent は content を tools.file に書く文字列と符号化にする。UTF-8 のテキストで、
// YAML に書いて読み戻しても同じ文字列になるものはそのまま、それ以外（バイナリ、CRLF や
// 末尾の空白行など YAML のブロックで落ちる内容）は base64 にする。digest を変えないため。
func encodeContent(content []byte) (string, string) {
	if utf8.Valid(content) && yamlRoundTrips(string(content)) {
		return string(content), ""
	}
	return base64.StdEncoding.EncodeToString(content), encodingBase64
}

func yamlRoundTrips(s string) bool {
	type holder struct {
		V string `yaml:"v"`
	}
	raw, err := yaml.MarshalWithOptions(holder{V: s}, yaml.Indent(2), yaml.IndentSequence(true))
	if err != nil {
		return false
	}
	var out holder
	if err := yaml.NewDecoder(bytes.NewReader(raw)).Decode(&out); err != nil {
		return false
	}
	return out.V == s
}

func decodeContent(text, encoding string) ([]byte, error) {
	switch encoding {
	case "":
		return []byte(text), nil
	case encodingBase64:
		return base64.StdEncoding.DecodeString(text)
	default:
		return nil, fmt.Errorf("unknown encoding %q", encoding)
	}
}

// Skill は g をレンダリング前のスキルに戻す。
func (g Generated) Skill() (Skill, error) {
	if err := ValidateName(g.Name); err != nil {
		return Skill{}, fmt.Errorf("skill %q: %w", g.Name, err)
	}
	fm, err := NormalizeFrontmatter(g.Frontmatter)
	if err != nil {
		return Skill{}, fmt.Errorf("skill %q: frontmatter: %w", g.Name, err)
	}
	instructions, err := decodeContent(g.Instructions, g.InstructionsEncoding)
	if err != nil {
		return Skill{}, fmt.Errorf("skill %q: instructions: %w", g.Name, err)
	}
	s := Skill{
		Name:         g.Name,
		Description:  g.Description,
		Frontmatter:  fm,
		Instructions: string(instructions),
	}
	for _, f := range g.Files {
		if f.Path == SkillFile {
			continue
		}
		if err := ValidateFilePath(f.Path); err != nil {
			return Skill{}, fmt.Errorf("skill %q: %w", g.Name, err)
		}
		content, err := decodeContent(f.Content, f.Encoding)
		if err != nil {
			return Skill{}, fmt.Errorf("skill %q: file %q: %w", g.Name, f.Path, err)
		}
		s.Files = append(s.Files, ResourceFile{Path: f.Path, Content: content})
	}
	return s, nil
}

// Verify は g に記録された各ファイルの digest と size が、レンダリング結果 r と
// 一致するかを確かめる。違いがあれば最初の 1 つをエラーにする。
func (g Generated) Verify(r *Rendered) error {
	want := make(map[string]GeneratedFile, len(g.Files))
	for _, f := range g.Files {
		want[f.Path] = f
	}
	for _, rf := range r.Files {
		gf, ok := want[rf.Path]
		if !ok {
			return fmt.Errorf("skill %q: file %q missing from generated file", g.Name, rf.Path)
		}
		if gf.Digest != rf.Digest || gf.Size != rf.Size {
			return fmt.Errorf("skill %q: file %q differs from generated file", g.Name, rf.Path)
		}
		delete(want, rf.Path)
	}
	for p := range want {
		return fmt.Errorf("skill %q: file %q not produced by spec", g.Name, p)
	}
	return nil
}
