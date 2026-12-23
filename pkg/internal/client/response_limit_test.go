package client

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLimitResponseBody(t *testing.T) {
	read := func(body string) (string, error) {
		resp := &http.Response{Body: io.NopCloser(strings.NewReader(body))}
		LimitResponseBody(resp, 5)
		defer resp.Body.Close() //nolint:errcheck
		got, err := io.ReadAll(resp.Body)
		return string(got), err
	}
	got, err := read("12345")
	require.NoError(t, err)
	require.Equal(t, "12345", got)

	_, err = read("123456")
	require.ErrorContains(t, err, "exceeds 5 bytes")
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

// 圧縮された応答は、展開後の大きさで判定する。
func TestResponseLimitRoundTripper(t *testing.T) {
	const tooLarge = maxResponseSize + 1
	for _, tt := range []struct {
		name             string
		contentType      string
		status           int
		allowEventStream bool
		wantErr          bool
	}{
		{"json", "application/json", http.StatusOK, true, true},
		{"event stream", "text/event-stream; charset=utf-8", http.StatusOK, true, false},
		{"event stream error response", "text/event-stream", http.StatusBadRequest, true, true},
		{"event stream not allowed", "text/event-stream", http.StatusOK, false, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(
				func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Content-Type", tt.contentType)
					w.Header().Set("Content-Encoding", "gzip")
					w.WriteHeader(tt.status)
					zw, _ := gzip.NewWriterLevel(w, gzip.BestSpeed)
					_, _ = io.CopyN(zw, zeroReader{}, tooLarge)
					_ = zw.Close()
				}))
			defer srv.Close()
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, nil)
			require.NoError(t, err)
			c := &http.Client{
				Transport: NewResponseLimitRoundTripper(http.DefaultTransport, tt.allowEventStream),
			}
			resp, err := c.Do(req)
			require.NoError(t, err)
			defer resp.Body.Close() //nolint:errcheck

			n, err := io.Copy(io.Discard, resp.Body)

			if tt.wantErr {
				require.ErrorContains(t, err, "exceeds")
				return
			}
			require.NoError(t, err)
			require.EqualValues(t, tooLarge, n)
		})
	}
}
