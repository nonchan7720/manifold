package mcpsrv

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonchan7720/manifold/pkg/infrastructure/storage"
	"github.com/nonchan7720/manifold/pkg/internal/oastomcptool"
	"github.com/stretchr/testify/require"
)

const upstreamErrorOAS3Spec = `{
  "openapi": "3.0.0",
  "info": {"title": "t", "version": "1"},
  "paths": {"/pets": {"get": {"operationId": "getPets", "responses": {"200": {"description": "ok",
    "content": {"application/json": {"schema": {"type": "object", "properties": {
      "name": {"type": "string"}}}}}}}}}}
}`

const upstreamErrorSwaggerSpec = `{
  "swagger": "2.0",
  "info": {"title": "t", "version": "1"},
  "produces": ["application/json"],
  "paths": {"/pets": {"get": {"operationId": "getPets", "responses": {"200": {"description": "ok",
    "schema": {"type": "object", "properties": {"name": {"type": "string"}}}}}}}}
}`

// callToolRaw は isError を許容して tools/call を 1 回実行する。
func callToolRaw(
	t *testing.T, spec, tool string, upstream http.HandlerFunc,
) *mcp.CallToolResult {
	t.Helper()
	t.Setenv("TEST", "true")
	ts := httptest.NewServer(upstream)
	t.Cleanup(ts.Close)

	path := filepath.Join(t.TempDir(), "spec.json")
	require.NoError(t, os.WriteFile(path, []byte(spec), 0o600))
	reg, err := RegisterOpenAPI(t.Context(), path, ts.URL, nil)
	require.NoError(t, err)

	srv := mcp.NewServer(&mcp.Implementation{Name: "s", Version: "0"}, nil)
	attachTools(srv, reg, storage.NewNoopUploader())
	ct, st := mcp.NewInMemoryTransports()
	_, err = srv.Connect(t.Context(), st, nil)
	require.NoError(t, err)
	session, err := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "0"}, nil).
		Connect(t.Context(), ct, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })

	res, err := session.CallTool(t.Context(), &mcp.CallToolParams{
		Name: tool, Arguments: map[string]any{},
	})
	require.NoError(t, err)
	return res
}

func requireTextContents(t *testing.T, res *mcp.CallToolResult) []string {
	t.Helper()
	texts := make([]string, 0, len(res.Content))
	for _, c := range res.Content {
		text, ok := c.(*mcp.TextContent)
		require.True(t, ok, "unexpected content %T", c)
		texts = append(texts, text.Text)
	}
	return texts
}

func TestAttachTools_UpstreamHTTPError_IsToolError(t *testing.T) {
	specs := map[string]string{
		"openapi3": upstreamErrorOAS3Spec,
		"swagger2": upstreamErrorSwaggerSpec,
	}
	for name, spec := range specs {
		t.Run(name+" 404 json object", func(t *testing.T) {
			res := callToolRaw(t, spec, "getpets", func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"message":"no such pet"}`))
			})
			require.True(t, res.IsError)
			require.Equal(t, []string{"HTTP 404 Not Found", `{"message":"no such pet"}`},
				requireTextContents(t, res))
			require.EqualValues(t, http.StatusNotFound, res.Meta["manifold.httpStatus"])
			require.Nil(t, res.StructuredContent)
		})
		t.Run(name+" 500 empty body", func(t *testing.T) {
			res := callToolRaw(t, spec, "getpets", func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusInternalServerError)
			})
			require.True(t, res.IsError)
			require.Equal(t,
				[]string{"HTTP 500 Internal Server Error", "Internal Server Error"},
				requireTextContents(t, res))
			require.EqualValues(t, http.StatusInternalServerError, res.Meta["manifold.httpStatus"])
			require.Nil(t, res.StructuredContent)
		})
		t.Run(name+" 200 stays success", func(t *testing.T) {
			res := callToolRaw(t, spec, "getpets", func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"name":"pochi"}`))
			})
			require.False(t, res.IsError)
			require.NotNil(t, res.StructuredContent)
			require.Nil(t, res.Meta["manifold.httpStatus"])
		})
	}
}

func TestUpstreamErrorResult_UnknownStatusText(t *testing.T) {
	res := upstreamErrorResult(&oastomcptool.UpstreamHTTPError{StatusCode: 599, Body: []byte("x")})
	texts := requireTextContents(t, res)
	require.Equal(t, "HTTP 599", texts[0])
}

func TestUpstreamErrorResult_NonTextBodyIsText(t *testing.T) {
	cases := []struct {
		name        string
		contentType string
		body        []byte
		want        string
	}{
		{
			name:        "image body is summarized even when it is valid UTF-8",
			contentType: "image/png",
			body:        []byte("permission denied"),
			want:        "(response body omitted: 17 bytes, image/png)",
		},
		{
			name:        "svg body is summarized so it stays out of text",
			contentType: "image/svg+xml",
			body:        []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`),
			want:        "(response body omitted: 46 bytes, image/svg+xml)",
		},
		{
			name:        "svg sniffed from octet-stream is summarized",
			contentType: "application/octet-stream",
			body:        []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`),
			want:        "(response body omitted: 46 bytes, application/octet-stream)",
		},
		{
			name:        "svg sniffed from a mixed-case octet-stream is summarized",
			contentType: "Application/Octet-Stream",
			body:        []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`),
			want:        "(response body omitted: 46 bytes, application/octet-stream)",
		},
		{
			name:        "mixed-case image type is summarized",
			contentType: "Image/SVG+XML",
			body:        []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`),
			want:        "(response body omitted: 46 bytes, image/svg+xml)",
		},
		{
			name:        "text body is returned as is",
			contentType: "text/plain; charset=utf-8",
			body:        []byte("quota exceeded"),
			want:        "quota exceeded",
		},
		{
			name:        "readable body under octet-stream stays readable",
			contentType: "application/octet-stream",
			body:        []byte(`{"error":"quota"}`),
			want:        `{"error":"quota"}`,
		},
		{
			name:        "binary body is summarized",
			contentType: "image/png; charset=binary",
			body:        []byte{0x89, 'P', 'N', 'G', 0xff, 0xfe},
			want:        "(response body omitted: 6 bytes, image/png)",
		},
		{
			name:        "binary body without a content type is summarized",
			contentType: "",
			body:        []byte{0xff, 0xfe, 0xfd},
			want:        "(response body omitted: 3 bytes, unknown content type)",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := upstreamErrorResult(&oastomcptool.UpstreamHTTPError{
				StatusCode: http.StatusForbidden, Body: tc.body, ContentType: tc.contentType,
			})
			require.True(t, res.IsError)
			require.Len(t, res.Content, 2)
			texts := requireTextContents(t, res)
			require.Equal(t, "HTTP 403 Forbidden", texts[0])
			require.Equal(t, tc.want, texts[1])
		})
	}
}
