package mcpsrv

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/getkin/kin-openapi/openapi2"
	"github.com/getkin/kin-openapi/openapi3"
	"github.com/n-creativesystem/go-packages/lib/trace"
	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/nonchan7720/manifold/pkg/internal/oastomcptool"
	"github.com/nonchan7720/manifold/pkg/internal/resultshape"
	"github.com/nonchan7720/manifold/pkg/internal/skills"
)

// RegisterOpenAPI fetches and loads specPath, then builds an MCPToolRegistry
// from it.
func RegisterOpenAPI(
	ctx context.Context,
	specPath string,
	baseUrl string,
	headers map[string]string,
	opts ...RegisterOpenAPIOption,
) (_ *MCPToolRegistry, rErr error) {
	opt := newRegisterOpenAPIOption(opts)

	ctx = trace.StartSpan(ctx, "mcpsrv/RegisterOpenAPI")
	defer func() { trace.EndSpan(ctx, rErr) }()
	// spec は外部から取得するので、その形次第でパースや変換が panic しても
	// エラーにして返す（起動時はツール 0 個で起動し、再取得では既存のツールを残す）。
	defer recoverSpecPanic(ctx, "register openapi", &rErr)

	var (
		source  *oastomcptool.SpecSource
		catalog *oastomcptool.GeneratedCatalog
		err     error
	)
	if opt.generatedToolsFile != "" {
		source, catalog, err = oastomcptool.LoadGeneratedSpecSource(ctx, opt.generatedToolsFile)
		if err != nil {
			return nil, fmt.Errorf(
				`load generated tools file %q: %w (run "manifold openapi generate")`,
				opt.generatedToolsFile, err,
			)
		}
	} else {
		source, err = oastomcptool.LoadSpecSource(ctx, specPath)
		if err != nil {
			return nil, err
		}
	}
	// トランスポートを作る前に baseUrl を確定させる。googleServiceAccount はこのホストに
	// だけトークンを送るため、未確定のままだと送信先を固定できない。
	if baseUrl == "" {
		baseUrl = resolveBaseUrl(ctx, source)
	}
	if opt.googleSA != nil && baseUrl == "" {
		return nil, fmt.Errorf("googleServiceAccount requires a resolvable baseURL")
	}

	// headers は nil を渡す: 各ツール関数がリクエストごとに付加するため、
	// トランスポート層でも付加すると二重適用になってしまう。
	rt := httpClientRoundTripper(
		opt.auth,
		opt.oauth2,
		opt.tokenExchange,
		opt.googleSA,
		[]string{baseUrl},
		nil,
	)
	// headers はツール関数がリクエストに付けるので、net/http がリダイレクト先へ引き継ぐ。
	// baseUrl 以外のホストへ向かうホップからは取り除く。
	rt = guardRequestHeaders(rt, []string{baseUrl}, headers)
	// このクライアントはツール関数（tools/call の上流リクエスト）専用。spec の取得は
	// LoadSpecSource が別のクライアントで行うので、ここのタイムアウトは影響しない。
	callTimeout := opt.callTimeout
	if callTimeout <= 0 {
		callTimeout = config.DefaultOpenAPICallTimeout
	}
	c := &http.Client{
		Timeout:   callTimeout,
		Transport: rt,
	}

	registry, err := BuildCatalog(ctx, c, source, baseUrl, headers, opts...)
	if err != nil {
		return nil, err
	}
	if catalog != nil {
		// tools.file は生成時と同じオプション（tools.exclude を含む）で作り直して照合する。
		// exclude の変更などは古いファイルとして検出される。
		if err := verifyGeneratedToolsFile(
			ctx, c, source, baseUrl, headers, registry, catalog, opts,
		); err != nil {
			return nil, fmt.Errorf(`%w (run "manifold openapi generate")`, err)
		}
	}
	// x-mcp.skills（Skills over MCP）。宣言が無い spec では何もしない。
	bundles, err := BuildSkills(ctx, registry, source, opt.toolsCfg, catalog)
	var fetchErr *skills.FetchError
	switch {
	case errors.As(err, &fetchErr):
		// $ref のリモート取得の失敗は一時的。registry に記録して返す。起動時は呼び出し側が
		// ツールだけ登録して警告を出し、リフレッシュは前回の状態を保って次回に持ち越す。
		registry.setSkillsFetchError(err)
	case err != nil:
		return nil, err
	default:
		registry.setSkills(bundles)
	}
	return registry, nil
}

