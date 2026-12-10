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
			newFormParameter(binary).isFile(),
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

// 同じ定義を何度も参照する allOf でも、公開スキーマでファイル入力のフィールドは、実行時も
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

	// 子の項目は値に沿って引くので、z と z.f を引くところまでを時間の制限に含める。
	var z, f formParameter
	var hasZ bool
	finishesWithin(t, 10*time.Second, func() {
		fp := newFormParameter(op.RequestBody.Value.Content["multipart/form-data"].Schema.Value)
		z, hasZ = formChildren(fp, nil)["z"]
		f = formChildren(z, nil)["f"]
	})
	require.True(t, hasZ, "the runtime form fields must contain z")
	require.True(t, f.isFile(), "the runtime must treat z.f as a file")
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

// 相互再帰するスキーマでも、公開スキーマが宣言するファイル入力を、実行時にファイルとして送る。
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
	require.True(t, formChild(fp, "y", "a", "g").isFile(),
		"the runtime must treat y.a.g as a file")
}

// 自己参照を含む定義を何度も参照しても、子の項目は値に沿って引くので、作業が指数的に増えない。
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

	finishesWithin(t, 10*time.Second, func() {
		fp := newFormParameter(schema)
		require.True(t, formChild(fp, "f").isFile())
		require.True(t, formChild(fp, "self", "self", "f").isFile())
	})
}

// formChild は、p から keys の順に子の項目をたどる（判別子は使わない）。
func formChild(p formParameter, keys ...string) formParameter {
	for _, key := range keys {
		p = formChildren(p, nil)[key]
	}
	return p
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

// 長い連鎖でも、最上段の子の項目はすべてのプロパティを持つ（公開スキーマが公開するフォーム
// 項目が実行時に欠けない）。
func TestNewFormParameter_LongChain_KeepsProperties(t *testing.T) {
	const depth = 3000
	for _, kind := range []string{"allOf", "oneOf"} {
		t.Run(kind, func(t *testing.T) {
			finishesWithin(t, 10*time.Second, func() {
				require.Len(t, formChildren(newFormParameter(chain(kind, depth)), nil), depth)
			})
		})
	}
}

// 共有ブランチの定義の上書きは、ブランチを組み立てて重ねていたときと同じ結果になり、公開
// スキーマと実行時でファイル入力の判定がそろう。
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
		formChild(newFormParameter(root), "x").isFile(),
		"the runtime treats x as a file",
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

// allOf に長い oneOf の連鎖と長い allOf の連鎖があっても、公開スキーマが宣言するファイル入力は、
// 実行時にファイルとして送る（実行時の子の項目には展開数の上限が無い）。
func TestNewFormParameter_AfterLargeSchemas_KeepsFileField(t *testing.T) {
	str := &openapi3.Schema{Type: &openapi3.Types{"string"}}
	root := &openapi3.Schema{
		Type:  &openapi3.Types{"object"},
		AllOf: openapi3.SchemaRefs{{Value: chain("oneOf", 630)}, {Value: allOfChain(2000)}},
		Properties: openapi3.Schemas{
			"z": {Value: &openapi3.Schema{
				Type: &openapi3.Types{"object"},
				Properties: openapi3.Schemas{
					"f": {Value: &openapi3.Schema{Type: str.Type, Format: "binary"}},
				},
			}},
		},
	}

	publishedZ := buildFormPropertySchema(root)["properties"].(map[string]any)["z"].(map[string]any)
	publishedF := publishedZ["properties"].(map[string]any)["f"].(map[string]any)
	require.Equal(
		t,
		true,
		publishedF["_meta"].(map[string]any)["manifold"].(map[string]any)["file"],
		"the published schema declares z.f as a file",
	)

	finishesWithin(t, 10*time.Second, func() {
		require.True(t, formChild(newFormParameter(root), "z", "f").isFile(),
			"the runtime treats z.f as a file")
	})
}

// 公開スキーマが循環参照で展開を止めた位置でも、実行時は spec の定義どおりに子の項目を引く。
//
//	root = {x: A, y: B}
//	A    = {b: B}
//	B    = {a: A, f: binary}
//
// 公開スキーマは y.a.b で展開を止める（浅い表現）。実行時は、y.a.b.f を spec の定義どおり
// ファイルとして送る。公開スキーマが展開する位置（x.b.f）は、公開スキーマと同じくファイル。
func TestFormChildren_BeyondPublishedCycleCut_FollowsSpec(t *testing.T) {
	a := &openapi3.Schema{Type: &openapi3.Types{"object"}}
	b := &openapi3.Schema{Type: &openapi3.Types{"object"}}
	a.Properties = openapi3.Schemas{"b": {Value: b}}
	b.Properties = openapi3.Schemas{
		"a": {Value: a},
		"f": {Value: &openapi3.Schema{Type: &openapi3.Types{"string"}, Format: "binary"}},
	}
	root := &openapi3.Schema{
		Type:       &openapi3.Types{"object"},
		Properties: openapi3.Schemas{"x": {Value: a}, "y": {Value: b}},
	}

	published := buildFormPropertySchema(root)["properties"].(map[string]any)
	xbf := published["x"].(map[string]any)["properties"].(map[string]any)["b"].(map[string]any)["properties"].(map[string]any)["f"].(map[string]any)
	require.Equal(t, true, xbf["_meta"].(map[string]any)["manifold"].(map[string]any)["file"])
	yab := published["y"].(map[string]any)["properties"].(map[string]any)["a"].(map[string]any)["properties"].(map[string]any)["b"].(map[string]any)
	require.NotContains(t, yab, "properties", "the published schema stops at the cycle")

	fp := newFormParameter(root)
	require.True(t, formChild(fp, "x", "b", "f").isFile())
	require.True(t, formChild(fp, "y", "a", "b", "f").isFile())
}

// 実行時の子の項目は、公開スキーマと同じく mergeAllOf で allOf を併合して引く。allOf が祖先へ
// 戻っても、祖先の通常の定義が、公開スキーマでファイル入力として宣言するフィールドを上書きしない。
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

	require.True(t, formChild(newFormParameter(a), "z", "y").isFile(),
		"the runtime treats z.y as a file")
}

