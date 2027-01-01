package mcpsrv

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/n-creativesystem/go-packages/lib/trace"
	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/nonchan7720/manifold/pkg/infrastructure/storage"
	"github.com/nonchan7720/manifold/pkg/internal/client"
	"github.com/nonchan7720/manifold/pkg/internal/oastomcptool"
	"github.com/nonchan7720/manifold/pkg/internal/skills"
	"github.com/nonchan7720/manifold/pkg/services/guardrail"
	"github.com/nonchan7720/manifold/pkg/version"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

type MCPServer struct {
	servers config.Servers

	srv            *mcp.Server
	appSrv         map[string]*mcp.Server
	backendClients map[string]*MCPBackendClient
	a2aClients     map[string]*A2ABackendClient
	// serviceAgents は mcpServers.<name>.agents にぶら下げたエージェントを
	// サービス名ごとに保持する。
	serviceAgents map[string]*serviceAgents
	// promptFiles は prompts.file を監視している取得元。Close で監視を止める。
	promptFiles []*filePromptSource

	// mu guards openAPIStates, refreshCancel and refreshRejectOn, which the
	// spec refresh goroutines touch concurrently with request handling.
	mu            sync.Mutex
	openAPIStates map[string]*openAPIServerState
	refreshCancel context.CancelFunc
	refreshWG     sync.WaitGroup
	// refreshRejectOn is gateway.specRefresh.rejectOn, set by StartSpecRefresh.
	refreshRejectOn string

	mediaUploader *storage.ContentManagementService

	middlewareFn func(name string) []mcp.Middleware
	auditLogger  *AuditLogger

	meterProvider metric.MeterProvider
	metrics       *specRefreshMetrics
}

// Option configures optional behavior of a MCPServer built by NewMCPServer.
type Option func(*MCPServer)

// WithServerMiddleware makes Init apply fn(name)'s middlewares to every
// per-backend *mcp.Server it creates, right after construction.
func WithServerMiddleware(fn func(name string) []mcp.Middleware) Option {
	return func(s *MCPServer) { s.middlewareFn = fn }
}

// WithAuditLogger records every tools/call on every server to l.
func WithAuditLogger(l *AuditLogger) Option {
	return func(s *MCPServer) { s.auditLogger = l }
}

// WithMeterProvider records the spec refresh metrics to mp instead of the
// global MeterProvider (otel.GetMeterProvider).
func WithMeterProvider(mp metric.MeterProvider) Option {
	return func(s *MCPServer) { s.meterProvider = mp }
}

func NewMCPServer(
	servers config.Servers,
	mediaUploader *storage.ContentManagementService,
	opts ...Option,
) *MCPServer {
	s := &MCPServer{
		servers: servers,
		srv: mcp.NewServer(
			&mcp.Implementation{Name: "manifold", Version: version.MarkVersion},
			&mcp.ServerOptions{},
		),
		appSrv:         map[string]*mcp.Server{},
		backendClients: map[string]*MCPBackendClient{},
		a2aClients:     map[string]*A2ABackendClient{},
		serviceAgents:  map[string]*serviceAgents{},
		openAPIStates:  map[string]*openAPIServerState{},
		mediaUploader:  mediaUploader,
	}
	for _, opt := range opts {
		opt(s)
	}
	if s.meterProvider == nil {
		s.meterProvider = otel.GetMeterProvider()
	}
	s.metrics = newSpecRefreshMetrics(s.meterProvider)
	return s
}

