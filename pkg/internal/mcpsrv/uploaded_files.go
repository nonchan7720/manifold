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
	// encoded は、files のうち base64 のテキストで返すものの、そのテキスト。
	encoded []string
}

type uploadedFilesKey struct{}

// withUploadedFiles は、以後の保存を集める ctx を返す。
func withUploadedFiles(ctx context.Context) context.Context {
	return context.WithValue(ctx, uploadedFilesKey{}, &uploadedFiles{})
}

// recordUploadedFile は、結果を見るだけでは検査できないファイルを記録する。ctx が withUploadedFiles のもので
// なければ何もしない。中身の用意に大きなメモリを使うことがあるので、file は記録するときだけ呼ぶ。
func recordUploadedFile(ctx context.Context, file func() guardrail.File) {
	recordFile(ctx, "", file)
}

// recordEncodedFile は、base64 のテキスト text で返すファイルを記録する。
func recordEncodedFile(ctx context.Context, text string, file func() guardrail.File) {
	recordFile(ctx, text, file)
}

// recordFile はファイルを記録する。encoded は、base64 のテキストで返すもののそのテキスト（無ければ空）。
func recordFile(ctx context.Context, encoded string, file func() guardrail.File) {
	u, ok := ctx.Value(uploadedFilesKey{}).(*uploadedFiles)
	if !ok {
		return
	}
	f := file()
	u.mu.Lock()
	defer u.mu.Unlock()
	u.files = append(u.files, f)
	if encoded != "" {
		u.encoded = append(u.encoded, encoded)
	}
}

// isEncodedFile は、text が、ファイルとして記録したものの base64 かどうかを返す。テキストとしても
// 検査に送ると、同じ中身が 2 回分になり、ガードレールが受け付ける大きさを超えやすい。
func isEncodedFile(ctx context.Context, text string) bool {
	u, ok := ctx.Value(uploadedFilesKey{}).(*uploadedFiles)
	if !ok {
		return false
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	return slices.Contains(u.encoded, text)
}

// isUploadedFile は、id が、ファイルとして記録したものの保存 ID かどうかを返す。そのリンクの名前と
// 説明は newResourceLink が決めた文字列なので、テキストとして検査しない。
func isUploadedFile(ctx context.Context, id string) bool {
	return id != "" && slices.ContainsFunc(uploadedFilesFrom(ctx), func(f guardrail.File) bool {
		return f.URI == id
	})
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
