package cmd

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os/signal"
	"slices"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/n-creativesystem/go-packages/lib/trace"
	"github.com/nonchan7720/manifold/pkg/config"
	domainedge "github.com/nonchan7720/manifold/pkg/domain/edge"
	"github.com/nonchan7720/manifold/pkg/infrastructure/aws"
	"github.com/nonchan7720/manifold/pkg/infrastructure/memory"
	"github.com/nonchan7720/manifold/pkg/infrastructure/redis"
	"github.com/nonchan7720/manifold/pkg/infrastructure/sqlite"
	"github.com/nonchan7720/manifold/pkg/infrastructure/storage"
	"github.com/nonchan7720/manifold/pkg/infrastructure/store"
	httphandler "github.com/nonchan7720/manifold/pkg/interfaces/http"
	"github.com/nonchan7720/manifold/pkg/interfaces/http/middleware"
	"github.com/nonchan7720/manifold/pkg/internal/logging"
	"github.com/nonchan7720/manifold/pkg/internal/mcpsrv"
	"github.com/nonchan7720/manifold/pkg/internal/oastomcptool"
	"github.com/nonchan7720/manifold/pkg/internal/telemetry"
	"github.com/nonchan7720/manifold/pkg/services/authz"
	edgeservices "github.com/nonchan7720/manifold/pkg/services/edge"
	"github.com/nonchan7720/manifold/pkg/services/guardrail"
	"github.com/nonchan7720/manifold/pkg/services/identity"
	"github.com/nonchan7720/manifold/pkg/services/toolmetrics"
	"github.com/nonchan7720/manifold/pkg/util"
	"github.com/spf13/cobra"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/metric"
)

func newGatewayCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "gateway",
		Short: "Start mcp gateway server",
		RunE: func(cmd *cobra.Command, args []string) error {
			redactor := util.NewURLRedactor(globalConfig.BackendURLs()...)
			// 起動の失敗は標準エラーに出るので、ログと同じ規則で伏せる。
			return redactor.Error(runGatewayServer(cmd.Context(), redactor))
		},
	}
}

// storageHostURL は、設定されたホスト URL を解析し、メディアの配信パスを付けて返す。
// 空文字や不正な値は起動を止めず、警告ログを出した上で nil(ストレージ提供の URL を
// そのまま使う)を返す。
func storageHostURL(ctx context.Context, rawURL string) *url.URL {
	if rawURL == "" {
		return nil
	}
	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		slog.WarnContext(ctx, "invalid storage host URL; using storage-provided URL",
			slog.String("host_url", rawURL),
			slog.String("error", err.Error()),
		)
		return nil
	}
	return parsedURL.JoinPath(util.MediaDownloadPath)
}

// newHTTPHandler composes the shared middleware chain around mux.
// publicURL is gateway.publicURL ("" when unset).
func newHTTPHandler(mux http.Handler, publicURL string) http.Handler {
	return middleware.Logging(middleware.Recover(
		middleware.CorsMiddleware(middleware.PublicURL(publicURL, mux)),
	))
}

