package mcpsrv

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// SessionResolver resolves the *mcp.ClientSession that should currently serve
// tools/call for a registered tool. Separating "which tools are registered"
// (from a past tools/list) from "which live session serves them" lets the
// backing session change (reconnect, tab reload) without re-registering
// tools, unlike MCPBackendClient.registerTools' closure-over-session
// structure. tool is the name of the tool being called.
type SessionResolver func(ctx context.Context, tool string) (*mcp.ClientSession, error)

// RegisterSessionTools registers each of tools on srv, forwarding tools/call
// to whatever session resolve returns at call time. If resolve fails (e.g. no
// live backend), the call returns a tool error carrying resolve's message
// rather than failing the RPC itself.
//
// tools come from a tab's tools/list, i.e. from an untrusted peer. A
// definition that (*mcp.Server).AddTool would panic on (no inputSchema, an
// inputSchema whose type is not "object", an unmarshalable outputSchema) is
// skipped with a warning instead of taking the whole gateway process down
// (AddTool runs outside any HTTP handler, so middleware.Recover never sees
// it). The remaining tools of the same tab are still registered.
//
// 検査と登録は addToolSafely が行う（x-mcp-header 注釈の検査と recover を含む）。
//
// callTimeout は 1 回の tools/call のタイムアウト（0 以下なら掛けない）。タブが時間内に
// 応答しなければ、RPC エラーではなくツールエラーを返す。呼び出し元自身がリクエストを
// キャンセルした場合は、その結果をそのまま返す。
func RegisterSessionTools(
	ctx context.Context,
	srv *mcp.Server,
	tools []*mcp.Tool,
	resolve SessionResolver,
	callTimeout time.Duration,
) {
	for _, tool := range tools {
		t := tool
		err := addToolSafely(
			srv,
			t,
			func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				session, err := resolve(ctx, req.Params.Name)
				if err != nil {
					result := &mcp.CallToolResult{}
					result.SetError(err)
					return result, nil
				}
				callCtx := ctx
				if callTimeout > 0 {
					var cancel context.CancelFunc
					callCtx, cancel = context.WithTimeout(ctx, callTimeout)
					defer cancel()
				}
				res, err := session.CallTool(callCtx, &mcp.CallToolParams{
					Name:      req.Params.Name,
					Arguments: req.Params.Arguments,
				})
				if err != nil && ctx.Err() == nil &&
					errors.Is(callCtx.Err(), context.DeadlineExceeded) {
					result := &mcp.CallToolResult{}
					result.SetError(fmt.Errorf(
						"the app did not respond within %s (callTimeout)", callTimeout,
					))
					return result, nil
				}
				return res, err
			},
		)
		if err != nil {
			name := ""
			if t != nil {
				name = t.Name
			}
			slog.WarnContext(ctx, "skipping app tool with an invalid definition",
				slog.String("tool", name), slog.String("error", err.Error()))
		}
	}
}
