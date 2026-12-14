package oastomcptool

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/stretchr/testify/require"
)

// mixedFileSchemas は、ファイルとファイル以外（object）の両方をとりうる要素
// （oneOf[object, file]）と、それを要素に持つ配列を返す。
func mixedFileSchemas() (elem, array *openapi3.Schema) {
	file := &openapi3.Schema{Type: &openapi3.Types{"string"}, Format: "binary"}
	object := &openapi3.Schema{
		Type: &openapi3.Types{"object"},
		Properties: openapi3.Schemas{
			"kind": {Value: &openapi3.Schema{Type: &openapi3.Types{"string"}}},
		},
	}
	elem = &openapi3.Schema{OneOf: openapi3.SchemaRefs{{Value: object}, {Value: file}}}
	array = &openapi3.Schema{
		Type:  &openapi3.Types{"array"},
		Items: &openapi3.SchemaRef{Value: elem},
	}
	return elem, array
}

func TestNewFormParameter_FileMixed(t *testing.T) {
	file := &openapi3.Schema{Type: &openapi3.Types{"string"}, Format: "binary"}
	elem, array := mixedFileSchemas()
	arrayOf := func(items *openapi3.Schema) *openapi3.Schema {
		return &openapi3.Schema{
			Type:  &openapi3.Types{"array"},
			Items: &openapi3.SchemaRef{Value: items},
		}
	}

	for name, tc := range map[string]struct {
		schema    *openapi3.Schema
		wantFile  bool
		wantMixed bool
	}{
		"file":                       {schema: file, wantFile: true},
		"array of files":             {schema: arrayOf(file), wantFile: true},
		"oneOf only files":           {schema: &openapi3.Schema{OneOf: openapi3.SchemaRefs{{Value: file}, {Value: file}}}, wantFile: true},
		"array of oneOf only files":  {schema: arrayOf(&openapi3.Schema{OneOf: openapi3.SchemaRefs{{Value: file}, {Value: file}}}), wantFile: true},
		"oneOf object and file":      {schema: elem, wantFile: true, wantMixed: true},
		"array of oneOf object/file": {schema: array, wantFile: true, wantMixed: true},
		"array of anyOf object/file": {
			schema:    arrayOf(&openapi3.Schema{AnyOf: elem.OneOf}),
			wantFile:  true,
			wantMixed: true,
		},
		"array of oneOf with nested mixed": {
			schema:    arrayOf(&openapi3.Schema{OneOf: openapi3.SchemaRefs{{Value: elem}}}),
			wantFile:  true,
			wantMixed: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			fp := newFormParameter(tc.schema)
			require.Equal(t, tc.wantFile, fp.isFile)
			require.Equal(t, tc.wantMixed, fp.fileMixed)
		})
	}
}

func TestLooksLikeFileValue(t *testing.T) {
	for name, tc := range map[string]struct {
		value any
		want  bool
	}{
		"base64 string":           {value: "aGVsbG8=", want: true},
		"url string":              {value: "https://example.com/a.png", want: true},
		"base64 object":           {value: map[string]any{"base64": "aGVsbG8="}, want: true},
		"url object with name":    {value: map[string]any{"url": "https://example.com/a", "filename": "a.png", "contentType": "image/png"}, want: true},
		"text object":             {value: map[string]any{"text": "hello"}, want: true},
		"content object":          {value: map[string]any{"content": "aGVsbG8="}, want: true},
		"filename only":           {value: map[string]any{"filename": "a.png"}, want: false},
		"other object":            {value: map[string]any{"kind": "x"}, want: false},
		"source and other fields": {value: map[string]any{"url": "https://example.com/a", "kind": "x"}, want: false},
		"number":                  {value: float64(1), want: false},
		"nil":                     {value: nil, want: false},
	} {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, tc.want, looksLikeFileValue(tc.value))
		})
	}
}

// 要素が oneOf[object, file] の配列では、object の要素はそのまま送り、ファイルの形の要素だけを
// ファイルとして解決する。
func TestCreateToolFunction_JSONBody_ArrayOfMixedFileItems(t *testing.T) {
	_, array := mixedFileSchemas()
	var captured map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, json.NewDecoder(r.Body).Decode(&captured))
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{}`)) //nolint: errcheck
	}))
	defer srv.Close()

	op := jsonOperation(&openapi3.Schema{
		Type:       &openapi3.Types{"object"},
		Properties: openapi3.Schemas{"list": {Value: array}},
	})
	fn := CreateToolFunction(http.DefaultClient, "/upload", "post", op, srv.URL, nil, false)
	hello := base64.StdEncoding.EncodeToString([]byte("hello"))
	_, _, err := fn(context.Background(), map[string]any{
		"body": map[string]any{
			"list": []any{
				map[string]any{"kind": "x"},
				hello,
				map[string]any{"text": "world"},
			},
		},
	})
	require.NoError(t, err)
	require.Equal(t, []any{
		map[string]any{"kind": "x"},
		hello,
		base64.StdEncoding.EncodeToString([]byte("world")),
	}, captured["list"])
}

// oneOf[object, file] の単一の値も、object ならそのまま送る。
func TestCreateToolFunction_JSONBody_MixedFileValue_ObjectIsNotFile(t *testing.T) {
	elem, _ := mixedFileSchemas()
	var captured map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, json.NewDecoder(r.Body).Decode(&captured))
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{}`)) //nolint: errcheck
	}))
	defer srv.Close()

	op := jsonOperation(&openapi3.Schema{
		Type:       &openapi3.Types{"object"},
		Properties: openapi3.Schemas{"item": {Value: elem}},
	})
	fn := CreateToolFunction(http.DefaultClient, "/upload", "post", op, srv.URL, nil, false)
	_, _, err := fn(context.Background(), map[string]any{
		"body": map[string]any{"item": map[string]any{"kind": "x"}},
	})
	require.NoError(t, err)
	require.Equal(t, map[string]any{"kind": "x"}, captured["item"])

	_, _, err = fn(context.Background(), map[string]any{
		"body": map[string]any{"item": map[string]any{"text": "hello"}},
	})
	require.NoError(t, err)
	require.Equal(t, base64.StdEncoding.EncodeToString([]byte("hello")), captured["item"])
}

