package storage

import (
	"context"
	"io"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
)

type fakeMediaService struct {
	enabled bool
	doFunc  func(ctx context.Context, data []byte, contentType string) (string, string, error)
}

func (f *fakeMediaService) SaveContent(
	ctx context.Context,
	data []byte,
	contentType string,
) (string, string, error) {
	return f.doFunc(ctx, data, contentType)
}

func (f *fakeMediaService) AccessCheck(ctx context.Context) error { return nil }

func (f *fakeMediaService) Enabled() bool { return f.enabled }

func (f *fakeMediaService) DownloadContent(
	ctx context.Context,
	id string,
) (io.ReadCloser, string, error) {
	return nil, "", nil
}

// base64 として読めるデータも、推測で戻さずにそのまま保存する。
func TestContentManagementService_SaveContent_PassesDataAsIs(t *testing.T) {
	for _, data := range []string{"raw-image-bytes!!!", "aGk=", "abcd"} {
		var gotData []byte
		service := &fakeMediaService{
			doFunc: func(_ context.Context, data []byte, _ string) (string, string, error) {
				gotData = data
				return "id", "https://storage.example.com/id", nil
			},
		}
		u, err := url.Parse("https://example.com")
		require.NoError(t, err)
		id, mediaURL, err := NewContentManagementService(u, service).SaveContent(
			context.Background(), []byte(data), "image/png",
		)
		require.NoError(t, err)
		require.Equal(t, "id", id)
		require.Equal(t, "https://example.com/id", mediaURL)
		require.Equal(t, data, string(gotData))
	}
}
