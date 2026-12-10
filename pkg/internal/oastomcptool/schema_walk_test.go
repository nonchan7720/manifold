package oastomcptool

import (
	"fmt"
	"net/http"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"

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

// countSchemaNodes は入力スキーマ（map の入れ子）に含まれるスキーマ（"type" を持つ map）の数を数える。
func countSchemaNodes(v any) int {
	switch x := v.(type) {
	case map[string]any:
		n := 0
		if _, ok := x["type"]; ok {
			n = 1
		}
		for _, c := range x {
			n += countSchemaNodes(c)
		}
		return n
	case []any:
		n := 0
		for _, c := range x {
			n += countSchemaNodes(c)
		}
		return n
	}
	return 0
}

// ボディの多くのプロパティが同じ定義を参照し、その定義も多くのプロパティを持つ spec。
// 展開上限をプロパティごとに数え直したり、葉のフィールドを数えなかったりすると、入力スキーマと
// ボディの説明が掛け算で大きくなる。
func TestBuildInputSchema_WideSharedRefs_Bounded(t *testing.T) {
	const n = 1000
	var root, shared strings.Builder
	for i := range n {
		if i > 0 {
			root.WriteString(",")
			shared.WriteString(",")
		}
		fmt.Fprintf(&root, `"p%d":{"$ref":"#/components/schemas/B"}`, i)
		fmt.Fprintf(&shared, `"q%d":{"type":"string"}`, i)
	}
	spec := fmt.Sprintf(`{"openapi":"3.0.0","info":{"title":"t","version":"1"},"paths":{
	  "/x":{"post":{"requestBody":{"content":{"application/json":{"schema":{"$ref":"#/components/schemas/R"}}}},
	  "responses":{"200":{"description":"ok"}}}}
	},"components":{"schemas":{
	  "R":{"type":"object","properties":{%s}},
	  "B":{"type":"object","properties":{%s}}}}}`, root.String(), shared.String())
	doc, err := openapi3.NewLoader().LoadFromData([]byte(spec))
	require.NoError(t, err)

	schema := BuildInputSchema(doc.Paths.Find("/x").Post)
	body := schema["properties"].(map[string]any)["body"].(map[string]any)
	// 展開した数（上限）に、上限に達したあとの浅い表現（プロパティごとに 1 つ）を足した程度に収まる。
	require.Less(t, countSchemaNodes(body["properties"]), maxSchemaWalkNodes+2*n)
	require.Less(t, strings.Count(body["description"].(string), "("), 2*maxSchemaWalkNodes)
}

// D1 の allOf が D0 を 2 回参照し…という spec で、required が段ごとに倍にならないことを確認する。
func TestMergeAllOf_SharedBranches_DedupesRequired(t *testing.T) {
	schema := &openapi3.Schema{
		Type: &openapi3.Types{"object"},
		Properties: openapi3.Schemas{
			"s": {Value: &openapi3.Schema{Type: &openapi3.Types{"string"}}},
		},
		Required: []string{"s"},
	}
	for range 40 {
		ref := &openapi3.SchemaRef{Value: schema}
		schema = &openapi3.Schema{AllOf: openapi3.SchemaRefs{ref, ref}}
	}

	var merged *openapi3.Schema
	finishesWithin(t, 10*time.Second, func() { merged = mergeAllOf(schema) })
	require.Equal(t, []string{"s"}, merged.Required)
}

// 展開数の上限に達しても、葉のフィールドは型・enum・ファイル入力であることを保つ
// （上限は再帰の展開だけを止める）。
func TestBuildFormPropertySchema_LeafAtWalkBudget_KeepsLeafSchema(t *testing.T) {
	exhausted := func() *schemaWalk[*openapi3.Schema] {
		walk := newSchemaWalk[*openapi3.Schema]()
		walk.budget = 0
		return walk
	}
	stringType := &openapi3.Types{"string"}

	t.Run("string with enum", func(t *testing.T) {
		got := buildFormPropertySchemaVisited(
			&openapi3.Schema{Type: stringType, Enum: []any{"x", "y"}},
			exhausted(),
		)
		require.Equal(t, "string", got["type"])
		require.Equal(t, []any{"x", "y"}, got["enum"])
	})

	t.Run("type from allOf", func(t *testing.T) {
		got := buildFormPropertySchemaVisited(
			&openapi3.Schema{
				AllOf: openapi3.SchemaRefs{{Value: &openapi3.Schema{Type: stringType}}},
			},
			exhausted(),
		)
		require.Equal(t, "string", got["type"])
	})

	t.Run("binary", func(t *testing.T) {
		binary := &openapi3.Schema{Type: stringType, Format: "binary"}
		got := buildFormPropertySchemaVisited(binary, exhausted())
		want := buildFormPropertySchemaVisited(binary, newSchemaWalk[*openapi3.Schema]())
		require.Equal(t, want, got)
		require.True(
			t,
			newFormParameterVisited(
				binary,
				&formParamWalk{schemaWalk: exhausted(), done: map[*openapi3.Schema]formParameter{}},
			).isFile,
			"the runtime file detection must agree with the published schema",
		)
	})

	t.Run("cycle stays a shallow object", func(t *testing.T) {
		node := &openapi3.Schema{Type: &openapi3.Types{"object"}}
		node.Properties = openapi3.Schemas{"next": {Value: node}}
		got := buildFormPropertySchemaVisited(node, newSchemaWalk[*openapi3.Schema]())
		next := got["properties"].(map[string]any)["next"].(map[string]any)
		require.Equal(t, "object", next["type"])
		require.NotContains(t, next, "properties")
	})
}

// 前のプロパティが展開数の上限を使い切っても、後ろの必須の string は string のまま宣言される。
func TestBuildInputSchema_LeafAfterWalkBudget_KeepsType(t *testing.T) {
	for _, ct := range []string{"application/json", "multipart/form-data"} {
		t.Run(ct, func(t *testing.T) {
			spec := fmt.Sprintf(`{"openapi":"3.0.0","info":{"title":"t","version":"1"},"paths":{
			  "/x":{"post":{"requestBody":{"content":{%q:{"schema":{"type":"object","required":["z"],
			    "properties":{"a":{"$ref":"#/components/schemas/D20"},"z":{"type":"string"}}}}}},
			  "responses":{"200":{"description":"ok"}}}}
			},"components":{"schemas":{%s}}}`,
				ct, sharedRefDefinitions("properties", "#/components/schemas/D", 20))
			doc, err := openapi3.NewLoader().LoadFromData([]byte(spec))
			require.NoError(t, err)

			schema := BuildInputSchema(doc.Paths.Find("/x").Post)
			z := findProperty(t, schema, "z")
			require.Equal(t, "string", z["type"])
		})
	}
}

// findProperty は入力スキーマ（map の入れ子）から、名前が name のプロパティを探す。
func findProperty(t *testing.T, v any, name string) map[string]any {
	t.Helper()
	var found map[string]any
	var walk func(v any)
	walk = func(v any) {
		m, ok := v.(map[string]any)
		if !ok || found != nil {
			return
		}
		if props, ok := m["properties"].(map[string]any); ok {
			if p, ok := props[name].(map[string]any); ok {
				found = p
				return
			}
		}
		for _, c := range m {
			walk(c)
		}
	}
	walk(v)
	require.NotNil(t, found, "property %q not found", name)
	return found
}

// 共有 allOf を経路ごとに組み立て直すと、実行時の木だけが先に展開数の上限に達し、公開スキーマに
// あるフィールドが実行時の木に無くなる。公開スキーマでファイル入力のフィールドは、実行時も
// ファイルとして扱われることを確認する。
func TestNewFormParameter_SharedAllOf_MatchesPublishedSchema(t *testing.T) {
	const depth = 40
	spec := fmt.Sprintf(`{"openapi":"3.0.0","info":{"title":"t","version":"1"},"paths":{
	  "/x":{"post":{"requestBody":{"content":{"multipart/form-data":{"schema":{
	    "allOf":[{"$ref":"#/components/schemas/D%d"}],
	    "properties":{"z":{"type":"object","properties":{"f":{"type":"string","format":"binary"}}}}}}}},
	  "responses":{"200":{"description":"ok"}}}}
	},"components":{"schemas":{%s}}}`,
		depth, sharedRefDefinitions("allOf", "#/components/schemas/D", depth))
	doc, err := openapi3.NewLoader().LoadFromData([]byte(spec))
	require.NoError(t, err)
	op := doc.Paths.Find("/x").Post

	// D<i> も直下に binary の f を持つので、z を取ってからその f を見る。
	publishedZ := findProperty(t, BuildInputSchema(op), "z")
	publishedF, ok := publishedZ["properties"].(map[string]any)["f"].(map[string]any)
	require.True(t, ok, "the published schema must contain z.f")
	require.Equal(
		t,
		true,
		publishedF["_meta"].(map[string]any)["manifold"].(map[string]any)["file"],
		"the published schema declares z.f as a file",
	)

	var fp formParameter
	finishesWithin(t, 10*time.Second, func() {
		fp = newFormParameter(op.RequestBody.Value.Content["multipart/form-data"].Schema.Value)
	})
	z, ok := fp.parameters["z"]
	require.True(t, ok, "the runtime tree must contain z")
	require.True(t, z.parameters["f"].isFile, "the runtime tree must treat z.f as a file")
}

// 展開数の上限に達したときの浅い表現でも、入れ子の allOf の型をたどる。型の手がかりが無い
// oneOf には、型の制約を付けない。
func TestBuildFormPropertySchema_AtWalkBudget_NestedAllOfType(t *testing.T) {
	exhausted := func() *schemaWalk[*openapi3.Schema] {
		walk := newSchemaWalk[*openapi3.Schema]()
		walk.budget = 0
		return walk
	}
	nested := &openapi3.Schema{AllOf: openapi3.SchemaRefs{{Value: &openapi3.Schema{
		AllOf: openapi3.SchemaRefs{{Value: &openapi3.Schema{Type: &openapi3.Types{"string"}}}},
	}}}}
	require.Equal(t, "string", buildFormPropertySchemaVisited(nested, exhausted())["type"])

	oneOf := &openapi3.Schema{OneOf: openapi3.SchemaRefs{
		{Value: &openapi3.Schema{Type: &openapi3.Types{"string"}}},
		{Value: &openapi3.Schema{Type: &openapi3.Types{"integer"}}},
	}}
	require.NotContains(t, buildFormPropertySchemaVisited(oneOf, exhausted()), "type")
}

// 相互再帰するスキーマで、循環で打ち切った途中の結果を別の位置で使い回すと、公開スキーマには
// あるファイル入力が実行時の木で欠ける。経路に依存する結果は使い回さないことを確認する。
func TestNewFormParameter_MutualRecursion_KeepsPublishedFiles(t *testing.T) {
	spec := `{"openapi":"3.0.0","info":{"title":"t","version":"1"},"paths":{
	  "/x":{"post":{"requestBody":{"content":{"multipart/form-data":{"schema":{"type":"object",
	    "properties":{"x":{"$ref":"#/components/schemas/A"},"y":{"$ref":"#/components/schemas/B"}}}}}},
	  "responses":{"200":{"description":"ok"}}}}
	},"components":{"schemas":{
	  "A":{"type":"object","properties":{"b":{"$ref":"#/components/schemas/B"},"g":{"type":"string","format":"binary"}}},
	  "B":{"type":"object","properties":{"a":{"$ref":"#/components/schemas/A"}}}}}}`
	doc, err := openapi3.NewLoader().LoadFromData([]byte(spec))
	require.NoError(t, err)
	op := doc.Paths.Find("/x").Post

	y := findProperty(t, BuildInputSchema(op), "y")
	g := y["properties"].(map[string]any)["a"].(map[string]any)["properties"].(map[string]any)["g"].(map[string]any)
	require.Equal(t, true, g["_meta"].(map[string]any)["manifold"].(map[string]any)["file"],
		"the published schema declares y.a.g as a file")

	fp := newFormParameter(op.RequestBody.Value.Content["multipart/form-data"].Schema.Value)
	require.True(t, fp.parameters["y"].parameters["a"].parameters["g"].isFile,
		"the runtime tree must treat y.a.g as a file")
}

// 自己参照を含む定義を共有しても、自己参照は部分木の中で閉じるので結果を使い回せる
// （作業が指数的に増えない）ことを確認する。
func TestNewFormParameter_SharedSelfReference_DoesNotExplode(t *testing.T) {
	d0 := &openapi3.Schema{Type: &openapi3.Types{"object"}}
	d0.Properties = openapi3.Schemas{
		"self": {Value: d0},
		"f":    {Value: &openapi3.Schema{Type: &openapi3.Types{"string"}, Format: "binary"}},
	}
	schema := d0
	for range 40 {
		ref := &openapi3.SchemaRef{Value: schema}
		schema = &openapi3.Schema{AllOf: openapi3.SchemaRefs{ref, ref}}
	}

	walk := newFormParamWalk()
	var fp formParameter
	finishesWithin(t, 10*time.Second, func() { fp = newFormParameterVisited(schema, walk) })
	require.True(t, fp.parameters["f"].isFile)
	require.Greater(t, walk.budget, maxSchemaWalkNodes-100, "each schema is built once")
}

// allOfChain は、D<i> の allOf が D<i-1> を参照し、各段が固有の文字列プロパティ p<i> を持つ連鎖を
// 作り、最上段を返す。
func allOfChain(depth int) *openapi3.Schema {
	str := &openapi3.Schema{Type: &openapi3.Types{"string"}}
	schema := &openapi3.Schema{Properties: openapi3.Schemas{"p0": {Value: str}}}
	for i := 1; i < depth; i++ {
		schema = &openapi3.Schema{
			AllOf:      openapi3.SchemaRefs{{Value: schema}},
			Properties: openapi3.Schemas{fmt.Sprintf("p%d", i): {Value: str}},
		}
	}
	return schema
}

// chain は、D<i> の kind（"allOf" か "oneOf"）が D<i-1> を参照し、各段が固有の文字列プロパティ
// p<i> を持つ連鎖を作り、最上段を返す。
func chain(kind string, depth int) *openapi3.Schema {
	if kind == "allOf" {
		return allOfChain(depth)
	}
	str := &openapi3.Schema{Type: &openapi3.Types{"string"}}
	schema := &openapi3.Schema{Properties: openapi3.Schemas{"p0": {Value: str}}}
	for i := 1; i < depth; i++ {
		schema = &openapi3.Schema{
			OneOf:      openapi3.SchemaRefs{{Value: schema}},
			Properties: openapi3.Schemas{fmt.Sprintf("p%d", i): {Value: str}},
		}
	}
	return schema
}

// 長い連鎖でも、使い回すために保持する結果の要素数が段数の二乗にならず、最上段の結果は
// すべてのプロパティを持つ（公開スキーマが公開するフォーム項目が実行時の木から欠けない）。
func TestNewFormParameter_LongChain_BoundsRetainedEntriesAndKeepsProperties(t *testing.T) {
	const depth = 3000 // 展開数の上限の内側（スキーマ 3000 個と葉 1 個）
	for _, kind := range []string{"allOf", "oneOf"} {
		t.Run(kind, func(t *testing.T) {
			walk := newFormParamWalk()
			var fp formParameter
			finishesWithin(
				t,
				10*time.Second,
				func() { fp = newFormParameterVisited(chain(kind, depth), walk) },
			)

			retained := 0
			for _, done := range walk.done {
				retained += len(done.parameters)
			}
			require.LessOrEqual(t, retained, maxFormParamCachedEntries)
			require.Len(t, fp.parameters, depth)
		})
	}
}

// 共有ブランチの定義の上書きは、ブランチを組み立てて重ねていたときと同じ結果になり、公開
// スキーマと実行時の木でファイル入力の判定がそろう。
//
//	root   = {x: binary, allOf: [shared, B]}
//	shared = {x: binary}
//	B      = {x: string, allOf: [shared]}
func TestAllOf_SharedBranchOverride_KeepsFileField(t *testing.T) {
	binary := func() *openapi3.SchemaRef {
		return &openapi3.SchemaRef{
			Value: &openapi3.Schema{Type: &openapi3.Types{"string"}, Format: "binary"},
		}
	}
	shared := &openapi3.Schema{Properties: openapi3.Schemas{"x": binary()}}
	b := &openapi3.Schema{
		AllOf: openapi3.SchemaRefs{{Value: shared}},
		Properties: openapi3.Schemas{
			"x": {Value: &openapi3.Schema{Type: &openapi3.Types{"string"}}},
		},
	}
	root := &openapi3.Schema{
		Type:       &openapi3.Types{"object"},
		AllOf:      openapi3.SchemaRefs{{Value: shared}, {Value: b}},
		Properties: openapi3.Schemas{"x": binary()},
	}

	require.Equal(t, "binary", mergeAllOf(root).Properties["x"].Value.Format,
		"the merged x comes from shared, which appears last")

	published := buildFormPropertySchema(root)["properties"].(map[string]any)["x"].(map[string]any)
	require.Equal(t, true, published["_meta"].(map[string]any)["manifold"].(map[string]any)["file"],
		"the published schema declares x as a file")
	require.True(
		t,
		newFormParameter(root).parameters["x"].isFile,
		"the runtime tree treats x as a file",
	)
}

// allOf の長い連鎖でも、mergeAllOf が段ごとのマージ結果を作らず、すべてのプロパティを併合する
// ことを確認する。
func TestMergeAllOf_LongChain_LinearMemory(t *testing.T) {
	const depth = 3000
	schema := allOfChain(depth)

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	merged := mergeAllOf(schema)
	runtime.ReadMemStats(&after)

	require.Len(t, merged.Properties, depth)
	// 段ごとのマージ結果を保持すると、要素数は約 depth*(depth+1)/2（450 万）になり、数百 MB を
	// 確保する。
	require.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(16<<20))
}

