package mcpsrv

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/n-creativesystem/go-packages/lib/trace"
	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/nonchan7720/manifold/pkg/internal/client"
	"github.com/nonchan7720/manifold/pkg/version"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/attribute"
	goauth2 "golang.org/x/oauth2"
)

// MCPBackendClient はバックエンドの MCP サーバーへの接続を管理する。
// 接続方針はトランスポートによって異なる。
//
//   - stdio: 1プロセスを全呼び出し元で共有する構造そのものであり、リクエスト
//     ごとにプロセスを起動することはできない。遅延接続方式を採用し、最初の
//     リクエスト時に1回だけ接続し、以降は EnsureConnected/session フィールド
//     を介して同じセッションを共有する（失効時は invalidateSession で破棄し
//     再接続する）。
//   - http: 呼び出し元（ユーザー・テナント）ごとに認証情報が異なるため、
//     セッションを共有すると認証や状態が混線する。ListTools・CallTool・
//     ListToolInfos は呼び出しのたびに呼び出し元の ctx で新しいセッション
//     （initialize や Mcp-Session-Id を含む）を確立し、処理後は必ずクローズ
//     する（完全ステートレス）。session/connected/connecting の共有状態は
//     http では使わない。
//
// ツール一覧はゲートウェイ側に登録・固定せず、tools/list・tools/call とも
// このクライアント経由でバックエンドへ毎回転送する（newBackendPassthroughMiddleware）。
type MCPBackendClient struct {
	name string
	cfg  *config.Server

	// mu 以下は stdio 用の共有セッション状態。http が参照するのは
	// closed（withStatelessSession の Close 済みチェック）のみ。
	mu         sync.Mutex
	session    *mcp.ClientSession
	connected  bool
	closed     bool
	connecting *connectAttempt // 進行中の接続試行。なければ nil

	// waiting は進行中の接続試行を待っている呼び出し数。
	// テストが待機者の合流を決定的に検知するために参照する。
	waiting atomic.Int32

	// rtMu 以下は http バックエンドの共有トランスポート状態。コネクションプール
	// （*http.Transport）と token exchange のトークンキャッシュを接続のたびに
	// 作り直さないよう、クライアントごとに1回だけ遅延生成する。
	// 呼び出し元ごとの認証情報は RoundTripper が各リクエストの ctx から注入する
	// ため、共有するのはプールとキャッシュ（トークンはユーザーのトークンをキーに
	// 持つ）のみで、認証情報が呼び出し元をまたいで漏れることはない。
	rtMu          sync.Mutex
	baseTransport *http.Transport
	baseRT        http.RoundTripper
	tokenRegistry client.TokenSource
	// googleSource は googleServiceAccount のアクセストークンのキャッシュ。
	// 接続ごとに作り直すと毎回トークンを取り直してしまうため共有する。
	googleSource goauth2.TokenSource
}

// withCallTimeout は ctx に1呼び出し分のタイムアウト（CallTimeoutOrDefault）を
// 課す。呼び出し ctx にのみ適用するもので、stdio のプロセス寿命には影響しない
// （buildTransport でプロセスはリクエスト ctx から切り離している）。
func (c *MCPBackendClient) withCallTimeout(
	ctx context.Context,
) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, c.cfg.CallTimeoutOrDefault())
}

// sharedTransport は http バックエンド共通のベース RoundTripper（otel 計装済み）
// と token exchange のレジストリを返す。初回呼び出し時に1度だけ生成する。
func (c *MCPBackendClient) sharedTransport() (http.RoundTripper, client.TokenSource) {
	c.rtMu.Lock()
	defer c.rtMu.Unlock()
	if c.baseRT == nil {
		c.baseTransport = client.CustomTransport()
		c.baseRT = otelhttp.NewTransport(c.baseTransport)
	}
	if c.tokenRegistry == nil && c.cfg.TokenExchange != nil {
		c.tokenRegistry = newTokenExchangeRegistry(c.cfg.TokenExchange)
	}
	return c.baseRT, c.tokenRegistry
}