// 展開数の上限に達して oneOf のブランチが浅い表現になると、ブランチを区別する制約が欠ける。
// oneOf のままだと、どの値も合わなくなるので、anyOf に緩める。上限に達しなければ oneOf のまま。
func TestBuildInputSchema_OneOfAtWalkBudget_StaysSatisfiable(t *testing.T) {
	branches := `"oneOf":[
	  {"type":"object","required":["kind"],"properties":{"kind":{"type":"string","enum":["A"]}}},
	  {"type":"object","required":["kind"],"properties":{"kind":{"type":"string","enum":["B"]}}}]`
	build := func(fill int) map[string]any {
		props := make([]string, 0, fill)
		for i := range fill {
			props = append(props, fmt.Sprintf(`"s%05d":{"type":"string"}`, i))
		}
		spec := fmt.Sprintf(`{"openapi":"3.0.0","info":{"title":"t","version":"1"},"paths":{
		  "/x":{"post":{"requestBody":{"content":{"application/json":{"schema":{"type":"object",
		    "required":["z"],"properties":{"a":{"type":"object","properties":{%s}},"z":{%s}}}}}},
		  "responses":{"200":{"description":"ok"}}}}}}`, strings.Join(props, ","), branches)
		doc, err := openapi3.NewLoader().LoadFromData([]byte(spec))
		require.NoError(t, err)
		return findProperty(t, BuildInputSchema(doc.Paths.Find("/x").Post), "z")
	}

	// a とその子で maxSchemaWalkNodes-1 個、z で最後の 1 個を使い切る。
	z := build(maxSchemaWalkNodes - 2)
	require.NotContains(t, z, "oneOf")
	require.Len(t, z["anyOf"], 2)

	// 最後の kind だけを打ち切る。
	z = build(maxSchemaWalkNodes - 5)
	require.NotContains(t, z, "oneOf")
	require.Len(t, z["anyOf"], 2)

	// a・その子・z・2 つのブランチとその kind で、上限ちょうどを使い切る（打ち切りは無い）。
	z = build(maxSchemaWalkNodes - 6)
	require.NotContains(t, z, "anyOf")
	require.Len(t, z["oneOf"], 2)

	z = build(10)
	require.NotContains(t, z, "anyOf")
	require.Len(t, z["oneOf"], 2)
}

