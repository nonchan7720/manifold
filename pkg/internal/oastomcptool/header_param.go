package oastomcptool

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/getkin/kin-openapi/openapi2"
	"github.com/getkin/kin-openapi/openapi3"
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
	"Keep-Alive":          true,
	"Proxy-Connection":    true,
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
	var cookieParams [][2]string // 名前と値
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
			cookieParams = append(cookieParams, [2]string{p.name, text})
			continue
		}
		key := http.CanonicalHeaderKey(p.name)
		if ignoredHeaderParams[key] || reserved[key] {
			continue
		}
		headers[key] = text
	}
	// in: header の Cookie の引数も残すため、ヘッダーを決めてから足す。
	cookies := newCookieHeader(headers["Cookie"])
	for _, p := range cookieParams {
		if err := cookies.add(p[0], p[1]); err != nil {
			return err
		}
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
	// cookie.String() は、カンマや空白を含む値を引用符で囲む。配列（"1,2"）の値が変わってしまう。
	c.pairs = append(c.pairs, name+"="+value)
	c.added = true
	return nil
}

// WithoutUnsentHeaders は、送らないヘッダー（ignoredHeaderParams）のパラメータを除いた operation の
// 複製を返す。除くものが無ければ operation をそのまま返す。
//
// input schema に載せると、エージェントは利用者にトークンなどを尋ねて引数に入れるが、その値は使わずに
// 捨てるので、秘匿値が会話に残るだけになる。
func WithoutUnsentHeaders(operation *openapi3.Operation) *openapi3.Operation {
	unsent := func(ref *openapi3.ParameterRef) bool {
		return ref != nil && ref.Value != nil && isUnsentHeader(ref.Value.In, ref.Value.Name)
	}
	if !slices.ContainsFunc(operation.Parameters, unsent) {
		return operation
	}
	copied := *operation
	copied.Parameters = slices.DeleteFunc(slices.Clone(operation.Parameters), unsent)
	return &copied
}

// WithoutUnsentHeadersSwagger は WithoutUnsentHeaders の Swagger 2.x 版。パスに書かれた
// pathItemParams と $ref を operation の parameters にまとめるので、以後は pathItemParams を渡さない。
func WithoutUnsentHeadersSwagger(
	operation *openapi2.Operation, pathItemParams []*openapi2.Parameter, spec *openapi2.T,
) *openapi2.Operation {
	copied := *operation
	copied.Parameters = slices.DeleteFunc(
		mergeSwaggerParams(operation, pathItemParams, spec),
		func(p *openapi2.Parameter) bool { return isUnsentHeader(p.In, p.Name) },
	)
	return &copied
}

func isUnsentHeader(in, name string) bool {
	return in == openapi3.ParameterInHeader && ignoredHeaderParams[http.CanonicalHeaderKey(name)]
}
