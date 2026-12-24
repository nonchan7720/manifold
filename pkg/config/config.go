package config

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"

	validation "github.com/go-ozzo/ozzo-validation/v4"
	"github.com/nonchan7720/manifold/pkg/internal/telemetry"
)

type Config struct {
	Gateway   Gateway `mapstructure:"gateway"`
	MCPServer Servers `mapstructure:"mcpServers"`
	// Agents は検証後に MCPServer へ（transport a2a として）マージされる。
	// mergeAgentsIntoServers を参照。
	Agents Agents `mapstructure:"agents"`

	Redis  *RedisConfig  `mapstructure:"redis"`
	SQLite *SQLiteConfig `mapstructure:"sqlite"`
	Memory *MemoryConfig `mapstructure:"memory"`

	Telemetry telemetry.Config `mapstructure:"telemetry"`

	FileFetch FileFetchConfig `mapstructure:"fileFetch"`

	Storage Storage `mapstructure:"storage"`

	Identities map[string]*IdentityProfile `mapstructure:"identities"`

	Authz AuthzConfig `mapstructure:"authz"`

	OAuth OAuthConfig `mapstructure:"oauth"`

	Audit AuditConfig `mapstructure:"audit"`
	// Guardrail は tools/call に掛けるガードレール。
	Guardrail GuardrailConfig `mapstructure:"guardrail"`

	ToolMetrics ToolMetricsConfig `mapstructure:"toolMetrics"`
}

// URL パスセグメントとして使われるサーバー名として妥当な文字集合。
// ドットは除外しつつ、既存設定で使われてきたハイフン区切りの名前を壊さないようハイフンを許可する。
var pathRegex = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

// edgeContextKey carries the effective Gateway.Edge config into Server
// validation, so a reverse Server's identity requirement can depend on
// whether pairing.type is static without Server needing a Gateway reference.
type edgeContextKey struct{}

func (c *Config) ValidateWithContext(ctx context.Context) error {
	ctx = context.WithValue(ctx, edgeContextKey{}, c.Gateway.Edge.WithDefaults())
	ctx = context.WithValue(ctx, identitiesContextKey{}, c.Identities)
	ctx = context.WithValue(ctx, redisContextKey{}, c.Redis)
	return validation.ValidateStructWithContext(
		ctx,
		c,
		// An empty encryptKey is only acceptable with the in-memory store,
		// where ApplyEphemeralDefaults generates one at gateway startup.
		validation.Field(&c.Gateway, validation.By(func(any) error {
			if c.Gateway.EncryptKey == "" && !c.UsesEphemeralStore() {
				return validation.Errors{"encryptKey": validation.ErrRequired}
			}
			return nil
		})),
		validation.Field(&c.Identities),
		validation.Field(&c.MCPServer, validation.By(func(value any) error {
			mp, ok := value.(Servers)
			if !ok {
				return fmt.Errorf("type error: %T", value)
			}
			origins := map[string]string{}
			for key, srv := range mp {
				if !pathRegex.MatchString(key) {
					return fmt.Errorf("key '%s' contains invalid characters", key)
				}
				if srv.Transport != MCPTransportReverse {
					continue
				}
				normalized, err := NormalizeOrigin(srv.Origin)
				if err != nil {
					continue // Server.ValidateWithContext がこの不正値自体を報告する
				}
				if other, dup := origins[normalized]; dup {
					return fmt.Errorf(
						"origin %q is used by both server '%s' and '%s'; origins must be unique",
						normalized, other, key,
					)
				}
				origins[normalized] = key
			}
			return nil
		})),
		validation.Field(&c.Agents, validation.By(func(value any) error {
			mp, ok := value.(Agents)
			if !ok {
				return fmt.Errorf("type error: %T", value)
			}
			for key := range mp {
				if !pathRegex.MatchString(key) {
					return fmt.Errorf("key '%s' contains invalid characters", key)
				}
				if _, dup := c.MCPServer[key]; dup {
					return fmt.Errorf(
						"name '%s' is used by both agents and mcpServers; names must be unique",
						key,
					)
				}
			}
			return nil
		})),
		// サービスは mcpServers と agents をまたいでまとめられるため、両方を
		// 合わせた一覧で表示名の食い違いを検証する。
		validation.Field(&c.Agents, validation.By(func(any) error {
			servers := maps.Clone(c.MCPServer)
			if servers == nil {
				servers = Servers{}
			}
			for name, agent := range c.Agents {
				if agent != nil {
					srv := agent.Server()
					srv.Name = name
					servers[name] = srv
				}
			}
			return validateServiceNames(servers)
		})),
		// redis / sqlite / memory のいずれも未設定ならインメモリストアで動く
		// （UsesEphemeralStore 参照）ため、どれも必須にしない。
		validation.Field(&c.Redis),
		validation.Field(&c.SQLite),
		validation.Field(&c.Storage),
		validation.Field(&c.Audit),
		validation.Field(&c.Guardrail),
		validation.Field(&c.Authz),
		validation.Field(&c.OAuth),
		validation.Field(&c.FileFetch),
		validation.Field(&c.ToolMetrics),
	)
}

