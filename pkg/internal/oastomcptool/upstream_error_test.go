package oastomcptool

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/getkin/kin-openapi/openapi2"
	"github.com/getkin/kin-openapi/openapi3"
	"github.com/stretchr/testify/require"
)

func TestUpstreamHTTPError_Error_OmitsBody(t *testing.T) {
	err := &UpstreamHTTPError{StatusCode: 404, Body: []byte("secret-token-123")}
	require.Equal(t, "upstream returned HTTP 404 Not Found", err.Error())
	require.NotContains(t, err.Error(), "secret-token-123")
}

type upstreamCase struct {
	name            string
	status          int
	contentType     string
	body            string
	wantBody        string
	wantContentType string
}

func upstreamCases() []upstreamCase {
	return []upstreamCase{
		{
			name: "404 with body", status: http.StatusNotFound,
			contentType: "application/json", body: `{"message":"no such pet"}`,
			wantBody: `{"message":"no such pet"}`, wantContentType: "application/json",
		},
		{
			name: "500 with empty body", status: http.StatusInternalServerError,
			wantBody: "Internal Server Error",
		},
	}
}

func newUpstreamServer(t *testing.T, status int, contentType, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if contentType == "" {
			// 自動判定による Content-Type 付与を抑止する
			w.Header()["Content-Type"] = nil
		} else {
			w.Header().Set("Content-Type", contentType)
		}
		w.WriteHeader(status)
		w.Write([]byte(body)) //nolint: errcheck
	}))
	t.Cleanup(srv.Close)
	return srv
}

func requireUpstreamError(t *testing.T, tt upstreamCase, body []byte, ct string, err error) {
	t.Helper()
	require.Nil(t, body)
	require.Empty(t, ct)
	upstreamErr, ok := errors.AsType[*UpstreamHTTPError](err)
	require.True(t, ok, "want UpstreamHTTPError, got %v", err)
	require.Equal(t, tt.status, upstreamErr.StatusCode)
	require.Equal(t, tt.wantBody, string(upstreamErr.Body))
	require.Equal(t, tt.wantContentType, upstreamErr.ContentType)
}

func TestCreateToolFunction_UpstreamHTTPError(t *testing.T) {
	t.Setenv("TEST", "true")
	for _, tt := range upstreamCases() {
		t.Run(tt.name, func(t *testing.T) {
			srv := newUpstreamServer(t, tt.status, tt.contentType, tt.body)
			fn := CreateToolFunction(
				http.DefaultClient, "/pets", "get", &openapi3.Operation{}, srv.URL, nil, false,
			)
			body, ct, err := fn(context.Background(), map[string]any{})
			requireUpstreamError(t, tt, body, ct, err)
		})
	}
}

func TestCreateToolFunction_Success_NoUpstreamHTTPError(t *testing.T) {
	t.Setenv("TEST", "true")
	srv := newUpstreamServer(t, http.StatusOK, "application/json", `{"ok":true}`)
	fn := CreateToolFunction(
		http.DefaultClient, "/pets", "get", &openapi3.Operation{}, srv.URL, nil, false,
	)
	body, ct, err := fn(context.Background(), map[string]any{})
	require.NoError(t, err)
	require.Equal(t, `{"ok":true}`, string(body))
	require.Equal(t, "application/json", ct)
}

func TestCreateToolFunctionSwagger_UpstreamHTTPError(t *testing.T) {
	t.Setenv("TEST", "true")
	for _, tt := range upstreamCases() {
		t.Run(tt.name, func(t *testing.T) {
			srv := newUpstreamServer(t, tt.status, tt.contentType, tt.body)
			fn := CreateToolFunctionSwagger(
				http.DefaultClient, "/pets", "get", &openapi2.Operation{}, nil,
				&openapi2.T{}, srv.URL, nil, false,
			)
			body, ct, err := fn(context.Background(), map[string]any{})
			requireUpstreamError(t, tt, body, ct, err)
		})
	}
}

func TestCreateToolFunctionSwagger_Success_NoUpstreamHTTPError(t *testing.T) {
	t.Setenv("TEST", "true")
	srv := newUpstreamServer(t, http.StatusOK, "application/json", `{"ok":true}`)
	fn := CreateToolFunctionSwagger(
		http.DefaultClient, "/pets", "get", &openapi2.Operation{}, nil,
		&openapi2.T{}, srv.URL, nil, false,
	)
	body, ct, err := fn(context.Background(), map[string]any{})
	require.NoError(t, err)
	require.Equal(t, `{"ok":true}`, string(body))
	require.Equal(t, "application/json", ct)
}
