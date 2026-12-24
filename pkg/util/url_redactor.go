package util

import (
	"maps"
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
// URL は、別の URL のクエリやパスの中に、エスケープされて入ることもある（OAuth の resource など）。
// その場合は、ほどいてから同じ規則を当てる。
//
// nil でも使える（設定の URL を扱わないだけになる）。
type URLRedactor struct {
	// hosts は、ホスト名（ポートを除き、hostKey でそろえたもの。エスケープした表記も含む）ごとの
	// 秘匿値。
	hosts map[string]*hostSecrets
	// pattern は、hosts のどれかのホスト名に一致する。
	pattern *regexp.Regexp
}

type hostSecrets struct {
	// pattern は、このホスト名とポートに一致する。
	pattern *regexp.Regexp
	// segments は、パスの要素（エスケープを解いたもの）。
	segments map[string]bool
	// queries はクエリ全体（設定の表記のまま）、params はその引数（エスケープを解いたもの）。
	queries []string
	params  []queryParam
}

type queryParam struct{ name, value string }

var (
	// plainURLTail は、ホストに続くパスとクエリに一致する。
	plainURLTail = regexp.MustCompile("^(/[^\\s?#\"<>`]*)?(\\?[^\\s#\"<>`]*)?")
	// escapedURLTail は、エスケープされたパスとクエリに一致する。何重にもエスケープされていてもよい。
	escapedURLTail = regexp.MustCompile("(?i)^%(?:25)*(?:2F|3F)[^\\s/?#&\"<>`]*")
)

// maxHostLen は、ホスト名の長さの上限（DNS の上限）。
const maxHostLen = 253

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
	for name, secrets := range maps.Clone(r.hosts) {
		pattern := hostPattern(name)
		names = append(names, pattern)
		// IPv6 アドレスなどは、エスケープすると表記が変わる。
		if escaped := url.QueryEscape(name); escaped != name {
			r.hosts[hostKey(escaped)] = secrets
			names = append(names, hostPattern(escaped))
			pattern += "|" + hostPattern(escaped)
		}
		secrets.pattern = regexp.MustCompile(`(?i)(?:` + pattern + `)(?::\d+|%(?:25)*3A\d+)?`)
		// 一方がもう一方を含むときは、長いほうから置き換える。
		slices.SortFunc(secrets.queries, longestFirst)
	}
	// "api.example" と "api.example.com" の両方があるときに、短いほうで一致が終わらないようにする。
	slices.SortFunc(names, longestFirst)
	r.pattern = regexp.MustCompile(`(?i)` + strings.Join(names, "|"))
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
		for param := range strings.SplitSeq(u.RawQuery, "&") {
			name, value, _ := strings.Cut(param, "=")
			if param != "" && param != "=" {
				secrets.params = append(secrets.params,
					queryParam{unescapeQuery(name), unescapeQuery(value)})
			}
		}
	}
	if len(secrets.segments) > 0 || len(secrets.queries) > 0 {
		r.hosts[name] = secrets
	}
}

