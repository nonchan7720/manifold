package mcpsrv

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonchan7720/manifold/pkg/util"
)

// normalizeCacheable は SEP-2549 のキャッシュ項目に既定値を入れる。cacheScope は
// ワイヤ上必須の enum（"public" / "private"）で、SDK の tools/list ハンドラが空の値を
// 埋めるが、パススルーはそのハンドラを通らないため、ここで行う。バックエンドの結果は
// 呼び出し元ごとに違うことがあるので、利用者をまたいで共有させない "private" にする。空のまま送ると enum を厳密に検証するクライアント（スキーマ検証付きの MCP クライアント等）が
// レスポンス全体を捨て、ツールが 1 つも表示されない。
func normalizeCacheable(c *mcp.Cacheable) {
	if c.CacheScope == "" {
		c.CacheScope = "private"
	}
}

// redactBackendError は、バックエンドへの接続で起きた err から、接続先の URL の秘匿値を伏せる。
// バックエンド自身が返した JSON-RPC エラーは、code と data を変えずに中継する。SDK が包んで返したものは、
// message に含まれる URL の秘匿値も伏せる。
func redactBackendError(err error, urls ...string) error {
	if _, ok := err.(*jsonrpc.Error); ok { //nolint:errorlint // 包まれていないものだけ
		return err
	}
	return util.RedactError(err, urls...)
}

// protocolMetaPrefix は MCP が予約する _meta キーの接頭辞。
const protocolMetaPrefix = "io.modelcontextprotocol/"

// withoutProtocolMeta は params の _meta から、下流の呼び出し元とゲートウェイの
// 間のプロトコル情報（io.modelcontextprotocol/protocolVersion・clientInfo・
// clientCapabilities 等。2026-07-28 以降のプロトコルでリクエストごとに付く）を
// 取り除いた複製を返す。これらはバックエンドとの間ではゲートウェイ自身のクライアント
// セッションが付け直すもので、そのまま転送すると、バックエンドとは別のバージョンで
// 交渉したセッションに下流のバージョンが混ざり、Stateful なバックエンドが
// リクエストを拒否する。meta は params の Meta フィールドを返す。params 自体は
// 書き換えない。
func withoutProtocolMeta[P any](params *P, meta func(*P) *mcp.Meta) *P {
	if params == nil || len(*meta(params)) == 0 {
		return params
	}
	var filtered mcp.Meta
	for k, v := range *meta(params) {
		if strings.HasPrefix(k, protocolMetaPrefix) {
			continue
		}
		if filtered == nil {
			filtered = mcp.Meta{}
		}
		filtered[k] = v
	}
	copied := *params
	*meta(&copied) = filtered
	return &copied
}

// backendPassthrough は newBackendPassthroughMiddleware の転送先。
// MCPBackendClient（MCP バックエンド）または A2ABackendClient（A2A エージェント）。
type backendPassthrough interface {
	ListTools(ctx context.Context, params *mcp.ListToolsParams) (*mcp.ListToolsResult, error)
	CallTool(ctx context.Context, name string, args json.RawMessage) (*mcp.CallToolResult, error)
}

// newBackendPassthroughMiddleware は MCP / A2A バックエンドサーバー向けに
// tools/list と tools/call をゲートウェイのツールレジストリを介さず
// バックエンドへ毎回転送するミドルウェアを返す。
//
// authz ミドルウェアより先に AddReceivingMiddleware すること。先に追加した
// ミドルウェアが内側になるため、authz が外側で tools/call を許可判定し、
// tools/list の結果（= バックエンドからの live な一覧）をフィルタできる。
// mcpServers.<name>.agents を持つサービスでは、サービスエージェントの
// ミドルウェア（newServiceAgentsMiddleware）をこのパススルーの後、authz の前に
// 追加する。つまり内側から パススルー → サービスエージェント → authz の順になる。
func newBackendPassthroughMiddleware(bc backendPassthrough) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			switch method {
			case authzMethodToolsList:
				// params は missingParamsOK のため nil がありうる。
				params, _ := req.GetParams().(*mcp.ListToolsParams)
				res, err := bc.ListTools(ctx, withoutProtocolMeta(params,
					func(p *mcp.ListToolsParams) *mcp.Meta { return &p.Meta }))
				if err != nil {
					return nil, err
				}
				res = withoutNilTools(res)
				normalizeCacheable(&res.Cacheable)
				return res, nil
			case authzMethodToolsCall:
				params, ok := req.GetParams().(*mcp.CallToolParamsRaw)
				if !ok {
					return nil, &jsonrpc.Error{
						Code:    jsonrpc.CodeInvalidParams,
						Message: "invalid tools/call params",
					}
				}
				res, err := bc.CallTool(ctx, params.Name, params.Arguments)
				if err != nil {
					return nil, err
				}
				// バックエンドの結果はそのまま返すため、SDK の組み込みハンドラが付ける
				// resultType（2026-07-28 以降で必須）をここで補う。
				return completeRelayedResult(req, res)
			default:
				return next(ctx, method, req)
			}
		}
	}
}

// withoutNilTools は res から nil の要素（`{"tools":[null]}` のような応答）を取り除く。
// 外側のミドルウェア（authz、tool filter など）は要素の名前を読むので、残すと nil 参照に
// なる。結果はバックエンドのクライアントと共有している可能性があるため、取り除くときは
// 複製する。
func withoutNilTools(res *mcp.ListToolsResult) *mcp.ListToolsResult {
	if !slices.Contains(res.Tools, nil) {
		return res
	}
	copied := *res
	copied.Tools = slices.DeleteFunc(
		slices.Clone(res.Tools),
		func(t *mcp.Tool) bool { return t == nil },
	)
	return &copied
}
