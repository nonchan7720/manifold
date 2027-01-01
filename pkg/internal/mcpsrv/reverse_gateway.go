package mcpsrv

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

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

func userServerKey(identityKey domainedge.IdentityKey, scope string) string {
	return string(identityKey) + "|" + scope
}

// serverScope は、userServerKey で srv を見分ける値を返す。タブのサーバーは origin と 1 対 1 だが、
// デバイスは 1 台で複数のサーバーを担当するので、サーバー名で分ける。
func serverScope(srv *config.Server) string {
	if srv.IsDeviceBackend() {
		return domainedge.DeviceOrigin + "/" + srv.Name
	}
	return srv.Origin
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
	// deviceServers は provider: device のサーバー（名前順）。
	deviceServers []*config.Server

	mu sync.Mutex
	// userServers holds the servers Init built and those of identityKeys that
	// have had a tab connected. ResolveServer does not add to it: identityKey
	// can come from an unverified request header (identity source: header), so
	// an unauthenticated caller could grow it without bound.
	userServers map[string]*mcp.Server

	// catalogDevices は、provider: device の一覧を最後に公開したデバイス。
	catalogDevices map[domainedge.IdentityKey]catalogDevice

	deviceEvents     deviceEventLimiter
	deviceEventQueue deviceEventQueue

	middlewareFn func(name string) []mcp.Middleware
	// audit はデバイスのイベントの記録先。nil なら記録しない。
	audit *AuditLogger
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

// WithDeviceEventAudit は、デバイスのイベント（notifications/device/event）を l に記録する。
func WithDeviceEventAudit(l *AuditLogger) ReverseGatewayOption {
	return func(g *ReverseGateway) { g.audit = l }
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

		catalogDevices: map[domainedge.IdentityKey]catalogDevice{},
	}
	for name, srv := range servers {
		if !srv.IsReverseBackend() {
			continue
		}
		g.byName[name] = srv
		if srv.IsDeviceBackend() {
			g.deviceServers = append(g.deviceServers, srv)
			continue
		}
		g.byOrigin[srv.Origin] = srv
	}
	slices.SortFunc(g.deviceServers, func(a, b *config.Server) int {
		return strings.Compare(a.Name, b.Name)
	})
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
	if len(g.deviceServers) > 0 {
		// 端末はたいてい別の機器なので、ゲートウェイをネットワークに出すことになる。static の
		// ままだと、そこへ届く人は誰でも端末を操作できる。
		slog.WarnContext(
			ctx,
			"provider: device with edge.pairing.type: static lets anyone who can "+
				"reach this gateway call the paired device's tools without authentication; "+
				"use edge.pairing.type: remote unless only trusted clients can reach it",
		)
	}
	for name, srvCfg := range g.byName {
		srv := g.newUserServer(ctx, name, domainedge.StaticIdentityKey)
		g.mu.Lock()
		g.userServers[userServerKey(domainedge.StaticIdentityKey, serverScope(srvCfg))] = srv
		g.mu.Unlock()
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
// Servers with provider: device have none (see DeviceServers).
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
) error {
	srvCfg, ok := g.byOrigin[origin]
	if !ok {
		return fmt.Errorf("origin %q is not declared in any reverse mcpServers entry", origin)
	}
	return g.connectApp(ctx, identityKeys, reverseApp{
		origin:  origin,
		connID:  connID,
		servers: []*config.Server{srvCfg},
		transport: &EdgeTransport{
			Origin:     origin,
			AppSession: appSession,
			Sender:     sender,
			Incoming:   incoming,
		},
		newHandle: func(session *mcp.ClientSession) any { return session },
	})
}

// reverseApp は、edge 接続の向こう側にある 1 つの MCP サーバー（タブ、またはデバイス上の
// アプリ）と、そのツールを公開するサーバー。
type reverseApp struct {
	origin    string
	connID    string
	servers   []*config.Server
	transport *EdgeTransport
	// newHandle は、Registry に持たせるハンドルを session から作る。
	newHandle func(*mcp.ClientSession) any
	// sessionOptions は MCP の接続に渡す。nil なら SDK の既定。
	sessionOptions *mcp.ClientSessionOptions
}

// connectApp connects to app's MCP server, builds the per-user servers from its
// tools/list, and binds that one connection under every one of identityKeys.
func (g *ReverseGateway) connectApp(
	ctx context.Context,
	identityKeys []domainedge.IdentityKey,
	app reverseApp,
) (rErr error) {
	ctx = trace.StartSpan(ctx, "mcpsrv/ReverseGateway/connectApp")
	defer func() { trace.EndSpan(ctx, rErr) }()

	origin, label := app.origin, appLabel(app.origin)

	bindings := make([]domainedge.Binding, 0, len(identityKeys))
	for _, identityKey := range identityKeys {
		bindings = append(bindings, domainedge.Binding{
			IdentityKey: identityKey,
			Origin:      origin,
			AppSession:  app.transport.AppSession,
			ConnID:      app.connID,
		})
	}

	// ToolListChangedHandler can fire before client.Connect below returns (e.g.
	// the page sends notifications/tools/list_changed right after initialize).
	// rebuilding starts out true and stays true until every identityKey is bound
	// to this connection, so a change before that only sets listChanged:
	// rebuilding then would publish this connection's catalog while the registry
	// may still point at the previous one (and keep it there if the initial
	// tools/list below fails). runRebuilds picks it up once binding succeeded.
	//
	// At most one runRebuilds is active per connection, so a rebuild never
	// publishes an older list over a newer one. The handler itself returns
	// immediately: while it blocks, the SDK queues the tab's further
	// notifications without a limit. Changes that arrive during a rebuild are
	// merged into one more rebuild.
	var (
		connected   *mcp.ClientSession
		handle      any
		rebuildMu   sync.Mutex
		rebuilding  = true
		listChanged bool
	)
	runRebuilds := func() {
		for {
			rebuildMu.Lock()
			if !listChanged {
				rebuilding = false
				rebuildMu.Unlock()
				return
			}
			listChanged = false
			rebuildMu.Unlock()
			g.rebuildAfterListChange(ctx, app.servers, bindings, connected, handle)
		}
	}
	client := mcp.NewClient(
		&mcp.Implementation{Name: "manifold", Version: version.Version},
		&mcp.ClientOptions{
			ToolListChangedHandler: func(context.Context, *mcp.ToolListChangedRequest) {
				rebuildMu.Lock()
				defer rebuildMu.Unlock()
				listChanged = true
				if !rebuilding {
					rebuilding = true
					go runRebuilds()
				}
			},
		},
	)
	var err error
	// 答えないアプリでは、接続が切れるまで app.up が終わらず、エラーも返せない。期限は準備の間だけの
	// もので、つながったセッションは（SDK が ctx の取り消しを引き継がないので）そのあとも使える。
	connectCtx, cancel := context.WithTimeout(ctx, listTimeout(app.servers))
	connected, err = client.Connect(connectCtx, app.transport, app.sessionOptions)
	cancel()
	if err != nil {
		return fmt.Errorf("connect to %s: %w", label, err)
	}
	handle = app.newHandle(connected)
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
		slog.ErrorContext(ctx, "connecting a reverse app panicked",
			slog.String("origin", origin), slog.Any("panic", r),
			slog.String("stack", string(debug.Stack())))
		rErr = fmt.Errorf("initialize tool server for %s: internal error", label)
	}()
	// Two passes: build every identityKey's server before publishing or binding
	// any of them, so a failure (e.g. tools/list timing out) leaves both the
	// registry and the published catalogs untouched instead of some
	// identityKeys bound to, or advertising the tools of, a connection the
	// other branch is about to close.
	servers, err := g.buildSessionServers(ctx, app.servers, bindings, connected, handle)
	if err != nil {
		connected.Close()
		return fmt.Errorf("initialize tool server for %s: %w", label, err)
	}
	displaced, err := g.publishAndBind(ctx, servers, bindings, handle)
	if err != nil {
		connected.Close()
		return fmt.Errorf("initialize tool server for %s: %w", label, err)
	}
	bound = true
	for _, previous := range displaced {
		// セッションの Close は実行中の呼び出しが終わるのを待つ。ここで待つと、置き換えた
		// 古いタブの遅い呼び出しが終わるまで、新しいタブの次の app.up を処理できない。
		go closeDisplacedSession(context.WithoutCancel(ctx), origin, app.connID, previous)
	}

	// The tab's list may have changed after the tools/list above was answered.
	// Do not wait for it: a tab that keeps sending tools/list_changed would keep
	// this app.up, and the next one of the same tab, from ever finishing.
	go runRebuilds()
	return nil
}

