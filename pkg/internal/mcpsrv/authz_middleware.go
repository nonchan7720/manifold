package mcpsrv

import (
	"context"
	"log/slog"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/nonchan7720/manifold/pkg/services/authz"
	"github.com/nonchan7720/manifold/pkg/util"
)

const (
	authzMethodToolsCall = "tools/call"
	authzMethodToolsList = "tools/list"

	// prompts にはツールの利用に関わる指示が含まれうるため、ツールと同じ判定に
	// 掛ける。OPA への入力もツールと同じで、prompts/get は decisionPath.call に
	// prompt 名を tool として、prompts/list は decisionPath.list に prompt を
	// tools の要素として渡す。
	authzMethodPromptsList = methodPromptsList
	authzMethodPromptsGet  = methodPromptsGet

	// authzPromptPrefix は authz の判定に渡す prompt 名の接頭辞。同じ名前の
	// ツールと prompt がポリシー上で区別できるようにする。":" は MCP が
	// ツール名に推奨する文字（英数字・"_"・"-"・"."）に含まれないため、
	// ツール名と衝突しにくい。
	authzPromptPrefix = "prompt:"

	// resources/* も tools と同じ判定に掛ける（MCP バックエンドの
	// newBackendResourcesMiddleware が、URI を問わずバックエンドへ転送するため）。
	// resources/read は URI を tool として、resources/list と
	// resources/templates/list は各要素を tools の要素として渡す。
	authzMethodResourcesList          = "resources/list"
	authzMethodResourcesTemplatesList = "resources/templates/list"
	authzMethodResourcesRead          = "resources/read"

	// skills/*（SEP-2640）は、スキルの中身の名前と digest を返すので、resources/* と
	// 同じ名前で判定する。skills/list は resources/list と同じく decisionPath.list、
	// skills/get は resources/read と同じく decisionPath.call へ問い合わせる
	// （authz_skills.go）。
	authzMethodSkillsList = skillsMethodList
	authzMethodSkillsGet  = skillsMethodGet

	// authzResourcePrefix は authz の判定に渡すリソースの URI（テンプレートでは
	// URI テンプレート）の接頭辞。authzPromptPrefix と同じく、ツール名と区別する。
	authzResourcePrefix = "resource:"
)

// errToolNotAllowedByPolicy is the only detail returned to clients for any
// authz denial (missing identity, policy deny, or a Decider failure) — the
// reason is logged server-side, never echoed back.
var errToolNotAllowedByPolicy = &jsonrpc.Error{
	Code:    jsonrpc.CodeInternalError,
	Message: "tool not allowed by policy",
}

// authzPrincipal resolves the calling Principal from req's HTTP headers,
// including the config.AuthzInput.FromHeaders fields. A nil Extra (e.g.
// non-HTTP transports) is treated the same as a missing identity header.
func authzPrincipal(
	req mcp.Request,
	headers config.AuthzHeaders,
	fromHeaders map[string]config.AuthzInputHeaderField,
) (authz.Principal, error) {
	extra := req.GetExtra()
	if extra == nil {
		return authz.Principal{}, authz.ErrMissingIdentity
	}
	return authz.PrincipalFromHeader(extra.Header, headers, fromHeaders)
}

// authzBypassRequested reports whether req's HTTP headers carry
// headers.Bypass per authz.BypassRequested. A nil Extra (non-HTTP
// transports) never bypasses.
func authzBypassRequested(req mcp.Request, headers config.AuthzHeaders) bool {
	extra := req.GetExtra()
	if extra == nil {
		return false
	}
	return authz.BypassRequested(extra.Header, headers)
}

