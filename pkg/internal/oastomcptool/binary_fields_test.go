package oastomcptool

import (
	"fmt"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi2"
	"github.com/getkin/kin-openapi/openapi3"
	"github.com/stretchr/testify/require"
)

func paths(fields []BinaryField) [][]string {
	var out [][]string
	for _, f := range fields {
		out = append(out, f.Path)
	}
	return out
}

func TestResponseBinaryFields_OpenAPI3(t *testing.T) {
	const spec = `{"openapi":"3.0.0","info":{"title":"t","version":"1"},"paths":{
	  "/a":{"get":{"responses":{"200":{"description":"ok","content":{"application/json":{"schema":{"$ref":"#/components/schemas/A"}}}}}}},
	  "/b":{"get":{"responses":{"200":{"description":"ok","content":{"application/vnd.x+json":{"schema":{"type":"array","items":{"type":"object","properties":{"f":{"type":"string","format":"binary","contentMediaType":"image/png"}}}}}}}}}},
	  "/c":{"get":{"responses":{"200":{"description":"ok","content":{"image/png":{"schema":{"type":"string","format":"binary"}}}}}}},
	  "/d":{"get":{"responses":{"400":{"description":"err","content":{"application/json":{"schema":{"type":"object","properties":{"f":{"type":"string","format":"binary"}}}}}}}}},
	  "/e":{"get":{"responses":{"200":{"description":"ok","content":{"text/plain":{"schema":{"type":"object","properties":{"f":{"type":"string","format":"binary"}}}}}}}}}
	},"components":{"schemas":{
	  "A":{"type":"object","properties":{"x":{"type":"string","format":"binary"},"n":{"$ref":"#/components/schemas/N"},"self":{"$ref":"#/components/schemas/A"}}},
	  "N":{"type":"object","properties":{"list":{"type":"array","items":{"type":"string","format":"binary"}}}}
	}}}`
	doc, err := openapi3.NewLoader().LoadFromData([]byte(spec))
	require.NoError(t, err)

	tests := []struct {
		name string
		path string
		want [][]string
		mt   string
	}{
		{
			"ref, nested, array, recursive",
			"/a",
			[][]string{{"n", "list", BinaryArrayItem}, {"x"}},
			"",
		},
		{
			"+json array of objects with media type",
			"/b",
			[][]string{{BinaryArrayItem, "f"}},
			"image/png",
		},
		{"whole body binary is not a field", "/c", nil, ""},
		{"non-2xx ignored", "/d", nil, ""},
		{"non-json ignored", "/e", nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ResponseBinaryFields(doc.Paths.Find(tt.path).Get)
			require.ElementsMatch(t, tt.want, paths(got))
			if tt.mt != "" {
				require.Equal(t, tt.mt, got[0].MediaType)
			}
		})
	}
}

func TestResponseBinaryFieldsSwagger(t *testing.T) {
	const spec = `{"swagger":"2.0","info":{"title":"t","version":"1"},"paths":{
	  "/a":{"get":{"produces":["application/json"],"responses":{"200":{"description":"ok","schema":{"$ref":"#/definitions/A"}}}}},
	  "/b":{"get":{"produces":["image/png"],"responses":{"200":{"description":"ok","schema":{"type":"file"}}}}}
	},"definitions":{
	  "A":{"type":"object","properties":{"x":{"type":"file"},"y":{"type":"string","format":"binary"},"l":{"type":"array","items":{"$ref":"#/definitions/B"}}}},
	  "B":{"type":"object","properties":{"z":{"type":"string","format":"binary"},"a":{"$ref":"#/definitions/A"}}}
	}}`
	var doc openapi2.T
	require.NoError(t, doc.UnmarshalJSON([]byte(spec)))

	got := ResponseBinaryFieldsSwagger(doc.Paths["/a"].Get, &doc)
	require.ElementsMatch(t, [][]string{
		{"x"}, {"y"}, {"l", BinaryArrayItem, "z"},
	}, paths(got))
	require.Empty(t, ResponseBinaryFieldsSwagger(doc.Paths["/b"].Get, &doc))
}

