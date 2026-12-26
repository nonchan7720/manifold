package oastomcptool

import (
	"slices"

	"github.com/getkin/kin-openapi/openapi3"
)

// WithPathLevelParameters は、パス（Path Item）に書かれた parameters を operation の parameters に
// 合わせた複製を返す。合わせるものが無ければ operation をそのまま返す。
//
// パスの parameters は、そのパスのすべての operation に効く。同じ name と in の組があれば
// operation 側を使う（OpenAPI 3.x の Path Item Object）。これを読まないと、
// `/users/{id}` の id をパスに 1 回だけ書いた spec で、`{id}` を文字どおり送ってしまう。
func WithPathLevelParameters(
	operation *openapi3.Operation, pathLevel openapi3.Parameters,
) *openapi3.Operation {
	merged := make(openapi3.Parameters, 0, len(pathLevel)+len(operation.Parameters))
	for _, ref := range pathLevel {
		if ref == nil || ref.Value == nil ||
			operation.Parameters.GetByInAndName(ref.Value.In, ref.Value.Name) != nil {
			continue
		}
		merged = append(merged, ref)
	}
	if len(merged) == 0 {
		return operation
	}
	copied := *operation
	copied.Parameters = slices.Concat(merged, operation.Parameters)
	return &copied
}
