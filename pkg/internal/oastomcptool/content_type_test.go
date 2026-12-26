package oastomcptool

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/stretchr/testify/require"
)

func TestIsTextContentType(t *testing.T) {
	tests := map[string]bool{
		"text/plain":                      true,
		"text/html; charset=utf-8":        true,
		"application/json":                true,
		"Application/JSON; charset=utf-8": true,
		"application/problem+json":        true,
		"application/xml":                 true,
		"application/atom+xml":            true,
		"application/yaml":                true,
		"application/x-yaml":              true,
		"application/yml":                 true,
		"image/svg+xml":                   false,
		"image/svg+xml; charset=utf-8":    false,
		"image/png":                       false,
		"application/octet-stream":        false,
		"application/pdf":                 false,
		"":                                false,
	}
	for ct, want := range tests {
		require.Equal(t, want, IsTextContentType(ct), ct)
	}
}

// --- CreateToolFunction（バイナリ応答） ---

// バイナリの応答も加工せずに返し、バイナリだったことは WithBinaryReport で伝える。
func TestCreateToolFunction_BinaryResponse_IsRaw(t *testing.T) {
	png := []byte{0x89, 'P', 'N', 'G', 0x00, 0xff}
	tests := []struct {
		name        string
		status      int
		contentType string
		body        []byte
		wantBinary  bool
	}{
		{"404 JSON error", 404, "application/json", []byte(`{"error":"not found"}`), false},
		{"500 text/plain", 500, "text/plain; charset=utf-8", []byte("boom"), false},
		{"200 image/png", 200, "image/png", png, true},
		{"200 image/svg+xml", 200, "image/svg+xml", []byte("<svg/>"), true},
		{"300 with a body", 300, "image/png", png, false},
		{
			"202 JSON status", 202, "application/json",
			[]byte(`{"status":"processing"}`), false,
		},
		{"200 empty content type", 200, "", png, true},
		{"304 empty content type", 304, "", []byte{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := func(w http.ResponseWriter, _ *http.Request) {
				if tt.contentType == "" {
					// 自動判定による Content-Type 付与を抑止する
					w.Header()["Content-Type"] = nil
				} else {
					w.Header().Set("Content-Type", tt.contentType)
				}
				w.WriteHeader(tt.status)
				w.Write(tt.body) //nolint: errcheck
			}
			srv := httptest.NewServer(http.HandlerFunc(handler))
			defer srv.Close()

			op := &openapi3.Operation{}
			fn := CreateToolFunction(http.DefaultClient, "/file", "get", op, srv.URL, nil, true)
			ctx, isBinary := WithBinaryReport(t.Context())
			body, ct, err := fn(ctx, map[string]any{})
			require.Equal(t, tt.wantBinary, isBinary())
			if tt.status >= 400 {
				// 4xx/5xx は UpstreamHTTPError で返る
				upstreamErr, ok := errors.AsType[*UpstreamHTTPError](err)
				require.True(t, ok)
				require.Equal(t, tt.status, upstreamErr.StatusCode)
				require.Equal(t, tt.contentType, upstreamErr.ContentType)
				require.Equal(t, tt.body, upstreamErr.Body)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.contentType, ct)
			require.Equal(t, tt.body, body)
		})
	}

	// spec がバイナリとしない operation と、WithBinaryReport を使わない呼び出し。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Write(png) //nolint: errcheck
	}))
	defer srv.Close()
	for _, declared := range []bool{false, true} {
		fn := CreateToolFunction(
			http.DefaultClient, "/file", "get", &openapi3.Operation{}, srv.URL, nil, declared,
		)
		ctx, isBinary := WithBinaryReport(t.Context())
		_, _, err := fn(ctx, map[string]any{})
		require.NoError(t, err)
		require.Equal(t, declared, isBinary())
		_, _, err = fn(t.Context(), map[string]any{})
		require.NoError(t, err)
	}
}