// verifyGeneratedToolsFile は catalog（tools.file）を、同じ spec から opts で作り直した
// registry と照合する。
//
// 1.25.0 より前の "manifold openapi generate" は tools.exclude を適用しなかったため、
// 古いリリースで生成した tools.file には除外対象のツールが残っている（以前は tools/list
// から隠すだけだった）。このファイルで起動を拒むと、アップグレードしただけでクラッシュ
// ループになる。そこで厳密な照合に失敗し、かつ tools.exclude が設定されているときは、
// tools.exclude を外して構築したカタログともう一度照合する。一致すれば再生成を促す警告を
// 出して受け入れる。除外対象は registry に入らないので、配信される内容は再生成した
// ファイルと同じになる。"manifold openapi generate --check" は従来どおり厳密に判定する。
func verifyGeneratedToolsFile(
	ctx context.Context,
	c *http.Client,
	source *oastomcptool.SpecSource,
	baseUrl string,
	headers map[string]string,
	registry *MCPToolRegistry,
	catalog *oastomcptool.GeneratedCatalog,
	opts []RegisterOpenAPIOption,
) error {
	err := VerifyGeneratedTools(registry, catalog)
	if err == nil {
		return nil
	}
	opt := newRegisterOpenAPIOption(opts)
	if len(opt.excludeTools) == 0 {
		return err
	}
	unfiltered, buildErr := BuildCatalog(
		ctx, c, source, baseUrl, headers, append(slices.Clone(opts), WithExcludeTools(nil))...,
	)
	if buildErr != nil {
		return err
	}
	if VerifyGeneratedTools(unfiltered, catalog) != nil {
		return err
	}
	// 除外なしのカタログと一致しても、配信するのは registry（除外後）のツール。同じツール名に
	// 別の operation が当たる場合（"Foo" と "foo" など）に備えて、配信する各ツールがファイル側の
	// 定義と一致することも確かめる。
	if servedErr := verifyServedTools(registry, catalog); servedErr != nil {
		return servedErr
	}
	slog.WarnContext(ctx,
		"tools.file was generated without tools.exclude applied; excluded tools are dropped. "+
			`Run "manifold openapi generate" to regenerate it`,
		slog.String("file", opt.generatedToolsFile))
	return nil
}

// verifyServedTools は registry の各ツールが、catalog（tools.file）の同名ツールと一致するかを
// 確かめる。catalog にだけあるツール（除外対象）は無視する。
func verifyServedTools(registry *MCPToolRegistry, catalog *oastomcptool.GeneratedCatalog) error {
	served := make(map[string]struct{})
	for _, d := range registry.Definitions() {
		served[d.Name] = struct{}{}
	}
	subset := &oastomcptool.GeneratedCatalog{}
	for _, gt := range catalog.Tools {
		if _, ok := served[gt.Name]; ok {
			subset.Tools = append(subset.Tools, gt)
		}
	}
	return VerifyGeneratedTools(registry, subset)
}

// resolveBaseUrl は spec から baseUrl を導出する。導出できなければ空文字を返す。
func resolveBaseUrl(ctx context.Context, source *oastomcptool.SpecSource) string {
	switch source.Format {
	case oastomcptool.SpecFormatSwagger2:
		return oastomcptool.GetBaseUrlFromSwagger(ctx, source.Swagger, source.SpecPath)
	case oastomcptool.SpecFormatOpenAPI3:
		return oastomcptool.GetBaseUrlFromOpenAPI3(ctx, source.OpenAPI, source.SpecPath)
	default:
		return ""
	}
}