// sharedGoogleSource は googleServiceAccount のトークンソースを返す。初回呼び出し時に
// 1度だけ生成する。未設定なら nil。
func (c *MCPBackendClient) sharedGoogleSource() goauth2.TokenSource {
	c.rtMu.Lock()
	defer c.rtMu.Unlock()
	if c.googleSource == nil && c.cfg.GoogleServiceAccount != nil {
		c.googleSource = client.NewGoogleTokenSource(c.cfg.GoogleServiceAccount)
	}
	return c.googleSource
}

// closeIdleConnections は共有トランスポートのアイドル接続を閉じる。
func (c *MCPBackendClient) closeIdleConnections() {
	c.rtMu.Lock()
	t := c.baseTransport
	c.rtMu.Unlock()
	if t != nil {
		t.CloseIdleConnections()
	}
}

// IsPersistent は、このバックエンドが呼び出し元をまたいで単一セッションを
// 共有する方式（stdio）かどうかを返す。true の場合に限り EnsureConnected で
// 事前に接続しておく意味がある。http バックエンドは操作ごとに新しいセッション
// を張るため、事前接続には意味がない。
func (c *MCPBackendClient) IsPersistent() bool {
	return c.cfg.Transport == config.MCPTransportStdio
}

// connectAttempt は進行中の接続試行を待機者と共有するためのもの。
// err は done がクローズされた後にのみ読んでよい。
type connectAttempt struct {
	done chan struct{}
	err  error
}

// EnsureConnected は stdio バックエンド向けに、初回のみバックエンドへ接続する
// （プロセスを起動する）。同時呼び出しは最初の1つ（リーダー）だけが接続を試行
// し、他は結果を待つ。待機は ctx を尊重するため、バックエンド障害時でも呼び出
// し元の期限を超えてブロックしない。接続失敗時は次のリクエストでリトライ可能
// （sync.Once は使わない）。
// http バックエンドは ListTools・CallTool・ListToolInfos が操作ごとに独立した
// セッションを張るためこのメソッドを経由しない（呼び出し自体は動作するが、
// 共有セッションを1本確立するだけで以降使われない）。
func (c *MCPBackendClient) EnsureConnected(ctx context.Context) (rErr error) {
	ctx = trace.StartSpan(ctx, "mcpsrv/MCPBackendClient/EnsureConnected")
	defer func() { trace.EndSpan(ctx, rErr) }()

	for {
		c.mu.Lock()
		switch {
		case c.connected:
			c.mu.Unlock()
			return nil
		case c.closed:
			c.mu.Unlock()
			return fmt.Errorf("backend %s: client closed", c.name)
		case c.connecting != nil:
			att := c.connecting
			c.mu.Unlock()
			c.waiting.Add(1)
			select {
			case <-att.done:
				c.waiting.Add(-1)
			case <-ctx.Done():
				c.waiting.Add(-1)
				return fmt.Errorf("backend %s: wait for connect: %w", c.name, ctx.Err())
			}
			if att.err != nil {
				// リーダーの ctx 起因の失敗はこの呼び出しの成否を意味しないので、
				// 自分の ctx で試行し直す。それ以外の失敗は共有して即座に返す
				// （待機者が順番に同じ失敗を繰り返さないため）。
				if errors.Is(att.err, context.Canceled) ||
					errors.Is(att.err, context.DeadlineExceeded) {
					continue
				}
				return att.err
			}
			continue
		default:
			att := &connectAttempt{done: make(chan struct{})}
			c.connecting = att
			c.mu.Unlock()
			return c.leadConnect(ctx, att)
		}
	}
}

// leadConnect はリーダーとして接続試行を実行し、結果を待機者へ公開する。
// ロックを保持せずにネットワーク I/O を行うため、Close や待機者をブロックしない。
func (c *MCPBackendClient) leadConnect(ctx context.Context, att *connectAttempt) error {
	session, err := c.connect(ctx)
	if err != nil {
		err = fmt.Errorf("backend %s: connect: %w", c.name, err)
	}

	var staleSession *mcp.ClientSession
	c.mu.Lock()
	c.connecting = nil
	if err == nil {
		if c.closed {
			// 接続中に Close された場合はこのセッションを採用せず破棄する。
			staleSession = session
			err = fmt.Errorf("backend %s: client closed", c.name)
		} else {
			c.session = session
			c.connected = true
		}
	}
	c.mu.Unlock()

	if staleSession != nil {
		staleSession.Close()
	}
	att.err = err
	close(att.done)
	return err
}

