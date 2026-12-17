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
	res := upstreamErrorResult(
		t.Context(),
		&oastomcptool.UpstreamHTTPError{StatusCode: 599, Body: []byte("x")},
		storage.NewNoopUploader(),
	)
	texts := requireTextContents(t, res)
	require.Equal(t, "HTTP 599", texts[0])
}