// registerOpenAPIServer builds and stores the openAPIServerState for an
// OpenAPI-mode server (file, URL, or configmap:// spec). A tools.file
// (generated catalog) failure still aborts startup, since it means the
// checked-in artifact is stale or missing and an operator needs to
// regenerate it. Any other spec fetch/parse failure starts the server with
// zero tools instead: the state is still recorded in openAPIStates so the
// regular spec-refresh cycle (refreshServer) can pick up the spec once it
// becomes available.
func (s *MCPServer) registerOpenAPIServer(
	ctx context.Context, name string, server *config.Server, srv *mcp.Server,
) error {
	register, toolInfos, err := registerAPI(
		ctx,
		server.Spec,
		server.BaseURL,
		server.ExtraHeaders,
		srv,
		s.mediaUploader,
		registerOpenAPIOptions(server)...)
	// x-mcp.skills の誤りは spec か設定の誤りで、リフレッシュでは直らない。
	// tools.file の有無にかかわらず起動を止める。
	var skillsErr *skillsError
	if err != nil {
		if server.GeneratedToolsFile() != "" || errors.As(err, &skillsErr) {
			return fmt.Errorf("server %q: %w", name, err)
		}
		slog.WarnContext(ctx, "openapi spec fetch or parse failed; starting server with no tools",
			slog.String("server", name), slog.Any("error", err))
	}
	state := &openAPIServerState{srv: srv, cfg: server, skills: newSkillServer(name, srv)}
	// Skills 拡張の capability は、スキルを配信している間だけ initialize / server/discover に足す。
	srv.AddReceivingMiddleware(newSkillsCapabilityMiddleware(state.skills.active))
	if register != nil {
		// A fetch failure above is transient (the refresh loop retries), but
		// a catalog without a usable base URL is a configuration error: every
		// tools/call would fail, so refuse to start rather than serve it.
		if err := CheckCatalogBaseURL(register); err != nil {
			return fmt.Errorf("server %q: %w", name, err)
		}
		warnUnpinnedCredentialDestination(ctx, name, server, register.BaseURL())
		state.adopt(ctx, register, toolInfos)
		register.warnTruncatedTools(ctx, name)
		register.warnToolNameCollisions(ctx, name)
		s.metrics.recordUnmatchedOperationOverrides(ctx, name, server, register)
		if fetchErr := register.SkillsFetchError(); fetchErr != nil {
			// $ref のリモート取得の失敗は一時的だが、再試行の仕組みは specRefresh だけ。
			// 無効（既定）のままなら、再起動するまでスキルは配信されない。
			slog.WarnContext(ctx,
				"skills are not served: fetching a skill $ref failed; the tools are registered. "+
					"If specRefresh is disabled (the default), the skills stay unavailable until "+
					"the gateway restarts; if it is enabled, the next refresh retries",
				slog.String("server", name), slog.Any("error", fetchErr))
		}
	}
	s.openAPIStates[name] = state
	return nil
}

// warnUnpinnedCredentialDestination は、運用者の固定の資格情報を送るホストが、API とは別の
// ホストから取得した spec で決まっているときに警告する。API と spec の配信元が違う正当な構成も
// 多いので、起動は止めない。
func warnUnpinnedCredentialDestination(
	ctx context.Context, name string, server *config.Server, baseURL string,
) {
	hasFixedCredentials := server.AuthValue != nil || server.GoogleServiceAccount != nil ||
		server.TokenExchange != nil || len(server.ExtraHeaders) > 0
	isRemoteSpec := strings.HasPrefix(server.Spec, "https://") ||
		strings.HasPrefix(server.Spec, "http://")
	if server.BaseURL != "" || !hasFixedCredentials || !isRemoteSpec ||
		client.SameCredentialDestination(server.Spec, baseURL) {
		return
	}
	slog.WarnContext(ctx, "baseURL is not set: the spec, fetched from another host, decides "+
		"where the configured credentials are sent; set mcpServers.<name>.baseURL to pin it",
		slog.String("server", name), slog.String("base-url", originOf(baseURL)))
}

// originOf は、rawURL のスキームとホストだけを返す。spec から導いた URL のパスは、設定の URL と違って
// ログの出口で伏せられない。
func originOf(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	return (&url.URL{Scheme: u.Scheme, Host: u.Host}).String()
}

// errBaseURLUnresolved reports a catalog whose tools have no absolute base
// URL to call: mcpServers.<name>.baseURL is unset and the spec gave nothing
// to derive one from (no servers / host entry, or only a relative one in a
// spec that was not fetched over http(s)).
var errBaseURLUnresolved = errors.New(
	"baseURL is not set and could not be derived from the spec " +
		"(it has no absolute servers/host entry and was not fetched over http(s)); " +
		"set mcpServers.<name>.baseURL",
)

// CheckCatalogBaseURL returns errBaseURLUnresolved unless register's base
// URL is an absolute http(s) URL with a host (so "https:///api" or a bare
// "http://" are rejected too). The gateway refuses to start a server whose
// catalog fails it, and "manifold openapi validate" reports the same.
func CheckCatalogBaseURL(register *MCPToolRegistry) error {
	baseURL := register.BaseURL()
	u, err := url.Parse(baseURL)
	if err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" {
		return nil
	}
	// URL には資格情報が書かれうるので、値は出さない。
	return errBaseURLUnresolved
}

