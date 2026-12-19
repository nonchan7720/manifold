package middleware

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/golang-jwt/jwt/v5"
	"github.com/n-creativesystem/go-packages/lib/trace"
	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/nonchan7720/manifold/pkg/internal/contexts"
)

// TokenVerifier verifies a downstream Bearer token and returns its claims.
// identity.JWTVerifier satisfies it.
type TokenVerifier interface {
	Verify(ctx context.Context, token string) (jwt.MapClaims, error)
}

// JWTOption customizes JWT.
type JWTOption func(*jwtOptions)

type jwtOptions struct {
	verifiers map[string]TokenVerifier
	publicURL string
}

// WithJWTPublicURL は 401 の resource_metadata を、リクエストの Host /
// X-Forwarded-Proto ではなく gateway.publicURL から作るようにする。空なら従来どおり。
func WithJWTPublicURL(publicURL string) JWTOption {
	return func(o *jwtOptions) {
		o.publicURL = publicURL
	}
}

// WithTokenVerifiers makes JWT verify the Bearer token of the servers named in
// verifiers (mcpServers.<name>.auth.jwt) instead of only requiring its
// presence. Servers without an entry keep the pass-through behavior.
func WithTokenVerifiers(verifiers map[string]TokenVerifier) JWTOption {
	return func(o *jwtOptions) {
		o.verifiers = verifiers
	}
}

// JWT requires a Bearer token on the request to a configured server. By
// default the token is only checked for presence and passed through for the
// backend to verify; a server with a verifier (WithTokenVerifiers) has it
// verified here, and a token that fails is rejected with 401.
func JWT(
	servers config.Servers,
	pathValueName string,
	opts ...JWTOption,
) func(http.Handler) http.Handler {
	var o jwtOptions
	for _, opt := range opts {
		opt(&o)
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := r.Context()
			ctx = trace.StartSpan(ctx, "Middleware/JWT")
			defer func() { trace.EndSpan(ctx, nil) }()

			srvName := r.PathValue(pathValueName)
			_, ok := servers[srvName]
			if !ok {
				// どうせ後ろでエラーになるのでここでは何もしない
				next.ServeHTTP(w, r)
				return
			}
			tokenStr := ExtractBearerToken(r)
			if tokenStr == "" {
				unauthorized(w, r, o.publicURL)
				return
			}
			if verifier, ok := o.verifiers[srvName]; ok {
				claims, err := verifier.Verify(ctx, tokenStr)
				if err != nil {
					slog.WarnContext(ctx, "JWT: downstream token verification failed",
						slog.String("server", srvName), slog.String("error", err.Error()))
					unauthorized(w, r, o.publicURL)
					return
				}
				ctx = contexts.ToTokenClaims(ctx, claims)
			}
			ctx = contexts.ToRequestAuthHeader(ctx, tokenStr)
			*r = *r.WithContext(ctx)
			next.ServeHTTP(w, r)
		})
	}
}

func unauthorized(w http.ResponseWriter, r *http.Request, publicURL string) {
	w.Header().Set("WWW-Authenticate", fmt.Sprintf(
		`Bearer resource_metadata="%s"`,
		ProtectedResourceMetadataURL(r, publicURL),
	))
	http.Error(w, "Unauthorized", http.StatusUnauthorized)
}

// ProtectedResourceMetadataURL builds the RFC 9728 resource metadata URL for
// r's host/scheme, used as the WWW-Authenticate challenge's
// resource_metadata parameter (RFC 6750) on a 401. publicURL（gateway.publicURL）が
// 空でなければ、Host / X-Forwarded-Proto の代わりにそれを使う。
func ProtectedResourceMetadataURL(r *http.Request, publicURL string) string {
	var origin string
	if publicURL != "" {
		origin = strings.TrimRight(publicURL, "/")
	} else {
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		// リバプロがいる場合
		if forwardedProto := r.Header.Get("X-Forwarded-Proto"); forwardedProto != "" {
			scheme = forwardedProto
		}
		origin = fmt.Sprintf("%s://%s", scheme, r.Host)
	}
	base := origin + "/.well-known/oauth-protected-resource"
	// 登録されているルートは /.well-known/oauth-protected-resource/mcp/{name} だけなので、
	// /mcp/<name>[/...] のリクエストにはサーバー別の URL を案内する。
	if rest, ok := strings.CutPrefix(r.URL.Path, "/mcp/"); ok {
		name, _, _ := strings.Cut(rest, "/")
		if name != "" {
			return base + "/mcp/" + url.PathEscape(name)
		}
	}
	return base
}

// ExtractBearerToken は Authorization ヘッダーから Bearer トークンを取り出す。
// 無ければ空文字を返す。
func ExtractBearerToken(r *http.Request) string {
	value := r.Header.Get("Authorization")
	if token, ok := strings.CutPrefix(value, "Bearer "); ok {
		return token
	}
	return ""
}