// allOfChainDefinitions は、D<i> の allOf が D<i-1> への参照を 2 つずつ持つ定義を作る。
// 経路ごとに探索し直すと、呼び出し回数が 2^depth に増える。
func allOfChainDefinitions(depth int, ref func(i int) string, leaf string) string {
	var b strings.Builder
	fmt.Fprintf(&b, `"D0":%s`, leaf)
	for i := 1; i <= depth; i++ {
		fmt.Fprintf(&b, `,"D%d":{"allOf":[{"$ref":%q},{"$ref":%q}]}`, i, ref(i-1), ref(i-1))
	}
	return b.String()
}

func TestResponseBinaryFields_SharedAllOfRefs_DoNotExplode(t *testing.T) {
	const depth = 40
	leaf := `{"type":"object","properties":{"f":{"type":"string","format":"binary"}}}`

	t.Run("openapi3", func(t *testing.T) {
		defs := allOfChainDefinitions(depth, func(i int) string {
			return fmt.Sprintf("#/components/schemas/D%d", i)
		}, leaf)
		spec := fmt.Sprintf(`{"openapi":"3.0.0","info":{"title":"t","version":"1"},"paths":{
		  "/x":{"get":{"responses":{
		    "200":{"description":"ok","content":{"application/octet-stream":{"schema":{"type":"string","format":"binary"}}}},
		    "202":{"description":"ok","content":{"application/json":{"schema":{"$ref":"#/components/schemas/D%d"}}}}}}}
		},"components":{"schemas":{%s}}}`, depth, defs)
		doc, err := openapi3.NewLoader().LoadFromData([]byte(spec))
		require.NoError(t, err)

		got := ResponseBinaryFields(doc.Paths.Find("/x").Get)
		require.Equal(t, [][]string{{"f"}}, paths(got))
	})

	t.Run("swagger", func(t *testing.T) {
		defs := allOfChainDefinitions(depth, func(i int) string {
			return fmt.Sprintf("#/definitions/D%d", i)
		}, leaf)
		spec := fmt.Sprintf(`{"swagger":"2.0","info":{"title":"t","version":"1"},
		  "produces":["application/json","application/octet-stream"],
		  "paths":{"/x":{"get":{"responses":{
		    "200":{"description":"ok","schema":{"type":"file"}},
		    "202":{"description":"ok","schema":{"$ref":"#/definitions/D%d"}}}}}},
		  "definitions":{%s}}`, depth, defs)
		var doc openapi2.T
		require.NoError(t, doc.UnmarshalJSON([]byte(spec)))

		got := ResponseBinaryFieldsSwagger(doc.Paths["/x"].Get, &doc)
		require.Equal(t, [][]string{{"f"}}, paths(got))
	})
}

// 異なるプロパティから同じ定義を参照すると、位置の数そのものが 2^depth になる。
// 探索量の上限で止まり、上限までに見つかった位置は返すことを確認する。
func TestResponseBinaryFieldsSwagger_SharedPropertyRefs_Bounded(t *testing.T) {
	const depth = 40
	var b strings.Builder
	b.WriteString(`"D0":{"type":"object","properties":{"f":{"type":"string","format":"binary"}}}`)
	for i := 1; i <= depth; i++ {
		fmt.Fprintf(
			&b,
			`,"D%d":{"type":"object","properties":{"a":{"$ref":"#/definitions/D%d"},"b":{"$ref":"#/definitions/D%d"}}}`,
			i,
			i-1,
			i-1,
		)
	}
	spec := fmt.Sprintf(
		`{"swagger":"2.0","info":{"title":"t","version":"1"},"produces":["application/json"],
	  "paths":{"/x":{"get":{"responses":{"200":{"description":"ok","schema":{"properties":{
	    "file":{"type":"file"},"deep":{"$ref":"#/definitions/D%d"}}}}}}}},
	  "definitions":{%s}}`,
		depth,
		b.String(),
	)
	var doc openapi2.T
	require.NoError(t, doc.UnmarshalJSON([]byte(spec)))

	got := ResponseBinaryFieldsSwagger(doc.Paths["/x"].Get, &doc)
	require.NotEmpty(t, got)
	require.Contains(
		t,
		paths(got),
		[]string{"file"},
		"a shallow field must survive the walk budget",
	)
}

