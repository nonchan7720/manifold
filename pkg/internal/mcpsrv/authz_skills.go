package mcpsrv

import (
	"context"
	"log/slog"
	"maps"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonchan7720/manifold/pkg/services/authz"
)

// authzHandleSkills は next の skills/list・skills/get の結果を、resources/list と同じ基準
// （authzResourceNames と decisionPath.list）で絞る。
//
//   - skills/list: SKILL.md の URI（スキルの uri）が拒否されたスキルを除き、残したスキルの
//     resources からも拒否された URI を除く。
//   - skills/get: resources から拒否された URI を除く。スキル自体は、呼び出し元の
//     authzHandleToolCall が要求された URI で判定している。
//
// 判定には、呼び出し元に見える URI を使う。MCP バックエンドの "skill://<server>/..." への
// 書き換え（registerBackendSkills）は、next の中で済んでいる。
func authzHandleSkills(
	ctx context.Context,
	serverName, serviceCode string,
	d authz.Decider,
	p authz.Principal,
	next mcp.MethodHandler,
	method string,
	req mcp.Request,
) (mcp.Result, error) {
	res, err := next(ctx, method, req)
	if err != nil {
		return nil, err
	}

	// 1 回目の走査で判定する URI を集め、まとめて問い合わせてから、2 回目で絞る。
	var names []string
	if _, _, _, err := filterSkills(res, func(uri string) bool {
		names = append(names, authzResourceNames(uri)...)
		return true
	}); err != nil {
		slog.ErrorContext(ctx, "authz: unexpected result on "+method,
			slog.String("server", serverName), slog.Any("error", err))
		return nil, err
	}
	permitted, err := authzAllowedNames(ctx, serverName, serviceCode, d, p, method, names)
	if err != nil {
		return nil, err
	}
	filtered, allowed, total, err := filterSkills(res, func(uri string) bool {
		return permitted(authzResourceNames(uri))
	})
	if err != nil {
		return nil, err
	}

	if total > 0 {
		slog.InfoContext(ctx, "authz decision",
			slog.String("user", p.UserID), slog.Any("groups", p.Groups),
			slog.String("server", serverName), slog.String("service", serviceCode),
			slog.String("method", method),
			slog.Int("allowed", allowed), slog.Int("total", total))
	}
	return filtered, nil
}

// filterSkills は skills/list・skills/get の結果 res を、keep が true を返す URI に絞った複製を
// 返す。allowed と total は、skills/list ではスキルの件数、skills/get では resources の件数。
//
// res はバックエンドのクライアントや配信中の内容と共有している可能性があるため、書き換えない。
// 絞れない形の結果は、そのまま返さずにエラーにする。
func filterSkills(
	res mcp.Result, keep func(uri string) bool,
) (filtered mcp.Result, allowed, total int, err error) {
	switch r := res.(type) {
	case *skillsListResult:
		copied := *r
		copied.Skills = []skillEntry{}
		for _, entry := range r.Skills {
			if keep(entry.URI) {
				entry.Resources = filterSkillResources(entry.Resources, keep)
				copied.Skills = append(copied.Skills, entry)
			}
		}
		return &copied, len(copied.Skills), len(r.Skills), nil
	case *skillsGetResult:
		copied := *r
		copied.Skill.Resources = filterSkillResources(r.Skill.Resources, keep)
		return &copied, len(copied.Skill.Resources), len(r.Skill.Resources), nil
	case *skillsRawResult:
		return filterRawSkills(r, keep)
	}
	return nil, 0, 0, errInvalidBackendResponse("unexpected skills result")
}

func filterSkillResources(
	resources []skillResourceEntry, keep func(uri string) bool,
) []skillResourceEntry {
	out := []skillResourceEntry{}
	for _, r := range resources {
		if keep(r.URI) {
			out = append(out, r)
		}
	}
	return out
}

// filterRawSkills は、上流の結果をそのまま持つ MCP バックエンド向けの filterSkills。
// uri の無い要素は判定できないので除く。
func filterRawSkills(
	r *skillsRawResult, keep func(uri string) bool,
) (filtered mcp.Result, allowed, total int, err error) {
	copied := *r
	copied.Body = maps.Clone(r.Body)

	if raw := r.Body["skills"]; raw != nil {
		list, ok := raw.([]any)
		if !ok {
			return nil, 0, 0, errInvalidBackendResponse("skills is not an array")
		}
		skills := []any{}
		for _, e := range list {
			entry, ok := e.(map[string]any)
			if !ok {
				continue
			}
			if uri, ok := entry["uri"].(string); ok && keep(uri) {
				entry, _, _ = filterRawSkillResources(entry, keep)
				skills = append(skills, entry)
			}
		}
		copied.Body["skills"] = skills
		allowed, total = len(skills), len(list)
	}

	if raw := r.Body["skill"]; raw != nil {
		entry, ok := raw.(map[string]any)
		if !ok {
			return nil, 0, 0, errInvalidBackendResponse("skill is not an object")
		}
		copied.Body["skill"], allowed, total = filterRawSkillResources(entry, keep)
	}
	return &copied, allowed, total, nil
}

// filterRawSkillResources はスキル 1 件の resources を絞った複製を返す。resources は URI を持つ
// 要素の配列か "dynamic"。それ以外の形は、中の URI を判定できないので空の配列にする。
func filterRawSkillResources(
	entry map[string]any, keep func(uri string) bool,
) (filtered map[string]any, allowed, total int) {
	raw := entry["resources"]
	if raw == nil || raw == "dynamic" {
		return entry, 0, 0
	}
	list, _ := raw.([]any)
	resources := []any{}
	for _, r := range list {
		resource, ok := r.(map[string]any)
		if !ok {
			continue
		}
		if uri, ok := resource["uri"].(string); ok && keep(uri) {
			resources = append(resources, resource)
		}
	}
	filtered = maps.Clone(entry)
	filtered["resources"] = resources
	return filtered, len(resources), len(list)
}
