package cmd

import (
	"net/http"

	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/nonchan7720/manifold/pkg/interfaces/http/middleware"
)

// webOriginMiddleware は、呼び出し元を確かめずに運用者の資格情報や権限で動くサーバー
// （config.Server.AcceptsUnverifiedCaller）へ、Web ページから届いた要求を拒否する。
//
// ゲートウェイは任意の Origin に CORS を許可し、トークンの値も検証しないので、拒否しないと、
// 利用者のブラウザが開いた任意のサイトが、ローカルや社内網のゲートウェイのツールを運用者の
// 資格情報で呼べる。gateway.allowedOrigins の Origin は通す。
//
// 呼び出し元のトークンを検証するか上流へ渡すサーバーは対象にしない。ページは利用者のトークンを
// 持っていないので呼べず、OAuth でログインするブラウザのクライアントは正当に使う。
func webOriginMiddleware(
	servers config.Servers,
	gateway config.Gateway,
	pathValueName string,
) func(http.Handler) http.Handler {
	staticPairing := gateway.Edge.WithDefaults().IsStaticPairing()
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			srv, exists := servers[r.PathValue(pathValueName)]
			if exists && acceptsUnverifiedCaller(srv, staticPairing) &&
				!gateway.AllowsOrigin(r.Header.Get("Origin")) &&
				middleware.RejectWebPageOrigin(w, r) {
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// acceptsUnverifiedCaller は config.Server.AcceptsUnverifiedCaller に、ペアリングの方式で
// 決まる reverse サーバーの扱いを加えたもの。remote ペアリングは identity で呼び出し元を
// 確かめ、static ペアリング（ローカル専用）は確かめない。
func acceptsUnverifiedCaller(srv *config.Server, staticPairing bool) bool {
	if srv.IsReverseBackend() {
		return staticPairing
	}
	return srv.AcceptsUnverifiedCaller()
}
