package oastomcptool

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDecodeArguments(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want map[string]any
	}{
		{"integer", `{"id": 1234567}`, map[string]any{"id": float64(1234567)}},
		{"integer with fraction part zero", `{"id": 1.0}`, map[string]any{"id": float64(1)}},
		{"decimal", `{"id": 1.50}`, map[string]any{"id": 1.5}},
		{"exponent", `{"id": 1e3}`, map[string]any{"id": float64(1000)}},
		{"2^53", `{"id": 9007199254740992}`, map[string]any{"id": float64(9007199254740992)}},
		{
			"beyond 2^53",
			`{"id": 9007199254740993}`,
			map[string]any{"id": json.Number("9007199254740993")},
		},
		{
			"negative 2^53",
			`{"id": -9007199254740992}`,
			map[string]any{"id": float64(-9007199254740992)},
		},
		{
			"negative beyond 2^53",
			`{"id": -9007199254740993}`,
			map[string]any{"id": json.Number("-9007199254740993")},
		},
		{
			"nested object and array",
			`{"o": {"id": 1234567890123456789, "n": 3}, "a": [1234567890123456789, 2, {"x": 9007199254740993}]}`,
			map[string]any{
				"o": map[string]any{"id": json.Number("1234567890123456789"), "n": float64(3)},
				"a": []any{
					json.Number("1234567890123456789"), float64(2),
					map[string]any{"x": json.Number("9007199254740993")},
				},
			},
		},
		{"non-number values", `{"s": "1234567890123456789", "b": true, "z": null}`,
			map[string]any{"s": "1234567890123456789", "b": true, "z": nil}},
		{"null", `null`, nil},
		{"empty object", `{}`, map[string]any{}},
		{"omitted", ``, map[string]any{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := DecodeArguments([]byte(tt.raw))
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

func TestDecodeArguments_Errors(t *testing.T) {
	for name, raw := range map[string]string{
		"out of float64 range": `{"id": 1e400}`,
		"array":                `[1, 2]`,
		"string":               `"x"`,
		"number":               `1`,
		"invalid json":         `{"id":`,
		"trailing data":        `{"id": 1} {"id": 2}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := DecodeArguments([]byte(raw))
			require.Error(t, err)
		})
	}
}
