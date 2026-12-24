package client

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSameHostRedirect(t *testing.T) {
	for _, tt := range []struct {
		name, from, to string
		hops           int
		follow         bool
	}{
		{"same host", "https://guard.example.com/a", "https://guard.example.com/a/", 1, true},
		{"upgrade to https", "http://guard.example.com/a", "https://guard.example.com/a", 1, true},
		{"downgrade to http", "https://guard.example.com/a", "http://guard.example.com/a", 1, false},
		{"another host", "https://guard.example.com/a", "https://evil.example/a", 1, false},
		{"another port", "http://localhost:8181/a", "http://localhost:9090/a", 1, false},
		{"too many", "https://guard.example.com/a", "https://guard.example.com/b", 10, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			via := make([]*http.Request, tt.hops)
			for i := range via {
				via[i] = httptest.NewRequestWithContext(t.Context(), http.MethodPost, tt.from, nil)
			}
			err := SameHostRedirect(
				httptest.NewRequestWithContext(t.Context(), http.MethodPost, tt.to, nil), via)
			if tt.follow {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, http.ErrUseLastResponse)
		})
	}
}
