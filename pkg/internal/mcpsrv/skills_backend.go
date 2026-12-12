package mcpsrv

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonchan7720/manifold/pkg/internal/skills"
)

// MCP バックエンドの Skills over MCP（SEP-2640）のパススルー。
//
// 上流の MCP サーバーが公開するスキルを、skills/list・skills/get・resources/* でそのまま
// 転送する。MCP Apps（ui://）と違い、skill:// の URI にはサーバー名を挟む
// （skill://<skill-path>/SKILL.md → skill://<server>/<skill-path>/SKILL.md）。ゲートウェイは
// OpenAPI モードのスキルと同じ URI の形に揃え、複数のバックエンドを 1 つの口に集約する
// ホストで同名のスキルが衝突しないようにする。skill:// 以外のスキーム（github:// など）の
// URI は書き換えない。
//
// 上流が拡張を宣言していなければ、skills/list は空の一覧、skills/get は invalid params を返す
// （ゲートウェイは MCP バックエンドに対して常に拡張を広告するため、method not found にしない。
// resources や prompts と同じ扱い）。

// skillsRawResult は上流の skills/list・skills/get の結果をそのまま持つ。URI の書き換え以外は
// 触らないので、上流が付けた項目（frontmatter の追加項目や将来の拡張）も落とさない。
type skillsRawResult struct {
	mcp.ResultBase
	Body map[string]any
}

func (r *skillsRawResult) UnmarshalJSON(b []byte) error {
	// 数値は json.Number のまま持つ。float64 にすると、frontmatter の大きな整数
	// （2^53 を超えるもの）が転送で丸まる。
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	return dec.Decode(&r.Body)
}

func (r *skillsRawResult) MarshalJSON() ([]byte, error) {
	return json.Marshal(r.Body)
}

// backendSupportsSkills は session のバックエンドが Skills 拡張を広告したかを返す。
func backendSupportsSkills(session *mcp.ClientSession) bool {
	res := session.InitializeResult()
	if res == nil || res.Capabilities == nil {
		return false
	}
	_, ok := res.Capabilities.Extensions[skills.Extension]
	return ok
}

// registerSkillsMethods は client から skills/list・skills/get を送れるようにする。
func registerSkillsMethods(client *mcp.Client) {
	// 標準メソッドと名前が衝突しない限りエラーにならない。
	_ = mcp.AddSendingCustomMethod[*skillsListParams, *skillsRawResult](client, skillsMethodList)
	_ = mcp.AddSendingCustomMethod[*skillsGetParams, *skillsRawResult](client, skillsMethodGet)
}

// ListSkills はバックエンドへ skills/list を転送する。
func (c *MCPBackendClient) ListSkills(
	ctx context.Context, params *skillsListParams,
) (*skillsRawResult, error) {
	return callBackendWithCapability(
		c,
		ctx,
		"mcpsrv/MCPBackendClient/ListSkills",
		params,
		backendSupportsSkills,
		func(cs *mcp.ClientSession, ctx context.Context, p *skillsListParams) (*skillsRawResult, error) {
			return mcp.CallCustomMethod[*skillsListParams, *skillsRawResult](
				ctx, cs, skillsMethodList, p)
		},
		&skillsRawResult{Body: map[string]any{"skills": []any{}}},
		nil,
	)
}

// GetSkill はバックエンドへ skills/get を転送する。
func (c *MCPBackendClient) GetSkill(
	ctx context.Context, params *skillsGetParams,
) (*skillsRawResult, error) {
	return callBackendWithCapability(
		c,
		ctx,
		"mcpsrv/MCPBackendClient/GetSkill",
		params,
		backendSupportsSkills,
		func(cs *mcp.ClientSession, ctx context.Context, p *skillsGetParams) (*skillsRawResult, error) {
			return mcp.CallCustomMethod[*skillsGetParams, *skillsRawResult](
				ctx, cs, skillsMethodGet, p)
		},
		nil,
		invalidParamsError("unknown skill"),
	)
}

// backendSkills は skills/* の転送先（MCPBackendClient）。
type backendSkills interface {
	ListSkills(ctx context.Context, params *skillsListParams) (*skillsRawResult, error)
	GetSkill(ctx context.Context, params *skillsGetParams) (*skillsRawResult, error)
}

// skillURIMapper は上流の skill:// の URI と、ゲートウェイが公開する URI の相互変換。
type skillURIMapper struct{ prefix string }

