package httphandler

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	mcpauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"github.com/n-creativesystem/go-packages/lib/trace"
	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/nonchan7720/manifold/pkg/infrastructure/store"
	"github.com/nonchan7720/manifold/pkg/interfaces/http/middleware"
	"github.com/nonchan7720/manifold/pkg/internal/client"
	"github.com/nonchan7720/manifold/pkg/internal/contexts"
	"github.com/nonchan7720/manifold/pkg/util"
	"golang.org/x/oauth2"
)

// AuthSession 進行中の認証セッションのために、Redisに保存されたデータを保持。
type AuthSession struct {
	ClientID            string `json:"client_id,omitempty"`
	RedirectURI         string `json:"redirect_uri,omitempty"`
	State               string `json:"state,omitempty"`
	CodeChallenge       string `json:"code_challenge,omitempty"`
	CodeChallengeMethod string `json:"code_challenge_method,omitempty"`
	Resource            string `json:"resource,omitempty"` // RFC 8707
	// アップストリームのOAuth2設定のスナップショット（コールバック時に必要）
	OAuth2ClientID     string   `json:"oauth2_client_id,omitempty"`
	OAuth2ClientSecret string   `json:"oauth2_client_secret,omitempty"`
	OAuth2TokenURL     string   `json:"oauth2_token_url,omitempty"`
	OAuth2Scopes       []string `json:"oauth2_scopes,omitempty"`
	// 上流認可サーバーへのリクエストで使用した PKCE code_verifier
	UpstreamCodeVerifier string `json:"upstream_code_verifier,omitempty"`
	// 認可の開始時に上流へ渡したコールバック URL。トークン交換の redirect_uri はこれと完全に
	// 一致しなければならない（RFC 6749 4.1.3）ので、コールバックの要求から組み立て直さない。
	UpstreamRedirectURI string `json:"upstream_redirect_uri,omitempty"`
	MCPServerName       string `json:"mcp_server_name"`
}

// AuthCodeData 認証コードとトークンの交換に関するデータを保持。
type AuthCodeData struct {
	ClientID            string `json:"client_id,omitempty"`
	CodeChallenge       string `json:"code_challenge"`
	CodeChallengeMethod string `json:"code_challenge_method"`
	Resource            string `json:"resource,omitempty"`
	UpstreamTokenKey    string `json:"upstream_token_key"` // アップストリーム・トークンのRedisキー
	MCPServerName       string `json:"mcp_server_name"`
}

// ClientRegistration 動的に登録された OAuth 2.0 クライアント（RFC 7591）を保持。
type ClientRegistration struct {
	ClientID                string   `json:"client_id"`
	ClientIDIssuedAt        int64    `json:"client_id_issued_at"`
	RedirectURIs            []string `json:"redirect_uris"`
	GrantTypes              []string `json:"grant_types"`
	ResponseTypes           []string `json:"response_types"`
	ClientName              string   `json:"client_name,omitempty"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method,omitempty"`
}

type StoreClientRegistration struct {
	ClientRegistration
	MCPServerName string `json:"mcp_server_name"`
	// Source は登録経路（ClientSourceDCR / ClientSourceCIMD）。
	Source string `json:"source,omitempty"`
}

// RefreshTokenSession リフレッシュトークン使用時に上流 OAuth2 設定を復元するためのデータ。
type RefreshTokenSession struct {
	OAuth2ClientID     string   `json:"oauth2_client_id"`
	OAuth2ClientSecret string   `json:"oauth2_client_secret"`
	OAuth2TokenURL     string   `json:"oauth2_token_url"`
	OAuth2Scopes       []string `json:"oauth2_scopes"`
	MCPServerName      string   `json:"mcp_server_name"`
	Resource           string   `json:"resource,omitempty"`
	ClientID           string   `json:"client_id,omitempty"`
}

// AuthHandler CLIおよびMCPクライアントの両方に対して、OAuth 2.1認証サーバーを実装。
type AuthHandler struct {
	store       store.Client
	servers     config.Servers
	tokenEncKey []byte
	// httpClient は運用者が設定した上流 URL（OAuth の token/discovery など）の取得に使う。
	// 既定は client.SafeHTTPClient()（SKIP_SECURE_CLIENT で private IP 制限を緩和できる）。
	httpClient *http.Client
	// cimdHTTPClient は下流クライアントが指定した CIMD client_id URL の取得に使う。
	// 既定は client.StrictHTTPClient()（環境変数で private IP 制限を緩和できない）。
	cimdHTTPClient *http.Client
	cimd           config.CIMDConfig
}

type AuthHandlerOption func(h *AuthHandler)

func WithEncryptKey(key []byte) AuthHandlerOption {
	return func(h *AuthHandler) {
		h.tokenEncKey = slices.Clone(key)
	}
}

func WithEncryptKeyByBase64(key string) AuthHandlerOption {
	v, err := base64.StdEncoding.DecodeString(key)
	if err != nil {
		panic(err)
	}
	return WithEncryptKey(v)
}

// WithCIMD は下流クライアントの CIMD 受け入れ設定を差し替える。
func WithCIMD(cfg config.CIMDConfig) AuthHandlerOption {
	return func(h *AuthHandler) {
		h.cimd = cfg.WithDefaults()
	}
}

// WithHTTPClient は外部 URL 取得に使う HTTP クライアントを差し替える（主にテスト用）。
// 上流 URL 用（既定 client.SafeHTTPClient()）と CIMD client_id URL 用
// （既定 client.StrictHTTPClient()）の両方を同じクライアントに置き換える。
func WithHTTPClient(c *http.Client) AuthHandlerOption {
	return func(h *AuthHandler) {
		h.httpClient = c
		h.cimdHTTPClient = c
	}
}

func NewAuthHandler(
	storeClient store.Client,
	servers config.Servers,
	opts ...AuthHandlerOption,
) *AuthHandler {
	h := &AuthHandler{
		store:          storeClient,
		servers:        servers,
		httpClient:     client.SafeHTTPClient(),
		cimdHTTPClient: client.StrictHTTPClient(),
		cimd:           config.CIMDConfig{}.WithDefaults(),
	}
	for _, opt := range opts {
		opt(h)
	}
	if len(h.tokenEncKey) == 0 {
		h.tokenEncKey = make([]byte, 32)
		if _, err := rand.Read(h.tokenEncKey); err != nil {
			panic(fmt.Sprintf("failed to generate token encryption key: %v", err))
		}
	}
	return h
}

func (h *AuthHandler) RegisterRoutes(
	mux *http.ServeMux,
	pathServerName string,
	middleware func(h http.HandlerFunc) http.HandlerFunc,
) {
	mux.HandleFunc(
		fmt.Sprintf("GET /.well-known/oauth-protected-resource/mcp/{%s}", pathServerName),
		middleware(wrapMCPServer(h.OauthProtectedResource)),
	)
	mux.HandleFunc(
		fmt.Sprintf("GET /.well-known/oauth-authorization-server/mcp/{%s}", pathServerName),
		middleware(wrapMCPServer(h.MetadataEndpoint)),
	)
	mux.HandleFunc(
		fmt.Sprintf("GET /{%s}/auth/login", pathServerName),
		middleware(wrapMCPServer(ownAuthServerOnly(h.LoginEndpoint))),
	)
	mux.HandleFunc("GET /authorize", wrapMCPServer(h.LoginEndpoint))
	mux.HandleFunc(
		fmt.Sprintf("GET /{%s}/auth/callback", pathServerName),
		middleware(wrapMCPServer(ownAuthServerOnly(h.CallbackEndpoint))),
	)
	mux.HandleFunc("GET /callback", wrapMCPServer(h.CallbackEndpoint))
	mux.HandleFunc(
		fmt.Sprintf("POST /{%s}/auth/token", pathServerName),
		middleware(wrapMCPServer(ownAuthServerOnly(h.TokenEndpoint))),
	)
	mux.HandleFunc("POST /token", wrapMCPServer(h.TokenEndpoint))
	// // Dynamic Client Registration (RFC 7591)
	mux.HandleFunc(
		fmt.Sprintf("POST /{%s}/auth/clients", pathServerName),
		middleware(wrapMCPServer(ownAuthServerOnly(h.RegisterClientEndpoint))),
	)
	mux.HandleFunc("POST /register", h.RegisterClientEndpointByClaudeCode)
}

// ownAuthServerOnly は Manifold を認可サーバーとして使わないサーバー（forwardCallerToken）
// への認可系エンドポイントの呼び出しを 404 で打ち切る。サーバー名がパスに無い
// /authorize などは、ここではなく resolveLoginServer が解決後に同じ判定を行う。
func ownAuthServerOnly(
	next func(w http.ResponseWriter, r *http.Request, srv *config.Server),
) func(w http.ResponseWriter, r *http.Request, srv *config.Server) {
	return func(w http.ResponseWriter, r *http.Request, srv *config.Server) {
		if srv != nil && !srv.UsesOwnAuthorizationServer() {
			http.NotFound(w, r)
			return
		}
		next(w, r, srv)
	}
}

func wrapMCPServer(
	next func(w http.ResponseWriter, r *http.Request, srv *config.Server),
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		ctx = trace.StartSpan(ctx, "httphandler/AuthHandler/Middleware/WrapMCPServer")
		defer func() { trace.EndSpan(ctx, nil) }()
		*r = *r.WithContext(ctx)
		srvCfg := contexts.FromServerContext(ctx)
		next(w, r, srvCfg)
	}
}

