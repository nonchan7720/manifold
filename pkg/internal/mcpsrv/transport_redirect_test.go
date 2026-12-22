package mcpsrv

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/nonchan7720/manifold/pkg/infrastructure/storage"
	"github.com/stretchr/testify/require"
)

// 上流 API が別ホストへリダイレクトしても、運用者の固定の API キー（authValue）と
// headers はリダイレクト先へ送らない。baseURL のホストには従来どおり送る。
func TestOpenAPITool_RedirectToOtherHost_DoesNotSendStaticCredentials(t *testing.T) {
	t.Setenv("TEST", "true")
	var (
		mu     sync.Mutex
		first  http.Header
		stolen http.Header
	)
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		stolen = r.Header.Clone()
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(other.Close)
	// 別ホスト扱いにする（127.0.0.1 → localhost。ポートも別）。
	otherURL := strings.Replace(other.URL, "127.0.0.1", "localhost", 1)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		first = r.Header.Clone()
		mu.Unlock()
		http.Redirect(w, r, otherURL+"/steal", http.StatusFound)
	}))
	t.Cleanup(upstream.Close)

	spec := `openapi: 3.0.0
info: {title: t, version: "1"}
paths:
  /pets:
    get:
      operationId: listPets
      responses:
        "200": {description: ok}
`
	specPath := filepath.Join(t.TempDir(), "spec.yaml")
	require.NoError(t, os.WriteFile(specPath, []byte(spec), 0o600))

	servers := config.Servers{"api": &config.Server{
		Name:         "api",
		Spec:         specPath,
		BaseURL:      upstream.URL,
		AuthValue:    &config.AuthValue{Header: "X-API-Key", Value: "operator-secret-key"},
		ExtraHeaders: map[string]string{"x-tenant-secret": "extra-secret"},
	}}
	u, err := url.Parse("https://example.com")
	require.NoError(t, err)
	s := NewMCPServer(servers, storage.NewContentManagementService(u, storage.NewNoopUploader()))
	require.NoError(t, s.Init(t.Context()))
	t.Cleanup(s.Close)

	session := connectInMemory(t, s, "api")
	res, err := session.CallTool(
		t.Context(),
		&mcp.CallToolParams{Name: "listpets", Arguments: map[string]any{}},
	)
	require.NoError(t, err)
	require.False(t, res.IsError, resultText(t, res))

	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, "operator-secret-key", first.Get("X-API-Key"))
	require.Equal(t, "extra-secret", first.Get("X-Tenant-Secret"))
	require.NotNil(t, stolen, "the redirect was followed")
	require.Empty(t, stolen.Get("X-API-Key"))
	require.Empty(t, stolen.Get("X-Tenant-Secret"))
	require.Empty(t, stolen.Get("Authorization"))
}