func (s *MCPServer) Init(ctx context.Context) (rErr error) {
	ctx = trace.StartSpan(ctx, "mcpsrv/MCPServer/Init")
	defer func() { trace.EndSpan(ctx, rErr) }()

	for name, server := range s.servers {
		if server.IsReverseBackend() {
			// reverse サーバーは mcpsrv.ReverseGateway が別途、identityKey ごとの
			// per-user mcp.Server を解決する。MCPServer 自身は appSrv/backendClients
			// のどちらにも登録しない。
			continue
		}

		warnAuthValueProblem(ctx, name, server.AuthValue)
		for agentName, agent := range server.Agents {
			if agent != nil {
				warnAuthValueProblem(ctx, name+"/agents/"+agentName, agent.AuthValue)
			}
		}
		srvOpts := &mcp.ServerOptions{}
		passthrough := server.IsMCPBackend() || server.IsA2ABackend()
		switch {
		case passthrough:
			// MCP / A2A バックエンドはツールを登録せず毎回転送するため、
			// tools capability の広告を明示する（listChanged はゲートウェイが
			// バックエンドの通知を転送しないため広告しない）。
			srvOpts.Capabilities = &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}}
			if server.IsMCPBackend() {
				// MCP Apps の ui:// リソースを取得できるよう resources も広告し、
				// resources/* をバックエンドへ転送する（newBackendResourcesMiddleware）。
				srvOpts.Capabilities.Resources = &mcp.ResourceCapabilities{}
				// バックエンドの prompts も転送する（newBackendPromptsMiddleware）。
				// listChanged は tools と同じく転送しないため広告しない。
				srvOpts.Capabilities.Prompts = &mcp.PromptCapabilities{}
				// 上流の Skills（SEP-2640）も転送する。上流が拡張を宣言していなければ
				// skills/list は空の一覧を返す。
				srvOpts.Capabilities.AddExtension(skills.Extension, map[string]any{})
			}
		default:
			// OpenAPI モードのサーバー。Capabilities を省くと SDK はツールが
			// 登録されているときだけ tools を広告するため、spec の取得に失敗して
			// ツール 0 個で起動したサーバーは tools を広告しない。その状態で接続した
			// クライアントからは tools を持たないサーバーに見え、spec リフレッシュで
			// ツールが現れても再接続するまで使えないことがある。
			// ツールの有無に関係なく、SDK の既定と同じ logging と
			// tools.listChanged: true を明示する。エージェントをぶら下げた場合も、
			// spec のツールが 0 個のままエージェントのツールを返せる。
			srvOpts.Capabilities = &mcp.ServerCapabilities{
				//nolint:staticcheck // SDK の既定の広告と揃えるため（logging は非推奨だが有効）
				Logging: &mcp.LoggingCapabilities{},
				Tools:   &mcp.ToolCapabilities{ListChanged: true},
			}
		}
		if server.Prompts != nil {
			// OpenAPI モードの prompts（mcpServers.<name>.prompts）。取得に
			// 失敗していても prompts/list を呼べるよう常に広告する。
			srvOpts.Capabilities.Prompts = &mcp.PromptCapabilities{}
		}
		srv := mcp.NewServer(
			&mcp.Implementation{Name: name, Version: version.MarkVersion},
			srvOpts,
		)
		if server.IsMCPBackend() {
			// MCP バックエンドモード: 遅延接続クライアントを登録し、
			// tools/list・tools/call はバックエンドへ毎回転送する。
			// パススルーは ServerToolMiddlewares より先に追加して内側に置く。
			if server.ForwardsCallerTokenInCleartext() {
				slog.WarnContext(ctx, "forwardCallerToken is enabled for a non-loopback http:// "+
					"backend: the caller's token is sent in cleartext",
					slog.String("server", name))
			}
			bc := &MCPBackendClient{name: name, cfg: server}
			s.backendClients[name] = bc
			if err := registerBackendSkills(srv, name, bc); err != nil {
				return fmt.Errorf("server %q: %w", name, err)
			}
			// MCP Apps: resources/* も転送し、その外側で呼び出し元の UI 対応を
			// 判定する（バックエンドへの広告と、UI 非対応の呼び出し元向けの調整）。
			// prompts/* も同じく転送する。
			// 1回の AddReceivingMiddleware では先頭が外側になる。
			srv.AddReceivingMiddleware(
				newMCPAppsMiddleware(server),
				newBackendPassthroughMiddleware(bc),
				newBackendSkillURIsMiddleware(name),
				newBackendResourcesMiddleware(bc),
				newBackendPromptsMiddleware(bc),
			)
		}
		if server.IsA2ABackend() {
			// A2A エージェント（agents ディレクティブ由来）:
			// Agent Card のスキルを tools/list で返し、
			// tools/call を message/send へ転送する。Card は起動時に取得を試み、
			// 失敗しても最初のリクエストで取り直す。
			ac := NewA2ABackendClient(name, server, s.mediaService())
			s.a2aClients[name] = ac
			srv.AddReceivingMiddleware(newBackendPassthroughMiddleware(ac))
			if _, err := ac.EnsureCard(ctx); err != nil {
				slog.WarnContext(ctx, "a2a agent card fetch failed; retrying on first request",
					slog.String("agent", name), slog.Any("error", err))
			}
		}
		var inner []mcp.Middleware
		if server.HasAgents() {
			// mcpServers.<name>.agents: サービス自身のツールの後ろに
			// <agent>__<skill> のツールを足し、その tools/call を message/send へ
			// 転送する。ServerToolMiddlewares の tool filter の外側、cache・authz の
			// 内側に入る（バックエンドのパススルーよりは外側。OpenAPI モードでは
			// SDK 自身の tools/list ハンドラの外側）。
			// Card は起動時に取得を試み、失敗しても最初のリクエストで取り直す。
			sa := newServiceAgents(name, server.Agents, s.mediaService())
			s.serviceAgents[name] = sa
			inner = append(inner, newServiceAgentsMiddleware(sa))
			sa.ensureCards(ctx)
		}
		if server.Prompts != nil {
			src, err := s.newPromptSource(ctx, name, server)
			if err != nil {
				return err
			}
			srv.AddReceivingMiddleware(newOpenAPIPromptsMiddleware(src))
		}
		var authzMiddlewares []mcp.Middleware
		if s.middlewareFn != nil {
			authzMiddlewares = s.middlewareFn(name)
		}
		srv.AddReceivingMiddleware(
			ServerToolMiddlewares(
				name, server, authzMiddlewares, s.auditLogger, inner...,
			)...,
		)

		if !passthrough {
			// OpenAPI モード
			if err := s.registerOpenAPIServer(ctx, name, server, srv); err != nil {
				return err
			}
		}
		s.appSrv[name] = srv
	}
	return nil
}

