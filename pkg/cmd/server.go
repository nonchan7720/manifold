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
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"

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
	"github.com/nonchan7720/manifold/pkg/internal/client"
	"github.com/nonchan7720/manifold/pkg/internal/logging"
	"github.com/nonchan7720/manifold/pkg/internal/mcpsrv"
	"github.com/nonchan7720/manifold/pkg/internal/oastomcptool"
	"github.com/nonchan7720/manifold/pkg/internal/telemetry"
	"github.com/nonchan7720/manifold/pkg/services/agentaffinity"
	"github.com/nonchan7720/manifold/pkg/services/authz"
	edgeservices "github.com/nonchan7720/manifold/pkg/services/edge"
	"github.com/nonchan7720/manifold/pkg/services/guardrail"
	"github.com/nonchan7720/manifold/pkg/services/identity"
	"github.com/spf13/cobra"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/metric"
)

func newGatewayCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "gateway",
		Short: "Start mcp gateway server",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runGatewayServer(cmd.Context())
		},
	}
}

// storageHostURL は設定されたホスト URL を解析する。空文字や不正な値は起動を止めず、
// 警告ログを出した上で nil(ストレージ提供の URL をそのまま使う)を返す。
func storageHostURL(ctx context.Context, rawURL, path string) *url.URL {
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
	return parsedURL.JoinPath(path)
}

