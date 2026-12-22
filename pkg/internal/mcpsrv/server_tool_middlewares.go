package mcpsrv

import (
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonchan7720/manifold/pkg/config"
)

// ServerToolMiddlewares returns the tool middlewares every server gets, in
// the order AddReceivingMiddleware expects within one call (outermost first):
//
//	recover → metrics → audit → recover → authz (from authzMiddlewares) → inner → tool filter → result filter
//
// recover turns a panic into a JSON-RPC internal error (see
// newRecoverMiddleware). It appears twice: once outermost, so nothing a
// request reaches can take the process down, and once inside metrics and
// audit, so a call that panicked further in is still counted and recorded
// as a failed call. The tool call event middleware (toolMetrics, the
// outermost of authzMiddlewares) recovers on its own for the same reason.
// Each of audit, tool filter and result filter is left out when its
// configuration doesn't turn it on (no audit logger, no include / exclude /
// overrides, no tools.resultFilter).
// The tool filter sits outside the backend so every outer layer sees the
// exposed names (on a reverse server it leaves the gateway's own
// create_pairing_code alone); inner (the service agents middleware) sits
// outside the filter, so the <agent>__<skill> tools it adds are never
// filtered or renamed while a backend tool that merely shares their prefix
// still is; audit sits outside authz so denied calls are recorded too.
// The result filter (tools.resultFilter) is innermost: it sees the backend's
// original tool names like tools.include / exclude do, and everything
// outside it — the guardrail and audit included — sees the filtered result
// and the expression the caller sent.
func ServerToolMiddlewares(
	name string,
	server *config.Server,
	authzMiddlewares []mcp.Middleware,
	audit *AuditLogger,
	inner ...mcp.Middleware,
) []mcp.Middleware {
	var (
		tools   *config.ToolsConfig
		service = name
	)
	if server != nil {
		tools, service = server.Tools, server.ServiceCode()
	}
	// メトリクスは（recover を除いて）最も外側に置き、拒否された呼び出しも含めて計測する。
	out := []mcp.Middleware{newRecoverMiddleware(name), newToolMetricsMiddleware(name)}
	if m := newAuditMiddleware(name, service, audit); m != nil {
		out = append(out, m)
	}
	out = append(out, newRecoverMiddleware(name))
	out = append(out, authzMiddlewares...)
	out = append(out, inner...)
	var builtin []string
	if server != nil && server.IsReverseBackend() {
		// create_pairing_code is registered by the gateway itself
		// (registerPairingTool), not by the tab: it has to stay listed and
		// callable whatever tools.include / exclude say, or nobody can pair.
		builtin = append(builtin, createPairingCodeToolName)
	}
	if m := newToolFilterMiddleware(tools, builtin...); m != nil {
		out = append(out, m)
	}
	if tools != nil {
		// 登録時に持たせたフィールド一覧（_meta）を読むのは、ゲートウェイ自身がツールを
		// 登録する OpenAPI モードのサーバーだけ。
		if m := newResultFilterMiddleware(
			name, tools.ResultFilter, server.IsOpenAPI(), builtin...,
		); m != nil {
			out = append(out, m)
		}
	}
	return out
}
