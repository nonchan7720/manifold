package oastomcptool

import (
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
)

// queryParamValues は、1 つの query パラメータを spec の直列化規則で展開した結果。
type queryParamValues struct {
	// name は spec 上の元のパラメータ名（エラー文用）。
	name   string
	values url.Values
	// freeKeys は、キー名が呼び出し側の入力で決まる（deepObject か explode=true の object）
	// ことを表す。
	freeKeys bool
}

// stringifyParamValue は、query・path・フォームに載せるスカラーの文字列化。float64 は JSON から
// 来る整数でも指数表記にならないようにする。json.Number は既定の分岐で元の数字のまま出る。
// object / 配列は入れ子を表せない位置に来たときの退避で、Go の %v ではなく JSON にする。
func stringifyParamValue(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(x), 'f', -1, 32)
	case map[string]any, []any:
		if b, err := json.Marshal(v); err == nil {
			return string(b)
		}
	}
	return fmt.Sprintf("%v", v)
}

// queryDelimiter は、explode=false のときに値を連結する区切り文字。
func queryDelimiter(style string) string {
	switch style {
	case openapi3.SerializationSpaceDelimited:
		return " "
	case openapi3.SerializationPipeDelimited:
		return "|"
	default:
		return ","
	}
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// nonEmptyItems は、空値（nil / 空文字列）を除いた配列の要素を返す。
func nonEmptyItems(items []any) []any {
	out := make([]any, 0, len(items))
	for _, item := range items {
		if !isEmptyFormValue(item) {
			out = append(out, item)
		}
	}
	return out
}

func joinQueryItems(items []any, sep string) string {
	parts := make([]string, len(items))
	for i, item := range items {
		parts[i] = stringifyParamValue(item)
	}
	return strings.Join(parts, sep)
}

// queryParamSerialization は、style / explode の既定値を kin-openapi に解決させる。query では
// エラーにならないが、万一のときは form + explode=true（OpenAPI の既定）に倒す。
func queryParamSerialization(p *openapi3.Parameter) openapi3.SerializationMethod {
	method, err := p.SerializationMethod()
	if err != nil || method == nil {
		return openapi3.SerializationMethod{Style: openapi3.SerializationForm, Explode: true}
	}
	return *method
}

// serializeOpenAPIQueryParam は、OpenAPI 3.x の query パラメータ 1 件を style / explode に従って
// 展開する。展開した結果が何も無ければ nil を返す。
func serializeOpenAPIQueryParam(
	name string,
	value any,
	method openapi3.SerializationMethod,
) *queryParamValues {
	out := &queryParamValues{name: name, values: url.Values{}}
	switch v := value.(type) {
	case map[string]any:
		switch {
		case method.Style == openapi3.SerializationDeepObject:
			out.freeKeys = true
			addDeepObjectValues(out.values, name, v)
		case method.Explode:
			out.freeKeys = true
			for _, k := range sortedKeys(v) {
				if !isEmptyFormValue(v[k]) {
					out.values.Add(k, stringifyParamValue(v[k]))
				}
			}
		default:
			parts := make([]any, 0, len(v)*2)
			for _, k := range sortedKeys(v) {
				if !isEmptyFormValue(v[k]) {
					parts = append(parts, k, v[k])
				}
			}
			if len(parts) > 0 {
				out.values.Set(name, joinQueryItems(parts, queryDelimiter(method.Style)))
			}
		}
	case []any:
		items := nonEmptyItems(v)
		switch {
		case len(items) == 0:
		case method.Style == openapi3.SerializationDeepObject || method.Explode:
			for _, item := range items {
				out.values.Add(name, stringifyParamValue(item))
			}
		default:
			out.values.Set(name, joinQueryItems(items, queryDelimiter(method.Style)))
		}
	default:
		out.values.Set(name, stringifyParamValue(value))
	}
	if len(out.values) == 0 {
		return nil
	}
	return out
}

// addDeepObjectValues は、deepObject の入れ子を name[key][key2]=v の形で展開する。スカラーの
// 配列は同じキーを繰り返し、object / 配列を含む配列は name[key][0][b]=v のように添字を付ける。
func addDeepObjectValues(out url.Values, key string, value any) {
	switch v := value.(type) {
	case map[string]any:
		for _, k := range sortedKeys(v) {
			if !isEmptyFormValue(v[k]) {
				addDeepObjectValues(out, key+"["+k+"]", v[k])
			}
		}
	case []any:
		items := nonEmptyItems(v)
		indexed := false
		for _, item := range items {
			switch item.(type) {
			case map[string]any, []any:
				indexed = true
			}
		}
		for i, item := range items {
			if indexed {
				addDeepObjectValues(out, key+"["+strconv.Itoa(i)+"]", item)
			} else {
				out.Add(key, stringifyParamValue(item))
			}
		}
	default:
		out.Add(key, stringifyParamValue(value))
	}
}

// serializeSwaggerQueryParam は、Swagger 2.x の query パラメータ 1 件を collectionFormat
// （未指定は csv）に従って展開する。
func serializeSwaggerQueryParam(name string, value any, collectionFormat string) *queryParamValues {
	if items, ok := value.([]any); ok {
		items = nonEmptyItems(items)
		if len(items) == 0 {
			return nil
		}
		value = items
	}
	out := &queryParamValues{name: name, values: url.Values{}}
	for _, v := range swaggerCollectionValues(value, collectionFormat) {
		out.values.Add(name, stringifyParamValue(v))
	}
	return out
}

// buildQuery は、input から query パラメータを組み立てて q に反映する。
//
// path に元からある同名のクエリは宣言済みパラメータの値で上書きする。一方、deepObject と
// explode=true の object はクエリ名が呼び出し側の入力（プロパティ名）で決まるため、path に
// 固定された値や他の宣言済みパラメータを上書きできてはいけない。衝突したらリクエストを送らず
// エラーにする（エラー文には名前だけを入れ、値は入れない）。
func (e extractParameter) buildQuery(q url.Values, input map[string]any) error {
	fixed := make(map[string]bool, len(q))
	for k := range q {
		fixed[k] = true
	}
	// taken は、クエリ名 -> そのクエリ名を使うパラメータの名前。
	taken := make(map[string]string, len(e.queryParams))
	var params []*queryParamValues
	for _, name := range e.queryParams {
		original := e.paramNameMap[name]
		// sanitize 後に同じ名前になる宣言は 1 つのプロパティにまとまるので、1 回だけ処理する。
		if _, dup := taken[original]; dup {
			continue
		}
		taken[original] = original
		value := input[name]
		if isEmptyFormValue(value) {
			continue
		}
		var p *queryParamValues
		if method, ok := e.queryStyles[name]; ok {
			p = serializeOpenAPIQueryParam(original, value, method)
		} else {
			p = serializeSwaggerQueryParam(original, value, e.queryCollectionFormats[name])
		}
		if p != nil {
			params = append(params, p)
		}
	}

	for _, p := range params {
		if p.freeKeys {
			continue
		}
		for k, vs := range p.values {
			q[k] = vs
			taken[k] = p.name
		}
	}
	for _, p := range params {
		if !p.freeKeys {
			continue
		}
		keys := make([]string, 0, len(p.values))
		for k := range p.values {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			// object のパラメータ名そのものはクエリとして送らないので、自分と同名は衝突ではない。
			owner, used := taken[k]
			if fixed[k] || (used && owner != p.name) {
				return fmt.Errorf(
					"query parameter %q: property %q collides with another query parameter",
					p.name, k,
				)
			}
			q[k] = p.values[k]
			taken[k] = p.name
		}
	}
	return nil
}
