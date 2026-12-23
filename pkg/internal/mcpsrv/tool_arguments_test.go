package mcpsrv

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonchan7720/manifold/pkg/infrastructure/storage"
	"github.com/stretchr/testify/require"
)

const largeIntegerPathSpec = `{
  "openapi": "3.0.0",
  "info": {"title": "t", "version": "1"},
  "paths": {"/pets/{id}": {"get": {"operationId": "getPet",
    "parameters": [{"name": "id", "in": "path", "required": true, "schema": {"type": "integer"}}],
    "responses": {"200": {"description": "ok",
      "content": {"application/json": {"schema": {"type": "object"}}}}}}}}
}`

// tools/call の入口から上流まで、桁落ちも指数表記もなしで届くこと。
func TestAttachTools_LargeIntegerPathParam(t *testing.T) {
	t.Setenv("TEST", "true")
	var (
		mu  sync.Mutex
		uri string
	)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		uri = r.RequestURI
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(ts.Close)

	path := filepath.Join(t.TempDir(), "spec.json")
	require.NoError(t, os.WriteFile(path, []byte(largeIntegerPathSpec), 0o600))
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

	for raw, want := range map[string]string{
		`{"id": 1234567890123456789}`: "/pets/1234567890123456789",
		`{"id": 1234567}`:             "/pets/1234567",
	} {
		res, err := session.CallTool(t.Context(), &mcp.CallToolParams{
			Name: "getpet", Arguments: json.RawMessage(raw),
		})
		require.NoError(t, err)
		require.False(t, res.IsError, "%v", res.Content)
		mu.Lock()
		require.Equal(t, want, uri)
		mu.Unlock()
	}
}