// rebuildAfterListChange rebuilds the per-user servers after the tab changed its
// tool list, and only logs a failure. It runs outside middleware.Recover: a panic
// here (e.g. from a tab-supplied tool definition the SDK rejects) would otherwise
// terminate the whole gateway process.
func (g *ReverseGateway) rebuildAfterListChange(
	ctx context.Context,
	servedBy []*config.Server,
	bindings []domainedge.Binding,
	session *mcp.ClientSession,
	handle any,
) {
	origin := bindings[0].Origin
	defer func() {
		if r := recover(); r != nil {
			slog.ErrorContext(ctx, "reverse tool server rebuild panicked",
				slog.String("origin", origin), slog.Any("panic", r),
				slog.String("stack", string(debug.Stack())))
		}
	}()
	servers, err := g.buildSessionServers(ctx, servedBy, bindings, session, handle)
	if err != nil {
		slog.ErrorContext(ctx, "failed to rebuild reverse tool server",
			slog.String("origin", origin), slog.Any("error", err))
		return
	}
	g.publishStillBound(ctx, servedBy, servers, bindings, handle)
}

// publishAndBind publishes servers and binds every one of bindings to handle,
// returning the sessions that no identityKey uses any more, and for a device
// those of every device it took an identityKey from. It publishes and binds
// nothing if a newer device already holds one (errDeviceSuperseded). All happens under
// g.mu so that publishStillBound of the tab being replaced cannot publish its
// catalog in between.
func (g *ReverseGateway) publishAndBind(
	ctx context.Context,
	servers map[string]*mcp.Server,
	bindings []domainedge.Binding,
	handle any,
) (displaced []any, err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if h, ok := handle.(*deviceHandle); ok {
		if displaced, err = g.displacedDevicesLocked(ctx, bindings, h); err != nil {
			return nil, err
		}
		for _, binding := range bindings {
			g.catalogDevices[binding.IdentityKey] = h.device.order()
		}
	}
	maps.Copy(g.userServers, servers)
	for _, binding := range bindings {
		previous, ok := g.registry.Bind(ctx, binding, handle)
		if ok && !slices.Contains(displaced, previous) {
			displaced = append(displaced, previous)
		}
	}
	return displaced, nil
}

