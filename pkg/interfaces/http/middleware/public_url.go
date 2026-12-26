package middleware

import (
	"context"
	"net/http"
	"strings"
)

type publicURLKey struct{}

// PublicURL は、クライアントから見たゲートウェイの URL（gateway.publicURL。スキームとホスト）を
// 要求の context に入れる。BaseURL がこれを使う。空なら何もしない。
func PublicURL(publicURL string, next http.Handler) http.Handler {
	if publicURL == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// コピーを渡すと、ServeMux が書き込む Pattern が外側の otelhttp から見えず、
		// メトリクスとスパンから http.route が消える。元の要求を書き換える。
		*r = *r.WithContext(context.WithValue(r.Context(), publicURLKey{}, publicURL))
		next.ServeHTTP(w, r)
	})
}

// HasPublicURL は、gateway.publicURL が設定されているかを返す。
func HasPublicURL(ctx context.Context) bool {
	_, ok := ctx.Value(publicURLKey{}).(string)
	return ok
}

// BaseURL は、クライアントに案内するゲートウェイの URL（スキームとホスト。末尾に / は付かない）を
// 返す。
//
// gateway.publicURL が無ければ、要求の Host と X-Forwarded-Proto から組み立てる。どちらも
// 呼び出し側が自由に付けられる値なので、他の利用者に影響する用途では信頼できない。
func BaseURL(r *http.Request) string {
	if publicURL, ok := r.Context().Value(publicURLKey{}).(string); ok {
		return publicURL
	}
	return RequestBaseURL(r)
}

// RequestBaseURL は、gateway.publicURL を使わず、要求の Host と X-Forwarded-Proto だけから
// URL を組み立てる。通常は BaseURL を使う。
func RequestBaseURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	// リバースプロキシを多段に通ると「https, http」のように並ぶ。先頭がクライアントに最も近い。
	forwarded, _, _ := strings.Cut(r.Header.Get("X-Forwarded-Proto"), ",")
	// 大文字小文字は受け取ったまま使う。変えると、1.32.x 以前が同じヘッダーから組み立てて上流に
	// 渡したコールバック URL と一致しなくなる。
	forwarded = strings.TrimSpace(forwarded)
	switch strings.ToLower(forwarded) {
	case "http", "https":
		scheme = forwarded
	}
	return scheme + "://" + r.Host
}