// multipart では、ファイルの要素はファイルのパートとして、object の要素はブラケット記法の
// フィールドとして送る。
func TestCreateToolFunction_Multipart_ArrayOfMixedFileItems(t *testing.T) {
	_, array := mixedFileSchemas()
	var (
		values map[string][]string
		files  []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, r.ParseMultipartForm(1<<20))
		values = r.MultipartForm.Value
		for _, fh := range r.MultipartForm.File["list"] {
			f, err := fh.Open()
			require.NoError(t, err)
			b, err := io.ReadAll(f)
			require.NoError(t, err)
			require.NoError(t, f.Close())
			files = append(files, string(b))
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{}`)) //nolint: errcheck
	}))
	defer srv.Close()

	op := multipartOperation(&openapi3.Schema{
		Type:       &openapi3.Types{"object"},
		Properties: openapi3.Schemas{"list": {Value: array}},
	})
	fn := CreateToolFunction(http.DefaultClient, "/upload", "post", op, srv.URL, nil, false)
	_, _, err := fn(context.Background(), map[string]any{
		"list": []any{
			map[string]any{"kind": "x"},
			base64.StdEncoding.EncodeToString([]byte("hello")),
		},
	})
	require.NoError(t, err)
	require.Equal(t, []string{"x"}, values["list[0][kind]"])
	require.Equal(t, []string{"hello"}, files)
}

// urlencoded でも、object の要素はブラケット記法のフィールドとして送る。
func TestCreateToolFunction_FormURLEncoded_ArrayOfMixedFileItems(t *testing.T) {
	_, array := mixedFileSchemas()
	var captured url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, r.ParseForm())
		captured = r.PostForm
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{}`)) //nolint: errcheck
	}))
	defer srv.Close()

	op := urlencodedOperation(&openapi3.Schema{
		Type:       &openapi3.Types{"object"},
		Properties: openapi3.Schemas{"list": {Value: array}},
	})
	fn := CreateToolFunction(http.DefaultClient, "/upload", "post", op, srv.URL, nil, false)
	_, _, err := fn(context.Background(), map[string]any{
		"list": []any{
			map[string]any{"kind": "x"},
			base64.StdEncoding.EncodeToString([]byte("hello")),
		},
	})
	require.NoError(t, err)
	require.Equal(t, []string{"x"}, captured["list[0][kind]"])
	require.Equal(t, []string{"hello"}, captured["list"])
}

// fileOrFileArrayItems は、要素が oneOf[file, array[file]] の配列を返す。
func fileOrFileArrayItems() *openapi3.Schema {
	file := &openapi3.Schema{Type: &openapi3.Types{"string"}, Format: "binary"}
	files := &openapi3.Schema{
		Type:  &openapi3.Types{"array"},
		Items: &openapi3.SchemaRef{Value: file},
	}
	return &openapi3.Schema{
		Type: &openapi3.Types{"array"},
		Items: &openapi3.SchemaRef{
			Value: &openapi3.Schema{OneOf: openapi3.SchemaRefs{{Value: file}, {Value: files}}},
		},
	}
}

// 要素が oneOf[file, array[file]] の配列では、配列のブランチの要素も、その中のファイルとして
// 解決する（配列のブランチでファイルの判定を失わない）。
func TestCreateToolFunction_JSONBody_ArrayOfFileOrFileArrayItems(t *testing.T) {
	var captured map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, json.NewDecoder(r.Body).Decode(&captured))
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{}`)) //nolint: errcheck
	}))
	defer srv.Close()

	op := jsonOperation(&openapi3.Schema{
		Type:       &openapi3.Types{"object"},
		Properties: openapi3.Schemas{"list": {Value: fileOrFileArrayItems()}},
	})
	fn := CreateToolFunction(http.DefaultClient, "/upload", "post", op, srv.URL, nil, false)
	hello := base64.StdEncoding.EncodeToString([]byte("hello"))
	_, _, err := fn(context.Background(), map[string]any{
		"body": map[string]any{
			"list": []any{[]any{map[string]any{"text": "hello"}}, hello},
		},
	})
	require.NoError(t, err)
	require.Equal(t, []any{[]any{hello}, hello}, captured["list"])

	// 要素がファイルでも配列でもなければ、従来どおりファイルとして解決できずにエラーになる。
	_, _, err = fn(context.Background(), map[string]any{
		"body": map[string]any{"list": []any{map[string]any{"kind": "x"}}},
	})
	require.Error(t, err)
}

func TestCreateToolFunction_Multipart_ArrayOfFileOrFileArrayItems(t *testing.T) {
	files := map[string][]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, r.ParseMultipartForm(1<<20))
		for name, fhs := range r.MultipartForm.File {
			for _, fh := range fhs {
				f, err := fh.Open()
				require.NoError(t, err)
				b, err := io.ReadAll(f)
				require.NoError(t, err)
				require.NoError(t, f.Close())
				files[name] = append(files[name], string(b))
			}
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{}`)) //nolint: errcheck
	}))
	defer srv.Close()

	op := multipartOperation(&openapi3.Schema{
		Type:       &openapi3.Types{"object"},
		Properties: openapi3.Schemas{"list": {Value: fileOrFileArrayItems()}},
	})
	fn := CreateToolFunction(http.DefaultClient, "/upload", "post", op, srv.URL, nil, false)
	_, _, err := fn(context.Background(), map[string]any{
		"list": []any{
			[]any{map[string]any{"text": "inner"}},
			base64.StdEncoding.EncodeToString([]byte("outer")),
		},
	})
	require.NoError(t, err)
	require.Equal(t, map[string][]string{"list[0]": {"inner"}, "list": {"outer"}}, files)
}

