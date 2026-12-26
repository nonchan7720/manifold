package oastomcptool

import (
	"fmt"
	"net/http"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi2"
	"github.com/getkin/kin-openapi/openapi3"
	"github.com/stretchr/testify/require"
)

// sharedRefDefinitions は、D<i> が D<i-1> を 2 回参照する定義を作る。kind が "allOf" なら
// allOf のブランチとして、"properties" なら 2 つのプロパティ（a, b）として参照する。
// 経路ごとに展開し直すと、作業が 2^depth に増える。
func sharedRefDefinitions(kind, refPrefix string, depth int) string {
	var b strings.Builder
	b.WriteString(`"D0":{"type":"object","properties":{` +
		`"f":{"type":"string","format":"binary"},"s":{"type":"string"}}}`)
	for i := 1; i <= depth; i++ {
		ref := fmt.Sprintf("%s%d", refPrefix, i-1)
		if kind == "allOf" {
			fmt.Fprintf(&b, `,"D%d":{"allOf":[{"$ref":%q},{"$ref":%q}]}`, i, ref, ref)
		} else {
			fmt.Fprintf(&b,
				`,"D%d":{"type":"object","properties":{"a":{"$ref":%q},"b":{"$ref":%q}}}`,
				i, ref, ref)
		}
	}
	return b.String()
}

// finishesWithin は f が d 以内に終わることを確かめる。
func finishesWithin(t *testing.T, d time.Duration, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatalf("did not finish within %s", d)
	}
}

func TestInputSchema_SharedRefs_DoNotExplode(t *testing.T) {
	const depth = 40
	for _, kind := range []string{"allOf", "properties"} {
		for _, ct := range []string{"application/json", "multipart/form-data"} {
			t.Run(kind+"/"+ct+"/openapi3", func(t *testing.T) {
				spec := fmt.Sprintf(`{"openapi":"3.0.0","info":{"title":"t","version":"1"},"paths":{
				  "/x":{"post":{"requestBody":{"content":{%q:{"schema":{"$ref":"#/components/schemas/D%d"}}}},
				  "responses":{"200":{"description":"ok"}}}}
				},"components":{"schemas":{%s}}}`,
					ct, depth, sharedRefDefinitions(kind, "#/components/schemas/D", depth))
				doc, err := openapi3.NewLoader().LoadFromData([]byte(spec))
				require.NoError(t, err)
				op := doc.Paths.Find("/x").Post

				var schema map[string]any
				finishesWithin(t, 10*time.Second, func() {
					schema = BuildInputSchema(op)
					CreateToolFunction(http.DefaultClient, "/x", "post", op, "http://x", nil, false)
				})
				assertSharedRefInputSchema(t, kind, ct, schema)
			})

			t.Run(kind+"/"+ct+"/swagger", func(t *testing.T) {
				param := fmt.Sprintf(
					`{"in":"body","name":"body","schema":{"$ref":"#/definitions/D%d"}}`,
					depth,
				)
				consumes := ""
				if ct != "application/json" {
					consumes = `"consumes":[` + fmt.Sprintf("%q", ct) + `],`
				}
				spec := fmt.Sprintf(`{"swagger":"2.0","info":{"title":"t","version":"1"},%s
				  "paths":{"/x":{"post":{"parameters":[%s],"responses":{"200":{"description":"ok"}}}}},
				  "definitions":{%s}}`,
					consumes, param, sharedRefDefinitions(kind, "#/definitions/D", depth))
				var doc openapi2.T
				require.NoError(t, doc.UnmarshalJSON([]byte(spec)))
				op := doc.Paths["/x"].Post

				var schema map[string]any
				finishesWithin(t, 10*time.Second, func() {
					schema = BuildInputSchemaSwagger(op, nil, &doc)
					CreateToolFunctionSwagger(
						http.DefaultClient,
						"/x",
						"post",
						op,
						nil,
						&doc,
						"http://x",
						nil,
						false,
					)
				})
				assertSharedRefInputSchema(t, kind, "application/json", schema)
			})
		}
	}
}

