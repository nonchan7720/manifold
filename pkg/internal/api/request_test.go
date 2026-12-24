package api

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nonchan7720/manifold/pkg/internal/contexts"
	"github.com/stretchr/testify/require"
)

func TestDoRequest_GET(t *testing.T) {
	var receivedMethod, receivedCustomHeader string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedMethod = r.Method
		receivedCustomHeader = r.Header.Get("X-Api-Key")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"result":"ok"}`)) //nolint: errcheck
	}))
	defer server.Close()

	resp, err := DoRequestWithBody(
		context.Background(),
		&http.Client{},
		server.URL+"/test",
		"get",
		nil,
		"",
		map[string]string{"X-Api-Key": "secret"},
	)
	require.NoError(t, err)
	defer resp.Body.Close()

	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Equal(t, http.MethodGet, receivedMethod)
	require.Equal(t, "secret", receivedCustomHeader)

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Contains(t, string(body), "ok")
}

func TestDoRequest_POST_WithBody(t *testing.T) {
	var receivedContentType string
	var receivedBody []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedContentType = r.Header.Get("Content-Type")
		receivedBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusCreated)
	}))
	defer server.Close()

	bodyBytes := []byte(`{"name":"test"}`)
	resp, err := DoRequestWithBody(
		context.Background(),
		&http.Client{},
		server.URL+"/create",
		"post",
		bytes.NewReader(bodyBytes),
		"application/json",
		nil,
	)
	require.NoError(t, err)
	defer resp.Body.Close()

	require.Equal(t, http.StatusCreated, resp.StatusCode)
	require.Equal(t, "application/json", receivedContentType)
	require.Equal(t, bodyBytes, receivedBody)
}

func TestDoRequest_POST_NoBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodPost, r.Method)
		require.Empty(t, r.Header.Get("Content-Type"))
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	// body が nil なら Content-Type も付けない
	resp, err := DoRequestWithBody(
		context.Background(),
		&http.Client{},
		server.URL+"/post",
		"post",
		nil,
		"application/json",
		nil,
	)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
}

func TestDoRequest_PUT(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodPut, r.Method)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	resp, err := DoRequestWithBody(
		context.Background(),
		&http.Client{},
		server.URL+"/update",
		"put",
		bytes.NewReader([]byte(`{"val":1}`)),
		"application/json",
		nil,
	)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
}

func TestDoRequest_DELETE(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodDelete, r.Method)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	resp, err := DoRequestWithBody(
		context.Background(),
		&http.Client{},
		server.URL+"/delete/1",
		"delete",
		nil,
		"",
		nil,
	)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusNoContent, resp.StatusCode)
}

func TestDoRequest_PATCH(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodPatch, r.Method)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	resp, err := DoRequestWithBody(
		context.Background(),
		&http.Client{},
		server.URL+"/patch/1",
		"patch",
		bytes.NewReader([]byte(`{"name":"updated"}`)),
		"application/json",
		nil,
	)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
}

func TestDoRequest_WithContextHeaders(t *testing.T) {
	var receivedContextHeader string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedContextHeader = r.Header.Get("X-Tenant-Id")
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	ctx := contexts.ToHeaderContext(context.Background(), map[string][]string{
		"X-Tenant-Id": {"tenant-xyz"},
	})

	resp, err := DoRequestWithBody(ctx, &http.Client{}, server.URL, "get", nil, "", nil)
	require.NoError(t, err)
	defer resp.Body.Close()

	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Equal(t, "tenant-xyz", receivedContextHeader)
}

func TestDoRequest_InvalidURL(t *testing.T) {
	resp, err := DoRequestWithBody(
		context.Background(),
		&http.Client{},
		"://invalid-url",
		"get",
		nil,
		"",
		nil,
	)
	if resp != nil {
		resp.Body.Close()
	}
	require.Error(t, err)
}

// エラーはツールの結果として呼び出し元に返るので、クエリに載せた API キーを残さない。
func TestDoRequest_ConnectError_RedactsURL(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	resp, err := DoRequestWithBody(
		context.Background(), &http.Client{}, server.URL+"/pets?custom=SECRET", "get", nil, "", nil,
	)
	if resp != nil {
		resp.Body.Close()
	}
	require.ErrorContains(t, err, server.URL)
	require.NotContains(t, err.Error(), "SECRET")
}

// GET でも body を渡せばそのまま送る（GET に body を取る API のため）。
func TestDoRequest_GET_WithBody(t *testing.T) {
	var receivedContentType string
	var receivedBody []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodGet, r.Method)
		receivedContentType = r.Header.Get("Content-Type")
		receivedBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	bodyBytes := []byte(`{"query":"x"}`)
	resp, err := DoRequestWithBody(
		context.Background(),
		&http.Client{},
		server.URL+"/search",
		"get",
		bytes.NewReader(bodyBytes),
		"application/json",
		nil,
	)
	require.NoError(t, err)
	defer resp.Body.Close()

	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Equal(t, "application/json", receivedContentType)
	require.Equal(t, bodyBytes, receivedBody)
}
