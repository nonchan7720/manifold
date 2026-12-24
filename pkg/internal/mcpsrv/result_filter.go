package mcpsrv

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/nonchan7720/manifold/pkg/internal/jmespath"
	"github.com/nonchan7720/manifold/pkg/internal/resultshape"
	"golang.org/x/sync/semaphore"
)

// 結果の絞り込み（mcpServers.<name>.tools.resultFilter）。
//
// ツールの結果は、エージェントが必要とする量よりずっと大きいことが多い。有効にすると
// ゲートウェイは tools/list で各ツールの input schema に引数（既定 "_jmespath"）を足し、
// 呼び出し元が tools/call でそこへ JMESPath の式を渡すと、
//
//  1. その引数を取り除いてバックエンドを呼び、
//  2. 結果に含まれる JSON（structuredContent と、JSON のテキスト）に式を適用し、
//  3. 式の結果だけを返す。
//
// 呼び出し元が要るフィールドだけを選べるよう、tools/list では足した引数の説明に、結果に
// どんなフィールドがあるかの一覧を載せる（resultFields）。対象のツールの outputSchema は
// 外す（advertiseTool）。
//
// 式でできるのは、返すフィールドを選ぶこと。条件で絞る構文（[?...]）と、位置・件数で
// 絞る構文（[0]、[:5]）は、tools.resultFilter.features でツールごとに有効にする。
// 集計・変換・並べ替えなどの関数は使えない。式は呼び出し元が書く外部入力なので、評価は
// 作業量に上限のある自前の評価器（pkg/internal/jmespath）で行う。

const (
	// maxResultFilterBytes は絞り込みの対象にする JSON 1 つの長さの上限。評価のために
	// JSON を木に展開するので、極端に大きな結果は展開せずに断る。
	maxResultFilterBytes = 32 << 20
	// resultFilterMemoryBudget は、同時に走る絞り込みが使うメモリの見積もりの合計の上限。
	// 1 回の評価の上限だけでは、大きな結果への呼び出しを並べればプロセスのメモリを使い切れる。
	// 超える分は、前の評価が終わるまで待つ。
	resultFilterMemoryBudget = 512 << 20
	// comparisonFactor は、比較に使うメモリの、EstimateDecodeMemory に対する倍率（実測の最大は、
	// キーが 1 つのオブジェクトを深く入れ子にした JSON の約 2.6 倍）。
	comparisonFactor = 3
	// maxShadowWarnings は、同名の引数を持つツールとして覚えておく数の上限。ツール名は
	// バックエンドが決めるので、際限なく覚えない。
	maxShadowWarnings = 256
	// maxResultFieldsBytes は、式の引数の説明に載せる結果のフィールド一覧の長さの上限。
	// 一覧は対象の全ツールの tools/list に載るので、大きなスキーマでも説明が膨らまない
	// ようにする（収まらない階層は ... と書く）。
	maxResultFieldsBytes = 1024
	// structuredResultKey は、オブジェクトでない式の結果を structuredContent に載せる
	// ときのキー。structuredHintKey は、そこに添える手がかりのキー。
	structuredResultKey = "result"
	structuredHintKey   = "hint"
)

// resultFilterDescription は足した引数の説明を返す。対象の全ツールの tools/list に載る
// ので短く保つ。使える構文と使えない構文を書くのは、呼び出し元が試して失敗する往復を
// 減らすため。
//
// fields は結果の JSON のフィールド一覧（resultshape の表記）で、分かっていれば載せる。
// 呼び出し元（エージェント）は、どんなフィールドがあるかを知らなければ、要るものだけを
// 選ぶ式を書けない。対象のツールの outputSchema は外すので（advertiseTool）、フィールドは
// input schema の一部として必ず届く引数の説明で伝える。
func resultFilterDescription(features jmespath.Features, fields string) string {
	example := "items[].{id: id, title: title}"
	supported := []string{"field selection"}
	unsupported := []string{}
	if features.Conditions {
		example = "items[?state=='open'].{id: id, title: title}"
		supported = append(supported, "[?conditions]")
	} else {
		unsupported = append(unsupported, "[?conditions]")
	}
	if features.Indexing {
		supported = append(supported, "[index] and [start:stop] slices")
	} else {
		unsupported = append(unsupported, "[index], slices")
	}
	unsupported = append(unsupported, "functions")
	desc := fmt.Sprintf("Optional JMESPath expression. When set, the tool returns only the "+
		"expression's result instead of the full JSON, e.g. %q. Supported: %s. Not supported: %s.",
		example, strings.Join(supported, ", "), strings.Join(unsupported, ", "))
	if fields != "" {
		desc += " Result fields: " + fields + "."
	}
	return desc
}