// resolveMCPServer resolves the *mcp.Server to serve pathValue: a reverse
// server (per-identityKey server from the edge registry), an MCP backend
// (lazy-connect), or an OpenAPI-backed server. Returns nil (causing the
// caller to answer as "not found") when pathValue is empty, unknown, or its
// backend/reverse connection cannot be established.
func resolveMCPServer(
	ctx context.Context,
	mcpSrv *mcpsrv.MCPServer,
	reverseGateway *mcpsrv.ReverseGateway,
	pathValue string,
) *mcp.Server {
	if pathValue == "" {
		return nil
	}

	if reverseGateway != nil && reverseGateway.HasServer(pathValue) {
		srv, err := reverseGateway.ResolveServer(ctx, pathValue)
		if err != nil {
			slog.ErrorContext(ctx, "failed to resolve reverse mcp server",
				slog.String("server", pathValue), slog.String("error", err.Error()))
			return nil
		}
		return srv
	}

	// stdio バックエンドはプロセスを全呼び出し元で共有するため、遅延接続で
	// 1回だけ起動しておく（IsPersistent）。http バックエンドは ListTools・
	// CallTool 等が操作ごとに独立したセッションを張る完全ステートレス方式の
	// ため、ここで事前接続しても意味がなく、また呼び出し元の認証コンテキスト
	// を先取りして共有セッションに焼き付けてしまう（マルチテナント漏洩の再現）
	// ことになるため呼び出さない。
	if bc, ok := mcpSrv.BackendClient(pathValue); ok && bc.IsPersistent() {
		if err := bc.EnsureConnected(ctx); err != nil {
			slog.ErrorContext(ctx, "failed to connect mcp backend",
				slog.String("backend", pathValue),
				slog.String("error", err.Error()))
			return nil
		}
	}

	srv, err := mcpSrv.Server(pathValue)
	if err != nil {
		slog.ErrorContext(
			ctx,
			"mcp server not found",
			slog.String("server", pathValue),
			slog.String("error", err.Error()),
		)
		return nil
	}
	return srv
}

// identityKeyFromReverseServer derives the identityKey for a request bound
// for srv, a reverse-transport server: the fixed StaticIdentityKey under
// static pairing, or the profile named by srv.Identity's Resolver under
// remote pairing (config validation guarantees identityResolvers[srv.Identity]
// exists whenever this runs, short of a wiring bug — see the default branch
// of writeIdentityError).
func identityKeyFromReverseServer(
	ctx context.Context,
	srv *config.Server,
	edgeCfg config.EdgeConfig,
	identityResolvers map[string]identity.Resolver,
	r *http.Request,
) (domainedge.IdentityKey, error) {
	if edgeCfg.IsStaticPairing() {
		return domainedge.StaticIdentityKey, nil
	}
	resolver, ok := identityResolvers[srv.Identity]
	if !ok {
		return "", fmt.Errorf(
			"mcpAuthMiddleware: no identity resolver wired for profile %q", srv.Identity,
		)
	}
	return resolver.Resolve(ctx, r)
}

// writeIdentityError maps identityKeyFromReverseServer's error to the
// JSON error body {"error": code} used across the edge endpoints (see
// httphandler.EdgePairHandler): 401 for a bad/missing credential (with the
// same WWW-Authenticate challenge as middleware.JWT's pass-through path,
// since reverse skips that middleware), 503 while the identity source is
// unreachable, 500 for anything else (a wiring bug, since config validation
// should make every other case unreachable). Every case is logged since none
// of them carry through to the response body beyond the short error code.
func writeIdentityError(w http.ResponseWriter, r *http.Request, err error) {
	status, code := http.StatusInternalServerError, "internal_error"
	switch {
	case errors.Is(err, identity.ErrUnauthenticated):
		status, code = http.StatusUnauthorized, "unauthenticated"
		w.Header().Set("WWW-Authenticate", fmt.Sprintf(
			`Bearer resource_metadata="%s"`,
			middleware.ProtectedResourceMetadataURL(r),
		))
	case errors.Is(err, identity.ErrUnavailable):
		status, code = http.StatusServiceUnavailable, "identity_unavailable"
	}
	slog.ErrorContext(r.Context(), "mcpAuthMiddleware: failed to resolve identityKey",
		slog.String("error", err.Error()), slog.Int("status", status), slog.String("code", code))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
}

