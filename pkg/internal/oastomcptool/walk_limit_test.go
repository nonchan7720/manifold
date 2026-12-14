package oastomcptool

import (
	"fmt"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi2"
	"github.com/getkin/kin-openapi/openapi3"
	"github.com/stretchr/testify/require"
)

// wideSharedJSONProps は、n 個のプロパティが同じ定義（m 個のプロパティを持つ）を参照する
// properties の JSON を返す。展開する数はおよそ n*m になる。
func wideSharedJSONProps(n int, ref string) string {
	var b strings.Builder
	for i := range n {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `"p%d":{"$ref":%q}`, i, ref)
	}
	return b.String()
}

func stringJSONProps(m int, extra string) string {
	var b strings.Builder
	for i := range m {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `"q%d":{"type":"string"}`, i)
	}
	if extra != "" {
		b.WriteString("," + extra)
	}
	return b.String()
}

func loadOpenAPI3ForTest(t *testing.T, spec string) *openapi3.T {
	t.Helper()
	doc, err := openapi3.NewLoader().LoadFromData([]byte(spec))
	require.NoError(t, err)
	return doc
}

func TestBuildInputSchemaLimited(t *testing.T) {
	const small = `{"openapi":"3.0.0","info":{"title":"t","version":"1"},
	  "paths":{"/x":{"post":{"requestBody":{"content":{"application/json":{"schema":{
	    "type":"object","properties":{"self":{"$ref":"#/components/schemas/Node"}}}}}},
	    "responses":{"200":{"description":"ok"}}}}},
	  "components":{"schemas":{"Node":{"type":"object","properties":{
	    "name":{"type":"string"},"child":{"$ref":"#/components/schemas/Node"}}}}}}`
	doc := loadOpenAPI3ForTest(t, small)
	schema, truncated := BuildInputSchemaLimited(doc.Paths.Find("/x").Post)
	require.False(t, truncated, "a cycle is not a truncation")
	require.Equal(t, BuildInputSchema(doc.Paths.Find("/x").Post), schema)

	large := fmt.Sprintf(`{"openapi":"3.0.0","info":{"title":"t","version":"1"},
	  "paths":{"/x":{"post":{"requestBody":{"content":{"application/json":{"schema":{
	    "type":"object","properties":{"data":{"type":"object","properties":{%s}}}}}}},
	    "responses":{"200":{"description":"ok"}}}}},
	  "components":{"schemas":{"B":{"type":"object","properties":{%s}}}}}`,
		wideSharedJSONProps(200, "#/components/schemas/B"), stringJSONProps(100, ""))
	doc = loadOpenAPI3ForTest(t, large)
	schema, truncated = BuildInputSchemaLimited(doc.Paths.Find("/x").Post)
	require.True(t, truncated)
	require.Equal(t, BuildInputSchema(doc.Paths.Find("/x").Post), schema)
}

func TestBuildInputSchemaSwaggerLimited(t *testing.T) {
	build := func(t *testing.T, spec string) (map[string]any, bool) {
		t.Helper()
		var doc openapi2.T
		require.NoError(t, doc.UnmarshalJSON([]byte(spec)))
		op := doc.Paths["/x"].Post
		schema, truncated := BuildInputSchemaSwaggerLimited(op, doc.Paths["/x"].Parameters, &doc)
		require.Equal(t, BuildInputSchemaSwagger(op, doc.Paths["/x"].Parameters, &doc), schema)
		return schema, truncated
	}

	_, truncated := build(t, `{"swagger":"2.0","info":{"title":"t","version":"1"},
	  "paths":{"/x":{"post":{"parameters":[{"in":"body","name":"body","schema":{
	    "type":"object","properties":{"name":{"type":"string"}}}}],
	    "responses":{"200":{"description":"ok"}}}}}}`)
	require.False(t, truncated)

	_, truncated = build(t, fmt.Sprintf(`{"swagger":"2.0","info":{"title":"t","version":"1"},
	  "paths":{"/x":{"post":{"parameters":[{"in":"body","name":"body","schema":{
	    "type":"object","properties":{"data":{"type":"object","properties":{%s}}}}}],
	    "responses":{"200":{"description":"ok"}}}}},
	  "definitions":{"B":{"type":"object","properties":{%s}}}}`,
		wideSharedJSONProps(200, "#/definitions/B"), stringJSONProps(100, "")))
	require.True(t, truncated)
}

func TestResponseBinaryFieldsLimited(t *testing.T) {
	response := func(rootProps, sharedProps string) string {
		return fmt.Sprintf(`{"openapi":"3.0.0","info":{"title":"t","version":"1"},
		  "paths":{"/x":{"get":{"responses":{"200":{"description":"ok","content":{
		    "application/json":{"schema":{"type":"object","properties":{%s}}}}}}}}},
		  "components":{"schemas":{"B":{"type":"object","properties":{%s}}}}}`,
			rootProps, sharedProps)
	}

	doc := loadOpenAPI3ForTest(t, response(
		`"file":{"type":"string","format":"binary"},"b":{"$ref":"#/components/schemas/B"}`,
		stringJSONProps(3, `"self":{"$ref":"#/components/schemas/B"}`),
	))
	fields, truncated := ResponseBinaryFieldsLimited(doc.Paths.Find("/x").Get)
	require.False(t, truncated, "a cycle is not a truncation")
	require.Equal(t, [][]string{{"file"}}, paths(fields))

	// 循環も共有の爆発も無いが、位置の数（200 × 100）が上限を超える。
	doc = loadOpenAPI3ForTest(t, response(
		wideSharedJSONProps(200, "#/components/schemas/B"),
		stringJSONProps(100, `"zfile":{"type":"string","format":"binary"}`),
	))
	fields, truncated = ResponseBinaryFieldsLimited(doc.Paths.Find("/x").Get)
	require.True(t, truncated)
	require.Equal(t, ResponseBinaryFields(doc.Paths.Find("/x").Get), fields)
}

func TestResponseBinaryFieldsSwaggerLimited(t *testing.T) {
	response := func(rootProps, sharedProps string) *openapi2.T {
		t.Helper()
		var doc openapi2.T
		require.NoError(t, doc.UnmarshalJSON([]byte(fmt.Sprintf(
			`{"swagger":"2.0","info":{"title":"t","version":"1"},"produces":["application/json"],
			  "paths":{"/x":{"get":{"responses":{"200":{"description":"ok","schema":{
			    "properties":{%s}}}}}}},
			  "definitions":{"B":{"type":"object","properties":{%s}}}}`,
			rootProps, sharedProps))))
		return &doc
	}

	doc := response(`"file":{"type":"file"}`, stringJSONProps(1, ""))
	fields, truncated := ResponseBinaryFieldsSwaggerLimited(doc.Paths["/x"].Get, doc)
	require.False(t, truncated)
	require.Equal(t, [][]string{{"file"}}, paths(fields))

	doc = response(wideSharedJSONProps(200, "#/definitions/B"), stringJSONProps(100, ""))
	_, truncated = ResponseBinaryFieldsSwaggerLimited(doc.Paths["/x"].Get, doc)
	require.True(t, truncated)
}
