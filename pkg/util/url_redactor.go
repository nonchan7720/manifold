package util

import (
	"net/url"
	"slices"
	"strings"
)

// maxPlainSegmentLen は、秘匿値とみなさないパスの要素の長さの上限（"mcp"、"api"、"v1" など）。
const maxPlainSegmentLen = 4

// URLRedactor は、ログとトレースに出す文字列から、URL の秘匿値を取り除く。
//
// RedactURL などの規則に加えて、設定に書かれた URL（バックエンドの url など）のパスとクエリも伏せる。
// API キーをパスに含むバックエンドがあり（"https://host/s/<キー>/mcp"、"https://host/bot<キー>/"）、
// そのままでは、そのバックエンドへのリクエストのたびに記録に残る。パスのどこが秘匿値かは分からない
// ので、短い要素を除いて伏せる。設定に書かれた部分より後ろ（OpenAPI の operation のパス）は残す。
//
// nil でも使える（設定の URL を扱わないだけになる）。
type URLRedactor struct {
	rules []urlRule
}

// urlRule は、設定された URL の「ホスト以降」と、その置き換え。
type urlRule struct {
	from, to string
	// boundary は、from の直後がパスの要素の途中なら一致とみなさない。
	boundary bool
}

// NewURLRedactor は、設定された URL configured も伏せる URLRedactor を返す。URL でないもの
// （ローカルの spec のパスなど）は無視する。
func NewURLRedactor(configured ...string) *URLRedactor {
	r := &URLRedactor{}
	for _, rawURL := range configured {
		u, err := url.Parse(rawURL)
		if err != nil || u.Host == "" {
			continue
		}
		path := strings.TrimRight(u.EscapedPath(), "/")
		masked := maskPath(path)
		if u.RawQuery != "" {
			r.add(urlRule{
				from: u.Host + u.EscapedPath() + "?" + u.RawQuery,
				to:   u.Host + maskPath(u.EscapedPath()) + "?" + redactedValue,
			})
		}
		if masked != path {
			r.add(urlRule{from: u.Host + path, to: u.Host + masked, boundary: true})
		}
	}
	// 一方がもう一方の先頭と重なるときは、長いほうから置き換える。
	slices.SortStableFunc(r.rules, func(a, b urlRule) int { return len(b.from) - len(a.from) })
	return r
}

func (r *URLRedactor) add(rule urlRule) {
	if !slices.Contains(r.rules, rule) {
		r.rules = append(r.rules, rule)
	}
}

func maskPath(path string) string {
	segments := strings.Split(path, "/")
	for i, segment := range segments {
		if len(segment) > maxPlainSegmentLen {
			segments[i] = redactedValue
		}
	}
	return strings.Join(segments, "/")
}

// Text は、文章に含まれる URL の秘匿値を伏せる（RedactText）。
func (r *URLRedactor) Text(text string) string { return RedactText(r.hideConfigured(text)) }

// URL は、URL の秘匿値を伏せる（RedactURL）。
func (r *URLRedactor) URL(rawURL string) string { return RedactURL(r.hideConfigured(rawURL)) }

func (r *URLRedactor) hideConfigured(text string) string {
	if r == nil {
		return text
	}
	for _, rule := range r.rules {
		text = rule.apply(text)
	}
	return text
}

func (rule urlRule) apply(text string) string {
	if !strings.Contains(text, rule.from) {
		return text
	}
	var out strings.Builder
	for {
		i := strings.Index(text, rule.from)
		if i < 0 {
			out.WriteString(text)
			return out.String()
		}
		end := i + len(rule.from)
		out.WriteString(text[:i])
		if rule.boundary && end < len(text) && isPathSegmentChar(text[end]) {
			out.WriteString(rule.from)
		} else {
			out.WriteString(rule.to)
		}
		text = text[end:]
	}
}

func isPathSegmentChar(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
		strings.IndexByte("-_~%", c) >= 0
}

// Error は、文言に含まれる URL の秘匿値を伏せたエラーを返す。errors.Is / errors.As は err に届く。
func (r *URLRedactor) Error(err error) error {
	if err == nil {
		return nil
	}
	text := err.Error()
	redacted := r.Text(text)
	if redacted == text {
		return err
	}
	return &redactedError{text: redacted, err: err}
}