// Server は指定された名前の MCP サーバーを返す。
func (s *MCPServer) Server(name string) (*mcp.Server, error) {
	if srv, ok := s.appSrv[name]; ok {
		return srv, nil
	}
	return nil, fmt.Errorf("not found mcp server: %s", name)
}

// BackendClient は指定された名前の MCP バックエンドクライアントを返す。
// MCP バックエンドモードのサーバーにのみ存在する。
func (s *MCPServer) BackendClient(name string) (*MCPBackendClient, bool) {
	bc, ok := s.backendClients[name]
	return bc, ok
}

// A2AClient は指定された名前の A2A エージェントクライアントを返す。
// agents ディレクティブ由来のサーバーにのみ存在する（mcpServers.<name>.agents に
// ぶら下げたエージェントは serviceAgents が保持する）。
func (s *MCPServer) A2AClient(name string) (*A2ABackendClient, bool) {
	ac, ok := s.a2aClients[name]
	return ac, ok
}

// mediaService はツール結果のバイナリをアップロードする MediaService を返す。
// 未設定なら noop アップローダーを返す。
func (s *MCPServer) mediaService() storage.MediaService {
	if s.mediaUploader == nil {
		return storage.NewNoopUploader()
	}
	return s.mediaUploader
}

// ToolCatalog returns the full (name, description) tool list for name,
// independent of any per-caller tools/list authz filtering (see
// authz_middleware.go): OpenAPI mode reads it from openAPIStates, MCP
// backend mode connects lazily and queries the backend's tools/list on
// every call. Reverse-transport servers have no catalog here — their tools
// only exist per-identityKey after a browser connects — and are reported as
// "not found" like any other unknown name.
func (s *MCPServer) ToolCatalog(ctx context.Context, name string) ([]ToolInfo, error) {
	s.mu.Lock()
	state, hasOpenAPI := s.openAPIStates[name]
	var infos []ToolInfo
	if hasOpenAPI {
		infos = slices.Clone(state.toolInfos)
	}
	s.mu.Unlock()

	if !hasOpenAPI {
		var err error
		if infos, err = s.backendToolInfos(ctx, name); err != nil {
			return nil, err
		}
	}

	// tools.include / exclude / overrides を tools/list と同じく、サービス自身の
	// ツールにだけ反映する。
	if server, ok := s.servers[name]; ok && server != nil {
		infos = newToolFilter(server.Tools).applyInfos(infos)
	}
	// mcpServers.<name>.agents にぶら下げたエージェントのツールをサービス自身の
	// ツールの後ろに足す（tools/list と同じ並び）。サービスのツールと同名の
	// エージェントのツールは、tools/list と同じくサービスを優先して外す。
	if sa, ok := s.serviceAgents[name]; ok {
		infos = append(infos, sa.dropCollidingInfos(ctx, infos, sa.listToolInfos(ctx))...)
	}
	return infos, nil
}

