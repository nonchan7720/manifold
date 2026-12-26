package oastomcptool

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
)

// maxExactFloat64Integer は、float64 が連続して正確に表せる整数の上限（2^53）。
const maxExactFloat64Integer = 1 << 53

// DecodeArguments は、tools/call の arguments や、文字列で渡された JSON ボディを map に
// デコードする。
//
// json.Unmarshal は数値をすべて float64 にするため、2^53 を超える整数（ID など）が丸められて
// 上流に届いてしまう。そこで UseNumber でデコードし、float64 で正確に表せない整数の表記だけ
// json.Number のまま残す。それ以外は従来どおり float64 にする。すべてを json.Number にすると
// 1.0 が "1.0" のまま上流に届き、整数を期待する上流が壊れるため。
//
// arguments は省略できる（MCP の仕様）。raw が空なら、引数なしとして空の map を返す。
func DecodeArguments(raw []byte) (map[string]any, error) {
	if len(raw) == 0 {
		return map[string]any{}, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var input map[string]any
	if err := dec.Decode(&input); err != nil {
		return nil, err
	}
	// json.Unmarshal と同じく、後ろに余計な値があればエラーにする。
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("invalid character after top-level value")
	}
	for k, v := range input {
		converted, err := convertJSONNumbers(v)
		if err != nil {
			return nil, err
		}
		input[k] = converted
	}
	return input, nil
}

func convertJSONNumbers(v any) (any, error) {
	switch x := v.(type) {
	case json.Number:
		return convertJSONNumber(x)
	case map[string]any:
		for k, item := range x {
			converted, err := convertJSONNumbers(item)
			if err != nil {
				return nil, err
			}
			x[k] = converted
		}
	case []any:
		for i, item := range x {
			converted, err := convertJSONNumbers(item)
			if err != nil {
				return nil, err
			}
			x[i] = converted
		}
	}
	return v, nil
}

func convertJSONNumber(n json.Number) (any, error) {
	f, err := strconv.ParseFloat(string(n), 64)
	if err != nil {
		// float64 の範囲外（1e400 など）。json.Unmarshal と同じくエラーにする。
		return nil, err
	}
	if strings.ContainsAny(string(n), ".eE") {
		return f, nil
	}
	// 整数の表記。9007199254740993 が丸められて 2^53 に化けるのを避けるため、float64 ではなく
	// int64 で上限を判定する。
	if i, err := strconv.ParseInt(string(n), 10, 64); err == nil &&
		-maxExactFloat64Integer <= i && i <= maxExactFloat64Integer {
		return f, nil
	}
	return n, nil
}
