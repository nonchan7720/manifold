package oastomcptool

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/getkin/kin-openapi/openapi2"
	"github.com/getkin/kin-openapi/openapi3"
	"github.com/stretchr/testify/require"
)

// paramValueCases は、上流にそのまま届くべき数値の入力。
var paramValueCases = []struct {
	name  string
	value any
	want  string
}{
	{"float64 integer", float64(1234567), "1234567"},
	{"json.Number beyond 2^53", json.Number("1234567890123456789"), "1234567890123456789"},
}

// capturedRequest は、上流が受けたリクエストの要点。
type capturedRequest struct {
	mu          sync.Mutex
	requestURI  string
	contentType string
	body        []byte
	form        url.Values
	multipart   url.Values
}

func newCaptureServer(t *testing.T) (*httptest.Server, *capturedRequest) {
	t.Helper()
	t.Setenv("TEST", "true")
	c := &capturedRequest{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.requestURI = r.RequestURI
		c.contentType = r.Header.Get("Content-Type")
		switch {
		case c.contentType == "application/x-www-form-urlencoded":
			require.NoError(t, r.ParseForm())
			c.form = r.PostForm
		case strings.HasPrefix(c.contentType, "multipart/form-data"):
			require.NoError(t, r.ParseMultipartForm(1<<20))
			c.multipart = r.MultipartForm.Value
		default:
			body, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			c.body = body
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	return srv, c
}

func intSchema() *openapi3.SchemaRef {
	return &openapi3.SchemaRef{Value: &openapi3.Schema{Type: &openapi3.Types{"integer"}}}
}

func TestCreateToolFunction_PathParamNumber(t *testing.T) {
	for _, tt := range paramValueCases {
		t.Run(tt.name, func(t *testing.T) {
			srv, got := newCaptureServer(t)
			op := &openapi3.Operation{Parameters: openapi3.Parameters{{Value: &openapi3.Parameter{
				Name: "id", In: "path", Required: true, Schema: intSchema(),
			}}}}
			fn := CreateToolFunction(
				http.DefaultClient,
				"/pets/{id}",
				"get",
				op,
				srv.URL,
				nil,
				false,
			)

			_, _, err := fn(t.Context(), map[string]any{"id": tt.value})
			require.NoError(t, err)
			require.Equal(t, "/pets/"+tt.want, got.requestURI)
		})
	}
}

func TestCreateToolFunction_FormNumber(t *testing.T) {
	for _, tt := range paramValueCases {
		for _, ct := range []string{"multipart/form-data", "application/x-www-form-urlencoded"} {
			t.Run(tt.name+" "+ct, func(t *testing.T) {
				srv, got := newCaptureServer(t)
				schema := &openapi3.Schema{Properties: openapi3.Schemas{"id": intSchema()}}
				op := &openapi3.Operation{RequestBody: &openapi3.RequestBodyRef{
					Value: &openapi3.RequestBody{Content: openapi3.Content{
						ct: &openapi3.MediaType{Schema: &openapi3.SchemaRef{Value: schema}},
					}},
				}}
				fn := CreateToolFunction(
					http.DefaultClient,
					"/pets",
					"post",
					op,
					srv.URL,
					nil,
					false,
				)

				_, _, err := fn(t.Context(), map[string]any{"id": tt.value})
				require.NoError(t, err)
				if ct == "multipart/form-data" {
					require.Equal(t, []string{tt.want}, got.multipart["id"])
				} else {
					require.Equal(t, []string{tt.want}, got.form["id"])
				}
			})
		}
	}
}

func TestCreateToolFunction_JSONBodyKeepsLargeInteger(t *testing.T) {
	op := jsonOperation(&openapi3.Schema{
		Type:       &openapi3.Types{"object"},
		Properties: openapi3.Schemas{"id": intSchema()},
	})
	swaggerOp := &openapi2.Operation{Parameters: openapi2.Parameters{{
		Name: "body", In: "body",
		Schema: &openapi2.SchemaRef{Value: &openapi2.Schema{Type: &openapi3.Types{"object"}}},
	}}}

	for name, body := range map[string]any{
		"object":      map[string]any{"id": json.Number("1234567890123456789")},
		"JSON string": `{"id": 1234567890123456789}`,
	} {
		t.Run(name, func(t *testing.T) {
			srv, got := newCaptureServer(t)
			for _, fn := range []ToolFunc{
				CreateToolFunction(http.DefaultClient, "/pets", "post", op, srv.URL, nil, false),
				CreateToolFunctionSwagger(
					http.DefaultClient, "/pets", "post", swaggerOp, nil, &openapi2.T{},
					srv.URL, nil, false,
				),
			} {
				_, _, err := fn(t.Context(), map[string]any{"body": body})
				require.NoError(t, err)
				// JSONEq は数値を float64 で比べるので、丸められた値でも一致してしまう。
				require.Equal(t, `{"id":1234567890123456789}`, string(got.body))
			}
		})
	}
}

func TestCreateToolFunction_DiscriminatorWithIntegerValue(t *testing.T) {
	// 2 つのブランチは、入力では同じ v_x になる別名のプロパティを持つ。ブランチが選ばれないと
	// 全ブランチを合わせた定義が使われ、どちらかのケースで元の名前に戻らない。
	branch := func(property string) *openapi3.Schema {
		return &openapi3.Schema{
			Type: &openapi3.Types{"object"},
			Properties: openapi3.Schemas{
				"kind": intSchema(),
				property: &openapi3.SchemaRef{
					Value: &openapi3.Schema{Type: &openapi3.Types{"string"}},
				},
			},
		}
	}
	op := urlencodedOperation(&openapi3.Schema{
		Properties: openapi3.Schemas{
			"item": &openapi3.SchemaRef{Value: &openapi3.Schema{
				OneOf: openapi3.SchemaRefs{
					{Ref: "#/components/schemas/A", Value: branch("v[x]")},
					{Ref: "#/components/schemas/B", Value: branch("v_x")},
				},
				Discriminator: &openapi3.Discriminator{
					PropertyName: "kind",
					Mapping: map[string]openapi3.MappingRef{
						"1000000": {Ref: "#/components/schemas/A"},
						"2000000": {Ref: "#/components/schemas/B"},
					},
				},
			}},
		},
	})

	for _, tt := range []struct {
		name string
		kind float64
		want url.Values
	}{
		{"first branch", 1000000, url.Values{"item[kind]": {"1000000"}, "item[v[x]]": {"x"}}},
		{"second branch", 2000000, url.Values{"item[kind]": {"2000000"}, "item[v_x]": {"x"}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv, got := newCaptureServer(t)
			fn := CreateToolFunction(http.DefaultClient, "/pets", "post", op, srv.URL, nil, false)

			_, _, err := fn(t.Context(), map[string]any{
				"item": map[string]any{"kind": tt.kind, "v_x": "x"},
			})
			require.NoError(t, err)
			require.Equal(t, tt.want, got.form)
		})
	}
}

func swaggerFormOperation(params ...*openapi2.Parameter) *openapi2.Operation {
	return &openapi2.Operation{
		Consumes:   []string{"application/x-www-form-urlencoded"},
		Parameters: params,
	}
}

func TestCreateToolFunctionSwagger_PathParamNumber(t *testing.T) {
	for _, tt := range paramValueCases {
		t.Run(tt.name, func(t *testing.T) {
			srv, got := newCaptureServer(t)
			op := &openapi2.Operation{Parameters: openapi2.Parameters{
				{Name: "id", In: "path", Required: true, Type: &openapi3.Types{"integer"}},
			}}
			fn := CreateToolFunctionSwagger(
				http.DefaultClient,
				"/pets/{id}",
				"get",
				op,
				nil,
				&openapi2.T{},
				srv.URL,
				nil,
				false,
			)

			_, _, err := fn(t.Context(), map[string]any{"id": tt.value})
			require.NoError(t, err)
			require.Equal(t, "/pets/"+tt.want, got.requestURI)
		})
	}
}

func TestCreateToolFunctionSwagger_FormDataNumber(t *testing.T) {
	for _, tt := range paramValueCases {
		t.Run(tt.name, func(t *testing.T) {
			srv, got := newCaptureServer(t)
			op := swaggerFormOperation(
				&openapi2.Parameter{Name: "id", In: "formData", Type: &openapi3.Types{"integer"}},
			)
			fn := CreateToolFunctionSwagger(
				http.DefaultClient, "/pets", "post", op, nil, &openapi2.T{}, srv.URL, nil, false,
			)

			_, _, err := fn(t.Context(), map[string]any{"id": tt.value})
			require.NoError(t, err)
			require.Equal(t, []string{tt.want}, got.form["id"])
		})
	}
}

func TestCreateToolFunctionSwagger_FormDataMultiNumbers(t *testing.T) {
	srv, got := newCaptureServer(t)
	op := swaggerFormOperation(&openapi2.Parameter{
		Name: "ids", In: "formData", Type: &openapi3.Types{"array"}, CollectionFormat: "multi",
		Items: &openapi2.SchemaRef{Value: &openapi2.Schema{Type: &openapi3.Types{"integer"}}},
	})
	fn := CreateToolFunctionSwagger(
		http.DefaultClient, "/pets", "post", op, nil, &openapi2.T{}, srv.URL, nil, false,
	)

	_, _, err := fn(t.Context(), map[string]any{
		"ids": []any{float64(1234567), json.Number("1234567890123456789")},
	})
	require.NoError(t, err)
	require.Equal(t, []string{"1234567", "1234567890123456789"}, got.form["ids"])
}
