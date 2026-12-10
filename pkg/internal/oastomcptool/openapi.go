package oastomcptool

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/gabriel-vasile/mimetype"
	"github.com/getkin/kin-openapi/openapi3"
	"github.com/n-creativesystem/go-packages/lib/trace"
	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/nonchan7720/manifold/pkg/internal/api"
	"github.com/nonchan7720/manifold/pkg/internal/client"
	"github.com/nonchan7720/manifold/pkg/internal/contexts"
)

type ToolFunc func(ctx context.Context, input map[string]any) (body []byte, contentType string, _ error)

func sanitize_path_parameter_value(param_value any, param_name string) (string, error) {
	if param_value == nil {
		return "", nil
	}

	value_str := fmt.Sprintf("%v", param_value)
	if value_str == "" {
		return "", nil
	}

	normalized_value := strings.ReplaceAll(value_str, "\\", "/")
	if strings.Contains(normalized_value, "/") {
		return "", fmt.Errorf("path parameter '%s' must not contain path separators", param_name)
	}

	// Simulates: any(part in {".", ".."} for part in PurePosixPath(normalized_value).parts)
	for part := range strings.SplitSeq(normalized_value, "/") {
		if part == "." || part == ".." {
			return "", fmt.Errorf(
				"path parameter '%s' cannot include '.' or '..' segments",
				param_name,
			)
		}
	}

	return url.PathEscape(value_str), nil
}

// FetchSpecBytes fetches spec bytes from a file path, an http(s) URL, or a
// configmap://<namespace>/<name>/<key> reference to a Kubernetes ConfigMap's data.
func FetchSpecBytes(ctx context.Context, specPath string) (_ []byte, rErr error) {
	ctx = trace.StartSpan(ctx, "oastomcptool/FetchSpecBytes")
	defer func() { trace.EndSpan(ctx, rErr) }()

	if strings.HasPrefix(specPath, "http://") || strings.HasPrefix(specPath, "https://") {
		client := client.HTTPClient()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, specPath, nil)
		if err != nil {
			return nil, err
		}
		r, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer r.Body.Close() //nolint: errcheck
		if r.StatusCode >= 400 {
			return nil, fmt.Errorf("HTTP error: %d %s", r.StatusCode, r.Status)
		}
		return io.ReadAll(r.Body)
	}
	if strings.HasPrefix(specPath, configMapSpecPrefix) {
		return fetchConfigMapSpecBytes(ctx, specPath)
	}
	if _, err := os.Stat(specPath); os.IsNotExist(err) {
		return nil, fmt.Errorf("OpenAPI spec not found at %s", specPath)
	}
	return os.ReadFile(specPath) //nolint: gosec
}

// newOpenAPI3Loader builds a loader with HTTP and file access enabled for resolving external $refs.
func newOpenAPI3Loader() *openapi3.Loader {
	loader := openapi3.NewLoader()
	loader.ReadFromURIFunc = openapi3.URIMapCache(
		openapi3.ReadFromURIs(openapi3.ReadFromHTTP(client.HTTPClient()), openapi3.ReadFromFile),
	)
	loader.IsExternalRefsAllowed = true
	return loader
}

// openAPI3SpecLocation builds the document location kin-openapi's loader
// needs to resolve relative external $refs for specPath.
func openAPI3SpecLocation(specPath string) (*url.URL, error) {
	if strings.HasPrefix(specPath, "http://") || strings.HasPrefix(specPath, "https://") {
		return url.Parse(specPath)
	}
	return &url.URL{Path: filepath.ToSlash(specPath)}, nil
}

// LoadOpenAPI3SpecFromData parses already-fetched raw as an OpenAPI 3.x
// spec, resolving relative external $refs against specPath.
func LoadOpenAPI3SpecFromData(raw []byte, specPath string) (*openapi3.T, error) {
	location, err := openAPI3SpecLocation(specPath)
	if err != nil {
		return nil, err
	}
	return newOpenAPI3Loader().LoadFromDataWithPath(raw, location)
}

// LoadOpenAPI3Spec fetches specPath and loads it as an OpenAPI 3.x spec with
// automatic $ref resolution.
func LoadOpenAPI3Spec(specPath string) (*openapi3.T, error) {
	raw, err := FetchSpecBytes(context.Background(), specPath)
	if err != nil {
		return nil, err
	}
	return LoadOpenAPI3SpecFromData(raw, specPath)
}

// GetBaseUrlFromOpenAPI3 extracts base URL from an OpenAPI 3.x typed spec.
func GetBaseUrlFromOpenAPI3(ctx context.Context, spec *openapi3.T, specPath string) string {
	if len(spec.Servers) > 0 { //nolint: nestif
		serverURL := spec.Servers[0].URL
		if strings.HasPrefix(serverURL, "/") && specPath != "" {
			if strings.HasPrefix(specPath, "http://") || strings.HasPrefix(specPath, "https://") {
				parsed, err := url.Parse(specPath)
				if err == nil {
					baseDomain := fmt.Sprintf("%s://%s", parsed.Scheme, parsed.Host)
					fullBaseURL := baseDomain + serverURL
					slog.InfoContext(ctx, fmt.Sprintf(
						"OpenAPI spec has relative server URL '%s'. Deriving base from spec_path: %s",
						serverURL,
						fullBaseURL,
					))
					return fullBaseURL
				}
			}
		}
		return serverURL
	}
	return deriveBaseUrlFromSpecPath(ctx, specPath)
}

func deriveBaseUrlFromSpecPath(ctx context.Context, spec_path string) string {
	if spec_path == "" {
		return ""
	}
	if !strings.HasPrefix(spec_path, "http://") && !strings.HasPrefix(spec_path, "https://") {
		return ""
	}
	for _, suffix := range []string{"/openapi.json", "/openapi.yaml", "/swagger.json", "/swagger.yaml"} {
		if strings.HasSuffix(spec_path, suffix) {
			base_url := spec_path[:len(spec_path)-len(suffix)]
			slog.InfoContext(
				ctx,
				fmt.Sprintf("No server info in OpenAPI spec. Using derived base URL: %s", base_url),
			)
			return base_url
		}
	}
	parts := strings.Split(spec_path, "/")
	last := parts[len(parts)-1]
	if strings.HasSuffix(last, ".json") || strings.HasSuffix(last, ".yaml") ||
		strings.HasSuffix(last, ".yml") {
		base_url := strings.Join(parts[:len(parts)-1], "/")
		slog.InfoContext(
			ctx,
			fmt.Sprintf("No server info in OpenAPI spec. Using derived base URL: %s", base_url),
		)
		return base_url
	}
	return ""
}

// schemaTypeStr returns the first type string from an openapi3.Types (which is []string).
func schemaTypeStr(t *openapi3.Types) string {
	if t == nil || len(*t) == 0 {
		return ""
	}
	return (*t)[0]
}

type formParameter struct {
	isFile       bool
	originalName string
	parameters   map[string]formParameter
	// discriminatorProperty は oneOf/anyOf に discriminator がある場合の判別子プロパティ名
	// （sanitizeParamName 適用後）。discriminator が無ければ空文字列。
	discriminatorProperty string
	// discriminatorBranches は判別子の値（文字列化したもの） -> そのブランチの formParameters。
	discriminatorBranches map[string]formParameters
}

type formParameters map[string]formParameter

type extractParameter struct {
	pathParams    []string
	queryParams   []string
	bodyParams    []string
	formParams    formParameters
	bodyFormParam formParameter
	isMultipart   bool
	paramNameMap  map[string]string // sanitized name -> original OpenAPI name
	// collectionFormats は Swagger 2.x の in: formData 配列の collectionFormat
	// （sanitized name -> csv / ssv / tsv / pipes / multi）。OpenAPI 3.x では使わない。
	collectionFormats map[string]string
}