// resultFields は tool の結果の JSON のフィールド一覧を返す。分からなければ空文字列。
// registered は、ゲートウェイがツールの登録時に spec のレスポンス定義から作った一覧
// （takeResultFields）。無ければ、ツールの outputSchema から作る。
func (f *resultFilter) resultFields(tool *mcp.Tool, registered string) string {
	// _meta はバックエンドも書けるので、登録時の一覧として読むのは、ゲートウェイ自身が
	// ツールを登録するサーバー（OpenAPI モード）のものだけ。上限を超えるものも使わない。
	if f.registeredFields && registered != "" && len(registered) <= maxResultFieldsBytes {
		return registered
	}
	if tool.OutputSchema == nil {
		return ""
	}
	shape, ok := resultshape.FromJSONSchema(tool.OutputSchema)
	if !ok {
		return ""
	}
	return shape.Describe(maxResultFieldsBytes)
}

type resultFilter struct {
	server   string
	cfg      *config.ResultFilterConfig
	argument string
	// registeredFields は、_meta.manifold.resultFields をフィールド一覧として読むかどうか。
	registeredFields bool
	// builtin はゲートウェイ自身が登録するツール（reverse サーバーの
	// create_pairing_code）。バックエンドのツールではないので対象にしない。
	builtin map[string]bool

	// shadowed は、足す引数と同じ名前の引数を既に持つツール。警告を 1 度だけ出すために
	// 覚える。
	mu       sync.Mutex
	shadowed map[string]struct{}
}

// newResultFilterMiddleware は cfg の結果の絞り込みを行うミドルウェアを返す。cfg が
// 無効なら nil。ツールの絞り込み（newToolFilterMiddleware）の内側に置くので、ツール名は
// バックエンドの元の名前で見える。サービスにぶら下げたエージェントのツール
// （newServiceAgentsMiddleware）は更に外側で処理されるため、対象にならない。
//
// registeredFields は、ツールの _meta.manifold.resultFields を結果のフィールド一覧として
// 読むかどうか。ゲートウェイ自身がツールを登録するサーバー（OpenAPI モード）でだけ true に
// する。バックエンドが返すツールの同じキーは、読まずに取り除く。
func newResultFilterMiddleware(
	server string, cfg *config.ResultFilterConfig, registeredFields bool, builtin ...string,
) mcp.Middleware {
	if cfg == nil || !cfg.Enabled {
		return nil
	}
	f := &resultFilter{
		server:           server,
		cfg:              cfg,
		argument:         cfg.ArgumentName(),
		registeredFields: registeredFields,
		builtin:          make(map[string]bool, len(builtin)),
		shadowed:         map[string]struct{}{},
	}
	for _, name := range builtin {
		f.builtin[name] = true
	}
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			switch method {
			case authzMethodToolsList:
				res, err := next(ctx, method, req)
				if err != nil {
					return nil, err
				}
				if result, ok := res.(*mcp.ListToolsResult); ok {
					copied := *result
					copied.Tools = f.advertise(ctx, result.Tools)
					return &copied, nil
				}
				return res, nil
			case authzMethodToolsCall:
				return f.call(ctx, next, req)
			}
			return next(ctx, method, req)
		}
	}
}

func (f *resultFilter) applies(tool string) bool {
	return !f.builtin[tool] && f.cfg.Applies(tool)
}

// features は tool（元のツール名）で使える追加の構文を返す。
func (f *resultFilter) features(tool string) jmespath.Features {
	return jmespath.Features{
		Conditions: f.cfg.ConditionsEnabled(tool),
		Indexing:   f.cfg.IndexingEnabled(tool),
	}
}

