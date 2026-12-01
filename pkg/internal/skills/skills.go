// Package skills は OpenAPI の x-mcp.skills で宣言した Agent Skills を、
// Skills over MCP（SEP-2640, io.modelcontextprotocol/skills 拡張）で配信できる形に
// 組み立てる。
//
// 宣言（Declaration）の解釈と検証、$ref の解決（Resolve）、本文中の
// {{tool "<operationId>"}} のレンダリングと SKILL.md の組み立て（Skill.Render）、
// 各ファイルの sha256 digest と size の計算、tools.file に載せる形（Generated）を担う。
// MCP のプロトコル（skills/list・skills/get・resources/read）は mcpsrv が扱う。
package skills

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"mime"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"text/template"
	"unicode/utf8"
)

const (
	// Extension は Skills 拡張の ID（capabilities.extensions のキー）。
	Extension = "io.modelcontextprotocol/skills"
	// SkillFile は各スキルの必須ファイル名。
	SkillFile = "SKILL.md"

	// MaxFiles は SEP-2640 の 1 スキルあたりのファイル数の上限（SKILL.md を含む）。
	MaxFiles = 512
	// MaxTotalSize は SEP-2640 の 1 スキルあたりの合計サイズの上限（16 MiB）。
	MaxTotalSize = 16 << 20

	// MaxNameLength は Agent Skills の name の最大文字数。
	MaxNameLength = 64
	// MaxDescriptionLength は Agent Skills の description の最大文字数。
	MaxDescriptionLength = 1024
)