// nestedFileOrFileArrayItems は、要素が oneOf[file, array[oneOf[file, array[file]]]] の配列を返す。
func nestedFileOrFileArrayItems() *openapi3.Schema {
	file := &openapi3.Schema{Type: &openapi3.Types{"string"}, Format: "binary"}
	files := &openapi3.Schema{
		Type:  &openapi3.Types{"array"},
		Items: &openapi3.SchemaRef{Value: file},
	}
	inner := &openapi3.Schema{OneOf: openapi3.SchemaRefs{{Value: file}, {Value: files}}}
	innerArray := &openapi3.Schema{
		Type:  &openapi3.Types{"array"},
		Items: &openapi3.SchemaRef{Value: inner},
	}
	return &openapi3.Schema{
		Type: &openapi3.Types{"array"},
		Items: &openapi3.SchemaRef{
			Value: &openapi3.Schema{OneOf: openapi3.SchemaRefs{{Value: file}, {Value: innerArray}}},
		},
	}
}

// 配列のブランチがさらに oneOf の配列を持つ入れ子でも、内側の要素をファイルとして解決する
// （分岐のマージで配列のブランチの要素の判定を失わない）。
func TestCreateToolFunction_JSONBody_NestedFileOrFileArrayItems(t *testing.T) {
	var captured map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, json.NewDecoder(r.Body).Decode(&captured))
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{}`)) //nolint: errcheck
	}))
	defer srv.Close()

	op := jsonOperation(&openapi3.Schema{
		Type:       &openapi3.Types{"object"},
		Properties: openapi3.Schemas{"list": {Value: nestedFileOrFileArrayItems()}},
	})
	fn := CreateToolFunction(http.DefaultClient, "/upload", "post", op, srv.URL, nil, false)
	hello := base64.StdEncoding.EncodeToString([]byte("hello"))
	_, _, err := fn(context.Background(), map[string]any{
		"body": map[string]any{
			"list": []any{
				[]any{[]any{map[string]any{"text": "hello"}}, map[string]any{"text": "hello"}},
				hello,
			},
		},
	})
	require.NoError(t, err)
	require.Equal(t, []any{[]any{[]any{hello}, hello}, hello}, captured["list"])
}

func TestCreateToolFunction_Multipart_NestedFileOrFileArrayItems(t *testing.T) {
	files := map[string][]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, r.ParseMultipartForm(1<<20))
		for name, fhs := range r.MultipartForm.File {
			for _, fh := range fhs {
				f, err := fh.Open()
				require.NoError(t, err)
				b, err := io.ReadAll(f)
				require.NoError(t, err)
				require.NoError(t, f.Close())
				files[name] = append(files[name], string(b))
			}
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{}`)) //nolint: errcheck
	}))
	defer srv.Close()

	op := multipartOperation(&openapi3.Schema{
		Type:       &openapi3.Types{"object"},
		Properties: openapi3.Schemas{"list": {Value: nestedFileOrFileArrayItems()}},
	})
	fn := CreateToolFunction(http.DefaultClient, "/upload", "post", op, srv.URL, nil, false)
	_, _, err := fn(context.Background(), map[string]any{
		"list": []any{
			[]any{[]any{map[string]any{"text": "deep"}}, map[string]any{"text": "middle"}},
			base64.StdEncoding.EncodeToString([]byte("outer")),
		},
	})
	require.NoError(t, err)
	require.Equal(t, map[string][]string{
		"list[0][0]": {"deep"},
		"list[0]":    {"middle"},
		"list":       {"outer"},
	}, files)
}

func TestCreateToolFunction_FormURLEncoded_NestedFileOrFileArrayItems(t *testing.T) {
	var captured url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, r.ParseForm())
		captured = r.PostForm
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{}`)) //nolint: errcheck
	}))
	defer srv.Close()

	op := urlencodedOperation(&openapi3.Schema{
		Type:       &openapi3.Types{"object"},
		Properties: openapi3.Schemas{"list": {Value: nestedFileOrFileArrayItems()}},
	})
	fn := CreateToolFunction(http.DefaultClient, "/upload", "post", op, srv.URL, nil, false)
	_, _, err := fn(context.Background(), map[string]any{
		"list": []any{
			[]any{[]any{map[string]any{"text": "deep"}}, map[string]any{"text": "middle"}},
			base64.StdEncoding.EncodeToString([]byte("outer")),
		},
	})
	require.NoError(t, err)
	require.Equal(t, url.Values{
		"list[0][0]": {"deep"},
		"list[0]":    {"middle"},
		"list":       {"outer"},
	}, captured)
}

// 再帰する oneOf の配列のブランチ（要素が循環で打ち切られる）でも、配列の要素のオブジェクトは
// この位置のプロパティ（ファイルのプロパティを含む）で扱う。
func TestCreateToolFunction_JSONBody_RecursiveFileOrArrayBranch(t *testing.T) {
	var captured map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, json.NewDecoder(r.Body).Decode(&captured))
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{}`)) //nolint: errcheck
	}))
	defer srv.Close()

	file := &openapi3.Schema{Type: &openapi3.Types{"string"}, Format: "binary"}
	object := &openapi3.Schema{
		Type:       &openapi3.Types{"object"},
		Properties: openapi3.Schemas{"doc": {Value: file}},
	}
	value := &openapi3.Schema{}
	value.OneOf = openapi3.SchemaRefs{
		{Value: file},
		{Value: object},
		{Value: &openapi3.Schema{
			Type:  &openapi3.Types{"array"},
			Items: &openapi3.SchemaRef{Value: value},
		}},
	}
	op := jsonOperation(&openapi3.Schema{
		Type:       &openapi3.Types{"object"},
		Properties: openapi3.Schemas{"value": {Value: value}},
	})
	fn := CreateToolFunction(http.DefaultClient, "/upload", "post", op, srv.URL, nil, false)
	hello := base64.StdEncoding.EncodeToString([]byte("hello"))
	_, _, err := fn(context.Background(), map[string]any{
		"body": map[string]any{
			"value": []any{map[string]any{"doc": map[string]any{"text": "hello"}}, hello},
		},
	})
	require.NoError(t, err)
	require.Equal(t, []any{map[string]any{"doc": hello}, hello}, captured["value"])
}

