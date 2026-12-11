package oastomcptool

import (
	"context"
	"net/http"

	"github.com/nonchan7720/manifold/pkg/internal/contexts"
)

// buildEffectiveHeaders は、設定の headers と呼び出し元のトークンから、
// バックエンドへのリクエストに付けるヘッダーを組み立てる。
//
// 設定のキーは viper が小文字にして読み込む（headers.Authorization は "authorization" になる）。
// 正規化せずに呼び出し元のトークンを "Authorization" に足すと、同じヘッダーが別々のキーで並び、
// api.DoRequestWithBody が map を走査する順でどちらが届くかが変わってしまう。
// キーを正規化してから上書きし、呼び出し元のトークンを常に優先する。
func buildEffectiveHeaders(ctx context.Context, headers map[string]string) map[string]string {
	effective := make(map[string]string, len(headers)+1)
	for k, v := range headers {
		effective[http.CanonicalHeaderKey(k)] = v
	}
	if token := contexts.FromRequestAuthHeader(ctx); token != "" {
		effective["Authorization"] = "Bearer " + token
	}
	return effective
}
