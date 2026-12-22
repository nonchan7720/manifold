package httphandler

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"sort"

	"github.com/n-creativesystem/go-packages/lib/trace"
	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/nonchan7720/manifold/pkg/interfaces/http/middleware"
	"github.com/nonchan7720/manifold/pkg/internal/contexts"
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
// the operation's summary and description verbatim. For an MCP backend,
// Summary is the tool's title, else annotations.title, else
// _meta["manifold.summary"]; for an A2A agent, it is the skill's name.
// Summary and Description are always present, as "" when the source has no
// value for them (e.g. an MCP backend tool with none of the above; an
// operation may omit either field).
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
	// verifiers は auth.jwt を持つサーバーのトークン検証器（サーバー名がキー）。
	// server 指定の一覧でだけ使う。
	verifiers map[string]middleware.TokenVerifier
	// publicURL は gateway.publicURL。401 の resource_metadata に使う。
	publicURL string
}

// WithMCPPublicURL は 401 の resource_metadata を gateway.publicURL から作るようにする。
func WithMCPPublicURL(publicURL string) MCPHandlerOption {
	return func(h *MCPHandler) { h.publicURL = publicURL }
}

// MCPHandlerOption は NewMCPHandler の任意設定。
type MCPHandlerOption func(*MCPHandler)

// WithMCPTokenVerifiers は、server 指定の一覧で呼び出し元のトークンを検証するための
// 検証器を渡す。/mcp/<name> の middleware.WithTokenVerifiers と同じ map を渡す。
func WithMCPTokenVerifiers(verifiers map[string]middleware.TokenVerifier) MCPHandlerOption {
	return func(h *MCPHandler) { h.verifiers = verifiers }
}

// NewMCPHandler builds an MCPHandler. decider is nil when authzCfg.Enabled
// is false; it must be non-nil whenever authzCfg.Enabled is true, since
// allowToolCatalog denies (fails closed) rather than dereferencing a nil
// Decider.
func NewMCPHandler(
	cfg config.Servers, catalog ToolCataloger, authzCfg config.AuthzConfig, decider authz.Decider,
	opts ...MCPHandlerOption,
) *MCPHandler {
	servers := make([]*config.Server, 0, len(cfg))
	for _, srv := range cfg {
		servers = append(servers, srv)
	}
	sort.Slice(servers, func(i, j int) bool { return servers[i].Name < servers[j].Name })
	h := &MCPHandler{servers: servers, catalog: catalog, authzCfg: authzCfg, decider: decider}
	for _, opt := range opts {
		opt(h)
	}
	return h
}

// allowToolCatalog reports whether r may read the unfiltered tool catalog,
// delegating the decision to h.decider. Fails closed: a missing/unresolvable
// identity denies without querying the Decider, and a nil Decider or a
// Decider error both deny. The 403 body stays generic, so the reason (which
// names the header at fault) is only ever logged.
//
// scope は判定の対象範囲。server 指定の一覧のときだけ Server を持つ。
func (h *MCPHandler) allowToolCatalog(
	ctx context.Context, r *http.Request, scope authz.CatalogScope,
) bool {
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
	allowed, err := h.decider.AllowCatalog(ctx, principal, scope)
	if err != nil {
		return false
	}
	return allowed
}