func newSkillURIMapper(server string) skillURIMapper {
	return skillURIMapper{prefix: skillURIPrefix(server)}
}

// outbound は上流の URI をゲートウェイが公開する URI にする。
func (m skillURIMapper) outbound(uri string) string {
	if rest, ok := strings.CutPrefix(uri, skillURIScheme); ok {
		return m.prefix + rest
	}
	return uri
}

// inbound は公開した URI を上流の URI に戻す。skill:// なのにこのサーバーの接頭辞が
// 無い URI は、公開していないので false を返す。
func (m skillURIMapper) inbound(uri string) (string, bool) {
	if rest, ok := strings.CutPrefix(uri, m.prefix); ok {
		return skillURIScheme + rest, true
	}
	if strings.HasPrefix(uri, skillURIScheme) {
		return "", false
	}
	return uri, true
}

// rewriteEntry はスキル 1 件（skills/list の要素、または skills/get の skill）の URI を変換する。
func (m skillURIMapper) rewriteEntry(entry any) {
	obj, ok := entry.(map[string]any)
	if !ok {
		return
	}
	if uri, ok := obj["uri"].(string); ok {
		obj["uri"] = m.outbound(uri)
	}
	// "dynamic"（文字列）の場合はそのまま。
	if resources, ok := obj["resources"].([]any); ok {
		for _, r := range resources {
			if ro, ok := r.(map[string]any); ok {
				if uri, ok := ro["uri"].(string); ok {
					ro["uri"] = m.outbound(uri)
				}
			}
		}
	}
}

func (m skillURIMapper) rewriteResult(r *skillsRawResult) {
	if r == nil || r.Body == nil {
		return
	}
	if list, ok := r.Body["skills"].([]any); ok {
		for _, e := range list {
			m.rewriteEntry(e)
		}
	}
	if e, ok := r.Body["skill"]; ok {
		m.rewriteEntry(e)
	}
}

// completeSkillsResult は 2026-07-28 以降の呼び出し元向けに、上流が付けていない
// resultType と、skills/list のキャッシュ項目（SEP-2549）を補う。
func completeSkillsResult(ss *mcp.ServerSession, r *skillsRawResult, list bool) {
	if r == nil || !sessionRequiresResultType(ss) {
		return
	}
	if r.Body == nil {
		r.Body = map[string]any{}
	}
	if _, ok := r.Body[resultTypeKey]; !ok {
		r.Body[resultTypeKey] = resultTypeComplete
	}
	if list {
		if _, ok := r.Body["ttlMs"]; !ok {
			r.Body["ttlMs"] = 0
		}
		if _, ok := r.Body["cacheScope"]; !ok {
			r.Body["cacheScope"] = "public"
		}
	}
}

// registerBackendSkills は MCP バックエンドのサーバー srv に skills/list・skills/get を登録する。
func registerBackendSkills(srv *mcp.Server, server string, bc backendSkills) error {
	mapper := newSkillURIMapper(server)
	if err := mcp.AddReceivingCustomMethod(
		srv,
		skillsMethodList,
		func(ctx context.Context, ss *mcp.ServerSession, params *skillsListParams) (*skillsRawResult, error) {
			var forward *skillsListParams
			if params != nil {
				// _meta のうち下流との間のプロトコル情報は、ゲートウェイ自身のセッションが付け直す。
				forward = withoutProtocolMeta(
					params,
					func(p *skillsListParams) *mcp.Meta { return &p.Meta },
				)
			}
			res, err := bc.ListSkills(ctx, forward)
			if err != nil {
				return nil, err
			}
			mapper.rewriteResult(res)
			completeSkillsResult(ss, res, true)
			return res, nil
		},
	); err != nil {
		return fmt.Errorf("register %s: %w", skillsMethodList, err)
	}
	if err := mcp.AddReceivingCustomMethod(
		srv,
		skillsMethodGet,
		func(ctx context.Context, ss *mcp.ServerSession, params *skillsGetParams) (*skillsRawResult, error) {
			if params == nil || params.URI == "" {
				return nil, invalidParamsError("uri is required")
			}
			upstream, ok := mapper.inbound(params.URI)
			if !ok {
				return nil, invalidParamsError("unknown skill")
			}
			forward := withoutProtocolMeta(
				params,
				func(p *skillsGetParams) *mcp.Meta { return &p.Meta },
			)
			forward = &skillsGetParams{ParamsBase: forward.ParamsBase, URI: upstream}
			res, err := bc.GetSkill(ctx, forward)
			if err != nil {
				return nil, err
			}
			mapper.rewriteResult(res)
			completeSkillsResult(ss, res, false)
			return res, nil
		},
	); err != nil {
		return fmt.Errorf("register %s: %w", skillsMethodGet, err)
	}
	return nil
}

