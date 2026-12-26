package mcpsrv

import (
	"context"
	"slices"
	"sync"

	"github.com/nonchan7720/manifold/pkg/services/guardrail"
)

// uploadedFiles は、1 回の tools/call がメディアストレージへ保存したファイルと、base64 の
// テキストで返すボディを集める。
//
// 保存したファイルは結果に resource_link（ダウンロード URL）としてだけ現れるので、結果を見る
// だけではガードレールで中身を検査できない。保存する側（newResourceLink）が ctx 経由で渡す。
type uploadedFiles struct {
	// checkFiles は、ファイルを検査に送るかどうか。送らなければ files には記録しない。
	checkFiles bool

	mu      sync.Mutex
	files   []guardrail.File
	encoded []encodedText
}

// encodedText は、base64 のテキスト text で返すボディ。
type encodedText struct {
	text string
	// readable は、text の代わりにテキストとして検査に送るボディ。nil なら送らない（files で検査する）。
	readable []byte
}

type uploadedFilesKey struct{}

// withUploadedFiles は、以後の保存を集める ctx を返す。
func withUploadedFiles(ctx context.Context, checkFiles bool) context.Context {
	return context.WithValue(ctx, uploadedFilesKey{}, &uploadedFiles{checkFiles: checkFiles})
}

// recordUploadedFile は、結果を見るだけでは検査できないファイルを記録する。ctx が withUploadedFiles のもので
// ないか、ファイルを検査に送らなければ何もしない。中身の用意に大きなメモリを使うことがあるので、file は記録するときだけ呼ぶ。
func recordUploadedFile(ctx context.Context, file func() guardrail.File) {
	if u, ok := ctx.Value(uploadedFilesKey{}).(*uploadedFiles); ok && u.checkFiles {
		f := file()
		u.mu.Lock()
		defer u.mu.Unlock()
		u.files = append(u.files, f)
	}
}

// recordEncodedFile は、base64 のテキスト text で返すファイルを記録する。readable が nil でなければ、
// text の代わりに readable をテキストとして検査する。
func recordEncodedFile(
	ctx context.Context, text string, readable []byte, file func() guardrail.File,
) {
	recordUploadedFile(ctx, file)
	u, ok := ctx.Value(uploadedFilesKey{}).(*uploadedFiles)
	if !ok || (readable == nil && !u.checkFiles) {
		return // ファイルとして検査しないので、text をそのまま検査に送る
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.encoded = append(u.encoded, encodedText{text: text, readable: readable})
}

// takeEncodedText は、text が記録した base64 なら、その記録を取り出す。base64 のままテキストとして
// 検査しても中身が分からず、files と両方で送ると、ガードレールが受け付ける大きさを超えやすい。
//
// 1 つの記録は 1 回だけ使う。同じ文字列の別のテキストが結果にあれば、そちらはそのまま検査する。
func takeEncodedText(ctx context.Context, text string) (_ encodedText, ok bool) {
	u, ok := ctx.Value(uploadedFilesKey{}).(*uploadedFiles)
	if !ok {
		return encodedText{}, false
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	i := slices.IndexFunc(u.encoded, func(e encodedText) bool { return e.text == text })
	if i < 0 {
		return encodedText{}, false
	}
	taken := u.encoded[i]
	u.encoded = slices.Delete(u.encoded, i, i+1)
	return taken, true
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
