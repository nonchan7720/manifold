package mcpsrv

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"runtime/debug"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/n-creativesystem/go-packages/lib/trace"
	"github.com/nonchan7720/manifold/pkg/config"
	domainedge "github.com/nonchan7720/manifold/pkg/domain/edge"
	edgeservices "github.com/nonchan7720/manifold/pkg/services/edge"
	"github.com/nonchan7720/manifold/pkg/version"
)

const createPairingCodeToolName = "create_pairing_code"

// tabNotConnectedMessage is the tool-error text an agent can pass straight
// through to the user (see the エラー体系 table in
// docs/design/webmcp-reverse-gateway_ja.md).
func tabNotConnectedMessage(origin string) string {
	return fmt.Sprintf(
		"対象アプリのタブが開かれていません。%s を開いたままにするようユーザーに案内してください",
		origin,
	)
}

func userServerKey(identityKey domainedge.IdentityKey, origin string) string {
	return string(identityKey) + "|" + origin
}

// ReverseGateway builds and resolves the per-(identityKey, origin) mcp.Server
// exposed for reverse-transport mcpServers. Each server always carries the
// create_pairing_code tool; once a tab connects (HandleAppUp), its
// WebMCP-declared tools are merged in and routed to the live session.
type ReverseGateway struct {
	registry domainedge.Registry
	pairing  *edgeservices.PairingService
	edgeCfg  config.EdgeConfig

	byName   map[string]*config.Server
	byOrigin map[string]*config.Server

	mu          sync.Mutex
	userServers map[string]*mcp.Server

	// lazyBuildMu serializes ResolveServer's lazy first-build path (see
	// ResolveServer) so concurrent first accesses for a brand-new
	// identityKey build the base server once, not once per goroutine.
	lazyBuildMu sync.Mutex

	middlewareFn func(name string) []mcp.Middleware
}

// ReverseGatewayOption configures optional behavior of a ReverseGateway
// built by NewReverseGateway.
type ReverseGatewayOption func(*ReverseGateway)

// WithReverseServerMiddleware makes newUserServer apply fn(name)'s
// middlewares to every per-user *mcp.Server it creates, right after
// construction.
func WithReverseServerMiddleware(fn func(name string) []mcp.Middleware) ReverseGatewayOption {
	return func(g *ReverseGateway) { g.middlewareFn = fn }
}

// NewReverseGateway creates a ReverseGateway for the reverse-transport
// entries of servers. Non-reverse entries are ignored.
func NewReverseGateway(
	registry domainedge.Registry,
	pairing *edgeservices.PairingService,
	edgeCfg config.EdgeConfig,
	servers config.Servers,
	opts ...ReverseGatewayOption,
) *ReverseGateway {
	g := &ReverseGateway{
		registry:    registry,
		pairing:     pairing,
		edgeCfg:     edgeCfg.WithDefaults(),
		byName:      map[string]*config.Server{},
		byOrigin:    map[string]*config.Server{},
		userServers: map[string]*mcp.Server{},
	}
	for name, srv := range servers {
		if !srv.IsReverseBackend() {
			continue
		}
		g.byName[name] = srv
		g.byOrigin[srv.Origin] = srv
	}
	for _, opt := range opts {
		opt(g)
	}
	return g
}

// Init eagerly builds the base per-user server (create_pairing_code only, no
// tab connected yet) for every deployment where identityKey is knowable ahead
// of any request, i.e. edge.pairing.type=static.
func (g *ReverseGateway) Init(ctx context.Context) {
	if !g.edgeCfg.IsStaticPairing() {
		return
	}
	for name, srv := range g.byName {
		binding := domainedge.Binding{IdentityKey: domainedge.StaticIdentityKey, Origin: srv.Origin}
		g.buildBaseUserServer(ctx, name, binding, false)
	}
}

// HasReverseServers reports whether any reverse-transport mcpServers entry
// was declared.
func (g *ReverseGateway) HasReverseServers() bool {
	return len(g.byName) > 0
}

