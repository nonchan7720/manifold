package oastomcptool

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/getkin/kin-openapi/openapi2"
	"github.com/getkin/kin-openapi/openapi3"
	"github.com/nonchan7720/manifold/pkg/internal/contexts"
	"github.com/stretchr/testify/require"
)

func newHeaderCaptureServer(t *testing.T) (*httptest.Server, func() *http.Request) {
	t.Helper()
	var got *http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got = r
	}))
	t.Cleanup(srv.Close)
	return srv, func() *http.Request { return got }
}

func param(in, name string) *openapi3.ParameterRef {
	return &openapi3.ParameterRef{Value: &openapi3.Parameter{In: in, Name: name}}
}

func TestCreateToolFunction_HeaderAndCookieParameters(t *testing.T) {
	srv, request := newHeaderCaptureServer(t)
	explode := true
	exploded := param("header", "X-Exploded")
	exploded.Value.Explode = &explode
	operation := &openapi3.Operation{Parameters: openapi3.Parameters{
		param("header", "X-Tenant"), param("header", "X-Api-Key"), param("header", "x-forwarded"),
		param("header", "Authorization"), param("header", "Accept"), param("header", "Host"),
		param("header", "accept-encoding"), param("header", "keep-alive"),
		param("header", "Proxy-Connection"),
		param("header", "X-Ids"), param("header", "X-Object"), exploded, param("header", "X-Empty"),
		param("cookie", "session"), param("cookie", "lang"),
	}}
	fn := CreateToolFunction(srv.Client(), "/", "get", operation, srv.URL, map[string]string{
		"x-api-key": "configured", "cookie": "session=configured",
	}, false)
	ctx := contexts.ToHeaderContext(t.Context(), map[string][]string{"X-Forwarded": {"client"}})
	_, _, err := fn(ctx, map[string]any{
		"X-Tenant": float64(1234567), "X-Api-Key": "from-caller", "x-forwarded": "from-caller",
		"Authorization": "Bearer from-caller", "Accept": "from/caller", "Host": "from.caller",
		"accept-encoding": "br", "keep-alive": "timeout=9", "Proxy-Connection": "keep-alive",
		"X-Ids": []any{"a", float64(2)}, "X-Object": map[string]any{"b": "2", "a": "1"},
		"X-Exploded": map[string]any{"b": "2", "a": "1"}, "X-Empty": "",
		"session": "from-caller", "lang": "ja",
	})
	require.NoError(t, err)

	got := request()
	require.Equal(t, "1234567", got.Header.Get("X-Tenant"))
	require.Equal(t, []string{"a,2"}, got.Header.Values("X-Ids"))
	require.Equal(t, "a,1,b,2", got.Header.Get("X-Object"))
	require.Equal(t, "a=1,b=2", got.Header.Get("X-Exploded"))
	require.NotContains(t, got.Header, "X-Empty")
	// 設定したヘッダー、クライアントのヘッダー、Cookie は引数で差し替えられない。
	require.Equal(t, []string{"configured"}, got.Header.Values("X-Api-Key"))
	require.Equal(t, []string{"client"}, got.Header.Values("X-Forwarded"))
	require.Equal(t, "session=configured; lang=ja", got.Header.Get("Cookie"))
	require.Empty(t, got.Header.Get("Authorization"))
	require.NotEqual(t, "from/caller", got.Header.Get("Accept"))
	require.NotEqual(t, "from.caller", got.Host)
	require.Empty(t, got.Header.Get("Keep-Alive"))
	require.Empty(t, got.Header.Get("Proxy-Connection"))
	require.Equal(t, "gzip", got.Header.Get("Accept-Encoding"), "net/http must keep decompressing")
}