// advertise は対象のツールの input schema に式の引数を足した一覧を返す。tools の要素は
// SDK が保持する登録済みのツールそのものなので、書き換えずに複製する。
func (f *resultFilter) advertise(ctx context.Context, tools []*mcp.Tool) []*mcp.Tool {
	out := make([]*mcp.Tool, len(tools))
	for i, tool := range tools {
		out[i] = f.advertiseTool(ctx, tool)
	}
	return out
}

func (f *resultFilter) advertiseTool(ctx context.Context, tool *mcp.Tool) *mcp.Tool {
	if tool == nil {
		return tool
	}
	// 登録時に持たせたフィールド一覧は、対象外のツールでも _meta から取り除く（呼び出し元に
	// 見せるものではない）。
	registered, tool := takeResultFields(tool)
	if !f.applies(tool.Name) {
		return tool
	}
	copied := *tool
	// 対象のツールは、tools/call に式の引数があれば結果を絞り込む。その結果は式が形を決める
	// ので、元の outputSchema には合わない。TypeScript / Python の SDK は structuredContent を
	// outputSchema で検証し、合わない結果を拒否するため、outputSchema は外す（OpenAPI の
	// ツールがもともと持たないのと同じ形になる）。結果にどんなフィールドがあるかは、外す前の
	// outputSchema から読んで引数の説明に載せる（resultFields）。structuredContent は今まで
	// どおり返す。
	//
	// 下で引数を足さないツール（MCP Apps の UI を持つツールなど）でも外すのは、tools/call が
	// 引数を足したかどうかを区別できず、式の引数が送られてくれば絞り込むため。
	copied.OutputSchema = nil

	ui := hasMCPAppsUI(tool)
	fields := ""
	if !ui {
		fields = f.resultFields(tool, registered)
	}
	schema, shadows, ok := f.withArgument(tool.InputSchema, f.features(tool.Name), fields)
	if !ok {
		return &copied
	}
	if shadows {
		f.warnShadowed(ctx, tool.Name)
	}
	if ui {
		// MCP Apps の UI を持つツールの結果は UI が描画に使うので、絞り込みを勧めない
		// （引数を足さない）。ただし tools/call の時点ではツールが UI を持つかが分からない
		// ので（MCP バックエンドの tools/list は毎回バックエンドへ転送していて、手元に
		// 一覧が無い）、式の引数が送られてくれば絞り込む。ツール自身が同じ名前の引数を
		// 持つ場合に上の警告を出すのは、UI を持つツールでもその引数が使えなくなるため。
		return &copied
	}
	copied.InputSchema = schema
	return &copied
}

// withArgument は schema（ツールの input schema）に式の引数を足した複製を返す。
// 最上位が "type": "object" のスキーマとして読めなければ ok が false。shadows は、
// 同じ名前のプロパティが既にあって置き換えたことを表す。
func (f *resultFilter) withArgument(
	schema any, features jmespath.Features, fields string,
) (out map[string]any, shadows, ok bool) {
	if m, isMap := schema.(map[string]any); isMap {
		out = maps.Clone(m)
	} else if err := remarshalJSON(schema, &out); err != nil {
		return nil, false, false
	}
	if typ, _ := out["type"].(string); typ != "object" {
		return nil, false, false
	}
	properties, isMap := out["properties"].(map[string]any)
	if !isMap && out["properties"] != nil {
		return nil, false, false
	}
	properties = maps.Clone(properties)
	if properties == nil {
		properties = map[string]any{}
	}
	_, shadows = properties[f.argument]
	properties[f.argument] = map[string]any{
		"type":        "string",
		"description": resultFilterDescription(features, fields),
	}
	out["properties"] = properties
	if shadows {
		// 置き換えた引数が必須だと、呼び出し元は式を渡さずにはツールを呼べなくなる。
		// required が無いスキーマには足さない（"required": null は不正なスキーマになる）。
		if required, has := out["required"]; has {
			out["required"] = withoutRequired(required, f.argument)
		}
	} else {
		allowOneMoreProperty(out)
	}
	return out, shadows, true
}

