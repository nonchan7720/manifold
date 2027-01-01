package config

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	validation "github.com/go-ozzo/ozzo-validation/v4"
	"github.com/go-ozzo/ozzo-validation/v4/is"
	"github.com/goccy/go-yaml"
	"github.com/nonchan7720/manifold/pkg/internal/oasbreaking"
	"golang.org/x/net/http/httpguts"
)

type MCPTransport string

const (
	MCPTransportHTTP    MCPTransport = "http"
	MCPTransportStdio   MCPTransport = "stdio"
	MCPTransportReverse MCPTransport = "reverse"
	// MCPTransportA2A は agents ディレクティブから生成した Server
	// （Agent.Server 参照）に設定される。mcpServers 配下では受け付けない。
	MCPTransportA2A MCPTransport = "a2a"
)

// ReverseProvider は reverse トランスポートのツールを誰が提供するか。
type ReverseProvider string

const (
	// ReverseProviderWebMCP はブラウザのタブが公開する WebMCP ツール（既定）。
	ReverseProviderWebMCP ReverseProvider = "webmcp"
	// ReverseProviderDevice はデバイス上のアプリが公開するツール。
	ReverseProviderDevice ReverseProvider = "device"
)

// ClientRegistration は上流 MCP バックエンドの OAuth 自動検出で、manifold が
// クライアント登録に使う方式。
type ClientRegistration string

const (
	// ClientRegistrationDCR は Dynamic Client Registration のみを使う。
	ClientRegistrationDCR ClientRegistration = "dcr"
	// ClientRegistrationCIMD は Client ID Metadata Document のみを使う。
	ClientRegistrationCIMD ClientRegistration = "cimd"
)

// DefaultCallTimeout is used when Server.CallTimeout is unset (<= 0). It
// bounds one request to an MCP backend (http / stdio / reverse) and one
// message/send to an A2A agent.
const DefaultCallTimeout = 60 * time.Second

// DefaultOpenAPICallTimeout は OpenAPI / Swagger モードのサーバーで、
// Server.CallTimeout が未設定（0 以下）のときに使う。tools/call 1 回が上流 API へ送る
// HTTP リクエストの上限。1.29.x 以前の固定値（10 秒）を既定として維持する。
// 変えたい場合は callTimeout を設定する（${VAR:-10s} で環境変数から与えられる）。
const DefaultOpenAPICallTimeout = 10 * time.Second

type Servers map[string]*Server

type Server struct {
	Name        string
	Description string `mapstructure:"description"`
	BaseURL     string `mapstructure:"baseURL"`
	// BaseURLSet records that the baseURL key was present in the config, even
	// if it expanded to empty (e.g. ${API_BASE_URL} with the variable unset).
	// An explicit but empty baseURL is an error rather than a request to
	// derive it from the spec. Set by Load; zero for programmatic configs.
	BaseURLSet   bool              `mapstructure:"-"`
	Spec         string            `mapstructure:"spec"` // ファイル or http(s) or configmap://<namespace>/<name>/<key>（OpenAPI モード）
	ExtraHeaders map[string]string `mapstructure:"headers"`

	// Service はこのサーバーが属するサービス。未設定ならサーバー名が
	// サービスコードになる（ServiceCode 参照）。
	Service *Service `mapstructure:"service"`

	// nil は gateway.specRefresh.interval を使う、0 はこのサーバーのみリフレッシュ無効。
	SpecRefreshInterval *time.Duration `mapstructure:"specRefreshInterval"`
	// nil は gateway.specRefresh.rejectOn を使う、"" / NONE はこのサーバーのみ拒否しない。
	SpecRefreshRejectOn *string `mapstructure:"specRefreshRejectOn"`

	// Tools は静的ツールカタログ（生成物）と、公開するツールの絞り込み・
	// 名前変更の設定。
	Tools *ToolsConfig `mapstructure:"tools"`

	AuthValue     *AuthValue     `mapstructure:"authValue"`
	OAuth2        *OAuth2        `mapstructure:"oauth2"`
	TokenExchange *TokenExchange `mapstructure:"tokenExchange"`
	// GoogleServiceAccount は Google サービスアカウントのアクセストークンを
	// バックエンドへ付ける（OpenAPI モードと http トランスポートのみ）。
	GoogleServiceAccount *GoogleServiceAccount `mapstructure:"googleServiceAccount"`

	// ForwardCallerToken は呼び出し元の Authorization: Bearer を、そのままバックエンドへ
	// 転送する（http トランスポートのみ）。OAuth を広告しない単純な Bearer 認証の
	// 上流向け。authValue / oauth2 / tokenExchange / googleServiceAccount とは排他。
	ForwardCallerToken bool `mapstructure:"forwardCallerToken"`

	// Auth はこのサーバーの /mcp/{name} に対する下流（MCP クライアント → Manifold）
	// 側の認証設定。バックエンドへの認証（authValue など）とは独立している。
	Auth *ServerAuth `mapstructure:"auth"`

	// CIMDClientID は上流 MCP サーバーに対して manifold が名乗る OAuth Client ID
	// Metadata Document の URL（https://）。運用者が公開 HTTPS URL に置いた
	// ドキュメントを指す。上流の認可サーバーが CIMD に対応していれば DCR より
	// 優先して client_id に使う。oauth2 とは別に置くのは、oauth2 を書くと
	// OAuth2 の自動検出が止まるため。MCP バックエンド（http）でのみ有効。
	CIMDClientID string `mapstructure:"cimdClientID"`

	// ClientRegistration は上流の自動検出で使うクライアント登録方式（dcr / cimd）。
	// 未設定なら CIMD が使えれば CIMD、使えなければ DCR の順に試す。設定すると
	// その方式のみを使い、フォールバックしない。cimd には cimdClientID が必須、
	// dcr は cimdClientID と併用できない。oauth2 とは別に置くのは、oauth2 を書くと
	// OAuth2 の自動検出が止まるため。MCP バックエンド（http）でのみ有効。
	ClientRegistration ClientRegistration `mapstructure:"clientRegistration"`

	// MCP バックエンドモード用（Spec が空のとき有効）
	Transport MCPTransport      `mapstructure:"transport"`
	URL       string            `mapstructure:"url"`     // streamable_http 用
	Command   string            `mapstructure:"command"` // stdio 用
	Args      []string          `mapstructure:"args"`
	Env       map[string]string `mapstructure:"env"`

	// reverse トランスポート用（WebMCP reverse connection gateway）
	Origin   string `mapstructure:"origin"`   // ブリッジ対象タブの許可 origin（provider: device では使わない）
	Identity string `mapstructure:"identity"` // identities プロファイル名の参照
	// Provider はツールの提供者。未設定は webmcp。
	Provider ReverseProvider `mapstructure:"provider"`
	// Packs は provider: device で公開を許可するパック。ツール名 {pack}_{tool} の pack で
	// 照合する。未設定（nil）ならすべて許可する。
	Packs []string `mapstructure:"packs"`

	// CallTimeout はバックエンドへの 1 回のリクエストのタイムアウト（http / stdio /
	// reverse、A2A は message/send、OpenAPI モードでは tools/call 1 回が上流へ送る
	// HTTP リクエスト。spec の取得には効かない）。未設定/0以下は、OpenAPI モードでは
	// DefaultOpenAPICallTimeout、それ以外は DefaultCallTimeout。
	CallTimeout time.Duration `mapstructure:"callTimeout"`

	// a2a トランスポート用（agents ディレクティブから Agent.Server で生成される）。
	// mcpServers 配下では設定できない。
	AgentCardPath string   `mapstructure:"agentCardPath"` // URL からの Agent Card のパス
	Skills        []string `mapstructure:"skills"`        // 公開するスキル ID（空なら全スキル）

	// Apps は MCP Apps（io.modelcontextprotocol/ui 拡張）の UI をこのエンドポイントの
	// ホストへ常に通すかどうか。ゲートウェイは HTTP を Stateless で配信するため、
	// 2026-07-28 より前のプロトコルのホストが initialize で申告した UI 対応は
	// 以降のリクエストでは分からない。true にすると、リクエストに申告が無い
	// ホストも UI 対応とみなす（申告があればそれに従う）。MCP バックエンド
	// （http / stdio）でのみ有効。
	Apps bool `mapstructure:"apps"`

	// Prompts は OpenAPI モードのサーバーが公開する prompts の取得元。
	Prompts *PromptsConfig `mapstructure:"prompts"`

	// Agents はこのサービスにぶら下げる A2A エージェント。各エージェントの
	// スキルは <agent>__<skill> というツール名で、サービス自身のツールと並んで
	// このサービスの tools/list に現れる。reverse トランスポートでは使えない。
	Agents Agents `mapstructure:"agents"`
}