func hostWithoutPort(u *url.URL) string {
	return hostKey(strings.TrimSuffix(u.Host, ":"+u.Port()))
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

// repeatedEscape は、何重にもエスケープされた "%" に一致する。
var repeatedEscape = regexp.MustCompile(`%(?:25)+`)

// hostKey は、文章の中のホスト名（エスケープした表記も含む）を hosts のキーにする。
func hostKey(name string) string {
	return repeatedEscape.ReplaceAllString(foldCase(name), "%")
}

// hostPattern は、ホスト名 name に、何重にエスケープされていても一致する正規表現を返す。
func hostPattern(name string) string {
	return strings.ReplaceAll(regexp.QuoteMeta(name), "%", "%(?:25)*")
}

func unescapeSegment(segment string) string {
	if unescaped, err := url.PathUnescape(segment); err == nil {
		return unescaped
	}
	return segment
}

func unescapeQuery(s string) string {
	if unescaped, err := url.QueryUnescape(s); err == nil {
		return unescaped
	}
	return s
}

// Text は、文章に含まれる URL の秘匿値を伏せる（RedactText）。
func (r *URLRedactor) Text(text string) string { return RedactText(r.hideConfigured(text)) }

// URL は、URL の秘匿値を伏せる（RedactURL）。
func (r *URLRedactor) URL(rawURL string) string { return RedactURL(r.hideConfigured(rawURL)) }

// Query は、クエリ文字列（先頭の "?" なし）の秘匿値を伏せる（RedactQuery）。
func (r *URLRedactor) Query(rawQuery string) string {
	return RedactQuery(r.hideConfigured(rawQuery))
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

// hideConfigured は、text に含まれる設定済みの URL の秘匿値を伏せる。
func (r *URLRedactor) hideConfigured(text string) string {
	if r == nil || r.pattern == nil {
		return text
	}
	// あるホストの URL のパスやクエリに、別のホストの URL が入っていることがある。ホストごとに
	// 全体を調べ、どちらの秘匿値も伏せる。
	done := map[*hostSecrets]bool{}
	for _, host := range r.pattern.FindAllString(text, -1) {
		if secrets := r.hosts[hostKey(host)]; !done[secrets] {
			done[secrets] = true
			text = secrets.hide(text, 0)
		}
	}
	return text
}

// hide は、text に含まれる、このホストの URL の秘匿値を伏せる。depth は、URL の入れ子の深さ。
func (s *hostSecrets) hide(text string, depth int) string {
	var out strings.Builder
	written := 0
	matches := s.pattern.FindAllStringIndex(text, -1)
	for i, match := range matches {
		start, end := match[0], match[1]
		// 前の URL のパスやクエリの中にあるものは、その URL と一緒に処理した。
		if start < written || endsWithinHost(text[:start]) {
			continue
		}
		out.WriteString(text[written:end])
		written = end
		if tail := escapedURLTail.FindString(text[end:]); tail != "" {
			// 終わりにあるホスト名には、エスケープされていないパスが続くかもしれない。次に回す。
			for _, next := range matches[i+1:] {
				if next[1] >= end+len(tail) {
					tail = text[end:min(next[0], end+len(tail))]
					break
				}
			}
			written += len(tail)
			out.WriteString(s.hideEscaped(text[start:end], tail, depth))
			continue
		}
		groups := plainURLTail.FindStringSubmatch(text[end:])
		written += len(groups[0])
		out.WriteString(s.hidePath(groups[1], depth))
		out.WriteString(s.hideQuery(groups[2], depth))
	}
	out.WriteString(text[written:])
	return out.String()
}

// hideEscaped は、このホスト（表記は host）に続く、エスケープされたパスとクエリ tail の秘匿値を
// 伏せる。中にある別のホストの URL は、そのホストの分を調べるときに伏せる。
func (s *hostSecrets) hideEscaped(host, tail string, depth int) string {
	unescaped, err := url.QueryUnescape(tail)
	if err != nil || depth >= maxNestedURLDepth {
		// 中を調べられないので、丸ごと伏せる。
		return redactedValue
	}
	prefix := unescapeQuery(host)
	hidden := s.hide(prefix+unescaped, depth+1)
	if hidden == prefix+unescaped {
		return tail
	}
	return url.QueryEscape(strings.TrimPrefix(hidden, prefix))
}

// endsWithinHost は、text の末尾が URL のホスト名の途中かを返す。途中なら、続くホスト名は、設定された
// ホストではなく、それで終わる別のホスト（"b.example" に対する "https://ab.example"）の一部。
// "://" も "@" も無ければホスト名の始まりは分からないので、漏らさないよう false にする。
func endsWithinHost(text string) bool {
	tail := text[max(0, len(text)-maxHostLen):]
	rest := strings.TrimRightFunc(tail, func(r rune) bool {
		return r == '.' || r == '-' || r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)
	})
	return rest != tail && (strings.HasSuffix(rest, "://") || strings.HasSuffix(rest, "@"))
}

// hidePath は、このホストの URL のパスの秘匿値を伏せる。
func (s *hostSecrets) hidePath(path string, depth int) string {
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
			continue
		}
		segments[i] = s.hideNested(segment, depth)
	}
	return strings.Join(segments, "/")
}

// hideQuery は、このホストの URL のクエリ（先頭の "?" を含む）の秘匿値を伏せる。
func (s *hostSecrets) hideQuery(query string, depth int) string {
	for _, configured := range s.queries {
		query = strings.ReplaceAll(query, configured, redactedValue)
	}
	if query == "" {
		return ""
	}
	// リクエストの URL では、クエリを組み立て直すので、表記や順序が変わり、ほかの引数も混ざる。
	params := strings.Split(query[1:], "&")
	for i, param := range params {
		params[i] = s.hideParam(param, depth)
	}
	return "?" + strings.Join(params, "&")
}

func (s *hostSecrets) hideParam(param string, depth int) string {
	// 文章の中の URL には、直後の記号が付くことがある。
	trimmed := strings.TrimRight(param, urlTrailingPunctuation)
	name, value, _ := strings.Cut(trimmed, "=")
	for _, secret := range s.params {
		if secret.value == "" && startsWithSecret(unescapeQuery(name), secret.name) {
			return redactedValue + param[len(trimmed):]
		}
		if secret.value != "" && unescapeQuery(name) == secret.name &&
			startsWithSecret(unescapeQuery(value), secret.value) {
			return name + "=" + redactedValue + param[len(trimmed):]
		}
	}
	return s.hideNested(param, depth)
}

// hideNested は、URL のパスの要素やクエリの引数 part に、同じホストの URL が入っていれば、その秘匿値を
// 伏せる。
func (s *hostSecrets) hideNested(part string, depth int) string {
	if !s.pattern.MatchString(part) {
		return part
	}
	if depth >= maxNestedURLDepth {
		return redactedValue
	}
	return s.hide(part, depth+1)
}

// startsWithSecret は、value が secret か、その後ろにパスを付けたものかを返す。クエリのある baseURL に
// operation のパスをつなぐと、パスは最後の引数の値に続く。
func startsWithSecret(value, secret string) bool {
	rest, ok := strings.CutPrefix(value, secret)
	return ok && (rest == "" || rest[0] == '/')
}
