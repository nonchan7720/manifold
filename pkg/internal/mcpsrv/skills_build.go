package mcpsrv

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/nonchan7720/manifold/pkg/internal/oastomcptool"
	"github.com/nonchan7720/manifold/pkg/internal/skills"
)

// Skills over MCP（SEP-2640）の OpenAPI モードの組み立て。
//
// spec のルートの x-mcp.skills で宣言したスキルを、$ref を解決し、本文の
// {{tool "<operationId>"}} を tools.overrides 適用後の最終ツール名にレンダリングして
// SKILL.md を組み立てる。配信（skills_serve.go）と tools.file への書き出し
// （GeneratedSkills）はこの結果を使う。

// SkillBundle はレンダリング前のスキルとレンダリング後のスキル。
type SkillBundle struct {
	Skill    skills.Skill
	Rendered *skills.Rendered
}

// skillsError は x-mcp.skills の組み立てに失敗したことを表す。spec の取得失敗のように
// リフレッシュで直る一時的な失敗とは違い、宣言・名前・operationId・上限・レンダリングといった
// spec か設定の誤りなので、起動時はツール 0 個で起動せずに止める。$ref のリモート取得の失敗
// （skills.FetchError）は一時的なので、これで包まない（BuildSkills を参照）。
type skillsError struct{ err error }

func (e *skillsError) Error() string { return e.err.Error() }
func (e *skillsError) Unwrap() error { return e.err }

// BuildSkills は source の x-mcp.skills を組み立てる。宣言が無ければ nil を返す。
//
// catalog が nil なら宣言の $ref を spec の場所から読む。tools.file を使う場合は catalog の
// skills 節（生成時に $ref を解決済み）から読み、spec の外のファイルや URL には出ない。
// このとき、spec の宣言と skills 節が食い違うか、本文を今の設定でレンダリングした結果が
// 記録された digest と合わなければ、古い tools.file としてエラーにする。
//
// registry は公開するツールの名前の確定に使い、toolsCfg の include / overrides を
// 反映して {{tool "..."}} をレンダリングする。存在しない operationId や、tools.exclude・
// tools.include で公開されない operationId を参照していたらエラーにする。
//
// 宣言・名前・operationId・上限・レンダリングの誤りは *skillsError にする。$ref のリモート取得の
// 失敗は一時的なので *skills.FetchError のまま返す（errors.As で判別する）。呼び出し側は
// ツールは登録したうえでスキルだけ見送り、次回のリフレッシュで再試行する。
func BuildSkills(
	ctx context.Context,
	registry *MCPToolRegistry,
	source *oastomcptool.SpecSource,
	toolsCfg *config.ToolsConfig,
	catalog *oastomcptool.GeneratedCatalog,
) ([]SkillBundle, error) {
	bundles, err := buildSkills(ctx, registry, source, toolsCfg, catalog)
	if err != nil {
		if _, ok := errors.AsType[*skills.FetchError](err); ok {
			return nil, err
		}
		return nil, &skillsError{err: err}
	}
	return bundles, nil
}

func buildSkills(
	ctx context.Context,
	registry *MCPToolRegistry,
	source *oastomcptool.SpecSource,
	toolsCfg *config.ToolsConfig,
	catalog *oastomcptool.GeneratedCatalog,
) ([]SkillBundle, error) {
	decls, err := source.SkillDeclarations()
	if err != nil {
		return nil, err
	}
	var generated []skills.Generated
	if catalog != nil {
		generated = catalog.Skills
	}
	if len(decls) == 0 && len(generated) == 0 {
		return nil, nil
	}

	var resolved []skills.Skill
	if catalog == nil {
		if resolved, err = source.ResolveSkills(ctx, decls); err != nil {
			return nil, err
		}
	} else {
		if err := checkGeneratedSkills(decls, generated); err != nil {
			return nil, err
		}
		resolved = make([]skills.Skill, 0, len(generated))
		for _, g := range generated {
			s, err := g.Skill()
			if err != nil {
				return nil, fmt.Errorf("%w (run \"manifold openapi generate\")", err)
			}
			resolved = append(resolved, s)
		}
	}
	sort.Slice(resolved, func(i, j int) bool { return resolved[i].Name < resolved[j].Name })

	namer := newSkillToolNamer(source, registry, toolsCfg)
	bundles := make([]SkillBundle, 0, len(resolved))
	for _, s := range resolved {
		rendered, err := s.Render(namer)
		if err != nil {
			return nil, err
		}
		bundles = append(bundles, SkillBundle{Skill: s, Rendered: rendered})
	}
	if catalog != nil {
		for i, g := range sortedGeneratedSkills(generated) {
			if err := g.Verify(bundles[i].Rendered); err != nil {
				return nil, fmt.Errorf(
					"generated skills are stale: %w (run \"manifold openapi generate\")", err)
			}
		}
	}
	return bundles, nil
}