// authzHandleToolCall enforces d.Allow for a tools/call request, forwarding
// to next only when allowed. Any non-allow outcome (deny, Decider error, or
// an unexpected params type) maps to the same fixed JSON-RPC error.
func authzHandleToolCall(
	ctx context.Context,
	serverName, serviceCode string,
	d authz.Decider,
	p authz.Principal,
	next mcp.MethodHandler,
	method string,
	req mcp.Request,
) (mcp.Result, error) {
	var name, logName string
	// alternateNames は、name と表記だけが違い、同じリソースを指し得る名前。name とすべてが
	// 許可された場合だけ通す。
	var alternateNames []string
	// resourceURI は、URI で判定するメソッド（resources/read と skills/get）の URI。
	var resourceURI *string
	switch params := req.GetParams().(type) {
	case *mcp.CallToolParamsRaw:
		name = params.Name
	case *mcp.GetPromptParams:
		name = authzPromptPrefix + params.Name
	case *mcp.ReadResourceParams:
		resourceURI = &params.URI
	case *skillsGetParams:
		// params を省いた要求は型付きの nil になる。判定する URI が無いので拒否する。
		if params == nil {
			slog.WarnContext(ctx, "authz: missing params on "+method,
				slog.String("server", serverName), slog.String("reason", "unexpected_params"))
			return nil, errToolNotAllowedByPolicy
		}
		resourceURI = &params.URI
	default:
		slog.ErrorContext(ctx, "authz: unexpected params type on "+method,
			slog.String("server", serverName), slog.String("reason", "unexpected_params"))
		return nil, errToolNotAllowedByPolicy
	}
	if resourceURI != nil {
		name = authzResourcePrefix + *resourceURI
		// リソースの URI は userinfo やクエリに秘匿値を含み得るので、ログでは伏せる
		// （判定には元の値を渡す）。
		logName = authzResourcePrefix + resourceURIForLog(*resourceURI)
		forms, ok := resourceURIForms(*resourceURI)
		if !ok {
			slog.WarnContext(ctx, "authz: ambiguous resource URI",
				slog.String("server", serverName), slog.String("tool", logName),
				slog.String("reason", "ambiguous_uri"))
			return nil, errToolNotAllowedByPolicy
		}
		for _, form := range forms[1:] {
			alternateNames = append(alternateNames, authzResourcePrefix+form)
		}
	}
	if logName == "" {
		logName = name
	}
	tool := authz.ToolRef{Server: serverName, Service: serviceCode, Name: name}

	allowed, err := d.Allow(ctx, p, tool)
	for _, alternate := range alternateNames {
		if err != nil || !allowed {
			break
		}
		tool.Name = alternate
		allowed, err = d.Allow(ctx, p, tool)
	}
	if err != nil {
		slog.ErrorContext(ctx, "authz: decider error on "+method,
			slog.String("server", serverName), slog.String("tool", logName),
			slog.Any("error", err))
		return nil, errToolNotAllowedByPolicy
	}

	decision := "deny"
	if allowed {
		decision = "allow"
	}
	slog.InfoContext(ctx, "authz decision",
		slog.String("user", p.UserID), slog.Any("groups", p.Groups),
		slog.String("server", serverName), slog.String("service", serviceCode),
		slog.String("method", method),
		slog.String("tool", logName), slog.String("decision", decision))

	if !allowed {
		return nil, errToolNotAllowedByPolicy
	}
	return next(ctx, method, req)
}

