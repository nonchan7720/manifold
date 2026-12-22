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