// 展開数の上限に達したあと、別々のプロパティが同じ長い allOf の連鎖を参照しても、浅い解析で
// 連鎖をたどる数は、1 回の走査で合わせて上限までにする。同じスキーマの解析は使い回す。
func TestBuildFormPropertySchema_ShallowAfterWalkBudget_Bounded(t *testing.T) {
	shared := allOfChain(maxSchemaWalkNodes)
	walk := newSchemaWalk[*openapi3.Schema]()
	walk.budget = 0

	for range 1000 {
		buildFormPropertySchemaVisited(shared, walk)
	}
	require.Len(t, walk.shallow, 1, "the same schema is analyzed once")

	wrappers := 1000
	finishesWithin(t, 5*time.Second, func() {
		for range wrappers {
			wrapper := &openapi3.Schema{AllOf: openapi3.SchemaRefs{{Value: shared}}}
			got := buildFormPropertySchemaVisited(wrapper, walk)
			require.NotEqual(t, "string", got["type"],
				"a truncated analysis does not guess a type")
		}
	})
	require.GreaterOrEqual(t, walk.shallowBudget, -wrappers,
		"at most one schema per call after the shared limit is used up")
}

// 長い allOf の連鎖（maxSchemaWalkNodes より長い）の奥にだけ binary があっても、公開スキーマが
// ファイル入力と宣言するなら、実行時もファイルとして送る。
func TestNewFormParameter_BinaryDeepInLongAllOf_IsFile(t *testing.T) {
	schema := &openapi3.Schema{Type: &openapi3.Types{"string"}, Format: "binary"}
	for range maxSchemaWalkNodes + 2000 {
		schema = &openapi3.Schema{AllOf: openapi3.SchemaRefs{{Value: schema}}}
	}
	root := &openapi3.Schema{
		Type:       &openapi3.Types{"object"},
		Properties: openapi3.Schemas{"x": {Value: schema}},
	}

	published := buildFormPropertySchema(root)["properties"].(map[string]any)["x"].(map[string]any)
	require.Equal(t, true, published["_meta"].(map[string]any)["manifold"].(map[string]any)["file"],
		"the published schema declares x as a file")
	require.True(t, formChild(newFormParameter(root), "x").isFile(),
		"the runtime treats x as a file")
}

// oneOf のブランチが多く、それぞれが allOf を持つ spec でも、公開スキーマがブランチの中に
// 公開するファイル入力を、実行時に見落とさない。
func TestFormChildren_ManyOneOfBranches_KeepsPublishedFiles(t *testing.T) {
	const branches = 4000
	binary := &openapi3.Schema{Type: &openapi3.Types{"string"}, Format: "binary"}
	root := &openapi3.Schema{}
	for i := range branches {
		base := &openapi3.Schema{Properties: openapi3.Schemas{
			fmt.Sprintf("f%04d", i): {Value: binary},
		}}
		mid := &openapi3.Schema{AllOf: openapi3.SchemaRefs{{Value: base}}}
		branch := &openapi3.Schema{
			Type:  &openapi3.Types{"object"},
			AllOf: openapi3.SchemaRefs{{Value: mid}},
		}
		root.OneOf = append(root.OneOf, &openapi3.SchemaRef{Value: branch})
	}
	// 実行時は後ろのブランチから順にたどるので、最初のブランチの項目が最後になる。
	first := "f0000"

	published := buildFormPropertySchema(root)["oneOf"].([]any)
	firstBranch := published[0].(map[string]any)
	f := firstBranch["properties"].(map[string]any)[first].(map[string]any)
	require.Equal(t, true, f["_meta"].(map[string]any)["manifold"].(map[string]any)["file"],
		"the published schema declares the first branch's field as a file")

	require.True(t, formChild(newFormParameter(root), first).isFile(),
		"the runtime treats the first branch's field as a file")
}

