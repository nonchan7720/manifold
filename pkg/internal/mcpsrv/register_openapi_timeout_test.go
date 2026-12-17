package mcpsrv

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/stretchr/testify/require"
)

// callSingleTool は binaryOAS3Spec の "single" ツールを直接呼び出す。
func callSingleTool(t *testing.T, upstream http.HandlerFunc, opts ...RegisterOpenAPIOption) error {
	t.Helper()
	t.Setenv("TEST", "true")
	ts := httptest.NewServer(upstream)
	t.Cleanup(ts.Close)

	path := filepath.Join(t.TempDir(), "spec.json")
	require.NoError(t, os.WriteFile(path, []byte(binaryOAS3Spec), 0o600))
	reg, err := RegisterOpenAPI(t.Context(), path, ts.URL, nil, opts...)
	require.NoError(t, err)

	for _, tool := range reg.ListTools() {
		if tool.tool.Name == "single" {
			_, _, err := tool.handler(t.Context(), map[string]any{})
			return err
		}
	}
	t.Fatal("tool single not found")
	return nil
}

func TestRegisterOpenAPI_CallTimeout_AppliedToToolCall(t *testing.T) {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	slow := func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}

	start := time.Now()
	err := callSingleTool(t, slow, WithCallTimeout(100*time.Millisecond))
	require.Error(t, err)
	require.Less(t, time.Since(start), 5*time.Second)
}

func TestRegisterOpenAPI_CallTimeout_LongerThanUpstreamLatencySucceeds(t *testing.T) {
	// 旧実装の固定 10 秒ではなく、指定値が使われること（遅延は指定値より短い）。
	upstream := func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"name":"n"}`))
	}
	require.NoError(t, callSingleTool(t, upstream, WithCallTimeout(5*time.Second)))
}

func TestRegisterOpenAPIOptions_CallTimeout(t *testing.T) {
	t.Run("default for OpenAPI server is 120s", func(t *testing.T) {
		srv := &config.Server{Name: "api", Spec: "openapi.yaml"}
		opt := newRegisterOpenAPIOption(registerOpenAPIOptions(srv))
		require.Equal(t, 120*time.Second, opt.callTimeout)
	})
	t.Run("configured callTimeout is passed through", func(t *testing.T) {
		srv := &config.Server{Name: "api", Spec: "openapi.yaml", CallTimeout: 7 * time.Second}
		opt := newRegisterOpenAPIOption(registerOpenAPIOptions(srv))
		require.Equal(t, 7*time.Second, opt.callTimeout)
	})
}
