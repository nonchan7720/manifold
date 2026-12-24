package client

import (
	"compress/gzip"
	"encoding/base64"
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
	const limit = 1 << 20
	const tooLarge = limit + 1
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
				Transport: &responseLimitRoundTripper{
					base:             http.DefaultTransport,
					limit:            limit,
					allowEventStream: tt.allowEventStream,
				},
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

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// 応答にはファイルが base64 で載ることがある。大きめのファイルを返すツールを壊さない。
func TestNewResponseLimitRoundTripper_AllowsLargeFile(t *testing.T) {
	const fileSize = 200 << 20
	size := int64(base64.StdEncoding.EncodedLen(fileSize))
	base := roundTripperFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       io.NopCloser(io.LimitReader(zeroReader{}, size)),
		}, nil
	})
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://example.com", nil)
	require.NoError(t, err)
	resp, err := NewResponseLimitRoundTripper(base, true).RoundTrip(req)
	require.NoError(t, err)
	defer resp.Body.Close() //nolint:errcheck

	n, err := io.Copy(io.Discard, resp.Body)

	require.NoError(t, err)
	require.Equal(t, size, n)
}
