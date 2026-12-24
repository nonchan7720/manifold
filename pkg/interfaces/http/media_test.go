package httphandler

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nonchan7720/manifold/pkg/infrastructure/storage"
	"github.com/stretchr/testify/require"
)

type stubMediaService struct {
	storage.MediaService
	contentType string
	ids         []string
}

func (s *stubMediaService) DownloadContent(
	_ context.Context, id string,
) (io.ReadCloser, string, error) {
	s.ids = append(s.ids, id)
	return io.NopCloser(strings.NewReader("<script>alert(1)</script>")), s.contentType, nil
}

func downloadMedia(
	t *testing.T,
	service *stubMediaService,
	path string,
) *httptest.ResponseRecorder {
	t.Helper()
	handler := &MediaHandler{ContentManager: storage.NewContentManagementService(nil, service)}
	mux := http.NewServeMux()
	mux.HandleFunc("/media/download/{id}", handler.DownloadContent)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))
	return rec
}

// 上流が返した HTML や SVG を、ゲートウェイのオリジンのページとして開かせない。
func TestMediaHandler_DownloadContent_Headers(t *testing.T) {
	for _, tt := range []struct {
		contentType, wantType string
		inline                bool
	}{
		{"image/png", "image/png", true},
		{"application/pdf", "application/pdf", true},
		{"text/plain; charset=utf-8", "text/plain; charset=utf-8", true},
		{"audio/mpeg", "audio/mpeg", true},
		{"video/mp4", "video/mp4", true},
		{"text/html", "text/html", false},
		{"Image/SVG+XML", "Image/SVG+XML", false},
		{"application/xhtml+xml", "application/xhtml+xml", false},
		{"", "application/octet-stream", false},
		{"not a type", "not a type", false},
	} {
		t.Run(tt.contentType, func(t *testing.T) {
			rec := downloadMedia(t, &stubMediaService{contentType: tt.contentType},
				"/media/download/abc.bin")

			require.Equal(t, http.StatusOK, rec.Code)
			require.Equal(t, tt.wantType, rec.Header().Get("Content-Type"))
			require.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
			if tt.inline {
				require.Empty(t, rec.Header().Get("Content-Disposition"))
				return
			}
			require.Equal(
				t,
				"attachment; filename=abc.bin",
				rec.Header().Get("Content-Disposition"),
			)
			require.Contains(t, rec.Header().Get("Content-Security-Policy"), "sandbox")
		})
	}
}

func TestMediaHandler_DownloadContent_RejectsIDOutsideTheStorage(t *testing.T) {
	for _, id := range []string{"..%2Fsecret", "a%2Fb", "a%5Cb", "..%5Csecret"} {
		service := &stubMediaService{contentType: "text/plain"}
		rec := downloadMedia(t, service, "/media/download/"+id)
		require.Equal(t, http.StatusNotFound, rec.Code, id)
		require.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"), id)
		require.Empty(t, service.ids, id)
	}
}