// publishStillBound publishes the servers of those bindings that handle still
// holds. Another tab may have taken over some of its identityKeys, and their
// catalog is that tab's.
func (g *ReverseGateway) publishStillBound(
	ctx context.Context,
	servedBy []*config.Server,
	servers map[string]*mcp.Server,
	bindings []domainedge.Binding,
	handle any,
) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, binding := range bindings {
		h, ok := g.registry.Resolve(ctx, binding.IdentityKey, binding.Origin)
		if !ok || h != handle {
			continue
		}
		for _, srv := range servedBy {
			key := userServerKey(binding.IdentityKey, serverScope(srv))
			g.userServers[key] = servers[key]
		}
	}
}

// HandleAppDown tears down (origin, appSession) for every identityKey in
// identityKeys, for whichever of them are still bound to connID: the same tab
// may already be bound again through a newer connection. The per-user servers built from their tools/list are left in
// place so tool calls report tabNotConnectedMessage instead of "tool not
// found". Every identityKey shares the same underlying session (see
// HandleAppUp), so it is closed once even though it may be unbound from
// several registry entries.
func (g *ReverseGateway) HandleAppDown(
	ctx context.Context,
	identityKeys []domainedge.IdentityKey,
	origin, appSession, connID string,
) {
	handles := make([]any, 0, len(identityKeys))
	for _, identityKey := range identityKeys {
		if handle, ok := g.registry.Unbind(ctx, identityKey, origin, appSession, connID); ok {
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
// remote has no identityKey to build ahead of a request (unlike static, which
// Init pre-builds), so until a tab connects for (identityKey, origin) each call
// builds a base server (create_pairing_code only) — the same shape Init
// produces for static — and does not keep it (see userServers). That makes
// create_pairing_code reachable even for a brand-new user.
func (g *ReverseGateway) ResolveServer(ctx context.Context, name string) (*mcp.Server, error) {
	srvCfg, ok := g.byName[name]
	if !ok {
		return nil, fmt.Errorf("not found mcp server: %s", name)
	}
	identityKey, ok := domainedge.IdentityKeyFromContext(ctx)
	if !ok {
		return nil, fmt.Errorf("mcpsrv: no identityKey in request context for server %s", name)
	}

	if srv, ok := g.lookupUserServer(userServerKey(identityKey, serverScope(srvCfg))); ok {
		return srv, nil
	}
	return g.newUserServer(ctx, name, identityKey), nil
}

func (g *ReverseGateway) lookupUserServer(key string) (*mcp.Server, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	srv, ok := g.userServers[key]
	return srv, ok
}

// buildSessionServers builds the per-user servers of every binding (all on the
// same tab or device, so they share session), one per entry of servedBy, by
// merging create_pairing_code with the app's tools/list, which is fetched once,
// under the longest callTimeout of servedBy. A device's tools are limited to the
// packs each server allows. It publishes
// nothing: on error no catalog is left advertising tools of a session that is
// not bound.
func (g *ReverseGateway) buildSessionServers(
	ctx context.Context,
	servedBy []*config.Server,
	bindings []domainedge.Binding,
	session *mcp.ClientSession,
	handle any,
) (map[string]*mcp.Server, error) {
	if len(bindings) == 0 {
		return map[string]*mcp.Server{}, nil
	}
	origin := bindings[0].Origin
	// 応答しないタブで app.up の処理が止まらないよう、tools/list にも
	// callTimeout を掛ける。
	listCtx, cancel := context.WithTimeout(ctx, listTimeout(servedBy))
	result, err := session.ListTools(listCtx, nil)
	cancel()
	if err != nil {
		return nil, fmt.Errorf("list tools for %s: %w", appLabel(origin), err)
	}
	tools := dropReservedSessionTools(ctx, origin, result.Tools)

	servers := make(map[string]*mcp.Server, len(bindings)*len(servedBy))
	for _, srvCfg := range servedBy {
		allowed := tools
		if srvCfg.IsDeviceBackend() {
			allowed = allowedDeviceTools(ctx, srvCfg, tools)
		}
		for _, binding := range bindings {
			srv := g.newUserServer(ctx, srvCfg.Name, binding.IdentityKey)
			RegisterSessionTools(
				ctx,
				srv,
				allowed,
				g.sessionResolver(binding, handle),
				srvCfg.CallTimeoutOrDefault(),
			)
			servers[userServerKey(binding.IdentityKey, serverScope(srvCfg))] = srv
		}
	}
	return servers, nil
}

// listTimeout は、アプリとの接続の準備で、initialize と tools/list のそれぞれに掛ける期限を返す。
func listTimeout(servedBy []*config.Server) time.Duration {
	var timeout time.Duration
	for _, srv := range servedBy {
		timeout = max(timeout, srv.CallTimeoutOrDefault())
	}
	return timeout
}

// allowedDeviceTools は、デバイスが宣言した tools のうち srv の packs が許可するものを返す。
func allowedDeviceTools(ctx context.Context, srv *config.Server, tools []*mcp.Tool) []*mcp.Tool {
	out := make([]*mcp.Tool, 0, len(tools))
	for _, tool := range tools {
		if srv.AllowsDeviceTool(tool.Name) {
			out = append(out, tool)
			continue
		}
		slog.DebugContext(ctx, "hiding a device tool whose pack is not allowed",
			slog.String("server", srv.Name), slog.String("tool", tool.Name))
	}
	return out
}

// newUserServer builds an unregistered per-user server carrying only
// create_pairing_code.
func (g *ReverseGateway) newUserServer(
	ctx context.Context,
	name string,
	identityKey domainedge.IdentityKey,
) *mcp.Server {
	srv := mcp.NewServer(
		&mcp.Implementation{Name: name, Version: version.MarkVersion},
		&mcp.ServerOptions{},
	)
	srvCfg := g.byName[name]
	isDevice := srvCfg.IsDeviceBackend()
	if isDevice {
		// 後から足したミドルウェアほど外側になる。認可と監査の内側に置くため、先に足す。
		srv.AddReceivingMiddleware(g.deviceGuardMiddleware(srvCfg, identityKey))
	}
	if g.middlewareFn != nil {
		srv.AddReceivingMiddleware(g.middlewareFn(name)...)
	}
	g.registerPairingTool(ctx, srv, identityKey, isDevice)
	return srv
}

// sessionResolver looks up the live session for binding at call time, rather
// than closing over the session available when the tool was registered, so
// that a call after the tab disconnects reports tabNotConnectedMessage.
//
// デバイスの状態は、呼び出しを送る相手そのものについて確かめる。deviceGuardMiddleware が確かめた
// あとにつなぎ直すと、前の接続の状態で通した呼び出しが、新しいほうへ届いてしまう。
// publisher は、ツールの一覧を公開したハンドル。別のデバイスに入れ替わっていれば、そのデバイスに
// 向けた操作ではないので送らない。
func (g *ReverseGateway) sessionResolver(
	binding domainedge.Binding,
	publisher any,
) SessionResolver {
	return func(ctx context.Context, tool string) (*mcp.ClientSession, error) {
		// バインドが無いときの handle は nil で、sessionOf も nil を返す。
		handle, _ := g.registry.Resolve(ctx, binding.IdentityKey, binding.Origin)
		if h, ok := handle.(*deviceHandle); ok {
			if p, ok := publisher.(*deviceHandle); ok && p.device.id != h.device.id {
				return nil, errDeviceSwitched
			}
			if err := h.device.checkCallable(tool); err != nil {
				return nil, err
			}
		}
		if session := sessionOf(handle); session != nil {
			return session, nil
		}
		if binding.Origin == domainedge.DeviceOrigin {
			return nil, errDeviceNotConnected
		}
		return nil, errors.New(tabNotConnectedMessage(binding.Origin))
	}
}

// pairingToolTexts は create_pairing_code の文面。コードを入力する相手（ブラウザ拡張か、
// デバイスのアプリか）で変わる。
type pairingToolTexts struct {
	description string
	// result の %s はコードに置き換える。
	result string
}

const pairingCodeRules = " and usable once: show it to the user and ask them to enter it in the %s. " +
	"Requesting another code within 30 seconds fails; wait and retry. Takes no arguments."

func pairingTexts(isDevice bool) pairingToolTexts {
	if isDevice {
		return pairingToolTexts{
			description: "Issue a one-time code that links the user's device app to this session. " +
				"Once linked, the tools the app offers on that device are listed and callable " +
				"through this server. Call it when the user wants to use the device's tools and " +
				"they are not listed yet. The result is an 8-digit code, valid for 5 minutes" +
				fmt.Sprintf(
					pairingCodeRules,
					"app",
				),
			result: "Pairing code: %s (valid for 5 minutes, single use). " +
				"Ask the user to enter this code into the app on their device to link it.",
		}
	}
	return pairingToolTexts{
		description: "Issue a one-time code that links the user's Manifold browser " +
			"extension to this session. Once linked, the WebMCP tools of the app open " +
			"in that browser's tab are listed and callable through this server. Call it " +
			"when the user wants to use the app's tools and they are not listed yet. " +
			"The result is an 8-digit code, valid for 5 minutes" +
			fmt.Sprintf(pairingCodeRules, "extension"),
		result: "Pairing code: %s (valid for 5 minutes, single use). " +
			"Ask the user to enter this code into the Manifold browser extension " +
			"to link their browser.",
	}
}

func (g *ReverseGateway) registerPairingTool(
	ctx context.Context,
	srv *mcp.Server,
	identityKey domainedge.IdentityKey,
	isDevice bool,
) {
	texts := pairingTexts(isDevice)
	err := addToolSafely(
		srv,
		&mcp.Tool{
			Name:        createPairingCodeToolName,
			Description: texts.description,
			InputSchema: map[string]any{"type": "object"},
		},
		func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			result := &mcp.CallToolResult{}
			issue := g.pairing.IssueCode
			if isDevice {
				issue = g.pairing.IssueDeviceCode
			}
			code, err := issue(ctx, identityKey)
			if err != nil {
				result.SetError(err)
				return result, nil
			}
			result.Content = []mcp.Content{&mcp.TextContent{
				Text: fmt.Sprintf(texts.result, code),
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
			slog.WarnContext(ctx, "ignoring null app tool", slog.String("origin", origin))
			continue
		}
		if tool.Name == createPairingCodeToolName {
			slog.WarnContext(ctx, "ignoring app tool that shadows a gateway tool",
				slog.String("origin", origin), slog.String("tool", tool.Name))
			continue
		}
		out = append(out, tool)
	}
	return out
}

// closeDisplacedSession は、新しいタブに置き換えられたセッションを閉じる。HTTP ハンドラの外で
// 動くので、panic でプロセスを落とさない。
//
// connID は、置き換えた側の接続。置き換えられたのが別の接続のデバイスなら、その接続も切る。
// 接続の先はそのデバイスだけなので、残しても使われない。
func closeDisplacedSession(ctx context.Context, origin, connID string, handle any) {
	defer func() {
		if r := recover(); r != nil {
			slog.ErrorContext(ctx, "closing a displaced reverse session panicked",
				slog.String("origin", origin), slog.Any("panic", r),
				slog.String("stack", string(debug.Stack())))
		}
	}()
	if h, ok := handle.(*deviceHandle); ok && h.device.connID != connID &&
		h.device.disconnect != nil {
		h.device.disconnect(h.device)
	}
	closeSessionHandle(handle)
}

func closeSessionHandle(handle any) {
	if session := sessionOf(handle); session != nil {
		_ = session.Close()
	}
}

// sessionOf は、Registry のハンドルが持つセッションを返す。無ければ nil。
func sessionOf(handle any) *mcp.ClientSession {
	switch h := handle.(type) {
	case *mcp.ClientSession:
		return h
	case *deviceHandle:
		return h.session
	default:
		return nil
	}
}
