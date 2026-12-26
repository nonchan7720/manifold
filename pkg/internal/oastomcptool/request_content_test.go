package oastomcptool

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/getkin/kin-openapi/openapi2"
	"github.com/getkin/kin-openapi/openapi3"
	"github.com/stretchr/testify/require"
)

// recordingAPI は、届いたリクエストのパス・Content-Type・ボディを記録するサーバー。
type recordingAPI struct {
	*httptest.Server
	path, contentType, body string
}

func newRecordingAPI(t *testing.T) *recordingAPI {
	t.Helper()
	t.Setenv("TEST", "true")
	rec := &recordingAPI{}
	rec.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		rec.path, rec.contentType, rec.body = r.URL.Path, r.Header.Get("Content-Type"), string(body)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(rec.Close)
	return rec
}

func requestBodyOperation(mediaTypes ...string) *openapi3.Operation {
	content := openapi3.Content{}
	for i, mediaType := range mediaTypes {
		// 選ばれたメディアタイプが分かるように、プロパティ名を変える。
		content[mediaType] = &openapi3.MediaType{
			Schema: openapi3.NewObjectSchema().
				WithProperty("p"+string(rune('0'+i)), openapi3.NewStringSchema()).NewRef(),
		}
	}
	return &openapi3.Operation{RequestBody: &openapi3.RequestBodyRef{
		Value: openapi3.NewRequestBody().WithContent(content),
	}}
}

func TestCreateToolFunction_RequestBody_MediaTypes(t *testing.T) {
	jsonInput := func(name string) map[string]any {
		return map[string]any{"body": map[string]any{name: "v"}}
	}
	for _, tt := range []struct {
		name       string
		mediaTypes []string
		input      map[string]any
		wantType   string
		wantBody   string
	}{
		{"exact", []string{"application/json"}, jsonInput("p0"), "application/json", `{"p0":"v"}`},
		{
			"with a parameter", []string{"application/json; charset=utf-8"}, jsonInput("p0"),
			"application/json; charset=utf-8", `{"p0":"v"}`,
		},
		{
			"json suffix", []string{"application/vnd.api+json"}, jsonInput("p0"),
			"application/vnd.api+json", `{"p0":"v"}`,
		},
		{"wildcard", []string{"*/*"}, jsonInput("p0"), "application/json", `{"p0":"v"}`},
		{
			"json suffix wins over wildcards",
			[]string{"*/*", "application/*", "application/*+json", "application/vnd.api+json"},
			jsonInput("p3"), "application/vnd.api+json", `{"p3":"v"}`,
		},
		{
			"json suffix wildcard", []string{"application/*+json"}, jsonInput("p0"),
			"application/json", `{"p0":"v"}`,
		},
		{
			"exact json wins", []string{"application/vnd.api+json", "application/json"},
			jsonInput("p1"), "application/json", `{"p1":"v"}`,
		},
		{
			"exact form wins over json suffix",
			[]string{"application/vnd.api+json", "application/x-www-form-urlencoded"},
			map[string]any{"p1": "v"}, "application/x-www-form-urlencoded", "p1=v",
		},
		{
			"form with a parameter", []string{"application/x-www-form-urlencoded; charset=utf-8"},
			map[string]any{"p0": "v"}, "application/x-www-form-urlencoded", "p0=v",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			api := newRecordingAPI(t)
			op := requestBodyOperation(tt.mediaTypes...)
			_, _, err := CreateToolFunction(
				http.DefaultClient,
				"/x",
				"post",
				op,
				api.URL,
				nil,
				false,
			)(
				t.Context(),
				tt.input,
			)
			require.NoError(t, err)
			require.Equal(t, tt.wantType, api.contentType)
			require.Equal(t, tt.wantBody, api.body)

			// 呼び出し側が渡せるように、input schema にも同じ名前で載る。
			schema, _ := BuildInputSchemaLimited(op)
			properties, _ := schema["properties"].(map[string]any)
			for name, value := range tt.input {
				require.Contains(t, properties, name)
				if fields, ok := value.(map[string]any); ok {
					body, _ := properties[name].(map[string]any)
					for field := range fields {
						require.Contains(t, body["properties"], field)
					}
				}
			}
		})
	}
}

func TestBuildInputSchema_UnsupportedRequestBody_IsIgnored(t *testing.T) {
	schema, _ := BuildInputSchemaLimited(requestBodyOperation("application/xml", "bad;;type"))
	require.Empty(t, schema["properties"])
}

// body は常にオブジェクトなので、配列のボディは {"data": [...]} にしか送れない。引数に載せない。
func TestBuildInputSchema_ArrayBodyWithJSONSuffix_IsIgnored(t *testing.T) {
	op := requestBodyOperation("application/json-patch+json")
	op.RequestBody.Value.Content["application/json-patch+json"].Schema =
		openapi3.NewArraySchema().WithItems(openapi3.NewObjectSchema()).NewRef()
	schema, _ := BuildInputSchemaLimited(op)
	require.Empty(t, schema["properties"])
}