// backendToolInfos は OpenAPI 以外のサーバー（MCP バックエンド、または agents
// ディレクティブ由来の A2A エージェント）自身のツール一覧を返す。
// mcpServers.<name>.agents のツールは含まない。
func (s *MCPServer) backendToolInfos(ctx context.Context, name string) ([]ToolInfo, error) {
	if bc, ok := s.backendClients[name]; ok {
		return bc.ListToolInfos(ctx)
	}
	if ac, ok := s.a2aClients[name]; ok {
		return ac.ListToolInfos(ctx)
	}
	return nil, fmt.Errorf("not found mcp server: %s", name)
}

// Close は spec リフレッシュの goroutine を停止し、全バックエンドクライアントの接続を閉じる。
func (s *MCPServer) Close() {
	s.stopSpecRefresh()
	for _, fs := range s.promptFiles {
		fs.close()
	}
	for _, bc := range s.backendClients {
		bc.Close()
	}
	for _, ac := range s.a2aClients {
		ac.Close()
	}
	for _, sa := range s.serviceAgents {
		sa.close()
	}
}

// newPromptSource は OpenAPI モードのサーバーの prompts の取得元を作る。
// prompts.file は起動時に読み込み、読めなければエラーにする。
func (s *MCPServer) newPromptSource(
	ctx context.Context, name string, server *config.Server,
) (promptSource, error) {
	if server.Prompts.URL != "" {
		return newURLPromptSource(server), nil
	}
	fs, err := newFilePromptSource(ctx, name, server.Prompts.File)
	if err != nil {
		return nil, err
	}
	s.promptFiles = append(s.promptFiles, fs)
	return fs, nil
}

func registerOpenAPIOptions(server *config.Server) []RegisterOpenAPIOption {
	opts := []RegisterOpenAPIOption{
		WithAuth(server.AuthValue),
		WithOAuth2(server.EffectiveOAuth2()),
		WithTokenExchange(server.TokenExchange),
		WithGoogleServiceAccount(server.GoogleServiceAccount),
		WithToolsConfig(server.Tools),
		WithServerName(server.Name),
		WithCallTimeout(server.CallTimeoutOrDefault()),
	}
	if server.Tools != nil {
		opts = append(opts, WithResultFilter(server.Tools.ResultFilter))
	}
	if file := server.GeneratedToolsFile(); file != "" {
		opts = append(opts, WithGeneratedToolsFile(file))
	}
	return opts
}

// registerAPI builds the tools of an OpenAPI mode server and registers them on
// srv, returning the registry they were built into and the registered tools.
func registerAPI(
	ctx context.Context,
	spec, baseURL string,
	headers map[string]string,
	srv *mcp.Server,
	mediaUploader storage.MediaService,
	opts ...RegisterOpenAPIOption,
) (*MCPToolRegistry, []ToolInfo, error) {
	// OpenAPI モード: 既存ロジック
	register, err := RegisterOpenAPI(ctx, spec, baseURL, headers, opts...)
	if err != nil {
		return nil, nil, err
	}
	return register, attachTools(srv, register, mediaUploader), nil
}