// 展開数の上限に達したあとの浅い表現は、展開したときと同じ型を付ける。型の宣言が無く、
// properties と items の両方を持つスキーマは、展開すると object なので、array にしない。
func TestBuildFormPropertySchema_ShallowAfterWalkBudget_MatchesExpandedType(t *testing.T) {
	str := &openapi3.Schema{Type: &openapi3.Types{"string"}}
	obj := func() *openapi3.Schema {
		return &openapi3.Schema{
			Properties: openapi3.Schemas{"name": {Value: str}},
			Items:      &openapi3.SchemaRef{Value: str},
		}
	}
	itemsOnly := func() *openapi3.Schema {
		return &openapi3.Schema{Items: &openapi3.SchemaRef{Value: str}}
	}
	objBranches := func() *openapi3.Schema {
		return &openapi3.Schema{OneOf: openapi3.SchemaRefs{
			{Value: &openapi3.Schema{Properties: openapi3.Schemas{"a": {Value: str}}}},
			{Value: &openapi3.Schema{Type: &openapi3.Types{"object"}}},
		}}
	}
	mixedBranches := func() *openapi3.Schema {
		return &openapi3.Schema{AnyOf: openapi3.SchemaRefs{
			{Value: &openapi3.Schema{Type: &openapi3.Types{"object"}}},
			{Value: str},
		}}
	}

	for name, tc := range map[string]struct {
		schema func() *openapi3.Schema
		want   any
	}{
		"properties and items":     {obj, "object"},
		"items only":               {itemsOnly, "string"},
		"all branches are objects": {objBranches, "object"},
		"mixed branches":           {mixedBranches, nil},
	} {
		t.Run(name, func(t *testing.T) {
			expanded := buildFormPropertySchema(tc.schema())
			require.Equal(t, tc.want, expanded["type"], "the expanded schema")

			walk := newSchemaWalk[*openapi3.Schema]()
			walk.budget = 0
			shallow := buildFormPropertySchemaVisited(tc.schema(), walk)
			require.Equal(t, tc.want, shallow["type"], "the shallow schema")
		})
	}
}

// 循環参照で打ち切ったスキーマが、すべて object の oneOf だけを持つなら、浅い表現も object に
// する。型が無いと、打ち切った位置の値がどのブランチにも合い、ブランチを区別できない
// （{"child":"ok"} が両方のブランチに合って oneOf が成り立たない）。
func TestBuildFormPropertySchema_CycleCutOneOf_KeepsObjectType(t *testing.T) {
	spec := `{"openapi":"3.0.0","info":{"title":"t","version":"1"},"paths":{
	  "/x":{"post":{"requestBody":{"content":{"application/json":{"schema":{"type":"object",
	    "required":["z"],"properties":{"z":{"$ref":"#/components/schemas/S"}}}}}},
	  "responses":{"200":{"description":"ok"}}}}},
	  "components":{"schemas":{"S":{"oneOf":[
	    {"required":["child"],"properties":{"child":{"$ref":"#/components/schemas/S"}}},
	    {"required":["child"],"properties":{"child":{"type":"string"}}}]}}}}`
	doc, err := openapi3.NewLoader().LoadFromData([]byte(spec))
	require.NoError(t, err)

	z := findProperty(t, BuildInputSchema(doc.Paths.Find("/x").Post), "z")
	branches := z["oneOf"].([]any)
	require.Len(t, branches, 2)
	child := func(i int) map[string]any {
		return branches[i].(map[string]any)["properties"].(map[string]any)["child"].(map[string]any)
	}
	require.Equal(t, "object", child(0)["type"], "the cycle-cut child stays an object")
	require.Equal(t, "string", child(1)["type"])
}

// 浅い解析は、訪問済みのスキーマへの allOf の参照も手間として数える。同じ定義を何度も参照する
// allOf を、解析のたびに上限なしで調べない。
func TestShallowFormSchemaN_CountsRepeatedAllOfRefs(t *testing.T) {
	leaf := &openapi3.Schema{Type: &openapi3.Types{"string"}}
	shared := &openapi3.Schema{}
	for range maxSchemaWalkNodes {
		shared.AllOf = append(shared.AllOf, &openapi3.SchemaRef{Value: leaf})
	}

	_, used := shallowFormSchemaN(shared, 50)
	require.Equal(t, 50, used, "the repeated references count against the limit")

	info, used := shallowFormSchemaN(shared, 3*maxSchemaWalkNodes)
	require.Equal(t, maxSchemaWalkNodes+1, used)
	require.Equal(t, "string", info.typ)
}