// multiArrayBranchSchema は、配列のブランチが 2 つある
// anyOf[file, array[anyOf[file, object{a: file}]], array[object{b: file}]] を返す。
func multiArrayBranchSchema() *openapi3.Schema {
	file := &openapi3.Schema{Type: &openapi3.Types{"string"}, Format: "binary"}
	withA := &openapi3.Schema{
		Type:       &openapi3.Types{"object"},
		Required:   []string{"a"},
		Properties: openapi3.Schemas{"a": {Value: file}},
	}
	withB := &openapi3.Schema{
		Type:       &openapi3.Types{"object"},
		Required:   []string{"b"},
		Properties: openapi3.Schemas{"b": {Value: file}},
	}
	return &openapi3.Schema{AnyOf: openapi3.SchemaRefs{
		{Value: file},
		{Value: &openapi3.Schema{
			Type: &openapi3.Types{"array"},
			Items: &openapi3.SchemaRef{Value: &openapi3.Schema{
				AnyOf: openapi3.SchemaRefs{{Value: file}, {Value: withA}},
			}},
		}},
		{Value: &openapi3.Schema{
			Type:  &openapi3.Types{"array"},
			Items: &openapi3.SchemaRef{Value: withB},
		}},
	}}
}

// 配列のブランチが複数あれば、どのブランチの要素のプロパティでもファイルとして解決する
// （最初の配列のブランチの要素だけで扱わない）。
func TestCreateToolFunction_JSONBody_MultipleArrayBranches(t *testing.T) {
	var captured map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, json.NewDecoder(r.Body).Decode(&captured))
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{}`)) //nolint: errcheck
	}))
	defer srv.Close()

	op := jsonOperation(&openapi3.Schema{
		Type:       &openapi3.Types{"object"},
		Properties: openapi3.Schemas{"value": {Value: multiArrayBranchSchema()}},
	})
	fn := CreateToolFunction(http.DefaultClient, "/upload", "post", op, srv.URL, nil, false)
	hello := base64.StdEncoding.EncodeToString([]byte("hello"))
	_, _, err := fn(context.Background(), map[string]any{
		"body": map[string]any{
			"value": []any{
				map[string]any{"b": map[string]any{"text": "hello"}},
				map[string]any{"a": map[string]any{"text": "hello"}},
			},
		},
	})
	require.NoError(t, err)
	require.Equal(t, []any{
		map[string]any{"b": hello},
		map[string]any{"a": hello},
	}, captured["value"])
}

func TestCreateToolFunction_Multipart_MultipleArrayBranches(t *testing.T) {
	files := map[string][]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, r.ParseMultipartForm(1<<20))
		for name, fhs := range r.MultipartForm.File {
			for _, fh := range fhs {
				f, err := fh.Open()
				require.NoError(t, err)
				b, err := io.ReadAll(f)
				require.NoError(t, err)
				require.NoError(t, f.Close())
				files[name] = append(files[name], string(b))
			}
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{}`)) //nolint: errcheck
	}))
	defer srv.Close()

	op := multipartOperation(&openapi3.Schema{
		Type:       &openapi3.Types{"object"},
		Properties: openapi3.Schemas{"value": {Value: multiArrayBranchSchema()}},
	})
	fn := CreateToolFunction(http.DefaultClient, "/upload", "post", op, srv.URL, nil, false)
	_, _, err := fn(context.Background(), map[string]any{
		"value": []any{
			map[string]any{"b": map[string]any{"text": "bee"}},
			map[string]any{"a": map[string]any{"text": "ay"}},
		},
	})
	require.NoError(t, err)
	require.Equal(t, map[string][]string{
		"value[0][b]": {"bee"},
		"value[1][a]": {"ay"},
	}, files)
}