type Gateway struct {
	Port int `mapstructure:"port"`

	Key  string `mapstructure:"key"`
	Cert string `mapstructure:"cert"`

	EncryptKey string `mapstructure:"encryptKey"`

	Edge EdgeConfig `mapstructure:"edge"`

	SpecRefresh SpecRefreshConfig `mapstructure:"specRefresh"`

	// Shutdown は SIGTERM 後のドレイン待ち時間とシャットダウン待ち上限。
	Shutdown ShutdownConfig `mapstructure:"shutdown"`
	// Timeouts は http.Server のタイムアウト。
	Timeouts TimeoutsConfig `mapstructure:"timeouts"`
	// MaxRequestBodySize は /mcp/{server} のリクエスト本文の上限（バイト）。
	// 0（未設定）は無制限。
	MaxRequestBodySize int64 `mapstructure:"maxRequestBodySize"`
	// PublicURL はゲートウェイの外向きのベース URL（例: https://mcp.example.com）。
	// 指定すると、コールバック URI・認可サーバーのメタデータの issuer と各エンドポイント・
	// protected resource metadata・401 の resource_metadata は、リクエストの Host /
	// X-Forwarded-Proto ではなくこの値から作る。未指定なら従来どおりリクエストから作る。
	PublicURL string `mapstructure:"publicURL"`

	// AllowedOrigins は、呼び出し元を確かめないサーバーの /mcp/{server} を呼んでよい
	// Web ページの Origin。"*" はすべて許可する。
	AllowedOrigins []string `mapstructure:"allowedOrigins"`
}

// anyOrigin は AllowedOrigins で、すべての Origin を許可する値。
const anyOrigin = "*"

// AllowsOrigin は origin が AllowedOrigins に含まれるかを返す。
func (c Gateway) AllowsOrigin(origin string) bool {
	return slices.Contains(c.AllowedOrigins, anyOrigin) || containsOrigin(c.AllowedOrigins, origin)
}

// PublicBaseURL は PublicURL から末尾の "/" を除いた値を返す。未指定なら空文字。
// スキームとホストは小文字にそろえる（URL パーサーは大文字のスキームも受け付けるが、
// issuer と authorization_servers は完全一致で照合されるため、表記を 1 つに固定する）。
func (c Gateway) PublicBaseURL() string {
	if c.PublicURL == "" {
		return ""
	}
	u, err := url.Parse(c.PublicURL)
	if err != nil || u.Host == "" {
		// 検証を通った値ではここに来ない。念のため従来どおりの値を返す。
		return strings.TrimRight(c.PublicURL, "/")
	}
	// 文字列連結ではなく URL.String() で組み立てる。u.Host はデコード済みなので、連結すると
	// IPv6 のゾーン（[fe80::1%25eth0]）が再解析できない形になり、非 ASCII のホストは
	// authorization_servers 側（URL.String() 経由）とだけエスケープの有無が食い違う。
	return (&url.URL{Scheme: strings.ToLower(u.Scheme), Host: strings.ToLower(u.Host)}).String()
}