var (
	// opaqueUserinfo は、"mysql:user:pass@host/db" のような、"//" の無い URI の userinfo に一致する。
	opaqueUserinfo = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9+.-]*:)[^/].*@`)
	// nestedURL は、"https://proxy/https://token@host/" のように、パスの中で始まる URL の
	// 「スキームと ":/"」に、エンコードしたものと "/" の代わりに "\" を使うものを含めて一致する。
	// "/C:/" のようなドライブ名には一致しない。
	nestedURL = regexp.MustCompile(`(?i)[a-z0-9+.-]{2}(?::|%(?:25)*3A)(?:[/\\]|%(?:25)*(?:2F|5C))`)
)

// resourceURIForLog は、uri の秘匿値（redactResourceURI）と、保存したファイルの ID を伏せた文字列を返す。
func resourceURIForLog(uri string) string {
	// クエリを伏せたあとでは、署名付き URL と分からない。
	return redactResourceURI(util.RedactMediaID(uri))
}

// redactResourceURI は、uri の userinfo と、クエリとフラグメント全体、パスの中の別の URL を伏せた
// 文字列を返す。
// リソースの URI はバックエンドが決めるので、署名付き URL の署名や API キーが、どの名前の
// パラメータに入るかを列挙できない。
func redactResourceURI(uri string) string {
	redacted := opaqueUserinfo.ReplaceAllString(util.RedactURL(uri), "${1}REDACTED@")
	if loc := queryDelimiter.FindStringIndex(redacted); loc != nil {
		redacted = redacted[:loc[1]] + "REDACTED"
	}
	_, rest, _ := strings.Cut(redacted, "://")
	if loc := nestedURL.FindStringIndex(rest); loc != nil {
		return redacted[:len(redacted)-len(rest)+loc[1]] + "REDACTED"
	}
	return redacted
}

// privateCacheScope は、利用者ごとに判定した結果 res の cacheScope（SEP-2549）を "private" に
// する。"public" のままだと、経路上のキャッシュが、ある利用者の結果を別の利用者に返してよいことに
// なる。判定を省いた結果（authz bypass）も、判定を受ける利用者に返してはいけないので同じ。
//
// 結果はバックエンドのクライアントと共有している可能性があるため、複製して返す。
func privateCacheScope(res mcp.Result) mcp.Result {
	const private = "private"
	switch r := res.(type) {
	case *mcp.ListToolsResult:
		return withCacheScope(r, func(r *mcp.ListToolsResult) { r.CacheScope = private })
	case *mcp.ListPromptsResult:
		return withCacheScope(r, func(r *mcp.ListPromptsResult) { r.CacheScope = private })
	case *mcp.ListResourcesResult:
		return withCacheScope(r, func(r *mcp.ListResourcesResult) { r.CacheScope = private })
	case *mcp.ListResourceTemplatesResult:
		return withCacheScope(
			r,
			func(r *mcp.ListResourceTemplatesResult) { r.CacheScope = private },
		)
	case *mcp.ReadResourceResult:
		return withCacheScope(r, func(r *mcp.ReadResourceResult) { r.CacheScope = private })
	case *skillsListResult:
		// cacheScope を付けていない結果（旧プロトコル向け）には足さない。
		if r != nil && r.CacheScope != "" {
			return withCacheScope(r, func(r *skillsListResult) { r.CacheScope = private })
		}
	case *skillsRawResult:
		// 上流が付けた cacheScope は、skills/get の結果でも書き換える。
		if r != nil && r.Body["cacheScope"] != nil {
			return withCacheScope(r, func(r *skillsRawResult) {
				r.Body = maps.Clone(r.Body)
				r.Body["cacheScope"] = private
			})
		}
	}
	return res
}

func withCacheScope[R any](res *R, set func(*R)) *R {
	if res == nil {
		return nil
	}
	copied := *res
	set(&copied)
	return &copied
}

// authzListSpec は authzHandleList が一覧系メソッドの結果を絞り込むための、
// 結果の型 R と要素の型 T ごとの差分をまとめたもの。
type authzListSpec[R mcp.Result, T any] struct {
	// method はログに出すメソッド名。
	method string
	// items は結果から絞り込み対象の要素を取り出す。
	items func(R) []T
	// refNames は要素を authz の判定に渡すときの名前を返す。すべてが許可された要素だけを
	// 残し、名前が 1 つも無い要素は外す。
	refNames func(T) []string
	// withItems は結果の要素を filtered に置き換えた結果を返す。
	withItems func(result R, filtered []T) R
}

// authzToolsListSpec は tools/list の結果をツール名で判定する。
var authzToolsListSpec = authzListSpec[*mcp.ListToolsResult, *mcp.Tool]{
	method:   authzMethodToolsList,
	items:    func(r *mcp.ListToolsResult) []*mcp.Tool { return r.Tools },
	refNames: func(t *mcp.Tool) []string { return []string{t.Name} },
	withItems: func(r *mcp.ListToolsResult, filtered []*mcp.Tool) *mcp.ListToolsResult {
		// 結果はバックエンドのクライアントと共有している可能性があるため複製する。
		copied := *r
		copied.Tools = filtered
		return &copied
	},
}

// authzPromptsListSpec は prompts/list の結果を、名前に authzPromptPrefix を
// 付けてツールと同じ形で判定する。
var authzPromptsListSpec = authzListSpec[*mcp.ListPromptsResult, *mcp.Prompt]{
	method: authzMethodPromptsList,
	items:  func(r *mcp.ListPromptsResult) []*mcp.Prompt { return r.Prompts },
	refNames: func(prompt *mcp.Prompt) []string {
		return []string{authzPromptPrefix + prompt.Name}
	},
	withItems: func(r *mcp.ListPromptsResult, filtered []*mcp.Prompt) *mcp.ListPromptsResult {
		// 結果はパススルーの取得元やバックエンドと共有している可能性があるため複製する。
		copied := *r
		copied.Prompts = filtered
		return &copied
	},
}

// authzResourceNames は、uri のリソースを一覧に載せてよいかの判定に使う名前を返す。
// resources/read と同じ形で判定し、どう解決されるかが決まらない URI は載せない（resourceURIForms）。
func authzResourceNames(uri string) []string {
	forms, _ := resourceURIForms(uri)
	return prefixAll(authzResourcePrefix, forms)
}

// authzResourceTemplateNames は、一覧に載せてよいかの判定に使う URI テンプレートの名前を返す。
// "{?q}" の "?" はクエリの始まりではないので、クエリを除いた形では判定しない。テンプレートから
// 作った URI の読み取りは、resources/read で改めて判定する。
func authzResourceTemplateNames(template string) []string {
	canonical, ok := canonicalResourceURI(template)
	if !ok {
		return nil
	}
	return prefixAll(authzResourcePrefix, slices.Compact([]string{template, canonical}))
}

func prefixAll(prefix string, names []string) []string {
	out := make([]string, len(names))
	for i, name := range names {
		out[i] = prefix + name
	}
	return out
}

// authzResourcesListSpec は resources/list の結果を、URI に authzResourcePrefix を
// 付けてツールと同じ形で判定する。
var authzResourcesListSpec = authzListSpec[*mcp.ListResourcesResult, *mcp.Resource]{
	method: authzMethodResourcesList,
	items:  func(r *mcp.ListResourcesResult) []*mcp.Resource { return r.Resources },
	refNames: func(resource *mcp.Resource) []string {
		if resource == nil {
			return nil
		}
		return authzResourceNames(resource.URI)
	},
	withItems: func(
		r *mcp.ListResourcesResult, filtered []*mcp.Resource,
	) *mcp.ListResourcesResult {
		// 結果はバックエンドのクライアントと共有している可能性があるため複製する。
		copied := *r
		copied.Resources = filtered
		return &copied
	},
}

// authzResourceTemplatesListSpec は resources/templates/list の結果を、URI テンプレートに
// authzResourcePrefix を付けて判定する。
var authzResourceTemplatesListSpec = authzListSpec[
	*mcp.ListResourceTemplatesResult, *mcp.ResourceTemplate,
]{
	method: authzMethodResourcesTemplatesList,
	items: func(r *mcp.ListResourceTemplatesResult) []*mcp.ResourceTemplate {
		return r.ResourceTemplates
	},
	refNames: func(template *mcp.ResourceTemplate) []string {
		if template == nil {
			return nil
		}
		return authzResourceTemplateNames(template.URITemplate)
	},
	withItems: func(
		r *mcp.ListResourceTemplatesResult, filtered []*mcp.ResourceTemplate,
	) *mcp.ListResourceTemplatesResult {
		copied := *r
		copied.ResourceTemplates = filtered
		return &copied
	},
}

// authzHandleList は next で一覧を取得し、spec が取り出す要素を d.AllowedTools が
// 許可したものに順序を保って絞る。結果が R でない場合や空の一覧では Decider を
// 呼ばずにそのまま返す。Decider のエラーは固定の JSON-RPC エラーにする。
func authzHandleList[R mcp.Result, T any](
	ctx context.Context,
	serverName, serviceCode string,
	d authz.Decider,
	p authz.Principal,
	next mcp.MethodHandler,
	method string,
	req mcp.Request,
	spec authzListSpec[R, T],
) (mcp.Result, error) {
	res, err := next(ctx, method, req)
	if err != nil {
		return nil, err
	}
	result, ok := res.(R)
	if !ok {
		return res, nil
	}
	items := spec.items(result)
	if len(items) == 0 {
		return res, nil
	}

	var names []string
	for _, item := range items {
		names = append(names, spec.refNames(item)...)
	}
	if len(names) == 0 {
		return spec.withItems(result, []T{}), nil
	}
	permitted, err := authzAllowedNames(
		ctx, serverName, serviceCode, d, p, spec.method, names,
	)
	if err != nil {
		return nil, err
	}

	filtered := make([]T, 0, len(items))
	for _, item := range items {
		if permitted(spec.refNames(item)) {
			filtered = append(filtered, item)
		}
	}

	slog.InfoContext(ctx, "authz decision",
		slog.String("user", p.UserID), slog.Any("groups", p.Groups),
		slog.String("server", serverName), slog.String("service", serviceCode),
		slog.String("method", spec.method),
		slog.Int("allowed", len(filtered)), slog.Int("total", len(items)))
	return spec.withItems(result, filtered), nil
}

// authzAllowedNames は names を d.AllowedTools に 1 回で問い合わせ、要素を一覧に残して
// よいかを返す関数を作る。その関数は、要素の名前がすべて許可された場合だけ true を返し、
// 名前が 1 つも無い要素には false を返す。names が空なら Decider を呼ばない。Decider の
// エラーは固定の JSON-RPC エラーにする。
func authzAllowedNames(
	ctx context.Context,
	serverName, serviceCode string,
	d authz.Decider,
	p authz.Principal,
	method string,
	names []string,
) (func([]string) bool, error) {
	allowedSet := map[string]struct{}{}
	if len(names) > 0 {
		refs := make([]authz.ToolRef, len(names))
		for i, name := range names {
			refs[i] = authz.ToolRef{Server: serverName, Service: serviceCode, Name: name}
		}
		allowed, err := d.AllowedTools(ctx, p, refs)
		if err != nil {
			slog.ErrorContext(ctx, "authz: decider error on "+method,
				slog.String("server", serverName), slog.Any("error", err))
			return nil, errToolNotAllowedByPolicy
		}
		for _, t := range allowed {
			allowedSet[t.Name] = struct{}{}
		}
	}
	denied := func(name string) bool {
		_, ok := allowedSet[name]
		return !ok
	}
	return func(names []string) bool {
		return len(names) > 0 && !slices.ContainsFunc(names, denied)
	}, nil
}

// authzHandleToolsList calls next to obtain the full tool list, then narrows
// it to the subset d.AllowedTools reports, preserving order. An empty list
// skips the Decider call entirely.
func authzHandleToolsList(
	ctx context.Context,
	serverName, serviceCode string,
	d authz.Decider,
	p authz.Principal,
	next mcp.MethodHandler,
	method string,
	req mcp.Request,
) (mcp.Result, error) {
	return authzHandleList(
		ctx,
		serverName,
		serviceCode,
		d,
		p,
		next,
		method,
		req,
		authzToolsListSpec,
	)
}

// authzHandlePromptsList は authzHandleToolsList と同じく、next の prompts/list の
// 結果を d.AllowedTools が許可した prompt に絞る（prompt は名前に
// authzPromptPrefix を付け、ツールと同じ形で判定に渡す）。空の一覧では
// Decider を呼ばない。
func authzHandlePromptsList(
	ctx context.Context,
	serverName, serviceCode string,
	d authz.Decider,
	p authz.Principal,
	next mcp.MethodHandler,
	method string,
	req mcp.Request,
) (mcp.Result, error) {
	return authzHandleList(
		ctx, serverName, serviceCode, d, p, next, method, req, authzPromptsListSpec,
	)
}

// NewAuthzMiddleware builds a mcp.Middleware enforcing d as the PEP for
// server serverName, which belongs to service serviceCode
// (config.Server.ServiceCode). It fails closed: a missing/unresolvable
// identity denies without querying d, and any tools/call, tools/list,
// prompts/get, prompts/list, resources/read, resources/list,
// resources/templates/list, skills/list or skills/get Decider error also
// denies rather than falling through to next. Prompts, resources and skills
// are decided with the same tool decisions (see authzMethodPromptsList,
// authzMethodResourcesList and authzMethodSkillsList).
func NewAuthzMiddleware(
	serverName, serviceCode string,
	d authz.Decider,
	headers config.AuthzHeaders,
	fromHeaders map[string]config.AuthzInputHeaderField,
) mcp.Middleware {
	return func(inner mcp.MethodHandler) mcp.MethodHandler {
		next := func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			res, err := inner(ctx, method, req)
			if err != nil {
				return res, err
			}
			return privateCacheScope(res), nil
		}
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			switch method {
			case authzMethodToolsCall, authzMethodToolsList,
				authzMethodPromptsGet, authzMethodPromptsList,
				authzMethodResourcesRead, authzMethodResourcesList,
				authzMethodResourcesTemplatesList,
				authzMethodSkillsList, authzMethodSkillsGet:
			default:
				return next(ctx, method, req)
			}

			if authzBypassRequested(req, headers) {
				slog.InfoContext(ctx, "authz decision",
					slog.String("server", serverName), slog.String("method", method),
					slog.String("decision", "bypass"))
				return next(ctx, method, req)
			}

			p, err := authzPrincipal(req, headers, fromHeaders)
			if err != nil {
				slog.InfoContext(ctx, "authz decision",
					slog.String("server", serverName), slog.String("method", method),
					slog.String("decision", "deny"),
					slog.String("reason", authz.DenyReason(err)), slog.Any("error", err))
				return nil, errToolNotAllowedByPolicy
			}

			switch method {
			case authzMethodToolsCall, authzMethodPromptsGet, authzMethodResourcesRead:
				return authzHandleToolCall(ctx, serverName, serviceCode, d, p, next, method, req)
			case authzMethodSkillsList:
				return authzHandleSkills(ctx, serverName, serviceCode, d, p, next, method, req)
			case authzMethodSkillsGet:
				// 要求されたスキルを call の判定に通してから、結果の resources を絞る。
				filtered := func(
					ctx context.Context, method string, req mcp.Request,
				) (mcp.Result, error) {
					return authzHandleSkills(
						ctx, serverName, serviceCode, d, p, next, method, req,
					)
				}
				return authzHandleToolCall(
					ctx, serverName, serviceCode, d, p, filtered, method, req,
				)
			case authzMethodPromptsList:
				return authzHandlePromptsList(ctx, serverName, serviceCode, d, p, next, method, req)
			case authzMethodResourcesList:
				return authzHandleList(
					ctx, serverName, serviceCode, d, p, next, method, req, authzResourcesListSpec,
				)
			case authzMethodResourcesTemplatesList:
				return authzHandleList(
					ctx, serverName, serviceCode, d, p, next, method, req,
					authzResourceTemplatesListSpec,
				)
			default:
				return authzHandleToolsList(ctx, serverName, serviceCode, d, p, next, method, req)
			}
		}
	}
}