// CallTimeoutOrDefault returns CallTimeout, falling back to
// DefaultOpenAPICallTimeout for OpenAPI mode servers and DefaultCallTimeout
// otherwise when unset.
func (s Server) CallTimeoutOrDefault() time.Duration {
	if s.CallTimeout <= 0 {
		if s.IsOpenAPI() {
			return DefaultOpenAPICallTimeout
		}
		return DefaultCallTimeout
	}
	return s.CallTimeout
}

// GeneratedToolsFile returns tools.file, or "" when unset.
func (s Server) GeneratedToolsFile() string {
	if s.Tools == nil {
		return ""
	}
	return s.Tools.File
}

// IsOpenAPI reports whether this server is in OpenAPI mode (spec and/or
// tools.file configured).
func (s Server) IsOpenAPI() bool {
	return s.Spec != "" || s.GeneratedToolsFile() != ""
}

// EffectiveSpecRefreshInterval returns the refresh interval for this server,
// falling back to the gateway-wide default; servers without a live spec
// always return 0.
func (s Server) EffectiveSpecRefreshInterval(global time.Duration) time.Duration {
	if s.Spec == "" {
		return 0
	}
	if s.GeneratedToolsFile() != "" {
		return 0
	}
	if s.SpecRefreshInterval != nil {
		return *s.SpecRefreshInterval
	}
	return global
}

// EffectiveSpecRefreshRejectOn returns the level at or above which a
// refreshed spec is rejected for this server, falling back to the
// gateway-wide default. Both are validated at load time, so an unparsable
// value (never reached in practice) reads as oasbreaking.LevelNone.
func (s Server) EffectiveSpecRefreshRejectOn(global string) oasbreaking.Level {
	v := global
	if s.SpecRefreshRejectOn != nil {
		v = *s.SpecRefreshRejectOn
	}
	level, _ := oasbreaking.ParseLevel(v)
	return level
}

// errSpecBaseURLUnresolved is reported when baseURL is omitted and the local
// spec has no absolute server URL to derive it from. The gateway would
// otherwise refuse to start with the same guidance (see mcpsrv).
var errSpecBaseURLUnresolved = errors.New(
	"baseURL is not set and could not be derived from the spec " +
		"(it has no absolute servers/host entry and was not fetched over http(s)); " +
		"set mcpServers.<name>.baseURL",
)