// allowOneMoreProperty は、schema に maxProperties があれば 1 増やす。式の引数は
// バックエンドへ渡らないので、足した引数の分だけ上限を広げないと、引数を検証する
// 呼び出し元が「元の引数を上限まで + 式」の呼び出しを送る前に断ってしまう。
//
// minProperties は変えない。式の引数だけの呼び出しは広告したスキーマを満たすが、
// バックエンドには足りない引数が届き、バックエンド自身が断る（引数の妥当性を決めるのは
// バックエンド）。
func allowOneMoreProperty(schema map[string]any) {
	limit, has := schema["maxProperties"]
	if !has {
		return
	}
	// 値の型は作り手によって違う（float64、int、json.Number など）ので、JSON の表記で読む。
	raw, err := json.Marshal(limit)
	if err != nil {
		return
	}
	n, err := strconv.ParseUint(string(raw), 10, 62)
	if err != nil {
		// 整数でない maxProperties はスキーマとして不正なので、触らない。
		return
	}
	schema["maxProperties"] = n + 1
}

// withoutRequired は JSON Schema の required から name を除いたものを返す。
func withoutRequired(required any, name string) any {
	switch names := required.(type) {
	case []string:
		return slices.DeleteFunc(slices.Clone(names), func(n string) bool { return n == name })
	case []any:
		return slices.DeleteFunc(slices.Clone(names), func(n any) bool { return n == name })
	}
	return required
}

func (f *resultFilter) warnShadowed(ctx context.Context, tool string) {
	f.mu.Lock()
	_, known := f.shadowed[tool]
	if !known && len(f.shadowed) < maxShadowWarnings {
		f.shadowed[tool] = struct{}{}
	} else {
		known = true
	}
	f.mu.Unlock()
	if known {
		return
	}
	slog.WarnContext(ctx, "tool already has an argument named like the result filter argument; "+
		"the result filter takes it over (set tools.resultFilter.argument to another name, "+
		"or exclude the tool)",
		slog.String("server", f.server), slog.String("tool", tool),
		slog.String("argument", f.argument))
}

// call は tools/call を処理する。式の引数が無ければそのまま転送する。
func (f *resultFilter) call(
	ctx context.Context, next mcp.MethodHandler, req mcp.Request,
) (mcp.Result, error) {
	params, ok := req.GetParams().(*mcp.CallToolParamsRaw)
	if !ok || !f.applies(params.Name) {
		return next(ctx, authzMethodToolsCall, req)
	}
	expression, rest, present, err := f.takeExpression(params.Arguments)
	if !present {
		return next(ctx, authzMethodToolsCall, req)
	}
	if err != nil {
		return f.errorResult(req, err.Error()+". The tool was not called.")
	}
	// バックエンドは式の引数を知らないので、転送する引数からは取り除く。
	req = withToolArguments(req, rest)
	if strings.TrimSpace(expression) == "" {
		return next(ctx, authzMethodToolsCall, req)
	}
	// 式の誤り（構文エラー、このツールで有効にしていない構文、関数）は、バックエンドを
	// 呼ぶ（副作用が起きる）前に返す。
	query, err := jmespath.Compile(expression, f.features(params.Name))
	if err != nil {
		return f.errorResult(req, fmt.Sprintf(
			"invalid %s: %s. The tool was not called.", f.argument, err.Error()))
	}

	res, err := next(ctx, authzMethodToolsCall, req)
	if err != nil {
		return res, err
	}
	result, ok := res.(*mcp.CallToolResult)
	if !ok || result == nil || result.IsError || result.NeedsInput() {
		// エラーの内容や、追加の入力の要求は絞り込まない。
		return res, nil
	}
	return f.apply(ctx, req, params.Name, query, result)
}

