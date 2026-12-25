package util

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRedactError(t *testing.T) {
	const secretURL = "https://user:SECRET@api.example.com:8443/s/SECRET/mcp?custom=SECRET"
	refused := errors.New("connection refused")
	for _, tt := range []struct {
		name string
		err  error
		urls []string
		want string
	}{
		{
			"url.Error", &url.Error{Op: "Get", URL: secretURL, Err: refused}, nil,
			`Get "https://api.example.com:8443": connection refused`,
		},
		{
			"wrapped url.Error",
			fmt.Errorf("call: %w", &url.Error{Op: "Get", URL: secretURL, Err: refused}), nil,
			`call: Get "https://api.example.com:8443": connection refused`,
		},
		{
			"flattened by an SDK",
			fmt.Errorf("sending: %v", `Post "https://user:***@api.example.com:8443/s/SECRET/mcp?custom=SECRET": EOF`),
			[]string{secretURL},
			`sending: Post "https://api.example.com:8443": EOF`,
		},
		{
			"unparsable URL", &url.Error{Op: "parse", URL: "http://h/SECRET\x7f", Err: refused}, nil,
			`parse "REDACTED": connection refused`,
		},
		{
			"nested url.Error", &url.Error{Op: "Post", URL: secretURL, Err: &url.Error{
				Op: "Get", URL: "https://idp.example/SECRET?x=SECRET", Err: refused,
			}}, nil,
			`Post "https://api.example.com:8443": Get "https://idp.example": connection refused`,
		},
		{
			"query-escaped in the text",
			errors.New("fetch?u=" + url.QueryEscape(secretURL+" SECRET") + " failed"),
			[]string{secretURL + " SECRET"},
			"fetch?u=https%3A%2F%2Fapi.example.com%3A8443 failed",
		},
		{
			"component-escaped in the text",
			errors.New("fetch?u=" + strings.ReplaceAll(
				url.QueryEscape(secretURL+" SECRET"), "+", "%20",
			)),
			[]string{secretURL + " SECRET"},
			"fetch?u=https%3A%2F%2Fapi.example.com%3A8443",
		},
		{
			"path-escaped in the text", errors.New("GET /" + url.PathEscape(secretURL)),
			[]string{secretURL}, "GET /https:%2F%2Fapi.example.com:8443",
		},
		{
			"another URL in the text", errors.New("moved to https://b.example/x?token=SECRET"), nil,
			"moved to https://b.example/x?token=REDACTED",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := RedactError(tt.err, tt.urls...)
			require.EqualError(t, got, tt.want)
			require.ErrorIs(t, got, tt.err)
		})
	}

	require.NoError(t, RedactError(nil))
	plain := errors.New("plain")
	require.Same(t, plain, RedactError(plain, secretURL))
}

// net/http が返す実際のエラーでも、URL のパスとクエリを残さない。
func TestRedactError_HTTPClient(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		"http://user:SECRET@127.0.0.1:1/SECRET?custom=SECRET", nil)
	require.NoError(t, err)
	_, err = http.DefaultClient.Do(req) //nolint:bodyclose // 失敗する
	require.Error(t, err)

	got := RedactError(err)
	require.NotContains(t, got.Error(), "SECRET")
	require.Contains(t, got.Error(), "http://127.0.0.1:1")
	require.ErrorIs(t, got, context.Canceled)
}

// 上流が壊れた Location を返すと、net/http はその値をエラーに含める。
func TestRedactError_BrokenLocation(t *testing.T) {
	for name, location := range map[string]string{
		"absolute":          "https://files.example.com/s/SECRET%zz?custom=SECRET",
		"relative":          "/s/SECRET%zz?custom=SECRET",
		"control character": "https://files.example.com/a SECRET\x7f",
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.Header()["Location"] = []string{location}
					w.WriteHeader(http.StatusFound)
				}),
			)
			defer srv.Close()
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, nil)
			require.NoError(t, err)
			_, err = http.DefaultClient.Do(req) //nolint:bodyclose // 失敗する
			require.ErrorContains(t, err, "SECRET")

			got := RedactError(err)
			require.NotContains(t, got.Error(), "SECRET")
			require.ErrorContains(t, got, srv.URL)
		})
	}
}