// ensureSession は stdio 用の共有セッションを保証した上で返す。http では使わない
// （呼び出し側は withStatelessSession を使う）。
func (c *MCPBackendClient) ensureSession(ctx context.Context) (*mcp.ClientSession, error) {
	if err := c.EnsureConnected(ctx); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.session == nil {
		return nil, fmt.Errorf("backend %s: client closed", c.name)
	}
	return c.session, nil
}

// isDeadSessionError は再接続が必要なセッション失効を示すエラーかを判定する。
// バックエンドが応答した JSON-RPC エラー（ツールの業務エラー等）や HTTP レベルの
// 拒否（認証失敗等）はセッション自体が生きているため対象にしない。
// stdio の共有セッションにのみ意味があり、http の都度接続パスでは使わない
// （毎回新しいセッションを張るため、失効したセッションを使い回すことがない）。
func isDeadSessionError(err error) bool {
	return errors.Is(err, mcp.ErrConnectionClosed) || errors.Is(err, mcp.ErrSessionMissing)
}

// invalidateSession は session がまだ現在の（stdio 共有）セッションであれば破棄し、
// 次のリクエストで再接続させる。既に別のセッションへ入れ替わっている場合や
// Close 済みの場合は何もしない。
func (c *MCPBackendClient) invalidateSession(session *mcp.ClientSession) {
	c.mu.Lock()
	if c.closed || c.session != session {
		c.mu.Unlock()
		return
	}
	c.session = nil
	c.connected = false
	c.mu.Unlock()
	session.Close()
}

// withStatelessSession は http バックエンド向けに、呼び出し元の ctx で新しい
// セッションを確立して fn を実行し、終了後は必ずクローズする。initialize を
// 含む全 HTTP リクエストが呼び出し元の ctx で送られるため、認証トークン
// （contexts.FromRequestAuthHeader 等）が呼び出し元本人のものになり、
// ユーザー・テナントをまたいでセッションが共有されることがない。
// Close 済みのクライアントでは接続せずエラーを返し、接続中に Close が
// 割り込んだ場合もセッションを破棄してエラーを返す（stdio パスと同じ挙動）。
//
// エラーは呼び出し元への応答・/mcp/list・監査ログに載るので、設定した url の秘匿値を伏せる。
func (c *MCPBackendClient) withStatelessSession(
	ctx context.Context,
	fn func(*mcp.ClientSession) error,
) (rErr error) {
	defer func() { rErr = redactBackendError(rErr, c.cfg.URL) }()

	c.mu.Lock()
	closed := c.closed
	c.mu.Unlock()
	if closed {
		return fmt.Errorf("backend %s: client closed", c.name)
	}

	session, err := c.connect(ctx)
	if err != nil {
		return fmt.Errorf("backend %s: connect: %w", c.name, err)
	}

	// 接続中に Close が割り込んだ場合は fn を実行せず破棄する。
	// シャットダウン中のリクエストがツール呼び出しとしてバックエンドへ
	// 到達しないようにするため。
	c.mu.Lock()
	closed = c.closed
	c.mu.Unlock()
	if closed {
		session.Close()
		return fmt.Errorf("backend %s: client closed", c.name)
	}

	defer session.Close()
	return fn(session)
}

// ListTools はバックエンドへ tools/list を問い合わせる。結果はゲートウェイ側に
// 固定されないため、バックエンドのツール増減や呼び出しユーザーごとの差異が
// そのまま反映される。バックエンドが SEP-2549 の ttlMs を宣言した場合のみ、
// SDK がその期間だけ結果をキャッシュする。
// http バックエンドは呼び出しごとに新しいセッションを張って即座にクローズする
// （withStatelessSession）。stdio バックエンドは共有セッションを使い回し、
// 失効時のみ invalidateSession で破棄・再接続する。
func (c *MCPBackendClient) ListTools(
	ctx context.Context,
	params *mcp.ListToolsParams,
) (*mcp.ListToolsResult, error) {
	return callBackendWithCapability(c, ctx, "mcpsrv/MCPBackendClient/ListTools", params,
		func(*mcp.ClientSession) bool { return true }, (*mcp.ClientSession).ListTools, nil, nil)
}

