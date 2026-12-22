package middleware

import (
	"net/http"

	"github.com/n-creativesystem/go-packages/lib/trace"
)

func CorsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		ctx = trace.StartSpan(ctx, "Middleware/CORS")
		defer func() { trace.EndSpan(ctx, nil) }()
		*r = *r.WithContext(ctx)

		// 1. 許可するオリジン（InspectorのURLに合わせて変更してください）
		w.Header().Set("Access-Control-Allow-Origin", "*")

		// 2. 許可するメソッドとヘッダ
		w.Header().Set("Access-Control-Allow-Methods", "*")
		w.Header().Set("Access-Control-Allow-Headers", "*")

		// Access-Control-Allow-Credentials は付けない。ゲートウェイは Cookie などの
		// ブラウザが自動で付ける資格情報を使わず、Bearer トークンは呼び出し側が明示的に
		// 付ける。ワイルドカードの Origin と併用すると、ブラウザは資格情報付きの応答を
		// 読ませないので、付けても意味が無い。

		// OPTIONSメソッド（プリフライトリクエスト）の場合はここで200を返して終了
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusOK)
			return
		}

		// それ以外の通常リクエストは次のハンドラ（ServeMux）へ渡す
		next.ServeHTTP(w, r)
	})
}