// newBackendSkillURIsMiddleware は MCP バックエンドの resources/list・resources/read で、
// skill:// の URI に上記の接頭辞を付け外しするミドルウェアを返す。newBackendResourcesMiddleware の
// 外側に置く。
func newBackendSkillURIsMiddleware(server string) mcp.Middleware {
	mapper := newSkillURIMapper(server)
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			switch method {
			case authzMethodResourcesList:
				res, err := next(ctx, method, req)
				if err != nil {
					return nil, err
				}
				list, ok := res.(*mcp.ListResourcesResult)
				if !ok {
					return res, nil
				}
				copied := *list
				copied.Resources = make([]*mcp.Resource, len(list.Resources))
				for i, r := range list.Resources {
					if r == nil {
						return nil, errInvalidBackendResponse(
							"resources/list contains a null resource",
						)
					}
					rc := *r
					rc.URI = mapper.outbound(r.URI)
					copied.Resources[i] = &rc
				}
				return &copied, nil
			case authzMethodResourcesTemplatesList:
				res, err := next(ctx, method, req)
				if err != nil {
					return nil, err
				}
				list, ok := res.(*mcp.ListResourceTemplatesResult)
				if !ok {
					return res, nil
				}
				// 展開後の URI が resources/read の inbound で上流の URI に戻るよう、
				// skill:// のテンプレートにも接頭辞を付ける。他のスキームは変えない。
				copied := *list
				copied.ResourceTemplates = make(
					[]*mcp.ResourceTemplate,
					len(list.ResourceTemplates),
				)
				for i, t := range list.ResourceTemplates {
					if t == nil {
						return nil, errInvalidBackendResponse(
							"resources/templates/list contains a null template")
					}
					tc := *t
					tc.URITemplate = mapper.outbound(t.URITemplate)
					copied.ResourceTemplates[i] = &tc
				}
				return &copied, nil
			case authzMethodResourcesRead:
				params, ok := req.GetParams().(*mcp.ReadResourceParams)
				if !ok || params == nil {
					return next(ctx, method, req)
				}
				upstream, ok := mapper.inbound(params.URI)
				if !ok {
					return nil, mcp.ResourceNotFoundError(params.URI)
				}
				if upstream == params.URI {
					return next(ctx, method, req)
				}
				res, err := next(ctx, method, withReadResourceURI(req, upstream))
				if err != nil {
					return nil, err
				}
				read, ok := res.(*mcp.ReadResourceResult)
				if !ok {
					return res, nil
				}
				copied := *read
				copied.Contents = make([]*mcp.ResourceContents, len(read.Contents))
				for i, c := range read.Contents {
					if c == nil {
						return nil, errInvalidBackendResponse(
							"resources/read contains a null content",
						)
					}
					cc := *c
					cc.URI = mapper.outbound(c.URI)
					copied.Contents[i] = &cc
				}
				return &copied, nil
			default:
				return next(ctx, method, req)
			}
		}
	}
}

// errInvalidBackendResponse は上流の応答が仕様に反している（null の要素など）ことを表すエラー。
// 外部から来る応答で panic しないために、要素を触る前に返す。
func errInvalidBackendResponse(msg string) error {
	return &jsonrpc.Error{
		Code:    jsonrpc.CodeInternalError,
		Message: "invalid backend response: " + msg,
	}
}

// withReadResourceURI は resources/read のリクエスト req の URI だけを uri にした複製を返す。
// セッションは引き継ぐ（結果の resultType の補完が呼び出し元のプロトコルを見るため）。
func withReadResourceURI(req mcp.Request, uri string) mcp.Request {
	params, _ := req.GetParams().(*mcp.ReadResourceParams)
	copiedParams := *params
	copiedParams.URI = uri
	if typed, ok := req.(*mcp.ReadResourceRequest); ok {
		copied := *typed
		copied.Params = &copiedParams
		return &copied
	}
	ss, _ := req.GetSession().(*mcp.ServerSession)
	return &mcp.ReadResourceRequest{Session: ss, Params: &copiedParams, Extra: req.GetExtra()}
}