// takeExpression は tools/call の引数から式の引数を取り出す。present は引数に式の
// 引数があったか、rest はそれを除いた引数。式が文字列でも null でもなければ err を返す。
func (f *resultFilter) takeExpression(
	args json.RawMessage,
) (expression string, rest json.RawMessage, present bool, err error) {
	// ほとんどの呼び出しは式を渡さない。大きな引数を毎回デコードしないよう先に探す。
	// キーは "\u005fjmespath" のようにエスケープしても書けるので、バックスラッシュを
	// 含む引数は探さずにデコードして確かめる。
	if !bytes.Contains(args, []byte(`"`+f.argument+`"`)) && !bytes.ContainsRune(args, '\\') {
		return "", nil, false, nil
	}
	// オブジェクトでない引数は、今までどおりバックエンドに判断させる（fields は nil のまま）。
	fields := argumentFields(args)
	raw, present := fields[f.argument]
	if !present {
		return "", nil, false, nil
	}
	delete(fields, f.argument)
	if rest, err = json.Marshal(fields); err != nil {
		return "", nil, true, fmt.Errorf("invalid arguments: %w", err)
	}
	if string(bytes.TrimSpace(raw)) == "null" {
		return "", rest, true, nil
	}
	if json.Unmarshal(raw, &expression) != nil {
		return "", rest, true, fmt.Errorf("%s must be a string (a JMESPath expression)", f.argument)
	}
	return expression, rest, true, nil
}

// argumentFields は tools/call の引数を最上位のフィールドに分ける。引数が JSON の
// オブジェクトでなければ nil を返す。
func argumentFields(args json.RawMessage) map[string]json.RawMessage {
	var fields map[string]json.RawMessage
	if json.Unmarshal(args, &fields) != nil {
		return nil
	}
	return fields
}

// resultFilterRun は 1 回の tools/call での絞り込みの経過。
type resultFilterRun struct {
	// ctx は呼び出しの ctx。呼び出し元が切断したら、評価を途中でやめる。
	ctx   context.Context //nolint:containedctx // 1 回の呼び出しの間だけ持つ
	query *jmespath.Query
	// documents は式を適用した JSON の数、before / after はその前後の長さの合計。
	documents     int
	before, after int
	// nulls は式の結果が null になった JSON の数。nullShape はその最初のものの形の説明、
	// lastNullShape は最後のものの形の説明（Document.Describe）。JSON そのものは持たない
	// （null になった JSON が多いと、読み込んだ木を呼び出しの終わりまで抱え続けるため）。
	nulls         int
	nullShape     string
	lastNullShape string
	// structuredNullShape は、structuredContent の結果が null のときの、その元の JSON の
	// 形の説明（テキストの結果を使い回したときは、そのテキストの形）。
	structuredNullShape string
	// failedOn は評価に失敗した JSON（読めていれば）。
	failedOn *jmespath.Document
	// texts はテキストに適用した式の結果。structured は structuredContent に適用した
	// 式の結果（structuredContent が無ければ nil）。
	texts [][]byte
	// sources は texts の元になったテキスト（同じ位置）。
	sources []string
	// textMemory は、texts か sources の 1 つを読み込むのに使うメモリの見積もりの最大。
	textMemory int
	// nullShapes は、texts のうち結果が null だったものの、元の JSON の形の説明（同じ
	// 位置。null でなければ空）。
	nullShapes []string
	structured []byte
}

// resultFilterMemory は resultFilterMemoryBudget の残り。全サーバーで共有する。
var resultFilterMemory = semaphore.NewWeighted(resultFilterMemoryBudget)

// reserveMemory は、見積もり n バイトの分の空きができるまで待ち、返却する関数を返す。呼び出し元の
// ctx が取り消されたら、待つのをやめてそのエラーを返す。1 回で上限を超える見積もりは、上限いっぱいを
// 取る（ほかの絞り込みと同時には走らない）。確保したまま、もう一度呼ばないこと（互いに待ち合う）。
func (r *resultFilterRun) reserveMemory(n int) (release func(), err error) {
	weight := int64(min(n, resultFilterMemoryBudget))
	if err := resultFilterMemory.Acquire(r.ctx, weight); err != nil {
		return nil, err
	}
	return func() { resultFilterMemory.Release(weight) }, nil
}