// assertSharedRefInputSchema は、展開を打ち切っても入力スキーマの形が保たれていることを確かめる。
// allOf は 1 度ずつマージされるので、D0 のプロパティ（f, s）がそのまま現れる。
func assertSharedRefInputSchema(t *testing.T, kind, ct string, schema map[string]any) {
	t.Helper()
	props := schema["properties"].(map[string]any)
	if ct == "application/json" {
		props = props["body"].(map[string]any)["properties"].(map[string]any)
	}
	if kind == "allOf" {
		require.Contains(t, props, "f")
		require.Contains(t, props, "s")
		return
	}
	require.Contains(t, props, "a")
	require.Contains(t, props, "b")
}

// 上限に達したあとのスキーマは、循環参照のときと同じ浅い object になる。
func TestBuildFormPropertySchema_StopsAtWalkBudget(t *testing.T) {
	leaf := &openapi3.Schema{Type: &openapi3.Types{"string"}}
	schema := leaf
	for range 20 {
		ref := &openapi3.SchemaRef{Value: schema}
		schema = &openapi3.Schema{
			Type:       &openapi3.Types{"object"},
			Properties: openapi3.Schemas{"a": ref, "b": ref},
		}
	}

	walk := newSchemaWalk[*openapi3.Schema]()
	walk.budget = 3
	got := buildFormPropertySchemaVisited(schema, walk)

	a := got["properties"].(map[string]any)["a"].(map[string]any)
	require.Contains(t, a, "properties", "the first property is expanded within the budget")
	b := got["properties"].(map[string]any)["b"].(map[string]any)
	require.Equal(t, "object", b["type"])
	require.NotContains(t, b, "properties", "a property past the budget is not expanded")
	require.Zero(t, walk.budget)
}

// 同じブランチを allOf で何度も取り込んでも、required は重複しない（重複を残すと深さごとに倍になる）。
func TestMergeAllOf_SharedBranches_DedupesRequired(t *testing.T) {
	schema := &openapi3.Schema{
		Type: &openapi3.Types{"object"},
		Properties: openapi3.Schemas{
			"s": {Value: &openapi3.Schema{Type: &openapi3.Types{"string"}}},
		},
		Required: []string{"s"},
	}
	for range 20 {
		ref := &openapi3.SchemaRef{Value: schema}
		schema = &openapi3.Schema{AllOf: openapi3.SchemaRefs{ref, ref}}
	}

	require.Equal(t, []string{"s"}, mergeAllOf(schema).Required)
}

// 上限で打ち切った葉は、object に化けずに自身の型・enum・ファイル入力を保つ。実行時の
// フォームパラメータも、ファイル入力であることを保つ。
func TestBuildFormPropertySchema_LeafAtWalkBudget_KeepsLeafSchema(t *testing.T) {
	str := &openapi3.Types{"string"}
	enumLeaf := &openapi3.Schema{Type: str, Enum: []any{"x", "y"}}
	fileLeaf := &openapi3.Schema{Type: str, Format: "binary"}
	wrappedFileLeaf := &openapi3.Schema{AllOf: openapi3.SchemaRefs{{Value: fileLeaf}}}
	schema := &openapi3.Schema{
		Type: &openapi3.Types{"object"},
		Properties: openapi3.Schemas{
			"a": {Value: &openapi3.Schema{
				Type:       &openapi3.Types{"object"},
				Properties: openapi3.Schemas{"x": {Value: &openapi3.Schema{Type: str}}},
			}},
			"b": {Value: enumLeaf},
			"c": {Value: fileLeaf},
			"d": {Value: wrappedFileLeaf},
		},
	}

	// root, a, a.x で上限に達し、b・c・d は浅い表現になる。
	walk := newSchemaWalk[*openapi3.Schema]()
	walk.budget = 3
	got := buildFormPropertySchemaVisited(schema, walk)
	require.Zero(t, walk.budget)
	props := got["properties"].(map[string]any)
	require.Equal(t, buildFormPropertySchema(enumLeaf), props["b"])
	require.Equal(t, buildFormPropertySchema(fileLeaf), props["c"])
	require.Equal(t, buildFormPropertySchema(wrappedFileLeaf), props["d"],
		"an allOf-wrapped file leaf stays a file input at the budget")

	formWalk := newSchemaWalk[*openapi3.Schema]()
	formWalk.budget = 3
	fp := newFormParameterVisited(schema, formWalk)
	require.Zero(t, formWalk.budget)
	require.True(t, fp.parameters["c"].isFile)
	require.True(t, fp.parameters["d"].isFile)
}

