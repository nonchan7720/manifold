package util

import (
	"iter"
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
// 保存したファイルのダウンロード URL と署名付き URL は、どのホストのものでも、ファイルの ID を伏せる（RedactMediaID）。
//
// nil でも使える（設定の URL を扱わないだけになる）。
type URLRedactor struct {
	// hosts は、設定された URL のホスト（hostKey）。
	hosts map[string]bool
	// hostLens は、hosts の長さ（長い順、重複なし）。
	hostLens []int
	// segments は、パスの要素（エスケープを解いたもの）から、それを秘匿値とするホスト（hostKey）を引く。
	segments map[string][]string
	// maxSegmentLen は、segments のもっとも長い要素の、エスケープした表記での長さの上限。
	maxSegmentLen int
	// params は、クエリの引数の名前（エスケープを解いたもの）から、秘匿値を引く。
	params map[string][]querySecret
	// flags は、値の無い引数の名前。
	flags []querySecret
	// queries は、クエリ全体（設定の表記のまま）。
	queries []querySecret
}

// querySecret は、ホスト host の URL のクエリに含まれる秘匿値。
type querySecret struct{ host, value string }

var (
	// plainURLTail は、ホストに続くパスとクエリに一致する。
	plainURLTail = regexp.MustCompile("^(/[^\\s?#\"<>`]*)?(\\?[^\\s#\"<>`]*)?")
	// escapedURLTail は、エスケープされたパスとクエリに一致する。何重にもエスケープされていてもよい。
	escapedURLTail = regexp.MustCompile("(?i)^%(?:25)*(?:2F|3F)[^\\s/?#&\"<>`]*")
)

// NewURLRedactor は、設定された URL configured も伏せる URLRedactor を返す。URL でないもの
// （ローカルの spec のパスなど）は無視する。
func NewURLRedactor(configured ...string) *URLRedactor {
	r := &URLRedactor{
		hosts:    map[string]bool{},
		segments: map[string][]string{},
		params:   map[string][]querySecret{},
	}
	for _, rawURL := range configured {
		u, err := url.Parse(rawURL)
		if err != nil {
			continue
		}
		// ホスト名を省いた URL（"http://:8181/"）では、":8181" をホスト名の代わりにする。
		host := u.Host
		if u.Hostname() != "" {
			host = strings.TrimSuffix(host, ":"+u.Port())
		} else if u.Port() == "" {
			continue
		}
		if host = hostKey(strings.TrimSuffix(host, ".")); r.add(host, u) {
			r.hosts[host] = true
			r.hostLens = append(r.hostLens, len(host))
		}
	}
	// "api.example" と "x.api.example" の両方があるときは、長いほうに一致させる。
	slices.SortFunc(r.hostLens, func(a, b int) int { return b - a })
	r.hostLens = slices.Compact(r.hostLens)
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
	if u.RawQuery != "" {
		r.queries = append(r.queries, querySecret{host, u.RawQuery})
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

// foldCase は、大文字小文字の違いを、Unicode の規則でそろえる。strings.ToLower では "ſ"（U+017F）
// などが残るが、IDNA では "s" と同じホストになる。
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

// findHosts は、text に含まれる設定済みのホストを、終わりの位置（ポートを含む）と hostKey で返す。
// 後ろに、パスかクエリ（エスケープされたものも含む）が続くか、text が終わるものだけを探す。
//
// ホスト名の表記は、大文字小文字、エスケープ、ポートなどで変わる。区切りごとに切り出して表記をそろえ、
// 末尾の長さごとに hosts を引く。時間は text の長さに比例し、hosts の数にはほとんどよらない。
func (r *URLRedactor) findHosts(text string) iter.Seq2[int, string] {
	return func(yield func(end int, host string) bool) {
		start := 0
		for end := 0; end <= len(text); {
			size, startsTail := urlDelimiter(text[end:])
			if size == 0 {
				end++
				continue
			}
			if startsTail {
				host := r.hostAtEnd(text[:start], text[start:end])
				if host != "" && !yield(end, host) {
					return
				}
			}
			end += size
			start = end
		}
	}
}

// urlDelimiter は、text の先頭が URL のホスト名の終わりになる区切りなら、その長さを返す。startsTail は、
// その後ろにパスかクエリが続くか、text が終わっているか。
func urlDelimiter(text string) (size int, startsTail bool) {
	if text == "" {
		return 1, true
	}
	switch text[0] {
	case '/', '?':
		return 1, true
	case ' ', '\t', '\n', '\f', '\r', '#', '"', '<', '>', '`':
		return 1, false
	case '%':
		size = len("%")
		for strings.HasPrefix(text[size:], "25") {
			size += len("25")
		}
		if len(text) >= size+2 && (text[size] == '2' || text[size] == '3') &&
			text[size+1]|0x20 == 'f' {
			return size + 2, true
		}
	}
	return 0, false
}

// hostAtEnd は、before に続く text の末尾にある設定済みのホストを返す。無ければ空文字。
func (r *URLRedactor) hostAtEnd(before, text string) string {
	if text == "" {
		return ""
	}
	// JSON では "/" を "\/" と書けるので、末尾の "\" も除く。
	withPort := strings.TrimSuffix(hostKey(text), `\`)
	withoutPort := withPort
	colon := strings.LastIndexByte(withPort, ':')
	if colon >= 0 && strings.Trim(withPort[colon+1:], "0123456789") == "" {
		withoutPort = withPort[:colon]
	}
	for _, name := range []string{strings.TrimSuffix(withoutPort, "."), withPort} {
		for _, length := range r.hostLens {
			if length > len(name) || !r.hosts[name[len(name)-length:]] {
				continue
			}
			if endsWithinHost(before, name[:len(name)-length]) {
				break
			}
			return name[len(name)-length:]
		}
	}
	return ""
}

// maxSchemeEndLen は、beforeHost で調べる長さ。3 重にエスケープされた "://" が収まる。
const maxSchemeEndLen = 32

// beforeHost は、URL のホストの直前の "://"（エスケープされたものも含む）に一致する。
var beforeHost = regexp.MustCompile(`(?i)(?::|%(?:25)*3A)(?:/|%(?:25)*2F){2}$`)

// endsWithinHost は、before に続く text の末尾が URL のホスト名の途中かを返す。途中なら、続くホスト名は、
// 設定されたホストではなく、それで終わる別のホスト（"b.example" に対する "https://ab.example"）の一部。
// "://" も "@" も無ければホスト名の始まりは分からないので、漏らさないよう false にする。
func endsWithinHost(before, text string) bool {
	rest := strings.TrimRightFunc(text, func(r rune) bool {
		return r == '.' || r == '-' || r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)
	})
	if rest == text {
		return false
	}
	return strings.HasSuffix(rest, "@") ||
		rest == "" && beforeHost.MatchString(before[max(0, len(before)-maxSchemeEndLen):])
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
func (r *URLRedactor) Text(text string) string {
	return RedactText(r.hideConfigured(RedactMediaID(text)))
}

// URL は、URL の秘匿値を伏せる（RedactURL）。
func (r *URLRedactor) URL(rawURL string) string {
	return RedactURL(r.hideConfigured(RedactMediaID(rawURL)))
}

// Query は、クエリ文字列（先頭の "?" なし）の秘匿値を伏せる（RedactQuery）。
func (r *URLRedactor) Query(rawQuery string) string {
	return RedactQuery(r.hideConfigured(RedactMediaID(rawQuery)))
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
	// 秘匿値は、ホスト名に続くパスかクエリにある。どちらも無いログが多いので、先に除く。
	if r == nil || len(r.hosts) == 0 || !strings.ContainsAny(text, "/?%") {
		return text
	}
	return r.hide(text, 0)
}

// hide は、text に含まれる設定済みの URL の秘匿値を伏せる。depth は、URL の入れ子の深さ。
func (r *URLRedactor) hide(text string, depth int) string {
	var out strings.Builder
	written := 0
	for end, host := range r.findHosts(text) {
		// 前の URL のパスやクエリの中にあるものは、その URL と一緒に処理した。
		if end < written {
			continue
		}
		out.WriteString(text[written:end])
		written = end
		// パスやクエリの中には、別の設定済みのホストの URL が入っていることがある。そこから先では、
		// 両方のホストの秘匿値を伏せる。
		hosts := map[string]bool{host: true}
		if tail := escapedURLTail.FindString(text[end:]); tail != "" {
			written += len(tail)
			out.WriteString(r.hideEscaped(host, tail, depth))
			// 終わりにあるホスト名には、エスケープされていないパスが続くことがある。
			r.addHosts(hosts, tail)
		}
		groups := plainURLTail.FindStringSubmatch(text[written:])
		written += len(groups[0])
		out.WriteString(r.hidePath(groups[1], hosts, depth))
		out.WriteString(r.hideQuery(groups[2], hosts, depth))
	}
	if written == 0 {
		return text
	}
	out.WriteString(text[written:])
	return out.String()
}

// addHosts は、text に含まれる設定済みのホストを、hosts に加える。
func (r *URLRedactor) addHosts(hosts map[string]bool, text string) {
	for _, host := range r.findHosts(text) {
		hosts[host] = true
	}
}

// hideEscaped は、設定済みのホスト host に続く、エスケープされたパスとクエリ tail の秘匿値を伏せる。
func (r *URLRedactor) hideEscaped(host, tail string, depth int) string {
	// "+" は、パスでは "+" のままで、クエリでは空白になる。ここではどちらか分からないので残す。クエリの
	// 引数を照合するときに空白に戻す。
	unescaped, err := url.PathUnescape(tail)
	if err != nil || depth >= maxNestedURLDepth {
		// 中を調べられないので、丸ごと伏せる。
		return redactedValue
	}
	hidden := r.hide(host+unescaped, depth+1)
	if hidden == host+unescaped {
		return tail
	}
	return url.QueryEscape(strings.TrimPrefix(hidden, host))
}

// hidePath は、ホスト hosts の URL のパスの秘匿値を伏せる。パスの中に設定済みのホストがあれば、hosts に
// 加える。
func (r *URLRedactor) hidePath(path string, hosts map[string]bool, depth int) string {
	next, stop := iter.Pull2(r.findHosts(path))
	defer stop()
	hostEnd, host, ok := next()
	segments := strings.Split(path, "/")
	end := 0
	for i, segment := range segments {
		segments[i] = r.hideSegment(segment, hosts, depth)
		end += len(segment)
		for ; ok && hostEnd <= end; hostEnd, host, ok = next() {
			hosts[host] = true
		}
		end += len("/")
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
// クエリを組み立て直すので、設定とは表記や順序が変わり、ほかの引数も混ざる。引数ごとに照合する。引数の
// 値にエスケープされていない URL があると、その URL の 2 つ目以降の引数が、外側の引数のように並ぶ。
func (r *URLRedactor) hideQuery(query string, hosts map[string]bool, depth int) string {
	if query == "" {
		return ""
	}
	params := strings.Split(query[1:], "&")
	for i, param := range params {
		params[i] = r.hideParam(param, hosts, depth)
		r.addHosts(hosts, param)
	}
	query = strings.Join(params, "&")
	// 引数の区切りが分からない形（JSON の "\u0026"、直後に文章が続くなど）でも、設定の表記のままなら
	// 伏せる。
	for _, secret := range r.queries {
		if hosts[secret.host] {
			query = hideWholeQuery(query, secret.value)
		}
	}
	return "?" + query
}

// afterSeparator は、文字列の終わりが、ひと続きの引数の途中ではないことに一致する。エスケープされた区切り
// （"\u0026"、"%26"）は英数字で終わるので、別に見る。
var afterSeparator = regexp.MustCompile(`(?:^|[^0-9A-Za-z_-]|\\u[0-9A-Fa-f]{4}|%[0-9A-Fa-f]{2})$`)

// hideWholeQuery は、query に含まれる、設定の表記のままのクエリ secret を伏せる。短いもの（"v=1" など）は
// ほかの引数の一部（"rev=12"）にも当たるので、英数字が前後に続くものは残す。
func hideWholeQuery(query, secret string) string {
	if len(secret) > maxPlainSegmentLen {
		return strings.ReplaceAll(query, secret, redactedValue)
	}
	const maxSeparatorLen = len(`\u0026`)
	var out strings.Builder
	written := 0
	for from := 0; ; {
		i := strings.Index(query[from:], secret)
		if i < 0 {
			break
		}
		start := from + i
		end := start + len(secret)
		if !afterSeparator.MatchString(query[max(0, start-maxSeparatorLen):start]) ||
			endsWithinWord(query[end:]) {
			from = start + 1
			continue
		}
		out.WriteString(query[written:start])
		out.WriteString(redactedValue)
		written, from = end, end
	}
	out.WriteString(query[written:])
	return out.String()
}

// endsWithinWord は、rest の直前が、ASCII の英数字の並びの途中かを返す。日本語の文章はすぐ後ろに続くことが
// あるので、endsWord と違い、英数字だけを見る。
func endsWithinWord(rest string) bool {
	return rest != "" && rest[0] < utf8.RuneSelf && !endsWord(rest[:1])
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
	if depth < maxNestedURLDepth {
		return r.hide(part, depth+1)
	}
	for range r.findHosts(part) {
		return redactedValue
	}
	return part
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