// indirectArrayBranchSchemas は、配列のブランチを入れ子の anyOf を介して持つ
// anyOf[file, anyOf[file, array[anyOf[file, array[file]]]]] と、配列のブランチが 2 つあり、
// 一方の要素が入れ子の配列をとる anyOf[file, array[anyOf[file, array[file]]], array[object{b: file}]]
// を返す。
func indirectArrayBranchSchemas() (indirect, multi *openapi3.Schema) {
	file := &openapi3.Schema{Type: &openapi3.Types{"string"}, Format: "binary"}
	files := &openapi3.Schema{
		Type:  &openapi3.Types{"array"},
		Items: &openapi3.SchemaRef{Value: file},
	}
	fileOrFiles := &openapi3.Schema{AnyOf: openapi3.SchemaRefs{{Value: file}, {Value: files}}}
	arrayOfFileOrFiles := &openapi3.Schema{
		Type:  &openapi3.Types{"array"},
		Items: &openapi3.SchemaRef{Value: fileOrFiles},
	}
	inner := &openapi3.Schema{
		AnyOf: openapi3.SchemaRefs{{Value: file}, {Value: arrayOfFileOrFiles}},
	}
	indirect = &openapi3.Schema{AnyOf: openapi3.SchemaRefs{{Value: file}, {Value: inner}}}
	withB := &openapi3.Schema{
		Type:       &openapi3.Types{"object"},
		Required:   []string{"b"},
		Properties: openapi3.Schemas{"b": {Value: file}},
	}
	multi = &openapi3.Schema{AnyOf: openapi3.SchemaRefs{
		{Value: file},
		{Value: arrayOfFileOrFiles},
		{Value: &openapi3.Schema{
			Type:  &openapi3.Types{"array"},
			Items: &openapi3.SchemaRef{Value: withB},
		}},
	}}
	return indirect, multi
}

// 配列のブランチが入れ子の anyOf を介していても、配列のブランチが複数あっても、入れ子の配列の
// 中のファイルとほかのブランチのプロパティを、どちらもファイルとして解決する。
func TestCreateToolFunction_JSONBody_IndirectAndMultipleArrayBranches(t *testing.T) {
	indirect, multi := indirectArrayBranchSchemas()
	hello := base64.StdEncoding.EncodeToString([]byte("hello"))
	for name, tc := range map[string]struct {
		schema *openapi3.Schema
		value  []any
		want   []any
	}{
		"indirect": {
			schema: indirect,
			value:  []any{[]any{map[string]any{"text": "hello"}}},
			want:   []any{[]any{hello}},
		},
		"multiple": {
			schema: multi,
			value: []any{
				[]any{map[string]any{"text": "hello"}},
				map[string]any{"b": map[string]any{"text": "hello"}},
			},
			want: []any{[]any{hello}, map[string]any{"b": hello}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			var captured map[string]any
			srv := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					require.NoError(t, json.NewDecoder(r.Body).Decode(&captured))
					w.WriteHeader(http.StatusOK)
					w.Write([]byte(`{}`)) //nolint: errcheck
				}),
			)
			defer srv.Close()

			op := jsonOperation(&openapi3.Schema{
				Type:       &openapi3.Types{"object"},
				Properties: openapi3.Schemas{"value": {Value: tc.schema}},
			})
			fn := CreateToolFunction(http.DefaultClient, "/upload", "post", op, srv.URL, nil, false)
			_, _, err := fn(context.Background(), map[string]any{
				"body": map[string]any{"value": tc.value},
			})
			require.NoError(t, err)
			require.Equal(t, tc.want, captured["value"])
		})
	}
}

func TestCreateToolFunction_FormURLEncoded_IndirectAndMultipleArrayBranches(t *testing.T) {
	indirect, multi := indirectArrayBranchSchemas()
	for name, tc := range map[string]struct {
		schema *openapi3.Schema
		value  []any
		want   url.Values
	}{
		"indirect": {
			schema: indirect,
			value:  []any{[]any{map[string]any{"text": "deep"}}},
			want:   url.Values{"value[0]": {"deep"}},
		},
		"multiple": {
			schema: multi,
			value: []any{
				[]any{map[string]any{"text": "deep"}},
				map[string]any{"b": map[string]any{"text": "bee"}},
			},
			want: url.Values{"value[0]": {"deep"}, "value[1][b]": {"bee"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			var captured url.Values
			srv := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					require.NoError(t, r.ParseForm())
					captured = r.PostForm
					w.WriteHeader(http.StatusOK)
					w.Write([]byte(`{}`)) //nolint: errcheck
				}),
			)
			defer srv.Close()

			op := urlencodedOperation(&openapi3.Schema{
				Type:       &openapi3.Types{"object"},
				Properties: openapi3.Schemas{"value": {Value: tc.schema}},
			})
			fn := CreateToolFunction(http.DefaultClient, "/upload", "post", op, srv.URL, nil, false)
			_, _, err := fn(context.Background(), map[string]any{"value": tc.value})
			require.NoError(t, err)
			require.Equal(t, tc.want, captured)
		})
	}
}

