package util

import (
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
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
	// pattern は、設定された URL のホスト名（1 番目のグループ）とポートに一致する。
	pattern *regexp.Regexp
	// segments は、パスの要素（エスケープを解いたもの）から、それを秘匿値とするホスト（hostKey）を引く。
	segments map[string][]string
	// maxSegmentLen は、segments のもっとも長い要素の、エスケープした表記での長さの上限。
	maxSegmentLen int
	// params は、クエリの引数の名前（エスケープを解いたもの）から、秘匿値を引く。
	params map[string][]querySecret
	// flags は、値の無い引数の名前。
	flags []querySecret
}

// querySecret は、ホスト host の URL のクエリに含まれる秘匿値。
type querySecret struct{ host, value string }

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
	r := &URLRedactor{segments: map[string][]string{}, params: map[string][]querySecret{}}
	patterns := map[string]string{}
	for _, rawURL := range configured {
		u, err := url.Parse(rawURL)
		if err != nil {
			continue
		}
		name := u.Host
		if u.Hostname() != "" {
			name = strings.TrimSuffix(name, ":"+u.Port())
		} else if u.Port() == "" {
			continue
		}
		// ホスト名を省いた URL（"http://:8181/"）では、":8181" をホスト名の代わりにする。
		if key := hostKey(name); r.add(key, u) {
			patterns[key] = hostPattern(name)
		}
	}
	if len(patterns) == 0 {
		return r
	}
	// "api.example" と "api.example.com" の両方があるときに、短いほうで一致が終わらないようにする。
	keys := slices.SortedFunc(maps.Keys(patterns), func(a, b string) int { return len(b) - len(a) })
	names := make([]string, 0, len(keys))
	for _, key := range keys {
		names = append(names, patterns[key])
	}
	r.pattern = regexp.MustCompile(
		`(?i)(` + strings.Join(names, "|") + `)\.?(?::\d*|%(?:25)*3A\d*)?`,
	)
	return r
}

// add は、ホスト host の URL u の秘匿値を加え、秘匿値があったかを返す。
func (r *URLRedactor) add(host string, u *url.URL) (found bool) {
	for segment := range strings.SplitSeq(u.EscapedPath(), "/") {
		if segment = unescapeSegment(segment); len(segment) > maxPlainSegmentLen {
			r.segments[segment] = append(r.segments[segment], host)
			r.maxSegmentLen = max(r.maxSegmentLen, len("%XX")*len(segment))
			found = true
		}
	}
	for param := range strings.SplitSeq(u.RawQuery, "&") {
		rawName, rawValue, _ := strings.Cut(param, "=")
		name, value := unescapeQuery(rawName), unescapeQuery(rawValue)
		switch {
		case value != "":
			r.params[name] = append(r.params[name], querySecret{host, value})
		case name != "":
			r.flags = append(r.flags, querySecret{host, name})
		default:
			continue
		}
		found = true
	}
	return found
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

var (
	// repeatedEscape は、何重にもエスケープされた "%" に一致する。
	repeatedEscape = regexp.MustCompile(`%(?:25)+`)
	escapedByte    = regexp.MustCompile(`%[0-9A-Fa-f]{2}`)
)

// hostKey は、ホスト名の表記の違い（大文字小文字と、何重かのエスケープ）をそろえる。
func hostKey(name string) string {
	name = repeatedEscape.ReplaceAllString(name, "%")
	// IPv6 のゾーン（"%eth0"）はエスケープではないので、解けるものだけを解く。
	return foldCase(escapedByte.ReplaceAllStringFunc(name, unescapeSegment))
}

// hostPattern は、ホスト名 name に、hostKey がそろえる表記のどれでも一致する正規表現（(?i) で使う）を
// 返す。net/http は、ASCII でないホスト名を、設定に書かれた大文字小文字のままエスケープして記録する。
func hostPattern(name string) string {
	var pattern strings.Builder
	for _, char := range name {
		if char == '%' {
			pattern.WriteString("%(?:25)*")
			continue
		}
		forms := []string{regexp.QuoteMeta(string(char))}
		for form := unicode.SimpleFold(char); ; form = unicode.SimpleFold(form) {
			if escaped := url.QueryEscape(string(form)); escaped != string(form) {
				forms = append(forms, strings.ReplaceAll(escaped, "%", "%(?:25)*"))
			}
			if form == char {
				break
			}
		}
		pattern.WriteString("(?:" + strings.Join(forms, "|") + ")")
	}
	return pattern.String()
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
	return r.hide(text, 0)
}

// hide は、text に含まれる設定済みの URL の秘匿値を伏せる。depth は、URL の入れ子の深さ。同じ深さでは
// 文字列を 1 度だけたどるので、時間は、設定済みのホストがいくつ現れても、長さに比例する。
func (r *URLRedactor) hide(text string, depth int) string {
	matches := r.pattern.FindAllStringSubmatchIndex(text, -1)
	if len(matches) == 0 {
		return text
	}
	var out strings.Builder
	written := 0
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
			out.WriteString(r.hideEscaped(text[start:end], tail, depth))
		}
		groups := plainURLTail.FindStringSubmatch(text[written:])
		written += len(groups[0])
		// パスの中には、別の設定済みのホストの URL が入っていることがある。そこから先では、両方の
		// ホストの秘匿値を伏せる。
		hosts := map[string]bool{hostKey(text[match[2]:match[3]]): true}
		out.WriteString(r.hidePath(groups[1], hosts, depth))
		out.WriteString(r.hideQuery(groups[2], hosts, depth))
	}
	out.WriteString(text[written:])
	return out.String()
}