// toolCatalogFields resolves the tools/dynamic/authRequired/error portion of
// srv's listing entry. Reverse-transport servers have no catalog until a
// browser connects, so they're reported as dynamic instead of queried.
// Servers that need the caller's own token (forwardCallerToken / oauth2 / tokenExchange) are
// reported as authRequired instead of queried: /mcp/list passes no JWT
// middleware and spans many servers, and one caller token is only valid for
// one server, so it must never be forwarded to every backend.
// single が true（server 指定）のときは、呼び出し元のトークンが ctx に入っているので、
// それらのサーバーも問い合わせる。
func (h *MCPHandler) toolCatalogFields(
	ctx context.Context, srv *config.Server, single bool,
) (tools *[]mcpToolEntry, dynamic, authRequired bool, errMsg string) {
	if srv.IsReverseBackend() {
		return nil, true, false, ""
	}
	if !single && srv.RequiresCallerAuth() {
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
		!authz.BypassRequested(r.Header, h.authzCfg.Headers) &&
		!h.allowToolCatalog(ctx, r, h.catalogScope(r)) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "forbidden"})
		return
	}

	type response struct {
		MCP []mcpServerEntry `json:"mcp"`
	}
	servers := h.servers
	_, single := r.URL.Query()["server"]
	if single {
		var ok bool
		if servers, ctx, ok = h.selectServer(ctx, w, r, includeTools); !ok {
			return
		}
	}
	resp := response{MCP: make([]mcpServerEntry, len(servers))}
	for idx, srv := range servers {
		entry := mcpServerEntry{
			Name:        srv.Name,
			Description: srv.Description,
			Service:     mcpServiceEntry{Code: srv.ServiceCode(), Name: srv.ServiceName()},
		}
		if includeTools {
			entry.Tools, entry.Dynamic, entry.AuthRequired, entry.Error = h.toolCatalogFields(
				ctx,
				srv,
				single,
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

// catalogScope は、カタログ判定の対象範囲を返す。server 指定が無ければゼロ値（全件）。
// 指定があれば、その名前のサーバーのサービスコードを引く。存在しない名前でも先に OPA へ
// 問い合わせるので（判定の前に存在の有無を漏らさないため）、そのときは要求された名前を
// server と service の両方に入れる。
func (h *MCPHandler) catalogScope(r *http.Request) authz.CatalogScope {
	name := r.URL.Query().Get("server")
	if name == "" {
		return authz.CatalogScope{}
	}
	for _, srv := range h.servers {
		if srv.Name == name {
			return authz.CatalogScope{Server: name, Service: srv.ServiceCode()}
		}
	}
	return authz.CatalogScope{Server: name, Service: name}
}

// selectServer は server 指定のサーバーを探し、includeTools なら呼び出し元のトークンを
// ctx に入れる。エラー応答を書いたときは ok=false を返す。
func (h *MCPHandler) selectServer(
	ctx context.Context, w http.ResponseWriter, r *http.Request, includeTools bool,
) ([]*config.Server, context.Context, bool) {
	name := r.URL.Query().Get("server")
	for _, srv := range h.servers {
		if srv.Name != name {
			continue
		}
		if includeTools {
			var ok bool
			if ctx, ok = h.withCallerToken(ctx, w, r, name); !ok {
				return nil, ctx, false
			}
		}
		return []*config.Server{srv}, ctx, true
	}
	writeListError(w, http.StatusNotFound, "not found")
	return nil, ctx, false
}

// withCallerToken は server 指定の一覧で、呼び出し元の Bearer をカタログ取得の ctx に入れる。
// 検証器があるサーバーはトークンを検証し（失敗・欠落は 401 を書いて ok=false）、
// 成功したらクレームも入れる。検証器が無ければ /mcp/<name> と同じく素通しする。
// トークンが無ければ何も入れない。失敗の詳細はログにだけ出し、トークンは出さない。
func (h *MCPHandler) withCallerToken(
	ctx context.Context, w http.ResponseWriter, r *http.Request, name string,
) (context.Context, bool) {
	token := middleware.ExtractBearerToken(r)
	verifier, hasVerifier := h.verifiers[name]
	if !hasVerifier {
		if token != "" {
			ctx = contexts.ToRequestAuthHeader(ctx, token)
		}
		return ctx, true
	}
	if token == "" {
		slog.InfoContext(ctx, "MCPList: bearer token required",
			slog.String("server", name))
		writeListUnauthorized(w, r, name, h.publicURL)
		return ctx, false
	}
	claims, err := verifier.Verify(ctx, token)
	if err != nil {
		slog.WarnContext(ctx, "MCPList: caller token verification failed",
			slog.String("server", name), slog.String("error", err.Error()))
		writeListUnauthorized(w, r, name, h.publicURL)
		return ctx, false
	}
	ctx = contexts.ToTokenClaims(ctx, claims)
	return contexts.ToRequestAuthHeader(ctx, token), true
}

// writeListUnauthorized は 401 を返す。WWW-Authenticate は /mcp/<name> と同じ
// protected resource metadata を案内する。
func writeListUnauthorized(
	w http.ResponseWriter, r *http.Request, name, publicURL string,
) {
	pr := r.Clone(r.Context())
	u := *r.URL
	u.Path = "/mcp/" + url.PathEscape(name)
	pr.URL = &u
	w.Header().Set("WWW-Authenticate", fmt.Sprintf(
		`Bearer resource_metadata="%s"`, middleware.ProtectedResourceMetadataURL(pr, publicURL)))
	writeListError(w, http.StatusUnauthorized, "unauthorized")
}

func writeListError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

// authRequiredDetails は authRequired のサーバーについて、問い合わせなかった理由と
// ツールの取得方法を返す。トークンなどの秘匿値は含めない。
func authRequiredDetails(name string) string {
	return fmt.Sprintf(
		"this server needs the caller's own token, which is valid for this server only and "+
			"is not forwarded from the full /mcp/list; list its tools with "+
			"GET /mcp/list?tools=true&server=%[1]s (Authorization: Bearer with a token for "+
			"this server), or with tools/list on /mcp/%[1]s", name)
}