// filter は doc に式を適用した結果を返す。doc が JSON として読めなければ ok が false。
func (r *resultFilterRun) filter(doc []byte) (out []byte, ok bool, err error) {
	if len(doc) > maxResultFilterBytes {
		return nil, false, resultTooLargeError(len(doc))
	}
	release, err := r.reserveMemory(jmespath.EstimateMemory(doc))
	if err != nil {
		return nil, false, err
	}
	defer release()
	document, err := jmespath.Decode(doc)
	if errors.Is(err, jmespath.ErrDocumentTooLarge) {
		return nil, false, errors.New(
			"the result is too large to filter (it has too many JSON values)")
	}
	if err != nil {
		return nil, false, nil //nolint:nilerr // JSON でないテキストは絞り込まずに返す
	}
	if out, err = r.query.Search(r.ctx, document); err != nil {
		r.failedOn = document
		return nil, false, err
	}
	r.documents++
	r.before += len(doc)
	r.after += len(out)
	if string(out) == "null" {
		r.nulls++
		r.lastNullShape = document.Describe()
		if r.nullShape == "" {
			r.nullShape = r.lastNullShape
		}
	}
	return out, true, nil
}

// apply は result に含まれる JSON へ式を適用した結果を返す。JSON でないテキストや画像、
// リソースはそのまま残す。
func (f *resultFilter) apply(
	ctx context.Context,
	req mcp.Request,
	tool string,
	query *jmespath.Query,
	result *mcp.CallToolResult,
) (mcp.Result, error) {
	// 構造体のコピーは result の非公開の resultType を保つ。
	copied := *result
	copied.Content = slices.Clone(result.Content)
	run := &resultFilterRun{ctx: ctx, query: query}

	err := run.filterTexts(result.Content, copied.Content)
	if err == nil && result.StructuredContent != nil {
		err = run.filterStructured(&copied)
	}
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			// 呼び出し元の切断やタイムアウトで評価をやめた。
			return nil, ctxErr
		}
		return f.evaluationError(req, run, err)
	}

	hint := ""
	switch {
	case run.documents == 0:
		hint = f.argument + " was not applied: the result is not JSON."
	case run.nulls == run.documents:
		// 式が null しか返さないのは、たいてい最上位のキーの見当が外れているとき。形を
		// 添えて、全体を取り直さずに式を直せるようにする。
		hint = f.nullHint(run.nullShape)
	}
	if hint != "" {
		copied.Content = append(copied.Content, &mcp.TextContent{Text: hint})
	}
	if run.structured != nil {
		structuredHint := hint
		if hint != "" && run.structuredNullShape != "" {
			// テキストと structuredContent が別の内容なら、structuredContent しか読まない
			// 呼び出し元には、structuredContent の形を伝える。
			structuredHint = f.nullHint(run.structuredNullShape)
		}
		copied.StructuredContent = structuredResult(run.structured, structuredHint)
	}
	slog.DebugContext(ctx, "tool result filtered",
		slog.String("server", f.server), slog.String("tool", tool),
		slog.Int("documents", run.documents),
		slog.Int("bytes_before", run.before), slog.Int("bytes_after", run.after))
	return &copied, nil
}

// nullHint は、式が null を返したときに添える案内を返す。shape は結果の形の説明
// （Document.Describe）。
func (f *resultFilter) nullHint(shape string) string {
	return fmt.Sprintf("%s returned null. The result is %s.", f.argument, shape)
}

func resultTooLargeError(size int) error {
	return fmt.Errorf("the result is too large to filter (%d bytes, the limit is %d)",
		size, maxResultFilterBytes)
}

// filterTexts は content のうち JSON のテキストに式を適用し、結果を out の同じ位置へ
// 入れる。
func (r *resultFilterRun) filterTexts(content, out []mcp.Content) error {
	for i, c := range content {
		text, ok := c.(*mcp.TextContent)
		if !ok || !startsLikeJSONContainer(text.Text) {
			continue
		}
		if len(text.Text) > maxResultFilterBytes {
			if !startsAsJSON(text.Text) {
				// JSON でないテキスト（"[INFO] ..." で始まるログなど）は、大きくても
				// そのまま返す。
				continue
			}
			// 大きすぎる JSON は、複製する前に断る。
			return resultTooLargeError(len(text.Text))
		}
		doc := []byte(text.Text)
		result, ok, err := r.filter(doc)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		rewritten := *text
		rewritten.Text = string(result)
		out[i] = &rewritten
		r.texts = append(r.texts, result)
		r.sources = append(r.sources, text.Text)
		r.textMemory = max(r.textMemory,
			jmespath.EstimateDecodeMemory(doc), jmespath.EstimateDecodeMemory(result))
		shape := ""
		if string(result) == "null" {
			shape = r.lastNullShape
		}
		r.nullShapes = append(r.nullShapes, shape)
	}
	return nil
}