// 多くのプロパティを持つ同じ定義を、多くのプロパティから参照する spec（1000 × 1000）でも、
// フィールドの要約は上限に収まる。
func TestDescribeSchemaFields_WideSharedRefs_Bounded(t *testing.T) {
	const width = 1000
	str := &openapi3.Types{"string"}
	shared := &openapi3.Schema{Type: &openapi3.Types{"object"}, Properties: openapi3.Schemas{}}
	for i := range width {
		shared.Properties[fmt.Sprintf("f%d", i)] = &openapi3.SchemaRef{
			Value: &openapi3.Schema{Type: str},
		}
	}
	root := &openapi3.Schema{Type: &openapi3.Types{"object"}, Properties: openapi3.Schemas{}}
	ref := &openapi3.SchemaRef{Value: shared}
	for i := range width {
		root.Properties[fmt.Sprintf("p%d", i)] = ref
	}

	got := describe_schema_fields_openapi(root)
	require.LessOrEqual(t, strings.Count(got, "(string)"), maxSchemaWalkNodes)
	require.Contains(
		t,
		got,
		"p0 (object) -> {f0 (string)",
		"fields within the budget are described",
	)
}

// 長い allOf の連鎖でも、途中のマージ結果を抱えず、メモリが段数の二乗にならない。
func TestMergeAllOf_LongChain_LinearMemory(t *testing.T) {
	const n = 3000
	var schema *openapi3.Schema
	for i := range n {
		s := &openapi3.Schema{
			Properties: openapi3.Schemas{fmt.Sprintf("p%d", i): {Value: &openapi3.Schema{}}},
		}
		if schema != nil {
			s.AllOf = openapi3.SchemaRefs{{Value: schema}}
		}
		schema = s
	}

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	got := mergeAllOf(schema)
	runtime.ReadMemStats(&after)

	require.Len(t, got.Properties, n)
	// 段ごとにマージ結果を作ると約 380 MB を確保する。1 つの map に取り込めば 1 MB 程度。
	require.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(64<<20))
}

// 同じ定義が allOf に何度も現れるときは、最初に現れた位置で取り込む。共有のない allOf では、
// 後のブランチの定義が先のものと自身の定義を上書きする（これまでと同じ）。
func TestMergeAllOf_Precedence(t *testing.T) {
	prop := func(desc string) *openapi3.SchemaRef {
		return &openapi3.SchemaRef{Value: &openapi3.Schema{Description: desc}}
	}
	shared := &openapi3.Schema{Properties: openapi3.Schemas{"x": prop("shared")}}
	other := &openapi3.Schema{Properties: openapi3.Schemas{"x": prop("other"), "y": prop("other")}}
	root := &openapi3.Schema{
		Properties: openapi3.Schemas{"y": prop("root")},
		AllOf: openapi3.SchemaRefs{
			{Value: shared},
			{Value: &openapi3.Schema{AllOf: openapi3.SchemaRefs{{Value: other}, {Value: shared}}}},
		},
	}

	got := mergeAllOf(root)
	require.Equal(t, "other", got.Properties["x"].Value.Description,
		"a schema seen again later is not merged a second time")
	require.Equal(t, "other", got.Properties["y"].Value.Description,
		"a branch overrides the schema's own property")
}

// publishedIsFile は、公開する入力スキーマの項目がファイル入力かを返す。
func publishedIsFile(schema map[string]any) bool {
	meta, _ := schema["_meta"].(map[string]any)
	_, ok := meta["manifold"]
	return ok
}

// allOf に同じ定義が何度も現れるとき、実行時のファイル判定は公開する入力スキーマと一致する。
func TestNewFormParameter_SharedAllOf_MatchesPublishedSchema(t *testing.T) {
	str := &openapi3.Types{"string"}
	s := &openapi3.Schema{
		Properties: openapi3.Schemas{"upload": {Value: &openapi3.Schema{Type: str}}},
	}
	o := &openapi3.Schema{
		Properties: openapi3.Schemas{
			"upload": {Value: &openapi3.Schema{Type: str, Format: "binary"}},
		},
	}
	f := &openapi3.Schema{
		Type:  &openapi3.Types{"object"},
		AllOf: openapi3.SchemaRefs{{Value: s}, {Value: o}, {Value: s}},
	}

	published := buildFormPropertySchema(f)["properties"].(map[string]any)["upload"].(map[string]any)
	runtime := newFormParameter(f).parameters["upload"]
	require.True(t, publishedIsFile(published))
	require.Equal(t, publishedIsFile(published), runtime.isFile)
}

