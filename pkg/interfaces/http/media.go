package httphandler

import (
	_ "embed"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strings"

	"github.com/n-creativesystem/go-packages/lib/trace"
	"github.com/nonchan7720/manifold/pkg/infrastructure/storage"
	"github.com/nonchan7720/manifold/pkg/internal/logging"
)

var (
	//go:embed media_404.html
	mediaNotFoundPage []byte
)

type MediaHandler struct {
	ContentManager *storage.ContentManagementService
}

func (m *MediaHandler) DownloadContent(w http.ResponseWriter, r *http.Request) {
	ctx := trace.StartSpan(r.Context(), "MediaHandler/DownloadContent")
	var err error
	defer func() { trace.EndSpan(ctx, err) }()
	w.Header().Set("X-Content-Type-Options", "nosniff")
	id := r.PathValue("id")
	// id はストレージのキーにそのまま使う。保存先の外を指し得る値は受け付けない。
	if id == "" || strings.ContainsAny(id, `/\`) || strings.Contains(id, "..") {
		err = fmt.Errorf("%s", http.StatusText(http.StatusNotFound))
		renderNotFoundPage(w)
		return
	}
	body, contentType, err := m.ContentManager.DownloadContent(ctx, id)
	if err != nil {
		slog.ErrorContext(ctx,
			"failed to content download",
			logging.WithStackTrace(err)...,
		)
		renderNotFoundPage(w)
		return
	}
	defer body.Close()
	setMediaHeaders(w.Header(), id, contentType)
	if _, err = io.Copy(w, body); err != nil {
		slog.ErrorContext(ctx,
			"failed to copy content to response",
			logging.WithStackTrace(err)...,
		)
		return
	}
}

// setMediaHeaders は、保存したコンテンツを配信するときのヘッダーを設定する。
//
// コンテンツは上流の API が返したもので、ゲートウェイと同じオリジンから配信する。HTML や SVG を
// ブラウザがページとして開くと、中のスクリプトがゲートウェイのオリジンで動くので、画像・音声・
// 動画・PDF・プレーンテキスト以外は、開かずにダウンロードさせる。
func setMediaHeaders(h http.Header, id, contentType string) {
	if contentType == "" {
		// 空のままだと、net/http が中身から判定して text/html などを付ける。
		contentType = "application/octet-stream"
	}
	h.Set("Content-Type", contentType)
	if isInlineMediaType(contentType) {
		return
	}
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{
		"filename": id,
	}))
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
}

func isInlineMediaType(contentType string) bool {
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return false
	}
	switch mediaType {
	case "application/pdf", "text/plain":
		return true
	case "image/png", "image/jpeg", "image/jpg", "image/gif", "image/webp",
		"image/avif", "image/bmp":
		return true // image/svg+xml はスクリプトを含み得るので入れない
	}
	return strings.HasPrefix(mediaType, "audio/") || strings.HasPrefix(mediaType, "video/")
}

func renderNotFoundPage(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write(mediaNotFoundPage) //nolint: errcheck
}