// filterStructured は result の structuredContent に式を適用し、結果を r.structured に
// 入れる。同じ値を載せたテキストが無ければ、テキストとしても足す（テキストしか読まない
// 呼び出し元にも届くように。テキストの JSON と structuredContent が別の内容のことも
// ある）。
func (r *resultFilterRun) filterStructured(result *mcp.CallToolResult) error {
	raw, err := structuredContentJSON(result.StructuredContent)
	if err != nil {
		return fmt.Errorf("structuredContent is not JSON: %w", err)
	}
	// バックエンドは同じ JSON をテキストと structuredContent の両方に入れることが多い。
	// 同じバイト列なら、テキストに適用した結果をそのまま使う（大きな結果を 2 度読み込まない）。
	for i, source := range r.sources {
		if source == string(raw) {
			r.useTextResult(i)
			return nil
		}
	}
	out, ok, err := r.filter(raw)
	if err != nil || !ok {
		return err
	}
	r.structured = out
	if string(out) == "null" {
		r.structuredNullShape = r.lastNullShape
	}
	if len(r.texts) > 0 {
		release, err := r.reserveMemory(r.comparisonMemory(raw, out))
		if err != nil {
			return err
		}
		defer release()
	}
	// テキストと structuredContent はキーの順序や数値の表記が違うことがあるので、
	// バイト列ではなく値で比べる。
	inText := slices.ContainsFunc(r.texts, func(text []byte) bool {
		return jmespath.Equal(text, out)
	})
	if inText {
		return nil
	}
	// structuredContent は、ここへ届くまでに数値が float64 に丸められていることがある
	// （go-sdk 1.9 以降は MCP バックエンドの数値を json.Number のまま保つが、互換設定
	// MCPGODEBUG=structuredcontentfloat64=1 の下や、バックエンド自身が丸めて返した場合は、
	// 元の表記は残っていない）。式の結果だけでなく元の JSON の全体が、丸めれば同じ値になる
	// テキストがあれば、同じ内容が丸められたものとみなして、桁を失っていないテキスト側の
	// 結果を使う。別の内容として扱うと、正しい ID のテキストの横に、丸めた ID のテキストを
	// 足してしまう。
	for i, text := range r.texts {
		if equalAsFloats(text, out) && equalAsFloats([]byte(r.sources[i]), raw) {
			r.useTextResult(i)
			return nil
		}
	}
	result.Content = append(result.Content, &mcp.TextContent{Text: string(out)})
	return nil
}

// comparisonMemory は、テキストと structuredContent（元の JSON が raw、式の結果が out）の比較に
// 使うメモリの見積もり（バイト）を返す。比較は、結果どうしか元の JSON どうしを 1 組ずつ読み込む。
// 式の結果は元の JSON より大きいことがあるので、両方の大きいほうで見積もる。comparisonFactor 倍
// するのは、equalAsFloats が読み込む形（map）が Decode の形より大きく、書き出し直しもするため。
func (r *resultFilterRun) comparisonMemory(raw, out []byte) int {
	return comparisonFactor * (r.textMemory +
		max(jmespath.EstimateDecodeMemory(raw), jmespath.EstimateDecodeMemory(out)))
}

// useTextResult は、i 番目のテキストの結果を structuredContent の結果としても使う
// （テキストと structuredContent が同じ内容のとき）。
func (r *resultFilterRun) useTextResult(i int) {
	r.structured = r.texts[i]
	// 式が null を返したときの案内も、同じ内容のテキストの形で作る。
	r.structuredNullShape = r.nullShapes[i]
}

