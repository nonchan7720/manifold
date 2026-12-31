package oastomcptool

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi2"
	"github.com/getkin/kin-openapi/openapi3"
	"github.com/stretchr/testify/require"
)

// recordingAPI は、届いたリクエストのパス・Content-Type・ボディを記録するサーバー。
type recordingAPI struct {
	*httptest.Server
	path, query, contentType, body string
}

func newRecordingAPI(t *testing.T) *recordingAPI {
	t.Helper()
	t.Setenv("TEST", "true")
	rec := &recordingAPI{}
	rec.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		rec.path, rec.query = r.URL.Path, r.URL.RawQuery
		rec.contentType, rec.body = r.Header.Get("Content-Type"), string(body)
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

// oneOf / anyOf が配列しか許さないボディも、引数に載せない。自分を参照していても止まる。
func TestBuildInputSchema_JSONSuffixBody_OneOfAnyOf(t *testing.T) {
	array := openapi3.NewArraySchema().WithItems(openapi3.NewObjectSchema())
	object := openapi3.NewObjectSchema()
	cyclic := openapi3.NewSchema()
	cyclic.OneOf = openapi3.SchemaRefs{{Value: cyclic}, {Value: array}}
	for _, tt := range []struct {
		name   string
		schema *openapi3.Schema
		want   bool
	}{
		{"arrays only in oneOf", openapi3.NewOneOfSchema(array), false},
		{"arrays only in anyOf", openapi3.NewAnyOfSchema(array, openapi3.NewStringSchema()), false},
		{"nested", openapi3.NewOneOfSchema(openapi3.NewAnyOfSchema(array)), false},
		{"in allOf", openapi3.NewAllOfSchema(openapi3.NewOneOfSchema(array)), false},
		{"object in oneOf", openapi3.NewOneOfSchema(array, object), true},
		{"same object in both", &openapi3.Schema{
			OneOf: openapi3.SchemaRefs{{Value: object}},
			AnyOf: openapi3.SchemaRefs{{Value: array}, {Value: object}},
		}, true},
		{"no type", openapi3.NewSchema(), true},
		{"cyclic", cyclic, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			op := requestBodyOperation("application/vnd.api+json")
			op.RequestBody.Value.Content["application/vnd.api+json"].Schema = tt.schema.NewRef()
			schema, _ := BuildInputSchemaLimited(op)
			if tt.want {
				require.Contains(t, schema["properties"], "body")
			} else {
				require.Empty(t, schema["properties"])
			}
		})
	}
}

// スキーマの無い JSON は引数に載せられないので、input schema と同じく、送るときもフォームを選ぶ。
func TestCreateToolFunction_RequestBody_SkipsMediaTypeWithoutSchema(t *testing.T) {
	api := newRecordingAPI(t)
	op := requestBodyOperation(
		"application/vnd.api+json", "application/x-www-form-urlencoded; charset=utf-8",
	)
	op.RequestBody.Value.Content["application/vnd.api+json"].Schema = nil
	schema, _ := BuildInputSchemaLimited(op)
	require.Contains(t, schema["properties"], "p1")
	_, _, err := CreateToolFunction(
		http.DefaultClient, "/x", "post", op, api.URL, nil, false,
	)(t.Context(), map[string]any{"p1": "v"})
	require.NoError(t, err)
	require.Equal(t, "p1=v", api.body)
}

// 引数の名前がパラメータとぶつかるときは、1.32.x までが読まなかったボディは読まない。読んでいたボディは、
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
		{"form field", "multipart/form-data; charset=utf-8", param("p0"), false},
		{"plain form field", "multipart/form-data", param("p0"), true},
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
		{"explicit port", "http://a.example:8080/spec", "", []string{"https"}},
		{"explicit port with http", "http://a.example:8080/spec", "http://a.example:8080/v2", []string{"https", "http"}},
		{"no downgrade", "https://a.example/spec", "https://a.example/v2", []string{"http"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			spec := &openapi2.T{BasePath: "/v2", Schemes: tt.schemes}
			require.Equal(t, tt.want, GetBaseUrlFromSwagger(t.Context(), spec, tt.specPath))
		})
	}
}

