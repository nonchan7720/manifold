package oastomcptool

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"

	"github.com/getkin/kin-openapi/openapi2"
	"github.com/getkin/kin-openapi/openapi3"
	"github.com/stretchr/testify/require"
)

// queryServer は受けたリクエストの RawQuery を記録する httptest サーバー。
type queryServer struct {
	*httptest.Server
	mu   sync.Mutex
	raws []string
}

func newQueryServer(t *testing.T) *queryServer {
	t.Helper()
	t.Setenv("TEST", "true")
	qs := &queryServer{}
	qs.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		qs.mu.Lock()
		qs.raws = append(qs.raws, r.URL.RawQuery)
		qs.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(qs.Close)
	return qs
}

func (qs *queryServer) requests() []string {
	qs.mu.Lock()
	defer qs.mu.Unlock()
	return append([]string(nil), qs.raws...)
}

func oasQueryParam(name, typ, style string, explode *bool) *openapi3.Parameter {
	return &openapi3.Parameter{
		Name:    name,
		In:      "query",
		Style:   style,
		Explode: explode,
		Schema:  &openapi3.SchemaRef{Value: &openapi3.Schema{Type: &openapi3.Types{typ}}},
	}
}

func oasQueryOperation(params ...*openapi3.Parameter) *openapi3.Operation {
	op := &openapi3.Operation{}
	for _, p := range params {
		op.Parameters = append(op.Parameters, &openapi3.ParameterRef{Value: p})
	}
	return op
}

