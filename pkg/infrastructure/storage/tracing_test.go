package storage

import (
	"io"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/feature/s3/transfermanager"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// S3 の操作は自分のスパンを終え、呼び出し元のスパンは終わらせない。
func TestS3Service_EndsOnlyItsOwnSpan(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	original := otel.GetTracerProvider()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	otel.SetTracerProvider(provider)
	t.Cleanup(func() { otel.SetTracerProvider(original) })

	svc := NewS3Uploader(&stubS3API{
		uploadOutput:    &transfermanager.UploadObjectOutput{},
		getObjectOutput: &s3.GetObjectOutput{Body: io.NopCloser(strings.NewReader("data"))},
	}, "bucket", "prefix")
	ctx, parent := provider.Tracer("test").Start(t.Context(), "parent")
	id, _, err := svc.SaveContent(ctx, []byte("data"), "image/png")
	require.NoError(t, err)
	_, _, err = svc.DownloadContent(ctx, id)
	require.NoError(t, err)
	require.True(t, parent.IsRecording())

	ended := map[string]bool{}
	for _, span := range exporter.GetSpans() {
		ended[span.Name[strings.LastIndex(span.Name, "/")+1:]] = true
		require.Equal(t, parent.SpanContext().TraceID(), span.SpanContext.TraceID())
		// ID だけでファイルを取得できるので、スパンに載せない。
		for _, attr := range span.Attributes {
			require.NotContains(t, attr.Value.String(), id)
		}
	}
	require.True(t, ended["Upload"])
	require.True(t, ended["DownloadContent"])
}
