package util

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// maxPlainSegmentLen は、秘匿値とみなさないパスの要素の長さの上限（"mcp"、"api"、"v1" など）。
const maxPlainSegmentLen = 4

// URLRedactor は、ログとトレースに出す文字列から、URL の秘匿値を取り除く。
//
// RedactURL などの規則に加えて、設定に書かれた URL（バックエンドの url など）のパスとクエリも伏せる。
// API キーをパスに含むバックエンドがあり（"https://host/s/<キー>/mcp"、"https://host/bot<キー>/"）、
// そのままでは、そのバックエンドへのリクエストのたびに記録に残る。パスのどこが秘匿値かは分からない
// ので、短い要素を除いてすべて秘匿値とみなす。
//
// 同じホストの URL なら、秘匿値とみなした要素がパスのどこにあっても伏せる。ゲートウェイは設定された
// URL から別の URL も組み立てるため（"/.well-known/oauth-protected-resource" の後ろに同じパスを
// 付ける、spec の相対 URL の servers を解決するなど）。設定に無い要素（operation のパスなど）は残す。
//
// nil でも使える（設定の URL を扱わないだけになる）。
type URLRedactor struct {
	// hosts は、ホスト名（ポートを除いた小文字）ごとの秘匿値。
	hosts map[string]*hostSecrets
	// pattern は、hosts のどれかで始まる「ホスト、パス、クエリ」に一致する。
	pattern *regexp.Regexp
}

type hostSecrets struct {
	// segments は、パスの要素（エスケープを解いたもの）。
	segments map[string]bool
	queries  []string
}

// NewURLRedactor は、設定された URL configured も伏せる URLRedactor を返す。URL でないもの
// （ローカルの spec のパスなど）は無視する。
func NewURLRedactor(configured ...string) *URLRedactor {
	r := &URLRedactor{hosts: map[string]*hostSecrets{}}
	for _, rawURL := range configured {
		if u, err := url.Parse(rawURL); err == nil && u.Host != "" {
			r.add(u)
		}
	}
	if len(r.hosts) == 0 {
		return r
	}
	names := make([]string, 0, len(r.hosts))
	for name, secrets := range r.hosts {
		names = append(names, regexp.QuoteMeta(name))
		// 一方がもう一方を含むときは、長いほうから置き換える。
		slices.SortFunc(secrets.queries, longestFirst)
	}
	// "api.example" と "api.example.com" の両方があるときに、短いほうで一致が終わらないようにする。
	slices.SortFunc(names, longestFirst)
	r.pattern = regexp.MustCompile(
		`(?i)(` + strings.Join(
			names,
			"|",
		) + `)(:\d+)?(/[^\s?#"<>` + "`" + `]*)?(\?[^\s#"<>` + "`" + `]*)?`,
	)
	return r
}

func longestFirst(a, b string) int { return len(b) - len(a) }

func (r *URLRedactor) add(u *url.URL) {
	name := hostWithoutPort(u)
	secrets := r.hosts[name]
	if secrets == nil {
		secrets = &hostSecrets{segments: map[string]bool{}}
	}
	for segment := range strings.SplitSeq(u.EscapedPath(), "/") {
		if len(segment) > maxPlainSegmentLen {
			secrets.segments[unescapeSegment(segment)] = true
		}
	}
	if u.RawQuery != "" {
		secrets.queries = append(secrets.queries, u.RawQuery)
	}
	if len(secrets.segments) > 0 || len(secrets.queries) > 0 {
		r.hosts[name] = secrets
	}
}

func hostWithoutPort(u *url.URL) string {
	return foldCase(strings.TrimSuffix(u.Host, ":"+u.Port()))
}

// foldCase は、大文字小文字の違いを正規表現の (?i) と同じ規則でそろえる。strings.ToLower では、
// (?i) が "s" と同じとみなす "ſ"（U+017F）などが残り、pattern に一致したホストが hosts に
// 見つからない。記録する文字列には、呼び出し元が決めるもの（User-Agent など）も含まれる。
func foldCase(s string) string {
	return strings.Map(func(r rune) rune {
		smallest := r
		for other := unicode.SimpleFold(r); other != r; other = unicode.SimpleFold(other) {
			smallest = min(smallest, other)
		}
		return smallest
	}, s)
}

func unescapeSegment(segment string) string {
	if unescaped, err := url.PathUnescape(segment); err == nil {
		return unescaped
	}
	return segment
}

// Text は、文章に含まれる URL の秘匿値を伏せる（RedactText）。
func (r *URLRedactor) Text(text string) string { return RedactText(r.hideConfigured(text)) }

// URL は、URL の秘匿値を伏せる（RedactURL）。
func (r *URLRedactor) URL(rawURL string) string { return RedactURL(r.hideConfigured(rawURL)) }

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

func (r *URLRedactor) hideConfigured(text string) string {
	if r == nil || r.pattern == nil {
		return text
	}
	return r.pattern.ReplaceAllStringFunc(text, func(match string) string {
		groups := r.pattern.FindStringSubmatch(match)
		host, port, path, query := groups[1], groups[2], groups[3], groups[4]
		secrets := r.hosts[foldCase(host)]
		for _, configured := range secrets.queries {
			query = strings.ReplaceAll(query, configured, redactedValue)
		}
		return host + port + secrets.hidePath(path) + query
	})
}

func (s *hostSecrets) hidePath(path string) string {
	segments := strings.Split(path, "/")
	for i, segment := range segments {
		if s.segments[unescapeSegment(segment)] {
			segments[i] = redactedValue
			continue
		}
		// 文章の中の URL には、直後の記号が付くことがある。
		trimmed := strings.TrimRight(segment, urlTrailingPunctuation)
		if s.segments[unescapeSegment(trimmed)] {
			segments[i] = redactedValue + segment[len(trimmed):]
		}
	}
	return strings.Join(segments, "/")
}