// CallTool はバックエンドへ tools/call をそのまま転送する。
// 引数の検証はバックエンド側の責務とし、ゲートウェイでは行わない。
// http バックエンドは ListTools と同様に呼び出しごとに新しいセッションで実行する。
func (c *MCPBackendClient) CallTool(
	ctx context.Context,
	name string,
	args json.RawMessage,
) (_ *mcp.CallToolResult, rErr error) {
	ctx = trace.StartSpan(ctx, "mcpsrv/MCPBackendClient/CallTool",
		attribute.String("tool-name", name))
	defer func() { trace.EndSpan(ctx, rErr) }()
	ctx, cancel := c.withCallTimeout(ctx)
	defer cancel()

	if c.cfg.Transport == config.MCPTransportHTTP {
		var res *mcp.CallToolResult
		err := c.withStatelessSession(ctx, func(session *mcp.ClientSession) (err error) {
			res, err = session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
			return err
		})
		return res, err
	}

	session, err := c.ensureSession(ctx)
	if err != nil {
		return nil, err
	}
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if isDeadSessionError(err) {
		c.invalidateSession(session)
	}
	return res, err
}

// ListToolInfos はバックエンドの tools/list を全ページ問い合わせ、
// (name, summary, description) の一覧を返す。summary は backendToolSummary で決める。http バックエンドは呼び出しごとに
// 新しいセッションで問い合わせる。
func (c *MCPBackendClient) ListToolInfos(ctx context.Context) ([]ToolInfo, error) {
	ctx, cancel := c.withCallTimeout(ctx)
	defer cancel()

	if c.cfg.Transport == config.MCPTransportHTTP {
		infos := []ToolInfo{}
		err := c.withStatelessSession(ctx, func(session *mcp.ClientSession) error {
			for tool, err := range session.Tools(ctx, nil) {
				if err != nil {
					return fmt.Errorf("backend %s: list tools: %w", c.name, err)
				}
				infos = append(infos, backendToolInfo(tool))
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		return infos, nil
	}

	session, err := c.ensureSession(ctx)
	if err != nil {
		return nil, err
	}
	infos := []ToolInfo{}
	for tool, err := range session.Tools(ctx, nil) {
		if err != nil {
			if isDeadSessionError(err) {
				c.invalidateSession(session)
			}
			return nil, fmt.Errorf("backend %s: list tools: %w", c.name, err)
		}
		infos = append(infos, backendToolInfo(tool))
	}
	return infos, nil
}

// toolSummaryMetaKey は、バックエンドのツールが UI 向けの短い説明を渡すための
// ツールの _meta のキー。title / annotations.title が無いときだけ読む。
const toolSummaryMetaKey = "manifold.summary"

// backendToolInfo は、バックエンドの tools/list の 1 件を /mcp/list のカタログの項目にする。
func backendToolInfo(tool *mcp.Tool) ToolInfo {
	return ToolInfo{
		Name:        tool.Name,
		Summary:     backendToolSummary(tool),
		Description: tool.Description,
	}
}

// backendToolSummary は、バックエンドのツールの UI 向けの短い説明を返す。MCP の標準の
// 表示名を優先し、title、annotations.title、_meta["manifold.summary"] の順に、空白だけでない
// 最初の値を使う。_meta はバックエンドが自由に書けるので、文字列でなければ無視する。
func backendToolSummary(tool *mcp.Tool) string {
	if strings.TrimSpace(tool.Title) != "" {
		return tool.Title
	}
	if tool.Annotations != nil && strings.TrimSpace(tool.Annotations.Title) != "" {
		return tool.Annotations.Title
	}
	if v, ok := tool.Meta[toolSummaryMetaKey].(string); ok && strings.TrimSpace(v) != "" {
		return v
	}
	return ""
}

// withSession は fn をバックエンドのセッションで実行する。http バックエンドは
// 呼び出しごとに新しいセッション（withStatelessSession）、stdio バックエンドは
// 共有セッションを使い、失効時のみ invalidateSession で破棄する。
func (c *MCPBackendClient) withSession(
	ctx context.Context,
	fn func(*mcp.ClientSession) error,
) error {
	if c.cfg.Transport == config.MCPTransportHTTP {
		return c.withStatelessSession(ctx, fn)
	}
	session, err := c.ensureSession(ctx)
	if err != nil {
		return err
	}
	err = fn(session)
	if isDeadSessionError(err) {
		c.invalidateSession(session)
	}
	return err
}

// callBackendWithCapability は resources/* や prompts/* のように、バックエンドの
// capability に依存するメソッドを転送する共通処理。spanName（attrs を属性に付ける）
// のスパンを張り、1呼び出し分のタイムアウトを課した上で withSession のセッション
// で実行する。supported がセッションの capability を未広告と判定した場合は
// call を呼ばずに unsupported と unsupportedErr をそのまま返し、広告していれば
// call(session, ctx, params) の結果を返す。
//
// 結果は複製して返す。stdio のセッションは全呼び出し元で共有し、SDK はセッションごとに
// 一覧などの結果をキャッシュして同じポインタを返すので、そのまま返すと、ミドルウェアが
// 利用者ごとに書き換えた内容（authz の絞り込みなど）が別の利用者の結果に混ざる。スライスの
// 要素（*mcp.Tool など）は共有したままなので、書き換えるときは要素を複製すること。
func callBackendWithCapability[P, R any](
	c *MCPBackendClient,
	ctx context.Context,
	spanName string,
	params P,
	supported func(*mcp.ClientSession) bool,
	call func(*mcp.ClientSession, context.Context, P) (*R, error),
	unsupported *R,
	unsupportedErr error,
	attrs ...attribute.KeyValue,
) (_ *R, rErr error) {
	ctx = trace.StartSpan(ctx, spanName, attrs...)
	defer func() { trace.EndSpan(ctx, rErr) }()
	ctx, cancel := c.withCallTimeout(ctx)
	defer cancel()

	var res *R
	err := c.withSession(ctx, func(session *mcp.ClientSession) (err error) {
		if !supported(session) {
			res = unsupported
			return unsupportedErr
		}
		res, err = call(session, ctx, params)
		return err
	})
	if err != nil || res == nil {
		return nil, err
	}
	copied := *res
	return &copied, nil
}

// backendSupportsResources は session のバックエンドが resources capability を
// 広告したかを返す。
func backendSupportsResources(session *mcp.ClientSession) bool {
	res := session.InitializeResult()
	return res != nil && res.Capabilities != nil && res.Capabilities.Resources != nil
}

// ListResources はバックエンドへ resources/list を転送する。バックエンドが
// resources capability を持たない場合は空の一覧を返す（ゲートウェイは MCP Apps の
// ため常に resources を広告するので、method not found を返さないようにする）。
func (c *MCPBackendClient) ListResources(
	ctx context.Context,
	params *mcp.ListResourcesParams,
) (*mcp.ListResourcesResult, error) {
	return callBackendWithCapability(c, ctx, "mcpsrv/MCPBackendClient/ListResources", params,
		backendSupportsResources, (*mcp.ClientSession).ListResources,
		&mcp.ListResourcesResult{Resources: []*mcp.Resource{}}, nil)
}

// ListResourceTemplates はバックエンドへ resources/templates/list を転送する。
// バックエンドが resources capability を持たない場合は空の一覧を返す。
func (c *MCPBackendClient) ListResourceTemplates(
	ctx context.Context,
	params *mcp.ListResourceTemplatesParams,
) (*mcp.ListResourceTemplatesResult, error) {
	return callBackendWithCapability(c, ctx, "mcpsrv/MCPBackendClient/ListResourceTemplates",
		params, backendSupportsResources, (*mcp.ClientSession).ListResourceTemplates,
		&mcp.ListResourceTemplatesResult{ResourceTemplates: []*mcp.ResourceTemplate{}}, nil)
}

// ReadResource はバックエンドへ resources/read を転送する。MCP Apps の
// ui:// リソース（_meta.ui.resourceUri）の取得に使われる。バックエンドが
// resources capability を持たない場合は resource not found を返す。
func (c *MCPBackendClient) ReadResource(
	ctx context.Context,
	params *mcp.ReadResourceParams,
) (*mcp.ReadResourceResult, error) {
	return callBackendWithCapability(c, ctx, "mcpsrv/MCPBackendClient/ReadResource", params,
		backendSupportsResources, (*mcp.ClientSession).ReadResource,
		nil, mcp.ResourceNotFoundError(params.URI),
		attribute.String("resource-uri", resourceURIForLog(params.URI)))
}

// backendSupportsPrompts は session のバックエンドが prompts capability を
// 広告したかを返す。
func backendSupportsPrompts(session *mcp.ClientSession) bool {
	res := session.InitializeResult()
	return res != nil && res.Capabilities != nil && res.Capabilities.Prompts != nil
}

// ListPrompts はバックエンドへ prompts/list を転送する。バックエンドが
// prompts capability を持たない場合は空の一覧を返す（ゲートウェイは MCP
// バックエンドに対して常に prompts を広告するので、method not found を返さない
// ようにする）。
func (c *MCPBackendClient) ListPrompts(
	ctx context.Context,
	params *mcp.ListPromptsParams,
) (*mcp.ListPromptsResult, error) {
	return callBackendWithCapability(c, ctx, "mcpsrv/MCPBackendClient/ListPrompts", params,
		backendSupportsPrompts, (*mcp.ClientSession).ListPrompts,
		&mcp.ListPromptsResult{Prompts: []*mcp.Prompt{}}, nil)
}

// GetPrompt はバックエンドへ prompts/get を転送する。バックエンドが
// prompts capability を持たない場合は、SDK の組み込みハンドラと同じく
// unknown prompt（invalid params）を返す。
func (c *MCPBackendClient) GetPrompt(
	ctx context.Context,
	params *mcp.GetPromptParams,
) (*mcp.GetPromptResult, error) {
	return callBackendWithCapability(c, ctx, "mcpsrv/MCPBackendClient/GetPrompt", params,
		backendSupportsPrompts, (*mcp.ClientSession).GetPrompt,
		nil, unknownPromptError(params.Name),
		attribute.String("prompt-name", params.Name))
}

// Close はバックエンドとの接続を閉じ、以降の接続を禁止する。
// 進行中の接続試行を待たずに即座に返る。試行中だったセッションは
// リーダー側が closed フラグを見て破棄する。
func (c *MCPBackendClient) Close() {
	c.mu.Lock()
	c.closed = true
	session := c.session
	c.session = nil
	c.connected = false
	c.mu.Unlock()
	// 子プロセスの終了を待つことがあるので、ロックを持ったまま閉じない（待つ間、ほかの
	// 呼び出しがエラーも返せずに止まる）。
	if session != nil {
		session.Close()
	}
	c.closeIdleConnections()
}

func (c *MCPBackendClient) connect(ctx context.Context) (_ *mcp.ClientSession, rErr error) {
	ctx = trace.StartSpan(ctx, "mcpsrv/MCPBackendClient/connect")
	defer func() { trace.EndSpan(ctx, rErr) }()

	client := mcp.NewClient(&mcp.Implementation{
		Name:    "manifold",
		Version: version.Version,
	}, c.clientOptions(ctx))
	registerSkillsMethods(client)

	transport, err := c.buildTransport(ctx)
	if err != nil {
		return nil, err
	}
	return client.Connect(withoutSDKContextValues(ctx), transport, nil)
}

// mcpSDKPackagePath は go-sdk の mcp パッケージのパス。
var mcpSDKPackagePath = reflect.TypeFor[mcp.Server]().PkgPath()

// sdkValueShieldedContext は go-sdk の mcp パッケージが ctx に載せた値を隠す。
type sdkValueShieldedContext struct {
	context.Context //nolint:containedctx // Value 以外はそのまま委譲する
}

func (c sdkValueShieldedContext) Value(key any) any {
	if t := reflect.TypeOf(key); t != nil && t.PkgPath() == mcpSDKPackagePath {
		return nil
	}
	return c.Context.Value(key)
}

// withoutSDKContextValues は、下流のリクエストを受けた go-sdk のサーバーが ctx に
// 載せた値（非公開のキー）を隠した ctx を返す。キャンセル・期限と、それ以外の値
// （認証トークンやトレース）はそのまま引き継ぐ。
//
// サーバーは受けたリクエストのプロトコルバージョンを ctx に載せ、同じ ctx で
// 張ったクライアントはそれを initialize の Mcp-Protocol-Version ヘッダーに使う。
// そのため 2026-07-28 以降のプロトコルのホストからのリクエストでは、バックエンド
// との交渉前の initialize に下流のバージョンが付き、Stateful なバックエンドが
// 拒否する。バックエンドとのバージョンはゲートウェイ自身が交渉する。
func withoutSDKContextValues(ctx context.Context) context.Context {
	return sdkValueShieldedContext{Context: ctx}
}

// clientOptions はバックエンドへの initialize で広告する capability を組み立てる。
// MCP Apps の UI 拡張（io.modelcontextprotocol/ui）は、http バックエンドでは
// 呼び出し元を UI 対応とみなした場合（newMCPAppsMiddleware が ctx に載せる）のみ
// 広告し、stdio バックエンドではセッションを全呼び出し元で共有するため常に広告する
// （UI 非対応の呼び出し元へはゲートウェイが UI を取り除く）。UI 拡張を広告しない
// 場合は SDK の既定の capability のまま（nil）にする。
func (c *MCPBackendClient) clientOptions(ctx context.Context) *mcp.ClientOptions {
	var settings map[string]any
	switch c.cfg.Transport {
	case config.MCPTransportHTTP:
		s, ok := callerUIExtensionFromContext(ctx)
		if !ok {
			return nil
		}
		settings = s
	case config.MCPTransportStdio:
		settings = defaultMCPAppsExtensionSettings()
	case config.MCPTransportReverse, config.MCPTransportA2A:
		return nil
	default:
		return nil
	}
	// SDK の既定（roots.listChanged）は Capabilities を指定すると消えるため明示する。
	caps := &mcp.ClientCapabilities{
		//nolint:staticcheck // SDK の既定の広告と揃えるため（roots は非推奨だが有効）
		RootsV2: &mcp.RootCapabilities{ListChanged: true},
	}
	caps.AddExtension(mcpAppsExtension, settings)
	return &mcp.ClientOptions{Capabilities: caps}
}

func (c *MCPBackendClient) buildTransport(ctx context.Context) (_ mcp.Transport, rErr error) {
	ctx = trace.StartSpan(ctx, "mcpsrv/MCPBackendClient/buildTransport")
	defer func() { trace.EndSpan(ctx, rErr) }()

	switch c.cfg.Transport {
	case config.MCPTransportHTTP:
		// ベースのトランスポート（コネクションプール）とトークン交換レジストリは
		// 共有し、認証ラッパーは実行時の oauth2（EffectiveOAuth2）が OAuth discovery で更新され得る
		// ため接続ごとに現在の設定から組み立てる（軽量）。
		base, registry := c.sharedTransport()
		googleSource := c.sharedGoogleSource()
		return &mcp.StreamableClientTransport{
			Endpoint: c.cfg.URL,
			HTTPClient: &http.Client{
				Transport: newHTTPClientRoundTripper(
					// SSE は StreamableClientTransport がイベントごとに制限する
					client.NewResponseLimitRoundTripper(base, true),
					registry,
					googleSource,
					[]string{c.cfg.URL},
					c.cfg.AuthValue,
					c.cfg.EffectiveOAuth2(),
					c.cfg.TokenExchange,
					c.cfg.ForwardCallerToken,
					c.cfg.ExtraHeaders,
				),
			},
		}, nil

	case config.MCPTransportStdio:
		if c.cfg.Command == "" {
			return nil, fmt.Errorf("backend %s: command is required for stdio transport", c.name)
		}
		// プロセスは全呼び出し元で共有する長寿命のものなので、最初のリクエストの
		// ctx のキャンセル（リクエスト終了・タイムアウト）で kill されないよう
		// ctx から切り離す。終了は Close（セッションのクローズ）が行う。
		procCtx := context.WithoutCancel(ctx)
		cmd := exec.CommandContext(procCtx, c.cfg.Command, c.cfg.Args...) //nolint: gosec
		cmd.Env = os.Environ()
		for k, v := range c.cfg.Env {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
		return &mcp.CommandTransport{Command: cmd}, nil

	case config.MCPTransportReverse:
		return nil, fmt.Errorf(
			"backend %s: reverse transport is not connected via MCPBackendClient",
			c.name,
		)

	case config.MCPTransportA2A:
		return nil, fmt.Errorf(
			"backend %s: a2a transport is not connected via MCPBackendClient",
			c.name,
		)

	default:
		return nil, fmt.Errorf("backend %s: unknown transport %q", c.name, c.cfg.Transport)
	}
}
