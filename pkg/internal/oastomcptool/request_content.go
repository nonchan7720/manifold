package oastomcptool

import (
	"maps"
	"mime"
	"slices"
	"strings"

	"github.com/getkin/kin-openapi/openapi2"
	"github.com/getkin/kin-openapi/openapi3"
)

const (
	jsonContentType       = "application/json"
	urlencodedContentType = "application/x-www-form-urlencoded"
	multipartContentType  = "multipart/form-data"
)

// selectRequestContent は、リクエストボディの content から、ツールの引数に載せて送るメディアタイプ mt と、
// その種類 kind（jsonContentType など）を選ぶ。JSON、urlencoded、multipart の順に、スキーマのあるものを
// 使う。どれにもスキーマが無ければ、同じ順で先にあるものを返す。
//
// input schema を作る側と送る側は、必ずこの関数で選ぶ。別々に選ぶと、引数に載せたフィールドを送らない
// ことがある（スキーマの無い application/json と、フォームが併記されているときなど）。
func selectRequestContent(content openapi3.Content) (kind string, mt *openapi3.MediaType) {
	for _, candidate := range []string{
		jsonContentType, urlencodedContentType, multipartContentType,
	} {
		_, found := requestContent(content, candidate)
		if found == nil {
			continue
		}
		if found.Schema != nil && found.Schema.Value != nil {
			return candidate, found
		}
		if mt == nil {
			kind, mt = candidate, found
		}
	}
	return kind, mt
}

// requestContent は、リクエストボディの content から、kind（jsonContentType など）として送る
// メディアタイプを選ぶ。contentType は送るときの Content-Type。無ければ mt は nil。
//
// kind と完全に一致するキーを優先する。3 つの kind のどれとも完全に一致するキーが無いときだけ、
// パラメータ付き（"application/json; charset=utf-8"）と "+json"（"application/vnd.api+json"）、
// それも無ければワイルドカード（"*/*"。JSON で送る）のキーを読む。スキーマの無いものは、ツールの引数に
// 載せられないので読まない。
func requestContent(
	content openapi3.Content, kind string,
) (contentType string, mt *openapi3.MediaType) {
	if mt := content[kind]; mt != nil {
		return kind, mt
	}
	if hasPlainRequestContent(content) {
		return "", nil
	}
	var wildcard *openapi3.MediaType
	for _, key := range slices.Sorted(maps.Keys(content)) {
		mt := content[key]
		base, _, err := mime.ParseMediaType(key)
		if err != nil || mt == nil || mt.Schema == nil || mt.Schema.Value == nil {
			continue
		}
		if base == kind && kind != jsonContentType {
			return key, mt
		}
		if kind != jsonContentType || !acceptsObject(mt.Schema.Value, map[*openapi3.Schema]bool{}) {
			continue
		}
		switch {
		case base == kind, isConcreteJSONSuffix(base):
			return key, mt
		case wildcard == nil && slices.Contains(jsonWildcards, base):
			wildcard = mt
		}
	}
	if wildcard != nil {
		return jsonContentType, wildcard
	}
	return "", nil
}

// jsonWildcards は、JSON を送ってよいワイルドカード。そのままでは Content-Type にできないので、
// jsonContentType で送る。
var jsonWildcards = []string{"*/*", "application/*", "application/*+json"}

// isConcreteJSONSuffix は、base が "+json" の具体的なメディアタイプか（"application/*+json" の
// ようなワイルドカードではないか）を返す。
func isConcreteJSONSuffix(base string) bool {
	return strings.HasSuffix(base, "+json") && !strings.Contains(base, "*")
}

