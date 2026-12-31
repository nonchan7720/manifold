package oastomcptool

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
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
	"github.com/nonchan7720/manifold/pkg/util"
)

type ToolFunc func(ctx context.Context, input map[string]any) (body []byte, contentType string, _ error)

func sanitize_path_parameter_value(param_value any, param_name string) (string, error) {
	if param_value == nil {
		return "", nil
	}

	value_str := stringifyParamValue(param_value)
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

// maxSpecSize は、http(s) で取得する spec と外部 $ref の文書の、1 つの最大バイト数。
const maxSpecSize = 50 << 20

// FetchSpecBytes fetches spec bytes from a file path, an http(s) URL, or a
// configmap://<namespace>/<name>/<key> reference to a Kubernetes ConfigMap's data.
func FetchSpecBytes(ctx context.Context, specPath string) (_ []byte, rErr error) {
	ctx = trace.StartSpan(ctx, "oastomcptool/FetchSpecBytes")
	defer func() { trace.EndSpan(ctx, rErr) }()

	if strings.HasPrefix(specPath, "http://") || strings.HasPrefix(specPath, "https://") {
		specClient := client.HTTPClient()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, specPath, nil)
		if err != nil {
			return nil, util.RedactError(err)
		}
		r, err := specClient.Do(req)
		if err != nil {
			return nil, util.RedactError(err)
		}
		defer r.Body.Close() //nolint: errcheck
		if r.StatusCode >= 400 {
			return nil, fmt.Errorf("HTTP error: %d %s", r.StatusCode, r.Status)
		}
		client.LimitResponseBody(r, maxSpecSize)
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

// newOpenAPI3Loader は、location にある spec（中身は raw）が持つ外部 $ref を解決できる
// ローダーを返す。
// 何を読めるかは、spec をどこから取得したかで変える（externalRefReader）。
func newOpenAPI3Loader(location *url.URL, raw []byte) *openapi3.Loader {
	loader := openapi3.NewLoader()
	loader.ReadFromURIFunc = openapi3.URIMapCache(externalRefReader(location, raw))
	loader.IsExternalRefsAllowed = true
	return loader
}

// externalRefReader は、root にある spec（中身は raw）が参照する外部 $ref の読み取り関数を返す。
//
// http(s) で取得した文書の中身は配布元が決める。運用者が書いたファイルとは違い、ゲートウェイの
// ローカルファイルや内部ネットワークを読ませる $ref を含み得る。解決した内容はツールの
// input schema に入り、tools/list で全クライアントに見えるので、次のように制限する。
//
//   - ローカルファイル（file://、スキームなし）: 読まない。
//   - 運用者が指定したオリジンの http(s): spec 本体と同じクライアントで読む。
//   - それ以外の http(s): 呼び出し側が指定した URL と同じ扱い（NewCallerURLClient）。
//     ループバックやリンクローカル（クラウドのメタデータエンドポイント）は常に拒否する。
//
// http(s) の扱いは、最初の URL ではなくリダイレクトの各ホップの宛先で決める（refTransport）。
// 運用者が指定したオリジンの $ref が内部の URL へリダイレクトしても、制限は外れない。
//
// spec が http(s) の場合、運用者が指定したオリジンは spec のオリジンだけ。spec がローカル
// ファイルか ConfigMap の場合は、ローカルの文書が参照するオリジンも含み、ローカルの文書が
// 参照するローカルファイルも読む（localRefReader）。
func externalRefReader(root *url.URL, raw []byte) openapi3.ReadFromURIFunc {
	if !isHTTPScheme(root.Scheme) {
		return newLocalRefReader(root, raw).read
	}
	readHTTP := newRefHTTPReader(func(u *url.URL) bool { return sameOrigin(root, u) })
	return func(loader *openapi3.Loader, location *url.URL) ([]byte, error) {
		if !isHTTPScheme(location.Scheme) || location.Host == "" {
			return nil, localRefError(location)
		}
		return readHTTP(loader, location)
	}
}

// newRefHTTPReader は、http(s) の外部 $ref の読み取り関数を返す。trustedOrigin が真を返す
// 宛先は spec 本体と同じクライアントで、それ以外は NewCallerURLClient で取得する。
func newRefHTTPReader(trustedOrigin func(*url.URL) bool) openapi3.ReadFromURIFunc {
	trusted := client.HTTPClient()
	return openapi3.ReadFromHTTP(&http.Client{
		Transport: &refTransport{
			trustedOrigin: trustedOrigin,
			trusted:       trusted.Transport,
			// 信頼しないオリジンへのリクエストが初めて出たときに 1 つだけ作る。
			untrusted: sync.OnceValue(func() http.RoundTripper {
				return client.NewCallerURLClient(nil).Transport
			}),
		},
		Timeout: trusted.Timeout,
	})
}

func localRefError(location *url.URL) error {
	return fmt.Errorf(
		"external $ref %q: a spec fetched over HTTP cannot reference local files",
		location.String(),
	)
}

// refTransport は、外部 $ref を、宛先が trustedOrigin なら trusted で、それ以外は untrusted で
// 取得する。http.Client はリダイレクトの各ホップを RoundTripper に通すので、リダイレクト先にも
// 同じ判定が掛かる。
type refTransport struct {
	trustedOrigin func(*url.URL) bool
	trusted       http.RoundTripper
	untrusted     func() http.RoundTripper
}

func (t *refTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	transport := t.trusted
	if !t.trustedOrigin(req.URL) {
		transport = t.untrusted()
	}
	resp, err := transport.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	// 読み切るのは kin-openapi なので、上限はボディに掛けておく
	client.LimitResponseBody(resp, maxSpecSize)
	return resp, nil
}

func isHTTPScheme(scheme string) bool {
	return strings.EqualFold(scheme, "http") || strings.EqualFold(scheme, "https")
}

// sameOrigin は a と b のスキーム・ホスト・ポート（省略時は既定のポート）が一致するかを返す。
func sameOrigin(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) &&
		strings.EqualFold(a.Hostname(), b.Hostname()) &&
		effectivePort(a) == effectivePort(b)
}

func effectivePort(u *url.URL) string {
	if port := u.Port(); port != "" {
		return port
	}
	if strings.EqualFold(u.Scheme, "https") {
		return "443"
	}
	return "80"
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
	return newOpenAPI3Loader(location, raw).LoadFromDataWithPath(raw, location)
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
	// `servers: [null, {url: ...}]` のような spec では nil が混ざる。読み飛ばして、最初の
	// server を使う。1 つも無ければ、servers が無いときと同じに扱う。
	i := slices.IndexFunc(spec.Servers, func(s *openapi3.Server) bool { return s != nil })
	if i >= 0 { //nolint: nestif
		serverURL := spec.Servers[i].URL
		if strings.HasPrefix(serverURL, "/") && specPath != "" {
			if strings.HasPrefix(specPath, "http://") || strings.HasPrefix(specPath, "https://") {
				parsed, err := url.Parse(specPath)
				if err == nil {
					baseDomain := fmt.Sprintf("%s://%s", parsed.Scheme, parsed.Host)
					fullBaseURL := baseDomain + serverURL
					// spec にだけ書かれたパスは、設定の URL と違って、ログの出口で伏せられない。
					slog.InfoContext(ctx, "OpenAPI spec has relative server URL. "+
						"Deriving base from the host of spec_path: "+baseDomain)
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
	isFile bool
	// fileMixed は、isFile のうえで oneOf / anyOf にファイル以外のブランチもある位置（例: 要素が
	// oneOf[object, file] の配列）かどうか。true なら、値をファイルとして扱うかは値ごとに
	// looksLikeFileValue で決める（fileAt を参照）。
	fileMixed bool
	// elem は、この位置に配列が来たときの要素の formParameter（分からなければ nil）。
	// 配列のスキーマでは要素のスキーマから作ったもの。oneOf / anyOf では、配列をとりうる
	// ブランチ（直接の配列のブランチと、elem を持つブランチ）の要素の formParameter を
	// mergeFormParameter で併合したもの。fileMixed の位置で、ファイルの形でない要素は、
	// この位置の formParameter ではなくこれで扱う（要素が oneOf[file, array[file]] の配列の
	// ブランチや、それがさらに入れ子になる場合でも、その中のファイル判定を保つため）。
	// 要素のどこかが循環参照などで打ち切られていれば nil か cut にして、この位置で併合した
	// プロパティで扱う（nonFileItem を参照）。
	elem *formParameter
	// cut は、循環参照か展開数の上限で子を展開しなかった formParameter かどうか。
	// プロパティや要素の情報を持たないので、elem としては使わない（nonFileItem を参照）。
	cut          bool
	originalName string
	parameters   map[string]formParameter
	// discriminatorProperty は oneOf/anyOf に discriminator がある場合の判別子プロパティ名
	// （sanitizeParamName 適用後）。discriminator が無ければ空文字列。
	discriminatorProperty string
	// discriminatorBranches は判別子の値（文字列化したもの） -> そのブランチの formParameters。
	discriminatorBranches map[string]formParameters
	// discriminatorAmbiguous は、判別子で選べない formParameter を併合した（判別子のプロパティが
	// 違うブランチや、判別子の無いオブジェクトのブランチを併合した）かどうか。true なら判別子は
	// 持たず、後から判別子つきのものを併合しても判別子では選ばない（この位置で併合した
	// プロパティで扱う）。
	discriminatorAmbiguous bool
}

type formParameters map[string]formParameter

// fileAt は、この位置の値 value をファイルとして解決するかを返す。fileMixed の位置では、
// looksLikeFileValue で値の形を見て決める。
func (p formParameter) fileAt(value any) bool {
	return p.isFile && (!p.fileMixed || looksLikeFileValue(value))
}

// withoutFile は、fileMixed の位置の値をファイル以外のブランチとして扱うための formParameter
// を返す（プロパティや判別子の情報はそのまま使う）。
func (p formParameter) withoutFile() formParameter {
	p.isFile = false
	p.fileMixed = false
	p.elem = nil
	return p
}

// nonFileItem は、isFile の配列で、ファイルの形でない要素（fileAt が false）を扱う
// formParameter を返す。要素のスキーマの formParameter（elem）があればそれを使い、無ければ
// ファイル以外のブランチとして扱う。elem が循環参照などで打ち切られたもの（cut）なら、この位置で
// 併合したプロパティを使えるよう、ファイル以外のブランチとして扱う。
func (p formParameter) nonFileItem() formParameter {
	if p.elem != nil && !p.elem.cut {
		return *p.elem
	}
	return p.withoutFile()
}

// fileSourceKeys は、ファイル入力のオブジェクト形（binaryFieldMCPSchema）で取得元を表すキー。
var fileSourceKeys = map[string]bool{"url": true, "base64": true, "text": true, "content": true}

// looksLikeFileValue は、ファイル以外のブランチもとりうる位置（formParameter.fileMixed）の値が、
// ファイル入力の形（binaryFieldMCPSchema）かどうかを返す。文字列は、base64 か URL の
// ファイルとみなす（文字列のブランチとは区別できないので、従来どおりファイルを優先する）。
// オブジェクトは、取得元のキー（url / base64 / text / content）を持ち、ファイル入力のキー
// （取得元と filename / contentType）だけでできていればファイルとみなす。ファイル以外の
// ブランチのオブジェクトが同じ形なら、ファイルを優先する。それ以外の値はファイルとして扱わない。
func looksLikeFileValue(value any) bool {
	switch v := value.(type) {
	case string:
		return true
	case map[string]any:
		hasSource := false
		for key := range v {
			switch {
			case fileSourceKeys[key]:
				hasSource = true
			case key == "filename" || key == "contentType":
			default:
				return false
			}
		}
		return hasSource
	default:
		return false
	}
}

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
	// queryStyles は OpenAPI 3.x の query パラメータの style / explode（sanitized name ->
	// 既定値を解決済みの直列化方法）。path などの同名パラメータと混ざらないよう query 専用。
	queryStyles map[string]openapi3.SerializationMethod
	// queryCollectionFormats は Swagger 2.x の in: query 配列の collectionFormat。formData 用の
	// collectionFormats とキーが衝突しうるので別に持つ。
	queryCollectionFormats map[string]string
	// headerParams は in: header / in: cookie のパラメータ。
	headerParams []headerParam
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

// singleFileKind は schemaSingleFileKind の結果。
type singleFileKind struct {
	// file は、単一のファイル入力（ファイルの配列ではない）を受け付けるかどうか。
	file bool
	// mixed は、file のうえで oneOf / anyOf にファイル以外のブランチもあるかどうか。true なら、
	// 実際の値がファイルかどうかは値の形で決める（formParameter.fileMixed を参照）。
	mixed bool
}

// schemaSingleFileKind は、schema が単一のファイル入力（ファイルの配列ではない）を受け付けるかを、
// 公開する入力スキーマ（buildFormPropertySchemaVisited）と同じ見方で返す。allOf は併合して
// format: binary を見る。properties を持たないスキーマでは、oneOf（なければ anyOf）のブランチの
// どれかが単一のファイルなら単一のファイルを受け付けるとみなす（公開スキーマでは、そのブランチが
// ファイル入力として出る。公開スキーマは oneOf があれば anyOf を使わないので、ここでも同じ順で
// 選ぶ）。ファイル以外のブランチもあれば mixed にする。memo は結果の記録で、共有する定義を
// 1 度だけ見る。計算中のスキーマ（値が nil）に戻ったら循環参照として、ファイルではないとみなす。
func schemaSingleFileKind(
	schema *openapi3.Schema,
	memo map[*openapi3.Schema]*singleFileKind,
) singleFileKind {
	if schema == nil {
		return singleFileKind{}
	}
	if kind, ok := memo[schema]; ok {
		if kind == nil {
			return singleFileKind{}
		}
		return *kind
	}
	memo[schema] = nil
	kind := singleFileKindOf(schema, memo)
	memo[schema] = &kind
	return kind
}

// singleFileKindOf は schemaSingleFileKind の実体（memo の記録は呼び出し元が行う）。
func singleFileKindOf(
	schema *openapi3.Schema,
	memo map[*openapi3.Schema]*singleFileKind,
) singleFileKind {
	schema, hasProperties := mergeAllOfShape(schema)
	if schema.Format == "binary" {
		return singleFileKind{file: true}
	}
	if schemaTypeStr(schema.Type) == "array" || hasProperties {
		return singleFileKind{}
	}
	branches := schema.OneOf
	if len(branches) == 0 {
		branches = schema.AnyOf
	}
	var kind singleFileKind
	for _, ref := range branches {
		if ref == nil || ref.Value == nil {
			continue
		}
		branch := schemaSingleFileKind(ref.Value, memo)
		if branch.file {
			kind.file = true
		}
		if !branch.file || branch.mixed {
			kind.mixed = true
		}
	}
	kind.mixed = kind.file && kind.mixed
	return kind
}

// newFormParameter はフォームスキーマから formParameter を再帰的に構築する。
func newFormParameter(schema *openapi3.Schema) formParameter {
	return newFormParameterVisited(schema, newSchemaWalk[*openapi3.Schema]())
}

// mergeFormParameterBranches は oneOf/anyOf の各ブランチを処理する。ブランチの formParameters は
// 常に merged（呼び出し元の fp.parameters）へマージし、discriminator が無い場合や
// ブランチの判別子の値を特定できない場合のフォールバックとして使えるようにする。同じ名前の
// プロパティは mergeFormParameter で併合する（どれかのブランチでファイルなら、ファイルの形の値を
// ファイルとして扱えるよう、後のブランチで上書きしない）。加えて
// discriminator があれば、判別子プロパティの値（discriminatorConstValue が返す const 相当の値。
// mapping 優先、無ければブランチ側の enum 単一値）ごとにそのブランチの formParameters を
// discBranches に記録する。結果は formBranches にまとめて返す。
func mergeFormParameterBranches(
	refs openapi3.SchemaRefs,
	visited *schemaWalk[*openapi3.Schema],
	discriminator *openapi3.Discriminator,
	merged formParameters,
) (res formBranches) {
	for _, ref := range refs {
		if ref == nil || ref.Value == nil {
			continue
		}
		branch := newFormParameterVisited(ref.Value, visited)
		for name, param := range branch.parameters {
			if prev, ok := merged[name]; ok {
				param = mergeFormParameter(prev, param, visited)
			}
			merged[name] = param
		}
		if branch.isFile {
			res.isFile = true
		}
		if !branch.isFile || branch.fileMixed {
			res.mixed = true
		}
		res.addElem(ref.Value, branch, visited)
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
		if res.discBranches == nil {
			res.discBranches = map[string]formParameters{}
		}
		res.discBranches[stringifyParamValue(key)] = branch.parameters
	}
	return res
}

// formBranches は mergeFormParameterBranches の結果。
type formBranches struct {
	// isFile はファイルのブランチがあるか。
	isFile bool
	// mixed はファイル以外のブランチ（またはファイルかどうかが値で決まるブランチ）があるか。
	mixed bool
	// elem は、配列をとりうるブランチの要素の formParameter を併合したもの（無ければ nil）。
	elem *formParameter
	// elemUnknown は、配列をとりうるブランチのどれかで、要素の formParameter が循環参照などで
	// 打ち切られているか（このとき elem は使わない）。
	elemUnknown bool
	// discBranches は判別子の値 -> そのブランチの formParameters。
	discBranches map[string]formParameters
}

// addElem は、ブランチ（スキーマ schema、formParameter branch）に配列が来たときの要素の
// formParameter を elem に併合する。要素の formParameter は、branch が elem を持てばそれ
// （配列のスキーマと、配列をとりうる oneOf / anyOf）、配列のスキーマで elem が無ければ
// branch 自身（要素の情報は配列の formParameter に併合してある）。配列をとらないブランチは
// 何もしない。
func (b *formBranches) addElem(
	schema *openapi3.Schema,
	branch formParameter,
	visited *schemaWalk[*openapi3.Schema],
) {
	var elem formParameter
	switch {
	case branch.cut:
		// ブランチ自体が打ち切られていて、配列をとるかどうかも分からない。
		b.elemUnknown = true
		return
	case branch.elem != nil:
		elem = *branch.elem
	default:
		shape, _ := mergeAllOfShape(schema)
		if schemaTypeStr(shape.Type) != "array" && shape.Items == nil {
			return
		}
		elem = branch
	}
	if elem.cut {
		b.elemUnknown = true
		return
	}
	b.elem = mergeElem(b.elem, &elem, visited)
	if b.elem.cut {
		b.elemUnknown = true
	}
}

// unknownElem は、配列の要素の formParameter が分からない（循環参照などで打ち切られた）ことを
// 表す elem を返す。nil（配列をとらない）と区別して親の oneOf / anyOf へ伝え、nonFileItem
// では使わない（その位置で併合したプロパティで扱う）。
func unknownElem() *formParameter {
	return &formParameter{cut: true}
}

// mergeElem は、配列の要素の formParameter（nil は無し）を併合する。併合の回数の上限
// （visited.spendMerge）に達したら、結果を cut にする（要素は分からないものとして扱う）。
func mergeElem(a, b *formParameter, visited *schemaWalk[*openapi3.Schema]) *formParameter {
	switch {
	case a == nil:
		return b
	case b == nil:
		return a
	case a.cut || b.cut:
		return unknownElem()
	}
	merged := mergeFormParameter(*a, *b, visited)
	if visited.mergeExhausted() {
		return unknownElem()
	}
	return &merged
}

// mergeFormParameter は、同じ位置に来うる 2 つの formParameter を併合する。どちらかが
// ファイルならファイル入力とし、ファイル以外もとりうれば（片方がファイルでないか、fileMixed
// なら）fileMixed にする。プロパティは和をとり、同じ名前は再帰的に併合する。配列の要素
// （elem）も同じく併合する。a と b の map は書き換えない。
//
// 配列の formParameter は、要素の情報を parameters と elem の両方に持つので、素朴に再帰すると
// 入れ子の配列の深さごとに仕事量が倍になる。外部から来る spec でツールの登録が終わらなく
// ならないよう、併合の回数を visited.spendMerge で数え、上限に達したら子は併合しない
// （shallowMergeFormParameter。呼び出し元の mergeElem は結果の要素を cut にする）。
func mergeFormParameter(
	a, b formParameter,
	visited *schemaWalk[*openapi3.Schema],
) formParameter {
	if !visited.spendMerge() {
		return shallowMergeFormParameter(a, b)
	}
	merged := formParameter{
		isFile:       a.isFile || b.isFile,
		fileMixed:    mergedFileMixed(a, b),
		cut:          a.cut || b.cut,
		originalName: a.originalName,
		parameters:   mergeFormParameterMaps(a.parameters, b.parameters, visited),
		elem:         mergeElem(a.elem, b.elem, visited),
	}
	if merged.originalName == "" {
		merged.originalName = b.originalName
	}
	// 判別子: 同じプロパティなら、判別子の値ごとにブランチのプロパティを併合する。片方にしか
	// 無ければ、もう片方がプロパティを持たないとき（判別子で選んでも失う情報が無いとき）だけ
	// それを使う。それ以外（違うプロパティ、判別子の無いオブジェクト、既に選べないもの）は、
	// 値からどのブランチで扱うか決められないので、判別子では選ばない（discriminatorAmbiguous。
	// 併合したプロパティで扱う）。
	merged.discriminatorAmbiguous = a.discriminatorAmbiguous || b.discriminatorAmbiguous
	switch {
	case merged.discriminatorAmbiguous:
	case a.discriminatorProperty == "" && b.discriminatorProperty == "":
	case b.discriminatorProperty == "" && len(b.parameters) == 0:
		merged.discriminatorProperty = a.discriminatorProperty
		merged.discriminatorBranches = a.discriminatorBranches
	case a.discriminatorProperty == "" && len(a.parameters) == 0:
		merged.discriminatorProperty = b.discriminatorProperty
		merged.discriminatorBranches = b.discriminatorBranches
	case a.discriminatorProperty == b.discriminatorProperty:
		merged.discriminatorProperty = a.discriminatorProperty
		merged.discriminatorBranches = make(
			map[string]formParameters,
			len(a.discriminatorBranches)+len(b.discriminatorBranches),
		)
		maps.Copy(merged.discriminatorBranches, a.discriminatorBranches)
		for key, params := range b.discriminatorBranches {
			if prev, ok := merged.discriminatorBranches[key]; ok {
				params = mergeFormParameterMaps(prev, params, visited)
			}
			merged.discriminatorBranches[key] = params
		}
	default:
		merged.discriminatorAmbiguous = true
	}
	return merged
}

// mergedFileMixed は、a と b を併合した位置が fileMixed か（どちらかがファイルで、ファイル以外も
// とりうるか）を返す。
func mergedFileMixed(a, b formParameter) bool {
	return (a.isFile || b.isFile) && (!a.isFile || !b.isFile || a.fileMixed || b.fileMixed)
}

// shallowMergeFormParameter は、併合の回数の上限に達したときの併合。子（プロパティ、要素、
// 判別子のブランチ）は併合せず b のものを使い（maps.Copy と同じ後勝ち）、この位置のファイルの
// 判定だけを併合する。両方に要素があれば要素は分からないもの（unknownElem）とし、a が判別子を
// 持つ（か判別子で選べない）なら判別子では選ばない。
func shallowMergeFormParameter(a, b formParameter) formParameter {
	merged := b
	merged.isFile = a.isFile || b.isFile
	merged.fileMixed = mergedFileMixed(a, b)
	merged.cut = a.cut || b.cut
	if merged.originalName == "" {
		merged.originalName = a.originalName
	}
	if a.elem != nil && b.elem != nil {
		merged.elem = unknownElem()
	} else if b.elem == nil {
		merged.elem = a.elem
	}
	if a.discriminatorProperty != "" || a.discriminatorAmbiguous {
		merged.discriminatorProperty = ""
		merged.discriminatorBranches = nil
		merged.discriminatorAmbiguous = true
	}
	return merged
}

// mergeFormParameterMaps は、プロパティの formParameters の和をとる。同じ名前は
// mergeFormParameter で併合する。a と b は書き換えない。
func mergeFormParameterMaps(
	a, b formParameters,
	visited *schemaWalk[*openapi3.Schema],
) formParameters {
	merged := make(formParameters, len(a)+len(b))
	maps.Copy(merged, a)
	for name, param := range b {
		if prev, ok := merged[name]; ok {
			param = mergeFormParameter(prev, param, visited)
		}
		merged[name] = param
	}
	return merged
}

// newFormParameterVisited は newFormParameter の実体。visited（schemaWalk）は循環参照による
// 無限再帰と、展開数の上限（maxSchemaWalkNodes）を見る。循環で再訪したスキーマや上限を超えた
// スキーマでは、空の formParameter を返す（それ以上再帰しない）。
func newFormParameterVisited(
	schema *openapi3.Schema,
	visited *schemaWalk[*openapi3.Schema],
) formParameter {
	fp := formParameter{parameters: formParameters{}}
	if schema == nil {
		return fp
	}
	if !visited.enter(schema) {
		// 循環参照か展開数の上限: 子は展開しないが、ファイル入力であることは保つ
		// （公開する入力スキーマの浅い表現と同じ判定）。
		if len(schema.AllOf) > 0 {
			schema, _ = mergeAllOfShape(schema)
		}
		fp.isFile = schemaIsBinary(schema)
		fp.cut = true
		return fp
	}
	defer visited.leave(schema)

	// allOf は、公開する入力スキーマ（buildFormPropertySchemaVisited）と同じく mergeAllOf で
	// 併合してから扱う。プロパティの優先順位とファイル入力の判定を公開スキーマとそろえ、同じ定義を
	// 共有する allOf で展開数の上限を使い切らないようにするため。
	if len(schema.AllOf) > 0 {
		schema = mergeAllOf(schema)
	}

	fp.isFile = schemaIsBinary(schema)

	oneOf := mergeFormParameterBranches(
		schema.OneOf,
		visited,
		schema.Discriminator,
		fp.parameters,
	)
	anyOf := mergeFormParameterBranches(
		schema.AnyOf,
		visited,
		schema.Discriminator,
		fp.parameters,
	)
	if (oneOf.isFile || anyOf.isFile) && !fp.isFile {
		// ブランチにファイルがある。ファイル以外のブランチもあれば、値の形でファイルか決める。
		fp.isFile = true
		fp.fileMixed = oneOf.mixed || anyOf.mixed
	}
	// この位置に来た配列の要素は、配列をとりうる全ブランチの要素を併合したもので扱う（入れ子の
	// 中のファイルの判定と、各ブランチの要素のプロパティを両方保つ）。ファイル入力でない位置でも
	// 記録しておき、この位置をブランチに持つ oneOf / anyOf へ引き継ぐ。要素のどこかが打ち切られて
	// いれば使わない（nonFileItem で、この位置で併合したプロパティで扱う）。
	if oneOf.elemUnknown || anyOf.elemUnknown {
		fp.elem = unknownElem()
	} else {
		fp.elem = mergeElem(oneOf.elem, anyOf.elem, visited)
	}
	switch {
	case oneOf.discBranches != nil:
		fp.discriminatorProperty = sanitizeParamName(schema.Discriminator.PropertyName)
		fp.discriminatorBranches = oneOf.discBranches
	case anyOf.discBranches != nil:
		fp.discriminatorProperty = sanitizeParamName(schema.Discriminator.PropertyName)
		fp.discriminatorBranches = anyOf.discBranches
	}

	if schema.Items != nil && schema.Items.Value != nil {
		fp.addArrayItems(schema.Items.Value, visited)
	}

	// 展開数に上限があるので、どのプロパティが展開されるかが走査順で変わらないよう名前順にたどる。
	for _, name := range slices.Sorted(maps.Keys(schema.Properties)) {
		if field := schema.Properties[name]; field != nil {
			child := newFormParameterVisited(field.Value, visited)
			child.originalName = name
			fp.parameters[sanitizeParamName(name)] = child
		}
	}
	return fp
}

// addArrayItems は、配列の要素のスキーマの情報を配列自身の formParameter に加える。
//
// 配列スキーマは Properties を持たず Items にアイテムスキーマを持つ。アイテムが object
// （report_form_inputs の各要素など）の場合、その properties / discriminator 情報を配列自身
// の formParameter にマージし、visitMultipartValue が配列の各要素（map[string]any）を展開
// する際に同じ formParameter を使い回せるようにする。
func (p *formParameter) addArrayItems(
	itemSchema *openapi3.Schema,
	visited *schemaWalk[*openapi3.Schema],
) {
	items := newFormParameterVisited(itemSchema, visited)
	maps.Copy(p.parameters, items.parameters)
	// 要素が単一のファイルなら、配列はファイルの配列として扱う。schemaIsBinary は要素自身の
	// format しか見ないので、allOf で包まれた要素や oneOf / anyOf でファイルになる要素は
	// schemaSingleFileKind で見る。items.isFile は使わない: 要素がファイルの配列（二次元配列）の
	// ときも true になるため。
	if kind := schemaSingleFileKind(
		itemSchema,
		map[*openapi3.Schema]*singleFileKind{},
	); kind.file {
		// 要素が oneOf[object, file] のように、ファイル以外の値もとりうるなら、要素ごとに
		// 値の形でファイルか決める。
		p.fileMixed = kind.mixed && (!p.isFile || p.fileMixed)
		p.isFile = true
	}
	// 配列の要素は要素のスキーマの formParameter で扱う（打ち切られていれば cut のまま
	// 記録し、nonFileItem では使わない）。
	p.elem = &items
	switch {
	case items.discriminatorAmbiguous:
		p.discriminatorProperty = ""
		p.discriminatorBranches = nil
		p.discriminatorAmbiguous = true
	case items.discriminatorProperty != "":
		p.discriminatorProperty = items.discriminatorProperty
		p.discriminatorBranches = items.discriminatorBranches
	}
}

// mergeAllOf は allOf の各ブランチをマージした合成スキーマを返す。
// この関数がフラット化するのはトップレベル（および allOf ブランチ直下）の allOf のみで、
// マージ結果の Properties の値に含まれる allOf までは解決しない。そのため呼び出し元が
// 各プロパティを再帰的に処理する際は、階層ごとに mergeAllOf を呼び直す必要がある
// （buildFormPropertySchema がその例）。
func mergeAllOf(prop *openapi3.Schema) *openapi3.Schema {
	merged, _ := mergeAllOfWith(prop, true)
	return merged
}

// mergeAllOfShape は、mergeAllOf と同じ順で型・説明・format・配列の要素・oneOf / anyOf を
// 受け継いだスキーマと、allOf でたどれるスキーマのどれかが properties を持つかを返す。
// プロパティと required は併合しない（Properties / Required は prop 自身のまま）。ファイル入力の
// 判定のようにプロパティの実体が要らないところで、共有する定義のプロパティを毎回コピーしない
// ために使う。
func mergeAllOfShape(prop *openapi3.Schema) (*openapi3.Schema, bool) {
	return mergeAllOfWith(prop, false)
}

// mergeAllOfWith は mergeAllOf と mergeAllOfShape の実体。withProperties が false なら、
// プロパティと required を併合しない。
func mergeAllOfWith(prop *openapi3.Schema, withProperties bool) (*openapi3.Schema, bool) {
	merged := *prop
	merged.AllOf = nil
	hasProperties := len(prop.Properties) > 0

	var properties openapi3.Schemas
	var required []string
	if withProperties {
		properties = openapi3.Schemas{}
		maps.Copy(properties, merged.Properties)
		required = append([]string{}, merged.Required...)
	}

	// allOf でたどれるスキーマを、深さ優先の前順に 1 度ずつ取り込む。後から取り込んだ
	// プロパティが先のものを上書きし、型・説明・format は最初に見つかったものを使う
	// （ブランチを再帰的にマージしてから取り込むのと同じ順序）。
	//
	// seen は、取り込み済みのスキーマ。kin-openapi の Loader は $ref をポインタ循環として
	// 解決するので、自己参照・相互参照する allOf で無限に再帰しないようにする。また、同じ定義を
	// allOf で何度も参照する spec（D1 の allOf が D0 を 2 回参照し、D2 の allOf が D1 を 2 回
	// 参照し…）で、作業が指数的に増えないようにする。同じスキーマが何度も現れるときは、最初に
	// 現れた位置で取り込む。途中のマージ結果は作らないので、長い連鎖でも作業量と保持量は、
	// たどれるスキーマの数とプロパティの数に比例する。
	seen := map[*openapi3.Schema]bool{prop: true}
	var walk func(s *openapi3.Schema)
	walk = func(s *openapi3.Schema) {
		for _, ref := range s.AllOf {
			if ref == nil || ref.Value == nil || seen[ref.Value] {
				continue
			}
			sub := ref.Value
			seen[sub] = true
			hasProperties = hasProperties || len(sub.Properties) > 0
			if withProperties {
				maps.Copy(properties, sub.Properties)
				required = append(required, sub.Required...)
			}
			if merged.Type == nil || len(*merged.Type) == 0 {
				merged.Type = sub.Type
			}
			if merged.Description == "" {
				merged.Description = sub.Description
			}
			if merged.Format == "" {
				merged.Format = sub.Format
			}
			// 配列の要素と、oneOf / anyOf による分岐も、型と同じく最初に見つかったものを受け継ぐ。
			if merged.Items == nil {
				merged.Items = sub.Items
			}
			if len(merged.OneOf) == 0 {
				merged.OneOf = sub.OneOf
			}
			if len(merged.AnyOf) == 0 {
				merged.AnyOf = sub.AnyOf
			}
			if merged.Discriminator == nil {
				merged.Discriminator = sub.Discriminator
			}
			walk(sub)
		}
	}
	walk(prop)

	if !withProperties {
		return &merged, hasProperties
	}
	merged.Properties = properties
	// 別々のブランチが同じ名前を required にしていることがあるので、重複を除く。
	seen2 := make(map[string]bool, len(required))
	merged.Required = slices.DeleteFunc(required, func(r string) bool {
		if seen2[r] {
			return true
		}
		seen2[r] = true
		return false
	})

	return &merged, hasProperties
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

// buildFormPropertySchema はフォームプロパティを MCP input schema のプロパティへ再帰変換する。
func buildFormPropertySchema(prop *openapi3.Schema) map[string]any {
	return buildFormPropertySchemaLimit(prop, nil)
}

// buildFormPropertySchemaLimit は buildFormPropertySchema と同じで、展開数の上限に達したことを
// limit に記録する。
func buildFormPropertySchemaLimit(prop *openapi3.Schema, limit *walkLimit) map[string]any {
	return buildFormPropertySchemaVisited(prop, newSchemaWalkWithLimit[*openapi3.Schema](limit))
}

// buildFormPropertySchemaVisited は buildFormPropertySchema の実体。
//
// visited（schemaWalk）は、自己参照・相互参照スキーマ（kin-openapi の Loader は $ref をポインタ
// 循環として解決するため実際に発生しうる）による無限再帰と、展開数の上限（maxSchemaWalkNodes）を
// 見る。循環で再訪したスキーマや上限を超えたスキーマでは、それ以上再帰せず浅いオブジェクト表現を返す。
//
// format: binary のリーフには、ネストの深さに関わらず binaryFieldMCPSchema によるファイル用
// スキーマ（oneOf + _meta.manifold）を付与する。visitMultipartValue / writeURLEncodedValue が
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

	desc := prop.Description
	if ext := prop.Extensions; ext != nil {
		if x, ok := ext["x-mcp"].(map[string]any); ok && x != nil {
			if v, ok := x["description"].(string); ok {
				desc = v
			}
		}
	}

	metadata := map[string]any{}
	if schemaIsBinary(prop) {
		metadata["manifold"] = map[string]any{
			"file":          true,
			"fileInputHint": fileInputHint,
		}
	}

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
			// visitMultipartValue/writeURLEncodedValue が formParameter.parameters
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

// shallowFormPropertySchema は、子を展開しないときの浅い表現を返す。上限で打ち切った葉が
// object に化けないよう、自身の型・enum・ファイル入力であることは保つ。allOf は、展開するときと
// 同じく併合してから見る（allOf で包まれた format: binary をファイル入力として保つため）。
// mergeAllOfShape は自身で循環を止めるので、ここで再帰は起きない。子は展開しないので、プロパティ
// は併合しない。
func shallowFormPropertySchema(prop *openapi3.Schema) map[string]any {
	if len(prop.AllOf) > 0 {
		prop, _ = mergeAllOfShape(prop)
	}
	metadata := map[string]any{}
	if schemaIsBinary(prop) {
		metadata["manifold"] = map[string]any{
			"file":          true,
			"fileInputHint": fileInputHint,
		}
	}
	if prop.Format == "binary" {
		return binaryFieldMCPSchema(prop.Description, metadata)
	}
	propType := schemaTypeStr(prop.Type)
	if propType == "" {
		propType = "object"
	}
	result := map[string]any{
		"type":        propType,
		"description": prop.Description,
		"_meta":       metadata,
	}
	if len(prop.Enum) > 0 {
		result["enum"] = prop.Enum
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
		queryStyles   = map[string]openapi3.SerializationMethod{}
		headerParams  []headerParam
	)

	for _, paramRef := range operation.Parameters {
		p := paramRef.Value
		name := sanitizeParamName(p.Name)
		switch p.In {
		case "path":
			pathParams = append(pathParams, name)
			paramNameMap[name] = p.Name
		case "query":
			queryParams = append(queryParams, name)
			paramNameMap[name] = p.Name
			queryStyles[name] = queryParamSerialization(p)
		case "header", "cookie":
			headerParams = append(headerParams, headerParam{
				input:   name,
				name:    p.Name,
				cookie:  p.In == "cookie",
				explode: p.Explode != nil && *p.Explode,
			})
		case "body":
			bodyParams = append(bodyParams, name)
		}
	}

	if operation.RequestBody != nil && operation.RequestBody.Value != nil {
		kind, mt := selectRequestContent(operation.RequestBody.Value.Content)
		var param formParameter
		if mt != nil && mt.Schema != nil && mt.Schema.Value != nil {
			param = newFormParameter(mt.Schema.Value)
		}
		switch kind {
		case jsonContentType:
			bodyParams = append(bodyParams, "body")
			bodyFormParam = param
		case urlencodedContentType:
			formParams = param.parameters
		case multipartContentType:
			isMultipart = true
			formParams = param.parameters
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
		queryStyles:   queryStyles,
		headerParams:  headerParams,
	}
}

// describe_schema_fields_openapi recursively builds a human-readable field summary from an
// OpenAPI 3.x schema. Since Loader auto-resolves $refs, propRef.Value is always populated.
func describe_schema_fields_openapi(schema *openapi3.Schema) string {
	return describeSchemaFieldsOpenapiLimit(schema, nil)
}

// describeSchemaFieldsOpenapiLimit は describe_schema_fields_openapi と同じで、展開数の上限に
// 達したことを limit に記録する。
func describeSchemaFieldsOpenapiLimit(schema *openapi3.Schema, limit *walkLimit) string {
	return describeSchemaFieldsOpenapiVisited(
		schema,
		newSchemaWalkWithLimit[*openapi3.Schema](limit),
	)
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

func (v openapiFieldsView) spend() bool { return v.visited.spend() }

func (v openapiFieldsView) describeNested() string {
	return describeSchemaFieldsOpenapiVisited(v.schema, v.visited)
}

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
	// spend は、このフィールドを要約に加える分を展開数の上限から引く。上限に達していれば false。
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
		// 葉のフィールドも上限に数える。多くのプロパティを持つ同じ定義を多くのプロパティから
		// 参照する spec で、要約が掛け算で大きくならないようにするため。上限を超えた分は省く。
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

// buildBodyDescriptionOpenapiLimit は、OpenAPI 3.x の requestBody の説明文を組み立てる。
// 展開数の上限に達したことを limit に記録する。
func buildBodyDescriptionOpenapiLimit(
	base_desc string,
	schema *openapi3.Schema,
	limit *walkLimit,
) string {
	if base_desc == "" {
		base_desc = "Request body"
	}
	fields := describeSchemaFieldsOpenapiLimit(schema, limit)
	if fields == "" {
		return base_desc + ". Pass a JSON object."
	}
	return fmt.Sprintf("%s. JSON object with fields: {%s}", base_desc, fields)
}

// BuildInputSchema builds MCP input schema from an OpenAPI 3.x operation.
func BuildInputSchema(operation *openapi3.Operation) map[string]any {
	schema, _ := BuildInputSchemaLimited(operation)
	return schema
}

// BuildInputSchemaLimited は BuildInputSchema と同じ入力スキーマと、展開数の上限
// （maxSchemaWalkNodes）に達して深い部分を浅い表現で省いたかどうかを返す。
func BuildInputSchemaLimited( //nolint: gocyclo
	operation *openapi3.Operation,
) (inputSchema map[string]any, truncated bool) {
	limit := &walkLimit{}
	properties := map[string]any{}
	required := []string{}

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
		kind, mt := selectRequestContent(rb.Content)
		switch {
		case mt == nil || mt.Schema == nil || mt.Schema.Value == nil:
			// 引数に載せるものが無い。
		case kind == jsonContentType:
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
			for propName, propRef := range schema.Properties {
				if propRef == nil || propRef.Value == nil {
					continue
				}
				name := sanitizeParamName(propName)
				bodyProps[name] = buildFormPropertySchemaLimit(propRef.Value, limit)
				if schemaRequired[propName] {
					bodyRequired = append(bodyRequired, name)
				}
			}
			// map 走査順は不定なので、出力を安定させるためソートする。
			slices.Sort(bodyRequired)
			properties["body"] = map[string]any{
				"type":        "object",
				"description": buildBodyDescriptionOpenapiLimit(baseDesc, schema, limit),
				"properties":  bodyProps,
				"required":    bodyRequired, // JSON ボディ直下の required（form 系の扱いに合わせる）
			}
			if rb.Required {
				required = append(required, "body")
			}
		default:
			// Form content types: each schema property becomes a top-level input field.
			formSchema := mt.Schema.Value
			if len(formSchema.AllOf) > 0 {
				formSchema = mergeAllOf(formSchema)
			}
			schemaRequired := map[string]bool{}
			for _, r := range formSchema.Required {
				schemaRequired[r] = true
			}
			formRequired := []string{}
			for propName, propRef := range formSchema.Properties {
				if propRef == nil || propRef.Value == nil {
					continue
				}
				name := sanitizeParamName(propName)
				properties[name] = buildFormPropertySchemaLimit(propRef.Value, limit)
				if schemaRequired[propName] {
					formRequired = append(formRequired, name)
				}
			}
			// map 走査由来の部分だけソートし、パラメータ由来の並び（spec の宣言順）は保つ
			slices.Sort(formRequired)
			required = append(required, formRequired...)
		}
	}

	return map[string]any{
		"type":       "object",
		"properties": properties,
		"required":   required,
	}, limit.reached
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
	if body != nil {
		// パートの作成に失敗して返るときも、取得済みの内容（URL の応答など）を閉じる。
		defer body.Close() //nolint: errcheck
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
	branch, ok := param.discriminatorBranches[stringifyParamValue(dv)]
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

// multipartVisitor は、multipart のパート 1 つにする値を受け取る。file はファイルのパートかどうか。
type multipartVisitor func(name string, value any, file bool) error

// visitMultipartValue は、フォーム値 1 件から作るパートを順に visit へ渡す。値がネストした
// object/array の場合は expandFormValue でブラケット記法（"parent[key]" / "parent[0]"）の
// フィールド名へ再帰的に展開する。展開先の formParameter で isFile が true ならファイルのパートに
// する（ネストの中の format: binary フィールドもここで解決される）。
//
// パートを書き込む側（writeMultipartParts）も、パートがあるかを調べる側（hasMultipartPart）も、
// この関数で値をたどる。別々に判定すると、書き込むファイルがあるのにボディを送らなかったり、
// 空のボディを送ったりする。
func visitMultipartValue(
	name string, value any, param formParameter, visit multipartVisitor,
) error {
	if param.isFile {
		if items, ok := value.([]any); ok {
			return visitMultipartFileItems(name, items, param, visit)
		}
		if param.fileAt(value) {
			return visit(name, value, true)
		}
		param = param.withoutFile()
	}

	if entries, expanded := expandFormValue(name, value, param); expanded {
		for _, e := range entries {
			if err := visitMultipartValue(e.name, e.value, e.param, visit); err != nil {
				return err
			}
		}
		return nil
	}

	if isEmptyFormValue(value) {
		return nil
	}
	return visit(name, value, false)
}

// visitMultipartFileItems は、isFile な位置に来た配列の要素を順にたどる。
func visitMultipartFileItems(
	name string, items []any, param formParameter, visit multipartVisitor,
) error {
	for i, item := range items {
		if param.fileAt(item) {
			if err := visit(name, item, true); err != nil {
				return err
			}
			continue
		}
		// ファイル以外のブランチの要素（fileMixed）は、expandFormValue と同じ名前で展開する。
		if isEmptyFormValue(item) {
			continue
		}
		if err := visitMultipartValue(
			fmt.Sprintf("%s[%d]", name, i), item, param.nonFileItem(), visit,
		); err != nil {
			return err
		}
	}
	return nil
}

// visitMultipart は、input から作る multipart のパートを順に visit へ渡す（OpenAPI 3.x 用）。
func (p extractParameter) visitMultipart(input map[string]any, visit multipartVisitor) error {
	for name, param := range p.formParams {
		v := input[name]
		if isEmptyFormValue(v) {
			continue
		}
		if err := visitMultipartValue(param.originalName, v, param, visit); err != nil {
			return fmt.Errorf("error writing multipart field %s: %w", param.originalName, err)
		}
	}
	return nil
}

// writeMultipartParts は、walk がたどるパートを writer に書き込む。
func writeMultipartParts(
	ctx context.Context, writer *multipart.Writer, walk func(multipartVisitor) error,
) error {
	return walk(func(name string, value any, file bool) error {
		if file {
			return writeMultipartFile(ctx, writer, name, value)
		}
		return writer.WriteField(name, stringifyParamValue(value))
	})
}

// hasMultipartPart は、walk がたどるパートが 1 つでもあるかを返す。ファイルの内容は取得しない。
func hasMultipartPart(walk func(multipartVisitor) error) bool {
	found := errors.New("found")
	return walk(func(string, any, bool) error { return found }) != nil
}

// writeURLEncodedValue はフォーム値 1 件を application/x-www-form-urlencoded の url.Values に
// 書き込む。ネストした object/array は visitMultipartValue と同じく expandFormValue で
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
	if param.isFile {
		if _, ok := value.([]any); !ok && !param.fileAt(value) {
			param = param.withoutFile()
		}
	}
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
		return writeURLEncodedFile(ctx, formValues, name, value, param)
	}

	formValues.Set(name, stringifyParamValue(value))
	return nil
}

// writeURLEncodedFile は、isFile な位置の値（ファイル 1 件かその配列）を書き込む。
func writeURLEncodedFile(
	ctx context.Context,
	formValues url.Values,
	name string,
	value any,
	param formParameter,
) error {
	items, ok := value.([]any)
	if !ok {
		data, err := resolveURLEncodedFileContent(ctx, name, value)
		if err != nil {
			return err
		}
		formValues.Set(name, string(data))
		return nil
	}
	for i, item := range items {
		if param.fileAt(item) {
			data, err := resolveURLEncodedFileContent(ctx, name, item)
			if err != nil {
				return err
			}
			formValues.Add(name, string(data))
			continue
		}
		// ファイル以外のブランチの要素（fileMixed）は、expandFormValue と同じ名前で展開する。
		if isEmptyFormValue(item) {
			continue
		}
		if err := writeURLEncodedValue(
			ctx, formValues, fmt.Sprintf("%s[%d]", name, i), item, param.nonFileItem(),
		); err != nil {
			return err
		}
	}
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
// []any の位置で呼ばれる。要素が oneOf[object, file] のような位置（fileMixed）では、
// ファイルの形でない要素をファイル以外のブランチとして normalizeJSONBody で扱う。
func normalizeJSONBodyFileArray(
	ctx context.Context,
	name string,
	items []any,
	param formParameter,
) ([]any, error) {
	resolved := make([]any, len(items))
	for i, item := range items {
		if isEmptyFormValue(item) {
			resolved[i] = item
			continue
		}
		if !param.fileAt(item) {
			rv, err := normalizeJSONBody(
				ctx, fmt.Sprintf("%s[%d]", name, i), item, param.nonFileItem(),
			)
			if err != nil {
				return nil, err
			}
			resolved[i] = rv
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
// visitMultipartValue/expandFormValue と揃える。name はエラーメッセージ用のフィールド識別子。
//
// 空値（nil / 空文字列）は isEmptyFormValue で判定し、変換せずそのまま返す。form 系
// （visitMultipartValue/writeURLEncodedValue）はフィールド自体を省略するが、JSON では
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
			return normalizeJSONBodyFileArray(ctx, name, items, param)
		}
		if param.fileAt(value) {
			data, err := resolveURLEncodedFileContent(ctx, name, value)
			if err != nil {
				return nil, err
			}
			return base64.StdEncoding.EncodeToString(data), nil
		}
		param = param.withoutFile()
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
// 送る（GET / DELETE にボディを取る API があるため）。応答のボディは、バイナリでも加工せずに返す。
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
	jsonBodyType := jsonRequestContentType(operation)
	original_method := strings.ToLower(method)

	tool_function := func(ctx context.Context, input map[string]any) ([]byte, string, error) {
		effective_headers := buildEffectiveHeaders(ctx, headers)
		if err := extractParameter.applyHeaderParams(ctx, effective_headers, input); err != nil {
			return nil, "", err
		}

		_url := strings.TrimRight(base_url, "/") + path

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

		parsedURL, err := url.Parse(_url)
		if err != nil {
			return nil, "", fmt.Errorf("error parsing URL: %w", err)
		}
		q := parsedURL.Query()
		if err := extractParameter.buildQuery(q, input); err != nil {
			return nil, "", err
		}
		parsedURL.RawQuery = q.Encode()
		finalURL := parsedURL.String()

		var bodyReader io.Reader
		var bodyContentType string

		if len(extractParameter.formParams) > 0 { //nolint: nestif
			walk := func(visit multipartVisitor) error {
				return extractParameter.visitMultipart(input, visit)
			}
			switch {
			case extractParameter.isMultipart && !methodAlwaysSendsBody(original_method) &&
				!hasMultipartPart(walk):
				// GET / DELETE で送るパートが無い。空の multipart も、Content-Type も送らない。
			case extractParameter.isMultipart:
				pr, ct := newMultipartStreamBody(func(mw *multipart.Writer) error {
					return writeMultipartParts(ctx, mw, walk)
				})
				// pr is always safe to Close after the request completes (or fails to
				// even start): once its writer goroutine finishes, further Close calls
				// are no-ops, and if the goroutine is still running, Close causes its
				// next pipe Write to fail with io.ErrClosedPipe, letting it exit promptly
				// instead of leaking (see newMultipartStreamBody's doc comment).
				defer pr.Close() //nolint: errcheck
				bodyReader = pr
				bodyContentType = ct
			default:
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
					bodyContentType = urlencodedContentType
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
					decoded, err := DecodeArguments([]byte(s))
					if err != nil {
						decoded = map[string]any{"data": body_value}
					}
					json_body = decoded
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
				bodyContentType = jsonBodyType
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
		contentType := response.Header.Get("Content-Type")
		// 400 以上は UpstreamHTTPError として返す。ステータスを失わないようにするためで、
		// ボディと Content-Type は上流のものをそのまま持たせる。
		if response.StatusCode >= 400 {
			return nil, "", newUpstreamHTTPError(response.StatusCode, respBody, contentType)
		}
		reportBinary(ctx, isBinaryResponse, response.StatusCode, contentType)
		return respBody, contentType, nil
	}

	return tool_function
}