func sortedGeneratedSkills(generated []skills.Generated) []skills.Generated {
	out := slices.Clone(generated)
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// checkGeneratedSkills は spec（tools.file に埋め込んだもの）の x-mcp.skills の宣言と、
// tools.file の skills 節が同じスキルを指しているかを確かめる。
func checkGeneratedSkills(decls []skills.Declaration, generated []skills.Generated) error {
	stale := func(format string, args ...any) error {
		return fmt.Errorf(
			"generated skills are stale: "+format+" (run \"manifold openapi generate\")",
			args...)
	}
	byName := make(map[string]skills.Generated, len(generated))
	for _, g := range generated {
		if _, dup := byName[g.Name]; dup {
			return stale("duplicate skill %q in generated file", g.Name)
		}
		byName[g.Name] = g
	}
	for _, d := range decls {
		g, ok := byName[d.Name]
		if !ok {
			return stale("skill %q is missing from generated file", d.Name)
		}
		delete(byName, d.Name)
		if g.Description != d.Description {
			return stale("skill %q description differs", d.Name)
		}
		same, err := EqualAsJSON(g.Frontmatter, d.Frontmatter)
		if err != nil || !same {
			// nil と空は同じとみなす。
			if len(g.Frontmatter) != 0 || len(d.Frontmatter) != 0 {
				return stale("skill %q frontmatter differs", d.Name)
			}
		}
	}
	for name := range byName {
		return stale("skill %q is not declared in the spec", name)
	}
	return nil
}

// newSkillToolNamer は operationId を、公開するツール名にする関数を返す。
func newSkillToolNamer(
	source *oastomcptool.SpecSource,
	registry *MCPToolRegistry,
	toolsCfg *config.ToolsConfig,
) skills.ToolNameFunc {
	known := specOperationIDs(source)
	registered := make(map[string]struct{})
	for _, d := range registry.Definitions() {
		registered[d.Name] = struct{}{}
	}
	filter := newToolFilter(toolsCfg)
	return func(operationID string) (string, error) {
		if _, ok := known[operationID]; !ok {
			return "", fmt.Errorf("unknown operationId %q", operationID)
		}
		base := toolNameForOperation(operationID)
		// 参照された operationId 自体が除外対象なら、正規化後の名前が同じ別の operation
		// （"Foo" と "foo" など）が残っていても、そのツール名には解決しない。
		// 判定は newOperationExcluder と同じ（operationId と導出名のどちらかに一致）。
		if toolsCfg.Excluded(operationID) || toolsCfg.Excluded(base) {
			return "", fmt.Errorf("operationId %q is excluded by tools.exclude", operationID)
		}
		if _, ok := registered[base]; !ok {
			return "", fmt.Errorf("operationId %q is excluded by tools.exclude", operationID)
		}
		if filter == nil {
			return base, nil
		}
		name, ok := filter.exposedName(base)
		if !ok {
			return "", fmt.Errorf(
				"operationId %q is not exposed (hidden by tools.include or tools.overrides)",
				operationID)
		}
		return name, nil
	}
}

// specOperationIDs は source の全 operation の operationId（無ければ導出した id）。
func specOperationIDs(source *oastomcptool.SpecSource) map[string]struct{} {
	ids := map[string]struct{}{}
	switch {
	case source.OpenAPI != nil && source.OpenAPI.Paths != nil:
		for path, item := range source.OpenAPI.Paths.Map() {
			for method, op := range item.Operations() {
				ids[operationIDOrDerived(op.OperationID, method, path)] = struct{}{}
			}
		}
	case source.Swagger != nil:
		for path, item := range source.Swagger.Paths {
			for method, op := range item.Operations() {
				ids[operationIDOrDerived(op.OperationID, method, path)] = struct{}{}
			}
		}
	}
	return ids
}

// setSkills は registry に組み立て済みのスキルを持たせる。
func (r *MCPToolRegistry) setSkills(bundles []SkillBundle) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.skills = bundles
	r.skillsFetchErr = nil
}

