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

// requestContent は、リクエストボディの content から、kind（jsonContentType など）として送る
// メディアタイプを選ぶ。contentType は送るときの Content-Type。無ければ mt は nil。
//
// kind と完全に一致するキーを優先する。3 つの kind のどれとも完全に一致するキーが無いときだけ、
// パラメータ付き（"application/json; charset=utf-8"）と "+json"（"application/vnd.api+json"）、
// それも無ければワイルドカード（"*/*"。JSON で送る）のキーを読む。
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
		if mt == nil || err != nil {
			continue
		}
		if base == kind && kind != jsonContentType {
			return key, mt
		}
		if kind != jsonContentType || !acceptsObjectBody(mt) {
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

// acceptsObjectBody は、ボディの最上位がオブジェクトになり得るかを返す。ツールの引数 body は
// オブジェクトなので、配列のボディ（JSON Patch など）は正しく送れない。
func acceptsObjectBody(mt *openapi3.MediaType) bool {
	if mt.Schema == nil || mt.Schema.Value == nil {
		return true
	}
	schema := mt.Schema.Value
	if len(schema.AllOf) > 0 {
		schema = mergeAllOf(schema)
	}
	return schema.Type == nil || len(*schema.Type) == 0 || schema.Type.Includes("object")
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

// WithoutShadowingRequestBody は、1.32.x までが読まなかった JSON のリクエストボディと、入力の名前が
// "body" のパラメータの両方がある operation から、ボディを除いて返す。ボディもツールの引数 body に
// 載るので、両方を読むと、パラメータに渡した値をボディとしても送ってしまう。
func WithoutShadowingRequestBody(operation *openapi3.Operation) *openapi3.Operation {
	if operation.RequestBody == nil || operation.RequestBody.Value == nil {
		return operation
	}
	_, mt := requestContent(operation.RequestBody.Value.Content, jsonContentType)
	if mt == nil || !slices.ContainsFunc(operation.Parameters, func(p *openapi3.ParameterRef) bool {
		return p != nil && p.Value != nil && sanitizeParamName(p.Value.Name) == "body"
	}) {
		return operation
	}
	return WithPlainRequestContent(operation)
}
