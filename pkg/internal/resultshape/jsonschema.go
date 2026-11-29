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

// maxRefHops は、writeOnly を確かめるためにたどる $ref の数の上限（循環する参照でも止まる）。
const maxRefHops = 16

// writeOnly は、プロパティのスキーマ v が書き込み専用かを返す。$ref は参照先のスキーマを
// 適用するものなので、参照先に writeOnly があっても同じ。$ref を maxRefHops 回たどった先の
// スキーマまでを確かめる。
func (s jsonSchema) writeOnly(v any) bool {
	for hops := 0; ; hops++ {
		schema, ok := v.(map[string]any)
		if !ok {
			return false
		}
		if schema["writeOnly"] == true {
			return true
		}
		ref, ok := schema["$ref"].(string)
		if !ok || hops == maxRefHops {
			return false
		}
		target, ok := resolvePointer(s.root, ref)
		if !ok {
			return false
		}
		v = target
	}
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