// 共有する allOf の展開で実行時の上限を使い切らず、allOf から受け継ぐファイル入力の判定が
// 公開する入力スキーマと一致する。
func TestNewFormParameter_SharedAllOfBeforeFile_KeepsFileField(t *testing.T) {
	d := &openapi3.Schema{}
	for range 13 {
		ref := &openapi3.SchemaRef{Value: d}
		d = &openapi3.Schema{AllOf: openapi3.SchemaRefs{ref, ref}}
	}
	w := &openapi3.Schema{
		AllOf: openapi3.SchemaRefs{
			{Value: &openapi3.Schema{Type: &openapi3.Types{"string"}, Format: "binary"}},
		},
	}
	root := &openapi3.Schema{
		Type: &openapi3.Types{"object"},
		Properties: openapi3.Schemas{
			"f": {Value: &openapi3.Schema{AllOf: openapi3.SchemaRefs{{Value: d}, {Value: w}}}},
		},
	}

	published := buildFormPropertySchema(root)["properties"].(map[string]any)["f"].(map[string]any)
	require.True(t, publishedIsFile(published))
	require.True(t, newFormParameter(root).parameters["f"].isFile)
}

// allOf から受け継いだファイルの配列は、公開する入力スキーマでも実行時でもファイル入力になる。
func TestAllOf_InheritedFileArray_IsFile(t *testing.T) {
	files := &openapi3.Schema{
		Type: &openapi3.Types{"array"},
		Items: &openapi3.SchemaRef{
			Value: &openapi3.Schema{Type: &openapi3.Types{"string"}, Format: "binary"},
		},
	}
	f := &openapi3.Schema{AllOf: openapi3.SchemaRefs{{Value: files}}}

	require.True(t, publishedIsFile(buildFormPropertySchema(f)))
	require.True(t, newFormParameter(f).isFile)
}

// allOf で包まれたファイルを要素に持つ配列は、実行時もファイルの配列になる（公開スキーマでは要素が
// ファイル入力になる）。
func TestNewFormParameter_ArrayOfAllOfWrappedFiles_IsFile(t *testing.T) {
	file := &openapi3.Schema{Type: &openapi3.Types{"string"}, Format: "binary"}
	items := &openapi3.Schema{AllOf: openapi3.SchemaRefs{{Value: file}}}
	array := &openapi3.Schema{
		Type:  &openapi3.Types{"array"},
		Items: &openapi3.SchemaRef{Value: items},
	}

	for name, schema := range map[string]*openapi3.Schema{
		"direct":    array,
		"inherited": {AllOf: openapi3.SchemaRefs{{Value: array}}},
	} {
		t.Run(name, func(t *testing.T) {
			published := buildFormPropertySchema(schema)["items"].(map[string]any)
			require.True(t, publishedIsFile(published))
			require.True(t, newFormParameter(schema).isFile)
		})
	}
}

// ファイルの配列の配列（二次元配列）は、外側の配列をファイルの配列にしない（公開スキーマでも外側は
// ファイル入力ではない）。
func TestNewFormParameter_ArrayOfFileArrays_OuterIsNotFile(t *testing.T) {
	file := &openapi3.Schema{Type: &openapi3.Types{"string"}, Format: "binary"}
	for name, elem := range map[string]*openapi3.Schema{
		"direct":  file,
		"wrapped": {AllOf: openapi3.SchemaRefs{{Value: file}}},
	} {
		t.Run(name, func(t *testing.T) {
			inner := &openapi3.Schema{
				Type:  &openapi3.Types{"array"},
				Items: &openapi3.SchemaRef{Value: elem},
			}
			grid := &openapi3.Schema{
				Type:  &openapi3.Types{"array"},
				Items: &openapi3.SchemaRef{Value: inner},
			}

			require.False(t, publishedIsFile(buildFormPropertySchema(grid)))
			require.False(t, newFormParameter(grid).isFile)
			require.True(t, newFormParameter(inner).isFile)
		})
	}
}