// BuildCatalog builds an MCPToolRegistry from an already-loaded spec. Of the
// options, only the catalog-shaping ones (WithToolsConfig / WithExcludeTools)
// apply here; transport and tools.file options are RegisterOpenAPI's.
func BuildCatalog(
	ctx context.Context,
	client *http.Client,
	source *oastomcptool.SpecSource,
	baseUrl string,
	headers map[string]string,
	opts ...RegisterOpenAPIOption,
) (_ *MCPToolRegistry, rErr error) {
	ctx = trace.StartSpan(ctx, "mcpsrv/BuildCatalog")
	defer func() { trace.EndSpan(ctx, rErr) }()
	defer recoverSpecPanic(ctx, "build openapi catalog", &rErr)

	opt := newRegisterOpenAPIOption(opts)
	b := operationBuilder{
		exclude:         newOperationExcluder(ctx, opt.excludeTools),
		docs:            newOperationDocsOverrider(opt.operationOverrides),
		describesResult: opt.describesResult,
	}

	register := NewMCPToolRegistry()
	register.setSpecHash(source.Hash)
	if baseUrl == "" {
		baseUrl = resolveBaseUrl(ctx, source)
	}
	register.setBaseURL(baseUrl)

	var operations iter.Seq[specOperation]
	switch source.Format {
	case oastomcptool.SpecFormatSwagger2:
		operations = swaggerOperations(client, source.Swagger, baseUrl, headers)
	case oastomcptool.SpecFormatOpenAPI3:
		register.setOpenAPISpec(source.OpenAPI)
		operations = openAPIOperations(client, source.OpenAPI, baseUrl, headers)
	default:
		return nil, fmt.Errorf("unsupported spec format: %q", source.Format)
	}
	for op := range operations {
		b.register(ctx, register, op)
	}
	unmatched := b.docs.unmatched()
	warnUnmatchedOperationOverrides(ctx, opt.serverName, unmatched)
	register.setUnmatchedOperationOverrides(unmatched)
	return register, nil
}

// operationBuilder は、spec の operation をツールにするときに設定から当てるものをまとめる。
type operationBuilder struct {
	exclude operationExcluder
	docs    *operationDocsOverrider
	// describesResult は、ツールの説明に結果のフィールド一覧を書くかを返す。
	describesResult func(toolName string) bool
}

// swaggerOperations は Swagger 2.x の spec の operation を列挙する。
func swaggerOperations(
	client *http.Client, spec *openapi2.T, baseUrl string, headers map[string]string,
) iter.Seq[specOperation] {
	return func(yield func(specOperation) bool) {
		for path, pathItem := range spec.Paths {
			if pathItem == nil {
				// `"/x": null` のような path。operation が無いので読み飛ばす。
				continue
			}
			for method, operation := range pathItem.Operations() {
				build := func() builtOperation {
					isBinary := oastomcptool.ResponseIsBinarySwagger(operation, spec)
					fn := oastomcptool.CreateToolFunctionSwagger(
						client, path, strings.ToLower(method), operation, pathItem.Parameters,
						spec, baseUrl, headers, isBinary,
					)
					inputSchema, inputTruncated := oastomcptool.BuildInputSchemaSwaggerLimited(
						operation, pathItem.Parameters, spec,
					)
					binaryFields, binaryTruncated := oastomcptool.ResponseBinaryFieldsSwaggerLimited(
						operation,
						spec,
					)
					return builtOperation{
						toolFunc:              ToolFunc(fn),
						inputSchema:           inputSchema,
						inputSchemaTruncated:  inputTruncated,
						isBinaryResponse:      isBinary,
						binaryFields:          binaryFields,
						binaryFieldsTruncated: binaryTruncated,
						resultShape: func() (resultshape.Node, string, bool) {
							return oastomcptool.ResponseShapeSwagger(operation, spec)
						},
					}
				}
				docs := operationDocs{
					operationID: operation.OperationID,
					summary:     operation.Summary,
					description: operation.Description,
					extensions:  operation.Extensions,
				}
				if !yield(specOperation{method: method, path: path, docs: docs, build: build}) {
					return
				}
			}
		}
	}
}

// openAPIOperations は OpenAPI 3.x の spec の operation を列挙する。
func openAPIOperations(
	client *http.Client, spec *openapi3.T, baseUrl string, headers map[string]string,
) iter.Seq[specOperation] {
	return func(yield func(specOperation) bool) {
		for path, pathItem := range spec.Paths.Map() {
			for method, operation := range pathItem.Operations() {
				op := specOperation{method: method, path: path, docs: operationDocs{
					operationID: operation.OperationID,
					summary:     operation.Summary,
					description: operation.Description,
					extensions:  operation.Extensions,
				}}
				op.build = func() builtOperation {
					isBinary := oastomcptool.ResponseIsBinary(operation)
					inputSchema, inputTruncated := oastomcptool.BuildInputSchemaLimited(operation)
					binaryFields, binaryTruncated := oastomcptool.ResponseBinaryFieldsLimited(
						operation,
					)
					return builtOperation{
						toolFunc: ToolFunc(oastomcptool.CreateToolFunction(
							client, path, strings.ToLower(method), operation,
							baseUrl, headers, isBinary,
						)),
						inputSchema:           inputSchema,
						inputSchemaTruncated:  inputTruncated,
						isBinaryResponse:      isBinary,
						binaryFields:          binaryFields,
						binaryFieldsTruncated: binaryTruncated,
						resultShape: func() (resultshape.Node, string, bool) {
							return oastomcptool.ResponseShape(operation)
						},
					}
				}
				if !yield(op) {
					return
				}
			}
		}
	}
}

