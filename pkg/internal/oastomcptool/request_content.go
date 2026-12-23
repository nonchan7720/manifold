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
// パラメータ付き（"application/json; charset=utf-8"）、"+json"（"application/vnd.api+json"）、
// ワイルドカード（"*/*"。JSON で送る）のキーも読む。
func requestContent(
	content openapi3.Content, kind string,
) (contentType string, mt *openapi3.MediaType) {
	if mt := content[kind]; mt != nil {
		return kind, mt
	}
	if hasPlainRequestContent(content) {
		return "", nil
	}
	for _, key := range slices.Sorted(maps.Keys(content)) {
		base, _, err := mime.ParseMediaType(key)
		if content[key] == nil || err != nil {
			continue
		}
		switch {
		case base == kind, kind == jsonContentType && strings.HasSuffix(base, "+json"):
			return key, content[key]
		case kind == jsonContentType && (base == "*/*" || base == "application/*"):
			return jsonContentType, content[key]
		}
	}
	return "", nil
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
func jsonRequestContentTypeSwagger(operation *openapi2.Operation, spec *openapi2.T) string {
	consumes := operation.Consumes
	if len(consumes) == 0 && spec != nil {
		consumes = spec.Consumes
	}
	if types := jsonMediaTypes(consumes); len(types) > 0 {
		return types[0]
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