// oneOf のブランチの多くが同じ長い allOf の連鎖を参照しても、子の項目を求めるときに、連鎖を
// ブランチごとにたどり直さない（ツールの登録の手間が、ブランチ数と連鎖の長さの積にならない）。
func TestFormSchemaChildren_BranchesSharingLongAllOf_Linear(t *testing.T) {
	const n = 4000
	shared := allOfChain(n)
	root := &openapi3.Schema{}
	for i := range n {
		root.OneOf = append(root.OneOf, &openapi3.SchemaRef{Value: &openapi3.Schema{
			AllOf:      openapi3.SchemaRefs{{Value: shared}},
			Properties: openapi3.Schemas{fmt.Sprintf("b%d", i): {Value: &openapi3.Schema{}}},
		}})
	}

	var children formParameters
	finishesWithin(t, 2*time.Second, func() {
		children = formSchemaChildren(root)
	})
	require.Len(t, children, 2*n, "every branch property and every chain property")
	require.Contains(t, children, "p0")
	require.Contains(t, children, "b0")
}

// 配列の要素ごとに、子の項目やファイルかどうかを求め直さない。要素の多い配列を送っても、
// 長い allOf の連鎖を要素ごとにたどらない。
func TestNormalizeJSONBody_ManyElements_ReusesChildren(t *testing.T) {
	const depth, elements = 4000, 2000
	file := &openapi3.Schema{Type: &openapi3.Types{"string"}, Format: "binary"}
	item := &openapi3.Schema{
		AllOf:      openapi3.SchemaRefs{{Value: allOfChain(depth)}},
		Properties: openapi3.Schemas{"f": {Value: file}},
	}
	param := newFormParameter(&openapi3.Schema{
		Type:  &openapi3.Types{"array"},
		Items: &openapi3.SchemaRef{Value: item},
	})
	value := make([]any, elements)
	for i := range value {
		value[i] = map[string]any{"p0": fmt.Sprintf("v%d", i), "f": "aGk="}
	}

	var got any
	var err error
	finishesWithin(t, 2*time.Second, func() {
		got, err = normalizeJSONBody(t.Context(), "body", value, param)
	})
	require.NoError(t, err)
	out := got.([]any)
	require.Len(t, out, elements)
	require.Equal(t, map[string]any{"p0": "v1999", "f": "aGk="}, out[elements-1])
}

// ブランチが allOf で受け継ぐスキーマの oneOf も、そのブランチの順でたどる。親も同じスキーマを
// allOf で受け継いでいて併合済みでも、後ろのブランチ（A）が受け継ぐファイル入力の定義を、前の
// ブランチ（B）の同名の通常の定義より優先する。
func TestFormChildren_BranchInheritsSharedAllOf_KeepsBranchOrder(t *testing.T) {
	str := &openapi3.Schema{Type: &openapi3.Types{"string"}}
	shared := &openapi3.Schema{OneOf: openapi3.SchemaRefs{{Value: &openapi3.Schema{
		Properties: openapi3.Schemas{"x": {Value: &openapi3.Schema{
			Type: &openapi3.Types{"string"}, Format: "binary",
		}}},
	}}}}
	b := &openapi3.Schema{Properties: openapi3.Schemas{"tagB": {Value: str}, "x": {Value: str}}}
	a := &openapi3.Schema{
		AllOf:      openapi3.SchemaRefs{{Value: shared}},
		Properties: openapi3.Schemas{"tagA": {Value: str}},
	}
	root := &openapi3.Schema{
		AllOf: openapi3.SchemaRefs{{Value: shared}},
		OneOf: openapi3.SchemaRefs{{Value: b}, {Value: a}},
	}

	require.True(t, formChild(newFormParameter(root), "x").isFile(),
		"x comes from the later branch A, which inherits the binary definition")
}

