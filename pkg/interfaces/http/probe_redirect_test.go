package httphandler

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

// probe に付ける静的ヘッダー（固定の API キーなど）は、設定したバックエンドにだけ送る。
// net/http は独自ヘッダーをリダイレクト先の別ホストへ引き継ぐので、そこで外す。
func TestSendProbeRequest_CrossHostRedirect_DoesNotForwardStaticHeaders(t *testing.T) {
	var redirected http.Header
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirected = r.Header.Clone()
		w.Header().Set("WWW-Authenticate", "Bearer")
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(other.Close)
	var direct http.Header
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		direct = r.Header.Clone()
		http.Redirect(w, r, other.URL+"/mcp", http.StatusTemporaryRedirect)
	}))
	t.Cleanup(backend.Close)

	got, err := sendProbeRequest(t.Context(), backend.URL, &http.Client{}, map[string]string{
		"X-Api-Key":     "operator-secret",
		"Authorization": "Basic operator-secret",
	})
	require.NoError(t, err)
	require.Equal(t, []string{"Bearer"}, got)

	require.Equal(t, "operator-secret", direct.Get("X-Api-Key"))
	require.Equal(t, "Basic operator-secret", direct.Get("Authorization"))
	require.NotNil(t, redirected)
	require.Empty(t, redirected.Get("X-Api-Key"))
	require.Empty(t, redirected.Get("Authorization"))
}

// 静的ヘッダーで認証できるバックエンドは probe の initialize でセッションを作るので、閉じる。
func TestSendProbeRequest_InitializeSucceeds_ClosesSession(t *testing.T) {
	var deleted []http.Header
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			deleted = append(deleted, r.Header.Clone())
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Mcp-Session-Id", "session-1")
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(backend.Close)

	_, err := sendProbeRequest(t.Context(), backend.URL, &http.Client{}, map[string]string{
		"X-Api-Key": "operator-secret",
	})
	require.ErrorContains(t, err, "backend did not return 401")
	require.Len(t, deleted, 1)
	require.Equal(t, "session-1", deleted[0].Get("Mcp-Session-Id"))
	require.Equal(t, "operator-secret", deleted[0].Get("X-Api-Key"))
}
