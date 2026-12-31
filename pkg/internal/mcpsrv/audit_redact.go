package mcpsrv

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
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
	ids := util.MediaIDs(redacted)
	if len(ids) == 0 {
		// クエリを伏せたあとでは署名付き URL と分からないので、元の URI で見分けた ID を探す。
		for _, id := range util.MediaIDs(uri) {
			text := uri[id.Start:id.End]
			if start := strings.Index(redacted, text); start >= 0 {
				ids = append(ids, util.TextRange{Start: start, End: start + len(text)})
				break
			}
		}
	}
	return r.redactWithIDs(redacted, ids)
}

// redactWithIDs は、s のうち、patterns に一致する部分と、ids の範囲を伏せる。
//
// ids は、patterns を当て終わってから伏せる。先に伏せると、ID を含む URL 全体に一致するパターンが効かなく
// なる。逆に、ID の範囲を先に調べておかないと、クエリに一致するパターンのあとで署名付き URL と分からない。
func (r *auditRedactor) redactWithIDs(s string, ids []util.TextRange) string {
	for _, re := range r.patterns {
		if len(ids) > 0 {
			matches := re.FindAllStringIndex(s, -1)
			for i := range ids {
				ids[i] = rangeAfterRedaction(ids[i], matches)
			}
		}
		s = re.ReplaceAllLiteralString(s, config.AuditRedactReplacement)
	}
	return util.RedactRanges(s, ids)
}

// rangeAfterRedaction は、matches（重ならず、位置の順）をそれぞれ config.AuditRedactReplacement に
// 置き換えたあとの、id の範囲を返す。端に掛かる一致は範囲から除き、丸ごと置き換わったものは空の範囲にする。
func rangeAfterRedaction(id util.TextRange, matches [][]int) util.TextRange {
	const size = len(config.AuditRedactReplacement)
	start, end := id.Start, id.End
	shift := 0 // 前にある一致の置き換えで、位置がずれた長さ
	for _, match := range matches {
		from, to := match[0], match[1]
		if to <= id.Start {
			start += size - (to - from)
		} else if from <= id.Start {
			start = from + shift + size
		}
		if to < id.End {
			end += size - (to - from)
		} else if from < id.End {
			end = from + shift
		}
		shift += size - (to - from)
	}
	return util.TextRange{Start: start, End: max(start, end)}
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