// acceptsObject は、schema の値がオブジェクトになり得るかを返す。ツールの引数 body はオブジェクトなので、
// 配列のボディ（JSON Patch など）は正しく送れない。
//
// known は、調べたスキーマの結果。調べている途中のものは false にして、自分を参照する oneOf / anyOf でも
// 止まるようにする。
func acceptsObject(schema *openapi3.Schema, known map[*openapi3.Schema]bool) bool {
	if result, ok := known[schema]; ok {
		return result
	}
	known[schema] = false
	merged, _ := mergeAllOfShape(schema)
	var result bool
	if merged.Type != nil && len(*merged.Type) > 0 {
		result = merged.Type.Includes("object")
	} else {
		accepts := func(branches openapi3.SchemaRefs) bool {
			return len(branches) == 0 ||
				slices.ContainsFunc(branches, func(ref *openapi3.SchemaRef) bool {
					return ref != nil && ref.Value != nil && acceptsObject(ref.Value, known)
				})
		}
		result = accepts(merged.OneOf) && accepts(merged.AnyOf)
	}
	known[schema] = result
	return result
}

func hasPlainRequestContent(content openapi3.Content) bool {
	return content[jsonContentType] != nil ||
		content[urlencodedContentType] != nil ||
		content[multipartContentType] != nil
}

// jsonRequestContentType は、operation の JSON のリクエストボディを送るときの Content-Type を返す。
func jsonRequestContentType(operation *openapi3.Operation) string {
	if operation.RequestBody != nil && operation.RequestBody.Value != nil {
		content := operation.RequestBody.Value.Content
		if contentType, mt := requestContent(content, jsonContentType); mt != nil {
			return contentType
		}
	}
	return jsonContentType
}

// jsonRequestContentTypeSwagger は jsonRequestContentType の Swagger 2.x 版。consumes から選ぶ。
// ツールの引数 body はオブジェクトなので、必ず配列になる JSON Patch は選ばない。application/json が
// パラメータ付きで書かれていても、1.32.x までと同じ値で送る（JSON の charset に意味は無い）。
func jsonRequestContentTypeSwagger(operation *openapi2.Operation, spec *openapi2.T) string {
	consumes := operation.Consumes
	if consumes == nil && spec != nil { // 空の配列は、全体の定義を打ち消す
		consumes = spec.Consumes
	}
	for _, mediaType := range jsonMediaTypes(consumes) {
		base, _, _ := strings.Cut(mediaType, ";")
		base = strings.ToLower(strings.TrimSpace(base))
		if base == jsonContentType {
			return jsonContentType
		}
		if !strings.Contains(base, "*") && base != "application/json-patch+json" {
			return mediaType
		}
	}
	return jsonContentType
}

// WithPlainRequestContent は、1.32.x までが読んだリクエストボディだけを残した operation を返す。
// 完全に一致するキーが無ければ、ボディの無い複製になる。1.32.x までの tools.file との照合に使う。
func WithPlainRequestContent(operation *openapi3.Operation) *openapi3.Operation {
	body := operation.RequestBody
	if body == nil || body.Value == nil || hasPlainRequestContent(body.Value.Content) {
		return operation
	}
	copied := *operation
	copied.RequestBody = nil
	return &copied
}

// WithoutShadowingRequestBody は、1.32.x までが読まなかったリクエストボディの引数（JSON なら "body"、
// フォームなら各フィールド）が、パラメータと同じ名前になる operation から、ボディを除いて返す。両方を
// 読むと、パラメータに渡した値をボディとしても送り、ボディに渡した値を URL などにも載せてしまう。
func WithoutShadowingRequestBody(operation *openapi3.Operation) *openapi3.Operation {
	plain := WithPlainRequestContent(operation)
	if plain == operation {
		return operation
	}
	extracted := extractParameters(operation)
	names := map[string]bool{}
	for _, name := range extracted.bodyParams {
		names[name] = true
	}
	for name := range extracted.formParams {
		names[sanitizeParamName(name)] = true
	}
	if slices.ContainsFunc(operation.Parameters, func(p *openapi3.ParameterRef) bool {
		return p != nil && p.Value != nil && names[sanitizeParamName(p.Value.Name)]
	}) {
		return plain
	}
	return operation
}
