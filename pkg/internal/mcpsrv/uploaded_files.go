package mcpsrv

import (
	"context"
	"slices"
	"sync"

	"github.com/nonchan7720/manifold/pkg/services/guardrail"
)

// opaqueFiles は、1 回の tools/call の結果に、中身の分かる形で現れないファイルを集める。
//
// メディアストレージへ保存したファイルは resource_link（ダウンロード URL）として、保存先が無いときの
// PDF などは base64 の文字列としてだけ現れるので、結果を見るだけではガードレールで中身を検査できない。
// content を作る側（newResourceLink と generateContent）が ctx 経由で渡す。
type opaqueFiles struct {
	mu    sync.Mutex
	files []guardrail.File
}

type opaqueFilesKey struct{}

// withOpaqueFiles は、以後のファイルを集める ctx を返す。
func withOpaqueFiles(ctx context.Context) context.Context {
	return context.WithValue(ctx, opaqueFilesKey{}, &opaqueFiles{})
}

// recordOpaqueFile は、file を記録する。ctx が withOpaqueFiles のもので
// なければ何もしない。
func recordOpaqueFile(ctx context.Context, file guardrail.File) {
	if u, ok := ctx.Value(opaqueFilesKey{}).(*opaqueFiles); ok {
		u.mu.Lock()
		defer u.mu.Unlock()
		u.files = append(u.files, file)
	}
}

// opaqueFilesFrom は、ctx に集めたファイルを返す。
func opaqueFilesFrom(ctx context.Context) []guardrail.File {
	u, ok := ctx.Value(opaqueFilesKey{}).(*opaqueFiles)
	if !ok {
		return nil
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	return slices.Clone(u.files)
}