func attachTools(
	srv *mcp.Server,
	register *MCPToolRegistry,
	mediaUploader storage.MediaService,
) []ToolInfo {
	tools := register.ListTools()
	infos := make([]ToolInfo, 0, len(tools))
	for _, tool := range tools {
		err := addToolSafely(
			srv,
			&tool.tool,
			func(ctx context.Context, ctr *mcp.CallToolRequest) (res *mcp.CallToolResult, rErr error) {
				spanName := fmt.Sprintf("mcpsrv/MCPServer/Handler/%s", ctr.Params.Name)
				ctx = trace.StartSpan(ctx, spanName, attribute.String("tool-name", ctr.Params.Name))
				defer func() {
					// スパンに記録するエラーは別の変数で組み立てる。rErr（戻り値）に足すと、
					// isError の結果が SDK からプロトコルエラーとして返ってしまう。
					spanErr := rErr
					if res.IsError {
						spanErr = errors.Join(spanErr, res.GetError())
					}
					trace.EndSpan(ctx, spanErr)
				}()
				slog.InfoContext(ctx, "call tool", slog.String("tool-name", ctr.Params.Name))

				input, err := oastomcptool.DecodeArguments(ctr.Params.Arguments)
				if err != nil {
					resp := &mcp.CallToolResult{}
					resp.SetError(err)
					return resp, nil
				}
				var result mcp.CallToolResult
				toolCtx, isBinary := oastomcptool.WithBinaryReport(ctx)
				resp, contentType, err := tool.handler(toolCtx, input)
				if err != nil {
					if upstreamErr, ok := errors.AsType[*oastomcptool.UpstreamHTTPError](err); ok {
						return upstreamErrorResult(upstreamErr), nil
					}
					result.SetError(err)
					return &result, nil
				}
				// JSON 内のバイナリフィールドを URL に置き換える（メディアストレージ有効時のみ）
				var extraLinks []mcp.Content
				if len(tool.binaryFields) > 0 && !isBinary() && isJSONContentType(contentType) {
					resp, extraLinks, err = rewriteBinaryFields(
						ctx, resp, tool.binaryFields, mediaUploader,
					)
					if err != nil {
						result.SetError(err)
						return &result, nil
					}
				}
				content, err := generateContent(ctx, contentType, resp, isBinary(), mediaUploader)
				content = append(content, extraLinks...)
				if err != nil {
					result.SetError(err)
				} else {
					result.Content = content
					// structuredContent must be a JSON object; wrapToolFunc
					// already wrapped application/json arrays, anything else
					// (a JSON array or scalar under another content type)
					// stays in the text content only. A binary response
					// is returned as base64 text alone.
					if obj, ok := objectBody(contentType, resp); ok && !isBinary() {
						result.StructuredContent = obj
					}
				}
				return &result, nil
			},
		)
		if err != nil {
			// spec はゲートウェイの外から取得（再取得）する。SDK が受け付けない operation が
			// 1 つあっても、サーバー全体を止めない。
			slog.Warn("skipping openapi tool with an invalid definition",
				slog.String("tool", tool.tool.Name), slog.String("error", err.Error()))
			continue
		}
		infos = append(infos, ToolInfo{
			Name:        tool.tool.Name,
			Summary:     tool.summary,
			Description: tool.description,
		})
	}
	return infos
}

// upstreamErrorResult は、上流 API の 4xx/5xx を isError の tools/call 結果にする。
//
// content の先頭に "HTTP 404 Not Found" の 1 行を置き、続けて上流のボディを text で並べる
// （upstreamErrorBody）。ステータスは _meta の manifold.httpStatus にも入れる。
// structuredContent は設定しない（エラーのボディはツールの出力スキーマに従わない）。
// SetError に渡すのはステータスだけの UpstreamHTTPError なので、トレースのスパンに
// ボディは載らない。
func upstreamErrorResult(upstreamErr *oastomcptool.UpstreamHTTPError) *mcp.CallToolResult {
	var result mcp.CallToolResult
	result.SetError(upstreamErr)

	statusLine := fmt.Sprintf("HTTP %d", upstreamErr.StatusCode)
	if text := http.StatusText(upstreamErr.StatusCode); text != "" {
		statusLine += " " + text
	}
	result.Content = []mcp.Content{
		&mcp.TextContent{Text: statusLine},
		&mcp.TextContent{Text: upstreamErrorBody(upstreamErr.ContentType, upstreamErr.Body)},
	}
	result.Meta = mcp.Meta{upstreamHTTPStatusMetaKey: upstreamErr.StatusCode}
	return &result
}