// 共有ブランチの併合: ブランチの定義が自身の定義を上書きし、型は自身に無ければ最初に値を持つ
// ブランチのものを使う（先行順）。
func TestMergeAllOf_Precedence(t *testing.T) {
	str := &openapi3.Types{"string"}
	integer := &openapi3.Types{"integer"}
	own := &openapi3.Schema{Type: str, Description: "own"}
	fromA := &openapi3.Schema{Type: integer, Description: "a"}
	fromB := &openapi3.Schema{Type: integer, Description: "b"}
	shared := &openapi3.Schema{Properties: openapi3.Schemas{"x": {Value: fromB}}, Format: "shared"}
	a := &openapi3.Schema{
		AllOf:      openapi3.SchemaRefs{{Value: shared}},
		Properties: openapi3.Schemas{"x": {Value: fromA}},
		Format:     "a",
	}
	root := &openapi3.Schema{
		AllOf:      openapi3.SchemaRefs{{Value: a}, {Value: shared}},
		Properties: openapi3.Schemas{"x": {Value: own}},
	}

	merged := mergeAllOf(root)
	// 先行順: root, a, shared（a の下）。2 つ目の shared は訪問済み。
	require.Same(t, fromB, merged.Properties["x"].Value)
	require.Equal(t, "a", merged.Format)
	require.Nil(t, merged.AllOf)
}

