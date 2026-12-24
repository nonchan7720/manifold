package logging

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/url"
	"testing"

	"github.com/nonchan7720/manifold/pkg/util"
	"github.com/stretchr/testify/require"
)

func TestNewRedacting(t *testing.T) {
	const backend = "https://mcp.example.com/s/SECRETKEY/mcp"
	var out bytes.Buffer
	logger := slog.New(NewRedacting(
		slog.NewJSONHandler(&out, &slog.HandlerOptions{AddSource: true}),
		util.NewURLRedactor(backend),
	))
	urlErr := &url.Error{Op: "Post", URL: backend + "?api_key=SECRETKEY", Err: io.EOF}

	logger.With(slog.String("with", backend)).WithGroup("g").ErrorContext(
		context.Background(), "calling "+backend,
		slog.Any("error", urlErr), slog.Any("wrapped", errors.Join(errors.New("x"), urlErr)),
		slog.Group("nested", slog.String("url", backend)),
		slog.Any("plain", errors.New("boom")), slog.Int("n", 1), slog.Any("nil", nil),
	)
	got := out.String()
	require.NotContains(t, got, "SECRETKEY")
	require.Contains(t, got, `"with":"https://mcp.example.com/s/REDACTED/mcp"`)
	require.Contains(t, got, `"plain":"boom"`)
	require.Contains(t, got, `"n":1`)
	require.Contains(t, got, "redact_test.go", "the source location must be the caller's")
	require.False(t, logger.Enabled(context.Background(), slog.LevelDebug))
}

// 標準のハンドラが記録できる値で panic しない。
func TestNewRedacting_NilErrorPointer(t *testing.T) {
	var out bytes.Buffer
	logger := slog.New(NewRedacting(slog.NewJSONHandler(&out, nil), util.NewURLRedactor()))
	var err *url.Error
	logger.ErrorContext(context.Background(), "x", slog.Any("error", err))
	require.Contains(t, out.String(), `"msg":"x"`)
}