// upstreamErrorBody は、上流のエラーのボディを text の content に入れる文字列にする。
//
// エラーの理由を読めるよう、ボディは text で返す。image / audio への変換やメディアストレージへの
// アップロードはしない（失敗時の扱いを、エラーの経路に持ち込まないため）。
// ただし次のボディは、中身の代わりに型とサイズだけを書く。
//   - image/・audio/・video/ のボディ: UTF-8 として読めても（SVG など）text にしない。
//     成功時と同じく、ガードレールのファイルの上限と検査（files）の対象外へ出さないため。
//   - UTF-8 として読めないボディ（本物のバイナリ）。
//
// 型が octet-stream や空のときは、成功時（generateContent）と同じく実体から判定し直す。
func upstreamErrorBody(contentType string, body []byte) string {
	// メディア型は大文字小文字を区別しない。ResolveContentType は octet-stream を小文字でしか
	// 判定しないので、小文字にしてから渡す（Application/Octet-Stream の SVG も判定し直す）。
	resolved := storage.ResolveContentType(strings.ToLower(contentType), body)
	baseType, _, _ := strings.Cut(resolved, ";")
	baseType = strings.ToLower(strings.TrimSpace(baseType))
	isMedia := strings.HasPrefix(baseType, "image/") ||
		strings.HasPrefix(baseType, "audio/") ||
		strings.HasPrefix(baseType, "video/")
	if !isMedia && utf8.Valid(body) {
		return string(body)
	}
	// 書くのは上流が宣言した型（判定し直した型は推測なので、運用者が上流と突き合わせにくい）
	declared, _, _ := strings.Cut(contentType, ";")
	declared = strings.ToLower(strings.TrimSpace(declared))
	if declared == "" {
		declared = "unknown content type"
	}
	return fmt.Sprintf("(response body omitted: %d bytes, %s)", len(body), declared)
}

// resourceLinkDescription は resource_link の説明文を組み立てる。
//
// mimeType フィールドは、受け手（Claude Code 等）が resource_link を
// `[Resource link: {name}] {uri} ({description})` というテキストへ変換する過程で失われる。
// 説明文は変換後も残るため、Content-Type をここにも書いておく。
func resourceLinkDescription(contentType string) string {
	return fmt.Sprintf(
		"Content-Type: %s. When using the data, please use the accessible URL",
		contentType,
	)
}

// newResourceLink は実体をアップロードし、その参照を表す resource_link を返す。
func newResourceLink(
	ctx context.Context,
	data []byte,
	contentType string,
	mediaService storage.MediaService,
) (mcp.Content, error) {
	id, url, err := mediaService.SaveContent(ctx, data, contentType)
	if err != nil {
		return nil, err
	}
	// URI には、検査に必要な ID だけを使う（url は署名付き URL のことがある）。
	recordUploadedFile(ctx, func() guardrail.File {
		return guardrail.File{URI: id, MIMEType: contentType, Data: data}
	})
	return &mcp.ResourceLink{
		URI:         url,
		Name:        id,
		MIMEType:    contentType,
		Description: resourceLinkDescription(contentType),
	}, nil
}

// generateContent は、バイナリを含む応答のボディ data を content にする。画像・音声の Data は、JSON に
// するときに base64 になるので、生のバイト列のまま渡す。
//
// alwaysEncode なら、text で返すものを、UTF-8 として読めるときも base64 にする。バイナリを返す
// OpenAPI / Swagger のツールは以前からそうしていて、クライアントは必ずデコードすればよい。
func generateContent(
	ctx context.Context,
	contentType string,
	data []byte,
	alwaysEncode bool,
	mediaService storage.MediaService,
) ([]mcp.Content, error) {
	// 上流が octet-stream しか返さない場合に備え、実体から型を判定し直す。
	// 判定できた型は振り分け（image/audio/その他）と resource_link の両方に使う。
	declaredType := contentType
	contentType = storage.ResolveContentType(contentType, data)
	baseType, _, _ := strings.Cut(contentType, ";")
	baseType = strings.TrimSpace(baseType)
	isEnabled := mediaService.Enabled()
	fileType := contentType
	if contentType != declaredType {
		// 判定し直した型の charset は、先頭だけを見た推測なので、申告として渡さない。
		fileType = baseType
	}
	switch {
	case oastomcptool.IsTextContentType(baseType):
		// バイナリの応答でここに来るのは、wrapToolFunc が profile の種類に置き換えたとき。
		if contentType != declaredType || alwaysEncode {
			return []mcp.Content{binaryTextContent(ctx, fileType, data, alwaysEncode)}, nil
		}
		return []mcp.Content{plainTextContent(ctx, fileType, data)}, nil
	case strings.HasPrefix(baseType, "image/"):
		if !isEnabled {
			return []mcp.Content{&mcp.ImageContent{Data: data, MIMEType: contentType}}, nil
		}
		content, err := newResourceLink(ctx, data, contentType, mediaService)
		if err != nil {
			return nil, err
		}
		return []mcp.Content{content}, nil
	case strings.HasPrefix(baseType, "audio/"):
		if !isEnabled {
			return []mcp.Content{&mcp.AudioContent{Data: data, MIMEType: contentType}}, nil
		}
		content, err := newResourceLink(ctx, data, contentType, mediaService)
		if err != nil {
			return nil, err
		}
		return []mcp.Content{content}, nil
	default:
		if !isEnabled {
			return []mcp.Content{binaryTextContent(ctx, fileType, data, alwaysEncode)}, nil
		}
		content, err := newResourceLink(ctx, data, contentType, mediaService)
		if err != nil {
			return nil, err
		}
		return []mcp.Content{content}, nil
	}
}

