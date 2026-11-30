package resultshape

import (
	"encoding/json"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// FromJSONSchema は JSON Schema（MCP のツールの outputSchema）から形を作る。schema は
// map[string]any か、JSON にすればオブジェクトになる値。スキーマとして読めなければ false。
//
// $ref は同じ文書の中を指すもの（"#/$defs/Pet" など）だけをたどる。
func FromJSONSchema(schema any) (Node, bool) {
	root, ok := schema.(map[string]any)
	if !ok {
		raw, err := json.Marshal(schema)
		if err != nil || json.Unmarshal(raw, &root) != nil || root == nil {
			return Node{}, false
		}
	}
	return Build(jsonSchema{root: root, schema: root, ref: "#"}), true
}

// jsonSchema は JSON Schema を Schema として見せるアダプタ。
type jsonSchema struct {
	// root は $ref を解決する文書。
	root map[string]any
	// schema はこの位置のスキーマ。
	schema map[string]any
	// ref は、この位置を指した $ref。インラインのスキーマでは空。
	ref string
}

func (s jsonSchema) ID() any {
	if s.ref == "" {
		// インラインのスキーマは木なので、循環しない。
		return nil
	}
	return s.ref
}

func (s jsonSchema) Alternatives() []Schema {
	var out []Schema
	if ref, ok := s.schema["$ref"].(string); ok {
		if target, ok := resolvePointer(s.root, ref); ok {
			out = append(out, jsonSchema{root: s.root, schema: target, ref: ref})
		}
	}
	read := 0
	for _, key := range []string{"allOf", "anyOf", "oneOf"} {
		branches, _ := s.schema[key].([]any)
		for _, branch := range branches {
			if read == MaxAlternatives {
				// 残りは読まない（スキーマでない要素も、読んだ数に数える）。
				return append(out, nil)
			}
			read++
			if child, ok := s.child(branch); ok {
				out = append(out, child)
			}
		}
	}
	return out
}

// declares は、このスキーマが kind 型（"object" か "array"）の値を記述しうるかを返す。
// type が別の 1 つの型に決まっているスキーマ（"type": "string" に properties が付いて
// いるなど）のフィールドは、結果に現れない。
func (s jsonSchema) declares(kind string) bool {
	switch t := s.schema["type"].(type) {
	case string:
		return t == kind
	case []any:
		return slices.Contains(t, any(kind))
	}
	return true
}

func (s jsonSchema) Properties() []string {
	if !s.declares("object") {
		return nil
	}
	props, _ := s.schema["properties"].(map[string]any)
	names := make([]string, 0, len(props))
	for name, prop := range props {
		if prop == false {
			// false のスキーマは「このプロパティは存在しない」。
			continue
		}
		if s.writeOnly(prop) {
			// 書き込み専用のプロパティは、結果には現れない。
			continue
		}
		names = append(names, name)
	}
	return names
}

// writeOnly は、プロパティのスキーマ v が書き込み専用かを返す。writeOnly は、v 自身に
// 無くても、v に必ず重ねて適用されるスキーマ（$ref の参照先、allOf の枝）にあれば同じ。
// anyOf / oneOf の枝は、適用されるとは限らないので見ない（プロパティは結果に現れうる）。
//
// 確かめるのは v を含めて MaxWriteOnlySchemas 個まで（循環する参照でも止まる）。
func (s jsonSchema) writeOnly(v any) bool {
	budget := MaxWriteOnlySchemas
	return s.writeOnlyWithin(v, &budget)
}

// writeOnlyWithin は writeOnly の本体。budget は残りの確かめられる数で、スキーマでない
// 要素（true / false など）も 1 個に数える。数えないと、長い allOf を多くのプロパティが
// 共有するスキーマで、プロパティごとに枝をすべて走査することになる。
func (s jsonSchema) writeOnlyWithin(v any, budget *int) bool {
	if *budget == 0 {
		return false
	}
	*budget--
	schema, ok := v.(map[string]any)
	if !ok {
		return false
	}
	if schema["writeOnly"] == true {
		return true
	}
	if ref, ok := schema["$ref"].(string); ok {
		if target, ok := resolvePointer(s.root, ref); ok && s.writeOnlyWithin(target, budget) {
			return true
		}
	}
	branches, _ := schema["allOf"].([]any)
	for _, branch := range branches {
		if *budget == 0 {
			// 残りの枝は見ない。
			break
		}
		if s.writeOnlyWithin(branch, budget) {
			return true
		}
	}
	return false
}

func (s jsonSchema) Property(name string) (Schema, bool) {
	props, _ := s.schema["properties"].(map[string]any)
	return s.child(props[name])
}

func (s jsonSchema) Items() (Schema, bool) {
	if !s.declares("array") {
		return nil, false
	}
	return s.child(s.schema["items"])
}

func (s jsonSchema) child(v any) (Schema, bool) {
	schema, ok := v.(map[string]any)
	if !ok {
		// true / false のスキーマには、読めるフィールドが無い。
		return nil, false
	}
	return jsonSchema{root: s.root, schema: schema}, true
}

// pointerToken は JSON Pointer の参照トークンのエスケープを復号する。
var pointerToken = strings.NewReplacer("~1", "/", "~0", "~")

// resolvePointer は ref（"#" か "#/..." の形の $ref）が root の中で指すスキーマを返す。
func resolvePointer(root map[string]any, ref string) (map[string]any, bool) {
	pointer, ok := strings.CutPrefix(ref, "#")
	if !ok {
		return nil, false
	}
	// $ref の # より後ろは URI のフラグメントなので、パーセントエンコードされていることがある
	// （"#/$defs/My%20Type"）。
	if decoded, err := url.PathUnescape(pointer); err == nil {
		pointer = decoded
	}
	if pointer != "" && !strings.HasPrefix(pointer, "/") {
		return nil, false
	}
	var cur any = root
	if pointer != "" {
		for token := range strings.SplitSeq(pointer[1:], "/") {
			token = pointerToken.Replace(token)
			switch v := cur.(type) {
			case map[string]any:
				cur = v[token]
			case []any:
				i, err := strconv.Atoi(token)
				if err != nil || i < 0 || i >= len(v) {
					return nil, false
				}
				cur = v[i]
			default:
				return nil, false
			}
		}
	}
	schema, ok := cur.(map[string]any)
	return schema, ok
}
