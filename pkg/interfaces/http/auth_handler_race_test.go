package httphandler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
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

// 初回の OAuth 自動検出が並行に走り、それぞれが DCR で別の上流クライアントを登録しても、
// 全員が同じ（最初に記録された）上流クライアントを使うこと。後勝ちで上書きすると、
// 先に始めたログインのコールバックが別クライアントでトークン交換して失敗する。
func TestDiscoverOAuth2_ConcurrentFirstDiscoveryAgreesOnOneClient(t *testing.T) {
	t.Setenv("TEST", "true")
	const n = 4
	var (
		dcrCalls atomic.Int64
		arrivals atomic.Int64
	)
	// allArrived は n 件の登録がそろったら閉じる。どれかの検出が登録の前に失敗しても
	// 待ち続けないよう、待機は allArrived かタイムアウトのどちらかで抜ける。
	allArrived := make(chan struct{})
	var authServerURL string
	authSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/oauth-authorization-server":
			json.NewEncoder(w).Encode(map[string]any{ //nolint: errcheck
				"issuer":                           authServerURL,
				"authorization_endpoint":           authServerURL + "/auth",
				"token_endpoint":                   authServerURL + "/token",
				"registration_endpoint":            authServerURL + "/register",
				"response_types_supported":         []string{"code"},
				"code_challenge_methods_supported": []string{"S256"},
			})
		case "/register":
			id := dcrCalls.Add(1)
			// 全員の登録がそろうまで待たせ、検出が確実に重なるようにする。
			if arrivals.Add(1) == n {
				close(allArrived)
			}
			select {
			case <-allArrived:
			case <-r.Context().Done():
				return
			case <-time.After(5 * time.Second):
				// 一部の検出が登録まで来なかった。待たずに進め、テストの失敗として扱わせる。
			}
			w.WriteHeader(http.StatusCreated)
			json.NewEncoder(w).Encode(map[string]any{ //nolint: errcheck
				"client_id":     fmt.Sprintf("dcr-client-%d", id),
				"client_secret": "secret",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(authSrv.Close)
	authServerURL = authSrv.URL
	srv := newDiscoverTestBackendFor(t, []string{authServerURL})
	h := &AuthHandler{servers: config.Servers{srv.Name: srv}}

	got := make([]string, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			o, err := h.discoverOAuth2(t.Context(), srv, "http://gateway.example.com")
			if assert.NoError(t, err) {
				got[i] = o.ClientID
			}
		})
	}
	wg.Wait()

	require.EqualValues(t, n, dcrCalls.Load())
	want := srv.EffectiveOAuth2().ClientID
	for i := range n {
		require.Equal(t, want, got[i], "discovery %d used a different upstream client", i)
	}
}