// retainedEntries は、done からたどれる formParameters の map の要素数を、同じ map を 1 度だけ
// 数えて返す（親が参照する子の map も含む）。
func retainedEntries(done map[*openapi3.Schema]formParameter) int {
	seen := map[unsafe.Pointer]bool{}
	total := 0
	var stack []formParameters
	push := func(m formParameters) {
		if m == nil {
			return
		}
		ptr := reflect.ValueOf(m).UnsafePointer()
		if !seen[ptr] {
			seen[ptr] = true
			stack = append(stack, m)
		}
	}
	for _, fp := range done {
		push(fp.parameters)
		for _, b := range fp.discriminatorBranches {
			push(b)
		}
	}
	for len(stack) > 0 {
		m := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		total += len(m)
		for _, child := range m {
			push(child.parameters)
			for _, b := range child.discriminatorBranches {
				push(b)
			}
		}
	}
	return total
}

// 保持する要素数の上限には、親が参照する子の map も含める。上限を埋めたあとで、使い回せない
// 大きな共有スキーマ C を多くの親が参照しても、親ごとに組み立て直した C の map を done 経由で
// 保持し続けない。
func TestNewFormParameter_CacheBound_CountsChildMaps(t *testing.T) {
	str := &openapi3.Schema{Type: &openapi3.Types{"string"}}
	shared := &openapi3.Schema{Properties: openapi3.Schemas{}}
	for i := range 2000 {
		shared.Properties[fmt.Sprintf("c%04d", i)] = &openapi3.SchemaRef{Value: str}
	}
	root := &openapi3.Schema{Properties: openapi3.Schemas{
		// 名前順で最初にたどり、保持する要素数の上限をほぼ埋める。
		"a": {Value: chain("oneOf", 630)},
	}}
	for i := range 1000 {
		parent := &openapi3.Schema{Properties: openapi3.Schemas{"c": {Value: shared}}}
		root.Properties[fmt.Sprintf("p%04d", i)] = &openapi3.SchemaRef{Value: parent}
	}

	walk := newFormParamWalk()
	var fp formParameter
	finishesWithin(t, 20*time.Second, func() { fp = newFormParameterVisited(root, walk) })

	require.LessOrEqual(t, retainedEntries(walk.done), maxFormParamCachedEntries)
	require.Len(
		t,
		fp.parameters["p0999"].parameters["c"].parameters,
		2000,
		"results are not truncated",
	)
}