// specOperation は spec の 1 つの operation。OpenAPI 3（openapi()）と Swagger 2
// （swagger()）の差は build の中で吸収する。build は、operation を除外しないと決まって
// から呼ぶ（ツール関数や input schema を作るのは除外しない operation だけでよい）。
type specOperation struct {
	method, path string
	docs         operationDocs
	build        func() builtOperation
}

// operationDocs は operation の識別子と説明（spec に書かれたまま）。
type operationDocs struct {
	operationID          string
	summary, description string
	extensions           map[string]any
}

// builtOperation は specOperation.build が作る、ツールの登録に要る部品。
type builtOperation struct {
	toolFunc    ToolFunc
	inputSchema map[string]any
	// inputSchemaTruncated は、inputSchema の組み立てが展開数の上限に達したかどうか。
	inputSchemaTruncated bool
	isBinaryResponse     bool
	binaryFields         []oastomcptool.BinaryField
	// binaryFieldsTruncated は、binaryFields の探索が登録数の上限に達したかどうか。
	binaryFieldsTruncated bool
	// resultShape は spec のレスポンス定義から読んだ結果の形を返す
	// （oastomcptool.ResponseShape の戻り値）。
	resultShape func() (resultshape.Node, string, bool)
}

// register は op に tools.operationOverrides と tools.exclude を当て、除外しなければ
// ツールとして登録する。
func (b operationBuilder) register(
	ctx context.Context, register *MCPToolRegistry, op specOperation,
) {
	operationId := operationIDOrDerived(op.docs.operationID, op.method, op.path)
	baseToolName := toolNameForOperation(operationId)
	// 除外の判定より先に当てる。除外した operation に当たった上書きも「当たった」として
	// 記録し、書き間違いの警告を出さないため。
	summary, description := b.docs.apply(operationId, op.docs.summary, op.docs.description)
	if b.exclude(operationId, baseToolName, op.method, op.path) {
		return
	}

	built := op.build()
	registerOperationTool(ctx, register, baseToolName, built.toolFunc, operationTool{
		method:                op.method,
		path:                  op.path,
		summary:               summary,
		description:           description,
		extensions:            op.docs.extensions,
		inputSchema:           built.inputSchema,
		inputSchemaTruncated:  built.inputSchemaTruncated,
		isBinaryResponse:      built.isBinaryResponse,
		binaryFields:          built.binaryFields,
		binaryFieldsTruncated: built.binaryFieldsTruncated,
		resultFields: func() string {
			if !b.describesResult(baseToolName) {
				return ""
			}
			return responseResultFields(built.resultShape())
		},
	})
}

// operationTool は、spec の 1 つの operation からツールを登録するための情報。
// OpenAPI 3（openapi()）と Swagger 2（swagger()）の差は、これを作るところまでで吸収する。
type operationTool struct {
	method, path         string
	summary, description string
	extensions           map[string]any
	inputSchema          map[string]any
	// inputSchemaTruncated は、inputSchema の組み立てが展開数の上限に達したかどうか。
	inputSchemaTruncated bool
	// isBinaryResponse は、ボディ全体が binary の 2xx 応答を持つかどうか。
	isBinaryResponse bool
	// binaryFields は、JSON 応答の中にある binary フィールドの位置。
	binaryFields []oastomcptool.BinaryField
	// binaryFieldsTruncated は、binaryFields の探索が登録数の上限に達したかどうか。
	binaryFieldsTruncated bool
	// resultFields は、ツールの説明に書く結果のフィールド一覧を返す（不要なら空文字列）。
	// ボディ全体が binary の operation では呼ばない。
	resultFields func() string
}

