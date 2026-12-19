package httphandler

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/nonchan7720/manifold/pkg/config"
)

// OAuth 自動検出の結果を書き込む経路（resolveLoginServer）と、同じ *config.Server を
// ロックなしで読む経路（RequiresCallerAuth / EffectiveOAuth2）を並行に走らせても、
// データ競合にならないこと。go test -race で検出する。
func TestResolveLoginServer_DiscoveryWriteDoesNotRaceWithReaders(t *testing.T) {
	t.Setenv("TEST", "true")
	base, _ := newCIMDDiscoverFixture(t, false, true)

	for range 20 {
		srv := &config.Server{
			Name:      base.Name,
			Transport: config.MCPTransportHTTP,
			URL:       base.URL,
		}
		h := &AuthHandler{servers: config.Servers{srv.Name: srv}}

		var done atomic.Bool
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				for !done.Load() {
					_ = srv.RequiresCallerAuth()
					_ = srv.EffectiveOAuth2()
				}
			})
		}

		req := httptest.NewRequestWithContext(
			t.Context(), http.MethodGet, "/testsrv/auth/login", nil,
		)
		rw := httptest.NewRecorder()
		got := h.resolveLoginServer(t.Context(), rw, req, srv, &StoreClientRegistration{})
		done.Store(true)
		wg.Wait()

		require.Same(t, srv, got)
		require.NotNil(t, srv.EffectiveOAuth2())
		require.True(t, srv.RequiresCallerAuth())
	}
}