// validateLocalSpecBaseURL checks that a local spec file names an absolute
// http(s) base URL (the url of OpenAPI 3's first server, or Swagger 2 host), which is
// what the gateway derives baseURL from when it is omitted. Remote specs
// (http(s), configmap://) are not fetched during validation and an
// unreadable or unparsable file is left to surface at startup, so both pass.
func validateLocalSpecBaseURL(spec string) error {
	if spec == "" || strings.HasPrefix(spec, "http://") || strings.HasPrefix(spec, "https://") ||
		strings.HasPrefix(spec, "configmap://") {
		return nil
	}
	raw, err := os.ReadFile(filepath.Clean(spec))
	if err != nil {
		return nil //nolint:nilerr // reported when the gateway loads the spec
	}
	type server struct {
		URL string `yaml:"url"`
	}
	var doc struct {
		Swagger string    `yaml:"swagger"`
		Host    string    `yaml:"host"`
		Servers []*server `yaml:"servers"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil //nolint:nilerr // reported when the gateway loads the spec
	}
	// Null entries are skipped, as oastomcptool.GetBaseUrlFromOpenAPI3 does.
	i := slices.IndexFunc(doc.Servers, func(s *server) bool { return s != nil })
	if i < 0 {
		// host is Swagger 2's base URL; an OpenAPI 3 spec's is servers only
		// (oastomcptool.GetBaseUrlFromOpenAPI3 ignores host).
		if doc.Swagger != "" && doc.Host != "" {
			return nil
		}
		return errSpecBaseURLUnresolved
	}
	serverURL := doc.Servers[i].URL
	if u, err := url.Parse(serverURL); err == nil &&
		(u.Scheme == "http" || u.Scheme == "https") && u.Host != "" {
		return nil
	}
	// URL には資格情報が書かれうるので、値は出さない。
	return fmt.Errorf("%w (servers[%d].url is not absolute)", errSpecBaseURLUnresolved, i)
}

// validateDerivableBaseURL checks that an omitted baseURL can be derived from
// a local spec. An explicit baseURL, or tools.file (which carries its own
// base URL), needs no derivation.
func (s Server) validateDerivableBaseURL() error {
	if s.BaseURL != "" || s.BaseURLSet || s.GeneratedToolsFile() != "" {
		return nil
	}
	return validateLocalSpecBaseURL(s.Spec)
}

func (s Server) ValidateWithContext(ctx context.Context) error {
	return validation.ValidateStructWithContext(
		ctx,
		&s,
		validation.Field(&s.Description, validation.Required),
		validation.Field(&s.Service),
		// spec があれば baseURL は spec の servers（無ければ spec の URL）から
		// 導出できるため、必須なのは spec 無しで tools.file だけを使う場合に限る。
		// ただしキーを明示した空値（未設定の環境変数の展開結果など）は、意図しない
		// ホストへ向かわないよう導出せずエラーにする。
		validation.Field(
			&s.BaseURL,
			validation.When(s.IsOpenAPI() && (s.Spec == "" || s.BaseURLSet), validation.Required),
			validation.By(func(any) error { return s.validateDerivableBaseURL() }),
		),
		validation.Field(
			&s.Transport,
			validation.When(
				!s.IsOpenAPI(),
				validation.In(MCPTransportHTTP, MCPTransportStdio, MCPTransportReverse).
					Error("must be a valid value (a2a agents are configured under agents or mcpServers.<name>.agents)"),
			),
			validation.By(s.validateReverseTransport),
		),
		validation.Field(
			&s.URL,
			validation.When(
				!s.IsOpenAPI() && s.Transport == MCPTransportHTTP, validation.Required,
			),
		),
		validation.Field(
			&s.Command,
			validation.When(
				!s.IsOpenAPI() && s.Transport == MCPTransportStdio, validation.Required,
			),
		),
		validation.Field(&s.Provider, validation.By(s.validateProvider)),
		validation.Field(&s.Packs, validation.By(s.validatePacks)),
		validation.Field(&s.Origin, validation.When(
			s.Transport == MCPTransportReverse && !s.IsDeviceBackend(),
			validation.Required,
			validation.By(func(value any) error {
				v, _ := value.(string)
				_, err := NormalizeOrigin(v)
				return err
			}),
		)),
		validation.Field(
			&s.Identity,
			validation.WithContext(func(ctx context.Context, value any) error {
				if s.Transport != MCPTransportReverse {
					return nil
				}
				edge, _ := ctx.Value(edgeContextKey{}).(EdgeConfig)
				if edge.WithDefaults().IsStaticPairing() {
					return nil
				}
				v, _ := value.(string)
				if v == "" {
					return fmt.Errorf(
						"identity is required for reverse transport unless edge.pairing.type is static",
					)
				}
				identities, _ := ctx.Value(identitiesContextKey{}).(map[string]*IdentityProfile)
				if _, ok := identities[v]; !ok {
					return fmt.Errorf("identity %q is not defined in identities", v)
				}
				return nil
			}),
		),
		// ランタイムの transport 選択（httpClientRoundTripper）は AuthValue > OAuth2 >
		// TokenExchange の優先順位で暗黙に1つだけを採用してしまうため、複数同時設定を
		// 設定ロード時点でエラーにする。いずれか1つ、または設定無しのみを許可する。
		validation.Field(&s.AuthValue, validation.By(func(any) error {
			return validateSingleAuth(
				s.AuthValue,
				s.OAuth2,
				s.TokenExchange,
				s.GoogleServiceAccount,
			)
		})),
		validation.Field(&s.ForwardCallerToken, validation.By(s.validateForwardCallerToken)),
		validation.Field(&s.OAuth2),
		validation.Field(&s.TokenExchange),
		validation.Field(&s.CIMDClientID, validation.By(s.validateCIMDClientID)),
		validation.Field(&s.ClientRegistration, validation.By(s.validateClientRegistration)),
		validation.Field(&s.GoogleServiceAccount, validation.By(s.validateGoogleServiceAccount)),
		validation.Field(&s.Auth),
		validation.Field(&s.SpecRefreshInterval, validation.By(func(value any) error {
			if s.SpecRefreshInterval != nil && *s.SpecRefreshInterval < 0 {
				return fmt.Errorf("must be zero or a positive duration")
			}
			return nil
		})),
		validation.Field(&s.SpecRefreshRejectOn, validation.By(validateRejectOn)),
		validation.Field(
			&s.Tools,
			validation.By(s.validateToolsFile),
			validation.By(s.validateOperationOverridesMode),
		),
		validation.Field(&s.AgentCardPath, validation.By(func(any) error {
			if s.AgentCardPath != "" {
				return fmt.Errorf("agentCardPath is only supported under agents")
			}
			return nil
		})),
		validation.Field(&s.Skills, validation.By(func(any) error {
			if len(s.Skills) > 0 {
				return fmt.Errorf("skills is only supported under agents")
			}
			return nil
		})),
		validation.Field(&s.Agents, validation.WithContext(s.validateAgents)),
		validation.Field(&s.Apps, validation.By(s.validateApps)),
		// MCP バックエンドはバックエンド自身の prompts を中継するので、prompts の
		// 取得元を設定できるのは OpenAPI モードのみ。
		validation.Field(&s.Prompts, validation.When(!s.IsOpenAPI(),
			validation.Nil.Error("is only supported in OpenAPI mode "+
				"(MCP backends relay the backend's own prompts)"),
		)),
	)
}

// validateCIMDClientID は mcpServers.<name>.cimdClientID を検証する。
// CIMD の client_id は https スキームのホスト付き URL でなければならない。
// 上流 OAuth の自動検出を使う HTTP の MCP バックエンドでのみ意味を持つ。
func (s Server) validateCIMDClientID(any) error {
	if s.CIMDClientID == "" {
		return nil
	}
	if !IsValidCIMDClientID(s.CIMDClientID) {
		return fmt.Errorf(
			"must be an https:// URL with a path (no userinfo, fragment, or dot segments)",
		)
	}
	if s.Transport != MCPTransportHTTP || s.IsOpenAPI() {
		return fmt.Errorf("is only supported for the http transport")
	}
	if s.OAuth2 != nil {
		return fmt.Errorf(
			"cannot be combined with oauth2 (oauth2 disables upstream auto-discovery)",
		)
	}
	return nil
}

// validateClientRegistration は mcpServers.<name>.clientRegistration を検証する。
func (s Server) validateClientRegistration(any) error {
	if s.ClientRegistration == "" {
		return nil
	}
	if err := validation.Validate(s.ClientRegistration, validation.In(
		ClientRegistrationDCR, ClientRegistrationCIMD,
	)); err != nil {
		return err
	}
	if s.Transport != MCPTransportHTTP || s.IsOpenAPI() {
		return fmt.Errorf("is only supported for the http transport")
	}
	if s.OAuth2 != nil {
		return fmt.Errorf(
			"cannot be combined with oauth2 (oauth2 disables upstream auto-discovery)",
		)
	}
	switch {
	case s.ClientRegistration == ClientRegistrationCIMD && s.CIMDClientID == "":
		return fmt.Errorf("cimd requires cimdClientID")
	case s.ClientRegistration == ClientRegistrationDCR && s.CIMDClientID != "":
		return fmt.Errorf("dcr cannot be combined with cimdClientID")
	}
	return nil
}

// validateReverseTransport は reverse トランスポートと併用できない設定を拒否する。
func (s Server) validateReverseTransport(any) error {
	if s.Transport != MCPTransportReverse {
		return nil
	}
	switch {
	case s.Spec != "":
		return fmt.Errorf("reverse transport does not support spec (OpenAPI mode)")
	case s.GeneratedToolsFile() != "":
		return fmt.Errorf(
			"reverse transport does not support tools.file (OpenAPI mode)",
		)
	case s.AuthValue != nil, s.OAuth2 != nil, s.TokenExchange != nil,
		s.GoogleServiceAccount != nil:
		return fmt.Errorf(
			"reverse transport does not support authValue/oauth2/tokenExchange/googleServiceAccount " +
				"(the page's own session authenticates its tools)",
		)
	case s.Command != "":
		return fmt.Errorf("reverse transport does not support command")
	case s.URL != "":
		return fmt.Errorf("reverse transport does not support url")
	case s.Auth != nil:
		return fmt.Errorf(
			"reverse transport does not support auth (use identity to authenticate the agent)",
		)
	default:
		return nil
	}
}

// validateProvider は mcpServers.<name>.provider を検証する。
func (s Server) validateProvider(any) error {
	if s.Provider == "" {
		return nil
	}
	if s.Transport != MCPTransportReverse {
		return fmt.Errorf("is only supported for the reverse transport")
	}
	if err := validation.Validate(s.Provider, validation.In(
		ReverseProviderWebMCP, ReverseProviderDevice,
	)); err != nil {
		return err
	}
	if s.IsDeviceBackend() && s.Origin != "" {
		return fmt.Errorf("device does not support origin (devices are identified by pairing)")
	}
	return nil
}

// UnmarshalJSON は、packs の null を空の一覧として読む。mcpServers を環境変数の JSON で渡したときに、
// 値の無い packs を未設定（すべて許可）と取り違えないようにするため。YAML の null は markEmptyPacks が
// 扱う。
func (s *Server) UnmarshalJSON(raw []byte) error {
	type plain Server
	if err := json.Unmarshal(raw, (*plain)(s)); err != nil {
		return err
	}
	var present struct{ Packs json.RawMessage }
	if err := json.Unmarshal(raw, &present); err != nil {
		return err
	}
	if present.Packs != nil && s.Packs == nil {
		s.Packs = []string{}
	}
	return nil
}

// devicePackRegex はパック名の形。最初の "_" までをパック名とみなす（DevicePack）ので、
// "_" は使えない。
var devicePackRegex = regexp.MustCompile(`^[A-Za-z0-9-]+$`)

// validatePacks は mcpServers.<name>.packs を検証する。
//
// 空の一覧は、未設定（すべて許可）と紛らわしいので拒否する。環境変数の展開漏れなどで空に
// なったときに、黙ってすべてのパックを公開しないようにするため。
func (s Server) validatePacks(any) error {
	if s.Packs == nil {
		return nil
	}
	if !s.IsDeviceBackend() {
		return fmt.Errorf("is only supported for provider: device")
	}
	if len(s.Packs) == 0 {
		return fmt.Errorf("must not be empty (omit it to allow every pack)")
	}
	for _, pack := range s.Packs {
		if !devicePackRegex.MatchString(pack) {
			return fmt.Errorf(
				"pack name %q must consist of letters, digits and hyphens", pack,
			)
		}
	}
	return nil
}

// validateForwardCallerToken は forwardCallerToken を使えるのが http トランスポートの
// MCP バックエンドのみであること、他の認証設定と排他であることを検証する。
// OpenAPI モードは元から呼び出し元のトークンを転送するため対象外。
func (s Server) validateForwardCallerToken(any) error {
	if !s.ForwardCallerToken {
		return nil
	}
	if s.IsOpenAPI() || s.Transport != MCPTransportHTTP {
		return fmt.Errorf(
			"is only supported for the http transport " +
				"(OpenAPI mode already forwards the caller's token)",
		)
	}
	if s.AuthValue != nil || s.OAuth2 != nil || s.TokenExchange != nil ||
		s.GoogleServiceAccount != nil {
		return fmt.Errorf(
			"cannot be combined with authValue, oauth2, tokenExchange or googleServiceAccount",
		)
	}
	return nil
}

// validateGoogleServiceAccount は googleServiceAccount を使えるのが OpenAPI モードと
// http トランスポートのみであることを確認する。
func (s Server) validateGoogleServiceAccount(any) error {
	if s.GoogleServiceAccount != nil && !s.IsOpenAPI() && s.Transport != MCPTransportHTTP {
		return fmt.Errorf("is only supported in OpenAPI mode and for the http transport")
	}
	if s.GoogleServiceAccount == nil {
		return nil
	}
	// アクセストークンは平文の http では送らない（loopback を除く）。
	// baseURL を spec から導出する場合はここでは分からないため、実行時にも確認する。
	for _, field := range []struct{ name, url string }{{"baseURL", s.BaseURL}, {"url", s.URL}} {
		u, err := url.Parse(field.url)
		if field.url == "" || err != nil {
			continue
		}
		if u.Scheme == "http" && !IsLoopbackHost(u.Hostname()) {
			// URL には資格情報が書かれうるので、値は出さない。
			return fmt.Errorf(
				"requires an https %s; the access token is not sent over plain http", field.name,
			)
		}
	}
	return nil
}

// IsValidCIMDClientID は id が CIMD の Client Identifier URL として有効かを返す。
// https でホストと "/" 以外のパスを持ち、userinfo・fragment・"." / ".." の
// パス要素を含まないこと。
func IsValidCIMDClientID(id string) bool {
	u, err := url.Parse(id)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil ||
		u.Fragment != "" || strings.Contains(id, "#") {
		return false
	}
	if u.Path == "" || u.Path == "/" {
		return false
	}
	for seg := range strings.SplitSeq(u.Path, "/") {
		if seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

// validateApps は mcpServers.<name>.apps を検証する。MCP Apps のリソースを
// 転送するのは MCP バックエンド（http / stdio）のみ。
func (s Server) validateApps(any) error {
	if s.Apps && !s.IsMCPBackend() {
		return fmt.Errorf("apps is only supported for the http and stdio transports")
	}
	return nil
}

// validateAgents は mcpServers.<name>.agents を検証する。
//
// reverse サーバーは MCPServer ではなく ReverseGateway が identityKey ごとに
// 解決するため、エージェントをぶら下げられない。キーは URL とは無関係だが
// ツール名 <agent>__<skill> の一部になるため、サーバー名と同じ文字種に加えて
// 区切り文字列（__）を含まないことを要求する（含むと最初の __ で分割する
// ルーティングが曖昧になる）。
func (s Server) validateAgents(ctx context.Context, _ any) error {
	if len(s.Agents) == 0 {
		return nil
	}
	if s.Transport == MCPTransportReverse {
		return fmt.Errorf("agents is not supported for the reverse transport")
	}
	// エラーの出力順を安定させるため、キーをソートして検証する。
	for _, key := range slices.Sorted(maps.Keys(s.Agents)) {
		if !pathRegex.MatchString(key) {
			return fmt.Errorf("agent name '%s' contains invalid characters", key)
		}
		if strings.Contains(key, AgentToolSeparator) {
			return fmt.Errorf(
				"agent name %q must not contain %q (reserved as the agent/skill separator in tool names)",
				key,
				AgentToolSeparator,
			)
		}
		agent := s.Agents[key]
		if agent == nil {
			return fmt.Errorf("agent %q: must not be empty", key)
		}
		if err := agent.ValidateWithContext(ctx); err != nil {
			return fmt.Errorf("agent %q: %w", key, err)
		}
		// agent.Service は検証するだけで使わない。エージェントのスキルはこの
		// サーバーの tools/list・tools/call に並ぶため、ツール認可はこの
		// サーバーのサービスで判定される。
		if agent.OAuth2 != nil {
			// OAuth2 の RoundTripper は呼び出し元のサーバー単位の上流トークンを
			// ctx から転送するため、エージェント個別の oauth2 クライアント設定は
			// 使われない。黙って無視せず設定時点で拒否する。
			return fmt.Errorf(
				"agent %q: oauth2 is not supported for agents under mcpServers; "+
					"the OAuth flow is per server (use authValue or tokenExchange, or a top-level agents entry)",
				key,
			)
		}
	}
	return nil
}

// HasAgents はこのサーバーに mcpServers.<name>.agents でエージェントが
// ぶら下がっているかを返す。
func (s Server) HasAgents() bool {
	return len(s.Agents) > 0
}

// validateOperationOverridesMode は tools.operationOverrides（と operationOverridesFile）が
// OpenAPI モードでだけ使われているかを検査する。spec の operation を書き換える設定なので、他のモードで
// 黙って無視すると設定の誤りに気づけない。
func (s Server) validateOperationOverridesMode(any) error {
	if s.Tools == nil || s.IsOpenAPI() {
		return nil
	}
	if len(s.Tools.OperationOverrides) > 0 || s.Tools.OperationOverridesFile != "" {
		return fmt.Errorf(
			"operationOverrides / operationOverridesFile is only supported in OpenAPI mode",
		)
	}
	return nil
}

// validateToolsFile validates tools.file: mutually exclusive with
// transport/url/command and with a positive specRefreshInterval, and must be
// a local path, not a URL.
func (s Server) validateToolsFile(value any) error {
	file := s.GeneratedToolsFile()
	if file == "" {
		return nil
	}
	switch {
	case s.Transport != "":
		return fmt.Errorf("tools.file does not support transport (OpenAPI mode)")
	case s.URL != "":
		return fmt.Errorf("tools.file does not support url (OpenAPI mode)")
	case s.Command != "":
		return fmt.Errorf("tools.file does not support command (OpenAPI mode)")
	}
	if strings.HasPrefix(file, "http://") || strings.HasPrefix(file, "https://") {
		return fmt.Errorf("tools.file must be a local path, not a URL")
	}
	if s.SpecRefreshInterval != nil && *s.SpecRefreshInterval > 0 {
		return fmt.Errorf("tools.file and specRefreshInterval are mutually exclusive")
	}
	return nil
}

// IsMCPBackend はこの Server が MCP バックエンドモードかどうかを返す（reverse・a2a を除く）。
func (s *Server) IsMCPBackend() bool {
	return !s.IsOpenAPI() && s.Transport != "" &&
		s.Transport != MCPTransportReverse && s.Transport != MCPTransportA2A
}

// RequiresCallerAuth は、このサーバーへ問い合わせるのに呼び出し元自身のトークンが要るかを返す。
// MCP バックエンド（http）で forwardCallerToken・oauth2・tokenExchange のいずれかが有効なとき真になる。
// tokenExchange の RoundTripper は呼び出し元のトークンが空だと 401 を合成するため、
// トークン無しの全件一覧からは問い合わせられない。
// oauth2 は OAuth 自動検出で実行時に後付けされうるので、結果は呼び出し時点の値を反映する。
// 呼び出し元のトークンは 1 つのサーバー向けなので、複数サーバーを横断する処理
// （/mcp/list など）からは転送できず、そうした処理はこのサーバーを問い合わせない。
func (s *Server) RequiresCallerAuth() bool {
	return s.IsMCPBackend() && s.Transport == MCPTransportHTTP &&
		(s.ForwardCallerToken || s.EffectiveOAuth2() != nil || s.TokenExchange != nil)
}

// HasNonOAuth2BackendAuth は上流への認証として oauth2 以外（authValue / tokenExchange /
// googleServiceAccount / forwardCallerToken / headers の Authorization）が設定されているかを
// 返す。これらと oauth2 は排他なので、真ならこのサーバーに OAuth2.1 Auto-Discovery で
// oauth2 を後付けしてはならない。
// forwardCallerToken は呼び出し元が自前のトークンを持ち込む設定で、gateway が上流へ
// ログインさせる必要がないため、検出も止める。
// headers に Authorization を書いたサーバーは、その値で上流を認証している。oauth2 が
// 後付けされると、呼び出し元のトークンがその Authorization を上書きして静的な認証が
// 無効になるため、authValue と同じく検出の対象から外す。
func (s *Server) HasNonOAuth2BackendAuth() bool {
	return s.AuthValue != nil || s.TokenExchange != nil || s.GoogleServiceAccount != nil ||
		s.ForwardCallerToken || s.HasStaticAuthorizationHeader()
}

// AcceptsUnverifiedCaller は、有効なトークンを持たない呼び出し元でも、運用者の資格情報や権限で
// 上流を使えるかを返す。/mcp/{server} は Bearer トークンがあることしか確かめないので、トークンを
// ゲートウェイで検証せず（auth.jwt）、上流へも渡さないサーバーでは、呼び出し元を誰も確かめない。
//
// OpenAPI モードは、ほかの設定が無ければ呼び出し元のトークンを上流へ渡すが、headers に固定の
// API キーがあると、上流がそれだけで受け付け得るので真を返す。認証を求めない上流も同じだが、
// トークンを検証する上流と設定からは見分けられないので、偽を返す（docs/authentication_ja.md）。
// oauth2 は実行時に後付けされうるので、結果は呼び出し時点の値を反映する。
func (s *Server) AcceptsUnverifiedCaller() bool {
	if s.Auth != nil && s.Auth.JWT != nil {
		return false
	}
	// stdio のバックエンドは、oauth2 などを設定しても呼び出し元のトークンを受け取らない。
	if s.IsMCPBackend() && s.Transport == MCPTransportStdio {
		return true
	}
	// ぶら下げたエージェントは、サーバー自身とは別の資格情報で呼ぶ。
	for _, agent := range s.Agents {
		if agent.OAuth2 == nil && agent.TokenExchange == nil {
			return true
		}
	}
	if s.ForwardCallerToken || s.TokenExchange != nil || s.EffectiveOAuth2() != nil {
		return false
	}
	if s.IsOpenAPI() {
		return s.AuthValue != nil || s.GoogleServiceAccount != nil || len(s.ExtraHeaders) > 0
	}
	return true
}

// HasStaticAuthorizationHeader は headers に Authorization が設定されているかを返す。
// 設定ローダーはキーを小文字にするため、大文字小文字を無視して照合する。空の値は設定と
// みなさない（HasAuthorizationCredentials）。
func (s *Server) HasStaticAuthorizationHeader() bool {
	for name, value := range s.ExtraHeaders {
		if strings.EqualFold(name, "Authorization") && HasAuthorizationCredentials(value) {
			return true
		}
	}
	return false
}

// HasAuthorizationCredentials は Authorization ヘッダーの値に資格情報が入っているかを返す。未設定の環境変数は
// 空文字列に展開されるので、"${VAR}" は空に、"Bearer ${VAR}" はスキームだけになる。
func HasAuthorizationCredentials(authorization string) bool {
	fields := strings.Fields(authorization)
	switch len(fields) {
	case 0:
		return false
	case 1:
		return !strings.EqualFold(fields[0], "Bearer") && !strings.EqualFold(fields[0], "Basic")
	}
	return true
}

// ForwardsCallerTokenInCleartext は forwardCallerToken が真で、バックエンドの URL が
// ループバック以外の http:// のとき真を返す。呼び出し元のトークンが平文で流れる設定で、
// 起動時の警告に使う（拒否はしない）。
func (s *Server) ForwardsCallerTokenInCleartext() bool {
	if !s.ForwardCallerToken {
		return false
	}
	u, err := url.Parse(s.URL)
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Scheme, "http") && !IsLoopbackHost(u.Hostname())
}

// UsesOwnAuthorizationServer は Manifold がこのサーバーの認可サーバーとして振る舞うかを返す。
// forwardCallerToken のサーバーは呼び出し元が自前のトークンを持ち込むので、
// Manifold の認可エンドポイントは使えない。
func (s *Server) UsesOwnAuthorizationServer() bool {
	return !s.ForwardCallerToken
}

// IsA2ABackend はこの Server が agents ディレクティブ由来の A2A エージェントかどうかを返す。
func (s *Server) IsA2ABackend() bool {
	return s.Transport == MCPTransportA2A
}

// IsReverseBackend はこの Server が reverse connection gateway 経由（ブラウザのタブ、または
// デバイス上のアプリ）かどうかを返す。
func (s *Server) IsReverseBackend() bool {
	return s.Transport == MCPTransportReverse
}

// IsDeviceBackend は、この Server がデバイス上のアプリのツールを公開するかを返す。
func (s *Server) IsDeviceBackend() bool {
	return s.IsReverseBackend() && s.Provider == ReverseProviderDevice
}

// DevicePack は、デバイスのツール名 {pack}_{tool} のパック名を返す。この形でなければ
// 空文字列を返す。
func DevicePack(toolName string) string {
	pack, tool, ok := strings.Cut(toolName, "_")
	if !ok || tool == "" {
		return ""
	}
	return pack
}

// AllowsDeviceTool は、デバイスが宣言したツールを packs が許可しているかを返す。
func (s *Server) AllowsDeviceTool(toolName string) bool {
	return s.Packs == nil || slices.Contains(s.Packs, DevicePack(toolName))
}

// OAuth2.UnknownClient が取る値。clients にマッピングの無い下流クライアントを
// 拒否するか、共用クライアントで上流へ進めるかを決める。
const (
	OAuth2UnknownClientReject  = "reject"
	OAuth2UnknownClientDefault = "default"
)

// oauth2ReservedAuthParams は認可リクエストの組み立てで Manifold 自身が
// 設定するパラメータ。authParams で上書きすると認可フローが壊れる。
var oauth2ReservedAuthParams = []string{
	"client_id",
	"redirect_uri",
	"response_type",
	"scope",
	"state",
	"code_challenge",
	"code_challenge_method",
}

// OAuth2Client は 1 つの下流クライアントに割り当てる上流 OAuth2 クライアント。
// 下流 client_id は map のキーではなくフィールドとして持つ。設定ローダーは
// map キーを小文字化し、さらに環境変数展開時にドットで分割するため、
// キーの位置では client_id を完全一致で保持できない。
type OAuth2Client struct {
	DownstreamClientID string `mapstructure:"downstreamClientID"`
	ClientID           string `mapstructure:"clientID"`
	ClientSecret       string `mapstructure:"clientSecret"`
}

type OAuth2 struct {
	ClientID     string   `mapstructure:"clientID"`
	ClientSecret string   `mapstructure:"clientSecret"`
	AuthURL      string   `mapstructure:"authURL"`
	TokenURL     string   `mapstructure:"tokenURL"`
	Scopes       []string `mapstructure:"scopes"`

	// Clients は下流 client_id（CIMD の URL または DCR で発行した ID）から
	// 上流クライアントへのマッピング。downstreamClientID で完全一致照合する。
	Clients []OAuth2Client `mapstructure:"clients"`

	// UnknownClient は Clients にマッピングの無い下流クライアントの扱い。
	// 空のときは UnknownClientMode を参照。
	UnknownClient string `mapstructure:"unknownClient"`

	// AuthParams は上流の認可リクエストに追加するクエリパラメータ。
	AuthParams map[string]string `mapstructure:"authParams"`
}

// UpstreamClient は下流 client_id に完全一致するマッピングを返す。
// 照合は正規化せずバイト単位で行う。
func (c *OAuth2) UpstreamClient(downstreamClientID string) (OAuth2Client, bool) {
	for _, client := range c.Clients {
		if client.DownstreamClientID == downstreamClientID {
			return client, true
		}
	}
	return OAuth2Client{}, false
}

// UnknownClientMode は Clients にマッピングが無い下流クライアントの扱いを返す。
// 明示指定が無い場合、Clients による whitelist があれば拒否し、無ければ
// 共用クライアント（clientID / clientSecret）で上流へ進む。
func (c *OAuth2) UnknownClientMode() string {
	if c.UnknownClient != "" {
		return c.UnknownClient
	}
	if len(c.Clients) > 0 {
		return OAuth2UnknownClientReject
	}
	return OAuth2UnknownClientDefault
}

func (c *OAuth2) ValidateWithContext(ctx context.Context) error {
	// 共用クライアントは、マッピングに無い下流クライアントを受け入れるときだけ必須。
	sharedRequired := c.UnknownClientMode() == OAuth2UnknownClientDefault
	// clientID が有効な CIMD の URL ならパブリッククライアントなので secret は不要。
	secretRequired := sharedRequired && !IsValidCIMDClientID(c.ClientID)
	return validation.ValidateStructWithContext(ctx, c,
		validation.Field(&c.ClientID, validation.When(sharedRequired, validation.Required)),
		validation.Field(&c.ClientSecret, validation.When(secretRequired, validation.Required)),
		// is.RequestURI はスキーム無しの相対パス（例: "/auth"）も許容してしまうため、
		// スキーム付きの絶対 URL を要求する is.RequestURL を使う（TokenExchange.URL と同様）。
		validation.Field(&c.AuthURL, validation.Required, is.RequestURL),
		validation.Field(&c.TokenURL, validation.Required, is.RequestURL),
		validation.Field(&c.UnknownClient, validation.In(
			OAuth2UnknownClientReject, OAuth2UnknownClientDefault,
		)),
		validation.Field(&c.Clients, validation.By(validateOAuth2Clients)),
		validation.Field(&c.AuthParams, validation.By(validateOAuth2AuthParams)),
	)
}

func validateOAuth2Clients(value any) error {
	clients, ok := value.([]OAuth2Client)
	if !ok {
		return fmt.Errorf("type error: %T", value)
	}
	seen := make(map[string]struct{}, len(clients))
	for _, client := range clients {
		if client.DownstreamClientID == "" {
			return fmt.Errorf("downstreamClientID must not be empty")
		}
		if client.ClientID == "" {
			return fmt.Errorf("clientID for %q must not be empty", client.DownstreamClientID)
		}
		if _, dup := seen[client.DownstreamClientID]; dup {
			return fmt.Errorf("downstreamClientID %q is listed more than once",
				client.DownstreamClientID)
		}
		seen[client.DownstreamClientID] = struct{}{}
	}
	return nil
}

func validateOAuth2AuthParams(value any) error {
	params, ok := value.(map[string]string)
	if !ok {
		return fmt.Errorf("type error: %T", value)
	}
	for key := range params {
		if key == "" {
			return fmt.Errorf("parameter name must not be empty")
		}
		if slices.Contains(oauth2ReservedAuthParams, key) {
			return fmt.Errorf("parameter %q is set by manifold and must not be overridden", key)
		}
	}
	return nil
}

// ServerAuth は mcpServers.<name>.auth。下流クライアントの Bearer トークンの
// 扱いを決める。何も設定しなければ従来どおり存在確認のみで素通しする。
type ServerAuth struct {
	JWT *DownstreamJWT `mapstructure:"jwt"`
}

func (a *ServerAuth) ValidateWithContext(ctx context.Context) error {
	return validation.ValidateStructWithContext(ctx, a,
		validation.Field(&a.JWT),
	)
}

// DownstreamJWT は下流の Bearer トークンを Manifold 自身が検証する設定
// （署名は JWKS、issuer、audience、exp）。identities の source: jwt と同じ検証を使う。
type DownstreamJWT struct {
	Issuer string `mapstructure:"issuer"`
	// JWKSURL は署名検証用の公開鍵セット。
	JWKSURL string `mapstructure:"jwksURL"`
	// Audience は必須。無いと同じ issuer が別のリソース向けに発行したトークンも
	// 通ってしまう。
	Audience string `mapstructure:"audience"`
}

func (c *DownstreamJWT) ValidateWithContext(ctx context.Context) error {
	return validation.ValidateStructWithContext(ctx, c,
		validation.Field(&c.Issuer, validation.Required, is.RequestURL),
		validation.Field(&c.JWKSURL, validation.Required, is.RequestURL),
		validation.Field(&c.Audience, validation.Required),
	)
}

type AuthValue struct {
	Header string `mapstructure:"header"`
	Prefix string `mapstructure:"prefix"`
	Value  string `mapstructure:"value"`
}

// HeaderValue は、送るヘッダーの値（prefix があれば "<prefix> <value>"）を返す。
func (a *AuthValue) HeaderValue() string {
	if a.Prefix == "" {
		return a.Value
	}
	return a.Prefix + " " + a.Value
}

// Problem は、このままではバックエンドで認証できない設定なら、その理由を返す。問題が無ければ空。
// 理由に値は含めない。
//
// 起動は止めない。1 つのサーバーの値が抜けているだけで（環境変数の設定漏れなど）、ほかのサーバーまで
// 使えなくなるのを避けるため。呼び出し側が警告に使う。
func (a *AuthValue) Problem() string {
	switch {
	case a == nil:
		return ""
	case !httpguts.ValidHeaderFieldName(a.Header):
		return "header is missing or is not a valid HTTP header name"
	case strings.TrimSpace(a.Value) == "":
		return "value is empty"
	case !httpguts.ValidHeaderFieldValue(a.HeaderValue()):
		return "value has characters not allowed in an HTTP header, such as a trailing newline"
	}
	return ""
}

type TokenExchange struct {
	URL string `mapstructure:"url"`
}

func (c *TokenExchange) ValidateWithContext(ctx context.Context) error {
	return validation.ValidateStructWithContext(ctx, c,
		// is.RequestURI はスキーム無しの相対パス（例: "/token"）も許容してしまうため、
		// スキーム付きの絶対 URL を要求する is.RequestURL を使う。
		validation.Field(&c.URL, validation.Required, is.RequestURL),
	)
}
