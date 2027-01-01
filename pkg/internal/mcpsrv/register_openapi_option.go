package mcpsrv

import (
	"time"

	"github.com/nonchan7720/manifold/pkg/config"
)

type registerOpenAPIOption struct {
	auth               *config.AuthValue
	oauth2             *config.OAuth2
	tokenExchange      *config.TokenExchange
	googleSA           *config.GoogleServiceAccount
	generatedToolsFile string
	// excludeTools are tools.exclude patterns; an operation whose
	// operationId or derived tool name matches one is not turned into a
	// tool (see config.ToolsConfig).
	excludeTools []string
	// toolsCfg is the whole tools config. Skills read include / overrides
	// from it to render {{tool "..."}} into the exposed tool name.
	toolsCfg *config.ToolsConfig
	// operationOverrides は tools.operationOverrides。operationId ごとに spec の
	// summary / description を差し替えてからツールを作る。
	operationOverrides []config.OperationOverride
	// serverName はログに書くサーバー名（mcpServers のキー）。空なら書かない。
	serverName string
	// resultFilter は tools.resultFilter。有効なら、対象のツールに結果の JSON の
	// フィールド一覧を持たせる（WithResultFilter）。
	resultFilter *config.ResultFilterConfig
	// callTimeout は tools/call 1 回が上流へ送る HTTP リクエストの上限。0 以下なら
	// config.DefaultOpenAPICallTimeout。
	callTimeout time.Duration
	// legacyParameters は、1.32.x までと同じ input schema を作る（OpenAPI 3.x のパスに書かれた
	// parameters と "+json" などのリクエストボディを読まず、送らないヘッダーも載せる）。1.32.x までの "manifold openapi generate" が
	// 書いた tools.file との照合にだけ使う。
	legacyParameters bool
}

type RegisterOpenAPIOption func(opt *registerOpenAPIOption)

func WithAuth(cfg *config.AuthValue) RegisterOpenAPIOption {
	return func(opt *registerOpenAPIOption) {
		opt.auth = cfg
	}
}

func WithOAuth2(cfg *config.OAuth2) RegisterOpenAPIOption {
	return func(opt *registerOpenAPIOption) {
		opt.oauth2 = cfg
	}
}

func WithTokenExchange(cfg *config.TokenExchange) RegisterOpenAPIOption {
	return func(opt *registerOpenAPIOption) {
		opt.tokenExchange = cfg
	}
}

func WithGoogleServiceAccount(cfg *config.GoogleServiceAccount) RegisterOpenAPIOption {
	return func(opt *registerOpenAPIOption) {
		opt.googleSA = cfg
	}
}

// WithCallTimeout は、ツール関数が上流 API へ送る HTTP リクエストのタイムアウトを
// 指定する（mcpServers.<name>.callTimeout）。0 以下なら config.DefaultOpenAPICallTimeout。
// spec の取得には効かない。
func WithCallTimeout(d time.Duration) RegisterOpenAPIOption {
	return func(opt *registerOpenAPIOption) {
		opt.callTimeout = d
	}
}

// withLegacyParameters は legacyParameters を有効にする。
func withLegacyParameters() RegisterOpenAPIOption {
	return func(opt *registerOpenAPIOption) {
		opt.legacyParameters = true
	}
}

// WithGeneratedToolsFile makes RegisterOpenAPI build its catalog from a
// generated tools file at path instead of fetching a live spec.
func WithGeneratedToolsFile(path string) RegisterOpenAPIOption {
	return func(opt *registerOpenAPIOption) {
		opt.generatedToolsFile = path
	}
}

// WithToolsConfig applies the catalog-building part of a server's tools
// config: tools.exclude, so excluded operations are never turned into tools,
// and tools.operationOverrides, so an operation's summary / description are
// replaced before its tool is built. include / overrides are not applied to
// the tools here; they run when the tool list is served. Skills do read them,
// to render {{tool "..."}} into the name the tool is exposed under. A nil cfg
// is a no-op.
func WithToolsConfig(cfg *config.ToolsConfig) RegisterOpenAPIOption {
	return func(opt *registerOpenAPIOption) {
		if cfg == nil {
			return
		}
		opt.excludeTools = cfg.Exclude
		opt.toolsCfg = cfg
		opt.operationOverrides = cfg.OperationOverrides
	}
}

// WithServerName は、カタログの構築中に出すログ（どの operation にも当たらない
// tools.operationOverrides の警告など）にサーバー名を書く。
func WithServerName(name string) RegisterOpenAPIOption {
	return func(opt *registerOpenAPIOption) {
		opt.serverName = name
	}
}

// WithResultFilter は、cfg（tools.resultFilter）が有効なときに、絞り込みの対象になるツールへ
// 結果の JSON のフィールド一覧（spec のレスポンス定義から読む）を持たせる。一覧は結果の
// 絞り込みのミドルウェアが tools/list で使い、_meta からは取り除くので、そのミドルウェアを
// 入れるサーバー（ServerToolMiddlewares）の構築にだけ渡す。nil や無効な cfg では何もしない。
func WithResultFilter(cfg *config.ResultFilterConfig) RegisterOpenAPIOption {
	return func(opt *registerOpenAPIOption) {
		opt.resultFilter = cfg
	}
}

// describesResult は、ツール name（元のツール名）に結果のフィールド一覧を持たせるかを返す。
func (opt *registerOpenAPIOption) describesResult(name string) bool {
	return opt.resultFilter != nil && opt.resultFilter.Enabled && opt.resultFilter.Applies(name)
}

// WithExcludeTools keeps every operation whose operationId or derived tool
// name matches one of the path.Match patterns (tools.exclude) out of the
// catalog.
func WithExcludeTools(patterns []string) RegisterOpenAPIOption {
	return func(opt *registerOpenAPIOption) {
		opt.excludeTools = patterns
	}
}

func newRegisterOpenAPIOption(opts []RegisterOpenAPIOption) *registerOpenAPIOption {
	opt := &registerOpenAPIOption{}
	for _, fn := range opts {
		fn(opt)
	}
	return opt
}
