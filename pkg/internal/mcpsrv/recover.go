package mcpsrv

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// errInternalPanic は、リクエストの処理中に panic したときに呼び出し元へ返すエラー。
// panic の値には外部から来たデータ（バックエンドの応答、spec の断片）が入り得るので、
// 文言には含めない。詳細はサーバーのログに残す。
var errInternalPanic = &jsonrpc.Error{
	Code:    jsonrpc.CodeInternalError,
	Message: "internal error",
}

// recoverToError は fn を呼び、panic したらログに残してエラーに変換する。エラーは tools/list などの
// 応答に載ることがあるので、errInternalPanic と同じく panic の値を文言に含めない。
//
// ゲートウェイが完全には制御できない入力（取得した spec、バックエンドの応答、Agent Card）を
// 扱う処理を包む。こうした処理の多くは HTTP ハンドラの外（MCP SDK の jsonrpc2 の
// ゴルーチン、spec の再取得、起動時の初期化）で動き、そこでの panic は
// middleware.Recover に届かず、プロセスごと落ちる。
func recoverToError(ctx context.Context, what string, fn func() error) (rErr error) {
	defer func() {
		if r := recover(); r != nil {
			logPanic(ctx, what, r)
			rErr = panicError(what)
		}
	}()
	return fn()
}

// panicError は、what の処理が panic したことだけを伝えるエラーを返す。
func panicError(what string) error {
	return fmt.Errorf("%s: internal error (panic); see the server log", what)
}

func logPanic(ctx context.Context, what string, r any, attrs ...any) {
	attrs = append(attrs,
		slog.String("what", what),
		slog.Any("panic", r),
		slog.String("stack", string(debug.Stack())),
	)
	slog.ErrorContext(ctx, "recovered from panic", attrs...)
}

// newRecoverMiddleware は、内側のミドルウェアとハンドラの panic を JSON-RPC の
// Internal error に変換するミドルウェアを返す。
//
// MCP のハンドラは SDK の jsonrpc2 のゴルーチンで動くので、HTTP の middleware.Recover は
// 効かない。バックエンドの応答や spec から作ったツールの処理で panic すると、1 つの
// リクエストで全サーバーが止まる。
func newRecoverMiddleware(server string) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(
			ctx context.Context, method string, req mcp.Request,
		) (res mcp.Result, rErr error) {
			defer func() {
				if r := recover(); r != nil {
					logPanic(ctx, "mcp request", r,
						slog.String("server", server), slog.String("method", method))
					res, rErr = nil, errInternalPanic
				}
			}()
			return next(ctx, method, req)
		}
	}
}

// recoverSpecPanic は defer で呼び、spec の処理中の panic を *rErr に変換する。
func recoverSpecPanic(ctx context.Context, what string, rErr *error) {
	if r := recover(); r != nil {
		logPanic(ctx, what, r)
		*rErr = panicError(what)
	}
}