// setSkillsFetchError は、$ref の取得に失敗してスキルを組み立てられなかったことを記録する。
// 起動時はツールを通常どおり登録しスキルだけ見送る。リフレッシュは、この registry を
// 採用せず、ツールもスキルも前回の状態のまま次回に持ち越す（refreshServer を参照）。
func (r *MCPToolRegistry) setSkillsFetchError(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.skills = nil
	r.skillsFetchErr = err
}

// SkillsFetchError は x-mcp.skills の $ref を取得できず、スキルを組み立てていないときの
// エラーを返す。取得できていれば nil。文面は $ref のクエリなどの秘匿値を含まない。
func (r *MCPToolRegistry) SkillsFetchError() error {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.skillsFetchErr
}

// Skills は spec の x-mcp.skills を組み立てたスキルを、名前順に返す。
func (r *MCPToolRegistry) Skills() []SkillBundle {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return slices.Clone(r.skills)
}

// skillsFingerprint はスキルの内容を表す文字列。spec 本体が同じでも、$ref 先のファイルが
// 変われば変わる。スキルが無ければ空。
func (r *MCPToolRegistry) skillsFingerprint() string {
	var b strings.Builder
	for _, bundle := range r.Skills() {
		b.WriteString(bundle.Rendered.Name)
		for _, f := range bundle.Rendered.Files {
			b.WriteString("|" + f.Path + "=" + f.Digest)
		}
		b.WriteString("\n")
	}
	return b.String()
}

// GeneratedSkills は bundles を tools.file の "skills" 節の形にする。
func GeneratedSkills(bundles []SkillBundle) []skills.Generated {
	if len(bundles) == 0 {
		return nil
	}
	out := make([]skills.Generated, len(bundles))
	for i, b := range bundles {
		out[i] = skills.NewGenerated(b.Skill, b.Rendered)
	}
	return out
}

// SkillsDiff は 2 つの tools.file の skills 節の違い。
type SkillsDiff struct {
	// Added は next にだけあるスキルの名前。
	Added []string
	// Removed は current にだけあるスキルの名前。
	Removed []string
	// Changed は両方にあり、内容（説明・frontmatter・ファイルの digest）が違うスキルの名前。
	Changed []string
}

// Empty は違いが無いかを返す。
func (d SkillsDiff) Empty() bool {
	return len(d.Added) == 0 && len(d.Removed) == 0 && len(d.Changed) == 0
}

// DiffGeneratedSkills は current と next を名前で比べ、各配列を名前順で返す。
func DiffGeneratedSkills(current, next []skills.Generated) SkillsDiff {
	cur := make(map[string]skills.Generated, len(current))
	for _, g := range current {
		cur[g.Name] = g
	}
	nxt := make(map[string]skills.Generated, len(next))
	for _, g := range next {
		nxt[g.Name] = g
	}
	var diff SkillsDiff
	for name, n := range nxt {
		c, ok := cur[name]
		switch {
		case !ok:
			diff.Added = append(diff.Added, name)
		case !sameGeneratedSkill(c, n):
			diff.Changed = append(diff.Changed, name)
		}
	}
	for name := range cur {
		if _, ok := nxt[name]; !ok {
			diff.Removed = append(diff.Removed, name)
		}
	}
	sort.Strings(diff.Added)
	sort.Strings(diff.Removed)
	sort.Strings(diff.Changed)
	return diff
}

func sameGeneratedSkill(a, b skills.Generated) bool {
	if a.Description != b.Description {
		return false
	}
	if same, err := EqualAsJSON(a.Frontmatter, b.Frontmatter); err != nil || !same {
		if len(a.Frontmatter) != 0 || len(b.Frontmatter) != 0 {
			return false
		}
	}
	// digest と size はレンダリング後の内容のものなので、手編集で content や instructions だけが
	// 変わっていても一致し得る。生成物は決定的なので、本文と符号化も含めて比べる。
	if a.Instructions != b.Instructions || a.InstructionsEncoding != b.InstructionsEncoding {
		return false
	}
	return slices.Equal(generatedFileKeys(a), generatedFileKeys(b))
}

func generatedFileKeys(g skills.Generated) []string {
	keys := make([]string, len(g.Files))
	for i, f := range g.Files {
		keys[i] = fmt.Sprintf("%q|%q|%d|%q|%q", f.Path, f.Digest, f.Size, f.Encoding, f.Content)
	}
	sort.Strings(keys)
	return keys
}