// ServerNames returns the reverse-transport server names.
func (g *ReverseGateway) ServerNames() []string {
	names := make([]string, 0, len(g.byName))
	for name := range g.byName {
		names = append(names, name)
	}
	return names
}

// Origins returns the configured reverse origins, for the edge WS "ready" frame.
func (g *ReverseGateway) Origins() []string {
	origins := make([]string, 0, len(g.byOrigin))
	for origin := range g.byOrigin {
		origins = append(origins, origin)
	}
	return origins
}

// HasServer reports whether name is a declared reverse-transport server.
func (g *ReverseGateway) HasServer(name string) bool {
	_, ok := g.byName[name]
	return ok
}

// IsKnownOrigin reports whether origin belongs to a declared reverse server.
func (g *ReverseGateway) IsKnownOrigin(origin string) bool {
	_, ok := g.byOrigin[origin]
	return ok
}

// HandleAppUp connects to a newly-up tab's WebMCP MCP server over a single
// EdgeTransport built from sender/incoming, then binds that one connection
// under every identityKey in identityKeys (see the "ペアリングのプロファイル
// 対応" section of docs/design/webmcp-reverse-gateway-phase2_ja.md: an edge
// token may carry several profile bindings, all reaching the same tab).
func (g *ReverseGateway) HandleAppUp(
	ctx context.Context,
	identityKeys []domainedge.IdentityKey,
	origin, appSession, connID string,
	sender EdgeFrameSender,
	incoming <-chan json.RawMessage,
) (rErr error) {
	ctx = trace.StartSpan(ctx, "mcpsrv/ReverseGateway/HandleAppUp")
	defer func() { trace.EndSpan(ctx, rErr) }()

	srvCfg, ok := g.byOrigin[origin]
	if !ok {
		return fmt.Errorf("origin %q is not declared in any reverse mcpServers entry", origin)
	}

	transport := &EdgeTransport{
		Origin:     origin,
		AppSession: appSession,
		Sender:     sender,
		Incoming:   incoming,
	}

	bindings := make([]domainedge.Binding, 0, len(identityKeys))
	for _, identityKey := range identityKeys {
		bindings = append(bindings, domainedge.Binding{
			IdentityKey: identityKey,
			Origin:      origin,
			AppSession:  appSession,
			ConnID:      connID,
		})
	}

	// ToolListChangedHandler runs on the SDK's read goroutine and can fire
	// before client.Connect below returns (e.g. the page sends
	// notifications/tools/list_changed right after initialize); guard session
	// with a mutex instead of relying on happens-before across goroutines.
	//
	// session stays nil until every identityKey is bound to this connection.
	// A list change before that only sets changedBeforeBound: rebuilding then
	// would publish this connection's catalog while the registry may still
	// point at the previous one (and keep it there if the initial tools/list
	// below fails), so the rebuild is replayed once binding has succeeded.
	//
	// rebuildMu serializes rebuilds of this connection from tools/list through
	// publishing: otherwise the replay below (or an earlier notification) could
	// fetch a list, stall, and then publish it over the newer list a later
	// notification already published, dropping the tab's latest changes.
	var (
		sessionMu          sync.Mutex
		session            *mcp.ClientSession
		changedBeforeBound bool
		rebuildMu          sync.Mutex
	)
	rebuild := func(ctx context.Context, live *mcp.ClientSession) {
		rebuildMu.Lock()
		defer rebuildMu.Unlock()
		// Runs outside middleware.Recover (on the SDK's read goroutine, or after
		// binding): a panic here (e.g. from a tab-supplied tool definition the
		// SDK rejects) would otherwise terminate the whole gateway process.
		defer func() {
			if r := recover(); r != nil {
				slog.ErrorContext(ctx, "reverse tool server rebuild panicked",
					slog.String("origin", origin), slog.Any("panic", r),
					slog.String("stack", string(debug.Stack())))
			}
		}()
		if err := g.rebuildSessionServers(ctx, srvCfg.Name, bindings, live); err != nil {
			slog.ErrorContext(ctx, "failed to rebuild reverse tool server",
				slog.String("origin", origin), slog.Any("error", err))
		}
	}
	client := mcp.NewClient(
		&mcp.Implementation{Name: "manifold", Version: version.Version},
		&mcp.ClientOptions{
			ToolListChangedHandler: func(ctx context.Context, _ *mcp.ToolListChangedRequest) {
				sessionMu.Lock()
				live := session
				if live == nil {
					changedBeforeBound = true
				}
				sessionMu.Unlock()
				if live != nil {
					rebuild(ctx, live)
				}
			},
		},
	)
	connected, err := client.Connect(ctx, transport, nil)
	if err != nil {
		return fmt.Errorf("connect to app %s: %w", origin, err)
	}
	// 下のバインドがすべて済むまでは、connected を所有しているのはこの関数だけ。
	// ここから先で panic すると（タブの tools/list は信頼できない入力）、セッションと
	// その読み取りゴルーチンが残り続ける。panic したらセッションを閉じ、呼び出し元には
	// エラーとして返す。
	bound := false
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		if !bound {
			_ = connected.Close()
		}
		slog.ErrorContext(ctx, "reverse app.up panicked",
			slog.String("origin", origin), slog.Any("panic", r),
			slog.String("stack", string(debug.Stack())))
		rErr = fmt.Errorf("initialize tool server for app %s: internal error", origin)
	}()
	// Two passes: build and publish every identityKey's server before binding
	// any of them, so a failure (e.g. tools/list timing out) leaves both the
	// registry and the published catalogs untouched instead of some
	// identityKeys bound to, or advertising the tools of, a connection the
	// other branch is about to close.
	if err := g.rebuildSessionServers(ctx, srvCfg.Name, bindings, connected); err != nil {
		connected.Close()
		return fmt.Errorf("initialize tool server for app %s: %w", origin, err)
	}
	bound = true
	for _, binding := range bindings {
		previous, hadPrevious := g.registry.Bind(ctx, binding, connected)
		if hadPrevious {
			closeSessionHandle(previous)
		}
	}

	sessionMu.Lock()
	session = connected
	replay := changedBeforeBound
	sessionMu.Unlock()
	if replay {
		// The tab's list may have changed after the tools/list above was answered.
		rebuild(ctx, connected)
	}
	return nil
}