// 別々のスキーマが同じ大きな定義を allOf で受け継いでも、1 つの値をたどる間に保持する子の
// 項目の数は上限までにする（スキーマごとの子の項目の合計は、値の大きさと spec の大きさの積に
// なる）。保持しなかった分は求め直すので、結果は変わらない。
func TestNormalizeJSONBody_ManyWrappersOfLargeObject_BoundsMemo(t *testing.T) {
	const wrappers, props = 1000, 1000
	str := &openapi3.Schema{Type: &openapi3.Types{"string"}}
	shared := &openapi3.Schema{Type: &openapi3.Types{"object"}, Properties: openapi3.Schemas{}}
	for i := range props {
		shared.Properties[fmt.Sprintf("p%d", i)] = &openapi3.SchemaRef{Value: str}
	}
	root := &openapi3.Schema{Type: &openapi3.Types{"object"}, Properties: openapi3.Schemas{}}
	value := map[string]any{}
	for i := range wrappers {
		name := fmt.Sprintf("w%d", i)
		root.Properties[name] = &openapi3.SchemaRef{Value: &openapi3.Schema{
			AllOf: openapi3.SchemaRefs{{Value: shared}},
		}}
		value[name] = map[string]any{"p0": "x"}
	}

	param := newFormParameter(root).withMemo()
	got, err := normalizeJSONBody(t.Context(), "body", value, param)
	require.NoError(t, err)
	require.Len(t, got, wrappers)
	require.Equal(t, map[string]any{"p0": "x"}, got.(map[string]any)["w999"])

	retained := 0
	for _, children := range param.memo.children {
		retained += len(children)
	}
	for _, d := range param.memo.discriminators {
		retained += 1 + len(d.branches)
	}
	retained += len(param.memo.files)
	require.LessOrEqual(t, retained, maxFormMemoEntries)
}

// 展開数の上限に達したあとの浅い表現でも、allOf で受け継いだ type: array と自身の binary の
// items を合わせて、ファイルの配列と宣言する（展開したときと同じ）。
func TestBuildFormPropertySchema_ShallowInheritedFileArray_IsFile(t *testing.T) {
	schema := func() *openapi3.Schema {
		return &openapi3.Schema{
			AllOf: openapi3.SchemaRefs{{Value: &openapi3.Schema{Type: &openapi3.Types{"array"}}}},
			Items: &openapi3.SchemaRef{Value: &openapi3.Schema{
				Type: &openapi3.Types{"string"}, Format: "binary",
			}},
		}
	}
	isFile := func(s map[string]any) bool {
		m, _ := s["_meta"].(map[string]any)["manifold"].(map[string]any)
		return m["file"] == true
	}

	require.True(t, isFile(buildFormPropertySchema(schema())), "the expanded schema")
	walk := newSchemaWalk[*openapi3.Schema]()
	walk.budget = 0
	shallow := buildFormPropertySchemaVisited(schema(), walk)
	require.Equal(t, "array", shallow["type"])
	require.True(t, isFile(shallow), "the shallow schema")
	require.True(t, newFormParameter(schema()).isFile(), "the runtime")

	plain := schema()
	plain.Items.Value.Format = ""
	require.False(t, isFile(buildFormPropertySchemaVisited(plain, walk)), "a plain array")
}

// 循環参照で打ち切った位置の型を、浅い解析の手間の上限のせいで判定できなかったときは、
// その位置を含む oneOf を anyOf に緩める（型の無い表現が両方のブランチに合い、oneOf が
// 成り立たなくなるのを避ける）。
func TestBuildFormPropertySchema_CycleCutOneOfAtShallowBudget_Relaxes(t *testing.T) {
	str := &openapi3.Schema{Type: &openapi3.Types{"string"}}
	s := &openapi3.Schema{}
	s.OneOf = openapi3.SchemaRefs{
		{Value: &openapi3.Schema{Required: []string{"child"},
			Properties: openapi3.Schemas{"child": {Value: s}}}},
		{Value: &openapi3.Schema{Required: []string{"child"},
			Properties: openapi3.Schemas{"child": {Value: str}}}},
	}

	got := buildFormPropertySchema(s)
	require.Len(t, got["oneOf"], 2, "with the shallow budget, the cut child is typed")

	walk := newSchemaWalk[*openapi3.Schema]()
	walk.shallowBudget = 0
	got = buildFormPropertySchemaVisited(s, walk)
	require.NotContains(t, got, "oneOf")
	require.Len(t, got["anyOf"], 2)
}
