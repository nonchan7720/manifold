package oastomcptool

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/getkin/kin-openapi/openapi2"
	"github.com/getkin/kin-openapi/openapi3"
)

// BinaryArrayItem は BinaryField.Path 内で「配列の各要素」を表すセグメント。
// プロパティ名と衝突しないよう制御文字を含む値にしている。
const BinaryArrayItem = "\x00items"

// BinaryField は 2xx レスポンスの JSON ボディ内で format: binary（Swagger 2 は type: file も）
// と宣言されているフィールドの位置を表す。
type BinaryField struct {
	// Path はルートからのプロパティ名の列。配列要素は BinaryArrayItem で表す。
	Path []string
	// MediaType はスキーマの contentMediaType（OpenAPI 3.1）。無ければ空。
	MediaType string
}

// ResponseBinaryFields は OpenAPI 3 オペレーションの 2xx JSON レスポンスから、
// バイナリフィールドの位置を検出する。ボディ全体が binary の場合は
// ResponseIsBinary の担当なので、ここでは含めない。
func ResponseBinaryFields(operation *openapi3.Operation) []BinaryField {
	fields, _ := ResponseBinaryFieldsLimited(operation)
	return fields
}

// ResponseBinaryFieldsLimited は ResponseBinaryFields と同じ位置と、登録数の上限
// （maxBinaryWalkVisits）に達して探索を打ち切ったかどうかを返す。打ち切った先にある binary
// フィールドは URL に置き換わらず、base64 のまま返る。
func ResponseBinaryFieldsLimited(
	operation *openapi3.Operation,
) (fields []BinaryField, truncated bool) {
	if operation == nil || operation.Responses == nil {
		return nil, false
	}
	var roots []*openapi3.Schema
	for _, status := range sortedSuccessStatuses(operation.Responses.Map()) {
		resp := operation.Responses.Map()[status]
		if resp == nil || resp.Value == nil {
			continue
		}
		mediaTypes := make([]string, 0, len(resp.Value.Content))
		for mt := range resp.Value.Content {
			mediaTypes = append(mediaTypes, mt)
		}
		slices.Sort(mediaTypes)
		for _, mt := range mediaTypes {
			media := resp.Value.Content[mt]
			if !isJSONMediaType(mt) || media == nil || media.Schema == nil ||
				media.Schema.Value == nil {
				continue
			}
			roots = append(roots, media.Schema.Value)
		}
	}
	fields, truncated = walkBinary(roots, binaryNode3)
	return dedupeBinaryFields(fields), truncated
}

// ResponseBinaryFieldsSwagger は Swagger 2 オペレーションの 2xx レスポンスから、
// バイナリフィールドの位置を検出する。$ref は spec.Definitions から解決する。
func ResponseBinaryFieldsSwagger(operation *openapi2.Operation, spec *openapi2.T) []BinaryField {
	fields, _ := ResponseBinaryFieldsSwaggerLimited(operation, spec)
	return fields
}

// ResponseBinaryFieldsSwaggerLimited は ResponseBinaryFieldsSwagger と同じ位置と、登録数の
// 上限（maxBinaryWalkVisits）に達して探索を打ち切ったかどうかを返す。
func ResponseBinaryFieldsSwaggerLimited(
	operation *openapi2.Operation,
	spec *openapi2.T,
) (fields []BinaryField, truncated bool) {
	if operation == nil {
		return nil, false
	}
	// produces が指定されていて JSON を含まない場合は JSON ボディではない
	produces := operation.Produces
	if len(produces) == 0 && spec != nil {
		produces = spec.Produces
	}
	if len(produces) > 0 && !slices.ContainsFunc(produces, isJSONMediaType) {
		return nil, false
	}
	var responses map[string]*openapi2.Response
	if operation.Responses != nil {
		responses = operation.Responses.Map()
	}
	statuses := make([]string, 0, len(responses))
	for s := range responses {
		statuses = append(statuses, s)
	}
	var roots []*openapi2.Schema
	for _, status := range sortedSuccessStatusKeys(statuses) {
		resp := responses[status]
		if resp == nil || resp.Schema == nil {
			continue
		}
		if schema := resolveSwaggerSchema(resp.Schema, spec); schema != nil {
			roots = append(roots, schema)
		}
	}
	fields, truncated = walkBinary(
		roots,
		func(schema *openapi2.Schema) binaryNode[*openapi2.Schema] {
			return binaryNode2(schema, spec)
		},
	)
	return dedupeBinaryFields(fields), truncated
}

func isJSONMediaType(mt string) bool {
	mt = strings.ToLower(strings.TrimSpace(strings.SplitN(mt, ";", 2)[0]))
	return mt == "application/json" || strings.HasSuffix(mt, "+json")
}