// binaryTextContent は、申告がテキスト・画像・音声のどれでもないボディを text の content にする。
// UTF-8 として読めないものは、そのままでは JSON にするときに壊れるので base64（URL セーフ）にする。
// base64 のテキストは中身を検査できないので、ファイルとして記録する。常に base64 にするもの以外は、
// 読める部分をテキストとしても検査する（テキストだけを見るガードレールを、すり抜けないようにする）。
func binaryTextContent(
	ctx context.Context, fileType string, data []byte, alwaysEncode bool,
) mcp.Content {
	if len(data) == 0 || (!alwaysEncode && utf8.Valid(data)) {
		return plainTextContent(ctx, fileType, data)
	}
	text := base64.URLEncoding.EncodeToString(data)
	readable := data
	if alwaysEncode {
		readable = nil
	}
	recordEncodedFile(ctx, text, readable, func() guardrail.File {
		return guardrail.File{MIMEType: fileType, Data: data}
	})
	return &mcp.TextContent{Text: text}
}

// plainTextContent は、data をそのまま text の content にする。テキストとして検査しても中の文章が
// 分からないもの（ASCII だけの PDF など）は、ファイルとしても記録する。
func plainTextContent(ctx context.Context, fileType string, data []byte) mcp.Content {
	baseType, _, _ := strings.Cut(fileType, ";")
	if len(data) > 0 && !isPlainText(strings.TrimSpace(baseType), data) {
		recordUploadedFile(ctx, func() guardrail.File {
			return guardrail.File{MIMEType: fileType, Data: data}
		})
	}
	return &mcp.TextContent{Text: string(data)}
}

// lineTextTypes は、IsTextContentType には含まれないが、中身がそのまま読めるテキストの種類。
var lineTextTypes = []string{
	"application/x-ndjson", "application/ndjson", "application/jsonl", "application/x-jsonl",
	"application/jsonlines", "application/x-jsonlines", "application/csv",
	"application/toml", "application/sql", "application/graphql",
	"application/javascript", "application/x-javascript", "application/x-sh",
}

// isPlainText は、data をテキストとして検査すれば、中の文章が分かるかを返す。baseType は、パラメータを
// 除いた種類。
//
// ASCII だけの PDF や RTF は、テキストとして読めても、中の文章を符号化できる。RTF は text/rtf とも
// 申告されるので、種類だけでは決めない。フォーム（application/x-www-form-urlencoded）や JWT も
// 中の文章を符号化できるので、テキストには含めない。JSON は、profile の URI が種類になっていることがある
// （wrapsJSONArray を参照）ので、中身でも判定する。
func isPlainText(baseType string, data []byte) bool {
	if guardrail.IsRTF(data) || guardrail.IsPDF(data) {
		return false
	}
	baseType = strings.ToLower(baseType)
	return oastomcptool.IsTextContentType(baseType) ||
		strings.HasSuffix(baseType, "+yaml") ||
		slices.Contains(lineTextTypes, baseType) || json.Valid(data)
}

// warnAuthValueProblem は、認証に使えない authValue を警告する。警告が無いと、バックエンドの 401 や
// リクエストの組み立ての失敗としてしか現れず、設定の誤りだと分からない。
func warnAuthValueProblem(ctx context.Context, server string, auth *config.AuthValue) {
	if problem := auth.Problem(); problem != "" {
		slog.WarnContext(ctx, "authValue cannot authenticate to the backend",
			slog.String("server", server), slog.String("problem", problem))
	}
}