// HandleAppDown tears down (origin, appSession) for every identityKey in
// identityKeys, for whichever of them still match the currently bound
// generation. The per-user servers built from their tools/list are left in
// place so tool calls report tabNotConnectedMessage instead of "tool not
// found". Every identityKey shares the same underlying session (see
// HandleAppUp), so it is closed once even though it may be unbound from
// several registry entries.
func (g *ReverseGateway) HandleAppDown(
	ctx context.Context,
	identityKeys []domainedge.IdentityKey,
	origin, appSession string,
) {
	handles := make([]any, 0, len(identityKeys))
	for _, identityKey := range identityKeys {
		if handle, ok := g.registry.Unbind(ctx, identityKey, origin, appSession); ok {
			handles = append(handles, handle)
		}
	}
	closeUniqueHandles(handles, closeSessionHandle)
}

// DropConnection tears down every binding owned by connID (edge WebSocket
// disconnect). Several identityKeys can share one underlying session (see
// HandleAppUp), so handles are deduped the same way as HandleAppDown before
// closing.
func (g *ReverseGateway) DropConnection(ctx context.Context, connID string) {
	dropped := g.registry.DropConnection(ctx, connID)
	handles := make([]any, len(dropped))
	for i, d := range dropped {
		handles[i] = d.Handle
	}
	closeUniqueHandles(handles, closeSessionHandle)
}

// closeUniqueHandles closes each distinct handle in handles at most once.
func closeUniqueHandles(handles []any, closeHandle func(any)) {
	closed := map[any]bool{}
	for _, handle := range handles {
		if closed[handle] {
			continue
		}
		closed[handle] = true
		closeHandle(handle)
	}
}

