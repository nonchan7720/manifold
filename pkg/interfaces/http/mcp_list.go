package httphandler

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"sort"

	"github.com/n-creativesystem/go-packages/lib/trace"
	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/nonchan7720/manifold/pkg/internal/mcpsrv"
	"github.com/nonchan7720/manifold/pkg/services/authz"
)

// ToolCataloger resolves a server's full tool catalog for the admin listing
// (?tools=true), independent of the per-caller tools/list authz filtering
// NewAuthzMiddleware applies on the mcp.Server path.
type ToolCataloger interface {
	ToolCatalog(ctx context.Context, name string) ([]mcpsrv.ToolInfo, error)
}

// mcpToolEntry is one tool of a server's catalog. For an OpenAPI server,
// Name is the operationId-derived tool name and Summary / Description are
// the operation's summary and description verbatim. Summary and Description
// are always present, as "" when the source has no value for them (e.g. an
// MCP backend has no summary; an operation may omit either field).
type mcpToolEntry struct {
	Name        string `json:"name"`
	Summary     string `json:"summary"`
	Description string `json:"description"`
}

// mcpServiceEntry is the service a server belongs to. Code is the value the
// authz decision input carries as service (the server name when
// service.code is unset); Name is the display name (Code when service.name
// is unset), for grouping servers of the same service in a UI.
type mcpServiceEntry struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

type mcpServerEntry struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Service     mcpServiceEntry `json:"service"`
	Tools       *[]mcpToolEntry `json:"tools,omitempty"`
	Dynamic     bool            `json:"dynamic,omitempty"`
	// AuthRequired は、呼び出し元の認証が要るため一覧では問い合わせなかったサーバー。
	// 旧クライアントが取得失敗として扱えるよう、Error も併せて設定する。
	AuthRequired bool   `json:"authRequired,omitempty"`
	Error        string `json:"error,omitempty"`
	// ErrorDetails は Error の内容（理由と取得方法）。
	ErrorDetails string `json:"errorDetails,omitempty"`
}

// errAuthRequired は呼び出し元の認証が要るサーバーの Error に入れる固定文言。
const errAuthRequired = "authentication required"

type MCPHandler struct {
	servers  []*config.Server
	catalog  ToolCataloger
	authzCfg config.AuthzConfig
	decider  authz.Decider
}

// NewMCPHandler builds an MCPHandler. decider is nil when authzCfg.Enabled
// is false; it must be non-nil whenever authzCfg.Enabled is true, since
// allowToolCatalog denies (fails closed) rather than dereferencing a nil
// Decider.
func NewMCPHandler(
	cfg config.Servers, catalog ToolCataloger, authzCfg config.AuthzConfig, decider authz.Decider,
) *MCPHandler {
	servers := make([]*config.Server, 0, len(cfg))
	for _, srv := range cfg {
		servers = append(servers, srv)
	}
	sort.Slice(servers, func(i, j int) bool { return servers[i].Name < servers[j].Name })
	return &MCPHandler{servers: servers, catalog: catalog, authzCfg: authzCfg, decider: decider}
}

// allowToolCatalog reports whether r may read the unfiltered tool catalog,
// delegating the decision to h.decider. Fails closed: a missing/unresolvable
// identity denies without querying the Decider, and a nil Decider or a
// Decider error both deny. The 403 body stays generic, so the reason (which
// names the header at fault) is only ever logged.
func (h *MCPHandler) allowToolCatalog(ctx context.Context, r *http.Request) bool {
	principal, err := authz.PrincipalFromHeader(
		r.Header, h.authzCfg.Headers, h.authzCfg.Input.FromHeaders,
	)
	if err != nil {
		slog.InfoContext(ctx, "authz decision",
			slog.String("method", "GET /mcp/list?tools=true"),
			slog.String("decision", "deny"),
			slog.String("reason", authz.DenyReason(err)), slog.Any("error", err))
		return false
	}
	if h.decider == nil {
		return false
	}
	allowed, err := h.decider.AllowCatalog(ctx, principal)
	if err != nil {
		return false
	}
	return allowed
}

// toolCatalogFields resolves the tools/dynamic/authRequired/error portion of
// srv's listing entry. Reverse-transport servers have no catalog until a
// browser connects, so they're reported as dynamic instead of queried.
// Servers that need the caller's own token (forwardCallerToken / oauth2) are
// reported as authRequired instead of queried: /mcp/list passes no JWT
// middleware and spans many servers, and one caller token is only valid for
// one server, so it must never be forwarded to every backend.
func (h *MCPHandler) toolCatalogFields(
	ctx context.Context, srv *config.Server,
) (tools *[]mcpToolEntry, dynamic, authRequired bool, errMsg string) {
	if srv.IsReverseBackend() {
		return nil, true, false, ""
	}
	if srv.RequiresCallerAuth() {
		return nil, false, true, errAuthRequired
	}
	infos, err := h.catalog.ToolCatalog(ctx, srv.Name)
	if err != nil {
		return nil, false, false, err.Error()
	}
	entries := make([]mcpToolEntry, len(infos))
	for i, info := range infos {
		entries[i] = mcpToolEntry{
			Name:        info.Name,
			Summary:     info.Summary,
			Description: info.Description,
		}
	}
	return &entries, false, false, ""
}

func (h *MCPHandler) MCPList(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ctx = trace.StartSpan(ctx, "MCPHandler/MCPList")
	var err error
	defer func() { trace.EndSpan(ctx, err) }()

	includeTools := r.URL.Query().Get("tools") == "true"
	if includeTools && h.authzCfg.Enabled &&
		!authz.BypassRequested(r.Header, h.authzCfg.Headers) && !h.allowToolCatalog(ctx, r) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "forbidden"})
		return
	}

	type response struct {
		MCP []mcpServerEntry `json:"mcp"`
	}
	resp := response{MCP: make([]mcpServerEntry, len(h.servers))}
	for idx, srv := range h.servers {
		entry := mcpServerEntry{
			Name:        srv.Name,
			Description: srv.Description,
			Service:     mcpServiceEntry{Code: srv.ServiceCode(), Name: srv.ServiceName()},
		}
		if includeTools {
			entry.Tools, entry.Dynamic, entry.AuthRequired, entry.Error = h.toolCatalogFields(
				ctx,
				srv,
			)
			if entry.AuthRequired {
				entry.ErrorDetails = authRequiredDetails(srv.Name)
			}
		}
		resp.MCP[idx] = entry
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(&resp)
}

// authRequiredDetails は authRequired のサーバーについて、問い合わせなかった理由と
// ツールの取得方法を返す。トークンなどの秘匿値は含めない。
func authRequiredDetails(name string) string {
	return fmt.Sprintf(
		"this server needs the caller's own token, which is valid for this server only and "+
			"is not forwarded from /mcp/list; list its tools with tools/list on /mcp/%s "+
			"using a token for this server", name)
}