func sortedSuccessStatuses(m map[string]*openapi3.ResponseRef) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return sortedSuccessStatusKeys(keys)
}

// sortedSuccessStatusKeys は 2xx のステータスだけを昇順で返す（出力を決定的にするため）。
func sortedSuccessStatusKeys(keys []string) []string {
	var out []string
	for _, k := range keys {
		if n, err := strconv.Atoi(k); err == nil && n >= 200 && n < 300 {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}

func dedupeBinaryFields(fields []BinaryField) []BinaryField {
	var out []BinaryField
	seen := map[string]bool{}
	for _, f := range fields {
		if len(f.Path) == 0 {
			continue
		}
		key := binaryPathKey(f.Path)
		if !seen[key] {
			seen[key] = true
			out = append(out, f)
		}
	}
	return out
}

func appendSeg(path []string, seg string) []string {
	return append(slices.Clone(path), seg)
}

// maxBinaryWalkVisits は、1 つの operation で binary フィールドを探すときに登録する
// （スキーマ, 位置）の上限。取り出す数ではなく登録する数で数えるので、キューと訪問記録の
// 大きさもこの数に収まる。spec は外部から来る入力で、同じ定義を複数のプロパティから
// 参照すると位置の数そのものが指数的に増える。上限に達したら、それまでに見つけた
// 位置だけを返す（見つからなかったフィールドは base64 のまま返り、カタログの構築は止めない）。
// 幅優先でたどるので、上限に達しても、ルートに近いフィールドは見つかる。
const maxBinaryWalkVisits = 10000

// binaryNode は、walkBinary が 1 つのスキーマについて知る必要のあること。
type binaryNode[S comparable] struct {
	// binary はこのスキーマ自体が binary かどうか。true なら子はたどらない。
	binary    bool
	mediaType string
	// same は同じ位置のスキーマ（allOf/oneOf/anyOf）。
	same []S
	// items は配列の要素のスキーマ（無ければ nil）。
	items *S
	// props はプロパティ名の昇順に並べたプロパティ。
	props []binaryProp[S]
}

type binaryProp[S comparable] struct {
	name   string
	schema S
}

type binaryWalkItem[S comparable] struct {
	schema S
	path   []string
	// ancestors は、ルートからこのスキーマまでの経路にあるスキーマ（循環参照対策）。
	ancestors []S
	// order は、ルートからこのスキーマまでの各段で何番目の子か（ルートは roots の何番目か）。
	// 子は allOf/oneOf/anyOf、items、プロパティの名前順に数える。辞書順に比べると、深さ優先で
	// たどったときの順になる。
	order []int
}

type binaryWalkKey[S comparable] struct {
	schema S
	path   string
}

// walkBinary は roots から幅優先でスキーマをたどり、binary フィールドの位置を返す。
// 同じ（スキーマ, 位置）は 1 度しかたどらない（allOf で同じ定義を何度も参照する spec でも、
// 探索量が経路の数ではなく位置の数で済む）。経路上に同じスキーマがあれば、循環参照として
// それ以上たどらない。登録する数は maxBinaryWalkVisits で打ち切る。
//
// 返す順は、深さ優先でたどったとき（roots の順、各スキーマでは allOf/oneOf/anyOf、items、
// プロパティの名前順）の順にそろえる。同じ位置に contentMediaType の違う宣言があるとき、
// dedupeBinaryFields は最初のものを残すので、ステータスの若い応答や allOf の宣言が、
// 従来どおり後の応答や直接の宣言より優先される。truncated は、上限に達して位置を登録
// できなかった（その先を探していない）かどうか。上限に達したあとに子を持つスキーマを取り出した
// ときも、子が登録済みかは確かめずに打ち切りとみなす（上限に達した後の処理を増やさないため）。
func walkBinary[S comparable](
	roots []S,
	node func(S) binaryNode[S],
) (_ []BinaryField, truncated bool) {
	var zero S
	type found struct {
		field BinaryField
		order []int
	}
	var fields []found
	seen := map[binaryWalkKey[S]]bool{}
	// nodes は node の結果。同じ定義を多くの位置から参照する spec で、プロパティの一覧を
	// 位置ごとに作り直さないようにする。
	nodes := map[S]binaryNode[S]{}
	queue := make([]binaryWalkItem[S], 0, len(roots))
	// order は親の order、child は親の何番目の子か（1 始まり、ルートは 0 で roots の番号を order に入れる）。
	push := func(schema S, path []string, ancestors []S, order []int, child int) {
		if schema == zero || slices.Contains(ancestors, schema) {
			return
		}
		key := binaryWalkKey[S]{schema: schema, path: binaryPathKey(path)}
		if seen[key] {
			return
		}
		if len(seen) >= maxBinaryWalkVisits {
			// 登録済みの位置は打ち切りに数えない（上で返している）。
			truncated = true
			return
		}
		seen[key] = true
		if child > 0 {
			order = append(slices.Clone(order), child)
		}
		queue = append(queue, binaryWalkItem[S]{
			schema:    schema,
			path:      path,
			ancestors: ancestors,
			order:     order,
		})
	}
	for i, root := range roots {
		push(root, nil, nil, []int{i}, 0)
	}
	for len(queue) > 0 {
		item := queue[0]
		queue = queue[1:]
		n, ok := nodes[item.schema]
		if !ok {
			n = node(item.schema)
			nodes[item.schema] = n
		}
		if n.binary {
			fields = append(fields, found{
				field: BinaryField{Path: item.path, MediaType: n.mediaType},
				order: item.order,
			})
			continue
		}
		if len(seen) >= maxBinaryWalkVisits {
			// もう登録できないので、子の位置は作らない（キューに残った位置だけを確かめる）。
			if len(n.same) > 0 || n.items != nil || len(n.props) > 0 {
				truncated = true
			}
			continue
		}
		ancestors := append(slices.Clone(item.ancestors), item.schema)
		child := 0
		for _, s := range n.same {
			child++
			push(s, item.path, ancestors, item.order, child)
		}
		if n.items != nil {
			child++
			push(*n.items, appendSeg(item.path, BinaryArrayItem), ancestors, item.order, child)
		}
		for _, p := range n.props {
			if len(seen) >= maxBinaryWalkVisits {
				truncated = true
				break // 上限に達したら、残りのプロパティの位置は作らない
			}
			child++
			push(p.schema, appendSeg(item.path, p.name), ancestors, item.order, child)
		}
	}
	slices.SortStableFunc(fields, func(a, b found) int { return slices.Compare(a.order, b.order) })
	out := make([]BinaryField, len(fields))
	for i, f := range fields {
		out[i] = f.field
	}
	return out, truncated
}

// binaryPathKey は path を、区切りが曖昧にならない文字列にする（各セグメントの長さを前に付ける）。
// 空のパス（ルート）と、空文字のプロパティ名 1 つのパスも区別する。
func binaryPathKey(path []string) string {
	var b strings.Builder
	for _, seg := range path {
		b.WriteString(strconv.Itoa(len(seg)))
		b.WriteByte(':')
		b.WriteString(seg)
	}
	return b.String()
}

func binaryNode3(schema *openapi3.Schema) binaryNode[*openapi3.Schema] {
	if schema.Format == "binary" {
		return binaryNode[*openapi3.Schema]{binary: true, mediaType: schema.ContentMediaType}
	}
	var n binaryNode[*openapi3.Schema]
	for _, refs := range []openapi3.SchemaRefs{schema.AllOf, schema.OneOf, schema.AnyOf} {
		for _, r := range refs {
			if r != nil && r.Value != nil {
				n.same = append(n.same, r.Value)
			}
		}
	}
	if schema.Items != nil && schema.Items.Value != nil {
		n.items = &schema.Items.Value
	}
	for _, name := range slices.Sorted(maps.Keys(schema.Properties)) {
		if p := schema.Properties[name]; p != nil && p.Value != nil {
			n.props = append(n.props, binaryProp[*openapi3.Schema]{name: name, schema: p.Value})
		}
	}
	return n
}

// binaryNode2 は binaryNode3 の Swagger 2 版。$ref は Definitions から解決する。
func binaryNode2(schema *openapi2.Schema, spec *openapi2.T) binaryNode[*openapi2.Schema] {
	if schema.Format == "binary" || (schema.Type != nil && schema.Type.Is("file")) {
		return binaryNode[*openapi2.Schema]{binary: true}
	}
	var n binaryNode[*openapi2.Schema]
	for _, r := range schema.AllOf {
		if s := resolveSwaggerSchema(r, spec); s != nil {
			n.same = append(n.same, s)
		}
	}
	if items := resolveSwaggerSchema(schema.Items, spec); items != nil {
		n.items = &items
	}
	for _, name := range slices.Sorted(maps.Keys(schema.Properties)) {
		if s := resolveSwaggerSchema(schema.Properties[name], spec); s != nil {
			n.props = append(n.props, binaryProp[*openapi2.Schema]{name: name, schema: s})
		}
	}
	return n
}

// resolveSwaggerSchema は ref を spec.Definitions から解決する（spec が nil なら ref.Value）。
func resolveSwaggerSchema(ref *openapi2.SchemaRef, spec *openapi2.T) *openapi2.Schema {
	if spec != nil {
		return resolveSwaggerSchemaRef(ref, spec)
	}
	if ref != nil {
		return ref.Value
	}
	return nil
}