// newHTTPHandler composes the shared middleware chain around mux.
func newHTTPHandler(mux http.Handler) http.Handler {
	return middleware.Logging(middleware.Recover(middleware.CorsMiddleware(mux)))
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

	// shared スコープの stdio バックエンドはプロセスを全呼び出し元で共有するため、
	// 遅延接続で1回だけ起動しておく（IsPersistent）。agent スコープの stdio は
	// エージェントごとに最初のバックエンド呼び出しで起動するので、ここでは
	// 起動しない（initialize だけのリクエストでプロセスを増やさない）。http バックエンドは ListTools・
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
			fmt.Sprintf("failed to not found mcp server: %s", pathValue),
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

// agentIdentityMiddleware derives the calling agent's identityKey for an
// agent-scoped stdio server (mcpServers.<name>.session.scope: agent) from the
// identities profile named by session.identity, and stores it in the request
// context (domainedge.WithIdentityKey) for MCPBackendClient to pick the
// agent's own backend process. Config validation guarantees the profile
// exists, so a missing resolver is a wiring bug (500 via writeIdentityError).
func agentIdentityMiddleware(
	srv *config.Server, identityResolvers map[string]identity.Resolver, next http.Handler,
) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resolver, ok := identityResolvers[srv.Session.Identity]
		if !ok {
			writeIdentityError(w, r, fmt.Errorf(
				"mcpAuthMiddleware: no identity resolver wired for profile %q",
				srv.Session.Identity,
			))
			return
		}
		identityKey, err := resolver.Resolve(r.Context(), r)
		if err != nil {
			writeIdentityError(w, r, err)
			return
		}
		ctx := domainedge.WithIdentityKey(r.Context(), identityKey)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// mcpAuthMiddleware protects the /mcp/{server_name} route. For a
// reverse-transport server it derives identityKey (skipping the pass-through
// JWT check entirely, which has no backend to forward the Bearer token to —
// docs/design/webmcp-reverse-gateway_ja.md「拡張と identity の紐づけ」) and
// stores it in the request context (domainedge.WithIdentityKey) for
// ReverseGateway.ResolveServer to read back. Every other server keeps the
// middleware.JWT check, which verifies the Bearer token only for servers with
// mcpServers.<name>.auth.jwt (see newTokenVerifiers) and passes it through
// otherwise. An agent-scoped stdio server additionally derives the agent's
// identityKey after that check (agentIdentityMiddleware) and, with
// agentForwarder (gateway.stdio.advertiseURL; nil on a single replica),
// forwards the request to the replica that owns the agent's process.
func mcpAuthMiddleware(
	servers config.Servers,
	reverseGateway *mcpsrv.ReverseGateway,
	edgeCfg config.EdgeConfig,
	identityResolvers map[string]identity.Resolver,
	agentForwarder *agentaffinity.Forwarder,
	pathValueName string,
	jwtOpts ...middleware.JWTOption,
) func(http.Handler) http.Handler {
	jwt := middleware.JWT(servers, pathValueName, jwtOpts...)
	return func(next http.Handler) http.Handler {
		withJWT := jwt(next)
		// agent スコープの stdio サーバーは、下流の認証（auth.jwt）を通した後に
		// エージェントを識別し、複数レプリカならそのプロセスを持つレプリカへ送る。
		withAgentIdentity := map[string]http.Handler{}
		for name, srv := range servers {
			if srv == nil || !srv.IsAgentScopedStdio() {
				continue
			}
			h := next
			if agentForwarder != nil {
				h = agentForwarder.Wrap(
					name, agentaffinity.LeaseFor(srv.Session.IdleTimeoutOrDefault()), h,
				)
			}
			withAgentIdentity[name] = jwt(agentIdentityMiddleware(srv, identityResolvers, h))
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			name := r.PathValue(pathValueName)
			if h, ok := withAgentIdentity[name]; ok {
				h.ServeHTTP(w, r)
				return
			}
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

// newAgentForwarder sets up forwarding of agent-scoped stdio requests to the
// replica owning the agent's process (gateway.stdio.advertiseURL). It returns
// nils when advertiseURL is unset (a single replica). Config validation
// guarantees a shared store (redis) whenever it is set.
func newAgentForwarder(
	ctx context.Context,
	cfg config.StdioGatewayConfig,
	storeClient store.Client,
	encryptKey []byte,
	mp metric.MeterProvider,
) (*agentaffinity.Registry, *agentaffinity.Forwarder, error) {
	if cfg.AdvertiseURL == "" {
		return nil, nil, nil
	}
	registry := agentaffinity.NewRegistry(storeClient, agentaffinity.Peer{
		Instance: uuid.NewString(),
		URL:      strings.TrimSuffix(cfg.AdvertiseURL, "/"),
	})
	if err := registry.Start(ctx); err != nil {
		return nil, nil, err
	}
	forwarder := agentaffinity.NewForwarder(registry, encryptKey, client.PeerTransport(), mp)
	return registry, forwarder, nil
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
		// 判定 input の service はサーバーのサービスコード。設定に無い名前
		// （通常は起こらない）はサーバー名をそのまま使う（ServiceCode の既定と同じ）。
		service := name
		if srv, ok := servers[name]; ok && srv != nil {
			service = srv.ServiceCode()
		}
		return []mcp.Middleware{
			mcpsrv.NewAuthzMiddleware(name, service, decider, cfg.Headers, cfg.Input.FromHeaders),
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
		service := name
		if srv, ok := servers[name]; ok && srv != nil {
			service = srv.ServiceCode()
		}
		return []mcp.Middleware{
			mcpsrv.NewGuardrailMiddleware(name, service, g, opts),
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

func newMCPServer(
	ctx context.Context,
	servers config.Servers,
	contentManagementService *storage.ContentManagementService,
	gateway config.Gateway,
	middlewareFn func(name string) []mcp.Middleware,
	extraOpts ...mcpsrv.Option,
) (*mcpsrv.MCPServer, error) {
	opts := append(slices.Clone(extraOpts), mcpsrv.WithStdioConfig(gateway.Stdio))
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

func runGatewayServer(ctx context.Context) error {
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
	const mediaDownloadPath = "/media/download"
	hostURL := storageHostURL(ctx, globalConfig.Storage.HostURL, mediaDownloadPath)
	contentManagementService := storage.NewContentManagementService(hostURL, mediaService)
	_, cleanup, err := telemetry.NewTracerProvider(ctx, &globalConfig.Telemetry)
	if err != nil {
		return err
	}
	defer cleanup()

	meterProvider, metricsHandler, metricsCleanup, err := telemetry.NewMeterProvider(
		ctx,
		&globalConfig.Telemetry,
	)
	if err != nil {
		return err
	}
	defer metricsCleanup()

	_, logsCleanup, err := telemetry.NewLoggerProvider(ctx, &globalConfig.Telemetry)
	if err != nil {
		return err
	}
	defer logsCleanup()

	auditLogger, err := newAuditLogger()
	if err != nil {
		return err
	}
	defer func() { _ = auditLogger.Close() }()

	authHandler := newAuthHandler(globalConfig, storeClient)
	healthHandler := httphandler.NewHealthHandler()
	const pathServerName = "server_name"
	authzDecider := newAuthzDecider(globalConfig.Authz)
	// authz の内側にガードレールを置く（拒否した呼び出しはガードレールに送らない）。
	policyMiddleware := combineMiddlewareFns(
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
		// エージェントのプロセスの履歴。作り直し（アイドル回収・Pod の入れ替わり）で
		// 状態が失われたことを、戻ってきたエージェントに知らせるために使う。
		mcpsrv.WithStdioAgentHistory(agentaffinity.NewHistory(storeClient)),
	)
	if err != nil {
		return err
	}
	defer mcpSrv.Close()
	mcpHandler := httphandler.NewMCPHandler(
		globalConfig.MCPServer, mcpSrv, globalConfig.Authz.WithDefaults(), authzDecider,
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
	)
	reverseGateway.Init(ctx)
	edgeWSHandler := httphandler.NewEdgeWSHandler(edgeCfg, pairingService, reverseGateway)
	edgePairHandler := httphandler.NewEdgePairHandler(pairingService, edgeCfg)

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

	tokenVerifiers, err := newTokenVerifiers(ctx, globalConfig.MCPServer)
	if err != nil {
		return err
	}

	agentRegistry, agentForwarder, err := newAgentForwarder(
		ctx, globalConfig.Gateway.Stdio, storeClient, encryptKey, meterProvider,
	)
	if err != nil {
		return err
	}
	// シャットダウンの開始時に生存記録を消し、他のレプリカにエージェントを
	// すぐ引き継がせる（Stop は 2 回目以降何もしない）。
	stopAgentRegistry := func() {
		if agentRegistry != nil {
			stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			agentRegistry.Stop(stopCtx)
		}
	}
	defer stopAgentRegistry()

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
				globalConfig.MCPServer, reverseGateway, edgeCfg, identityResolvers, agentForwarder,
				pathServerName, middleware.WithTokenVerifiers(tokenVerifiers),
			)(mcpHTTPSrv),
		),
	)
	mux.Handle("/mcp/list", http.HandlerFunc(mcpHandler.MCPList))
	mux.Handle("/healthz", http.HandlerFunc(healthHandler.Healthz))
	mux.Handle("/readyz", http.HandlerFunc(healthHandler.Readyz))
	mux.Handle("GET /edge/ws", edgeWSHandler)
	mux.HandleFunc("POST /edge/pair", edgePairHandler.Pair)
	if metricsHandler != nil {
		mux.Handle("/metrics", metricsHandler)
	}

	if enabledDownloadContent {
		mediaHandler := &httphandler.MediaHandler{
			ContentManager: contentManagementService,
		}
		mux.Handle(
			fmt.Sprintf("%s/{id}", mediaDownloadPath),
			http.HandlerFunc(mediaHandler.DownloadContent),
		)
	}

	slogHandler := slog.NewMultiHandler(
		logging.NewOTEL(logging.NewJSONHandler()),
		logging.NewOTELLogs(),
	)
	logger := slog.New(slogHandler)
	slog.SetDefault(logger)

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
			newHTTPHandler(mux),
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
		onShutdown: func() {
			healthHandler.SetNotReady()
			stopAgentRegistry()
		},
		drainDelay: sd.DrainDelay,
		timeout:    sd.Timeout,
	})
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