// oneOf / anyOf で単一のファイルになる要素を持つ配列は、実行時もファイルの配列になる（公開スキーマ
// では要素のブランチがファイル入力になる）。要素がファイルの配列になるブランチでは、外側の配列を
// ファイルの配列にしない。
func TestNewFormParameter_ArrayOfOneOfFiles_IsFile(t *testing.T) {
	file := &openapi3.Schema{Type: &openapi3.Types{"string"}, Format: "binary"}
	fileArray := &openapi3.Schema{
		Type:  &openapi3.Types{"array"},
		Items: &openapi3.SchemaRef{Value: file},
	}
	arrayOf := func(elem *openapi3.Schema) *openapi3.Schema {
		return &openapi3.Schema{
			Type:  &openapi3.Types{"array"},
			Items: &openapi3.SchemaRef{Value: elem},
		}
	}

	for name, tc := range map[string]struct {
		schema  *openapi3.Schema
		keyword string
		want    bool
	}{
		"oneOf": {
			schema:  arrayOf(&openapi3.Schema{OneOf: openapi3.SchemaRefs{{Value: file}}}),
			keyword: "oneOf",
			want:    true,
		},
		"anyOf": {
			schema:  arrayOf(&openapi3.Schema{AnyOf: openapi3.SchemaRefs{{Value: file}}}),
			keyword: "anyOf",
			want:    true,
		},
		"inherited oneOf": {
			schema: &openapi3.Schema{AllOf: openapi3.SchemaRefs{{
				Value: arrayOf(&openapi3.Schema{OneOf: openapi3.SchemaRefs{{Value: file}}}),
			}}},
			keyword: "oneOf",
			want:    true,
		},
		"oneOf before anyOf": {
			schema: arrayOf(&openapi3.Schema{
				OneOf: openapi3.SchemaRefs{{Value: &openapi3.Schema{Type: &openapi3.Types{"string"}}}},
				AnyOf: openapi3.SchemaRefs{{Value: file}},
			}),
			keyword: "oneOf",
			want:    false,
		},
		"oneOf file array": {
			schema:  arrayOf(&openapi3.Schema{OneOf: openapi3.SchemaRefs{{Value: fileArray}}}),
			keyword: "oneOf",
			want:    false,
		},
	} {
		t.Run(name, func(t *testing.T) {
			items := buildFormPropertySchema(tc.schema)["items"].(map[string]any)
			branch := items[tc.keyword].([]any)[0].(map[string]any)
			require.Equal(t, tc.want, publishedIsFile(branch) && branch["type"] != "array",
				"the published branch is a single file")
			require.Equal(t, tc.want, newFormParameter(tc.schema).isFile)
		})
	}
}

// 多くの oneOf のブランチが、多くのプロパティを持つ同じ定義を allOf で参照する要素の配列でも、
// ファイル入力の判定と上限で打ち切った浅い表現は、共有する定義のプロパティをブランチごとに
// コピーしない。
func TestFileDetection_SharedAllOfBranches_DoesNotCopyProperties(t *testing.T) {
	const n = 1000
	shared := &openapi3.Schema{Type: &openapi3.Types{"object"}, Properties: openapi3.Schemas{}}
	for i := range n {
		shared.Properties[fmt.Sprintf("p%d", i)] = &openapi3.SchemaRef{
			Value: &openapi3.Schema{Type: &openapi3.Types{"string"}},
		}
	}
	elem := &openapi3.Schema{}
	for range n {
		elem.OneOf = append(elem.OneOf, &openapi3.SchemaRef{
			Value: &openapi3.Schema{AllOf: openapi3.SchemaRefs{{Value: shared}}},
		})
	}
	array := &openapi3.Schema{
		Type:  &openapi3.Types{"array"},
		Items: &openapi3.SchemaRef{Value: elem},
	}

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	fp := newFormParameter(array)
	published := buildFormPropertySchema(array)
	runtime.ReadMemStats(&after)

	require.False(t, fp.isFile)
	require.False(t, publishedIsFile(published))
	// ブランチごとにプロパティを併合すると 1000 × 1000 件をコピーし、数百 MB を確保する。
	require.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(64<<20))
}
