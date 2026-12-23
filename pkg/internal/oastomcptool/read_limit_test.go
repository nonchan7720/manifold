package oastomcptool

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestReadBody(t *testing.T) {
	read := func(body string, contentLength int64) (string, error) {
		resp := &http.Response{
			Body: io.NopCloser(strings.NewReader(body)), ContentLength: contentLength,
		}
		defer resp.Body.Close() //nolint:errcheck
		got, err := readBody(resp, 5)
		return string(got), err
	}
	got, err := read("12345", 5)
	require.NoError(t, err)
	require.Equal(t, "12345", got)

	_, err = read("123456", -1)
	require.ErrorContains(t, err, "exceeds 5 bytes", "unknown length")
	_, err = read("", 6)
	require.ErrorContains(t, err, "exceeds 5 bytes", "declared length")
}

// 圧縮された応答は、展開後の大きさで判定する。
func TestReadBody_CompressedResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		zw := gzip.NewWriter(w)
		_, _ = io.WriteString(zw, strings.Repeat("a", 100_000))
		_ = zw.Close()
	}))
	defer srv.Close()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, nil)
	require.NoError(t, err)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close() //nolint:errcheck

	_, err = readBody(resp, 10_000)
	require.ErrorContains(t, err, "exceeds 10000 bytes")
}

func TestFetchSpecBytes_TooLarge(t *testing.T) {
	t.Setenv("TEST", "true") // client.HTTPClient() が httptest (127.0.0.1) を許可するために必要
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(maxSpecSize+1))
		_, _ = io.WriteString(w, "{}")
	}))
	defer srv.Close()

	_, err := FetchSpecBytes(t.Context(), srv.URL)
	require.ErrorContains(t, err, "exceeds")
}