// ResolveServer returns the current per-user mcp.Server for the named
// reverse mcpServers entry, keyed by the identityKey mcpAuthMiddleware stored
// in ctx (domainedge.WithIdentityKey) — static pairing always sets
// domainedge.StaticIdentityKey there; remote pairing sets whatever the
// server's identity profile derived from the request.
//
// remote has no identityKey to build ahead of a request (unlike static,
// which Init pre-builds), so the first call for a given (identityKey, origin)
// lazily builds the base server (create_pairing_code only, no tab bound
// yet) — the same shape Init produces for static — so create_pairing_code
// is always reachable even for a brand-new user.
func (g *ReverseGateway) ResolveServer(ctx context.Context, name string) (*mcp.Server, error) {
	srvCfg, ok := g.byName[name]
	if !ok {
		return nil, fmt.Errorf("not found mcp server: %s", name)
	}
	identityKey, ok := domainedge.IdentityKeyFromContext(ctx)
	if !ok {
		return nil, fmt.Errorf("mcpsrv: no identityKey in request context for server %s", name)
	}

	key := userServerKey(identityKey, srvCfg.Origin)
	if srv, ok := g.lookupUserServer(key); ok {
		return srv, nil
	}

	g.lazyBuildMu.Lock()
	defer g.lazyBuildMu.Unlock()
	if srv, ok := g.lookupUserServer(key); ok {
		return srv, nil
	}
	binding := domainedge.Binding{IdentityKey: identityKey, Origin: srvCfg.Origin}
	g.buildBaseUserServer(ctx, name, binding, true)
	srv, ok := g.lookupUserServer(key)
	if !ok {
		return nil, fmt.Errorf("not found mcp server: %s", name)
	}
	return srv, nil
}

func (g *ReverseGateway) lookupUserServer(key string) (*mcp.Server, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	srv, ok := g.userServers[key]
	return srv, ok
}

// buildBaseUserServer builds and registers the per-user server for binding
// before any tab has connected (create_pairing_code only). If onlyIfAbsent is
// true and a server is already registered for binding's key, the newly-built
// server is discarded and the existing one is kept — used by ResolveServer's
// lazy first-build (see its doc comment) so it never clobbers a
// session-carrying server that HandleAppUp raced it into place first.
func (g *ReverseGateway) buildBaseUserServer(
	ctx context.Context,
	name string,
	binding domainedge.Binding,
	onlyIfAbsent bool,
) {
	srv := g.newUserServer(ctx, name, binding)
	key := userServerKey(binding.IdentityKey, binding.Origin)
	g.mu.Lock()
	defer g.mu.Unlock()
	if onlyIfAbsent {
		if _, exists := g.userServers[key]; exists {
			return
		}
	}
	g.userServers[key] = srv
}