// 実行時の allOf の展開は、処理中の祖先へ戻る allOf をたどらない（ブランチを組み立てていたとき
// と同じ）。祖先の通常の定義が、公開スキーマでファイル入力として宣言するフィールドを上書きしない。
//
//	A = {allOf: [C], y: string, z: B}
//	B = {allOf: [C, A]}
//	C = {y: binary}
func TestNewFormParameter_AllOfBackToAncestor_KeepsFileField(t *testing.T) {
	c := &openapi3.Schema{Properties: openapi3.Schemas{
		"y": {Value: &openapi3.Schema{Type: &openapi3.Types{"string"}, Format: "binary"}},
	}}
	b := &openapi3.Schema{}
	a := &openapi3.Schema{
		Type:  &openapi3.Types{"object"},
		AllOf: openapi3.SchemaRefs{{Value: c}},
		Properties: openapi3.Schemas{
			"y": {Value: &openapi3.Schema{Type: &openapi3.Types{"string"}}},
			"z": {Value: b},
		},
	}
	b.AllOf = openapi3.SchemaRefs{{Value: c}, {Value: a}}

	publishedZ := buildFormPropertySchema(a)["properties"].(map[string]any)["z"].(map[string]any)
	publishedY := publishedZ["properties"].(map[string]any)["y"].(map[string]any)
	require.Equal(
		t,
		true,
		publishedY["_meta"].(map[string]any)["manifold"].(map[string]any)["file"],
		"the published schema declares z.y as a file",
	)

	require.True(t, newFormParameter(a).parameters["z"].parameters["y"].isFile,
		"the runtime tree treats z.y as a file")
}