// registerOperationTool は、operationTool から説明文とオプションを組み立てて登録する。
func registerOperationTool(
	ctx context.Context,
	register *MCPToolRegistry,
	baseToolName string,
	toolFunc ToolFunc,
	op operationTool,
) {
	description := fmt.Sprintf("%s %s", strings.ToUpper(op.method), op.path)
	if op.summary != "" {
		description = op.summary
	} else if op.description != "" {
		description = op.description
	}

	annotations := parseAnnotationsExtensionOrWarn(ctx, op.extensions, op.method, op.path)
	opts := make([]RegisterToolOptions, 0, 10)
	opts = append(opts,
		WithRegisterToolOperation(op.method, op.path),
		WithRegisterToolAnnotationsExtension(annotations),
		WithRegisterToolDocs(op.summary, op.description),
		// ボディ全体が binary の 2xx 応答と、JSON 内に binary フィールドを持つ 2xx 応答が
		// 同じ operation に混在することがある（#249）。フィールドの位置は常に登録する。
		// 書き換えは実際のレスポンスが JSON のときだけ行われる（attachTools）。
		WithRegisterToolBinaryFields(op.binaryFields),
		WithRegisterToolTruncated(op.inputSchemaTruncated, op.binaryFieldsTruncated),
	)
	if op.isBinaryResponse {
		opts = append(opts, WithRegisterToolMeta(map[string]any{
			"manifold": map[string]any{
				"binaryResponse": true,
			},
		}))
	} else if fields := op.resultFields(); fields != "" {
		opts = append(opts, WithRegisterToolResultFields(fields))
	}
	register.RegisterTool(baseToolName, description, op.inputSchema, toolFunc, opts...)
}

// responseResultFields は、spec のレスポンス定義から読んだ形（oastomcptool.ResponseShape の
// 戻り値）を、ツールが実際に返す JSON のフィールド一覧にする。配列のボディは wrapToolFunc が
// {"items": [...]} に包むので、形も同じように包む。形が分からなければ空文字列。
func responseResultFields(shape resultshape.Node, mediaType string, ok bool) string {
	if !ok {
		return ""
	}
	if _, wraps := wrapsJSONArray(mediaType); wraps && shape.Arrays > 0 {
		shape = resultshape.Node{Fields: []resultshape.Field{{Name: "items", Node: shape}}}
	}
	return shape.Describe(maxResultFieldsBytes)
}

// operationIDOrDerived returns the operation's operationId, or the
// "method_path" id the tool name is derived from when the spec omits it.
func operationIDOrDerived(operationID, method, path string) string {
	if operationID != "" {
		return operationID
	}
	return fmt.Sprintf(
		"%s_%s",
		strings.ToLower(method),
		strings.ReplaceAll(path, "/", "_"),
	)
}

// operationExcluder reports whether the operation is kept out of the
// catalog. It is given both the operationId (or the derived id for
// operations without one) and the tool name derived from it, so a
// tools.exclude pattern can be written either way ("deletePet" or
// "deletepet").
type operationExcluder func(operationID, toolName, method, path string) bool

// newOperationExcluder builds an operationExcluder from tools.exclude
// patterns (path.Match, case-sensitive). Excluded operations are logged at
// debug level so a missing tool can be traced back to the config.
func newOperationExcluder(ctx context.Context, patterns []string) operationExcluder {
	if len(patterns) == 0 {
		return func(string, string, string, string) bool { return false }
	}
	cfg := &config.ToolsConfig{Exclude: patterns}
	return func(operationID, toolName, method, path string) bool {
		if !cfg.Excluded(operationID) && !cfg.Excluded(toolName) {
			return false
		}
		slog.DebugContext(ctx, "operation excluded from catalog by tools.exclude",
			slog.String("operationId", operationID),
			slog.String("tool", toolName),
			slog.String("operation", fmt.Sprintf("%s %s", strings.ToUpper(method), path)),
		)
		return true
	}
}

// parseAnnotationsExtensionOrWarn parses the operation's x-mcp.annotations.
// A malformed extension is ignored with a warning, so the tool keeps its
// method-derived annotations instead of failing the whole catalog.
func parseAnnotationsExtensionOrWarn(
	ctx context.Context,
	extensions map[string]any,
	method, path string,
) AnnotationsExtension {
	ext, err := ParseAnnotationsExtension(extensions)
	if err != nil {
		slog.WarnContext(ctx, "invalid x-mcp.annotations; ignored",
			slog.String("operation", fmt.Sprintf("%s %s", strings.ToUpper(method), path)),
			slog.String("error", err.Error()),
		)
		return AnnotationsExtension{}
	}
	return ext
}

// toolNameForOperation returns the tool name derived from an operation's
// operationId (or the derived id for operations without one), before any
// tools.overrides rename.
func toolNameForOperation(operationID string) string {
	return strings.ToLower(strings.ReplaceAll(operationID, " ", "_"))
}