// "body" という名前のパラメータがあれば、1.32.x までが読まなかったボディは読まない。読んでいたボディは、
// これまでどおり残す。
func TestWithoutShadowingRequestBody(t *testing.T) {
	param := func(name string) openapi3.Parameters {
		return openapi3.Parameters{{Value: openapi3.NewQueryParameter(name)}}
	}
	for _, tt := range []struct {
		name, mediaType string
		parameters      openapi3.Parameters
		wantBody        bool
	}{
		{"new media type", "application/vnd.api+json", param("body"), false},
		{"sanitized name", "*/*", param("body]"), false},
		{"another parameter", "application/vnd.api+json", param("q"), true},
		{"plain json", "application/json", param("body"), true},
		{"form", "multipart/form-data; charset=utf-8", param("body"), true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			op := requestBodyOperation(tt.mediaType)
			op.Parameters = tt.parameters
			got := WithoutShadowingRequestBody(op)
			require.Equal(t, tt.wantBody, got.RequestBody != nil)
			require.NotNil(t, op.RequestBody)
		})
	}
}

func TestCreateToolFunctionSwagger_RequestBody_UsesConsumes(t *testing.T) {
	for _, tt := range []struct {
		name            string
		operation, spec []string
		want            string
	}{
		{"none", nil, nil, "application/json"},
		{"operation", []string{"application/vnd.api+json"}, nil, "application/vnd.api+json"},
		{"spec", nil, []string{"application/vnd.api+json"}, "application/vnd.api+json"},
		{
			"json preferred", []string{"application/vnd.api+json", "application/json"}, nil,
			"application/json",
		},
		{
			"wildcard", []string{"application/*+json", "application/merge-patch+json"}, nil,
			"application/merge-patch+json",
		},
		{"only a wildcard", []string{"application/*+json"}, nil, "application/json"},
		{"no json", []string{"application/xml"}, nil, "application/json"},
		{"with a parameter", []string{"application/json; charset=utf-8"}, nil, "application/json"},
		{
			"empty list overrides spec", []string{}, []string{"application/vnd.api+json"},
			"application/json",
		},
		{"only json patch", []string{"application/json-patch+json"}, nil, "application/json"},
		{
			"json patch skipped",
			[]string{"application/json-patch+json", "application/merge-patch+json"}, nil,
			"application/merge-patch+json",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			api := newRecordingAPI(t)
			op := &openapi2.Operation{
				Consumes:   tt.operation,
				Parameters: openapi2.Parameters{{Name: "body", In: "body"}},
			}
			_, _, err := CreateToolFunctionSwagger(
				http.DefaultClient, "/x", "post", op, nil, &openapi2.T{Consumes: tt.spec},
				api.URL, nil, false,
			)(t.Context(), map[string]any{"body": map[string]any{"a": "b"}})
			require.NoError(t, err)
			require.Equal(t, tt.want, api.contentType)
			require.JSONEq(t, `{"a":"b"}`, api.body)
		})
	}
}

func TestCreateToolFunction_BaseURLWithTrailingSlash(t *testing.T) {
	api := newRecordingAPI(t)
	_, _, err := CreateToolFunction(
		http.DefaultClient, "/pets", "get", &openapi3.Operation{}, api.URL+"/v1/", nil, false,
	)(t.Context(), map[string]any{})
	require.NoError(t, err)
	require.Equal(t, "/v1/pets", api.path)

	_, _, err = CreateToolFunctionSwagger(
		http.DefaultClient, "/pets", "get", &openapi2.Operation{}, nil, &openapi2.T{},
		api.URL+"/", nil, false,
	)(t.Context(), map[string]any{})
	require.NoError(t, err)
	require.Equal(t, "/pets", api.path)
}

func TestGetBaseUrlFromSwagger_NoHost_HonorsHTTPSOnlySchemes(t *testing.T) {
	for _, tt := range []struct {
		name, specPath, want string
		schemes              []string
	}{
		{"https only", "http://a.example/spec", "https://a.example/v2", []string{"https"}},
		{"both", "http://a.example/spec", "http://a.example/v2", []string{"https", "http"}},
		{"explicit port", "http://a.example:8080/spec", "http://a.example:8080/v2", []string{"https"}},
		{"no downgrade", "https://a.example/spec", "https://a.example/v2", []string{"http"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			spec := &openapi2.T{BasePath: "/v2", Schemes: tt.schemes}
			require.Equal(t, tt.want, GetBaseUrlFromSwagger(t.Context(), spec, tt.specPath))
		})
	}
}

// 1.32.x までが URL を決められた spec では、同じ URL を使い続ける。決められず、baseURL が無いと
// エラーになっていた spec では、spec を取得したホストと basePath を使う。
func TestGetBaseUrlFromSwagger_NoHost_UsesBasePathOnlyWithoutSpecDirectory(t *testing.T) {
	for _, tt := range []struct{ name, basePath, specPath, want string }{
		{"spec directory", "/v1", "https://example.com:8443/docs/swagger.json", "https://example.com:8443/docs"},
		{"base path", "/v1", "https://example.com:8443/docs/spec", "https://example.com:8443/v1"},
		{"root", "/", "https://example.com/docs/spec", "https://example.com/"},
		{"no leading slash", "v1", "https://example.com/spec", "https://example.com/v1"},
		{"no base path", "", "https://example.com/docs/swagger.json", "https://example.com/docs"},
		{"spec file", "/v1", "./swagger.json", ""},
		{"nothing to use", "", "https://example.com/spec", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			spec := &openapi2.T{BasePath: tt.basePath}
			require.Equal(t, tt.want, GetBaseUrlFromSwagger(t.Context(), spec, tt.specPath))
		})
	}
}
