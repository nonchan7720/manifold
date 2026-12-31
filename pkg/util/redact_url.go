package util

import (
	"net/url"
	"regexp"
	"strings"
)

// urlInText は、文章（エラー文など）に含まれる絶対 URL に一致する。"'" は URL の中でも使えるので
// 区切りとみなさない（そこで切ると、後ろの秘匿値を見落とす）。
var urlInText = regexp.MustCompile("(?i)\\b[a-z][a-z0-9+.-]*://[^\\s\"<>`]+")

// urlTrailingPunctuation は、文章の中の URL の直後に続きやすい、URL の一部ではない記号。
const urlTrailingPunctuation = "'),.;:"

// maxNestedURLDepth は、クエリの値に入れ子になった URL を調べる深さの上限。超えた値は
// 中を調べずに丸ごとマスクする（上限が無いと、計算量が入力の長さの 2 乗になる）。
const maxNestedURLDepth = 3

// RedactQuery は、クエリ文字列（先頭の "?" なし）の機密パラメータの値をマスクする。
func RedactQuery(rawQuery string) string {
	redacted, _ := redactQuery(rawQuery, 0)
	return SanitizeLog(redacted)
}

// RedactURL は、URL（絶対 URL、またはパスとクエリ）の機密パラメータの値と userinfo を
// マスクする。
func RedactURL(rawURL string) string {
	redacted, _ := redactURL(rawURL, 0)
	return redacted
}

// RedactText は、文章に含まれる絶対 URL の秘匿値をマスクする。秘匿値の無い URL は、
// 前後の記号を巻き込んで書き換えないようにそのまま残す。
func RedactText(text string) string {
	redacted, _ := redactText(text, 0)
	return redacted
}

// 以下の関数の masked は、値を 1 つでもマスクしたかどうか。結果の文字列の比較では判定
// しない。クエリの並べ替えだけでも変わり、秘匿値そのものが "REDACTED" を含むこともある。

// redactQuery は、署名の引数で始まるクエリを、伏せたあとも署名の引数で始まる形にする。RedactMediaID が、
// そのあとでも署名付き URL と見分けて、ファイルの ID を伏せられるようにするため。
func redactQuery(rawQuery string, depth int) (_ string, masked bool) {
	if rawQuery == "" {
		return "", false
	}
	values, err := url.ParseQuery(rawQuery)
	presigned := strings.HasPrefix(rawQuery, presignedParamPrefix)
	if err != nil {
		if presigned {
			return presignedParamPrefix + redactedValue, true
		}
		return redactedValue, true
	}
	for k, vs := range values {
		if isSensitiveQueryParam(k) {
			values[k] = []string{redactedValue}
			masked = true
			continue
		}
		for i, v := range vs {
			nested, nestedMasked := redactText(v, depth+1)
			if nestedMasked {
				vs[i] = nested
				masked = true
			}
		}
	}
	encoded := values.Encode()
	if presigned && !strings.HasPrefix(encoded, presignedParamPrefix) {
		if i := strings.Index(encoded, "&"+presignedParamPrefix); i >= 0 {
			encoded = encoded[i+1:] + "&" + encoded[:i]
		}
	}
	return encoded, masked
}

func redactURL(rawURL string, depth int) (_ string, masked bool) {
	rawURL, masked = redactUserinfo(rawURL)
	// フラグメントはクエリの一部ではないので、分けてからマスクする。OAuth の implicit flow の
	// ようにフラグメントにトークンが載る場合だけ、クエリと同じ規則で置き換える。
	base, fragment, hasFragment := strings.Cut(rawURL, "#")
	if path, rawQuery, ok := strings.Cut(base, "?"); ok {
		query, queryMasked := redactQuery(rawQuery, depth)
		base = SanitizeLog(path + "?" + query)
		masked = masked || queryMasked
	}
	if !hasFragment {
		return base, masked
	}
	// "#/cb?code=..." のように、フラグメントの中にパスとクエリを持つ URL もある。
	parts := strings.SplitN(fragment, "?", 2)
	for i, part := range parts {
		if redacted, partMasked := redactQuery(part, depth); partMasked {
			parts[i] = SanitizeLog(redacted)
			masked = true
		}
	}
	return base + "#" + strings.Join(parts, "?"), masked
}

func redactText(text string, depth int) (_ string, masked bool) {
	if !strings.Contains(text, "://") {
		return text, false
	}
	if depth > maxNestedURLDepth {
		return redactedValue, true
	}
	text = urlInText.ReplaceAllStringFunc(text, func(match string) string {
		rawURL := strings.TrimRight(match, urlTrailingPunctuation)
		redacted, urlMasked := redactURL(rawURL, depth)
		if !urlMasked {
			return match
		}
		masked = true
		return redacted + match[len(rawURL):]
	})
	return text, masked
}

// redactUserinfo は、URL の userinfo をまとめてマスクする。ユーザー名だけを残さないのは、
// "https://TOKEN@host" や "https://TOKEN:x-oauth-basic@host" のように、ユーザー名の側が
// トークンの形式があるため。"@" がクエリより後ろにしか無ければ、残りもすべてマスクする。
func redactUserinfo(rawURL string) (_ string, masked bool) {
	scheme, rest, ok := strings.Cut(rawURL, "://")
	if !ok {
		return rawURL, false
	}
	at := strings.LastIndex(rest[:userinfoSearchEnd(rawURL, rest)], "@")
	if at <= 0 {
		return rawURL, false
	}
	if strings.ContainsAny(rest[:at], "?#") {
		// この "@" は、userinfo ではなくクエリの値の中かもしれない。その場合、後ろはホストでは
		// なく、値の残りとほかのパラメータなので、残さない。
		return scheme + "://" + redactedValue, true
	}
	return scheme + "://" + redactedValue + rest[at:], true
}

// userinfoSearchEnd は、userinfo の終わりの "@" を rest（"://" の後ろ）のどこまで探すかを返す。
//
// 正しい URL なら、最初の "/"、"?"、"#" までの authority の中だけでよい。パスワードの "/" などを
// エスケープしていない URL では、"@" がその後ろに来る。そのままでは秘匿値が残るので、
// 資格情報を含むと見られる場合は後ろまで探す。ホストやパスまでマスクし過ぎることがあるが、
// 漏らすよりよい。
func userinfoSearchEnd(rawURL, rest string) int {
	end := strings.IndexAny(rest, "/?#")
	if end < 0 {
		return len(rest)
	}
	authority := rest[:end]
	if _, err := url.Parse(rawURL); err != nil || strings.Contains(authority, "@") {
		return len(rest)
	}
	// "user:12/34@host" は、ホスト user・ポート 12 の URL としても解析できる。ポートの付いた
	// URL のクエリに "@" があるのは普通なので、パスまでを探す。
	if strings.Contains(authority, ":") && !strings.HasPrefix(authority, "[") {
		if pathEnd := strings.IndexAny(rest, "?#"); pathEnd >= 0 {
			return pathEnd
		}
		return len(rest)
	}
	return end
}