func TestCreateToolFunction_QueryParamSerialization(t *testing.T) {
	tests := []struct {
		name      string
		params    []*openapi3.Parameter
		pathQuery string // spec のパスに書かれたクエリ（"?fixed=op" など）
		input     map[string]any
		want      url.Values
	}{
		{
			name:   "deepObject object",
			params: []*openapi3.Parameter{oasQueryParam("filter", "object", "deepObject", nil)},
			input:  map[string]any{"filter": map[string]any{"status": "open"}},
			want:   url.Values{"filter[status]": {"open"}},
		},
		{
			name:   "deepObject skips nil and empty strings but sends false and 0",
			params: []*openapi3.Parameter{oasQueryParam("filter", "object", "deepObject", nil)},
			input: map[string]any{"filter": map[string]any{
				"a": "", "b": nil, "c": false, "d": float64(0), "e": "x",
			}},
			want: url.Values{"filter[c]": {"false"}, "filter[d]": {"0"}, "filter[e]": {"x"}},
		},
		{
			name:   "deepObject nested object and arrays",
			params: []*openapi3.Parameter{oasQueryParam("filter", "object", "deepObject", nil)},
			input: map[string]any{"filter": map[string]any{
				"a":      map[string]any{"b": "x", "c": map[string]any{"d": "y"}},
				"tags":   []any{"p", "", "q"},
				"items":  []any{map[string]any{"b": "1"}, map[string]any{"b": "2"}},
				"matrix": []any{[]any{"u", "v"}},
				"empty":  map[string]any{"z": ""},
				"none":   []any{},
			}},
			want: url.Values{
				"filter[a][b]":        {"x"},
				"filter[a][c][d]":     {"y"},
				"filter[tags]":        {"p", "q"},
				"filter[items][0][b]": {"1"},
				"filter[items][1][b]": {"2"},
				"filter[matrix][0]":   {"u", "v"},
			},
		},
		{
			name:   "deepObject with array value repeats the name",
			params: []*openapi3.Parameter{oasQueryParam("filter", "array", "deepObject", nil)},
			input:  map[string]any{"filter": []any{"a", "b"}},
			want:   url.Values{"filter": {"a", "b"}},
		},
		{
			name: "multiple deepObject params",
			params: []*openapi3.Parameter{
				oasQueryParam("page", "object", "deepObject", nil),
				oasQueryParam("filter", "object", "deepObject", nil),
			},
			input: map[string]any{
				"page":   map[string]any{"size": float64(20), "number": float64(1)},
				"filter": map[string]any{"status": "open"},
			},
			want: url.Values{
				"page[size]":     {"20"},
				"page[number]":   {"1"},
				"filter[status]": {"open"},
			},
		},
		{
			name:   "form array defaults to explode",
			params: []*openapi3.Parameter{oasQueryParam("ids", "array", "", nil)},
			input:  map[string]any{"ids": []any{float64(1), float64(2)}},
			want:   url.Values{"ids": {"1", "2"}},
		},
		{
			name:   "form array explode false joins with comma",
			params: []*openapi3.Parameter{oasQueryParam("ids", "array", "form", new(false))},
			input:  map[string]any{"ids": []any{float64(1), "", float64(2)}},
			want:   url.Values{"ids": {"1,2"}},
		},
		{
			name:   "spaceDelimited array defaults to explode false",
			params: []*openapi3.Parameter{oasQueryParam("ids", "array", "spaceDelimited", nil)},
			input:  map[string]any{"ids": []any{"a", "b"}},
			want:   url.Values{"ids": {"a b"}},
		},
		{
			name: "spaceDelimited array explode true",
			params: []*openapi3.Parameter{
				oasQueryParam("ids", "array", "spaceDelimited", new(true)),
			},
			input: map[string]any{"ids": []any{"a", "b"}},
			want:  url.Values{"ids": {"a", "b"}},
		},
		{
			name:   "pipeDelimited array defaults to explode false",
			params: []*openapi3.Parameter{oasQueryParam("ids", "array", "pipeDelimited", nil)},
			input:  map[string]any{"ids": []any{"a", "b"}},
			want:   url.Values{"ids": {"a|b"}},
		},
		{
			name:   "array items that are objects become JSON",
			params: []*openapi3.Parameter{oasQueryParam("ids", "array", "form", new(false))},
			input:  map[string]any{"ids": []any{map[string]any{"a": "1"}, "x"}},
			want:   url.Values{"ids": {`{"a":"1"},x`}},
		},
		{
			name:   "object without style is expanded per property",
			params: []*openapi3.Parameter{oasQueryParam("filter", "object", "", nil)},
			input:  map[string]any{"filter": map[string]any{"a": "1", "b": "", "c": false}},
			want:   url.Values{"a": {"1"}, "c": {"false"}},
		},
		{
			name:   "exploded object may have a property named like the parameter itself",
			params: []*openapi3.Parameter{oasQueryParam("status", "object", "", nil)},
			input:  map[string]any{"status": map[string]any{"status": "open"}},
			want:   url.Values{"status": {"open"}},
		},
		{
			name: "names that sanitize to the same property do not collide with themselves",
			params: []*openapi3.Parameter{
				oasQueryParam("filter[x]", "object", "", nil),
				oasQueryParam("filter_x", "object", "", nil),
			},
			input: map[string]any{"filter_x": map[string]any{"a": "1"}},
			want:  url.Values{"a": {"1"}},
		},
		{
			name:   "exploded object value that is an array becomes JSON",
			params: []*openapi3.Parameter{oasQueryParam("filter", "object", "", nil)},
			input:  map[string]any{"filter": map[string]any{"tags": []any{"a", "b"}}},
			want:   url.Values{"tags": {`["a","b"]`}},
		},
		{
			name: "form object explode false",
			params: []*openapi3.Parameter{
				oasQueryParam("filter", "object", "form", new(false)),
			},
			input: map[string]any{"filter": map[string]any{"b": "2", "a": "1", "c": ""}},
			want:  url.Values{"filter": {"a,1,b,2"}},
		},
		{
			name:   "pipeDelimited object explode false",
			params: []*openapi3.Parameter{oasQueryParam("filter", "object", "pipeDelimited", nil)},
			input:  map[string]any{"filter": map[string]any{"b": "2", "a": "1"}},
			want:   url.Values{"filter": {"a|1|b|2"}},
		},
		{
			name:   "unknown style behaves like form",
			params: []*openapi3.Parameter{oasQueryParam("ids", "array", "unknown", nil)},
			input:  map[string]any{"ids": []any{"a", "b"}},
			want:   url.Values{"ids": {"a", "b"}},
		},
		{
			name:   "large integer is not in exponent notation",
			params: []*openapi3.Parameter{oasQueryParam("id", "integer", "", nil)},
			input:  map[string]any{"id": float64(1234567)},
			want:   url.Values{"id": {"1234567"}},
		},
		{
			name: "scalars keep sending false and 0",
			params: []*openapi3.Parameter{
				oasQueryParam("a", "boolean", "", nil),
				oasQueryParam("b", "number", "", nil),
			},
			input: map[string]any{"a": false, "b": float64(0)},
			want:  url.Values{"a": {"false"}, "b": {"0"}},
		},
		{
			name: "empty array is not sent",
			params: []*openapi3.Parameter{
				oasQueryParam("ids", "array", "", nil),
				oasQueryParam("x", "string", "", nil),
			},
			input: map[string]any{"ids": []any{}, "x": "1"},
			want:  url.Values{"x": {"1"}},
		},
		{
			name:   "array of only empty items is not sent",
			params: []*openapi3.Parameter{oasQueryParam("ids", "array", "form", new(false))},
			input:  map[string]any{"ids": []any{"", nil}},
			want:   url.Values{},
		},
		{
			name:   "empty object is not sent",
			params: []*openapi3.Parameter{oasQueryParam("filter", "object", "deepObject", nil)},
			input:  map[string]any{"filter": map[string]any{}},
			want:   url.Values{},
		},
		{
			name:      "declared parameter overrides same-named query in the path",
			params:    []*openapi3.Parameter{oasQueryParam("ids", "array", "", nil)},
			pathQuery: "?ids=old&fixed=op",
			input:     map[string]any{"ids": []any{"a", "b"}},
			want:      url.Values{"ids": {"a", "b"}, "fixed": {"op"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newQueryServer(t)
			fn := CreateToolFunction(
				http.DefaultClient, "/items"+tt.pathQuery, "get",
				oasQueryOperation(tt.params...), srv.URL, nil, false,
			)

			_, _, err := fn(t.Context(), tt.input)
			require.NoError(t, err)

			raws := srv.requests()
			require.Len(t, raws, 1)
			got, err := url.ParseQuery(raws[0])
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

func TestCreateToolFunction_QueryParamExplodedObjectCollision(t *testing.T) {
	tests := []struct {
		name         string
		params       []*openapi3.Parameter
		pathQuery    string
		input        map[string]any
		wantContains []string
	}{
		{
			name:         "property collides with fixed query of the path",
			params:       []*openapi3.Parameter{oasQueryParam("filter", "object", "", nil)},
			pathQuery:    "?fixed=op",
			input:        map[string]any{"filter": map[string]any{"fixed": "secret-value"}},
			wantContains: []string{"filter", "fixed"},
		},
		{
			name: "property collides with another declared query parameter",
			params: []*openapi3.Parameter{
				oasQueryParam("filter", "object", "", nil),
				oasQueryParam("limit", "integer", "", nil),
			},
			input:        map[string]any{"filter": map[string]any{"limit": "secret-value"}},
			wantContains: []string{"filter", "limit"},
		},
		{
			name: "property collides with a property of another exploded object",
			params: []*openapi3.Parameter{
				oasQueryParam("a", "object", "", nil),
				oasQueryParam("b", "object", "", nil),
			},
			input: map[string]any{
				"a": map[string]any{"k": "secret-value"},
				"b": map[string]any{"k": "secret-value"},
			},
			wantContains: []string{"b", "k"},
		},
		{
			name: "deepObject key collides with fixed query of the path",
			params: []*openapi3.Parameter{
				oasQueryParam("filter", "object", "deepObject", nil),
			},
			pathQuery:    "?filter[tenant]=op",
			input:        map[string]any{"filter": map[string]any{"tenant": "secret-value"}},
			wantContains: []string{"filter[tenant]"},
		},
		{
			name: "deepObject key collides with another declared query parameter",
			params: []*openapi3.Parameter{
				oasQueryParam("filter", "object", "deepObject", nil),
				oasQueryParam("filter[tenant]", "string", "", nil),
			},
			input: map[string]any{
				"filter":        map[string]any{"tenant": "secret-value"},
				"filter_tenant": "declared",
			},
			wantContains: []string{"filter[tenant]"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newQueryServer(t)
			fn := CreateToolFunction(
				http.DefaultClient, "/items"+tt.pathQuery, "get",
				oasQueryOperation(tt.params...), srv.URL, nil, false,
			)

			_, _, err := fn(t.Context(), tt.input)
			require.Error(t, err)
			for _, s := range tt.wantContains {
				require.Contains(t, err.Error(), s)
			}
			require.NotContains(t, err.Error(), "secret-value")
			require.Empty(t, srv.requests())
		})
	}
}

func swaggerQueryParam(name, typ, collectionFormat string) *openapi2.Parameter {
	p := &openapi2.Parameter{
		Name:             name,
		In:               "query",
		Type:             &openapi3.Types{typ},
		CollectionFormat: collectionFormat,
	}
	if typ == "array" {
		p.Items = &openapi2.SchemaRef{Value: &openapi2.Schema{Type: &openapi3.Types{"string"}}}
	}
	return p
}

func TestCreateToolFunctionSwagger_QueryParamSerialization(t *testing.T) {
	tests := []struct {
		name   string
		params []*openapi2.Parameter
		input  map[string]any
		want   url.Values
	}{
		{
			name:   "csv is the default",
			params: []*openapi2.Parameter{swaggerQueryParam("ids", "array", "")},
			input:  map[string]any{"ids": []any{float64(1), "", float64(2)}},
			want:   url.Values{"ids": {"1,2"}},
		},
		{
			name:   "multi repeats the name",
			params: []*openapi2.Parameter{swaggerQueryParam("ids", "array", "multi")},
			input:  map[string]any{"ids": []any{"a", "", "b"}},
			want:   url.Values{"ids": {"a", "b"}},
		},
		{
			name:   "pipes",
			params: []*openapi2.Parameter{swaggerQueryParam("ids", "array", "pipes")},
			input:  map[string]any{"ids": []any{"a", "b"}},
			want:   url.Values{"ids": {"a|b"}},
		},
		{
			name:   "ssv",
			params: []*openapi2.Parameter{swaggerQueryParam("ids", "array", "ssv")},
			input:  map[string]any{"ids": []any{"a", "b"}},
			want:   url.Values{"ids": {"a b"}},
		},
		{
			name: "empty array is not sent",
			params: []*openapi2.Parameter{
				swaggerQueryParam("ids", "array", "multi"),
				swaggerQueryParam("x", "string", ""),
			},
			input: map[string]any{"ids": []any{}, "x": "1"},
			want:  url.Values{"x": {"1"}},
		},
		{
			name:   "large integer is not in exponent notation",
			params: []*openapi2.Parameter{swaggerQueryParam("id", "integer", "")},
			input:  map[string]any{"id": float64(1234567)},
			want:   url.Values{"id": {"1234567"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newQueryServer(t)
			op := &openapi2.Operation{Parameters: tt.params}
			fn := CreateToolFunctionSwagger(
				http.DefaultClient, "/items", "get", op, nil, &openapi2.T{}, srv.URL, nil, false,
			)

			_, _, err := fn(t.Context(), tt.input)
			require.NoError(t, err)

			raws := srv.requests()
			require.Len(t, raws, 1)
			got, err := url.ParseQuery(raws[0])
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}