// validatePublicURL は gateway.publicURL を検証する。空は未指定として許可する。
func validatePublicURL(value any) error {
	v, ok := value.(string)
	if !ok {
		return fmt.Errorf("must be string type")
	}
	if v == "" {
		return nil
	}
	u, err := url.Parse(v)
	if err != nil {
		return fmt.Errorf("must be a valid URL: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || u.Hostname() == "" || u.Opaque != "" {
		return fmt.Errorf("must be an absolute http or https URL")
	}
	if u.User != nil {
		return fmt.Errorf("must not contain user info")
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(v, "#") {
		return fmt.Errorf("must not contain a query or fragment")
	}
	// 末尾の "/" だけを許す。EscapedPath で見るのは、%2F のようにエンコードされた "/" を
	// パスとして拒否するため（u.Path ではデコード後の "//" になり、Trim で消えてしまう）。
	if p := u.EscapedPath(); p != "" && p != "/" {
		return fmt.Errorf("must not contain a path (sub-path deployments are not supported)")
	}
	return nil
}

func (c Gateway) ValidateWithContext(ctx context.Context) error {
	return validation.ValidateStructWithContext(
		ctx,
		&c,
		validation.Field(&c.EncryptKey,
			validation.When(c.EncryptKey != "",
				validation.By(func(value any) error {
					v, ok := value.(string)
					if !ok {
						return fmt.Errorf("must be string type")
					}
					decoded, err := base64.StdEncoding.DecodeString(v)
					// AES-256 requires 32 bytes key
					if len(decoded) != 32 {
						return fmt.Errorf("key must be 32 bytes for AES-256")
					}
					return err
				}),
			),
		),
		validation.Field(&c.Edge),
		validation.Field(&c.SpecRefresh),
		validation.Field(&c.Shutdown),
		validation.Field(&c.Timeouts),
		validation.Field(&c.MaxRequestBodySize, validation.Min(int64(0))),
		validation.Field(&c.PublicURL, validation.By(validatePublicURL)),
		validation.Field(&c.AllowedOrigins, validation.By(func(any) error {
			return validateOrigins(slices.DeleteFunc(
				slices.Clone(c.AllowedOrigins), func(o string) bool { return o == anyOrigin },
			))
		})),
	)
}

// UsesEphemeralStore reports whether the gateway keeps sessions and tokens in
// process memory (see cmd.newStoreClient): sqlite.path unset and either
// memory.enabled or no redis configured.
func (c *Config) UsesEphemeralStore() bool {
	if c.SQLite != nil && c.SQLite.Path != "" {
		return false
	}
	if c.Memory != nil && c.Memory.Enabled {
		return true
	}
	return c.Redis == nil
}

// ApplyEphemeralDefaults fills in gateway.encryptKey with a random key when it
// is unset and the store is in memory: the key only protects tokens held by
// this process, which are lost on restart anyway. A persistent store (redis,
// sqlite) still requires a configured key, so tokens stay readable across
// restarts and replicas. Only the gateway server needs the key, so it calls
// this at startup rather than the config loader.
func (c *Config) ApplyEphemeralDefaults() (generated bool, err error) {
	if c.Gateway.EncryptKey != "" || !c.UsesEphemeralStore() {
		return false, nil
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return false, fmt.Errorf("generate gateway.encryptKey: %w", err)
	}
	c.Gateway.EncryptKey = base64.StdEncoding.EncodeToString(key)
	return true, nil
}