// カンマや空白を含む値を引用符で囲まない。
func TestCreateToolFunction_CookieParameter_SendsValueAsIs(t *testing.T) {
	srv, request := newHeaderCaptureServer(t)
	operation := &openapi3.Operation{Parameters: openapi3.Parameters{
		param("cookie", "ids"), param("cookie", "name"),
	}}
	fn := CreateToolFunction(srv.Client(), "/", "get", operation, srv.URL, nil, false)
	_, _, err := fn(t.Context(), map[string]any{"ids": []any{1, 2}, "name": "a b"})
	require.NoError(t, err)
	require.Equal(t, "ids=1,2; name=a b", request().Header.Get("Cookie"))

	for _, value := range []string{"a\r\nX-Injected: 1", "a;b", `a"b`, "a\x00b"} {
		_, _, err = fn(t.Context(), map[string]any{"name": value})
		require.ErrorContains(t, err, `cookie parameter "name"`)
	}
}

func TestCreateToolFunction_CookieParameter_RejectsInjection(t *testing.T) {
	operation := &openapi3.Operation{Parameters: openapi3.Parameters{param("cookie", "lang")}}
	fn := CreateToolFunction(
		http.DefaultClient, "/", "get", operation, "http://127.0.0.1:0", nil, false,
	)
	_, _, err := fn(t.Context(), map[string]any{"lang": "ja; admin=secret"})
	require.ErrorContains(t, err, `cookie parameter "lang"`)
	require.NotContains(t, err.Error(), "secret")
}

// in: header で書かれた Cookie と in: cookie のパラメータを、両方送る。
func TestCreateToolFunction_CookieHeaderAndCookieParameter(t *testing.T) {
	srv, request := newHeaderCaptureServer(t)
	operation := &openapi3.Operation{Parameters: openapi3.Parameters{
		param("cookie", "lang"), param("header", "Cookie"), param("cookie", "theme"),
	}}
	fn := CreateToolFunction(srv.Client(), "/", "get", operation, srv.URL, nil, false)
	_, _, err := fn(
		t.Context(),
		map[string]any{"Cookie": "a=1; theme=x", "lang": "ja", "theme": "y"},
	)
	require.NoError(t, err)
	require.Equal(t, "a=1; theme=x; lang=ja", request().Header.Get("Cookie"))
}

func TestCreateToolFunctionSwagger_HeaderParameters(t *testing.T) {
	srv, request := newHeaderCaptureServer(t)
	operation := &openapi2.Operation{Parameters: openapi2.Parameters{
		{In: "header", Name: "X-Tenant"},
		{In: "header", Name: "X-Ids", CollectionFormat: "pipes"},
	}}
	fn := CreateToolFunctionSwagger(
		srv.Client(), "/", "get", operation, nil, &openapi2.T{}, srv.URL, nil, false,
	)
	_, _, err := fn(t.Context(), map[string]any{"X-Tenant": "a", "X-Ids": []any{"1", "2"}})
	require.NoError(t, err)
	require.Equal(t, "a", request().Header.Get("X-Tenant"))
	require.Equal(t, "1|2", request().Header.Get("X-Ids"))
}

func TestWithPathLevelParameters(t *testing.T) {
	srv, request := newHeaderCaptureServer(t)
	override := param("query", "limit")
	override.Value.Description = "operation"
	operation := &openapi3.Operation{Parameters: openapi3.Parameters{override}}
	id := param("path", "id")
	id.Value.Required = true
	merged := WithPathLevelParameters(operation, openapi3.Parameters{
		id, param("query", "limit"), param("header", "limit"), nil,
	})
	require.Len(t, operation.Parameters, 1, "the spec must not be modified")
	require.Len(t, merged.Parameters, 3)
	require.Equal(t, "operation", merged.Parameters.GetByInAndName("query", "limit").Description)
	require.Equal(t, []string{"id"}, BuildInputSchema(merged)["required"])

	fn := CreateToolFunction(srv.Client(), "/users/{id}", "get", merged, srv.URL, nil, false)
	_, _, err := fn(t.Context(), map[string]any{"id": "42"})
	require.NoError(t, err)
	require.Equal(t, "/users/42", request().URL.Path)

	require.Same(t, operation, WithPathLevelParameters(operation, nil))
}
