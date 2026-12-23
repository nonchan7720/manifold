package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIsWebPageOrigin(t *testing.T) {
	tests := []struct {
		name   string
		origin string
		want   bool
	}{
		{name: "no origin (non-browser client)", origin: "", want: false},
		{name: "chrome extension", origin: "chrome-extension://abcdefghijklmnop", want: false},
		{name: "firefox extension", origin: "moz-extension://4c4b4e3a-0000", want: false},
		{
			name:   "extension scheme is case-insensitive",
			origin: "Chrome-Extension://abc",
			want:   false,
		},
		{name: "cross-site page", origin: "https://evil.example", want: true},
		{
			name:   "page on the gateway's own host (DNS rebinding)",
			origin: "http://example.com",
			want:   true,
		},
		{name: "loopback page", origin: "http://localhost:3000", want: true},
		{name: "opaque origin", origin: "null", want: true},
		{name: "unparsable", origin: "://", want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequestWithContext(
				t.Context(), http.MethodPost, "http://example.com/edge/pair", nil,
			)
			if tt.origin != "" {
				r.Header.Set("Origin", tt.origin)
			}
			require.Equal(t, tt.want, IsWebPageOrigin(r))
		})
	}
}

func TestRejectWebPageOrigin(t *testing.T) {
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/edge/pair", nil)
	r.Header.Set("Origin", "https://evil.example")
	rw := httptest.NewRecorder()

	require.True(t, RejectWebPageOrigin(rw, r))
	require.Equal(t, http.StatusForbidden, rw.Code)
	require.JSONEq(t, `{"error":"forbidden_origin"}`, rw.Body.String())

	r = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/edge/pair", nil)
	rw = httptest.NewRecorder()
	require.False(t, RejectWebPageOrigin(rw, r))
	require.Equal(t, http.StatusOK, rw.Code)
	require.Empty(t, rw.Body.String())
}
