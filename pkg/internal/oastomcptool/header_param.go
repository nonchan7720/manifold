package oastomcptool

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/nonchan7720/manifold/pkg/internal/contexts"
)

// ignoredHeaderParams は、in: header のパラメータに書かれていても送らないヘッダー。OpenAPI は
// Accept・Content-Type・Authorization の定義を無視すると決めている。Accept-Encoding を自分で付けると、
// net/http が応答を展開しなくなり、圧縮されたままのバイト列がツールの結果になる。残りは HTTP の
// 接続そのものを制御するヘッダーで、呼び出し側に決めさせない。
var ignoredHeaderParams = map[string]bool{
	"Accept":              true,
	"Accept-Encoding":     true,
	"Content-Type":        true,
	"Authorization":       true,
	"Proxy-Authorization": true,
	"Host":                true,
	"Connection":          true,
	"Upgrade":             true,
	"Te":                  true,
	"Trailer":             true,
	"Transfer-Encoding":   true,
	"Content-Length":      true,
}

// headerParam は in: header / in: cookie のパラメータ 1 つ。
type headerParam struct {
	// input は input schema 上の名前、name は spec の名前。
	input, name string
	cookie      bool
	// explode は、object を k=v の形で並べる（OpenAPI 3.x の explode: true）かどうか。
	explode bool
	// collectionFormat は Swagger 2.x の配列の区切り方。空なら ","。
	collectionFormat string
}

// applyHeaderParams は、input の in: header / in: cookie のパラメータを headers（リクエストに付ける
// ヘッダー。キーは正規化済み）に足す。
//
// 運用者が設定した headers と、接続中のクライアントが送ってきたヘッダー（contexts.FromHeaderContext）は
// 上書きしない。値を決めるのはツールの呼び出し側（エージェント）で、固定した資格情報やテナントの指定を
// 引数で差し替えられてはいけないため。Cookie も同じで、設定済みの名前の Cookie は足さない。
func (e extractParameter) applyHeaderParams(
	ctx context.Context, headers map[string]string, input map[string]any,
) error {
	reserved := map[string]bool{}
	for name := range headers {
		reserved[http.CanonicalHeaderKey(name)] = true
	}
	for name := range contexts.FromHeaderContext(ctx) {
		reserved[http.CanonicalHeaderKey(name)] = true
	}
	cookies := newCookieHeader(headers["Cookie"])
	for _, p := range e.headerParams {
		value := input[p.input]
		if isEmptyFormValue(value) {
			continue
		}
		text := p.serialize(value)
		if text == "" {
			continue
		}
		if p.cookie {
			if err := cookies.add(p.name, text); err != nil {
				return err
			}
			continue
		}
		key := http.CanonicalHeaderKey(p.name)
		if ignoredHeaderParams[key] || reserved[key] {
			continue
		}
		headers[key] = text
	}
	if cookies.added {
		headers["Cookie"] = strings.Join(cookies.pairs, "; ")
	}
	return nil
}

// serialize は値を 1 行の文字列にする（OpenAPI 3.x の style: simple、Swagger 2.x の
// collectionFormat）。
func (p headerParam) serialize(value any) string {
	switch v := value.(type) {
	case map[string]any:
		parts := make([]any, 0, len(v)*2)
		for _, k := range sortedKeys(v) {
			switch {
			case isEmptyFormValue(v[k]):
			case p.explode:
				parts = append(parts, k+"="+stringifyParamValue(v[k]))
			default:
				parts = append(parts, k, v[k])
			}
		}
		return joinQueryItems(parts, ",")
	case []any:
		items := nonEmptyItems(v)
		if p.collectionFormat != "" {
			items = swaggerCollectionValues(items, p.collectionFormat)
		}
		return joinQueryItems(items, ",")
	}
	return stringifyParamValue(value)
}

// cookieHeader は Cookie ヘッダーを組み立てる。
type cookieHeader struct {
	names map[string]bool
	pairs []string
	added bool
}

// newCookieHeader は、運用者が設定した Cookie ヘッダーの値 configured から始める。
func newCookieHeader(configured string) *cookieHeader {
	c := &cookieHeader{names: map[string]bool{}}
	if configured == "" {
		return c
	}
	c.pairs = append(c.pairs, configured)
	for pair := range strings.SplitSeq(configured, ";") {
		name, _, _ := strings.Cut(pair, "=")
		c.names[strings.TrimSpace(name)] = true
	}
	return c
}

func (c *cookieHeader) add(name, value string) error {
	if c.names[name] {
		return nil
	}
	cookie := &http.Cookie{Name: name, Value: value} //nolint:gosec // 送る側なので属性は要らない
	// ";" などを含む値をそのまま並べると、別の Cookie を足せてしまう。エラーには値を入れない。
	if cookie.Valid() != nil {
		return fmt.Errorf(
			"cookie parameter %q: the value has characters not allowed in a cookie",
			name,
		)
	}
	c.names[name] = true
	c.pairs = append(c.pairs, cookie.String())
	c.added = true
	return nil
}