// mcpAuthMiddleware protects the /mcp/{server_name} route. For a
// reverse-transport server it derives identityKey (skipping the pass-through
// JWT check entirely, which has no backend to forward the Bearer token to —
// docs/design/webmcp-reverse-gateway_ja.md「拡張と identity の紐づけ」) and
// stores it in the request context (domainedge.WithIdentityKey) for
// ReverseGateway.ResolveServer to read back. Every other server keeps the
// middleware.JWT check, which verifies the Bearer token only for servers with
// mcpServers.<name>.auth.jwt (see newTokenVerifiers) and passes it through
// otherwise.
func mcpAuthMiddleware(
	servers config.Servers,
	reverseGateway *mcpsrv.ReverseGateway,
	edgeCfg config.EdgeConfig,
	identityResolvers map[string]identity.Resolver,
	pathValueName string,
	jwtOpts ...middleware.JWTOption,
) func(http.Handler) http.Handler {
	jwt := middleware.JWT(servers, pathValueName, jwtOpts...)
	return func(next http.Handler) http.Handler {
		withJWT := jwt(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			name := r.PathValue(pathValueName)
			srv, exists := servers[name]
			if reverseGateway == nil || !exists || !reverseGateway.HasServer(name) {
				withJWT.ServeHTTP(w, r)
				return
			}

			identityKey, err := identityKeyFromReverseServer(
				r.Context(), srv, edgeCfg, identityResolvers, r,
			)
			if err != nil {
				writeIdentityError(w, r, err)
				return
			}
			ctx := domainedge.WithIdentityKey(r.Context(), identityKey)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// newTokenVerifiers builds, once per server at startup, the verifier for every
// server with mcpServers.<name>.auth.jwt, keyed by server name. A verifier
// failing to construct (e.g. an unreachable JWKS URL) is a startup error, not
// a per-request one, as for identities.
func newTokenVerifiers(
	ctx context.Context, servers config.Servers,
) (map[string]middleware.TokenVerifier, error) {
	verifiers := map[string]middleware.TokenVerifier{}
	for name, srv := range servers {
		if srv == nil || srv.Auth == nil || srv.Auth.JWT == nil {
			continue
		}
		cfg := srv.Auth.JWT
		v, err := identity.NewJWTVerifier(
			ctx, cfg.Issuer, cfg.JWKSURL, cfg.Audience, identity.WithRequiredExpiration(),
		)
		if err != nil {
			return nil, fmt.Errorf("mcpServers.%s.auth.jwt: %w", name, err)
		}
		verifiers[name] = v
	}
	return verifiers, nil
}

// newAuthHandler builds the OAuth 2.1 authorization server handler that cfg
// exposes to downstream MCP clients.
func newAuthHandler(cfg *config.Config, storeClient store.Client) *httphandler.AuthHandler {
	return httphandler.NewAuthHandler(
		storeClient,
		cfg.MCPServer,
		httphandler.WithEncryptKeyByBase64(cfg.Gateway.EncryptKey),
		httphandler.WithCIMD(cfg.OAuth.CIMD),
	)
}

// newAuthzDecider builds the single authz.Decider shared by every consumer
// of cfg (authzMiddlewareFn and httphandler.NewMCPHandler's tool-catalog
// check), or nil when tool authorization is disabled.
func newAuthzDecider(cfg config.AuthzConfig) authz.Decider {
	if !cfg.Enabled {
		return nil
	}
	return authz.NewOPADecider(cfg, nil)
}

// authzMiddlewareFn builds the per-server mcp.Middleware factory wiring
// mcpsrv.NewAuthzMiddleware into every backend MCPServer and ReverseGateway
// build, or nil when tool authorization is disabled — the shared decision
// point for whether authz.enabled adds anything to the request path at all.
func authzMiddlewareFn(
	cfg config.AuthzConfig, decider authz.Decider, servers config.Servers,
) func(name string) []mcp.Middleware {
	if !cfg.Enabled {
		return nil
	}
	cfg = cfg.WithDefaults()
	return func(name string) []mcp.Middleware {
		return []mcp.Middleware{
			mcpsrv.NewAuthzMiddleware(
				name, serviceCodeOf(servers, name), decider, cfg.Headers, cfg.Input.FromHeaders,
			),
		}
	}
}

// guardrailMiddlewareFn builds the per-server mcp.Middleware factory wiring
// mcpsrv.NewGuardrailMiddleware into every backend MCPServer and
// ReverseGateway build, or nil when the guardrail is disabled.
func guardrailMiddlewareFn(
	cfg config.GuardrailConfig, servers config.Servers,
) func(name string) []mcp.Middleware {
	if !cfg.Enabled {
		return nil
	}
	g := guardrail.NewHTTPGuardrail(cfg, nil)
	opts := mcpsrv.GuardrailOptions{
		PreCall:      cfg.PreCall(),
		PostCall:     cfg.PostCall(),
		ResourceRead: cfg.ResourceRead(),
		Files:        cfg.Files.Enabled,
		MaxFileBytes: cfg.Files.MaxBytesOrDefault(),
	}
	return func(name string) []mcp.Middleware {
		return []mcp.Middleware{
			mcpsrv.NewGuardrailMiddleware(name, serviceCodeOf(servers, name), g, opts),
		}
	}
}

// combineMiddlewareFns concatenates the middlewares of fns, in order (the
// first fn's middlewares end up outermost). nil fns are skipped; it returns
// nil when every fn is nil.
func combineMiddlewareFns(
	fns ...func(name string) []mcp.Middleware,
) func(name string) []mcp.Middleware {
	var active []func(name string) []mcp.Middleware
	for _, fn := range fns {
		if fn != nil {
			active = append(active, fn)
		}
	}
	if len(active) == 0 {
		return nil
	}
	return func(name string) []mcp.Middleware {
		var out []mcp.Middleware
		for _, fn := range active {
			out = append(out, fn(name)...)
		}
		return out
	}
}

// serviceCodeOf はサーバー name のサービスコードを返す。設定に無い名前
// （通常は起こらない）はサーバー名をそのまま使う（ServiceCode の既定と同じ）。
func serviceCodeOf(servers config.Servers, name string) string {
	if srv, ok := servers[name]; ok && srv != nil {
		return srv.ServiceCode()
	}
	return name
}

func newMCPServer(
	ctx context.Context,
	servers config.Servers,
	contentManagementService *storage.ContentManagementService,
	gateway config.Gateway,
	middlewareFn func(name string) []mcp.Middleware,
	extraOpts ...mcpsrv.Option,
) (*mcpsrv.MCPServer, error) {
	opts := slices.Clone(extraOpts)
	if middlewareFn != nil {
		opts = append(opts, mcpsrv.WithServerMiddleware(middlewareFn))
	}
	mcpSrv := mcpsrv.NewMCPServer(servers, contentManagementService, opts...)
	if err := mcpSrv.Init(ctx); err != nil {
		return nil, err
	}
	mcpSrv.StartSpecRefresh(ctx, gateway.SpecRefresh)
	return mcpSrv, nil
}

func runGatewayServer(ctx context.Context, redactor *util.URLRedactor) error {
	ctx, cancel := signal.NotifyContext(ctx, syscall.SIGTERM, syscall.SIGINT)
	defer cancel()

	if err := oastomcptool.SetFileFetchConfig(globalConfig.FileFetch); err != nil {
		return err
	}

	if generated, err := globalConfig.ApplyEphemeralDefaults(); err != nil {
		return err
	} else if generated {
		slog.WarnContext(ctx, "gateway.encryptKey is not set; using a random key "+
			"(fine for the in-memory store, set it for redis or sqlite)")
	}

	storeClient, err := newStoreClient(ctx)
	if err != nil {
		return err
	}
	defer storeClient.Close()

	var (
		mediaService           storage.MediaService
		enabledDownloadContent bool
	)
	switch globalConfig.Storage.Type {
	case "s3":
		awsCfg, err := aws.NewConfig(ctx)
		if err != nil {
			return err
		}
		s3Client := aws.NewS3Client(awsCfg)
		mediaService = storage.NewS3Uploader(
			s3Client,
			globalConfig.Storage.S3.Bucket,
			globalConfig.Storage.S3.KeyPrefix,
		)
		if err := mediaService.AccessCheck(ctx); err != nil {
			return err
		}
		enabledDownloadContent = true
	default:
		mediaService = storage.NewNoopUploader()
	}
	hostURL := storageHostURL(ctx, globalConfig.Storage.HostURL)
	contentManagementService := storage.NewContentManagementService(hostURL, mediaService)
	meterProvider, metricsHandler, cleanupTelemetry, err := setupTelemetry(ctx, redactor)
	if err != nil {
		return err
	}
	defer cleanupTelemetry()

	auditLogger, toolMetricsRecorder, closeToolCallRecorders, err := newToolCallRecorders(ctx)
	if err != nil {
		return err
	}
	defer closeToolCallRecorders()

	authHandler := newAuthHandler(globalConfig, storeClient)
	healthHandler := httphandler.NewHealthHandler()
	const pathServerName = "server_name"
	authzDecider := newAuthzDecider(globalConfig.Authz)
	// ツールメトリクスは authz より外側に置き、認可で拒否された呼び出しも数える。
	// authz の内側にガードレールを置く（拒否した呼び出しはガードレールに送らない）。
	policyMiddleware := combineMiddlewareFns(
		toolMetricsMiddlewareFn(toolMetricsRecorder, globalConfig.Authz, globalConfig.MCPServer),
		authzMiddlewareFn(globalConfig.Authz, authzDecider, globalConfig.MCPServer),
		guardrailMiddlewareFn(globalConfig.Guardrail, globalConfig.MCPServer),
	)
	mcpSrv, err := newMCPServer(
		ctx,
		globalConfig.MCPServer,
		contentManagementService,
		globalConfig.Gateway,
		policyMiddleware,
		mcpsrv.WithAuditLogger(auditLogger),
	)
	if err != nil {
		return err
	}
	defer mcpSrv.Close()
	tokenVerifiers, err := newTokenVerifiers(ctx, globalConfig.MCPServer)
	if err != nil {
		return err
	}

	mcpHandler := httphandler.NewMCPHandler(
		globalConfig.MCPServer, mcpSrv, globalConfig.Authz.WithDefaults(), authzDecider,
		httphandler.WithMCPTokenVerifiers(tokenVerifiers),
	)

	edgeCfg := globalConfig.Gateway.Edge.WithDefaults()
	pairingService := edgeservices.NewPairingService(storeClient)
	edgeRegistry := edgeservices.NewInMemoryRegistry()
	reverseGateway := mcpsrv.NewReverseGateway(
		edgeRegistry,
		pairingService,
		edgeCfg,
		globalConfig.MCPServer,
		mcpsrv.WithReverseServerMiddleware(reverseServerMiddlewareFn(
			globalConfig.MCPServer, policyMiddleware, auditLogger,
		)),
		mcpsrv.WithDeviceEventAudit(auditLogger),
	)
	// closeToolCallRecorders（監査ログを閉じる）より後に defer するので、先に動く。
	defer reverseGateway.Close(ctx)
	reverseGateway.Init(ctx)
	edgeWSHandler := httphandler.NewEdgeWSHandler(edgeCfg, pairingService, reverseGateway)
	edgePairHandler := httphandler.NewEdgePairHandler(pairingService, edgeCfg,
		httphandler.WithOnUnpair(func(ctx context.Context, deviceID string) {
			reverseGateway.ForgetDevice(ctx, deviceID, nil)
		}))

	// identityResolvers backs mcpAuthMiddleware's remote-pairing branch (see
	// docs/design/webmcp-reverse-gateway_ja.md「ユーザー識別」). A profile
	// failing to construct here (e.g. an unreachable JWKS URL for source:
	// jwt) is a startup error, not a per-request one.
	encryptKey, err := base64.StdEncoding.DecodeString(globalConfig.Gateway.EncryptKey)
	if err != nil {
		return fmt.Errorf("decode gateway.encryptKey: %w", err)
	}
	identityResolvers, err := identity.NewResolvers(ctx, globalConfig.Identities, encryptKey)
	if err != nil {
		return err
	}

	var publicURL string
	if globalConfig.Gateway.PublicURL != "" {
		publicURL, err = config.NormalizeOrigin(globalConfig.Gateway.PublicURL)
		if err != nil {
			return fmt.Errorf("gateway.publicURL: %w", err)
		}
	}
	mcpHTTPSrv := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		return resolveMCPServer(r.Context(), mcpSrv, reverseGateway, r.PathValue(pathServerName))
	}, &mcp.StreamableHTTPOptions{
		Stateless: true,
	})
	mux := http.NewServeMux()
	authHandler.RegisterRoutes(
		mux,
		pathServerName,
		middleware.MCPServerApp(globalConfig.MCPServer, pathServerName),
	)
	mux.Handle(
		fmt.Sprintf("/mcp/{%s}", pathServerName),
		middleware.MaxBodyBytes(globalConfig.Gateway.MaxRequestBodySize)(
			mcpAuthMiddleware(
				globalConfig.MCPServer, reverseGateway, edgeCfg, identityResolvers, pathServerName,
				middleware.WithTokenVerifiers(tokenVerifiers),
			)(webOriginMiddleware(
				globalConfig.MCPServer,
				globalConfig.Gateway,
				globalConfig.Identities,
				pathServerName,
			)(
				mcpHTTPSrv,
			)),
		),
	)
	mux.Handle("/mcp/list", mcpListWebOriginMiddleware(
		globalConfig.MCPServer, globalConfig.Gateway, globalConfig.Identities,
		http.HandlerFunc(mcpHandler.MCPList),
	))
	mux.Handle("/healthz", http.HandlerFunc(healthHandler.Healthz))
	mux.Handle("/readyz", http.HandlerFunc(healthHandler.Readyz))
	mux.Handle("GET /edge/ws", edgeWSHandler)
	mux.HandleFunc("POST /edge/pair", edgePairHandler.Pair)
	mux.HandleFunc("POST /edge/unpair", edgePairHandler.Unpair)
	if metricsHandler != nil {
		mux.Handle("/metrics", metricsHandler)
	}

	if enabledDownloadContent {
		mediaHandler := &httphandler.MediaHandler{
			ContentManager: contentManagementService,
		}
		mux.Handle(
			fmt.Sprintf("%s/{id}", util.MediaDownloadPath),
			http.HandlerFunc(mediaHandler.DownloadContent),
		)
	}

	gateway := globalConfig.Gateway
	servePort := gateway.Port
	if servePort == 0 {
		servePort = 8081
	}
	timeouts := gateway.Timeouts.WithDefaults()
	srv := &http.Server{
		Addr: fmt.Sprintf(":%d", servePort),
		Handler: telemetry.ActiveRequests(meterProvider, func(r *http.Request) bool {
			return middleware.IsProbePath(r.URL.Path) || r.URL.Path == "/metrics"
		})(otelhttp.NewHandler(
			newHTTPHandler(mux, publicURL),
			fmt.Sprintf("%s/%s", trace.OpenTelemetryTracerName, "gateway"),
			otelhttp.WithFilter(func(r *http.Request) bool {
				return !middleware.IsProbePath(r.URL.Path)
			}),
		)),
		ReadHeaderTimeout: timeouts.ReadHeader,
		ReadTimeout:       timeouts.Read,
		WriteTimeout:      timeouts.Write,
		IdleTimeout:       timeouts.Idle,
	}
	sd := gateway.Shutdown.WithDefaults()
	return runServer(ctx, srv, "gateway", servePort, gateway.Cert, gateway.Key, shutdownOptions{
		onShutdown: healthHandler.SetNotReady,
		drainDelay: sd.DrainDelay,
		timeout:    sd.Timeout,
	})
}

// setupTelemetry は、トレース・メトリクス・ログの出力を設定する。cleanup は溜まっている分を送ってから
// 止める。
func setupTelemetry(ctx context.Context, redactor *util.URLRedactor) (
	meterProvider metric.MeterProvider, metricsHandler http.Handler, cleanup func(), err error,
) {
	var cleanups []func()
	stopAll := func() {
		for _, stop := range slices.Backward(cleanups) {
			stop()
		}
	}
	defer func() {
		if err != nil {
			stopAll()
		}
	}()
	_, stopTracer, err := telemetry.NewTracerProvider(
		ctx, &globalConfig.Telemetry, globalConfig.BackendURLs()...,
	)
	if err != nil {
		return nil, nil, nil, err
	}
	cleanups = append(cleanups, stopTracer)

	meterProvider, metricsHandler, stopMeter, err := telemetry.NewMeterProvider(
		ctx, &globalConfig.Telemetry,
	)
	if err != nil {
		return nil, nil, nil, err
	}
	cleanups = append(cleanups, stopMeter)

	_, stopLogger, err := telemetry.NewLoggerProvider(ctx, &globalConfig.Telemetry)
	if err != nil {
		return nil, nil, nil, err
	}
	cleanups = append(cleanups, stopLogger)
	// spec の取得などの起動中のログにも URL が載るので、サーバーを作る前に切り替える。
	setDefaultLogger(redactor)
	return meterProvider, metricsHandler, stopAll, nil
}

// setDefaultLogger は、JSON を標準出力へ、設定に応じて OTLP へも送るロガーを既定にする。
func setDefaultLogger(redactor *util.URLRedactor) {
	slog.SetDefault(slog.New(logging.NewRedacting(slog.NewMultiHandler(
		logging.NewOTEL(logging.NewJSONHandler()),
		logging.NewOTELLogs(),
	), redactor)))
}

// newToolCallRecorders builds what records every tools/call: the audit logger
// (globalConfig.Audit) and the tool metrics recorder (globalConfig.ToolMetrics),
// each nil when disabled. closeAll stops both; call it after the HTTP server has
// finished in-flight requests, so their tools/call are recorded too.
func newToolCallRecorders(ctx context.Context) (
	audit *mcpsrv.AuditLogger, rec *toolmetrics.Recorder, closeAll func(), err error,
) {
	audit, err = newAuditLogger()
	if err != nil {
		return nil, nil, nil, err
	}
	rec, stopToolMetrics, err := startToolMetrics(ctx, globalConfig.ToolMetrics, globalConfig.Redis)
	if err != nil {
		_ = audit.Close()
		return nil, nil, nil, err
	}
	return audit, rec, func() {
		stopToolMetrics()
		_ = audit.Close()
	}, nil
}

// newAuditLogger builds the audit logger for globalConfig.Audit (nil when
// disabled).
func newAuditLogger() (*mcpsrv.AuditLogger, error) {
	var auditLogger *mcpsrv.AuditLogger
	if globalConfig.Audit.Enabled {
		var err error
		auditLogger, err = mcpsrv.NewAuditLogger(
			globalConfig.Audit, globalConfig.Authz.WithDefaults().Headers,
		)
		if err != nil {
			return nil, err
		}
	}
	return auditLogger, nil
}

// reverseServerMiddlewareFn builds the per-server middleware factory for
// reverse (WebMCP) servers: the same tool filter, authz and audit layers as
// every other server (see mcpsrv.ServerToolMiddlewares).
func reverseServerMiddlewareFn(
	servers config.Servers,
	authzFn func(name string) []mcp.Middleware,
	audit *mcpsrv.AuditLogger,
) func(name string) []mcp.Middleware {
	return func(name string) []mcp.Middleware {
		var authzMiddlewares []mcp.Middleware
		if authzFn != nil {
			authzMiddlewares = authzFn(name)
		}
		return mcpsrv.ServerToolMiddlewares(name, servers[name], authzMiddlewares, audit)
	}
}

// singleInstanceStoreWarning はインメモリストアで起動したときの注意喚起。
// プロセス間で状態を共有できないため、複数レプリカでは OAuth フローなどが壊れる。
const singleInstanceStoreWarning = "the in-memory store is not shared between processes: " +
	"run a single replica, or configure redis to scale out"

// newStoreClient はグローバル設定に基づいてストレージクライアントを生成する。
// sqlite.path が設定されている場合はSQLiteを、memory.enabled が true の場合はインメモリを、
// それ以外の場合はRedisを使用する。
// Redisの設定が無い場合は、外部サービス不要で動作するインメモリにフォールバックする。
func newStoreClient(ctx context.Context) (store.Client, error) {
	if globalConfig.SQLite != nil && globalConfig.SQLite.Path != "" {
		c, err := sqlite.NewClient(ctx, globalConfig.SQLite.Path)
		if err != nil {
			return nil, err
		}
		c.StartCleanup(ctx, 5*time.Minute)
		return c, nil
	}
	if globalConfig.Memory != nil && globalConfig.Memory.Enabled {
		slog.WarnContext(ctx, singleInstanceStoreWarning)
		return memory.NewClient(ctx)
	}
	if globalConfig.Redis == nil {
		slog.WarnContext(ctx, "no storage backend configured, falling back to the in-memory store")
		slog.WarnContext(ctx, singleInstanceStoreWarning)
		return memory.NewClient(ctx)
	}
	return redis.NewClient(ctx, globalConfig.Redis)
}

// shutdownOptions は runServer のグレースフルシャットダウンの挙動。ゼロ値は
// 「ドレイン待ちなし、タイムアウト 30 秒」。
type shutdownOptions struct {
	// onShutdown は SIGTERM 受信直後（ドレイン待ちの前）に呼ばれる。readiness を落とす用途。
	onShutdown func()
	// drainDelay は onShutdown 後、Shutdown を呼ぶまで新規リクエストを受け付け続ける時間。
	drainDelay time.Duration
	// timeout は Shutdown が処理中リクエストの完了を待つ上限。
	timeout time.Duration
}

// runServer starts an HTTP server and handles graceful shutdown.
func runServer(
	ctx context.Context,
	srv *http.Server,
	name string,
	port int,
	certFile, keyFile string,
	sd shutdownOptions,
) error {
	errCh := make(chan error, 1)
	go func() {
		slog.InfoContext(ctx, "starting server", slog.String("name", name), slog.Int("port", port))
		if certFile != "" && keyFile != "" {
			if err := srv.ListenAndServeTLS(
				certFile,
				keyFile,
			); err != nil &&
				!errors.Is(err, http.ErrServerClosed) {
				errCh <- fmt.Errorf("%s error: %w", name, err)
			}
		} else {
			if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errCh <- fmt.Errorf("%s error: %w", name, err)
			}
		}
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		slog.InfoContext(ctx, "shutdown signal received", slog.String("server", name))
	}

	if sd.onShutdown != nil {
		sd.onShutdown()
	}
	// ctx は SIGTERM で取り消し済みなので、そこから派生させると Shutdown が
	// 即座に打ち切られ処理中リクエストを落としてしまう。取り消しを切り離す。
	baseCtx := context.WithoutCancel(ctx)
	if sd.drainDelay > 0 {
		slog.InfoContext(baseCtx, "draining before shutdown",
			slog.String("server", name), slog.Duration("drainDelay", sd.drainDelay))
		select {
		case <-time.After(sd.drainDelay):
		case err := <-errCh:
			return err
		}
	}
	timeout := sd.timeout
	if timeout <= 0 {
		timeout = config.DefaultShutdownTimeout
	}
	shutdownCtx, cancel := context.WithTimeout(baseCtx, timeout)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("%s graceful shutdown error: %w", name, err)
	}
	slog.InfoContext(shutdownCtx, "graceful shutdown completed", slog.String("server", name))
	return nil
}