// rebuildSessionServers rebuilds the per-user server of every binding (all on
// the same tab, so they share session) by merging create_pairing_code with the
// tab's tools/list. tools/list is fetched once, under callTimeout, and the
// servers are published together only after it succeeds: on error none of
// them is replaced, so no catalog is left advertising tools of a session that
// is not bound.
func (g *ReverseGateway) rebuildSessionServers(
	ctx context.Context,
	name string,
	bindings []domainedge.Binding,
	session *mcp.ClientSession,
) error {
	if len(bindings) == 0 {
		return nil
	}
	origin := bindings[0].Origin
	callTimeout := config.DefaultCallTimeout
	if cfg := g.byName[name]; cfg != nil {
		callTimeout = cfg.CallTimeoutOrDefault()
	}
	// 応答しないタブで app.up の処理が止まらないよう、tools/list にも
	// callTimeout を掛ける。
	listCtx, cancel := context.WithTimeout(ctx, callTimeout)
	result, err := session.ListTools(listCtx, nil)
	cancel()
	if err != nil {
		return fmt.Errorf("list tools for app %s: %w", origin, err)
	}
	tools := dropReservedSessionTools(ctx, origin, result.Tools)

	servers := make(map[string]*mcp.Server, len(bindings))
	for _, binding := range bindings {
		srv := g.newUserServer(ctx, name, binding)
		RegisterSessionTools(ctx, srv, tools, g.sessionResolver(binding), callTimeout)
		servers[userServerKey(binding.IdentityKey, binding.Origin)] = srv
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	maps.Copy(g.userServers, servers)
	return nil
}

// newUserServer builds an unregistered per-user server carrying only
// create_pairing_code.
func (g *ReverseGateway) newUserServer(
	ctx context.Context,
	name string,
	binding domainedge.Binding,
) *mcp.Server {
	srv := mcp.NewServer(
		&mcp.Implementation{Name: name, Version: version.MarkVersion},
		&mcp.ServerOptions{},
	)
	if g.middlewareFn != nil {
		srv.AddReceivingMiddleware(g.middlewareFn(name)...)
	}
	g.registerPairingTool(ctx, srv, binding.IdentityKey)
	return srv
}

// sessionResolver looks up the live session for binding at call time, rather
// than closing over the session available when the tool was registered, so
// that a call after the tab disconnects reports tabNotConnectedMessage.
func (g *ReverseGateway) sessionResolver(binding domainedge.Binding) SessionResolver {
	return func(ctx context.Context) (*mcp.ClientSession, error) {
		handle, ok := g.registry.Resolve(ctx, binding.IdentityKey, binding.Origin)
		if !ok {
			return nil, errors.New(tabNotConnectedMessage(binding.Origin))
		}
		session, ok := handle.(*mcp.ClientSession)
		if !ok || session == nil {
			return nil, errors.New(tabNotConnectedMessage(binding.Origin))
		}
		return session, nil
	}
}

func (g *ReverseGateway) registerPairingTool(
	ctx context.Context,
	srv *mcp.Server,
	identityKey domainedge.IdentityKey,
) {
	err := addToolSafely(
		srv,
		&mcp.Tool{
			Name: createPairingCodeToolName,
			Description: "Issue a one-time code that links the user's Manifold browser " +
				"extension to this session. Once linked, the WebMCP tools of the app open " +
				"in that browser's tab are listed and callable through this server. Call it " +
				"when the user wants to use the app's tools and they are not listed yet. " +
				"The result is an 8-digit code, valid for 5 minutes and usable once: show " +
				"it to the user and ask them to enter it in the extension. Requesting " +
				"another code within 30 seconds fails; wait and retry. Takes no arguments.",
			InputSchema: map[string]any{"type": "object"},
		},
		func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			result := &mcp.CallToolResult{}
			code, err := g.pairing.IssueCode(ctx, identityKey)
			if err != nil {
				result.SetError(err)
				return result, nil
			}
			result.Content = []mcp.Content{&mcp.TextContent{
				Text: fmt.Sprintf(
					"Pairing code: %s (valid for 5 minutes, single use). "+
						"Ask the user to enter this code into the Manifold browser extension "+
						"to link their browser.",
					code,
				),
			}}
			return result, nil
		},
	)
	if err != nil {
		slog.ErrorContext(
			ctx,
			"failed to register the pairing tool",
			slog.String("error", err.Error()),
		)
	}
}

// dropReservedSessionTools returns tools without any named like a tool the
// gateway registers itself (create_pairing_code). mcp.Server.AddTool replaces
// a same-named tool, so a tab offering one would otherwise take over the
// gateway's: the tool filter trusts that name (see toolFilter.builtin) and the
// call would be forwarded to the tab instead of issuing a pairing code.
func dropReservedSessionTools(ctx context.Context, origin string, tools []*mcp.Tool) []*mcp.Tool {
	out := make([]*mcp.Tool, 0, len(tools))
	for _, tool := range tools {
		if tool == nil {
			// 不正な "tools":[null] の要素。RegisterSessionTools でも読み飛ばされるが、
			// その前にここで tool.Name を読むと panic する。
			slog.WarnContext(ctx, "ignoring null tab tool", slog.String("origin", origin))
			continue
		}
		if tool.Name == createPairingCodeToolName {
			slog.WarnContext(ctx, "ignoring tab tool that shadows a gateway tool",
				slog.String("origin", origin), slog.String("tool", tool.Name))
			continue
		}
		out = append(out, tool)
	}
	return out
}

func closeSessionHandle(handle any) {
	if session, ok := handle.(*mcp.ClientSession); ok && session != nil {
		_ = session.Close()
	}
}