// basePath が spec のディレクトリと合わないときだけ警告する。
func TestGetBaseUrlFromSwagger_NoHost_WarnsOnlyWhenBasePathDiffers(t *testing.T) {
	for _, tt := range []struct {
		name, basePath, specPath string
		want                     bool
	}{
		{"same", "/v1/", "http://a.example:8080/v1/swagger.json", false},
		{"root", "/", "https://a.example/swagger.json", false},
		{"no base path", "", "https://a.example/docs/swagger.json", false},
		{"different", "/v1", "http://a.example:8080/docs/swagger.json", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var logs bytes.Buffer
			previous := slog.Default()
			t.Cleanup(func() { slog.SetDefault(previous) })
			slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
			spec := &openapi2.T{BasePath: tt.basePath, Schemes: []string{"https"}}
			GetBaseUrlFromSwagger(t.Context(), spec, tt.specPath)
			require.Equal(t, tt.want, strings.Contains(logs.String(), "level=WARN"))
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

// スキーマの無いメディアタイプは、ツールの引数に載せられない。スキーマのあるものが別にあれば、引数に
// 載せるのも、送るのも、そちらにする。
func TestRequestBody_SkipsMediaTypeWithoutSchema(t *testing.T) {
	const (
		jsonType  = "application/json"
		urlType   = "application/x-www-form-urlencoded"
		multiType = "multipart/form-data"
	)
	form := map[string]any{"p0": "v"}
	for _, tt := range []struct {
		name       string
		withSchema string
		noSchema   []string
		input      map[string]any
		wantProp   string
		wantType   string
		wantBody   string
	}{
		{"json without schema and urlencoded", urlType, []string{jsonType}, form, "p0", urlType, "p0=v"},
		{"json without schema and multipart", multiType, []string{jsonType}, form, "p0", multiType, `name="p0"`},
		{"urlencoded without schema and multipart", multiType, []string{urlType}, form, "p0", multiType, `name="p0"`},
		{"only multipart has a schema", multiType, []string{jsonType, urlType}, form, "p0", multiType, `name="p0"`},
		{
			"forms without schema and json", jsonType, []string{urlType, multiType},
			map[string]any{"body": form}, "body", jsonType, `{"p0":"v"}`,
		},
		{
			// 引数の一覧には出ないが、渡された body は送る。
			"only json without schema", "", []string{jsonType},
			map[string]any{"body": form}, "", jsonType, `{"p0":"v"}`,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var mediaTypes []string
			if tt.withSchema != "" {
				mediaTypes = append(mediaTypes, tt.withSchema)
			}
			op := requestBodyOperation(mediaTypes...)
			for _, mediaType := range tt.noSchema {
				op.RequestBody.Value.Content[mediaType] = &openapi3.MediaType{}
			}

			properties, _ := BuildInputSchema(op)["properties"].(map[string]any)
			if tt.wantProp == "" {
				require.Empty(t, properties)
			} else {
				require.Len(t, properties, 1)
				require.Contains(t, properties, tt.wantProp)
			}

			api := newRecordingAPI(t)
			_, _, err := CreateToolFunction(
				http.DefaultClient, "/x", "post", op, api.URL, nil, false,
			)(t.Context(), tt.input)
			require.NoError(t, err)
			gotType, _, _ := strings.Cut(api.contentType, ";")
			require.Equal(t, tt.wantType, gotType)
			require.Contains(t, api.body, tt.wantBody)
		})
	}
}

// GET / DELETE では、値を 1 つも渡さなければ、空の multipart も Content-Type も送らない。
func TestCreateToolFunction_Multipart_NoValues(t *testing.T) {
	const multiType = "multipart/form-data"
	withJSON := requestBodyOperation(multiType)
	withJSON.RequestBody.Value.Content["application/json"] = &openapi3.MediaType{}
	// Swagger 2.x が multipart で送るのは、ファイルのパラメータがあるとき。
	swagger := &openapi2.Operation{Parameters: []*openapi2.Parameter{
		{Name: "p0", In: "formData", Type: &openapi3.Types{"string"}},
		{Name: "f0", In: "formData", Type: &openapi3.Types{"file"}},
	}}
	builders := map[string]func(method, baseURL string) ToolFunc{
		"openapi": func(method, baseURL string) ToolFunc {
			return CreateToolFunction(
				http.DefaultClient,
				"/x",
				method,
				requestBodyOperation(multiType),
				baseURL,
				nil,
				false,
			)
		},
		"openapi with a schemaless json": func(method, baseURL string) ToolFunc {
			return CreateToolFunction(
				http.DefaultClient,
				"/x",
				method,
				withJSON,
				baseURL,
				nil,
				false,
			)
		},
		"swagger": func(method, baseURL string) ToolFunc {
			return CreateToolFunctionSwagger(
				http.DefaultClient, "/x", method, swagger, nil, &openapi2.T{}, baseURL, nil, false,
			)
		},
	}
	for name, build := range builders {
		for _, method := range []string{"get", "delete"} {
			t.Run(name+" "+method, func(t *testing.T) {
				api := newRecordingAPI(t)
				call := build(method, api.URL)
				for _, input := range []map[string]any{
					{}, {"p0": nil}, {"p0": ""}, {"p0": []any{}}, {"p0": []any{"", nil}},
					{"p0": map[string]any{}}, {"p0": map[string]any{"child": []any{}}},
				} {
					_, _, err := call(t.Context(), input)
					require.NoError(t, err)
					require.Empty(t, api.contentType, "%v", input)
					require.Empty(t, api.body, "%v", input)
				}
				for _, value := range []any{"v", false, 0} {
					_, _, err := call(t.Context(), map[string]any{"p0": value})
					require.NoError(t, err)
					require.Contains(t, api.contentType, multiType)
					require.Contains(t, api.body, `name="p0"`)
				}
			})
		}
		t.Run(name+" post", func(t *testing.T) {
			api := newRecordingAPI(t)
			_, _, err := build("post", api.URL)(t.Context(), map[string]any{})
			require.NoError(t, err)
			require.Contains(t, api.contentType, multiType)
		})
	}
}

// 空のファイルも 1 つのパートになるので、GET / DELETE でも送る。ファイルの指定が無い配列は送らない。
func TestCreateToolFunction_Multipart_EmptyFileIsAPart(t *testing.T) {
	file := openapi3.NewStringSchema().WithFormat("binary")
	op := multipartOperation(openapi3.NewObjectSchema().
		WithProperty("files", openapi3.NewArraySchema().WithItems(file)).
		WithProperty("nested", openapi3.NewObjectSchema().
			WithProperty("files", openapi3.NewArraySchema().WithItems(file))))
	for _, method := range []string{"get", "delete", "post"} {
		t.Run(method, func(t *testing.T) {
			api := newRecordingAPI(t)
			call := CreateToolFunction(http.DefaultClient, "/x", method, op, api.URL, nil, false)
			for _, tt := range []struct {
				input map[string]any
				want  int
			}{
				{map[string]any{"files": []any{""}}, 1},
				{map[string]any{"files": []any{map[string]any{"text": ""}}}, 1},
				{map[string]any{"nested": map[string]any{"files": []any{"", ""}}}, 2},
				{map[string]any{"files": []any{}}, 0},
				{map[string]any{"nested": map[string]any{"files": []any{}}}, 0},
			} {
				_, _, err := call(t.Context(), tt.input)
				require.NoError(t, err)
				require.Equal(t, tt.want, strings.Count(api.body, "filename="), "%v", tt.input)
				if tt.want == 0 && method != "post" {
					require.Empty(t, api.contentType, "%v", tt.input)
					require.Empty(t, api.body, "%v", tt.input)
				}
			}
		})
	}
}

// 同じ名前の query パラメータとフォームのフィールドは、ツールの引数が 1 つになり、値を両方に送る。
// スキーマの無い application/json が併記されていても変わらない。
func TestCreateToolFunction_FormFieldNamedLikeQueryParameter(t *testing.T) {
	for _, schemalessJSON := range []bool{false, true} {
		op := requestBodyOperation("application/x-www-form-urlencoded")
		op.Parameters = openapi3.Parameters{{
			Value: openapi3.NewQueryParameter("p0").WithSchema(openapi3.NewStringSchema()),
		}}
		if schemalessJSON {
			op.RequestBody.Value.Content["application/json"] = &openapi3.MediaType{}
		}
		api := newRecordingAPI(t)
		_, _, err := CreateToolFunction(http.DefaultClient, "/x", "post", op, api.URL, nil, false)(
			t.Context(), map[string]any{"p0": "v"},
		)
		require.NoError(t, err)
		require.Equal(t, "p0=v", api.query)
		require.Equal(t, "p0=v", api.body)
	}
}