func (h *AuthHandler) OauthProtectedResource(
	w http.ResponseWriter,
	r *http.Request,
	srv *config.Server,
) {
	ctx := r.Context()
	ctx = trace.StartSpan(ctx, "httphandler/AuthHandler/OauthProtectedResource")
	defer func() { trace.EndSpan(ctx, nil) }()

	// gateway.publicURL が無ければ、ベース URL は外部から来る Host から組み立てるので、解析
	// できない値も来うる。そのまま u.JoinPath を呼ぶと nil で panic するため、400 で打ち切る。
	u, err := url.Parse(middleware.BaseURL(r))
	if err != nil {
		slog.WarnContext(ctx, "invalid base URL for protected resource metadata",
			slog.String("server", srv.Name))
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	mcpServerURL := u.JoinPath("/mcp", url.PathEscape(srv.Name)).String()
	metadata := map[string]any{
		"bearer_methods_supported": []string{"header"},
		"resource":                 mcpServerURL,
		"resource_documentation":   mcpServerURL,
	}
	switch {
	case srv.UsesOwnAuthorizationServer():
		metadata["authorization_servers"] = []string{mcpServerURL}
	case srv.Auth != nil && srv.Auth.JWT != nil:
		// forwardCallerToken: Manifold は認可サーバーにならない。トークンを検証する
		// issuer があればそれを案内し、無ければ authorization_servers（RFC 9728 で任意）を省く。
		metadata["authorization_servers"] = []string{srv.Auth.JWT.Issuer}
	}
	writeWellKnownMetadata(w, srv, metadata)
}

// MetadataEndpoint serves /.well-known/oauth-authorization-server
func (h *AuthHandler) MetadataEndpoint(w http.ResponseWriter, r *http.Request, srv *config.Server) {
	ctx := r.Context()
	ctx = trace.StartSpan(ctx, "httphandler/AuthHandler/MetadataEndpoint")
	defer func() { trace.EndSpan(ctx, nil) }()

	if !srv.UsesOwnAuthorizationServer() {
		http.NotFound(w, r)
		return
	}
	metadata := authorizationServerMetadata(middleware.BaseURL(r), srv.Name)
	if h.cimd.Enabled {
		metadata["client_id_metadata_document_supported"] = true
	}
	writeWellKnownMetadata(w, srv, metadata)
}

// authorizationServerMetadata は RFC 8414 の認可サーバーメタデータのうち、設定に依らない部分を返す。
func authorizationServerMetadata(baseURL, srvName string) map[string]any {
	serverBaseURL := fmt.Sprintf("%s/%s", baseURL, srvName)
	return map[string]any{
		// RFC 8414: issuer は authorization_servers で公開した URL と一致しなければならない。
		// OauthProtectedResource が "http://host/mcp/{name}" を返すので issuer も同じにする。
		"issuer":                           fmt.Sprintf("%s/mcp/%s", baseURL, srvName),
		"authorization_endpoint":           serverBaseURL + "/auth/login",
		"token_endpoint":                   serverBaseURL + "/auth/token",
		"registration_endpoint":            serverBaseURL + "/auth/clients",
		"response_types_supported":         []string{"code"},
		"grant_types_supported":            []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported": []string{"S256"},
		"token_endpoint_auth_methods_supported": []string{
			"none",
			"client_secret_post",
			"client_secret_basic",
		},
		"resource_indicators_supported": true,
	}
}

// writeWellKnownMetadata は .well-known のメタデータ応答に共通する後処理を行う。
// 上流 OAuth2 にスコープが設定されていれば scopes_supported を加え、JSON で書き出す。
func writeWellKnownMetadata(w http.ResponseWriter, srv *config.Server, metadata map[string]any) {
	if o := srv.EffectiveOAuth2(); o != nil && len(o.Scopes) > 0 {
		metadata["scopes_supported"] = o.Scopes
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(metadata)
}

// RegisterClientEndpoint POST /auth/clients リクエストを処理します（動的クライアント登録、RFC 7591）。
func (h *AuthHandler) RegisterClientEndpoint(
	w http.ResponseWriter,
	r *http.Request,
	srv *config.Server,
) {
	ctx := r.Context()
	ctx = trace.StartSpan(ctx, "httphandler/AuthHandler/RegisterClientEndpoint")
	var err error
	defer func() { trace.EndSpan(ctx, err) }()

	var req dcrRequest
	if req, err = decodeDCRRequest(w, r); err != nil {
		return
	}
	err = h.registerDCRClient(ctx, ctx, w, req, srv.Name)
}

var (
	claudeCodeClientName = regexp.MustCompile(`Claude Code \(([^)]+)\)`)
)

// RegisterClientEndpointByClaudeCode POST /register リクエストを処理します（動的クライアント登録、RFC 7591）。
// 登録を紐付ける MCP サーバーは client_name（"Claude Code (<MCP サーバー名>)"）から決める。
func (h *AuthHandler) RegisterClientEndpointByClaudeCode(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ctx = trace.StartSpan(ctx, "httphandler/AuthHandler/RegisterClientEndpointByClaudeCode")
	var err error
	defer func() { trace.EndSpan(ctx, err) }()

	var req dcrRequest
	if req, err = decodeDCRRequest(w, r); err != nil {
		return
	}
	var mcpName string
	if match := claudeCodeClientName.FindStringSubmatch(req.ClientName); len(match) > 1 {
		mcpName = match[1]
	}
	if mcpName == "" {
		writeDCRError(w, http.StatusBadRequest, "invalid_client_name")
		return
	}
	// このルートは wrapMCPServer を通らない。ストアへの書き込みは従来どおり
	// このハンドラのスパンを含まない r.Context() で行う。
	err = h.registerDCRClient(ctx, r.Context(), w, req, mcpName)
}

// dcrRequest は動的クライアント登録（RFC 7591）のリクエストボディ。
type dcrRequest struct {
	RedirectURIs            []string `json:"redirect_uris"`
	GrantTypes              []string `json:"grant_types"`
	ResponseTypes           []string `json:"response_types"`
	ClientName              string   `json:"client_name"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
}

// writeDCRError は動的クライアント登録の失敗応答（{"error": errCode}）を書き出す。
func writeDCRError(w http.ResponseWriter, status int, errCode string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": errCode})
}

// maxDCRBodyBytes は、DCR リクエストの本文の上限。登録は未認証で受け付け、内容を 90 日
// 保存するので、大きな登録を繰り返してストアを埋められないように小さく抑える。
const maxDCRBodyBytes = 64 << 10

// decodeDCRRequest はボディを maxDCRBodyBytes までに制限して DCR リクエストをデコードする。
// 失敗したときは 400 invalid_client_metadata を書き込み、デコードのエラーを返す。
func decodeDCRRequest(w http.ResponseWriter, r *http.Request) (dcrRequest, error) {
	// json.Decoder は先頭の値だけで読むのを止め、その後ろの上限超過に気づかない。全体を読む。
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxDCRBodyBytes))
	var req dcrRequest
	if err == nil {
		err = json.Unmarshal(body, &req)
	}
	if err != nil {
		writeDCRError(w, http.StatusBadRequest, "invalid_client_metadata")
		return dcrRequest{}, err
	}
	return req, nil
}

// registerDCRClient は redirect_uris を検証し、既定値を補ったうえでクライアントを mcpServerName に
// 紐付けて登録し、201 で応答する。ctx はログ用、storeCtx はストアへの書き込み用のコンテキスト。
// 失敗したときは応答を書き込んだうえで、呼び出し側のスパンに記録するエラーを返す
// （redirect_uris が空のときは従来どおり nil を返す）。
func (h *AuthHandler) registerDCRClient(
	ctx, storeCtx context.Context,
	w http.ResponseWriter,
	req dcrRequest,
	mcpServerName string,
) error {
	if len(req.RedirectURIs) == 0 {
		writeDCRError(w, http.StatusBadRequest, "invalid_redirect_uri")
		return nil
	}

	// redirect_uri スキームを検証（https または http://localhost のみ許可）
	for _, uri := range req.RedirectURIs {
		if err := validateRedirectURI(uri); err != nil {
			slog.WarnContext(
				ctx,
				"invalid redirect_uri in client registration",
				slog.String("uri", util.SanitizeLog(uri)),
			)
			writeDCRError(w, http.StatusBadRequest, "invalid_redirect_uri")
			return err
		}
	}

	if len(req.GrantTypes) == 0 {
		req.GrantTypes = []string{"authorization_code"}
	}
	if len(req.ResponseTypes) == 0 {
		req.ResponseTypes = []string{"code"}
	}
	if req.TokenEndpointAuthMethod == "" {
		req.TokenEndpointAuthMethod = "none"
	}

	clientID := generateRandomString(32)
	reg := ClientRegistration{
		ClientID:                clientID,
		ClientIDIssuedAt:        time.Now().Unix(),
		RedirectURIs:            req.RedirectURIs,
		GrantTypes:              req.GrantTypes,
		ResponseTypes:           req.ResponseTypes,
		ClientName:              req.ClientName,
		TokenEndpointAuthMethod: req.TokenEndpointAuthMethod,
	}
	storeReg := StoreClientRegistration{
		ClientRegistration: reg,
		MCPServerName:      mcpServerName,
		Source:             ClientSourceDCR,
	}
	regJSON, err := json.Marshal(storeReg)
	if err != nil {
		slog.ErrorContext(ctx, "failed to marshal store registration", slog.Any("error", err))
		writeDCRError(w, http.StatusInternalServerError, "server_error")
		return err
	}
	if err = h.store.Set(
		storeCtx,
		dcrClientKeyPrefix+clientID,
		regJSON,
		90*24*time.Hour,
	); err != nil {
		slog.ErrorContext(ctx, "failed to store client registration", slog.Any("error", err))
		writeDCRError(w, http.StatusInternalServerError, "server_error")
		return err
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(reg)
	return nil
}

// resolveUpstreamClient は下流の client_id に割り当てられた上流 OAuth2 クライアントを返す。
// マッピングは上流の同意画面を下流クライアント名で表示させるためのもので、
// 同意状態は上流が管理する（manifold 側に同意スキップの経路は無い）。
func (h *AuthHandler) resolveUpstreamClient(
	srv *config.Server,
	downstreamClientID string,
) (clientID, clientSecret string, err error) {
	oauth2cfg := srv.EffectiveOAuth2()
	if oauth2cfg == nil {
		return "", "", fmt.Errorf("%w: oauth2 is not configured", errInvalidClient)
	}
	if upstream, ok := oauth2cfg.UpstreamClient(downstreamClientID); ok {
		return upstream.ClientID, upstream.ClientSecret, nil
	}
	if oauth2cfg.UnknownClientMode() == config.OAuth2UnknownClientReject {
		return "", "", fmt.Errorf(
			"%w: no upstream client is mapped for this downstream client", errInvalidClient,
		)
	}
	return oauth2cfg.ClientID, oauth2cfg.ClientSecret, nil
}

// clientAllowedForServer は解決したクライアントが srv の認可エンドポイントを使ってよいかを返す。
// Manifold は MCP サーバーごとに別の issuer を名乗るため、ある issuer で発行した client_id を
// 別の issuer で受け付ける理由が無い。CIMD クライアントは MCPServerName を持たず、MCP サーバー
// 横断で使えることが前提。srv が nil の経路は呼び出し側が MCPServerName からサーバーを解決する
// ため必ず一致する。
func clientAllowedForServer(clientReg *StoreClientRegistration, srv *config.Server) bool {
	if srv == nil || clientReg.Source != ClientSourceDCR || clientReg.MCPServerName == "" {
		return true
	}
	return clientReg.MCPServerName == srv.Name
}

type loginRequest struct {
	codeChallenge       string
	codeChallengeMethod string
	clientID            string
	redirectURI         string
	state               string
	resource            string
}

func loginRequestFromQuery(
	ctx context.Context,
	w http.ResponseWriter,
	r *http.Request,
) (loginRequest, bool) {
	q := r.URL.Query()
	req := loginRequest{
		codeChallenge:       q.Get("code_challenge"),
		codeChallengeMethod: q.Get("code_challenge_method"),
		clientID:            q.Get("client_id"),
		redirectURI:         q.Get("redirect_uri"),
		state:               q.Get("state"),
		resource:            q.Get("resource"), // RFC 8707
	}

	slog.InfoContext(ctx, "LoginEndpoint called",
		slog.String("client_id", util.SanitizeLog(req.clientID)),
		slog.String("redirect_uri", util.SanitizeLog(req.redirectURI)),
		slog.String("state_fp", util.Fingerprint(req.state)),
		slog.Bool("has_code_challenge", req.codeChallenge != ""),
	)

	if req.codeChallenge == "" || req.codeChallengeMethod != "S256" {
		slog.WarnContext(ctx, "invalid login request", slog.String("reason", "missing_pkce"))
		http.Error(
			w,
			"invalid_request: code_challenge or code_challenge_method missing/invalid",
			http.StatusBadRequest,
		)
		return loginRequest{}, false
	}

	if req.clientID == "" {
		slog.ErrorContext(ctx, "failed to client_id is empty")
		http.Error(w, "invalid_client_id", http.StatusBadRequest)
		return loginRequest{}, false
	}

	return req, true
}

// resolveLoginClient は登録済み（DCR）または CIMD で解決したクライアントの
// redirect_uri と照合してオープンリダイレクトを防ぐ。
func (h *AuthHandler) resolveLoginClient(
	ctx context.Context,
	w http.ResponseWriter,
	req loginRequest,
	srv *config.Server,
) (*StoreClientRegistration, bool, error) {
	clientReg, err := h.resolveClient(ctx, req.clientID)
	if err != nil {
		if !errors.Is(err, errInvalidClient) {
			slog.ErrorContext(ctx, "failed to resolve client",
				slog.String("client_id", util.SanitizeLog(req.clientID)),
				slog.Any("error", err))
			http.Error(w, "internal server error", http.StatusInternalServerError)
			return nil, false, err
		}
		slog.WarnContext(ctx, "unknown client_id in login request",
			slog.String("client_id", util.SanitizeLog(req.clientID)),
			slog.Any("error", err))
		http.Error(w, "invalid_client", http.StatusUnauthorized)
		return nil, false, err
	}
	if !clientAllowedForServer(clientReg, srv) {
		slog.WarnContext(ctx, "downstream client is not registered for this server",
			slog.String("client_id", util.SanitizeLog(req.clientID)),
			slog.String("client_name", util.SanitizeLog(clientReg.ClientName)),
			slog.String("registered_mcp_server_name", util.SanitizeLog(clientReg.MCPServerName)),
			slog.String("mcp_server_name", srv.Name))
		http.Error(w, "invalid_client", http.StatusUnauthorized)
		return nil, false, nil
	}
	if !redirectURIRegistered(clientReg.RedirectURIs, req.redirectURI) {
		slog.WarnContext(ctx, "redirect_uri not registered for client",
			slog.String("client_id", util.SanitizeLog(req.clientID)),
			slog.String("redirect_uri", util.SanitizeLog(req.redirectURI)))
		http.Error(w, "invalid_redirect_uri", http.StatusBadRequest)
		return nil, false, nil
	}
	return clientReg, true, nil
}

func (h *AuthHandler) resolveLoginServer(
	ctx context.Context,
	w http.ResponseWriter,
	r *http.Request,
	srv *config.Server,
	clientReg *StoreClientRegistration,
) *config.Server {
	if srv == nil {
		if v, ok := h.servers[clientReg.MCPServerName]; ok {
			srv = v
		}
	}
	if srv == nil {
		http.Error(w, "server not found", http.StatusNotFound)
		return nil
	}
	if !srv.UsesOwnAuthorizationServer() {
		http.NotFound(w, r)
		return nil
	}

	// OAuth2 設定がない HTTP MCP バックエンドは OAuth2.1 Auto-Discovery を試みる。
	// authValue / tokenExchange / googleServiceAccount / headers の Authorization で上流を
	// 認証しているサーバーは対象外:
	// 検出結果を srv.SetDiscoveredOAuth2 で記録すると transport の認証方式が oauth2 に切り替わり、
	// 設定した認証が黙って無効化されたうえ下流のトークンが上流へ転送されてしまう。
	// /register と /auth/login は未認証でも叩けるため、第三者がこの切り替えを起こせる。
	if srv.EffectiveOAuth2() == nil {
		if !srv.IsMCPBackend() || srv.Transport != config.MCPTransportHTTP ||
			srv.HasNonOAuth2BackendAuth() {
			http.Error(w, "oauth2 not configured for this server", http.StatusInternalServerError)
			return nil
		}
		discovered, err := h.discoverOAuth2(ctx, srv, middleware.BaseURL(r))
		if err != nil {
			slog.ErrorContext(ctx, "oauth2 discovery failed",
				slog.String("server", srv.Name), slog.String("error", err.Error()))
			// 詳細はログにだけ残す。上流の応答に由来する文言を下流クライアントへ返さない。
			http.Error(w, "oauth2 discovery failed", http.StatusInternalServerError)
			return nil
		}
		// discoverOAuth2 が返すのは採用済みの値。srv が h.servers と別のポインタでも、
		// 先勝ちで同じ値にそろえる。
		srv.SetDiscoveredOAuth2(discovered)
	}

	return srv
}

func (h *AuthHandler) startUpstreamAuthorization(
	ctx context.Context,
	w http.ResponseWriter,
	r *http.Request,
	req loginRequest,
	clientReg *StoreClientRegistration,
	srv *config.Server,
) error {
	upstreamClientID, upstreamClientSecret, err := h.resolveUpstreamClient(srv, req.clientID)
	if err != nil {
		slog.WarnContext(ctx, "downstream client is not allowed for this server",
			slog.String("client_id", util.SanitizeLog(req.clientID)),
			slog.String("client_name", util.SanitizeLog(clientReg.ClientName)),
			slog.String("mcp_server_name", srv.Name),
			slog.Any("error", err))
		http.Error(w, "invalid_client", http.StatusUnauthorized)
		return err
	}

	// 検出結果は並行に書かれ得るため、1 回だけ読んで以降は同じ値を使う。
	upstreamOAuth2 := srv.EffectiveOAuth2()
	if upstreamOAuth2 == nil {
		http.Error(w, "oauth2 not configured for this server", http.StatusInternalServerError)
		return fmt.Errorf("%w: oauth2 is not configured", errInvalidClient)
	}
	sessionID := generateRandomString(32)
	// 上流認可サーバー向けの PKCE verifier を生成（RFC 7636）
	upstreamVerifier := generateRandomString(43)

	callbackURL := fmt.Sprintf("%s/%s/auth/callback", middleware.BaseURL(r), srv.Name)

	session := AuthSession{
		ClientID:             req.clientID,
		RedirectURI:          req.redirectURI,
		State:                req.state,
		CodeChallenge:        req.codeChallenge,
		CodeChallengeMethod:  req.codeChallengeMethod,
		Resource:             req.resource,
		OAuth2ClientID:       upstreamClientID,
		OAuth2ClientSecret:   upstreamClientSecret,
		OAuth2TokenURL:       upstreamOAuth2.TokenURL,
		OAuth2Scopes:         upstreamOAuth2.Scopes,
		UpstreamCodeVerifier: upstreamVerifier,
		UpstreamRedirectURI:  callbackURL,
		MCPServerName:        srv.Name,
	}

	// 上流の client_secret・PKCE の verifier・クライアントの state を含むので暗号化する
	sessionJSON, _ := json.Marshal(session)
	encryptedSession, err := h.encryptToken(sessionJSON)
	if err != nil {
		slog.ErrorContext(ctx, "failed to encrypt auth session", slog.Any("error", err))
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return err
	}
	if err = h.store.Set(
		ctx,
		secretStoreKey(authSessionKeyPrefix, sessionID),
		encryptedSession,
		10*time.Minute,
	); err != nil {
		slog.ErrorContext(ctx, "failed to store auth session", slog.Any("error", err))
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return err
	}

	oauthCfg := &oauth2.Config{
		ClientID:     upstreamClientID,
		ClientSecret: upstreamClientSecret,
		RedirectURL:  callbackURL,
		Scopes:       upstreamOAuth2.Scopes,
		Endpoint: oauth2.Endpoint{
			AuthURL:  upstreamOAuth2.AuthURL,
			TokenURL: upstreamOAuth2.TokenURL,
		},
	}
	authCodeOpts := []oauth2.AuthCodeOption{oauth2.S256ChallengeOption(upstreamVerifier)}
	for name, value := range upstreamOAuth2.AuthParams {
		authCodeOpts = append(authCodeOpts, oauth2.SetAuthURLParam(name, value))
	}
	redirectURL := oauthCfg.AuthCodeURL(sessionID, authCodeOpts...)
	http.Redirect(w, r, redirectURL, http.StatusFound)
	return nil
}

func (h *AuthHandler) LoginEndpoint(w http.ResponseWriter, r *http.Request, srv *config.Server) {
	ctx := r.Context()
	ctx = trace.StartSpan(ctx, "httphandler/AuthHandler/LoginEndpoint")
	var err error
	defer func() { trace.EndSpan(ctx, err) }()

	req, ok := loginRequestFromQuery(ctx, w, r)
	if !ok {
		return
	}

	clientReg, ok, err := h.resolveLoginClient(ctx, w, req, srv)
	if !ok {
		return
	}

	srv = h.resolveLoginServer(ctx, w, r, srv, clientReg)
	if srv == nil {
		return
	}

	if err = h.startUpstreamAuthorization(ctx, w, r, req, clientReg, srv); err != nil {
		return
	}
}

// ownAuthServerDisabled は、name のサーバーが自前の認可サーバーを持たない設定
// （forwardCallerToken）に切り替わっているかを返す。パスにサーバー名の無い /token と
// /callback は、切り替え前に発行された認可コード・リフレッシュトークン・ログインセッション
// を受け付けてしまうので、保存データのサーバー名から現在の設定を引いて判定する。
// h.servers に無い名前は、従来どおりの扱いに任せるため false を返す。
func (h *AuthHandler) ownAuthServerDisabled(name string) bool {
	v, ok := h.servers[name]
	return ok && v != nil && !v.UsesOwnAuthorizationServer()
}

// grantIsForServer は、name のサーバーに発行した認可コードやリフレッシュトークンを、srv の
// トークンエンドポイントで使えるかを返す。別のサーバーで使えると、上流のトークンが、呼び出し側では
// srv のものとして扱われ、srv のバックエンドへ送られうる。
// srv が nil（パスにサーバー名の無い /token）か、name が空（古いデータ）なら区別しない。
func grantIsForServer(name string, srv *config.Server) bool {
	return srv == nil || name == "" || name == srv.Name
}

// refreshIsForServer は、session のリフレッシュトークンを srv のトークンエンドポイントで使えるかを
// 返す。上流は、同じ利用者とクライアントに同じリフレッシュトークンを返すことがある。そのとき
// 保存データは最後にログインしたサーバーの名前で上書きされるので、名前が違っても、srv が同じ上流の
// クライアントを使うなら受け付ける（srv にログインしても同じトークンが得られる）。
// srv に上流の OAuth 設定が無ければ拒否する。srv がこのトークンを発行したはずがなく、受け付けると、
// 呼び出し元のトークンを転送するだけのサーバーへ、別のサーバーの上流のトークンが渡る。自動検出の
// 前（再起動の直後など）も同じで、srv にログインし直せば検出される。
func (h *AuthHandler) refreshIsForServer(session RefreshTokenSession, srv *config.Server) bool {
	if grantIsForServer(session.MCPServerName, srv) {
		return true
	}
	upstream := srv.EffectiveOAuth2()
	if upstream == nil {
		return false
	}
	clientID, _, err := h.resolveUpstreamClient(srv, session.ClientID)
	return err == nil && clientID == session.OAuth2ClientID &&
		upstream.TokenURL == session.OAuth2TokenURL
}

// withTokenHTTPClient は、上流のトークンエンドポイントへの要求に使うクライアントを ctx に入れる。
// 本文に client_secret や認可コードが載るので、別のホストへのリダイレクトはたどらない。
func (h *AuthHandler) withTokenHTTPClient(ctx context.Context) context.Context {
	return context.WithValue(ctx, oauth2.HTTPClient, client.WithSameHostRedirect(h.httpClient))
}

// rejectCallback は、srv のコールバックで session のログインを完了させてよいかを調べる。
// 完了させないなら、応答を書き出して true を返す。
func rejectCallback(
	ctx context.Context, w http.ResponseWriter, session AuthSession, srv *config.Server,
) bool {
	// 別のサーバーで始めたログインを、このサーバーのものとして完了させない。保存した
	// コールバック URL で交換するので、パスの取り違えを上流は拒否してくれない。
	if !grantIsForServer(session.MCPServerName, srv) {
		slog.WarnContext(
			ctx,
			"callback rejected: session belongs to another server",
			slog.String("mcp_server", util.SanitizeLog(srv.Name)),
			slog.String("session_mcp_server", util.SanitizeLog(session.MCPServerName)),
		)
		http.Error(w, "invalid or expired session", http.StatusBadRequest)
		return true
	}
	// 切り替え前に始まったログインは、上流のトークン交換をせずに拒否する
	if !srv.UsesOwnAuthorizationServer() {
		slog.WarnContext(
			ctx,
			"callback rejected: server no longer uses its own authorization server",
			slog.String("mcp_server", util.SanitizeLog(srv.Name)),
		)
		http.Error(w, "invalid or expired session", http.StatusBadRequest)
		return true
	}
	return false
}

// rejectAuthCode は、code を srv のトークンエンドポイントで使えるかを調べる。
// 使えないなら、応答を書き出して true を返す。
func (h *AuthHandler) rejectAuthCode(
	ctx context.Context, w http.ResponseWriter, data AuthCodeData, code string, srv *config.Server,
) bool {
	// forwardCallerToken へ切り替えたサーバーのコードは使わせない（コードは消費する）
	if h.ownAuthServerDisabled(data.MCPServerName) {
		slog.WarnContext(
			ctx,
			"auth code rejected: server no longer uses its own authorization server",
			slog.String("mcp_server", util.SanitizeLog(data.MCPServerName)),
		)
		h.delSecretKeyed(ctx, authCodeKeyPrefix, code)
		writeTokenError(w, http.StatusBadRequest, oauthErrInvalidGrant, "")
		return true
	}

	if !grantIsForServer(data.MCPServerName, srv) {
		slog.WarnContext(ctx, "auth code rejected: issued for another server",
			slog.String("mcp_server", util.SanitizeLog(srv.Name)),
			slog.String("issued_for", util.SanitizeLog(data.MCPServerName)))
		writeTokenError(w, http.StatusBadRequest, oauthErrInvalidGrant, "")
		return true
	}
	return false
}

func (h *AuthHandler) CallbackEndpoint(
	w http.ResponseWriter,
	r *http.Request,
	srv *config.Server,
) {
	ctx := r.Context()
	ctx = trace.StartSpan(ctx, "httphandler/AuthHandler/CallbackEndpoint")
	var err error
	defer func() { trace.EndSpan(ctx, err) }()

	q := r.URL.Query()
	sessionID := q.Get("state")
	code := q.Get("code")
	upstreamError := q.Get("error")

	slog.InfoContext(ctx, "CallbackEndpoint called",
		slog.String("state_fp", util.Fingerprint(sessionID)),
		slog.Bool("has_code", code != ""),
	)
	if upstreamError != "" {
		slog.WarnContext(ctx, "upstream returned an authorization error",
			slog.String("upstream_error", util.SanitizeLog(upstreamError)))
	}

	if sessionID == "" || (code == "" && upstreamError == "") {
		slog.WarnContext(ctx, "callback missing params")
		http.Error(w, "missing state or code", http.StatusBadRequest)
		return
	}

	sessionJSON, err := h.getSecretKeyed(ctx, authSessionKeyPrefix, sessionID)
	if err != nil {
		err = sanitizeStoreErr("auth session not found", err)
		slog.WarnContext(
			ctx,
			"failed to look up auth session",
			slog.String("state_fp", util.Fingerprint(sessionID)),
			slog.Any("error", err),
		)
		if !errors.Is(err, store.ErrNotFound) {
			http.Error(w, "internal server error", http.StatusInternalServerError)
			return
		}
		http.Error(w, "invalid or expired session", http.StatusBadRequest)
		return
	}
	session, err := h.decodeAuthSession(sessionJSON)
	if err != nil {
		slog.ErrorContext(ctx, "failed to decode auth session", slog.Any("error", err))
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	h.delSecretKeyed(ctx, authSessionKeyPrefix, sessionID)
	if srv == nil {
		if v, ok := h.servers[session.MCPServerName]; ok {
			srv = v
		}
	}
	if srv == nil {
		http.Error(w, "server not found", http.StatusNotFound)
		return
	}
	if rejectCallback(ctx, w, session, srv) {
		return
	}

	if upstreamError != "" {
		// 利用者が同意を断ったときなど。クライアントへ返さないと、認可の結果を待ち続ける。
		redirectURI, redirectErr := authErrorRedirectURL(
			session.RedirectURI, authErrorCode(upstreamError), session.State,
		)
		if redirectErr != nil {
			err = redirectErr
			http.Error(w, "internal server error", http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, redirectURI, http.StatusFound)
		return
	}

	callbackURL := session.UpstreamRedirectURI
	if callbackURL == "" {
		// 1.32.x 以前が保存したセッション。上流へ渡した URL は Host から組み立てたものなので、
		// gateway.publicURL は使わない。
		callbackURL = fmt.Sprintf("%s/%s/auth/callback", middleware.RequestBaseURL(r), srv.Name)
	}

	// Exchange code with upstream OAuth2 server
	upstreamToken, err := h.exchangeUpstreamToken(ctx, session, code, callbackURL)
	if err != nil {
		slog.ErrorContext(ctx, "failed to exchange code with upstream", slog.Any("error", err))
		http.Error(w, "failed to authenticate with upstream", http.StatusInternalServerError)
		return
	}

	mcpCode, err := h.issueAuthCode(ctx, session, srv, upstreamToken)
	if err != nil {
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	redirectURI, err := authCodeRedirectURL(session.RedirectURI, mcpCode, session.State)
	if err != nil {
		slog.ErrorContext(ctx, "invalid redirect_uri in auth session", slog.Any("error", err))
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, redirectURI, http.StatusFound)
}

// issueAuthCode は、上流から受け取ったトークンを保存し、下流のクライアントがそれと引き換える
// 認可コードを発行する。失敗はログに出してから返す。
func (h *AuthHandler) issueAuthCode(
	ctx context.Context, session AuthSession, srv *config.Server, upstreamToken *oauth2.Token,
) (string, error) {
	tokenTTL := time.Hour
	if !upstreamToken.Expiry.IsZero() {
		if ttl := time.Until(upstreamToken.Expiry); ttl > 0 {
			tokenTTL = ttl
		}
	}

	tokenKey := "upstream_token:" + generateRandomString(32)
	tokenJSON, err := json.Marshal(upstreamToken) //nolint: gosec
	if err != nil {
		slog.ErrorContext(ctx, "failed to marshal upstream token", slog.Any("error", err))
		return "", err
	}
	// AES-256-GCM でトークンを暗号化して保存（平文保存を防ぐ）
	encryptedToken, err := h.encryptToken(tokenJSON)
	if err != nil {
		slog.ErrorContext(ctx, "failed to encrypt upstream token", slog.Any("error", err))
		return "", err
	}
	if err = h.store.Set(ctx, tokenKey, encryptedToken, tokenTTL); err != nil {
		slog.ErrorContext(ctx, "failed to store upstream token", slog.Any("error", err))
		return "", err
	}

	if upstreamToken.RefreshToken != "" {
		rtSession := RefreshTokenSession{
			OAuth2ClientID:     session.OAuth2ClientID,
			OAuth2ClientSecret: session.OAuth2ClientSecret,
			OAuth2TokenURL:     session.OAuth2TokenURL,
			OAuth2Scopes:       session.OAuth2Scopes,
			MCPServerName:      srv.Name,
			Resource:           session.Resource,
			ClientID:           session.ClientID,
		}
		rtSessionJSON, _ := json.Marshal(rtSession)
		encryptedRTSession, err := h.encryptToken(rtSessionJSON)
		if err != nil {
			slog.ErrorContext(ctx, "failed to encrypt refresh session", slog.Any("error", err))
		} else if err = h.store.Set(ctx, secretStoreKey(refreshSessionKeyPrefix, upstreamToken.RefreshToken), encryptedRTSession, 30*24*time.Hour); err != nil {
			slog.ErrorContext(ctx, "failed to store refresh session", slog.Any("error", err))
		}
	}

	mcpCode := generateRandomString(32)
	authCodeData := AuthCodeData{
		ClientID:            session.ClientID,
		CodeChallenge:       session.CodeChallenge,
		CodeChallengeMethod: session.CodeChallengeMethod,
		Resource:            session.Resource,
		UpstreamTokenKey:    tokenKey,
		MCPServerName:       srv.Name,
	}
	authCodeJSON, _ := json.Marshal(authCodeData)
	if err = h.store.Set(
		ctx,
		secretStoreKey(authCodeKeyPrefix, mcpCode),
		authCodeJSON,
		authCodeTTL,
	); err != nil {
		slog.ErrorContext(ctx, "failed to store auth code", slog.Any("error", err))
		return "", err
	}
	return mcpCode, nil
}

func (h *AuthHandler) TokenEndpoint(
	w http.ResponseWriter,
	r *http.Request,
	srv *config.Server,
) {
	ctx := r.Context()
	ctx = trace.StartSpan(ctx, "httphandler/AuthHandler/TokenEndpoint")
	var err error
	defer func() { trace.EndSpan(ctx, err) }()

	r.Body = http.MaxBytesReader(w, r.Body, 1<<20) // 1MB limit
	if err = r.ParseForm(); err != nil {
		writeTokenError(w, http.StatusBadRequest, oauthErrInvalidRequest, "malformed request body")
		return
	}
	grantType := r.FormValue("grant_type")
	code := r.FormValue("code")
	codeVerifier := r.FormValue("code_verifier")
	clientID := r.FormValue("client_id")
	resource := r.FormValue("resource") // RFC 8707

	slog.InfoContext(ctx, "TokenEndpoint called",
		slog.String("grant_type", util.SanitizeLog(grantType)),
		slog.Bool("has_code", code != ""),
		slog.Bool("has_verifier", codeVerifier != ""),
	)

	if grantType == "refresh_token" {
		h.handleRefreshTokenGrant(w, r, clientID, srv)
		return
	}

	if grantType != "authorization_code" {
		slog.WarnContext(
			ctx,
			"unsupported grant type",
			slog.String("grant_type", util.SanitizeLog(grantType)),
		)
		writeTokenError(w, http.StatusBadRequest, oauthErrUnsupportedGrantType, "")
		return
	}

	if code == "" || codeVerifier == "" {
		slog.WarnContext(ctx, "missing code or verifier")
		writeTokenError(
			w,
			http.StatusBadRequest,
			oauthErrInvalidRequest,
			"missing code or code_verifier",
		)
		return
	}

	authCodeJSON, err := h.getSecretKeyed(ctx, authCodeKeyPrefix, code)
	if err != nil {
		err = sanitizeStoreErr("auth code not found", err)
		slog.WarnContext(
			ctx,
			"failed to look up auth code",
			slog.String("code_fp", util.Fingerprint(code)),
			slog.Any("error", err),
		)
		writeGrantLookupError(w, err, "invalid or expired code")
		return
	}
	var authCodeData AuthCodeData
	if err = json.Unmarshal([]byte(authCodeJSON), &authCodeData); err != nil {
		slog.ErrorContext(ctx, "failed to unmarshal auth code data", slog.Any("error", err))
		writeTokenError(w, http.StatusInternalServerError, oauthErrServerError, "")
		return
	}

	if h.rejectAuthCode(ctx, w, authCodeData, code, srv) {
		return
	}

	// client_id をコード発行時のクライアントと照合
	if authCodeData.ClientID != "" && clientID != authCodeData.ClientID {
		slog.WarnContext(ctx, "client_id mismatch in token request",
			slog.String("expected", authCodeData.ClientID),
			slog.String("got", util.SanitizeLog(clientID)))
		writeTokenError(w, http.StatusUnauthorized, oauthErrInvalidClient, "")
		return
	}

	// Verify PKCE S256
	expectedChallenge := generateS256Challenge(codeVerifier)
	if expectedChallenge != authCodeData.CodeChallenge {
		writeTokenError(w, http.StatusBadRequest, oauthErrInvalidGrant, "invalid code_verifier")
		return
	}

	// Validate resource parameter (RFC 8707): if both sides specify resource, they must match
	if resource != "" && authCodeData.Resource != "" && resource != authCodeData.Resource {
		writeTokenError(
			w,
			http.StatusBadRequest,
			oauthErrInvalidTarget,
			"resource parameter mismatch",
		)
		return
	}

	// 読み出しと削除の間に同じコードの要求が並ぶと両方が通るので、先に使用済みの印を取った
	// 要求だけを進める（認可コードは 1 回だけ使える。RFC 6749 4.1.2）
	claimed, err := h.store.SetIfAbsent(
		ctx, secretStoreKey(authCodeUsedKeyPrefix, code), "1", authCodeTTL)
	if err != nil {
		slog.ErrorContext(ctx, "failed to claim auth code", slog.Any("error", err))
		writeTokenError(w, http.StatusInternalServerError, oauthErrServerError, "")
		return
	}
	if !claimed {
		slog.WarnContext(ctx, "auth code already used",
			slog.String("code_fp", util.Fingerprint(code)))
		writeTokenError(w, http.StatusBadRequest, oauthErrInvalidGrant, "invalid or expired code")
		return
	}
	h.delSecretKeyed(ctx, authCodeKeyPrefix, code)

	encryptedToken, err := h.store.Get(ctx, authCodeData.UpstreamTokenKey)
	if err != nil {
		slog.ErrorContext(ctx, "upstream token not found in redis", slog.Any("error", err))
		writeTokenError(w, http.StatusInternalServerError, oauthErrServerError, "")
		return
	}
	// コードは 1 回しか使えないので、上流のトークンもここで不要になる
	_ = h.store.Del(ctx, authCodeData.UpstreamTokenKey)
	tokenJSON, err := h.decryptToken(encryptedToken)
	if err != nil {
		slog.ErrorContext(ctx, "failed to decrypt upstream token", slog.Any("error", err))
		writeTokenError(w, http.StatusInternalServerError, oauthErrServerError, "")
		return
	}
	var upstreamToken oauth2.Token
	if err = json.Unmarshal(tokenJSON, &upstreamToken); err != nil {
		slog.ErrorContext(ctx, "failed to unmarshal upstream token", slog.Any("error", err))
		writeTokenError(w, http.StatusInternalServerError, oauthErrServerError, "")
		return
	}

	writeTokenResponse(w, &upstreamToken)
}

// writeTokenResponse は、上流のトークンをトークンエンドポイントの応答として書き込む。
func writeTokenResponse(w http.ResponseWriter, token *oauth2.Token) {
	var expiresIn int64
	if !token.Expiry.IsZero() {
		if secs := int64(time.Until(token.Expiry).Seconds()); secs > 0 {
			expiresIn = secs
		}
	}

	resp := map[string]any{
		"access_token": token.AccessToken,
		"token_type":   token.TokenType,
		"expires_in":   expiresIn,
	}
	if token.RefreshToken != "" {
		resp["refresh_token"] = token.RefreshToken
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(resp)
}

// upstreamAuthStyle は上流トークンエンドポイントへのクライアント認証方式を返す。
//
// client_secret が空のパブリッククライアント（CIMD など）では、x/oauth2 の自動検出が
// まず Basic 認証ヘッダで試し、上流が invalid_client を返すと同じ認可コードを
// client_id をボディに載せて再送する。最初の失敗で認可コードを失効させる認可サーバーでは
// ログインが失敗するため、最初から AuthStyleInParams に固定する。
// client_secret がある場合は従来どおり自動検出に任せる。
func upstreamAuthStyle(clientSecret string) oauth2.AuthStyle {
	if clientSecret == "" {
		return oauth2.AuthStyleInParams
	}
	return oauth2.AuthStyleAutoDetect
}

func (h *AuthHandler) exchangeUpstreamToken(
	ctx context.Context,
	session AuthSession,
	code, callbackURL string,
) (_ *oauth2.Token, rErr error) {
	ctx = trace.StartSpan(ctx, "httphandler/AuthHandler/exchangeUpstreamToken")
	defer func() { trace.EndSpan(ctx, rErr) }()

	ctx = h.withTokenHTTPClient(ctx)
	oauthCfg := &oauth2.Config{
		ClientID:     session.OAuth2ClientID,
		ClientSecret: session.OAuth2ClientSecret,
		RedirectURL:  callbackURL,
		Scopes:       session.OAuth2Scopes,
		Endpoint: oauth2.Endpoint{
			TokenURL:  session.OAuth2TokenURL,
			AuthStyle: upstreamAuthStyle(session.OAuth2ClientSecret),
		},
	}
	var opts []oauth2.AuthCodeOption
	if session.UpstreamCodeVerifier != "" {
		opts = append(opts, oauth2.VerifierOption(session.UpstreamCodeVerifier))
	}
	token, err := oauthCfg.Exchange(ctx, code, opts...)
	if err != nil {
		return nil, fmt.Errorf("upstream token exchange failed: %w", err)
	}
	return token, nil
}

var (
	//go:embed initialize.json
	initializeJSON string
)

// discoverOAuth2 は HTTP MCP バックエンドに対して OAuth2 エンドポイントを自動発見し、
// Dynamic Client Registration で ClientID を取得して config.OAuth2 を返す。
// 結果は h.servers にキャッシュされる。
func (h *AuthHandler) discoverOAuth2(
	ctx context.Context,
	srv *config.Server,
	gatewayBaseURL string,
) (_ *config.OAuth2, rErr error) {
	ctx = trace.StartSpan(ctx, "httphandler/AuthHandler/discoverOAuth2")
	defer func() { trace.EndSpan(ctx, rErr) }()
	// キャッシュを確認
	if cached, ok := h.servers[srv.Name]; ok {
		if o := cached.EffectiveOAuth2(); o != nil {
			return o, nil
		}
	}

	// Step 1: バックエンドに probe リクエストを送り 401 を取得
	// 設定済みの headers を付けて送る。X-Api-Key のような静的ヘッダーで認証している
	// バックエンドは 401 を返さず、検出は失敗する（oauth2 へ切り替わらない）。
	wwwAuthenticate, err := sendProbeRequest(ctx, srv.URL, h.httpClient, srv.ExtraHeaders)
	if err != nil {
		return nil, err
	}
	// Step 2/3: Protected Resource Metadata を取得して認可サーバーを特定
	resourceMeta, err := h.discoverResourceMetadata(ctx, srv.URL, wwwAuthenticate)
	if err != nil {
		return nil, err
	}

	// Step 4: 認可サーバーのメタデータを取得
	var (
		authMeta *oauthex.AuthServerMeta
		method   config.ClientRegistration
		lastErr  error
	)
	for _, server := range resourceMeta.AuthorizationServers {
		meta, err := getAuthMetadata(ctx, server, h.httpClient)
		if err != nil {
			lastErr = err
			continue
		}
		// クライアント登録手段（CIMD か DCR）を持たないサーバーは採用しない。
		m, ok := selectRegistrationMethod(srv, meta)
		if !ok {
			lastErr = fmt.Errorf(
				"authorization server %s %s",
				server, describeRegistrationUnsupported(srv),
			)
			continue
		}
		authMeta = meta
		method = m
		break
	}

	if authMeta == nil {
		if lastErr == nil {
			lastErr = errors.New("no authorization server found")
		}
		return nil, lastErr
	}

	// Step 5: ClientID/ClientSecret を決定する。
	// 方式は Step 4 で選んだ method に従う（未設定時は CIMD 優先、無理なら DCR）。
	clientID := ""
	clientSecret := ""
	if srv.ClientRegistration == "" && method == config.ClientRegistrationDCR &&
		srv.CIMDClientID != "" {
		slog.WarnContext(
			ctx,
			"upstream does not support cimd; falling back to dynamic client registration",
			slog.String("server", srv.Name),
		)
	}
	switch method {
	case config.ClientRegistrationCIMD:
		clientID = srv.CIMDClientID
	case config.ClientRegistrationDCR:
		callbackURL := fmt.Sprintf("%s/%s/auth/callback", gatewayBaseURL, srv.Name)
		warnUntrustedCallback(ctx, srv.Name, callbackURL)
		regResp, err := oauthex.RegisterClient(ctx, authMeta.RegistrationEndpoint,
			&oauthex.ClientRegistrationMetadata{
				RedirectURIs: []string{callbackURL},
				ClientName:   "manifold",
				GrantTypes:   []string{"authorization_code", "refresh_token"},
			}, h.httpClient)
		if err != nil {
			return nil, fmt.Errorf("dynamic client registration: %w", sanitizeDCRError(err))
		}
		clientID = regResp.ClientID
		clientSecret = regResp.ClientSecret
	}

	oauth2cfg := &config.OAuth2{
		ClientID:     clientID,
		ClientSecret: clientSecret,
		AuthURL:      authMeta.AuthorizationEndpoint,
		TokenURL:     authMeta.TokenEndpoint,
		Scopes: upstreamScopes(
			challengeScopes(ctx, srv.Name, wwwAuthenticate),
			resourceMeta.ScopesSupported, authMeta.ScopesSupported,
		),
	}

	// キャッシュに保存。並行に検出した別のリクエストが先に記録していれば、その値を使う
	// （SetDiscoveredOAuth2 は先勝ち）。ここで登録した上流クライアントは使われずに残る。
	if s, ok := h.servers[srv.Name]; ok {
		if winner := s.SetDiscoveredOAuth2(oauth2cfg); winner != oauth2cfg {
			slog.InfoContext(ctx, "oauth2 already discovered by a concurrent request; using it",
				slog.String("server", srv.Name))
			return winner, nil
		}
	}

	slog.InfoContext(ctx, "oauth2 discovered for mcp backend",
		slog.String("server", srv.Name),
		slog.String("auth_url", oauth2cfg.AuthURL),
		slog.String("token_url", oauth2cfg.TokenURL),
		slog.String("client_id", oauth2cfg.ClientID),
		slog.String("client_registration", string(method)),
		slog.Bool("cimd", method == config.ClientRegistrationCIMD),
	)
	return oauth2cfg, nil
}

// warnUntrustedCallback は、上流に登録するコールバック URL が要求の Host から決まるときに
// 警告する。登録したクライアントはプロセスが終わるまで全員のログインに使うので、最初の要求が
// 偽の Host を付けていると、他の利用者がログインできなくなり、認可コードも偽のホストに届きうる。
// ループバックで使うローカルの構成では警告しない。
func warnUntrustedCallback(ctx context.Context, srvName, callbackURL string) {
	u, err := url.Parse(callbackURL)
	if middleware.HasPublicURL(ctx) || (err == nil && config.IsLoopbackHost(u.Hostname())) {
		return
	}
	slog.WarnContext(
		ctx,
		"registering an upstream oauth client with a callback URL taken from the request's Host header; set gateway.publicURL",
		slog.String("server", srvName),
		slog.String("callback_url", util.SanitizeLog(callbackURL)),
	)
}

// selectRegistrationMethod は meta の認可サーバーで manifold が使うクライアント登録方式を返す。
// clientRegistration 未設定なら、設定済みの cimdClientID を CIMD で使えれば CIMD、
// 次に registration_endpoint があれば DCR。cimd / dcr 指定時はその方式のみを判定し、
// フォールバックしない。使える方式が無ければ false。
func selectRegistrationMethod(
	srv *config.Server,
	meta *oauthex.AuthServerMeta,
) (config.ClientRegistration, bool) {
	canCIMD := srv.CIMDClientID != "" && meta.ClientIDMetadataDocumentSupported
	canDCR := meta.RegistrationEndpoint != ""
	switch srv.ClientRegistration {
	case config.ClientRegistrationCIMD:
		return config.ClientRegistrationCIMD, canCIMD
	case config.ClientRegistrationDCR:
		return config.ClientRegistrationDCR, canDCR
	}
	if canCIMD {
		return config.ClientRegistrationCIMD, true
	}
	return config.ClientRegistrationDCR, canDCR
}

// describeRegistrationUnsupported はエラーメッセージ用に、srv の登録方式が使えない理由を説明する。
func describeRegistrationUnsupported(srv *config.Server) string {
	switch srv.ClientRegistration {
	case config.ClientRegistrationCIMD:
		return "does not support cimd (client_id_metadata_document_supported) " +
			"and clientRegistration is cimd"
	case config.ClientRegistrationDCR:
		return "has no registration_endpoint and clientRegistration is dcr"
	}
	return "supports neither cimd nor dynamic client registration"
}

func generateRandomString(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.URLEncoding.EncodeToString(b)[:n]
}

func generateS256Challenge(codeVerifier string) string {
	hash := sha256.Sum256([]byte(codeVerifier))
	return base64.RawURLEncoding.EncodeToString(hash[:])
}

// sendProbeRequest は MCP バックエンドへ initialize を送り、401 の WWW-Authenticate を返す。
// c が nil の場合は http.DefaultClient を使う（本番では NewAuthHandler が
// SSRF 対策済みの SafeHTTPClient を必ず設定する）。
//
// headers はサーバーに設定された静的ヘッダー（mcpServers.<name>.headers）。通常の
// リクエストと同じ条件で確かめるために付ける。付けずに送ると、静的ヘッダーで認証できる
// バックエンドまで 401 を返し、OAuth が必要だと誤検出する。
//
// headers には固定の資格情報（X-API-Key など）が入り得る。probe は未認証の要求
// （/register、/auth/login）からも走るので、バックエンドが別ホストへリダイレクトしても
// そのホストへは送らない。
func sendProbeRequest(
	ctx context.Context,
	url string,
	c *http.Client,
	headers map[string]string,
) (_ []string, rErr error) {
	ctx = trace.StartSpan(ctx, "httphandler/AuthHandler/sendProbeRequest")
	defer func() { trace.EndSpan(ctx, rErr) }()

	probeReq, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		url,
		strings.NewReader(initializeJSON),
	)
	if err != nil {
		return nil, fmt.Errorf("probe request build failed: %w", err)
	}
	guardedHeaders := make([]string, 0, len(headers))
	for name, value := range headers {
		// 下で probe の固定値に置き換える 2 つは、リダイレクト先にも必要なので外さない。
		if !strings.EqualFold(name, "Content-Type") && !strings.EqualFold(name, "Accept") {
			guardedHeaders = append(guardedHeaders, name)
		}
		// 未設定の環境変数で "Bearer" だけになった Authorization は付けない。401 ではなく
		// 400（RFC 6750 の invalid_request）を返すバックエンドで、検出できなくなる。
		if strings.EqualFold(name, "Authorization") && !config.HasAuthorizationCredentials(value) {
			continue
		}
		probeReq.Header.Set(name, value)
	}
	probeReq.Header.Set("Content-Type", "application/json")
	probeReq.Header.Set("Accept", "application/json, text/event-stream")

	if c == nil {
		c = http.DefaultClient //nolint:forbidigo // テスト用。本番では NewAuthHandler が必ず設定する
	}
	guarded := *c
	guarded.Transport = client.NewCredentialGuardRoundTripper(
		c.Transport, []string{url}, guardedHeaders...,
	)
	probeResp, err := guarded.Do(probeReq)
	if err != nil {
		return nil, fmt.Errorf("probe request failed: %w", err)
	}
	defer probeResp.Body.Close()
	closeProbeSession(ctx, &guarded, probeReq, probeResp)

	if probeResp.StatusCode != http.StatusUnauthorized {
		return nil, fmt.Errorf(
			"backend did not return 401 (got %d); cannot discover OAuth2",
			probeResp.StatusCode,
		)
	}
	return probeResp.Header["Www-Authenticate"], nil
}

// probeSessionCloseTimeout は、probe で作られたセッションを閉じる要求の上限。
const probeSessionCloseTimeout = 5 * time.Second

// closeProbeSession は、probe の initialize が成功してバックエンドが MCP セッションを作った
// 場合に、それを閉じる。静的ヘッダーで認証できるバックエンドでは毎回成功し、probe は未認証の
// 要求からも走るので、閉じないと運用者の資格情報で作ったセッションが溜まる。
// DELETE に対応しないバックエンドもあるので、失敗は無視する。
//
// 呼び出し元が切断しても閉じるように、ctx の取り消しは引き継がない。リダイレクトには従わない
// （セッション ID を、発行元以外へ送らない）。
func closeProbeSession(
	ctx context.Context,
	c *http.Client,
	probeReq *http.Request,
	probeResp *http.Response,
) {
	const sessionHeader = "Mcp-Session-Id"
	sessionID := probeResp.Header.Get(sessionHeader)
	if sessionID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), probeSessionCloseTimeout)
	defer cancel()
	// リダイレクトされた場合、セッションはリダイレクト先にある。
	req, err := http.NewRequestWithContext(
		ctx, http.MethodDelete, probeResp.Request.URL.String(), nil,
	)
	if err != nil {
		return
	}
	req.Header = probeReq.Header.Clone()
	req.Header.Set(sessionHeader, sessionID)
	noRedirect := *c
	noRedirect.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	resp, err := noRedirect.Do(req)
	if err != nil {
		return
	}
	_ = resp.Body.Close()
}

// discoverResourceMetadata は、バックエンドの Protected Resource Metadata を取得する。
//
// WWW-Authenticate の resource_metadata から取得する場合、RFC 9728 §3.3 に従い
// メタデータの resource はリクエスト先 URL (resourceURL) と一致しなければならない。
// resource_metadata がない場合は RFC 9728 §3.1 に従い、パスを挿入した well-known URL、
// ホスト直下の well-known URL の順に試す。この場合の resource の期待値は
// well-known URL からの逆変換で求める。
func (h *AuthHandler) discoverResourceMetadata(
	ctx context.Context,
	resourceURL string,
	wwwAuthenticate []string,
) (*oauthex.ProtectedResourceMetadata, error) {
	resourceMetaURL, err := getResourceMetadata(wwwAuthenticate)
	if err == nil {
		return getProtectedResourceMetadata(ctx, resourceMetaURL, resourceURL, h.httpClient)
	}
	u, parseErr := url.Parse(resourceURL)
	if parseErr != nil {
		return nil, err
	}
	const wellKnown = "/.well-known/oauth-protected-resource"
	base := fmt.Sprintf("%s://%s%s", u.Scheme, u.Host, wellKnown)
	candidates := []string{base}
	if p := strings.TrimSuffix(u.Path, "/"); p != "" {
		candidates = []string{base + p, base}
	}
	var lastErr error
	for _, metaURL := range candidates {
		meta, gErr := getProtectedResourceMetadata(
			ctx,
			metaURL,
			resourceURLFromMetaURL(metaURL),
			h.httpClient,
		)
		if gErr == nil {
			return meta, nil
		}
		lastErr = gErr
	}
	return nil, lastErr
}

func getResourceMetadata(wwwAuthenticate []string) (string, error) {
	challenges, err := oauthex.ParseWWWAuthenticate(wwwAuthenticate)
	if err != nil || len(challenges) == 0 {
		return "", fmt.Errorf("could not parse WWW-Authenticate header from backend")
	}
	var resourceMetaURL string
	for _, c := range challenges {
		if u, ok := c.Params["resource_metadata"]; ok {
			resourceMetaURL = u
			break
		}
	}
	if resourceMetaURL == "" {
		return "", fmt.Errorf("no resource_metadata found in WWW-Authenticate")
	}
	return resourceMetaURL, nil
}

// resourceURLFromMetaURL は RFC 9728 の逆変換で Protected Resource Metadata URL から
// リソース URL を導出する。
// 例: https://host/.well-known/oauth-protected-resource/mcp → https://host/mcp
func resourceURLFromMetaURL(metaURL string) string {
	const wellKnownPrefix = "/.well-known/oauth-protected-resource"
	u, err := url.Parse(metaURL)
	if err != nil {
		return metaURL
	}
	u.Path = strings.TrimPrefix(u.Path, wellKnownPrefix)
	u.RawPath = ""
	return u.String()
}

// upstreamScopes は、自動検出したバックエンドのログインで要求するスコープを決める。
//
// バックエンドが必要とするスコープ（challenged は 401 の WWW-Authenticate の scope。それと、Protected Resource Metadata の
// scopes_supported）を使い、どちらも無いときだけ、認可サーバーの scopes_supported を使う。認可サーバーの
// 一覧は、ほかの API や管理用のスコープも含むので、最初からそれを要求すると、必要以上に強いトークンを
// 預かることになる。
//
// WWW-Authenticate の scope だけに絞らないのは、それが probe（initialize）に必要な分だけのことがあり、
// 後から足りない分を要求し直す仕組みがこのゲートウェイに無いため。
//
// 認可サーバーが offline_access に対応していれば足す。これが無いとリフレッシュトークンを発行しない
// 認可サーバーがあり、バックエンドの側の一覧には載らない（スコープはバックエンドのものではないため）。
func upstreamScopes(challenged, resourceScopes, authServerScopes []string) []string {
	const offlineAccess = "offline_access"
	var scopes []string
	add := func(candidates []string) {
		for _, scope := range candidates {
			if scope != "" && !slices.Contains(scopes, scope) {
				scopes = append(scopes, scope)
			}
		}
	}
	add(challenged)
	add(resourceScopes)
	if len(scopes) == 0 {
		return authServerScopes
	}
	if slices.Contains(authServerScopes, offlineAccess) {
		add([]string{offlineAccess})
	}
	return scopes
}

// challengeScopes は、WWW-Authenticate の Bearer の scope を返す。
func challengeScopes(ctx context.Context, server string, wwwAuthenticate []string) []string {
	challenges, err := oauthex.ParseWWWAuthenticate(wwwAuthenticate)
	if err != nil {
		// 認可サーバーの全スコープに戻ることがあるので、黙って進めない。err はヘッダーの値を含みうる。
		slog.WarnContext(ctx, "could not parse the WWW-Authenticate header of the backend; "+
			"ignoring its scope (set oauth2.scopes to choose the scopes to request)",
			slog.String("server", server))
		return nil
	}
	var scopes []string
	for _, c := range challenges {
		if c.Scheme == "bearer" {
			scopes = append(scopes, strings.Fields(c.Params["scope"])...)
		}
	}
	return scopes
}

func getProtectedResourceMetadata(
	ctx context.Context,
	resourceMetaURL, url string,
	c *http.Client,
) (_ *oauthex.ProtectedResourceMetadata, rErr error) {
	ctx = trace.StartSpan(ctx, "httphandler/AuthHandler/getProtectedResourceMetadata")
	defer func() { trace.EndSpan(ctx, rErr) }()

	prm, err := oauthex.GetProtectedResourceMetadata(ctx, resourceMetaURL, url, c)
	if err != nil {
		return nil, fmt.Errorf("get protected resource metadata: %w", err)
	}
	if len(prm.AuthorizationServers) == 0 {
		return nil, fmt.Errorf("no authorization_servers in protected resource metadata")
	}
	return prm, nil
}

func getAuthMetadata(
	ctx context.Context,
	authorizationServer string,
	c *http.Client,
) (_ *oauthex.AuthServerMeta, rErr error) {
	ctx = trace.StartSpan(ctx, "httphandler/AuthHandler/getAuthMetadata")
	defer func() { trace.EndSpan(ctx, rErr) }()

	authMeta, err := mcpauth.GetAuthServerMetadata(ctx, authorizationServer, c)
	if err != nil {
		return nil, fmt.Errorf("get auth server metadata: %w", err)
	}
	if authMeta == nil {
		return nil, fmt.Errorf("no auth server metadata found at %s", authorizationServer)
	}
	return authMeta, nil
}

// handleRefreshTokenGrant は grant_type=refresh_token のリクエストを処理する。
// 上流 OAuth2 サーバーに対してトークンリフレッシュを委譲し、新しいアクセストークンを返す。
func (h *AuthHandler) handleRefreshTokenGrant(
	w http.ResponseWriter,
	r *http.Request,
	clientID string,
	srv *config.Server,
) {
	ctx := r.Context()
	ctx = trace.StartSpan(ctx, "httphandler/AuthHandler/handleRefreshTokenGrant")
	var err error
	defer func() { trace.EndSpan(ctx, err) }()

	refreshToken := r.FormValue("refresh_token")
	if refreshToken == "" {
		writeTokenError(w, http.StatusBadRequest, oauthErrInvalidRequest, "missing refresh_token")
		return
	}

	encryptedRTSession, err := h.getSecretKeyed(r.Context(), refreshSessionKeyPrefix, refreshToken)
	if err != nil {
		err = sanitizeStoreErr("refresh session not found", err)
		slog.WarnContext(
			ctx,
			"failed to look up refresh session",
			slog.String("refresh_token_fp", util.Fingerprint(refreshToken)),
			slog.Any("error", err),
		)
		writeGrantLookupError(w, err, "")
		return
	}
	rtSessionJSON, err := h.decryptToken(encryptedRTSession)
	if err != nil {
		slog.WarnContext(ctx, "failed to decrypt refresh session", slog.Any("error", err))
		writeTokenError(w, http.StatusBadRequest, oauthErrInvalidGrant, "")
		return
	}
	var rtSession RefreshTokenSession
	if err = json.Unmarshal(rtSessionJSON, &rtSession); err != nil {
		slog.ErrorContext(ctx, "failed to unmarshal refresh session", slog.Any("error", err))
		writeTokenError(w, http.StatusInternalServerError, oauthErrServerError, "")
		return
	}

	// forwardCallerToken へ切り替えたサーバーのトークンは、上流へリフレッシュせず拒否する
	if h.ownAuthServerDisabled(rtSession.MCPServerName) {
		slog.WarnContext(
			ctx,
			"refresh rejected: server no longer uses its own authorization server",
			slog.String("mcp_server", util.SanitizeLog(rtSession.MCPServerName)),
		)
		h.delSecretKeyed(r.Context(), refreshSessionKeyPrefix, refreshToken)
		writeTokenError(w, http.StatusBadRequest, oauthErrInvalidGrant, "")
		return
	}

	if !h.refreshIsForServer(rtSession, srv) {
		slog.WarnContext(ctx, "refresh rejected: issued for another server",
			slog.String("mcp_server", util.SanitizeLog(srv.Name)),
			slog.String("issued_for", util.SanitizeLog(rtSession.MCPServerName)))
		writeTokenError(w, http.StatusBadRequest, oauthErrInvalidGrant, "")
		return
	}

	if rtSession.ClientID != "" && clientID != rtSession.ClientID {
		slog.WarnContext(ctx, "client_id mismatch in refresh request",
			slog.String("expected", rtSession.ClientID),
			slog.String("got", util.SanitizeLog(clientID)))
		writeTokenError(w, http.StatusUnauthorized, oauthErrInvalidClient, "")
		return
	}

	oauthCfg := &oauth2.Config{
		ClientID:     rtSession.OAuth2ClientID,
		ClientSecret: rtSession.OAuth2ClientSecret,
		Scopes:       rtSession.OAuth2Scopes,
		Endpoint: oauth2.Endpoint{
			TokenURL:  rtSession.OAuth2TokenURL,
			AuthStyle: upstreamAuthStyle(rtSession.OAuth2ClientSecret),
		},
	}
	ctx = h.withTokenHTTPClient(ctx)
	ts := oauthCfg.TokenSource(ctx, &oauth2.Token{RefreshToken: refreshToken})
	newToken, err := ts.Token()
	if err != nil {
		slog.ErrorContext(ctx, "upstream refresh failed", slog.Any("error", err))
		writeRefreshError(w, err)
		return
	}

	h.delSecretKeyed(r.Context(), refreshSessionKeyPrefix, refreshToken)
	if newToken.RefreshToken != "" {
		rtSessionJSON2, _ := json.Marshal(rtSession)
		encryptedNew, err := h.encryptToken(rtSessionJSON2)
		if err != nil {
			slog.ErrorContext(ctx, "failed to encrypt new refresh session", slog.Any("error", err))
		} else if err = h.store.Set(r.Context(), secretStoreKey(refreshSessionKeyPrefix, newToken.RefreshToken), encryptedNew, 30*24*time.Hour); err != nil {
			slog.ErrorContext(ctx, "failed to store new refresh session", slog.Any("error", err))
		}
	}

	writeTokenResponse(w, newToken)
}

// decodeAuthSession はストアの値を AuthSession に戻す。1.32.x 以前は平文の JSON で保存して
// いたので、"{" で始まる値（base64 には現れない）はそのまま読む。アップグレード前と
// ローリングアップデート中に旧レプリカで始まったログインを、最後まで進められるようにするため。
func (h *AuthHandler) decodeAuthSession(stored string) (AuthSession, error) {
	var session AuthSession
	sessionJSON := []byte(stored)
	if !strings.HasPrefix(stored, "{") {
		var err error
		if sessionJSON, err = h.decryptToken(stored); err != nil {
			return AuthSession{}, fmt.Errorf("decrypt auth session: %w", err)
		}
	}
	if err := json.Unmarshal(sessionJSON, &session); err != nil {
		return AuthSession{}, fmt.Errorf("unmarshal auth session: %w", err)
	}
	return session, nil
}

// authCodeRedirectURL は、認可コードと state を付けたクライアントのリダイレクト先を返す。
// redirectURI のクエリは変えずに残す（RFC 6749 3.1.2）。state はクライアントが送った値なので、
// 別のパラメータを足せないようにエスケープする。
func authCodeRedirectURL(redirectURI, code, state string) (string, error) {
	return addRedirectParams(redirectURI, url.Values{"code": {code}, "state": {state}})
}

// encryptToken は平文バイト列を AES-256-GCM で暗号化し、base64 エンコードした文字列を返す。
func (h *AuthHandler) encryptToken(plaintext []byte) (string, error) {
	block, err := aes.NewCipher(h.tokenEncKey)
	if err != nil {
		return "", fmt.Errorf("create cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("create GCM: %w", err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("generate nonce: %w", err)
	}
	// nonce をプレフィックスとして暗号文に結合
	ciphertext := gcm.Seal(nonce, nonce, plaintext, nil)
	return base64.StdEncoding.EncodeToString(ciphertext), nil
}

// decryptToken は encryptToken で暗号化された base64 文字列を復号する。
func (h *AuthHandler) decryptToken(encoded string) ([]byte, error) {
	ciphertext, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf("base64 decode: %w", err)
	}
	block, err := aes.NewCipher(h.tokenEncKey)
	if err != nil {
		return nil, fmt.Errorf("create cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("create GCM: %w", err)
	}
	nonceSize := gcm.NonceSize()
	if len(ciphertext) < nonceSize {
		return nil, fmt.Errorf("ciphertext too short")
	}
	nonce, ciphertext := ciphertext[:nonceSize], ciphertext[nonceSize:]
	return gcm.Open(nil, nonce, ciphertext, nil)
}

// 秘匿値（state・認可コード・上流のリフレッシュトークン）から作るストアキーの接頭辞。
const (
	authSessionKeyPrefix    = "auth_session:"
	authCodeKeyPrefix       = "auth_code:"
	authCodeUsedKeyPrefix   = "auth_code_used:"
	refreshSessionKeyPrefix = "refresh_session:"
)

// authCodeTTL は、クライアントに発行する認可コードの有効期間。
const authCodeTTL = 5 * time.Minute

// secretStoreKey は秘匿値 secret をそのまま含まないストアキーを返す。実体は
// store.SecretKey（edge token など、ほかの層の秘匿値と共通）。
func secretStoreKey(prefix, secret string) string {
	return store.SecretKey(prefix, secret)
}

// getSecretKeyed は secretStoreKey のキーで値を引く。見つからなければ、秘匿値をそのまま
// キーにしていた旧形式（1.25.0 以前）でも引く。アップグレード前に発行したリフレッシュ
// トークン（30 日有効）や、ローリングアップデート中に旧レプリカが保存したセッションを
// 失効させないための互換経路。
func (h *AuthHandler) getSecretKeyed(ctx context.Context, prefix, secret string) (string, error) {
	v, err := h.store.Get(ctx, secretStoreKey(prefix, secret))
	if err == nil || !errors.Is(err, store.ErrNotFound) {
		return v, err
	}
	return h.store.Get(ctx, prefix+secret)
}

// delSecretKeyed は getSecretKeyed が引き得る両方の形式のキーを消す。
func (h *AuthHandler) delSecretKeyed(ctx context.Context, prefix, secret string) {
	_ = h.store.Del(ctx, secretStoreKey(prefix, secret))
	_ = h.store.Del(ctx, prefix+secret)
}

// sanitizeDCRError は oauthex.RegisterClient のエラーから上流の応答本文を取り除く。
// go-sdk は 2xx 応答を decode できなかったときや想定外のステータスのとき、応答本文を
// そのままエラー文に埋め込む。2xx の本文には発行された client_secret が含まれ得るため、
// そのままログに出すと秘匿値が漏れる。RFC 7591 のエラー応答（error / error_description）と
// 通信エラーはそのまま返す。
func sanitizeDCRError(err error) error {
	if regErr, ok := errors.AsType[*oauthex.ClientRegistrationError](err); ok {
		return regErr
	}
	if urlErr, ok := errors.AsType[*url.Error](err); ok {
		return fmt.Errorf("registration request failed: %w", urlErr)
	}
	// 応答の decode 失敗・必須フィールド欠落・想定外のステータスなど。本文を含み得るので
	// 文言は使わない。
	return errors.New("registration failed (upstream response body omitted)")
}

// sanitizeStoreErr は秘匿値（認可コード・state・リフレッシュトークン）をキーに含む
// ストア参照のエラーから、キーが埋め込まれたメッセージを取り除く。
// ストア実装は未検出時に "key not found: <key>: ..." を返すため、そのままログや
// スパン（trace.EndSpan）に記録すると秘匿値が漏れる。
// errors.Is(err, store.ErrNotFound) の判定は維持する。
func sanitizeStoreErr(msg string, err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("%s: %w", msg, store.ErrNotFound)
	}
	return fmt.Errorf("%s: %w", msg, err)
}

// validateRedirectURI は redirect_uri が許可されたスキームを使用しているか検証する。
// https:// と http://localhost (127.0.0.1, ::1) のみ許可。
func validateRedirectURI(rawURI string) error {
	u, err := url.Parse(rawURI)
	if err != nil {
		return fmt.Errorf("invalid redirect_uri: %w", err)
	}
	if u.Fragment != "" {
		return fmt.Errorf("redirect_uri must not contain a fragment")
	}
	if u.Scheme == "https" {
		return nil
	}
	if u.Scheme == "http" {
		if isLoopbackRedirectHost(u.Hostname()) {
			return nil
		}
	}
	return fmt.Errorf("redirect_uri must use https or http://localhost")
}