// nameRegex は Agent Skills の name の規約: 小文字英数とハイフンで、先頭と末尾に
// ハイフンを置かず、ハイフンを連続させない。長さは別に検査する。
var nameRegex = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// plainKeyRegex は frontmatter のキーをそのまま（引用符なしで）書ける文字列。
var plainKeyRegex = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`)

// ValidateName は Agent Skills の name の規約に合っているかを検査する。
func ValidateName(name string) error {
	switch {
	case name == "":
		return errors.New("name is required")
	case len(name) > MaxNameLength:
		return fmt.Errorf("name %q exceeds %d characters", name, MaxNameLength)
	case !nameRegex.MatchString(name):
		return fmt.Errorf(
			"name %q must consist of lowercase letters, digits and single hyphens, "+
				"and must not start or end with a hyphen", name,
		)
	}
	return nil
}

// ValidateFilePath はスキル内のファイルの相対パスを検査する。区切りは "/" で、
// 絶対パス・".." や "." の要素・空の要素・バックスラッシュは認めない。SKILL.md は
// instructions から組み立てるので予約する。
func ValidateFilePath(p string) error {
	switch {
	case p == "":
		return errors.New("file path is empty")
	case p == SkillFile:
		return fmt.Errorf("file path %q is reserved for instructions", SkillFile)
	case strings.ContainsAny(p, "\\\x00"):
		return fmt.Errorf("file path %q contains an invalid character", p)
	case strings.HasPrefix(p, "/") || path.Clean(p) != p || p == "." || p == ".." ||
		strings.HasPrefix(p, "../"):
		return fmt.Errorf("file path %q must be a clean relative path", p)
	}
	return nil
}

// Declaration は x-mcp.skills の 1 要素。
type Declaration struct {
	Name         string
	Description  string
	Instructions Source
	// Files はスキル内のパス → 取得元。パスの昇順。
	Files       []FileDeclaration
	Frontmatter map[string]any
}

// FileDeclaration は files の 1 要素。
type FileDeclaration struct {
	Path string
	Ref  string
}

// Source は instructions の取得元。インラインのテキストか $ref のどちらか。
type Source struct {
	Text string
	Ref  string
}

// ParseDeclarations は x-mcp 拡張の値（ドキュメントのルートの "x-mcp"）から
// skills を読み取って検証する。skills が無ければ nil を返す。
func ParseDeclarations(xmcp any) ([]Declaration, error) {
	if xmcp == nil {
		return nil, nil
	}
	obj, ok := xmcp.(map[string]any)
	if !ok {
		// x-mcp の他の用途（ドキュメント直下に別の形で置く等）には干渉しない。
		return nil, nil
	}
	raw, ok := obj["skills"]
	if !ok || raw == nil {
		return nil, nil
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("x-mcp.skills must be an array, got %T", raw)
	}
	decls := make([]Declaration, 0, len(list))
	seen := make(map[string]struct{}, len(list))
	for i, item := range list {
		d, err := parseDeclaration(item)
		if err != nil {
			return nil, fmt.Errorf("x-mcp.skills[%d]: %w", i, err)
		}
		if _, dup := seen[d.Name]; dup {
			return nil, fmt.Errorf("x-mcp.skills[%d]: duplicate skill name %q", i, d.Name)
		}
		seen[d.Name] = struct{}{}
		decls = append(decls, d)
	}
	return decls, nil
}

func parseDeclaration(item any) (Declaration, error) {
	var d Declaration
	obj, ok := item.(map[string]any)
	if !ok {
		return d, fmt.Errorf("must be an object, got %T", item)
	}
	for key := range obj {
		switch key {
		case "name", "description", "instructions", "files", "frontmatter":
		default:
			return d, fmt.Errorf("unknown field %q", key)
		}
	}
	var err error
	if d.Name, err = stringField(obj, "name"); err != nil {
		return d, err
	}
	if err := ValidateName(d.Name); err != nil {
		return d, err
	}
	if d.Description, err = stringField(obj, "description"); err != nil {
		return d, err
	}
	if err := validateDescription(d.Description); err != nil {
		return d, err
	}
	if d.Instructions, err = parseSource(obj["instructions"]); err != nil {
		return d, fmt.Errorf("instructions: %w", err)
	}
	if d.Files, err = parseFiles(obj["files"]); err != nil {
		return d, fmt.Errorf("files: %w", err)
	}
	if d.Frontmatter, err = parseFrontmatter(obj["frontmatter"]); err != nil {
		return d, fmt.Errorf("frontmatter: %w", err)
	}
	return d, nil
}

func validateDescription(desc string) error {
	switch {
	case strings.TrimSpace(desc) == "":
		return errors.New("description is required")
	case utf8.RuneCountInString(desc) > MaxDescriptionLength:
		return fmt.Errorf("description exceeds %d characters", MaxDescriptionLength)
	}
	return nil
}

func stringField(obj map[string]any, key string) (string, error) {
	v, ok := obj[key]
	if !ok {
		return "", fmt.Errorf("%s is required", key)
	}
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("%s must be a string, got %T", key, v)
	}
	return s, nil
}

// parseSource は文字列（インライン）か {$ref: <string>} を読む。
func parseSource(v any) (Source, error) {
	switch x := v.(type) {
	case nil:
		return Source{}, errors.New("is required")
	case string:
		if strings.TrimSpace(x) == "" {
			return Source{}, errors.New("must not be empty")
		}
		return Source{Text: x}, nil
	case map[string]any:
		ref, err := refField(x)
		if err != nil {
			return Source{}, err
		}
		return Source{Ref: ref}, nil
	default:
		return Source{}, fmt.Errorf("must be a string or {$ref: ...}, got %T", v)
	}
}

func refField(obj map[string]any) (string, error) {
	for key := range obj {
		if key != "$ref" {
			return "", fmt.Errorf("unknown field %q (only $ref is allowed)", key)
		}
	}
	ref, ok := obj["$ref"].(string)
	if !ok || strings.TrimSpace(ref) == "" {
		return "", errors.New("$ref must be a non-empty string")
	}
	return ref, nil
}

func parseFiles(v any) ([]FileDeclaration, error) {
	if v == nil {
		return nil, nil
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("must be an object, got %T", v)
	}
	if len(obj) > MaxFiles-1 {
		return nil, fmt.Errorf("has %d files; at most %d (SKILL.md included in %d)",
			len(obj), MaxFiles-1, MaxFiles)
	}
	files := make([]FileDeclaration, 0, len(obj))
	for _, p := range slices.Sorted(maps.Keys(obj)) {
		if err := ValidateFilePath(p); err != nil {
			return nil, err
		}
		entry, ok := obj[p].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%q: must be {$ref: ...}, got %T", p, obj[p])
		}
		ref, err := refField(entry)
		if err != nil {
			return nil, fmt.Errorf("%q: %w", p, err)
		}
		files = append(files, FileDeclaration{Path: p, Ref: ref})
	}
	return files, nil
}

// parseFrontmatter は name と description 以外の frontmatter の項目を、JSON 互換の
// 値に正規化して返す。name と description は宣言側の同名フィールドで指定する。
func parseFrontmatter(v any) (map[string]any, error) {
	if v == nil {
		return nil, nil //nolint: nilnil // frontmatter が無いのは正常（nil のマップ）
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("must be an object, got %T", v)
	}
	for _, reserved := range []string{"name", "description"} {
		if _, ok := obj[reserved]; ok {
			return nil, fmt.Errorf(
				"%q must be set on the skill itself, not in frontmatter",
				reserved,
			)
		}
	}
	return NormalizeFrontmatter(obj)
}

// NormalizeFrontmatter は m を JSON を経由した値（map[string]any / []any / float64 /
// string / bool）に正規化する。YAML の整数と JSON の浮動小数点の違いで
// digest や差分が揺れないようにするため。
func NormalizeFrontmatter(m map[string]any) (map[string]any, error) {
	if len(m) == 0 {
		return nil, nil //nolint: nilnil // 項目が無いのは正常（nil のマップ）
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return nil, fmt.Errorf("must be JSON-compatible: %w", err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// RefReader は $ref の参照先の内容を返す。limit は読んでよい最大バイト数で、参照先が
// それを超えるなら、全体を読み込まずにエラーを返す（メモリを上限で抑えるため）。
// リモートの取得に失敗した場合は *FetchError を返す。
type RefReader func(ctx context.Context, ref string, limit int64) ([]byte, error)

// FetchError は $ref のリモート取得（ネットワーク）に失敗したことを表す。宣言や設定の誤りと
// 違い、時間をおけば直る可能性がある。呼び出し側は、これを起動を止める理由にせず、
// スキルだけ配信を見送って次回の取得で再試行できる。
type FetchError struct {
	// Ref は秘匿値（クエリ・ユーザー情報）を除いた $ref。
	Ref string
	Err error
}

func (e *FetchError) Error() string { return fmt.Sprintf("fetch $ref %q: %v", e.Ref, e.Err) }
func (e *FetchError) Unwrap() error { return e.Err }

// RedactRef は $ref のクエリ・フラグメント・ユーザー情報を落とす（署名付き URL などの秘匿値を
// ログやエラーに出さないため）。$ref 由来の URL をエラー文やログに出すときは必ずこれを通す。
func RedactRef(ref string) string {
	u, err := url.Parse(ref)
	if err != nil {
		return "(invalid URL)"
	}
	u.User, u.RawQuery, u.Fragment = nil, "", ""
	return u.String()
}

// Skill は $ref を解決した、レンダリング前のスキル。
type Skill struct {
	Name        string
	Description string
	// Frontmatter は name と description 以外の項目。
	Frontmatter map[string]any
	// Instructions は SKILL.md の本文（{{tool "..."}} を含むテンプレート）。
	Instructions string
	// Files は SKILL.md 以外のファイル。パスの昇順。
	Files []ResourceFile
}

// ResourceFile はスキル内の 1 ファイル。
type ResourceFile struct {
	Path    string
	Content []byte
}

// Resolve は decls の $ref を read で読み、レンダリング前のスキルにする。
func Resolve(ctx context.Context, decls []Declaration, read RefReader) ([]Skill, error) {
	out := make([]Skill, 0, len(decls))
	for _, d := range decls {
		// 合計サイズの上限はスキルごと。残りの予算を各 read に渡し、レンダリング前に
		// 上限を超える量をメモリに載せないようにする。
		remaining := int64(MaxTotalSize)
		s := Skill{
			Name:         d.Name,
			Description:  d.Description,
			Frontmatter:  d.Frontmatter,
			Instructions: d.Instructions.Text,
		}
		if d.Instructions.Ref != "" {
			body, err := read(ctx, d.Instructions.Ref, remaining)
			if err != nil {
				return nil, fmt.Errorf("skill %q: instructions: %w", d.Name, err)
			}
			remaining -= int64(len(body))
			if !utf8.Valid(body) {
				return nil, fmt.Errorf("skill %q: instructions %q is not valid UTF-8",
					d.Name, RedactRef(d.Instructions.Ref))
			}
			if strings.TrimSpace(string(body)) == "" {
				return nil, fmt.Errorf("skill %q: instructions %q is empty",
					d.Name, RedactRef(d.Instructions.Ref))
			}
			s.Instructions = string(body)
		}
		for _, f := range d.Files {
			content, err := read(ctx, f.Ref, remaining)
			if err != nil {
				return nil, fmt.Errorf("skill %q: file %q: %w", d.Name, f.Path, err)
			}
			remaining -= int64(len(content))
			s.Files = append(s.Files, ResourceFile{Path: f.Path, Content: content})
		}
		out = append(out, s)
	}
	return out, nil
}

// ToolNameFunc は operationId を tools.overrides 適用後の最終ツール名にする。
// 存在しない・除外された operationId はエラーにする。
type ToolNameFunc func(operationID string) (string, error)

// RenderedFile はレンダリング後の 1 ファイル。
type RenderedFile struct {
	Path     string
	Content  []byte
	MIMEType string
	// Digest は "sha256:<hex>"。
	Digest string
	Size   int64
}

// Rendered はレンダリング後のスキル。
type Rendered struct {
	Name string
	// Frontmatter は SKILL.md の frontmatter と同じ内容（name・description を含む）。
	Frontmatter map[string]any
	// Files は SKILL.md を先頭に、残りはパスの昇順。
	Files []RenderedFile
}

// Render は本文のテンプレートを tool でレンダリングし、frontmatter を付けた
// SKILL.md を組み立てる。ファイル数と合計サイズの上限もここで検査する。
func (s Skill) Render(tool ToolNameFunc) (*Rendered, error) {
	body, err := renderInstructions(s.Name, s.Instructions, tool)
	if err != nil {
		return nil, err
	}
	frontmatter := map[string]any{"name": s.Name, "description": s.Description}
	maps.Copy(frontmatter, s.Frontmatter)

	skillMD, err := composeSkillMD(s.Name, s.Description, s.Frontmatter, body)
	if err != nil {
		return nil, err
	}
	r := &Rendered{Name: s.Name, Frontmatter: frontmatter}
	r.Files = append(r.Files, newRenderedFile(SkillFile, skillMD))
	files := slices.Clone(s.Files)
	slices.SortFunc(files, func(a, b ResourceFile) int { return strings.Compare(a.Path, b.Path) })
	for _, f := range files {
		r.Files = append(r.Files, newRenderedFile(f.Path, f.Content))
	}
	if len(r.Files) > MaxFiles {
		return nil, fmt.Errorf(
			"skill %q: %d files exceed the limit of %d",
			s.Name,
			len(r.Files),
			MaxFiles,
		)
	}
	var total int64
	for _, f := range r.Files {
		total += f.Size
	}
	if total > MaxTotalSize {
		return nil, fmt.Errorf("skill %q: total size %d bytes exceeds the limit of %d bytes",
			s.Name, total, MaxTotalSize)
	}
	return r, nil
}

func newRenderedFile(p string, content []byte) RenderedFile {
	return RenderedFile{
		Path:     p,
		Content:  content,
		MIMEType: MIMEType(p, content),
		Digest:   Digest(content),
		Size:     int64(len(content)),
	}
}

// Digest は content の SHA-256 を "sha256:<hex>" で返す。
func Digest(content []byte) string {
	sum := sha256.Sum256(content)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func renderInstructions(name, text string, tool ToolNameFunc) (string, error) {
	tmpl, err := template.New(name).
		Option("missingkey=error").
		Funcs(template.FuncMap{"tool": func(operationID string) (string, error) {
			return tool(operationID)
		}}).
		Parse(text)
	if err != nil {
		return "", fmt.Errorf("skill %q: instructions: %w", name, err)
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, nil); err != nil {
		return "", fmt.Errorf("skill %q: instructions: %w", name, err)
	}
	return buf.String(), nil
}

// composeSkillMD は frontmatter と本文から SKILL.md を組み立てる。frontmatter の
// 値は JSON で書く（JSON は YAML のサブセットなので YAML として読め、キーの並びと
// 数値の表記が決まるため digest が安定する）。
func composeSkillMD(name, description string, extra map[string]any, body string) ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteString("---\n")
	writeField := func(key string, value any) error {
		k := key
		if !plainKeyRegex.MatchString(key) {
			var err error
			if k, err = marshalJSON(key); err != nil {
				return err
			}
		}
		v, err := marshalJSON(value)
		if err != nil {
			return fmt.Errorf("frontmatter %q: %w", key, err)
		}
		fmt.Fprintf(&buf, "%s: %s\n", k, v)
		return nil
	}
	if err := writeField("name", name); err != nil {
		return nil, err
	}
	if err := writeField("description", description); err != nil {
		return nil, err
	}
	for _, key := range slices.Sorted(maps.Keys(extra)) {
		if err := writeField(key, extra[key]); err != nil {
			return nil, err
		}
	}
	buf.WriteString("---\n\n")
	buf.WriteString(strings.TrimLeft(body, "\r\n"))
	if !strings.HasSuffix(body, "\n") {
		buf.WriteString("\n")
	}
	return buf.Bytes(), nil
}

// marshalJSON は HTML エスケープなしの 1 行の JSON を返す。
func marshalJSON(v any) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}

// MIMEType はファイルの MIME タイプを返す。拡張子で決め、未知なら UTF-8 の
// テキストかどうかで text/plain か application/octet-stream にする。
func MIMEType(p string, content []byte) string {
	switch strings.ToLower(path.Ext(p)) {
	case ".md", ".markdown":
		return "text/markdown"
	case ".yaml", ".yml":
		return "application/yaml"
	case ".sh":
		return "text/x-shellscript"
	case ".py":
		return "text/x-python"
	}
	if t := mime.TypeByExtension(path.Ext(p)); t != "" {
		if base, _, err := mime.ParseMediaType(t); err == nil {
			return base
		}
		return t
	}
	if utf8.Valid(content) {
		return "text/plain"
	}
	return "application/octet-stream"
}
