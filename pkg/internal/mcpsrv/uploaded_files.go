package mcpsrv

import (
	"context"
	"slices"
	"sync"

	"github.com/nonchan7720/manifold/pkg/services/guardrail"
)

// uploadedFiles は、1 回の tools/call がメディアストレージへ保存したファイルと、base64 の
// テキストで返すファイルを集める。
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

// recordUploadedFile は、結果を見るだけでは検査できないファイルを記録する。ctx が withUploadedFiles のもので
// なければ何もしない。中身の用意に大きなメモリを使うことがあるので、file は記録するときだけ呼ぶ。
func recordUploadedFile(ctx context.Context, file func() guardrail.File) {
	if u, ok := ctx.Value(uploadedFilesKey{}).(*uploadedFiles); ok {
		f := file()
		u.mu.Lock()
		defer u.mu.Unlock()
		u.files = append(u.files, f)
	}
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