// postJSONValue は、body.value に value を渡して JSON ボディの value を返す。
func postJSONValue(t *testing.T, schema *openapi3.Schema, value any) any {
	t.Helper()
	var captured map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, json.NewDecoder(r.Body).Decode(&captured))
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{}`)) //nolint: errcheck
	}))
	defer srv.Close()

	op := jsonOperation(&openapi3.Schema{
		Type:       &openapi3.Types{"object"},
		Properties: openapi3.Schemas{"value": {Value: schema}},
	})
	fn := CreateToolFunction(http.DefaultClient, "/upload", "post", op, srv.URL, nil, false)
	_, _, err := fn(context.Background(), map[string]any{
		"body": map[string]any{"value": value},
	})
	require.NoError(t, err)
	return captured["value"]
}

// 配列の要素が判別子つきの oneOf のブランチが複数あれば、同じ判別子の値のブランチの
// プロパティも併合して扱う（先頭のブランチの判別子だけで扱わない）。
func TestCreateToolFunction_JSONBody_ArrayBranchesWithSameDiscriminator(t *testing.T) {
	file := &openapi3.Schema{Type: &openapi3.Types{"string"}, Format: "binary"}
	cat := func(prop string) *openapi3.Schema {
		return &openapi3.Schema{
			Type: &openapi3.Types{"object"},
			Properties: openapi3.Schemas{
				"kind": {
					Value: &openapi3.Schema{Type: &openapi3.Types{"string"}, Enum: []any{"cat"}},
				},
				prop: {Value: file},
			},
		}
	}
	pets := func(prop string) *openapi3.Schema {
		return &openapi3.Schema{
			Type: &openapi3.Types{"array"},
			Items: &openapi3.SchemaRef{Value: &openapi3.Schema{
				OneOf:         openapi3.SchemaRefs{{Value: cat(prop)}},
				Discriminator: &openapi3.Discriminator{PropertyName: "kind"},
			}},
		}
	}
	schema := &openapi3.Schema{AnyOf: openapi3.SchemaRefs{
		{Value: file}, {Value: pets("a")}, {Value: pets("c")},
	}}
	hello := base64.StdEncoding.EncodeToString([]byte("hello"))
	got := postJSONValue(t, schema, []any{
		map[string]any{"kind": "cat", "a": map[string]any{"text": "hello"}},
		map[string]any{"kind": "cat", "c": map[string]any{"text": "hello"}},
	})
	require.Equal(t, []any{
		map[string]any{"kind": "cat", "a": hello},
		map[string]any{"kind": "cat", "c": hello},
	}, got)
}

// discriminatedPets は、要素が判別子 disc つきの oneOf[object{disc: enum[value], prop: file}]
// の配列を返す。
func discriminatedPets(disc, value, prop string) *openapi3.Schema {
	file := &openapi3.Schema{Type: &openapi3.Types{"string"}, Format: "binary"}
	return &openapi3.Schema{
		Type: &openapi3.Types{"array"},
		Items: &openapi3.SchemaRef{Value: &openapi3.Schema{
			OneOf: openapi3.SchemaRefs{{Value: &openapi3.Schema{
				Type: &openapi3.Types{"object"},
				Properties: openapi3.Schemas{
					disc: {
						Value: &openapi3.Schema{
							Type: &openapi3.Types{"string"},
							Enum: []any{value},
						},
					},
					prop: {Value: file},
				},
				Required: []string{disc, prop},
			}}},
			Discriminator: &openapi3.Discriminator{PropertyName: disc},
		}},
	}
}

// 判別子つきの配列のブランチと、判別子の無いオブジェクトの配列のブランチがあれば、判別子では
// 選ばず、この位置で併合したプロパティで扱う（判別子の無い側のプロパティのファイル判定を
// 失わない）。ブランチの順序によらない。
func TestCreateToolFunction_JSONBody_ArrayBranchesWithAndWithoutDiscriminator(t *testing.T) {
	file := &openapi3.Schema{Type: &openapi3.Types{"string"}, Format: "binary"}
	plain := &openapi3.Schema{
		Type: &openapi3.Types{"array"},
		Items: &openapi3.SchemaRef{Value: &openapi3.Schema{
			Type:       &openapi3.Types{"object"},
			Properties: openapi3.Schemas{"b": {Value: file}},
			Required:   []string{"b"},
		}},
	}
	hello := base64.StdEncoding.EncodeToString([]byte("hello"))
	for name, branches := range map[string]openapi3.SchemaRefs{
		"discriminated first": {{Value: file}, {Value: discriminatedPets("kind", "x", "a")}, {Value: plain}},
		"plain first":         {{Value: file}, {Value: plain}, {Value: discriminatedPets("kind", "x", "a")}},
	} {
		t.Run(name, func(t *testing.T) {
			got := postJSONValue(t, &openapi3.Schema{AnyOf: branches}, []any{
				map[string]any{"kind": "x", "b": map[string]any{"text": "hello"}},
				map[string]any{"kind": "x", "a": map[string]any{"text": "hello"}},
			})
			require.Equal(t, []any{
				map[string]any{"kind": "x", "b": hello},
				map[string]any{"kind": "x", "a": hello},
			}, got)
		})
	}
}

// 判別子の無い側がプロパティを持たない（文字列の配列など）なら、判別子で選んでも失う情報が
// 無いので、判別子で選ぶ（同じ名前のプロパティが、判別子の値によってファイルかどうか違っても
// 正しく扱う）。
func TestCreateToolFunction_JSONBody_DiscriminatorKeptWithScalarArrayBranch(t *testing.T) {
	file := &openapi3.Schema{Type: &openapi3.Types{"string"}, Format: "binary"}
	branch := func(value string, p *openapi3.Schema) *openapi3.SchemaRef {
		return &openapi3.SchemaRef{Value: &openapi3.Schema{
			Type: &openapi3.Types{"object"},
			Properties: openapi3.Schemas{
				"kind": {
					Value: &openapi3.Schema{Type: &openapi3.Types{"string"}, Enum: []any{value}},
				},
				"p": {Value: p},
			},
		}}
	}
	text := &openapi3.Schema{
		Type: &openapi3.Types{"object"},
		Properties: openapi3.Schemas{
			"text": {Value: &openapi3.Schema{Type: &openapi3.Types{"string"}}},
		},
	}
	pets := &openapi3.Schema{
		Type: &openapi3.Types{"array"},
		Items: &openapi3.SchemaRef{Value: &openapi3.Schema{
			OneOf:         openapi3.SchemaRefs{branch("x", file), branch("y", text)},
			Discriminator: &openapi3.Discriminator{PropertyName: "kind"},
		}},
	}
	strs := &openapi3.Schema{
		Type:  &openapi3.Types{"array"},
		Items: &openapi3.SchemaRef{Value: &openapi3.Schema{Type: &openapi3.Types{"string"}}},
	}
	schema := &openapi3.Schema{
		AnyOf: openapi3.SchemaRefs{{Value: file}, {Value: pets}, {Value: strs}},
	}
	hello := base64.StdEncoding.EncodeToString([]byte("hello"))
	got := postJSONValue(t, schema, []any{
		map[string]any{"kind": "x", "p": map[string]any{"text": "hello"}},
		map[string]any{"kind": "y", "p": map[string]any{"text": "hello"}},
	})
	require.Equal(t, []any{
		map[string]any{"kind": "x", "p": hello},
		map[string]any{"kind": "y", "p": map[string]any{"text": "hello"}},
	}, got)
}

// 判別子で選べない位置で、同じ名前のプロパティがブランチによってファイルかどうか違うなら、
// 併合したプロパティでも、ファイルの形の値はファイルとして扱う（後のブランチで上書きしない）。
func TestCreateToolFunction_JSONBody_AmbiguousDiscriminatorKeepsSameNamedFileProperty(
	t *testing.T,
) {
	file := &openapi3.Schema{Type: &openapi3.Types{"string"}, Format: "binary"}
	branch := func(value string, p *openapi3.Schema) *openapi3.SchemaRef {
		return &openapi3.SchemaRef{Value: &openapi3.Schema{
			Type: &openapi3.Types{"object"},
			Properties: openapi3.Schemas{
				"kind": {
					Value: &openapi3.Schema{Type: &openapi3.Types{"string"}, Enum: []any{value}},
				},
				"p": {Value: p},
			},
		}}
	}
	text := &openapi3.Schema{
		Type: &openapi3.Types{"object"},
		Properties: openapi3.Schemas{
			"text": {Value: &openapi3.Schema{Type: &openapi3.Types{"string"}}},
		},
	}
	pets := &openapi3.Schema{
		Type: &openapi3.Types{"array"},
		Items: &openapi3.SchemaRef{Value: &openapi3.Schema{
			OneOf:         openapi3.SchemaRefs{branch("x", file), branch("y", text)},
			Discriminator: &openapi3.Discriminator{PropertyName: "kind"},
		}},
	}
	plain := &openapi3.Schema{
		Type: &openapi3.Types{"array"},
		Items: &openapi3.SchemaRef{Value: &openapi3.Schema{
			Type:       &openapi3.Types{"object"},
			Properties: openapi3.Schemas{"b": {Value: file}},
		}},
	}
	schema := &openapi3.Schema{
		AnyOf: openapi3.SchemaRefs{{Value: file}, {Value: pets}, {Value: plain}},
	}
	hello := base64.StdEncoding.EncodeToString([]byte("hello"))
	got := postJSONValue(t, schema, []any{
		map[string]any{"kind": "x", "p": map[string]any{"text": "hello"}},
		map[string]any{"b": map[string]any{"text": "hello"}},
	})
	require.Equal(t, []any{
		map[string]any{"kind": "x", "p": hello},
		map[string]any{"b": hello},
	}, got)
}

// 判別子の無い oneOf で、同じ名前のプロパティがブランチによってファイルかどうか違うなら、
// ブランチの順序によらず、ファイルの形の値はファイルとして扱う。
func TestCreateToolFunction_JSONBody_OneOfSameNamedPropertyFileInAnyBranch(t *testing.T) {
	file := &openapi3.Schema{Type: &openapi3.Types{"string"}, Format: "binary"}
	withP := func(p *openapi3.Schema) *openapi3.SchemaRef {
		return &openapi3.SchemaRef{Value: &openapi3.Schema{
			Type:       &openapi3.Types{"object"},
			Properties: openapi3.Schemas{"p": {Value: p}},
		}}
	}
	text := &openapi3.Schema{
		Type: &openapi3.Types{"object"},
		Properties: openapi3.Schemas{
			"text": {Value: &openapi3.Schema{Type: &openapi3.Types{"string"}}},
		},
	}
	hello := base64.StdEncoding.EncodeToString([]byte("hello"))
	for name, branches := range map[string]openapi3.SchemaRefs{
		"file first": {withP(file), withP(text)},
		"file last":  {withP(text), withP(file)},
	} {
		t.Run(name, func(t *testing.T) {
			got := postJSONValue(t, &openapi3.Schema{OneOf: branches}, map[string]any{
				"p": map[string]any{"text": "hello"},
			})
			require.Equal(t, map[string]any{"p": hello}, got)
		})
	}
}

// 判別子のプロパティが違う配列のブランチを併合して判別子で選べなくなったら、後から同じ
// 判別子のブランチを併合しても、その判別子で選ばない（併合したプロパティで扱う）。
func TestCreateToolFunction_JSONBody_ConflictingDiscriminatorsStayAmbiguous(t *testing.T) {
	file := &openapi3.Schema{Type: &openapi3.Types{"string"}, Format: "binary"}
	schema := &openapi3.Schema{AnyOf: openapi3.SchemaRefs{
		{Value: file},
		{Value: discriminatedPets("kind", "x", "a")},
		{Value: discriminatedPets("type", "y", "b")},
		{Value: discriminatedPets("kind", "x", "c")},
	}}
	hello := base64.StdEncoding.EncodeToString([]byte("hello"))
	got := postJSONValue(t, schema, []any{
		map[string]any{"kind": "x", "type": "y", "a": map[string]any{"text": "hello"}},
	})
	require.Equal(t, []any{
		map[string]any{"kind": "x", "type": "y", "a": hello},
	}, got)
}

// 配列の要素が循環参照で打ち切られたブランチを持つ oneOf / anyOf を、さらにブランチに持つ
// 位置では、別の配列のブランチの要素だけで扱わず、この位置で併合したプロパティで扱う。
func TestCreateToolFunction_JSONBody_UnknownElemPropagatesToParent(t *testing.T) {
	file := &openapi3.Schema{Type: &openapi3.Types{"string"}, Format: "binary"}
	withDoc := &openapi3.Schema{
		Type:       &openapi3.Types{"object"},
		Properties: openapi3.Schemas{"doc": {Value: file}},
	}
	withB := &openapi3.Schema{
		Type:       &openapi3.Types{"object"},
		Properties: openapi3.Schemas{"b": {Value: file}},
	}
	recursive := &openapi3.Schema{}
	recursive.AnyOf = openapi3.SchemaRefs{
		{Value: file},
		{Value: withDoc},
		{Value: &openapi3.Schema{
			Type:  &openapi3.Types{"array"},
			Items: &openapi3.SchemaRef{Value: recursive},
		}},
	}
	schema := &openapi3.Schema{AnyOf: openapi3.SchemaRefs{
		{Value: file},
		{Value: recursive},
		{Value: &openapi3.Schema{
			Type:  &openapi3.Types{"array"},
			Items: &openapi3.SchemaRef{Value: withB},
		}},
	}}
	hello := base64.StdEncoding.EncodeToString([]byte("hello"))
	got := postJSONValue(t, schema, []any{
		map[string]any{"doc": map[string]any{"text": "hello"}},
		map[string]any{"b": map[string]any{"text": "hello"}},
	})
	require.Equal(t, []any{map[string]any{"doc": hello}, map[string]any{"b": hello}}, got)
}

// nestedChildArrays は、D0 = object{doc: file}、D(n+1) = object{child: array[D(n)]} の
// D(depth) を返す。
func nestedChildArrays(depth int) *openapi3.Schema {
	file := &openapi3.Schema{Type: &openapi3.Types{"string"}, Format: "binary"}
	d := &openapi3.Schema{
		Type:       &openapi3.Types{"object"},
		Properties: openapi3.Schemas{"doc": {Value: file}},
	}
	for range depth {
		d = &openapi3.Schema{
			Type: &openapi3.Types{"object"},
			Properties: openapi3.Schemas{"child": {Value: &openapi3.Schema{
				Type:  &openapi3.Types{"array"},
				Items: &openapi3.SchemaRef{Value: d},
			}}},
		}
	}
	return d
}

// 配列のブランチの要素を併合する処理は、入れ子の配列が深くても指数的に増えない
// （要素の情報は配列の parameters と elem の両方にあり、素朴に再帰すると深さごとに倍になる）。
func TestNewFormParameter_MergeElemIsBounded(t *testing.T) {
	file := &openapi3.Schema{Type: &openapi3.Types{"string"}, Format: "binary"}
	arrayOf := func(s *openapi3.Schema) *openapi3.Schema {
		return &openapi3.Schema{
			Type:  &openapi3.Types{"array"},
			Items: &openapi3.SchemaRef{Value: s},
		}
	}
	deep := nestedChildArrays(40)
	schema := &openapi3.Schema{AnyOf: openapi3.SchemaRefs{
		{Value: file}, {Value: arrayOf(deep)}, {Value: arrayOf(deep)},
	}}
	done := make(chan struct{})
	go func() {
		defer close(done)
		newFormParameter(schema)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("merging the array branches' elements did not finish")
	}

	// 浅い入れ子では、併合しても入れ子の中のファイルを解決する。
	shallow := nestedChildArrays(2)
	hello := base64.StdEncoding.EncodeToString([]byte("hello"))
	got := postJSONValue(t, &openapi3.Schema{AnyOf: openapi3.SchemaRefs{
		{Value: file}, {Value: arrayOf(shallow)}, {Value: arrayOf(shallow)},
	}}, []any{map[string]any{"child": []any{map[string]any{"child": []any{
		map[string]any{"doc": map[string]any{"text": "hello"}},
	}}}}})
	require.Equal(t, []any{map[string]any{"child": []any{map[string]any{"child": []any{
		map[string]any{"doc": hello},
	}}}}}, got)
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("write failed") }

// パートの作成に失敗しても、URL から取得した応答のボディを閉じる（接続を解放する）。
func TestWriteMultipartFile_ClosesFetchedBodyWhenPartFails(t *testing.T) {
	t.Setenv("TEST", "true")
	setFileFetchConfigForTest(t, config.FileFetchConfig{AllowLocal: true})

	for name, extra := range map[string]map[string]any{
		"CreateFormFile": {},
		"CreatePart":     {"contentType": "text/plain"},
	} {
		t.Run(name, func(t *testing.T) {
			closed := make(chan struct{})
			var once sync.Once
			fileSrv := httptest.NewUnstartedServer(http.HandlerFunc(
				func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Content-Type", "application/octet-stream")
					// 読まれないまま閉じられたことが接続の切断で分かるよう、バッファに収まらない
					// 量を返す。
					chunk := bytes.Repeat([]byte("x"), 64<<10)
					for range 256 {
						if _, err := w.Write(chunk); err != nil {
							return
						}
					}
				},
			))
			fileSrv.Config.ConnState = func(_ net.Conn, state http.ConnState) {
				if state == http.StateClosed {
					once.Do(func() { close(closed) })
				}
			}
			fileSrv.Start()
			defer fileSrv.Close()

			value := map[string]any{"url": fileSrv.URL + "/a"}
			maps.Copy(value, extra)
			err := writeMultipartFile(
				t.Context(), multipart.NewWriter(failingWriter{}), "file", value,
			)
			require.Error(t, err)
			select {
			case <-closed:
			case <-time.After(10 * time.Second):
				t.Fatal("the fetched response body was not closed")
			}
		})
	}
}
