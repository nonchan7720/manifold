package cmd

import (
	"log/slog"
	"net"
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
//
// mcpAuthMiddleware の内側に置く。トークンの無い要求には先に 401 が返るので、
// OAuth を自動検出するサーバーへも、ブラウザのクライアントがログインを始められる（検出は
// ログイン時に行うので、それまでは対象のサーバーに見える）。
func webOriginMiddleware(
	servers config.Servers,
	gateway config.Gateway,
	identities map[string]*config.IdentityProfile,
	pathValueName string,
) func(http.Handler) http.Handler {
	staticPairing := gateway.Edge.WithDefaults().IsStaticPairing()
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			srv, exists := servers[r.PathValue(pathValueName)]
			if exists && acceptsUnverifiedCaller(srv, staticPairing, identities) &&
				!gateway.AllowsOrigin(r.Header.Get("Origin")) &&
				middleware.RejectWebPageOrigin(w, r) {
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// mcpListWebOriginMiddleware は、/mcp/list?tools=true への Web ページからの要求を拒否する。
// ツールの一覧は、運用者の資格情報でバックエンドへ問い合わせて返す。server で指定した
// サーバーが呼び出し元のトークンを使う場合は、webOriginMiddleware と同じ理由で通す。
//
// DNS rebinding で同じオリジンになったページの GET には Origin が付かないので、ループバックで
// 受けた要求は Host も確かめる（/mcp/{name} では go-sdk が同じ検査をしている）。
func mcpListWebOriginMiddleware(
	servers config.Servers,
	gateway config.Gateway,
	identities map[string]*config.IdentityProfile,
	next http.Handler,
) http.Handler {
	staticPairing := gateway.Edge.WithDefaults().IsStaticPairing()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		srv, exists := servers[query.Get("server")]
		usesCallerToken := exists && !acceptsUnverifiedCaller(srv, staticPairing, identities)
		if usesCallerToken && !verifiesCallerJWT(srv) && len(srv.ExtraHeaders) > 0 &&
			middleware.ExtractBearerToken(r) == "" {
			// 一覧はトークンが無くても問い合わせるので、headers の資格情報だけで上流を呼ぶ。
			usesCallerToken = false
		}
		if query.Get("tools") == "true" && !usesCallerToken {
			if !gateway.AllowsOrigin(r.Header.Get("Origin")) &&
				middleware.RejectWebPageOrigin(w, r) {
				return
			}
			if isRebindingToLoopback(r) {
				slog.WarnContext(r.Context(),
					"rejected a request to a loopback address with a non-loopback Host",
					slog.String("host", r.Host))
				http.Error(w, "forbidden: invalid Host header", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// isRebindingToLoopback は、ループバックで受けた要求の Host がループバックでないかを返す。
func isRebindingToLoopback(r *http.Request) bool {
	addr, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	return ok && addr != nil &&
		config.IsLoopbackHost(hostWithoutPort(addr.String())) &&
		!config.IsLoopbackHost(hostWithoutPort(r.Host))
}

func hostWithoutPort(hostport string) string {
	if host, _, err := net.SplitHostPort(hostport); err == nil {
		return host
	}
	return hostport
}

// acceptsUnverifiedCaller は config.Server.AcceptsUnverifiedCaller に、ペアリングの方式で
// 決まる reverse サーバーの扱いを加えたもの。remote ペアリングは identity で呼び出し元を
// 確かめ、static ペアリング（ローカル専用）は確かめない。
//
// identity の source: header は、ヘッダーの値をそのまま利用者とみなす。hash を付けない値
// （ユーザー ID など）はページが推測して付けられるので、確かめないものとして扱う。hash は
// API キーのような秘密の値に使う設定なので、確かめるものとして扱う。
func acceptsUnverifiedCaller(
	srv *config.Server,
	staticPairing bool,
	identities map[string]*config.IdentityProfile,
) bool {
	if srv.IsReverseBackend() {
		profile := identities[srv.Identity]
		return staticPairing || (profile != nil &&
			profile.Source == config.IdentitySourceHeader && !profile.Hash)
	}
	return srv.AcceptsUnverifiedCaller()
}

func verifiesCallerJWT(srv *config.Server) bool {
	return srv.Auth != nil && srv.Auth.JWT != nil
}
