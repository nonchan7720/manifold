package mcpsrv

import (
	"context"
	"slices"
	"sync"

	"github.com/nonchan7720/manifold/pkg/infrastructure/storage"
	"github.com/nonchan7720/manifold/pkg/services/guardrail"
)

// uploadedFiles は、1 回の tools/call がメディアストレージへ保存したファイルを集める。
//
// 保存したファイルは結果に resource_link（ダウンロード URL）としてだけ現れるので、結果を見る
// だけではガードレールで中身を検査できない。保存する側（newResourceLink）が ctx 経由で渡す。
type uploadedFiles struct {
	mu    sync.Mutex
	files []guardrail.File
}

type uploadedFilesKey struct{}

// withUploadedFiles は、以後の保存を集める ctx を返す。
func withUploadedFiles(ctx context.Context) context.Context {
	return context.WithValue(ctx, uploadedFilesKey{}, &uploadedFiles{})
}

// recordUploadedFile は、保存したファイルを記録する。data は保存するときに渡したもの。ctx が
// withUploadedFiles のものでなければ何もしない（大きなファイルを無駄にデコードしない）。
func recordUploadedFile(ctx context.Context, id, contentType string, data []byte) {
	u, ok := ctx.Value(uploadedFilesKey{}).(*uploadedFiles)
	if !ok {
		return
	}
	file := guardrail.File{URI: id, MIMEType: contentType, Data: storage.StoredContent(data)}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.files = append(u.files, file)
}

// uploadedFilesFrom は、ctx に集めたファイルを返す。
func uploadedFilesFrom(ctx context.Context) []guardrail.File {
	u, ok := ctx.Value(uploadedFilesKey{}).(*uploadedFiles)
	if !ok {
		return nil
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	return slices.Clone(u.files)
}