// equalAsFloats は、2 つの JSON が、数値を float64 に丸めれば同じ値になるかを返す。
func equalAsFloats(a, b []byte) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	// map のキーは Marshal が並べ替えるので、キーの順序は問わない。
	normalizedA, errA := json.Marshal(x)
	normalizedB, errB := json.Marshal(y)
	return errA == nil && errB == nil && bytes.Equal(normalizedA, normalizedB)
}

// structuredResult は式の結果 out を structuredContent に載せる形で返す。
//
// structuredContent はオブジェクトでなければならない（古いプロトコルのクライアントは配列や
// スカラーを受け付けない）。一方で、バックエンドが structuredContent を返すツールでは、
// 絞り込んだ呼び出しでも structuredContent で結果を返す（structuredContent を読む呼び出し元が、
// 式を渡したときだけ結果を見失わないように）。そのため、オブジェクトでない結果は
// {"result": ...} に包む。hint があれば、structuredContent しか読まない呼び出し元にも
// 届くよう、包んだ結果に添える（オブジェクトの結果は式が選んだ形のまま返す）。
func structuredResult(out []byte, hint string) json.RawMessage {
	if len(out) > 0 && out[0] == '{' {
		return out
	}
	wrapped := map[string]json.RawMessage{structuredResultKey: out}
	if hint != "" {
		// 文字列の JSON 化は失敗しない。
		wrapped[structuredHintKey], _ = json.Marshal(hint)
	}
	encoded, err := json.Marshal(wrapped)
	if err != nil {
		// out は評価器が作った JSON なので、ここには来ない。
		return out
	}
	return encoded
}

// structuredContentJSON は structuredContent を JSON にする。
func structuredContentJSON(structured any) ([]byte, error) {
	if raw, ok := structured.(json.RawMessage); ok {
		return raw, nil
	}
	return json.Marshal(structured)
}

// startsLikeJSONContainer は text が JSON のオブジェクトか配列で始まるかを返す。数値や
// 真偽値だけのテキストは、JSON ではなく普通の文章として扱う。
func startsLikeJSONContainer(text string) bool {
	trimmed := strings.TrimLeft(text, " \t\r\n")
	return strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[")
}

// jsonProbeBytes は、大きすぎるテキストが JSON かを確かめるために読む、先頭の長さ。
const jsonProbeBytes = 64 << 10

// startsAsJSON は、text の先頭（jsonProbeBytes まで）が JSON として読めるかを返す。
// 上限を超えるテキストの全体を読まずに、JSON（大きすぎるので断る）と、JSON に見える
// 文字で始まるだけの文章（そのまま返す）を分けるために使う。
func startsAsJSON(text string) bool {
	head := text[:min(len(text), jsonProbeBytes)]
	dec := json.NewDecoder(strings.NewReader(head))
	for {
		if _, err := dec.Token(); err != nil {
			// 構文の誤りなら JSON ではない。それ以外（先頭だけを読んだための途中終了）は
			// JSON とみなす。
			var syntax *json.SyntaxError
			return !errors.As(err, &syntax)
		}
	}
}

// evaluationError は、バックエンドの呼び出しは成功したが式を評価できなかったことを
// ツールのエラーとして返す。結果そのものは返さない（絞り込みたかった大きさのまま返すと、
// 呼び出し元のコンテキストを埋めてしまう）。
func (f *resultFilter) evaluationError(
	req mcp.Request, run *resultFilterRun, err error,
) (mcp.Result, error) {
	msg := fmt.Sprintf("%s could not be evaluated: %s. The tool call itself completed, "+
		"so do not repeat it for its side effects.", f.argument, err.Error())
	if run.failedOn != nil {
		msg += " The result is " + run.failedOn.Describe() + "."
	}
	return f.errorResult(req, msg)
}

// errorResult は msg を内容とするツールのエラー（isError）を返す。呼び出し元の LLM が
// 読んで式を直せるよう、JSON-RPC のエラーにはしない。
func (f *resultFilter) errorResult(req mcp.Request, msg string) (mcp.Result, error) {
	result := &mcp.CallToolResult{}
	result.SetError(errors.New(msg))
	// SDK の組み込みハンドラを通らない結果なので、resultType を補う。
	return completeRelayedResult(req, result)
}
