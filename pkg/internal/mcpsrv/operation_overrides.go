package mcpsrv

import (
	"context"
	"log/slog"
	"slices"
	"strings"

	"github.com/nonchan7720/manifold/pkg/config"
)

// UnmatchedOperationOverride is a tools.operationOverrides entry that matched
// no operation of the spec a catalog was built from.
type UnmatchedOperationOverride struct {
	OperationID string
	// Suggestion は、大文字小文字だけが違う spec の operationId（無ければ空）。
	// operationId は大文字小文字を区別して照合するので、ツール名の表記（小文字）で
	// 書いた場合などに正しい表記を示す。
	Suggestion string
}

// operationDocsOverrider は tools.operationOverrides を operationId で引けるようにした
// もの。どの上書きが spec の operation に当たったかを記録し、当たらなかったもの
// （operationId の書き間違いや、spec から消えた operation）を報告できるようにする。
// nil は何も上書きしない。
type operationDocsOverrider struct {
	byID    map[string]config.OperationOverride
	order   []string
	matched map[string]bool
	// seen は spec にあった operationId（tools.exclude で除外したものを含む）。
	seen []string
}

func newOperationDocsOverrider(overrides []config.OperationOverride) *operationDocsOverrider {
	if len(overrides) == 0 {
		return nil
	}
	o := &operationDocsOverrider{
		byID:    make(map[string]config.OperationOverride, len(overrides)),
		order:   make([]string, 0, len(overrides)),
		matched: make(map[string]bool, len(overrides)),
	}
	for _, override := range overrides {
		if _, dup := o.byID[override.OperationID]; !dup {
			o.order = append(o.order, override.OperationID)
		}
		o.byID[override.OperationID] = override
	}
	return o
}

// apply は operationID（operationId、無ければ "<method>_<path>"）の operation の
// summary / description に上書きを当てた値を返す。
func (o *operationDocsOverrider) apply(
	operationID, summary, description string,
) (string, string) {
	if o == nil {
		return summary, description
	}
	o.seen = append(o.seen, operationID)
	override, ok := o.byID[operationID]
	if !ok {
		return summary, description
	}
	o.matched[operationID] = true
	return override.Apply(summary, description)
}

// unmatched は spec のどの operation にも当たらなかった上書きを、設定に書いた順に返す。
// tools.exclude で除外した operation に当たったものは、当たったものとして扱う。
func (o *operationDocsOverrider) unmatched() []UnmatchedOperationOverride {
	if o == nil {
		return nil
	}
	slices.Sort(o.seen)
	var out []UnmatchedOperationOverride
	for _, id := range o.order {
		if o.matched[id] {
			continue
		}
		u := UnmatchedOperationOverride{OperationID: id}
		if i := slices.IndexFunc(o.seen, func(seen string) bool {
			return strings.EqualFold(seen, id)
		}); i >= 0 {
			u.Suggestion = o.seen[i]
		}
		out = append(out, u)
	}
	return out
}

// warnUnmatchedOperationOverrides は、当たらなかった上書きを警告する。ゲートウェイは
// これで起動を止めない（上流の spec から operation が消えただけで止まらないように）。
// CI で失敗させたいときは "manifold openapi validate" を使う。起動後の変化は
// manifold.openapi.operation_overrides.unmatched（recordUnmatchedOperationOverrides）で追える。
func warnUnmatchedOperationOverrides(
	ctx context.Context, serverName string, unmatched []UnmatchedOperationOverride,
) {
	for _, u := range unmatched {
		attrs := make([]any, 0, 3)
		if serverName != "" {
			attrs = append(attrs, slog.String("server", serverName))
		}
		attrs = append(attrs, slog.String("operationId", u.OperationID))
		if u.Suggestion != "" {
			attrs = append(attrs, slog.String("didYouMean", u.Suggestion))
		}
		slog.WarnContext(ctx,
			"tools.operationOverrides entry matches no operation in the spec; ignored",
			attrs...,
		)
	}
}