// hideEscaped は、設定済みのホスト（表記は host）に続く、エスケープされたパスとクエリ tail の秘匿値を
// 伏せる。
func (r *URLRedactor) hideEscaped(host, tail string, depth int) string {
	unescaped, err := url.QueryUnescape(tail)
	if err != nil || depth >= maxNestedURLDepth {
		// 中を調べられないので、丸ごと伏せる。
		return redactedValue
	}
	prefix := unescapeQuery(host)
	hidden := r.hide(prefix+unescaped, depth+1)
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

// hidePath は、ホスト hosts の URL のパスの秘匿値を伏せる。パスの中に設定済みのホストがあれば、hosts に
// 加える。
func (r *URLRedactor) hidePath(path string, hosts map[string]bool, depth int) string {
	segments := strings.Split(path, "/")
	for i, segment := range segments {
		segments[i] = r.hideSegment(segment, hosts, depth)
		for _, match := range r.pattern.FindAllStringSubmatch(segment, -1) {
			hosts[hostKey(match[1])] = true
		}
	}
	return strings.Join(segments, "/")
}

func (r *URLRedactor) hideSegment(segment string, hosts map[string]bool, depth int) string {
	// 文章の中の URL には、直後の記号や、区切りの記号と別の文字列が続くことがある。長いほうから試す。
	for end := min(len(segment), r.maxSegmentLen); end > maxPlainSegmentLen; end-- {
		if endsWord(segment[end:]) && r.isSecretSegment(unescapeSegment(segment[:end]), hosts) {
			return redactedValue + r.hideNested(segment[end:], depth)
		}
	}
	return r.hideNested(segment, depth)
}

func (r *URLRedactor) isSecretSegment(segment string, hosts map[string]bool) bool {
	return slices.ContainsFunc(r.segments[segment], func(host string) bool { return hosts[host] })
}

// hideQuery は、ホスト hosts の URL のクエリ（先頭の "?" を含む）の秘匿値を伏せる。リクエストの URL では、
// クエリを組み立て直すので、設定とは表記や順序が変わり、ほかの引数も混ざる。引数ごとに照合する。
func (r *URLRedactor) hideQuery(query string, hosts map[string]bool, depth int) string {
	if query == "" {
		return ""
	}
	params := strings.Split(query[1:], "&")
	for i, param := range params {
		params[i] = r.hideParam(param, hosts, depth)
	}
	return "?" + strings.Join(params, "&")
}

func (r *URLRedactor) hideParam(param string, hosts map[string]bool, depth int) string {
	rawName, rawValue, _ := strings.Cut(param, "=")
	name, value := unescapeQuery(rawName), unescapeQuery(rawValue)
	punctuation := param[len(strings.TrimRight(param, urlTrailingPunctuation)):]
	for _, secret := range r.params[name] {
		if hosts[secret.host] && startsWithSecret(value, secret.value) {
			return rawName + "=" + redactedValue + punctuation
		}
	}
	for _, secret := range r.flags {
		if hosts[secret.host] && startsWithSecret(name, secret.value) {
			return redactedValue + punctuation
		}
	}
	return r.hideNested(param, depth)
}

// hideNested は、URL のパスの要素やクエリの引数 part に、設定済みの URL が入っていれば、その秘匿値を
// 伏せる。
func (r *URLRedactor) hideNested(part string, depth int) string {
	if !r.pattern.MatchString(part) {
		return part
	}
	if depth >= maxNestedURLDepth {
		return redactedValue
	}
	return r.hide(part, depth+1)
}

// startsWithSecret は、value が secret か、その後ろに記号で始まるものが続くかを返す。クエリのある baseURL
// に operation のパスをつなぐと、パスは最後の引数の値に続く。文章の中では、区切りの記号も続く。
func startsWithSecret(value, secret string) bool {
	rest, ok := strings.CutPrefix(value, secret)
	return ok && endsWord(rest)
}

// endsWord は、rest の直前で、ひと続きの値（ID やキーなど）が終わるかを返す。
func endsWord(rest string) bool {
	next, _ := utf8.DecodeRuneInString(rest)
	return next != '-' && next != '_' && !unicode.IsLetter(next) && !unicode.IsDigit(next)
}
