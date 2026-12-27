package storage

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/smithy-go"
	"github.com/nonchan7720/manifold/pkg/infrastructure/aws"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// SDK のエラー文は、接続の失敗では URL、権限の不足では ARN の形でオブジェクトキーを含む。ファイルの ID は、
// エラー文とスパンに残さない。
func TestS3Service_SDKError_OmitsFileID(t *testing.T) {
	t.Setenv("AWS_S3_FORCE_PATH_STYLE", "true")
	var requestPath string
	denied := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestPath = r.URL.Path
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusForbidden)
		_, _ = fmt.Fprintf(w, `<Error><Code>AccessDenied</Code><Message>User is not authorized `+
			`to perform this action on resource: "arn:aws:s3::%s"</Message></Error>`, r.URL.Path)
	}))
	t.Cleanup(denied.Close)
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()

	exporter := tracetest.NewInMemoryExporter()
	original := otel.GetTracerProvider()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter)))
	t.Cleanup(func() { otel.SetTracerProvider(original) })

	newService := func(endpoint string) MediaService {
		return NewS3Uploader(aws.NewS3Client(awssdk.Config{
			Region:           "us-east-1",
			Credentials:      credentials.NewStaticCredentialsProvider("key", "secret", ""),
			BaseEndpoint:     awssdk.String(endpoint),
			RetryMaxAttempts: 1,
		}), "bucket", "FILE-PREFIX")
	}
	requireNoID := func(t *testing.T, err error, id string) {
		t.Helper()
		require.Error(t, err)
		require.NotContains(t, err.Error(), id)
		spans := exporter.GetSpans()
		require.NotEmpty(t, spans)
		require.NotContains(t, fmt.Sprintf("%+v", spans), id)
	}

	const id = "01931b1e-7c4a-7000-8000-0123456789ab.png"
	t.Run("download denied", func(t *testing.T) {
		exporter.Reset()
		_, _, err := newService(denied.URL).DownloadContent(t.Context(), id)
		requireNoID(t, err, id)
		var apiErr smithy.APIError
		require.ErrorAs(t, err, &apiErr)
		require.Equal(t, "AccessDenied", apiErr.ErrorCode())
		require.Contains(t, err.Error(), "not authorized")
	})
	t.Run("download connection refused", func(t *testing.T) {
		exporter.Reset()
		_, _, err := newService(closed.URL).DownloadContent(t.Context(), id)
		requireNoID(t, err, id)
		require.Contains(t, err.Error(), closed.URL)
	})
	t.Run("upload denied", func(t *testing.T) {
		exporter.Reset()
		requestPath = ""
		_, _, err := newService(denied.URL).SaveContent(t.Context(), []byte("data"), "image/png")
		require.Contains(t, requestPath, "/bucket/FILE-PREFIX/")
		requireNoID(t, err, requestPath[len("/bucket/FILE-PREFIX/"):])
	})
	t.Run("upload connection refused", func(t *testing.T) {
		exporter.Reset()
		_, _, err := newService(closed.URL).SaveContent(t.Context(), []byte("data"), "image/png")
		requireNoID(t, err, "FILE-PREFIX/") // ID は毎回変わるので、直前のプレフィックスで確かめる
	})
}