// sanitizeParamName converts an OpenAPI parameter/property name into one that is
// safe to use as an MCP input schema property name. MCP does not allow "[" or "]"
// in property names, which commonly appear in array/nested query or form parameter
// names (e.g. "tag[]", "filter[status]").
func sanitizeParamName(name string) string {
	if !strings.ContainsAny(name, "[]") {
		return name
	}
	var b strings.Builder
	b.Grow(len(name))
	for _, r := range name {
		switch r {
		case '[':
			b.WriteByte('_')
		case ']':
			// drop
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// schemaIsBinary は format: binary（または binary 要素の array）かどうかを返す。
func schemaIsBinary(schema *openapi3.Schema) bool {
	if schema == nil {
		return false
	}
	if schema.Format == "binary" {
		return true
	}
	if schemaTypeStr(schema.Type) == "array" && schema.Items != nil && schema.Items.Value != nil {
		if schema.Items.Value.Format == "binary" {
			return true
		}
	}
	return false
}

// newFormParameter はフォームスキーマから formParameter を再帰的に構築する。
func newFormParameter(schema *openapi3.Schema) formParameter {
	return newFormParameterVisited(schema, newFormParamWalk())
}

// formParamWalk は newFormParameterVisited の状態。
type formParamWalk struct {
	*schemaWalk[*openapi3.Schema]
	// done は組み立て終えたスキーマの formParameter。共有参照（allOf で同じ定義を何度も参照する
	// spec など）を経路ごとに組み立て直さず使い回す。経路ごとに組み立てると作業が指数的に増え、
	// 公開スキーマ側（mergeAllOf は同じ定義を 1 度しか訪れない）より先に展開数の上限に達して、
	// 公開したフィールドが実行時の木に無い（ファイルとして扱われない）ことが起きる。
	// formParameter の map は組み立て後に書き換えないので、共有してよい。
	//
	// ただし、結果が経路に依存するもの（自身より上の祖先への循環参照で打ち切った部分を含むもの）
	// は使い回さない。別の位置で使うと、その位置の公開スキーマでは展開される部分が欠ける。
	done map[*openapi3.Schema]formParameter
	// depth は現在の経路にあるスキーマの深さ（ルートが 0）。
	depth map[*openapi3.Schema]int
	// low は、組み立て中の部分木で打ち切った循環参照の行き先のうち、最も浅い深さ。
	// 部分木のルートの深さ以上なら、その結果は経路に依存しない。展開数の上限で打ち切ったときは
	// -1（どの結果も使い回さない。上限に達したあとは展開しないので、組み立て直しても軽い）。
	low int
	// cached は done に保持している要素数（maxFormParamCachedEntries まで）。
	cached int
}

// maxFormParamCachedEntries は、1 回の newFormParameter が使い回すために保持する結果（done）の
// 要素数の上限。
//
// allOf / oneOf / anyOf / items は、子の formParameters を親へ書き写す。D<i> の allOf が D<i-1> を参照する
// 連鎖では、段ごとの結果がそれまでの段の要素をすべて持つので、全段の結果を保持すると、展開数の
// 上限（maxSchemaWalkNodes）の内側でも要素数が段数の二乗で増える。上限を超える結果は保持しない
// （結果そのものは欠けない。使い回せないぶん組み立て直すが、展開数の上限で作業量は抑えられる）。
// 保持する結果から参照される子孫の map も、この上限に含める（formParamWalk.remember を参照）。
const maxFormParamCachedEntries = 20 * maxSchemaWalkNodes

func newFormParamWalk() *formParamWalk {
	return &formParamWalk{
		schemaWalk: newSchemaWalk[*openapi3.Schema](),
		done:       map[*openapi3.Schema]formParameter{},
		depth:      map[*openapi3.Schema]int{},
		low:        math.MaxInt,
	}
}

// remember は、組み立て終えた schema の結果を、保持する要素数の上限に収まるときだけ done に残す。
// retained は、fp からたどれる map の要素のうち、まだ cached に数えていないもの（fp 自身の要素と、
// done に無い子孫の要素）の数。残したら、それらは数えたことになるので 0 を返す。残さなければ
// retained をそのまま返し、呼び出し元（親）が自分の分に足す。
func (w *formParamWalk) remember(schema *openapi3.Schema, fp formParameter, retained int) int {
	if w.cached+retained > maxFormParamCachedEntries {
		return retained
	}
	w.cached += retained
	w.done[schema] = fp
	return 0
}

// mergeFormParameterBranches は oneOf/anyOf の各ブランチを処理する。ブランチの formParameters は
// 常に merged（呼び出し元の fp.parameters）へ書き写し、discriminator が無い場合や
// ブランチの判別子の値を特定できない場合のフォールバックとして使えるようにする。加えて
// discriminator があれば、判別子プロパティの値（discriminatorConstValue が返す const 相当の値。
// mapping 優先、無ければブランチ側の enum 単一値）ごとにそのブランチの formParameters を
// discBranches に記録する。
func mergeFormParameterBranches(
	refs openapi3.SchemaRefs,
	visited *formParamWalk,
	discriminator *openapi3.Discriminator,
	merged formParameters,
) (isFile bool, discBranches map[string]formParameters, retained int) {
	for _, ref := range refs {
		if ref == nil || ref.Value == nil {
			continue
		}
		branch, branchRetained := buildFormParameter(ref.Value, visited)
		// ブランチの map は discBranches から参照されることがあり、その子孫は書き写した要素から
		// 参照される。多めに数える（書き写した分と重なる）が、上限を超えて保持することはない。
		retained += branchRetained
		maps.Copy(merged, branch.parameters)
		if branch.isFile {
			isFile = true
		}
		if discriminator == nil || discriminator.PropertyName == "" {
			continue
		}
		propRef, ok := ref.Value.Properties[discriminator.PropertyName]
		if !ok || propRef == nil || propRef.Value == nil {
			continue
		}
		key, ok := discriminatorConstValue(ref, propRef.Value, discriminator)
		if !ok {
			continue
		}
		if discBranches == nil {
			discBranches = map[string]formParameters{}
		}
		discBranches[fmt.Sprintf("%v", key)] = branch.parameters
	}
	return isFile, discBranches, retained
}

// newFormParameterVisited は newFormParameter の実体。
func newFormParameterVisited(schema *openapi3.Schema, visited *formParamWalk) formParameter {
	fp, _ := buildFormParameter(schema, visited)
	return fp
}

// buildFormParameter は schema の formParameter を組み立て、まだ cached に数えていない、保持される
// map の要素数（formParamWalk.remember を参照）とともに返す。visited（formParamWalk）は循環参照に
// よる無限再帰と、展開数の上限（maxSchemaWalkNodes）を見て、組み立て終えたスキーマの結果を
// 使い回す。循環で再訪したスキーマや上限を超えたスキーマでは、それ以上再帰せず、展開せずに
// 分かるファイルかどうかだけを持つ formParameter を返す（buildFormPropertySchemaVisited の浅い
// 表現と判定を揃える）。
func buildFormParameter(
	schema *openapi3.Schema,
	visited *formParamWalk,
) (fp formParameter, retained int) {
	fp = formParameter{parameters: formParameters{}}
	if schema == nil {
		return fp, 0
	}
	if done, ok := visited.done[schema]; ok {
		return done, 0
	}
	if d, onPath := visited.depth[schema]; onPath {
		// 循環参照: これ以上再帰しない
		visited.low = min(visited.low, d)
		fp.isFile = shallowFormSchema(schema).isFile
		return fp, 0
	}
	if !visited.enter(schema) {
		// 展開数の上限
		visited.low = -1
		fp.isFile = shallowFormSchema(schema).isFile
		return fp, 0
	}
	d := len(visited.depth)
	visited.depth[schema] = d
	outer := visited.low
	visited.low = math.MaxInt
	defer func() {
		visited.leave(schema)
		delete(visited.depth, schema)
		retained += len(fp.parameters)
		if visited.low >= d {
			retained = visited.remember(schema, fp, retained)
		}
		visited.low = min(outer, visited.low)
	}()

	fp.isFile = schemaIsBinary(schema)

	// allOf のブランチは、組み立てた結果を書き写す。ブランチの map は書き写したあと保持されない
	// が、その子孫は書き写した要素から参照されるので、ブランチの retained を足す（多めに数える）。
	for _, ref := range schema.AllOf {
		if ref == nil || ref.Value == nil {
			continue
		}
		branch, branchRetained := buildFormParameter(ref.Value, visited)
		retained += branchRetained
		maps.Copy(fp.parameters, branch.parameters)
		if branch.isFile {
			fp.isFile = true
		}
	}

	oneOfFile, oneOfBranches, oneOfRetained := mergeFormParameterBranches(
		schema.OneOf,
		visited,
		schema.Discriminator,
		fp.parameters,
	)
	anyOfFile, anyOfBranches, anyOfRetained := mergeFormParameterBranches(
		schema.AnyOf,
		visited,
		schema.Discriminator,
		fp.parameters,
	)
	retained += oneOfRetained + anyOfRetained
	if oneOfFile || anyOfFile {
		fp.isFile = true
	}
	switch {
	case oneOfBranches != nil:
		fp.discriminatorProperty = sanitizeParamName(schema.Discriminator.PropertyName)
		fp.discriminatorBranches = oneOfBranches
	case anyOfBranches != nil:
		fp.discriminatorProperty = sanitizeParamName(schema.Discriminator.PropertyName)
		fp.discriminatorBranches = anyOfBranches
	}

	// 配列スキーマは Properties を持たず Items にアイテムスキーマを持つ。アイテムが object
	// （report_form_inputs の各要素など）の場合、その properties / discriminator 情報を配列自身
	// の formParameter にマージし、writeMultipartValue が配列の各要素（map[string]any）を展開
	// する際に同じ formParameter を使い回せるようにする。
	if schema.Items != nil && schema.Items.Value != nil {
		items, itemsRetained := buildFormParameter(schema.Items.Value, visited)
		retained += itemsRetained
		maps.Copy(fp.parameters, items.parameters)
		if items.discriminatorProperty != "" {
			fp.discriminatorProperty = items.discriminatorProperty
			fp.discriminatorBranches = items.discriminatorBranches
		}
	}

	// 展開数に上限があるので、どのプロパティが展開されるかが走査順で変わらないよう名前順にたどる。
	for _, name := range slices.Sorted(maps.Keys(schema.Properties)) {
		if field := schema.Properties[name]; field != nil {
			child, childRetained := buildFormParameter(field.Value, visited)
			retained += childRetained
			child.originalName = name
			fp.parameters[sanitizeParamName(name)] = child
		}
	}
	return fp, retained
}

// mergeAllOf は allOf の各ブランチをマージした合成スキーマを返す。
// この関数がフラット化するのはトップレベル（および allOf ブランチ直下）の allOf のみで、
// マージ結果の Properties の値に含まれる allOf までは解決しない。そのため呼び出し元が
// 各プロパティを再帰的に処理する際は、階層ごとに mergeAllOf を呼び直す必要がある
// （buildFormPropertySchema がその例）。
//
// 結果は、自身の定義のあとに各ブランチのマージ結果を順に重ねたもの（ブランチを先行順に
// 展開した並び）と同じになる。
//   - Properties: 後に現れた定義が勝つ（ブランチの定義が自身の定義を上書きする）。同じスキーマが
//     何度も現れるときは、最後に現れた位置で数える。
//   - Required: 重複を除いて併合する。
//   - Type / Description / Format: 自身に無ければ、最初に値を持つスキーマのものを使う。
//
// kin-openapi の Loader は $ref をポインタ循環として解決するため、allOf のブランチが自己参照・
// 相互参照になっているスキーマが存在しうる。どのスキーマも 1 度しか訪れないので、循環でも
// 止まる。同じ定義を allOf で何度も参照する spec（D1 の allOf が D0 を 2 回参照し…）でも、
// ブランチごとのマージ結果を作らないので、作業と保持する量はたどれるスキーマの数に比例する
// （D<i> の allOf が D<i-1> を参照する連鎖でも、段数の二乗にならない）。
func mergeAllOf(prop *openapi3.Schema) *openapi3.Schema {
	merged := *prop
	merged.AllOf = nil

	var required []string
	requiredSeen := map[string]bool{}
	for _, s := range allOfPreorder(prop) {
		for _, name := range s.Required {
			if !requiredSeen[name] {
				requiredSeen[name] = true
				required = append(required, name)
			}
		}
		if merged.Type == nil || len(*merged.Type) == 0 {
			merged.Type = s.Type
		}
		if merged.Description == "" {
			merged.Description = s.Description
		}
		if merged.Format == "" {
			merged.Format = s.Format
		}
	}

	properties := openapi3.Schemas{}
	for _, s := range allOfLastPreorder(prop) {
		maps.Copy(properties, s.Properties)
	}

	merged.Properties = properties
	merged.Required = required

	return &merged
}

// allOfBranches は s の allOf のうち、値のあるブランチを返す。
func allOfBranches(s *openapi3.Schema) []*openapi3.Schema {
	branches := make([]*openapi3.Schema, 0, len(s.AllOf))
	for _, ref := range s.AllOf {
		if ref != nil && ref.Value != nil {
			branches = append(branches, ref.Value)
		}
	}
	return branches
}

// allOfPreorder は、root から allOf でたどれるスキーマを、先行順（自身、1 つ目のブランチとその先、
// 2 つ目のブランチ…）で最初に現れた位置の順に返す。
func allOfPreorder(root *openapi3.Schema) []*openapi3.Schema {
	var order []*openapi3.Schema
	seen := map[*openapi3.Schema]bool{}
	stack := []*openapi3.Schema{root}
	for len(stack) > 0 {
		s := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[s] {
			continue
		}
		seen[s] = true
		order = append(order, s)
		branches := allOfBranches(s)
		for _, b := range slices.Backward(branches) {
			stack = append(stack, b)
		}
	}
	return order
}

// allOfLastPreorder は、root から allOf でたどれるスキーマを、先行順に展開した並びで最後に
// 現れた位置の順に返す。展開した並びを逆にたどると「ブランチを逆順に、自身を最後に」の
// 後行順になるので、その順で最初に現れた位置を集めて逆にする（展開はしない）。
func allOfLastPreorder(root *openapi3.Schema) []*openapi3.Schema {
	type frame struct {
		s        *openapi3.Schema
		branches []*openapi3.Schema
	}
	var order []*openapi3.Schema
	seen := map[*openapi3.Schema]bool{root: true}
	stack := []frame{{s: root, branches: allOfBranches(root)}}
	for len(stack) > 0 {
		top := &stack[len(stack)-1]
		if n := len(top.branches); n > 0 {
			b := top.branches[n-1]
			top.branches = top.branches[:n-1]
			if !seen[b] {
				seen[b] = true
				stack = append(stack, frame{s: b, branches: allOfBranches(b)})
			}
			continue
		}
		order = append(order, top.s)
		stack = stack[:len(stack)-1]
	}
	slices.Reverse(order)
	return order
}

// fileInputHint は、ファイル入力フィールドが base64 文字列または URL（署名付き URL 等）の
// どちらでも受け付けることを MCP クライアント側の LLM が判断できるようにする案内文。
// 明示的に取得元を指定したい場合は {url:"..."} / {base64:"..."} / {text:"..."} /
// {content:...}（従来の自動判定）のいずれかのキーを持つオブジェクトも渡せることを併記する。
const fileInputHint = "Provide the file content as a base64-encoded string, or as a URL (e.g. a presigned URL) to download the file from. " +
	"For explicit control, an object may be passed instead with one of these keys: " +
	`{url:"..."} to download from a URL, {base64:"..."} for base64-encoded content, {text:"..."} for raw text content, ` +
	`or {content:...} for the legacy auto-detected base64/URL form; filename/contentType may be included alongside any of these.`

// binaryFieldMCPSchema builds the MCP input-schema fragment for a file-input field
// (format: binary). At runtime, writeMultipartFile/decodeFileContent accept either a
// bare string (a base64-encoded blob or a URL, auto-detected — see isFileURL) or an
// explicit {url, base64, text, content, filename, contentType} object (see
// writeMultipartFile's doc comment for the resolution priority). Previously the
// generated schema advertised only `type: "string"`, so an MCP client that validates
// tool input against the schema would reject the (fully supported) object form.
// Describing both accepted shapes via oneOf fixes that mismatch. Both openapi.go
// (buildFormPropertySchemaVisited) and swagger.go (BuildInputSchemaSwagger's
// `type: file` handling) use this so the two OpenAPI-version code paths stay in sync.
func binaryFieldMCPSchema(description string, metadata map[string]any) map[string]any {
	return map[string]any{
		"oneOf": []any{
			map[string]any{
				"type":        "string",
				"description": "Base64-encoded file content, or a URL (e.g. a presigned URL) to download the file from.",
			},
			map[string]any{
				"type":        "object",
				"description": "Explicit file source; provide exactly one of url/base64/text/content.",
				"properties": map[string]any{
					"url": map[string]any{
						"type":        "string",
						"description": "URL to download the file content from.",
					},
					"base64": map[string]any{
						"type":        "string",
						"description": "Base64-encoded file content.",
					},
					"text": map[string]any{
						"type":        "string",
						"description": "Raw (non-base64-encoded) text file content.",
					},
					"content": map[string]any{
						"type":        "string",
						"description": "Legacy auto-detected base64 or URL content.",
					},
					"filename": map[string]any{
						"type":        "string",
						"description": "Filename to use for the upload.",
					},
					"contentType": map[string]any{
						"type":        "string",
						"description": "MIME content type to use for the upload.",
					},
				},
			},
		},
		"description": description,
		"_meta":       metadata,
	}
}

// formPropertyDescription は prop の説明（x-mcp.description があればそちら）を返す。
func formPropertyDescription(prop *openapi3.Schema) string {
	desc := prop.Description
	if ext := prop.Extensions; ext != nil {
		if x, ok := ext["x-mcp"].(map[string]any); ok && x != nil {
			if v, ok := x["description"].(string); ok {
				desc = v
			}
		}
	}
	return desc
}

// formFileMetadata は、ファイル入力のフィールドに付ける _meta を返す。
func formFileMetadata(isFile bool) map[string]any {
	metadata := map[string]any{}
	if isFile {
		metadata["manifold"] = map[string]any{
			"file":          true,
			"fileInputHint": fileInputHint,
		}
	}
	return metadata
}

// shallowSchema は、スキーマの子（プロパティ・items）を展開せずに分かること。
type shallowSchema struct {
	// typ は宣言された型。宣言が無く、手がかりも無ければ空（型の制約を付けない）。
	typ    string
	format string
	isFile bool
}

// shallowFormSchema は、循環参照や展開数の上限で展開できないスキーマについて、子を展開せずに
// 型・format・ファイルかどうかを求める。allOf は入れ子までたどり、mergeAllOf と同じく、
// 自身に無い型・format を最初に宣言したブランチ（深さ優先）から取る。allOf をたどるときは
// 同じスキーマを 1 度しか見ない（循環参照や、同じ定義を何度も参照する spec に備える）。
func shallowFormSchema(s *openapi3.Schema) shallowSchema {
	var out shallowSchema
	var hasProps, hasItems, hasAlternatives bool
	seen := map[*openapi3.Schema]bool{}
	var walk func(*openapi3.Schema)
	walk = func(s *openapi3.Schema) {
		if s == nil || seen[s] || len(seen) >= maxSchemaWalkNodes {
			return
		}
		seen[s] = true
		if out.typ == "" {
			out.typ = schemaTypeStr(s.Type)
		}
		if out.format == "" {
			out.format = s.Format
		}
		if schemaIsBinary(s) {
			out.isFile = true
		}
		hasProps = hasProps || len(s.Properties) > 0
		hasItems = hasItems || s.Items != nil
		hasAlternatives = hasAlternatives || len(s.OneOf) > 0 || len(s.AnyOf) > 0
		for _, ref := range s.AllOf {
			if ref != nil {
				walk(ref.Value)
			}
		}
	}
	walk(s)
	if out.format == "binary" {
		out.isFile = true
	}
	if out.typ == "" {
		switch {
		case hasItems:
			out.typ = "array"
		case hasProps:
			out.typ = "object"
		case hasAlternatives:
			// oneOf/anyOf の分岐は展開しないので、根拠の無い型の制約は付けない
		default:
			// buildFormPropertySchemaVisited が型の無い葉を string にするのと揃える
			out.typ = "string"
		}
	}
	return out
}

// shallowFormPropertySchema は、展開できないスキーマ（循環参照・展開数の上限）の浅い表現。
// 子は展開しないが、葉の型・enum・ファイル入力であることは保つ（上限に達しただけの
// string のフィールドを object と宣言すると、正しい入力がスキーマに合わなくなる）。
func shallowFormPropertySchema(prop *openapi3.Schema) map[string]any {
	info := shallowFormSchema(prop)
	desc := formPropertyDescription(prop)
	metadata := formFileMetadata(info.isFile)
	if info.format == "binary" {
		return binaryFieldMCPSchema(desc, metadata)
	}
	result := map[string]any{
		"description": desc,
		"_meta":       metadata,
	}
	if info.typ != "" {
		result["type"] = info.typ
	}
	if len(prop.Enum) > 0 {
		result["enum"] = prop.Enum
	}
	return result
}

// buildFormPropertySchema はフォームプロパティを MCP input schema のプロパティへ再帰変換する。
func buildFormPropertySchema(prop *openapi3.Schema) map[string]any {
	return buildFormPropertySchemaVisited(prop, newSchemaWalk[*openapi3.Schema]())
}

// buildFormPropertySchemaVisited は buildFormPropertySchema の実体。
//
// visited（schemaWalk）は、自己参照・相互参照スキーマ（kin-openapi の Loader は $ref をポインタ
// 循環として解決するため実際に発生しうる）による無限再帰と、展開数の上限（maxSchemaWalkNodes）を
// 見る。循環で再訪したスキーマや上限を超えたスキーマでは、それ以上再帰せず浅いオブジェクト表現を返す。
//
// format: binary のリーフには、ネストの深さに関わらず binaryFieldMCPSchema によるファイル用
// スキーマ（oneOf + _meta.manifold）を付与する。writeMultipartValue / writeURLEncodedValue が
// ネストした object/array をブラケット記法のフィールド名へ再帰的に展開するため、multipart では
// ネスト配下の binary も writeMultipartFile で実際に解決される。
func buildFormPropertySchemaVisited( //nolint: gocyclo
	prop *openapi3.Schema,
	visited *schemaWalk[*openapi3.Schema],
) map[string]any {
	if prop == nil {
		return map[string]any{"type": "string", "description": "", "_meta": map[string]any{}}
	}
	if !visited.enter(prop) {
		// 循環参照か展開数の上限: これ以上再帰しない
		return shallowFormPropertySchema(prop)
	}
	defer visited.leave(prop)

	if len(prop.AllOf) > 0 {
		prop = mergeAllOf(prop)
	}

	desc := formPropertyDescription(prop)
	metadata := formFileMetadata(schemaIsBinary(prop))

	if prop.Format == "binary" {
		return binaryFieldMCPSchema(desc, metadata)
	}

	// prop.Properties が非空のスキーマは、局所的な oneOf/anyOf（required/not による排他制約
	// など）を型の分岐として扱わない。ここで oneOf/anyOf を無視して通常の object 組み立てに
	// 進まないと、properties が丸ごと捨てられて意味のない oneOf に化けてしまう。
	if len(prop.Properties) == 0 {
		if len(prop.OneOf) > 0 {
			return buildFormPropOneOf(prop.OneOf, visited, desc, metadata, prop.Discriminator)
		}
		if len(prop.AnyOf) > 0 {
			return buildFormAnyOf(prop.AnyOf, visited, desc, metadata, prop.Discriminator)
		}
	}

	propType := schemaTypeStr(prop.Type)
	if propType == "" {
		if len(prop.Properties) > 0 {
			propType = "object"
		} else {
			propType = "string"
		}
	}

	result := map[string]any{
		"type":        propType,
		"description": desc,
		"_meta":       metadata,
	}
	if len(prop.Enum) > 0 {
		result["enum"] = prop.Enum
	}

	if propType == "object" && len(prop.Properties) > 0 {
		properties := map[string]any{}
		// 展開数に上限があるので、どのプロパティが展開されるかが走査順で変わらないよう名前順にたどる。
		for _, propName := range slices.Sorted(maps.Keys(prop.Properties)) {
			propRef := prop.Properties[propName]
			if propRef == nil || propRef.Value == nil {
				continue
			}
			// プロパティ名は sanitizeParamName で MCP スキーマ上安全な名前に変換する
			// （トップレベルのフォームパラメータと同じ規約）。元の名前への復元は
			// writeMultipartValue/writeURLEncodedValue が formParameter.parameters
			// （newFormParameterVisited が同じ規則で構築する originalName）を使って行う。
			properties[sanitizeParamName(propName)] = buildFormPropertySchemaVisited(
				propRef.Value,
				visited,
			)
		}
		result["properties"] = properties

		required := []string{}
		for _, r := range prop.Required {
			if _, ok := prop.Properties[r]; ok {
				required = append(required, sanitizeParamName(r))
			}
		}
		result["required"] = required
	}

	if propType == "array" && prop.Items != nil && prop.Items.Value != nil {
		result["items"] = buildFormPropertySchemaVisited(prop.Items.Value, visited)
	}

	return result
}

func buildFormPropOneOf(
	oneOf openapi3.SchemaRefs,
	visited *schemaWalk[*openapi3.Schema],
	desc string,
	metadata map[string]any,
	discriminator *openapi3.Discriminator,
) map[string]any {
	return buildFormPropBranches(oneOf, visited, desc, metadata, discriminator, "oneOf")
}

func buildFormAnyOf(
	anyOf openapi3.SchemaRefs,
	visited *schemaWalk[*openapi3.Schema],
	desc string,
	metadata map[string]any,
	discriminator *openapi3.Discriminator,
) map[string]any {
	return buildFormPropBranches(anyOf, visited, desc, metadata, discriminator, "anyOf")
}

// buildFormPropBranches は oneOf/anyOf ブランチ群を組み立てる。ブランチごとに description・
// properties・enum が異なりうるため、マージはせず常に keyword（oneOf/anyOf）を出力し、
// discriminator があればブランチごとに applyDiscriminatorConst で const を付与する。
// 全ブランチが object と判定できる場合のみ、結果に補助的な "type": "object" を付ける
// （MCP クライアントは oneOf を展開しないため properties が見えなくなるとの誤解を避ける
// 目的の付与であり、oneOf 自体の削除は行わない）。
func buildFormPropBranches(
	refs openapi3.SchemaRefs,
	visited *schemaWalk[*openapi3.Schema],
	desc string,
	metadata map[string]any,
	discriminator *openapi3.Discriminator,
	keyword string,
) map[string]any {
	branches := []any{}
	for _, ref := range refs {
		if ref == nil || ref.Value == nil {
			continue
		}
		branch := buildFormPropertySchemaVisited(ref.Value, visited)
		applyDiscriminatorConst(branch, ref, discriminator)
		branches = append(branches, branch)
	}

	result := map[string]any{
		keyword:       branches,
		"description": desc,
		"_meta":       metadata,
	}
	if allBranchesObject(branches) {
		result["type"] = "object"
	}
	return result
}

// allBranchesObject は oneOf/anyOf の全ブランチが object と判定できるかを返す。
// 各ブランチの判定は buildFormPropertySchemaVisited がプロパティ有無から type を
// 補完した結果（branch["type"]）に委ねる。string 等が混在する場合は false。
func allBranchesObject(branches []any) bool {
	if len(branches) == 0 {
		return false
	}
	for _, b := range branches {
		branch, ok := b.(map[string]any)
		if !ok || branch["type"] != "object" {
			return false
		}
	}
	return true
}

// applyDiscriminatorConst は discriminator.PropertyName が指すブランチのプロパティに
// const を付与する。mapping があればそのブランチの $ref と一致するキーを const にし、
// 一致しなければ（mapping が無い場合も含め）ブランチ側の enum が単一値ならそれを const にする。
func applyDiscriminatorConst(
	branch map[string]any,
	ref *openapi3.SchemaRef,
	discriminator *openapi3.Discriminator,
) {
	if discriminator == nil || discriminator.PropertyName == "" || ref == nil || ref.Value == nil {
		return
	}
	propRef, ok := ref.Value.Properties[discriminator.PropertyName]
	if !ok || propRef == nil || propRef.Value == nil {
		return
	}
	properties, ok := branch["properties"].(map[string]any)
	if !ok {
		return
	}
	target, ok := properties[sanitizeParamName(discriminator.PropertyName)].(map[string]any)
	if !ok {
		return
	}
	constValue, ok := discriminatorConstValue(ref, propRef.Value, discriminator)
	if !ok {
		return
	}
	target["const"] = constValue
}

// discriminatorConstValue は const に使う値を決める。mapping が優先で、
// 一致するキーが無ければブランチの enum が単一値の場合のみそれを使う。
func discriminatorConstValue(
	ref *openapi3.SchemaRef,
	propSchema *openapi3.Schema,
	discriminator *openapi3.Discriminator,
) (any, bool) {
	for key, mapped := range discriminator.Mapping {
		if mapped.Ref != "" && mapped.Ref == ref.Ref {
			return key, true
		}
	}
	if len(propSchema.Enum) == 1 {
		return propSchema.Enum[0], true
	}
	return nil, false
}

// extractParameters は、OpenAPI 3.x のオペレーションからパラメータ名を取り出す。
func extractParameters(operation *openapi3.Operation) extractParameter {
	var (
		pathParams    = []string{}
		queryParams   = []string{}
		bodyParams    = []string{}
		formParams    = formParameters{}
		bodyFormParam formParameter
		isMultipart   = false
		paramNameMap  = map[string]string{}
	)

	for _, paramRef := range operation.Parameters {
		p := paramRef.Value
		name := sanitizeParamName(p.Name)
		paramNameMap[name] = p.Name
		switch p.In {
		case "path":
			pathParams = append(pathParams, name)
		case "query":
			queryParams = append(queryParams, name)
		case "body":
			bodyParams = append(bodyParams, name)
		}
	}

	if operation.RequestBody != nil && operation.RequestBody.Value != nil {
		content := operation.RequestBody.Value.Content
		switch {
		case content["application/json"] != nil:
			bodyParams = append(bodyParams, "body")
			mt := content["application/json"]
			if mt.Schema != nil && mt.Schema.Value != nil {
				bodyFormParam = newFormParameter(mt.Schema.Value)
			}
		case content["application/x-www-form-urlencoded"] != nil:
			mt := content["application/x-www-form-urlencoded"]
			if mt.Schema != nil && mt.Schema.Value != nil {
				formParams = newFormParameter(mt.Schema.Value).parameters
			}
		case content["multipart/form-data"] != nil:
			isMultipart = true
			mt := content["multipart/form-data"]
			if mt.Schema != nil && mt.Schema.Value != nil {
				formParams = newFormParameter(mt.Schema.Value).parameters
			}
		}
	}
	return extractParameter{
		pathParams:    pathParams,
		queryParams:   queryParams,
		bodyParams:    bodyParams,
		formParams:    formParams,
		bodyFormParam: bodyFormParam,
		isMultipart:   isMultipart,
		paramNameMap:  paramNameMap,
	}
}

// describe_schema_fields_openapi recursively builds a human-readable field summary from an
// OpenAPI 3.x schema. Since Loader auto-resolves $refs, propRef.Value is always populated.
func describe_schema_fields_openapi(schema *openapi3.Schema) string {
	return describeSchemaFieldsOpenapiVisited(schema, newSchemaWalk[*openapi3.Schema]())
}

// describeSchemaFieldsOpenapiVisited は describe_schema_fields_openapi の実体。visited
// （schemaWalk）は、自己参照・相互参照スキーマ（kin-openapi の Loader は $ref をポインタ循環として
// 解決するため実際に発生しうる）による無限再帰と、展開数の上限（maxSchemaWalkNodes）を見る。
// 循環で再訪したスキーマや上限を超えたスキーマでは空文字列を返し、それ以上再帰しない。
func describeSchemaFieldsOpenapiVisited(
	schema *openapi3.Schema,
	visited *schemaWalk[*openapi3.Schema],
) string {
	if schema == nil || !visited.enter(schema) {
		return ""
	}
	defer visited.leave(schema)

	return describeSchemaFields(newOpenapiFieldsView(schema, visited))
}

// openapiFieldsView は OpenAPI 3.x のスキーマを schemaFieldsView として見せるアダプタ。
// 子スキーマは allOf をマージしてから返し、再帰は visited を共有する
// describeSchemaFieldsOpenapiVisited を通す。
type openapiFieldsView struct {
	schema  *openapi3.Schema
	visited *schemaWalk[*openapi3.Schema]
}

// newOpenapiFieldsView は schema の allOf をマージしてからビューにする。
func newOpenapiFieldsView(
	schema *openapi3.Schema,
	visited *schemaWalk[*openapi3.Schema],
) openapiFieldsView {
	if len(schema.AllOf) > 0 {
		schema = mergeAllOf(schema)
	}
	return openapiFieldsView{schema: schema, visited: visited}
}

func (v openapiFieldsView) propertyNames() []string {
	return slices.Collect(maps.Keys(v.schema.Properties))
}

func (v openapiFieldsView) required() []string { return v.schema.Required }

func (v openapiFieldsView) property(name string) (schemaFieldsView, bool) {
	return v.child(v.schema.Properties[name])
}

func (v openapiFieldsView) items() (schemaFieldsView, bool) { return v.child(v.schema.Items) }

func (v openapiFieldsView) child(ref *openapi3.SchemaRef) (schemaFieldsView, bool) {
	if ref == nil || ref.Value == nil {
		return nil, false
	}
	return newOpenapiFieldsView(ref.Value, v.visited), true
}

func (v openapiFieldsView) schemaType() *openapi3.Types { return v.schema.Type }

func (v openapiFieldsView) description() string { return v.schema.Description }

func (v openapiFieldsView) describeNested() string {
	return describeSchemaFieldsOpenapiVisited(v.schema, v.visited)
}

func (v openapiFieldsView) spend() bool { return v.visited.spend() }

// schemaFieldsView は describeSchemaFields が読むスキーマの中立なビュー。OpenAPI 3.x と
// Swagger 2.x ではスキーマの型・$ref の解決方法・allOf の扱いが異なるため、その差を
// アダプタ（openapiFieldsView / swaggerFieldsView）に閉じ込め、要約の組み立ては 1 つにする。
type schemaFieldsView interface {
	// propertyNames はプロパティ名を返す（順不同）。
	propertyNames() []string
	required() []string
	// property は name のプロパティを解決済みのビューで返す。解決できなければ false。
	property(name string) (schemaFieldsView, bool)
	// items は配列要素のスキーマを解決済みのビューで返す。無い・解決できなければ false。
	items() (schemaFieldsView, bool)
	schemaType() *openapi3.Types
	description() string
	// describeNested はこのスキーマのフィールド要約を再帰的に作る。循環参照で再訪した
	// スキーマなど、要約できない場合は空文字列を返す。
	describeNested() string
	// spend は展開上限（maxSchemaWalkNodes）から 1 つ使う。上限に達していれば false。
	spend() bool
}

// describeSchemaFields は schema のプロパティを名前順に並べ、"; " 区切りのフィールド要約を
// 作る。プロパティが無ければ空文字列を返す。
func describeSchemaFields(schema schemaFieldsView) string {
	fieldNames := schema.propertyNames()
	if len(fieldNames) == 0 {
		return ""
	}

	localRequired := map[string]bool{}
	for _, r := range schema.required() {
		localRequired[r] = true
	}

	// Sort field names for deterministic output
	slices.Sort(fieldNames)

	parts := make([]string, 0, len(fieldNames))
	for _, name := range fieldNames {
		// 葉のフィールドも展開上限に数える。同じ定義を多くの位置から参照する spec で、要約の
		// 文字列そのものが掛け算で大きくならないようにする。上限に達したら残りは載せない。
		if !schema.spend() {
			break
		}
		prop, ok := schema.property(name)
		if !ok {
			continue
		}
		parts = append(parts, describeSchemaField(name, prop, localRequired[name]))
	}

	return strings.Join(parts, "; ")
}

// describeSchemaField は 1 つのプロパティの要約を作る。オブジェクトとオブジェクトの配列は、
// 子の要約が得られればそれを入れ子で添える。
func describeSchemaField(name string, prop schemaFieldsView, required bool) string {
	typ := schemaTypeStr(prop.schemaType())
	if typ == "" {
		if len(prop.propertyNames()) > 0 {
			typ = "object"
		} else {
			typ = "string"
		}
	}
	meta := typ
	if required {
		meta += ", required"
	}
	fieldDesc := ""
	if desc := prop.description(); desc != "" {
		fieldDesc = ": " + desc
	}

	if typ == "object" {
		if nested := prop.describeNested(); nested != "" {
			return fmt.Sprintf("%s (%s)%s -> {%s}", name, meta, fieldDesc, nested)
		}
	}

	if typ == "array" { //nolint: nestif
		if itemSchema, ok := prop.items(); ok {
			itemType := schemaTypeStr(itemSchema.schemaType())
			if itemType == "" {
				itemType = "object"
			}
			if itemType == "object" {
				if nested := itemSchema.describeNested(); nested != "" {
					arrayMeta := "array of object"
					if required {
						arrayMeta += ", required"
					}
					return fmt.Sprintf("%s (%s)%s -> [{%s}]", name, arrayMeta, fieldDesc, nested)
				}
			}
			meta = "array of " + itemType
			if required {
				meta += ", required"
			}
		}
	}

	return fmt.Sprintf("%s (%s)%s", name, meta, fieldDesc)
}

// build_body_description_openapi constructs a detailed description for an OpenAPI 3.x requestBody.
func build_body_description_openapi(base_desc string, schema *openapi3.Schema) string {
	if base_desc == "" {
		base_desc = "Request body"
	}
	fields := describe_schema_fields_openapi(schema)
	if fields == "" {
		return base_desc + ". Pass a JSON object."
	}
	return fmt.Sprintf("%s. JSON object with fields: {%s}", base_desc, fields)
}

// BuildInputSchema builds MCP input schema from an OpenAPI 3.x operation.
func BuildInputSchema(operation *openapi3.Operation) map[string]any { //nolint: gocyclo
	properties := map[string]any{}
	required := []string{}
	// ボディのプロパティは 1 つの展開上限（maxSchemaWalkNodes）を共有する。プロパティごとに
	// 上限を数え直すと、同じ定義を参照するプロパティが多い spec で作業が掛け算で増える。
	walk := newSchemaWalk[*openapi3.Schema]()

	for _, paramRef := range operation.Parameters {
		p := paramRef.Value
		paramType := "string"
		if p.Schema != nil && p.Schema.Value != nil {
			if t := schemaTypeStr(p.Schema.Value.Type); t != "" {
				paramType = t
			}
		}
		name := sanitizeParamName(p.Name)
		properties[name] = map[string]any{
			"type":        paramType,
			"description": p.Description,
		}
		if p.Required {
			required = append(required, name)
		}
	}

	if operation.RequestBody != nil && operation.RequestBody.Value != nil { //nolint: nestif
		rb := operation.RequestBody.Value
		baseDesc := rb.Description
		if baseDesc == "" {
			baseDesc = "Request body"
		}
		content := rb.Content

		if mt := content["application/json"]; mt != nil && mt.Schema != nil &&
			mt.Schema.Value != nil {
			schema := mt.Schema.Value
			if len(schema.AllOf) > 0 {
				schema = mergeAllOf(schema)
			}
			schemaRequired := map[string]bool{}
			for _, r := range schema.Required {
				schemaRequired[r] = true
			}
			bodyProps := map[string]any{}
			bodyRequired := []string{}
			for _, propName := range slices.Sorted(maps.Keys(schema.Properties)) {
				propRef := schema.Properties[propName]
				if propRef == nil || propRef.Value == nil {
					continue
				}
				name := sanitizeParamName(propName)
				bodyProps[name] = buildFormPropertySchemaVisited(propRef.Value, walk)
				if schemaRequired[propName] {
					bodyRequired = append(bodyRequired, name)
				}
			}
			// map 走査順は不定なので、出力を安定させるためソートする。
			slices.Sort(bodyRequired)
			properties["body"] = map[string]any{
				"type":        "object",
				"description": build_body_description_openapi(baseDesc, schema),
				"properties":  bodyProps,
				"required":    bodyRequired, // JSON ボディ直下の required（form 系の扱いに合わせる）
			}
			if rb.Required {
				required = append(required, "body")
			}
		} else {
			// Form content types: each schema property becomes a top-level input field.
			var formSchema *openapi3.Schema
			if mt := content["application/x-www-form-urlencoded"]; mt != nil && mt.Schema != nil &&
				mt.Schema.Value != nil {
				formSchema = mt.Schema.Value
			} else if mt := content["multipart/form-data"]; mt != nil && mt.Schema != nil &&
				mt.Schema.Value != nil {
				formSchema = mt.Schema.Value
			}
			if formSchema != nil {
				if len(formSchema.AllOf) > 0 {
					formSchema = mergeAllOf(formSchema)
				}
				schemaRequired := map[string]bool{}
				for _, r := range formSchema.Required {
					schemaRequired[r] = true
				}
				formRequired := []string{}
				for _, propName := range slices.Sorted(maps.Keys(formSchema.Properties)) {
					propRef := formSchema.Properties[propName]
					if propRef == nil || propRef.Value == nil {
						continue
					}
					name := sanitizeParamName(propName)
					properties[name] = buildFormPropertySchemaVisited(propRef.Value, walk)
					if schemaRequired[propName] {
						formRequired = append(formRequired, name)
					}
				}
				// map 走査由来の部分だけソートし、パラメータ由来の並び（spec の宣言順）は保つ
				slices.Sort(formRequired)
				required = append(required, formRequired...)
			}
		}
	}

	return map[string]any{
		"type":       "object",
		"properties": properties,
		"required":   required,
	}
}

func ResponseIsBinary(operation *openapi3.Operation) bool {
	if operation.Responses == nil {
		return false
	}
	respMap := operation.Responses.Map()
	for status, field := range respMap {
		statusInt, _ := strconv.ParseInt(status, 10, 64)
		if status == "200" || (statusInt > 199 && statusInt < 300) {
			if field.Value == nil {
				continue
			}
			resp := field.Value
			for _, mediaType := range resp.Content {
				schema := mediaType.Schema
				if schema == nil {
					continue
				}
				value := schema.Value
				if value == nil {
					continue
				}
				if schemaIsBinary(value) {
					return true
				}
			}
		}
	}
	return false
}

var quoteEscaper = strings.NewReplacer("\\", "\\\\", `"`, `\"`)

// decodeFileContent はファイル内容を bytes に変換する。base64 として解釈できない文字列は raw bytes として扱う。
// サイズ判定は「実際に使われる表現」のバイト数（base64 ならデコード後、raw テキストならそのままの
// 長さ）に対して maxSize（バイト）を適用する。ただし base64 デコード自体を試みる前に、maxSize を
// base64 化した場合にあり得る最大長（およそ 4/3 倍＋パディング余裕）を超える入力は、無駄な
// デコード処理・アロケーションを避けるため粗く弾く。
func decodeFileContent(v any, maxSize int64) ([]byte, error) {
	switch value := v.(type) {
	case []byte:
		if int64(len(value)) > maxSize {
			return nil, fmt.Errorf(
				"file size %d bytes exceeds the maximum allowed size of %d bytes",
				len(value),
				maxSize,
			)
		}
		return value, nil
	case string:
		if maxBase64Len := maxSize*4/3 + 4; int64(len(value)) > maxBase64Len {
			return nil, fmt.Errorf(
				"file size %d bytes exceeds the maximum allowed size of %d bytes",
				len(value),
				maxSize,
			)
		}
		if decoded, err := base64.StdEncoding.DecodeString(value); err == nil {
			if int64(len(decoded)) > maxSize {
				return nil, fmt.Errorf(
					"file size %d bytes exceeds the maximum allowed size of %d bytes",
					len(decoded),
					maxSize,
				)
			}
			return decoded, nil
		}
		if int64(len(value)) > maxSize {
			return nil, fmt.Errorf(
				"file size %d bytes exceeds the maximum allowed size of %d bytes",
				len(value),
				maxSize,
			)
		}
		return []byte(value), nil
	default:
		return nil, fmt.Errorf("unsupported file content type %T", v)
	}
}

// fileFetchMaxRedirects は fetchFileFromURL がたどるリダイレクトの最大ホップ数。
const fileFetchMaxRedirects = 10

// checkFileFetchURL は config.FileFetchConfig に基づき URL のスキームと AllowedHosts / DeniedHosts を
// 検証する。接続先 IP による拒否（ループバック等の常時遮断、プライベートレンジ、DeniedCIDRs）は
// client.NewCallerURLClient の dialer が担うためここでは扱わない（isHostAllowed も参照）。
func checkFileFetchURL(cfg config.FileFetchConfig, u *url.URL) error {
	switch u.Scheme {
	case "https":
		// 常に許可
	case "http":
		if !cfg.AllowLocal {
			return fmt.Errorf(
				"http:// URLs are not allowed (enable fileFetch.allowLocal for local testing)",
			)
		}
	default:
		return fmt.Errorf("unsupported URL scheme %q: only http/https are allowed", u.Scheme)
	}
	if len(cfg.AllowedHosts) > 0 && !isHostAllowed(cfg.AllowedHosts, u) {
		return fmt.Errorf("host %q is not in the allowed hosts list", u.Host)
	}
	if len(cfg.DeniedHosts) > 0 && isHostAllowed(cfg.DeniedHosts, u) {
		return fmt.Errorf("host %q is in the denied hosts list", u.Host)
	}
	return nil
}

// isHostAllowed は URL のホストが allowed リストに含まれるかを判定する。
// ホスト名単体（ポート無し）とポート付きホストの両方で一致を試みる。
// DNS ホスト名は大文字小文字を区別しないため、比較は case-insensitive で行う。
func isHostAllowed(allowed []string, u *url.URL) bool {
	hostname := u.Hostname()
	hostWithPort := u.Host
	for _, h := range allowed {
		if strings.EqualFold(h, hostname) || strings.EqualFold(h, hostWithPort) {
			return true
		}
	}
	return false
}

// fileTooLargeError は取得/デコードしたファイルが MaxSize を超えた場合のエラー。
type fileTooLargeError struct {
	max int64
}

func (e *fileTooLargeError) Error() string {
	return fmt.Sprintf("file exceeds the maximum allowed size of %d bytes", e.max)
}

// limitedReadCloser は、読み出しバイト数が max を超えようとした時点でエラーを返す io.ReadCloser。
// Content-Length が不明なストリーミング応答（chunked 等）でもサイズ上限を強制するために使う。
// 内部では io.LimitReader(rc, max+1) に読み出しを委譲する（max を 1 バイト超えた時点で
// 検知できるよう、上限+1 バイトまでは素通しで読ませる）。呼び出し側で自前のスライス切り詰めは行わない。
type limitedReadCloser struct {
	r   io.Reader // io.LimitReader(rc, max+1)
	c   io.Closer
	max int64
	n   int64
}

func newLimitedReadCloser(rc io.ReadCloser, maxSize int64) *limitedReadCloser {
	return &limitedReadCloser{r: io.LimitReader(rc, maxSize+1), c: rc, max: maxSize}
}

func (l *limitedReadCloser) Read(p []byte) (int, error) {
	n, err := l.r.Read(p)
	l.n += int64(n)
	if l.n > l.max {
		return n, &fileTooLargeError{max: l.max}
	}
	return n, err
}

func (l *limitedReadCloser) Close() error {
	return l.c.Close()
}

// fetchFileFromURL は署名付き URL などからファイルを取得し、ボディをストリームとして返す。
// 戻り値: body, URLパス末尾のファイル名（無ければ空）, レスポンスの Content-Type
//
// パッケージレベルの FileFetchConfig（SetFileFetchConfig で設定）に従い、SSRF 対策として
// 既定では http スキームを拒否し、接続先 IP を client.NewCallerURLClient の dialer で検査する:
// ループバック・リンクローカル（クラウドメタデータ）・未指定・マルチキャストは常に拒否、
// RFC1918 等のプライベートレンジは SKIP_SECURE_CLIENT が真でない限り拒否、DeniedCIDRs は常に拒否。
// AllowedHosts / DeniedHosts はリクエスト前とリダイレクト各ホップで検証する。レスポンスボディは
// MaxSize でサイズ上限を課す。
var (
	// HTTPClient は呼び出しのたびに新しいコネクションプールを作るため、AllowLocal 用に
	// 1度だけ生成して Transport を使い回す。AllowLocal=false 用のクライアントは
	// SetFileFetchConfig が DeniedCIDRs を組み込んで構築する（getFileFetchClient）。
	sharedLocalFileFetchClient = sync.OnceValue(client.HTTPClient)
)

func fetchFileFromURL(ctx context.Context, rawURL string) (io.ReadCloser, string, string, error) {
	cfg := getFileFetchConfig()

	parsed, err := url.Parse(rawURL)
	if err != nil {
		return nil, "", "", fmt.Errorf("invalid file URL: %w", err)
	}
	if err := checkFileFetchURL(cfg, parsed); err != nil {
		return nil, "", "", err
	}

	// 下記の *http.Client は呼び出しごとに生成するため、この CheckRedirect の設定が
	// リクエスト間で共有・競合することはない。
	// AllowLocal が false の場合は NewCallerURLClient の dialer（ループバック等は常時拒否、
	// プライベートレンジは SKIP_SECURE_CLIENT でのみ緩和可能、DeniedCIDRs は常時拒否）を使う。
	// AllowLocal が true の場合のみ、ローカル開発用に遮断を全て外した HTTPClient を使う。
	base := getFileFetchClient()
	if cfg.AllowLocal {
		base = sharedLocalFileFetchClient()
	}
	// コネクションプールを持つ Transport だけを共有し、cfg に依存する
	// CheckRedirect を持つ *http.Client は呼び出しごとに軽量に生成する。
	httpClient := &http.Client{Transport: base.Transport, Timeout: base.Timeout}
	httpClient.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= fileFetchMaxRedirects {
			return fmt.Errorf("stopped after %d redirects", fileFetchMaxRedirects)
		}
		return checkFileFetchURL(cfg, req.URL)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, "", "", err
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, "", "", err
	}
	if resp.StatusCode >= 400 {
		resp.Body.Close() //nolint: errcheck
		return nil, "", "", fmt.Errorf(
			"failed to download file from URL: %d %s",
			resp.StatusCode,
			resp.Status,
		)
	}
	if resp.ContentLength > 0 && resp.ContentLength > cfg.MaxSize {
		resp.Body.Close() //nolint: errcheck
		return nil, "", "", fmt.Errorf(
			"file size %d bytes exceeds the maximum allowed size of %d bytes",
			resp.ContentLength,
			cfg.MaxSize,
		)
	}

	filename := ""
	if base := path.Base(parsed.Path); base != "/" && base != "." {
		filename = base
	}

	return newLimitedReadCloser(
			resp.Body,
			cfg.MaxSize,
		), filename, resp.Header.Get(
			"Content-Type",
		), nil
}

// isFileURL は値が http(s) から始まる URL 文字列かどうかを返す。
// URL 形式かどうかの判定のみを行い、許可するかどうかの判定（checkFileFetchURL）とは分離する。
func isFileURL(v any) (string, bool) {
	s, ok := v.(string)
	if !ok {
		return "", false
	}
	if strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") {
		return s, true
	}
	return "", false
}

// defaultFileFieldName は明示 filename が無いファイルフィールドの既定ファイル名。
const defaultFileFieldName = "file"

// resolveFileFieldValue は writeMultipartFile / writeURLEncodedValue が共有するファイル内容の
// 解決ロジック。value は base64 文字列、URL 文字列、または {filename, contentType, ...} の
// オブジェクト。filename/contentType は呼び出し元がオブジェクトの明示キーから読み取った現在値
// （無指定なら filename は defaultFileFieldName、contentType は空文字）と、それが明示指定かどうか
// （filenameExplicit/contentTypeExplicit）を渡す。戻り値の filename/contentType は、URL 取得や
// コンテンツ判定の結果を反映した最終値（明示指定があれば upstream の値を維持したものも含む）。
//
// オブジェクトの場合、ファイル内容の取得元は明示キー url / base64 / text / content の
// 優先順位（この順）で決定し、複数指定された場合は最初に一致したものだけを使い残りは無視する。
//   - url: そのURLから取得する（fetchFileFromURL の SSRF 検証を経由）。http(s) で始まらない値はエラー。
//   - base64: 文字列を必ず base64 としてデコードする。失敗したら raw フォールバックせずエラーにする。
//   - text: 文字列をそのまま bytes として使用する。
//   - content: 既存互換のヒューリスティック判定（isFileURL → decodeFileContent）。
//
// オブジェクトでない場合（生の文字列値）は content 相当として同じヒューリスティックを適用する。
//
// 上記いずれの経路でも contentType が空のまま（かつ contentTypeExplicit=false）なら、最後に
// sniffContentType で body の内容から推定する。
func resolveFileFieldValue( //nolint: gocyclo
	ctx context.Context,
	name string,
	value any,
	filename string,
	filenameExplicit bool,
	contentType string,
	contentTypeExplicit bool,
) (body io.ReadCloser, resolvedFilename string, resolvedContentType string, err error) {
	cfg := getFileFetchConfig()
	fallbackContent := value

	var (
		explicitURL    string
		hasURL         bool
		explicitBase64 string
		hasBase64      bool
		explicitText   string
		hasText        bool
	)

	if m, ok := value.(map[string]any); ok {
		if v, ok := m["url"].(string); ok {
			explicitURL, hasURL = v, true
		}
		if v, ok := m["base64"].(string); ok {
			explicitBase64, hasBase64 = v, true
		}
		if v, ok := m["text"].(string); ok {
			explicitText, hasText = v, true
		}
		fallbackContent = m["content"]
	}

	switch {
	case hasURL:
		if !strings.HasPrefix(explicitURL, "http://") &&
			!strings.HasPrefix(explicitURL, "https://") {
			return nil, filename, contentType, fmt.Errorf(
				"%q: url must start with http:// or https://",
				name,
			)
		}
		b, urlFilename, urlContentType, fetchErr := fetchFileFromURL(ctx, explicitURL)
		if fetchErr != nil {
			return nil, filename, contentType, fetchErr
		}
		body = b
		if !filenameExplicit && urlFilename != "" {
			filename = urlFilename
		}
		if !contentTypeExplicit && urlContentType != "" {
			contentType = urlContentType
		}
	case hasBase64:
		decoded, decodeErr := base64.StdEncoding.DecodeString(explicitBase64)
		if decodeErr != nil {
			return nil, filename, contentType, fmt.Errorf(
				"%q: invalid base64 content: %w",
				name,
				decodeErr,
			)
		}
		if int64(len(decoded)) > cfg.MaxSize {
			return nil, filename, contentType, fmt.Errorf(
				"%q: file size %d bytes exceeds the maximum allowed size of %d bytes",
				name,
				len(decoded),
				cfg.MaxSize,
			)
		}
		body = io.NopCloser(bytes.NewBuffer(decoded))
	case hasText:
		if int64(len(explicitText)) > cfg.MaxSize {
			return nil, filename, contentType, fmt.Errorf(
				"%q: file size %d bytes exceeds the maximum allowed size of %d bytes",
				name,
				len(explicitText),
				cfg.MaxSize,
			)
		}
		body = io.NopCloser(bytes.NewBuffer([]byte(explicitText)))
	default:
		if rawURL, ok := isFileURL(fallbackContent); ok { //nolint: nestif
			b, urlFilename, urlContentType, fetchErr := fetchFileFromURL(ctx, rawURL)
			if fetchErr != nil {
				return nil, filename, contentType, fetchErr
			}
			body = b
			if !filenameExplicit && urlFilename != "" {
				filename = urlFilename
			}
			if !contentTypeExplicit && urlContentType != "" {
				contentType = urlContentType
			}
		} else {
			d, decodeErr := decodeFileContent(fallbackContent, cfg.MaxSize)
			if decodeErr != nil {
				return nil, filename, contentType, fmt.Errorf("%q: %w", name, decodeErr)
			}
			body = io.NopCloser(bytes.NewBuffer(d))
			if defaultFileFieldName == filename {
				filename = fmt.Sprintf("%s%s", filename, mimetype.Detect(d).Extension())
			}
		}
	}

	if body != nil && contentType == "" && !contentTypeExplicit {
		body, contentType = sniffContentType(body)
	}

	return body, filename, contentType, nil
}

// contentSniffLen は mimetype.Detect に渡す先頭バイト数（Peek サイズ）。mimetype の既定上限は
// 4096 バイトだが、先行する ZIP エントリが大きい docx/xlsx/pptx はそれでは word/ 等のエントリに
// 届かず application/zip に落ちるため、storage.ResolveContentType 側の検出上限（64 KiB）と
// 同じ範囲まで見る。
const contentSniffLen = 64 << 10

// sniffedBody は bufio.Reader で先頭を Peek した後も Read/Close を元の body ストリームへ
// 委譲するための io.ReadCloser。Peek はバッファから読み出すだけで消費しないため、Read を
// bufio.Reader 経由にすることで Peek した分も含めた全体を欠落なく読み出せる。
type sniffedBody struct {
	io.Reader
	io.Closer
}

// sniffContentType は body の先頭 contentSniffLen バイトを mimetype で判定し、
// 推定した Content-Type と、その先頭バイトを含む読み出し可能な body を返す。
// http.DetectContentType と比べて対応形式が広く、PDF や Office 文書が octet-stream に
// 落ちにくい。判定できなければ application/octet-stream になる。
func sniffContentType(body io.ReadCloser) (io.ReadCloser, string) {
	br := bufio.NewReaderSize(body, contentSniffLen)
	peeked, _ := br.Peek(contentSniffLen)
	return &sniffedBody{Reader: br, Closer: body}, mimetype.Detect(peeked).String()
}

// writeMultipartFile はファイルパートを書き込む。値は base64 文字列、URL 文字列、
// または {filename, contentType, ...} のオブジェクト。ファイル内容の解決は
// resolveFileFieldValue に委譲する。
func writeMultipartFile(
	ctx context.Context,
	writer *multipart.Writer,
	name string,
	value any,
) error {
	filename := defaultFileFieldName
	filenameExplicit := false
	contentType := ""
	contentTypeExplicit := false

	if m, ok := value.(map[string]any); ok {
		if fn, ok := m["filename"].(string); ok && fn != "" {
			filename = fn
			filenameExplicit = true
		}
		if ct, ok := m["contentType"].(string); ok && ct != "" {
			contentType = ct
			contentTypeExplicit = true
		}
	}

	body, filename, contentType, err := resolveFileFieldValue(
		ctx,
		name,
		value,
		filename,
		filenameExplicit,
		contentType,
		contentTypeExplicit,
	)
	if err != nil {
		return err
	}

	var part io.Writer
	if contentType == "" {
		part, err = writer.CreateFormFile(name, filename)
		if err != nil {
			return err
		}
	} else {
		h := textproto.MIMEHeader{}
		h.Set(
			"Content-Disposition",
			fmt.Sprintf(
				`form-data; name="%s"; filename="%s"`,
				quoteEscaper.Replace(name),
				quoteEscaper.Replace(filename),
			),
		)
		h.Set("Content-Type", contentType)
		part, err = writer.CreatePart(h)
		if err != nil {
			return err
		}
	}

	if body != nil {
		defer body.Close() //nolint: errcheck
		_, err = io.Copy(part, body)
		return err
	}
	return err
}

// isEmptyFormValue は、フォームフィールドとして書き込まないべき値（nil または空文字列）
// かどうかを返す。トップレベルのフォームパラメータの既定処理（CreateToolFunction）と同じ規則を
// ネストした展開（multipart・urlencoded 共通）でも揃える。
func isEmptyFormValue(v any) bool {
	if v == nil {
		return true
	}
	if s, ok := v.(string); ok && s == "" {
		return true
	}
	return false
}

// discriminatorBranchParameters は、param が discriminator 情報を持ち、かつ値 v の中に判別子
// プロパティが存在し、その値に対応するブランチが param.discriminatorBranches にあれば、その
// ブランチの formParameters を返す。対応するブランチが見つからない場合（discriminator が無い、
// 値に判別子プロパティが無い、値がどのブランチにも一致しない、のいずれか）は ok=false を返し、
// 呼び出し元は param.parameters（全ブランチをマージしたフォールバック）を使うこと。
func discriminatorBranchParameters(v map[string]any, param formParameter) (formParameters, bool) {
	if param.discriminatorProperty == "" || param.discriminatorBranches == nil {
		return nil, false
	}
	dv, ok := v[param.discriminatorProperty]
	if !ok {
		return nil, false
	}
	branch, ok := param.discriminatorBranches[fmt.Sprintf("%v", dv)]
	return branch, ok
}

// formFieldExpansion は expandFormValue が返す展開後の 1 フィールド（ブラケット記法の name、
// その値、対応する formParameter）を表す。
type formFieldExpansion struct {
	name  string
	value any
	param formParameter
}

// expandFormValue は、フォーム値がネストした object/array の場合に、ブラケット記法
// （"parent[key]" / "parent[0]"）のフィールド名へ 1 階層分展開する。map の場合は
// discriminatorBranchParameters で判別子ブランチを解決してから子の formParameter を引き、
// originalName が分かればそれをブラケット内の名前として使う。value が object/array でなければ
// expanded=false を返し、呼び出し元はリーフ値として扱う。multipart / urlencoded の両方の
// フィールド展開で共有する。
func expandFormValue(
	name string,
	value any,
	param formParameter,
) (entries []formFieldExpansion, expanded bool) {
	switch v := value.(type) {
	case map[string]any:
		children := param.parameters
		if branch, ok := discriminatorBranchParameters(v, param); ok {
			children = branch
		}
		for key, val := range v {
			if isEmptyFormValue(val) {
				continue
			}
			child := children[key]
			label := key
			if child.originalName != "" {
				label = child.originalName
			}
			entries = append(entries, formFieldExpansion{
				name:  fmt.Sprintf("%s[%s]", name, label),
				value: val,
				param: child,
			})
		}
		return entries, true
	case []any:
		for i, item := range v {
			if isEmptyFormValue(item) {
				continue
			}
			entries = append(entries, formFieldExpansion{
				name:  fmt.Sprintf("%s[%d]", name, i),
				value: item,
				param: param,
			})
		}
		return entries, true
	default:
		return nil, false
	}
}

// writeMultipartValue はフォーム値 1 件を multipart ボディに書き込む。値がネストした
// object/array の場合は expandFormValue でブラケット記法（"parent[key]" / "parent[0]"）の
// フィールド名へ再帰的に展開する。展開先の formParameter で isFile が true なら
// writeMultipartFile を使う（ネストの中の format: binary フィールドもここで解決される）。
func writeMultipartValue(
	ctx context.Context,
	writer *multipart.Writer,
	name string,
	value any,
	param formParameter,
) error {
	if param.isFile {
		if items, ok := value.([]any); ok {
			for _, item := range items {
				if err := writeMultipartFile(ctx, writer, name, item); err != nil {
					return err
				}
			}
			return nil
		}
		return writeMultipartFile(ctx, writer, name, value)
	}

	if entries, expanded := expandFormValue(name, value, param); expanded {
		for _, e := range entries {
			if err := writeMultipartValue(ctx, writer, e.name, e.value, e.param); err != nil {
				return err
			}
		}
		return nil
	}

	if isEmptyFormValue(value) {
		return nil
	}
	return writer.WriteField(name, fmt.Sprintf("%v", value))
}

// writeURLEncodedValue はフォーム値 1 件を application/x-www-form-urlencoded の url.Values に
// 書き込む。ネストした object/array は writeMultipartValue と同じく expandFormValue で
// ブラケット記法のフィールド名へ展開する。isFile な位置の値は、urlencoded ではファイルをパートと
// して送れないため、writeMultipartFile と同じ resolveFileFieldValue でファイル内容（バイト列）を
// 解決し、それを文字列として url.Values に入れる（base64 化などの変換はせず、値のエンコードは
// url.Values.Encode に任せる）。filename/contentType は urlencoded では送りようがないため無視する。
// 配列の場合は各要素を個別に解決し、Set ではなく Add で同じフィールド名の複数値として追加する。
func writeURLEncodedValue(
	ctx context.Context,
	formValues url.Values,
	name string,
	value any,
	param formParameter,
) error {
	if !param.isFile {
		if entries, expanded := expandFormValue(name, value, param); expanded {
			for _, e := range entries {
				if err := writeURLEncodedValue(
					ctx, formValues, e.name, e.value, e.param,
				); err != nil {
					return err
				}
			}
			return nil
		}
	}

	if isEmptyFormValue(value) {
		return nil
	}

	if param.isFile {
		if items, ok := value.([]any); ok {
			for _, item := range items {
				data, err := resolveURLEncodedFileContent(ctx, name, item)
				if err != nil {
					return err
				}
				formValues.Add(name, string(data))
			}
			return nil
		}
		data, err := resolveURLEncodedFileContent(ctx, name, value)
		if err != nil {
			return err
		}
		formValues.Set(name, string(data))
		return nil
	}

	formValues.Set(name, fmt.Sprintf("%v", value))
	return nil
}

// resolveURLEncodedFileContent は writeURLEncodedValue のファイル位置の値を
// resolveFileFieldValue で解決し、ボディを読み切ってバイト列として返す（呼び出し元が
// url.Values.Set/Add で扱えるようにするため、ここでバイト列を確定させる）。
func resolveURLEncodedFileContent(ctx context.Context, name string, value any) ([]byte, error) {
	body, _, _, err := resolveFileFieldValue(
		ctx,
		name,
		value,
		defaultFileFieldName,
		false,
		"",
		false,
	)
	if err != nil {
		return nil, err
	}
	defer body.Close() //nolint: errcheck
	return io.ReadAll(body)
}

// normalizeJSONBodyFileArray は format: binary の配列（複数ファイル）の各要素を解決する。
// 空値（nil / 空文字列）の要素は変換せずそのまま残す。normalizeJSONBody から isFile かつ
// []any の位置で呼ばれる。
func normalizeJSONBodyFileArray(ctx context.Context, name string, items []any) ([]any, error) {
	resolved := make([]any, len(items))
	for i, item := range items {
		if isEmptyFormValue(item) {
			resolved[i] = item
			continue
		}
		data, err := resolveURLEncodedFileContent(ctx, name, item)
		if err != nil {
			return nil, err
		}
		resolved[i] = base64.StdEncoding.EncodeToString(data)
	}
	return resolved, nil
}

// normalizeJSONBody は application/json ボディの値 1 件を再帰的に走査し、サニタイズ済みの
// プロパティ名を child.originalName（元の OpenAPI プロパティ名）へ復元しつつ、format: binary の
// 位置に来た値を resolveURLEncodedFileContent で解決したバイト列の base64 文字列へ置き換える。
// ネストした object/array の展開規則（判別子ブランチの解決、originalName への復元）は
// writeMultipartValue/expandFormValue と揃える。name はエラーメッセージ用のフィールド識別子。
//
// 空値（nil / 空文字列）は isEmptyFormValue で判定し、変換せずそのまま返す。form 系
// （writeMultipartValue/writeURLEncodedValue）はフィールド自体を省略するが、JSON では
// null を明示的に送る慣習があるため、キーごと落とすのではなく値をそのまま通す。
func normalizeJSONBody(
	ctx context.Context,
	name string,
	value any,
	param formParameter,
) (any, error) {
	if isEmptyFormValue(value) {
		return value, nil
	}

	if param.isFile {
		if items, ok := value.([]any); ok {
			return normalizeJSONBodyFileArray(ctx, name, items)
		}
		data, err := resolveURLEncodedFileContent(ctx, name, value)
		if err != nil {
			return nil, err
		}
		return base64.StdEncoding.EncodeToString(data), nil
	}

	switch v := value.(type) {
	case map[string]any:
		children := param.parameters
		if branch, ok := discriminatorBranchParameters(v, param); ok {
			children = branch
		}
		resolved := map[string]any{}
		for key, val := range v {
			child := children[key]
			outKey := key
			if child.originalName != "" {
				outKey = child.originalName
			}
			rv, err := normalizeJSONBody(ctx, fmt.Sprintf("%s.%s", name, outKey), val, child)
			if err != nil {
				return nil, err
			}
			resolved[outKey] = rv
		}
		return resolved, nil
	case []any:
		resolved := make([]any, len(v))
		for i, item := range v {
			rv, err := normalizeJSONBody(ctx, fmt.Sprintf("%s[%d]", name, i), item, param)
			if err != nil {
				return nil, err
			}
			resolved[i] = rv
		}
		return resolved, nil
	default:
		return value, nil
	}
}

// isSupportedMethod は、ツールとして実行できる HTTP メソッド（小文字）かどうかを返す。
func isSupportedMethod(method string) bool {
	switch method {
	case "get", "post", "put", "delete", "patch":
		return true
	default:
		return false
	}
}

// methodAlwaysSendsBody は、送る値が 1 つも無くても（空の）ボディを送るメソッド（小文字）か
// どうかを返す。GET / DELETE は、spec がボディを定義していて、かつ呼び出し側が実際に値を
// 渡したときだけボディを送る（値が無いのに Content-Type だけ付いたリクエストにしないため）。
func methodAlwaysSendsBody(method string) bool {
	switch method {
	case "post", "put", "patch":
		return true
	default:
		return false
	}
}

// CreateToolFunction creates a tool function for an OpenAPI 3.x operation.
//
// リクエストボディは、spec が定義していて呼び出し側が値を渡していれば、メソッドに関係なく
// 送る（GET / DELETE にボディを取る API があるため）。
func CreateToolFunction( //nolint: gocyclo
	client *http.Client,
	path string,
	method string,
	operation *openapi3.Operation,
	base_url string,
	headers map[string]string,
	isBinaryResponse bool,
) ToolFunc {
	if headers == nil {
		headers = map[string]string{}
	}

	extractParameter := extractParameters(operation)
	original_method := strings.ToLower(method)

	tool_function := func(ctx context.Context, input map[string]any) ([]byte, string, error) {
		effective_headers := map[string]string{}
		maps.Copy(effective_headers, headers)
		override_auth := contexts.FromRequestAuthHeader(ctx)
		if override_auth != "" {
			effective_headers["Authorization"] = "Bearer " + override_auth
		}

		_url := base_url + path

		for _, param_name := range extractParameter.pathParams {
			param_value := input[param_name]
			if param_value != nil && param_value != "" {
				original_name := extractParameter.paramNameMap[param_name]
				safe_value, err := sanitize_path_parameter_value(param_value, original_name)
				if err != nil {
					return nil, "", fmt.Errorf("invalid path parameter: %w", err)
				}
				_url = strings.ReplaceAll(_url, "{"+original_name+"}", safe_value)
				_url = strings.ReplaceAll(_url, "{{"+original_name+"}}", safe_value)
			}
		}

		params := map[string]any{}
		for _, param_name := range extractParameter.queryParams {
			param_value := input[param_name]
			if param_value != nil && param_value != "" {
				original_name := extractParameter.paramNameMap[param_name]
				params[original_name] = param_value
			}
		}

		parsedURL, err := url.Parse(_url)
		if err != nil {
			return nil, "", fmt.Errorf("error parsing URL: %w", err)
		}
		q := parsedURL.Query()
		for k, v := range params {
			q.Set(k, fmt.Sprintf("%v", v))
		}
		parsedURL.RawQuery = q.Encode()
		finalURL := parsedURL.String()

		var bodyReader io.Reader
		var bodyContentType string

		if len(extractParameter.formParams) > 0 { //nolint: nestif
			if extractParameter.isMultipart {
				formParams := extractParameter.formParams
				pr, ct := newMultipartStreamBody(func(mw *multipart.Writer) error {
					for param_name, param := range formParams {
						v := input[param_name]
						if v == nil {
							continue
						}
						if s, ok := v.(string); ok && s == "" {
							continue
						}
						field_name := param.originalName
						if err := writeMultipartValue(ctx, mw, field_name, v, param); err != nil {
							return fmt.Errorf(
								"error writing multipart field %s: %w",
								field_name,
								err,
							)
						}
					}
					return nil
				})
				// pr is always safe to Close after the request completes (or fails to
				// even start): once its writer goroutine finishes, further Close calls
				// are no-ops, and if the goroutine is still running, Close causes its
				// next pipe Write to fail with io.ErrClosedPipe, letting it exit promptly
				// instead of leaking (see newMultipartStreamBody's doc comment).
				defer pr.Close() //nolint: errcheck
				bodyReader = pr
				bodyContentType = ct
			} else {
				formValues := url.Values{}
				for param_name, param := range extractParameter.formParams {
					v := input[param_name]
					if v == nil {
						continue
					}
					if s, ok := v.(string); ok && s == "" {
						continue
					}
					if err := writeURLEncodedValue(
						ctx,
						formValues,
						param.originalName,
						v,
						param,
					); err != nil {
						return nil, "", fmt.Errorf(
							"error writing urlencoded field %s: %w",
							param.originalName,
							err,
						)
					}
				}
				if len(formValues) > 0 || methodAlwaysSendsBody(original_method) {
					bodyReader = strings.NewReader(formValues.Encode())
					bodyContentType = "application/x-www-form-urlencoded"
				}
			}
		} else if len(extractParameter.bodyParams) > 0 {
			isEmpty := func(v any) bool {
				if v == nil {
					return true
				}
				if m, ok := v.(map[string]any); ok && len(m) == 0 {
					return true
				}
				if s, ok := v.(string); ok && s == "" {
					return true
				}
				return false
			}

			body_value := input["body"]
			if isEmpty(body_value) {
				for _, param_name := range extractParameter.bodyParams {
					bv := input[param_name]
					if !isEmpty(bv) {
						body_value = bv
						break
					}
				}
			}

			var json_body map[string]any
			if bv, ok := body_value.(map[string]any); ok {
				json_body = bv
			} else if !isEmpty(body_value) {
				if s, ok := body_value.(string); ok {
					if err := json.Unmarshal([]byte(s), &json_body); err != nil {
						json_body = map[string]any{"data": body_value}
					}
				} else {
					json_body = map[string]any{"data": body_value}
				}
			}

			if json_body != nil {
				if len(extractParameter.bodyFormParam.parameters) > 0 {
					resolved, err := normalizeJSONBody(
						ctx,
						"body",
						json_body,
						extractParameter.bodyFormParam,
					)
					if err != nil {
						return nil, "", fmt.Errorf("error normalizing json body: %w", err)
					}
					if rb, ok := resolved.(map[string]any); ok {
						json_body = rb
					}
				}

				bodyBytes, err := json.Marshal(json_body)
				if err != nil {
					return nil, "", fmt.Errorf("error marshaling request body: %w", err)
				}
				bodyReader = bytes.NewReader(bodyBytes)
				bodyContentType = "application/json"
			}
		}

		if !isSupportedMethod(original_method) {
			return nil, "", fmt.Errorf("unsupported HTTP method: %s", original_method)
		}
		response, err := api.DoRequestWithBody(
			ctx,
			client,
			finalURL,
			original_method,
			bodyReader,
			bodyContentType,
			effective_headers,
		)
		if err != nil {
			return nil, "", fmt.Errorf("error making request: %w", err)
		}
		defer response.Body.Close() //nolint: errcheck

		respBody, err := io.ReadAll(response.Body)
		if err != nil {
			return nil, "", fmt.Errorf("error reading response: %w", err)
		}
		// 400 以上はエラーとして返す
		if response.StatusCode >= 400 {
			if len(respBody) == 0 {
				respBody = []byte(http.StatusText(response.StatusCode))
			}
		}
		contentType := response.Header.Get("Content-Type")
		// バイナリ応答でも、エラーやテキスト系の応答は生のまま返す
		if shouldBase64EncodeResponse(isBinaryResponse, response.StatusCode, contentType) {
			return []byte(base64.URLEncoding.EncodeToString(respBody)), contentType, nil
		}
		return respBody, contentType, nil
	}

	return tool_function
}
