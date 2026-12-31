package mcpsrv

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/nonchan7720/manifold/pkg/util"
)

// auditRedactor は監査ログに書く引数とエラーメッセージから秘密情報を伏せる
// （audit.redact）。外部を呼ばずプロセス内で処理する。
type auditRedactor struct {
	// keys は正規化したキー名。キー名を正規化した結果がいずれかで終わる値を伏せる。
	keys     []string
	patterns []*regexp.Regexp
}

// newAuditRedactor は cfg（と config.DefaultAuditRedactKeys）から auditRedactor を
// 作る。正規表現は設定の検証で確かめてあるが、ここでもコンパイルに失敗すれば
// エラーを返す。
func newAuditRedactor(cfg config.AuditRedactConfig) (*auditRedactor, error) {
	r := &auditRedactor{}
	for _, k := range append(append([]string{}, config.DefaultAuditRedactKeys...), cfg.Keys...) {
		if n := normalizeRedactKey(k); n != "" {
			r.keys = append(r.keys, n)
		}
	}
	for _, p := range cfg.Patterns {
		re, err := regexp.Compile(p)
		if err != nil {
			return nil, fmt.Errorf("audit.redact.patterns: %q: %w", p, err)
		}
		r.patterns = append(r.patterns, re)
	}
	return r, nil
}

// normalizeRedactKey は大文字小文字と "-"・"_"・"." を無視してキー名を比べる
// ための正規化を行う。
func normalizeRedactKey(k string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '-', '_', '.':
			return -1
		}
		return r
	}, strings.ToLower(k))
}

// sensitiveKey は値を伏せるキー名かを返す。
func (r *auditRedactor) sensitiveKey(k string) bool {
	n := normalizeRedactKey(k)
	for _, key := range r.keys {
		if strings.HasSuffix(n, key) {
			return true
		}
	}
	return false
}

// redactString は s のうち、patterns に一致する部分と、保存したファイルの ID（util.MediaIDs）を伏せる。
func (r *auditRedactor) redactString(s string) string {
	return r.redactWithIDs(s, util.MediaIDs(s))
}

// redactResourceURI は、resources/read の URI のうち、resourceURIForLog が伏せる部分と、patterns に
// 一致する部分を伏せる。
func (r *auditRedactor) redactResourceURI(uri string) string {
	redacted := redactResourceURI(uri)
	return r.redactWithIDs(redacted, util.MediaIDs(redacted, uri))
}

// redactWithIDs は、s のうち、patterns に一致する部分と、ids の範囲を伏せる。
//
// ids は、patterns を当て終わってから伏せる。先に伏せると、ID を含む URL 全体に一致するパターンが効かなく
// なる。逆に、ID の範囲を先に調べておかないと、クエリに一致するパターンのあとで署名付き URL と分からない。
func (r *auditRedactor) redactWithIDs(s string, ids []util.TextRange) string {
	for _, re := range r.patterns {
		if len(ids) > 0 {
			ids = rangesAfterRedaction(ids, re.FindAllStringIndex(s, -1))
		}
		s = re.ReplaceAllLiteralString(s, config.AuditRedactReplacement)
	}
	return util.RedactRanges(s, ids)
}

// rangesAfterRedaction は、matches（重ならず、位置の順）をそれぞれ config.AuditRedactReplacement に
// 置き換えたあとの、ids（位置の順）の範囲を返す。端に掛かる一致は範囲から除き、丸ごと置き換わったものは
// 空の範囲にする。
func rangesAfterRedaction(ids []util.TextRange, matches [][]int) []util.TextRange {
	const size = len(config.AuditRedactReplacement)
	moved := make([]util.TextRange, len(ids))
	// 先頭と末尾を別に、matches を 1 度ずつたどる。shift は、通り過ぎた一致の置き換えで位置がずれた長さ。
	next, shift := 0, 0
	for i, id := range ids {
		for ; next < len(matches) && matches[next][1] <= id.Start; next++ {
			shift += size - (matches[next][1] - matches[next][0])
		}
		moved[i].Start = id.Start + shift
		if next < len(matches) && matches[next][0] <= id.Start {
			moved[i].Start = matches[next][0] + shift + size
		}
	}
	next, shift = 0, 0
	for i, id := range ids {
		for ; next < len(matches) && matches[next][1] < id.End; next++ {
			shift += size - (matches[next][1] - matches[next][0])
		}
		end := id.End + shift
		if next < len(matches) && matches[next][0] < id.End {
			end = matches[next][0] + shift
		}
		moved[i].End = max(moved[i].Start, end)
	}
	return moved
}

// redactArguments は引数の JSON のうち、伏せるキー名の値と、patterns に一致する
// 文字列を伏せた JSON を返す。JSON として読めない場合は文字列として伏せて返す。
func (r *auditRedactor) redactArguments(raw json.RawMessage) any {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return r.redactString(string(raw))
	}
	return r.redact(v)
}

// redactMediaIDKeys は、m のキーに含まれるファイルの ID を伏せる。伏せたキーがほかのキーと同じになる
// 場合は、項目が記録から消えないように番号を付ける。
func redactMediaIDKeys(m map[string]any) {
	numbers := map[string]int{}
	for _, k := range slices.Sorted(maps.Keys(m)) {
		redacted := util.RedactMediaID(k)
		if redacted == k {
			continue
		}
		name := redacted
		for _, taken := m[name]; taken; _, taken = m[name] {
			numbers[redacted] = max(numbers[redacted], 1) + 1
			name = fmt.Sprintf("%s (%d)", redacted, numbers[redacted])
		}
		m[name] = m[k]
		delete(m, k)
	}
}

func (r *auditRedactor) redact(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, child := range t {
			if r.sensitiveKey(k) {
				t[k] = config.AuditRedactReplacement
				continue
			}
			t[k] = r.redact(child)
		}
		redactMediaIDKeys(t)
		return t
	case []any:
		for i, child := range t {
			t[i] = r.redact(child)
		}
		return t
	case string:
		return r.redactString(t)
	default:
		return v
	}
}