// ルートの多くのプロパティが同じ定義を参照し、その定義も多くのプロパティを持つ spec。
// 取り出す数だけを数えると、登録する位置（キューと訪問記録）が掛け算で増える。
func TestResponseBinaryFieldsSwagger_WideSharedRefs_BoundedRegistrations(t *testing.T) {
	const n = 1000
	var root, shared strings.Builder
	for i := range n {
		if i > 0 {
			root.WriteString(",")
			shared.WriteString(",")
		}
		fmt.Fprintf(&root, `"p%d":{"$ref":"#/definitions/B"}`, i)
		fmt.Fprintf(&shared, `"q%d":{"type":"string"}`, i)
	}
	spec := fmt.Sprintf(
		`{"swagger":"2.0","info":{"title":"t","version":"1"},"produces":["application/json"],
	  "paths":{"/x":{"get":{"responses":{"200":{"description":"ok","schema":{"properties":{
	    "file":{"type":"file"},%s}}}}}}},
	  "definitions":{"B":{"type":"object","properties":{%s}}}}`,
		root.String(),
		shared.String(),
	)
	var doc openapi2.T
	require.NoError(t, doc.UnmarshalJSON([]byte(spec)))

	allocs := testing.AllocsPerRun(1, func() {
		got := ResponseBinaryFieldsSwagger(doc.Paths["/x"].Get, &doc)
		require.Equal(t, [][]string{{"file"}}, paths(got))
	})
	// 位置を n*n 個（100 万個）登録すると、割り当ては数百万回になる。
	require.Less(t, allocs, float64(20*maxBinaryWalkVisits))
}

// 空文字のプロパティ名は、ルート（空のパス）とは別の位置として扱う。
func TestResponseBinaryFieldsSwagger_EmptyPropertyName(t *testing.T) {
	const spec = `{"swagger":"2.0","info":{"title":"t","version":"1"},
	  "produces":["application/json","application/octet-stream"],
	  "paths":{"/x":{"get":{"responses":{
	    "200":{"description":"ok","schema":{"$ref":"#/definitions/F"}},
	    "202":{"description":"ok","schema":{"properties":{"":{"$ref":"#/definitions/F"}}}}}}}},
	  "definitions":{"F":{"type":"file"}}}`
	var doc openapi2.T
	require.NoError(t, doc.UnmarshalJSON([]byte(spec)))

	got := ResponseBinaryFieldsSwagger(doc.Paths["/x"].Get, &doc)
	require.Equal(t, [][]string{{""}}, paths(got))
}

// 同じ位置に contentMediaType の違う宣言があるとき、従来の深さ優先の順（ステータスの昇順、
// allOf が直接の宣言より先）で最初の宣言が残ることを確認する。
func TestResponseBinaryFields_MediaTypeConflict_KeepsDepthFirstOrder(t *testing.T) {
	const png = `{"type":"string","format":"binary","contentMediaType":"image/png"}`
	const pdf = `{"type":"string","format":"binary","contentMediaType":"application/pdf"}`
	cases := map[string]string{
		"across 2xx responses": `"200":{"description":"ok","content":{"application/json":{"schema":
		    {"allOf":[{"type":"object","properties":{"f":` + png + `}}]}}}},
		  "202":{"description":"ok","content":{"application/json":{"schema":
		    {"type":"object","properties":{"f":` + pdf + `}}}}}`,
		"allOf and direct property in one response": `"200":{"description":"ok","content":{"application/json":{"schema":
		    {"allOf":[{"type":"object","properties":{"f":` + png + `}}],
		     "type":"object","properties":{"f":` + pdf + `}}}}}`,
	}
	for name, responses := range cases {
		t.Run(name, func(t *testing.T) {
			spec := `{"openapi":"3.1.0","info":{"title":"t","version":"1"},
			  "paths":{"/x":{"get":{"responses":{` + responses + `}}}}}`
			doc, err := openapi3.NewLoader().LoadFromData([]byte(spec))
			require.NoError(t, err)

			got := ResponseBinaryFields(doc.Paths.Find("/x").Get)
			require.Equal(t, []BinaryField{{Path: []string{"f"}, MediaType: "image/png"}}, got)
		})
	}
}
