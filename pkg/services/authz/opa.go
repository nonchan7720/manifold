package authz

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/n-creativesystem/go-packages/lib/trace"
	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/nonchan7720/manifold/pkg/internal/client"
)

type opaAllowResult struct {
	Result *bool `json:"result"`
}

// opaAllowedToolsResult's Result entries are decoded as raw maps because the
// {"<server>","<toolName>"} keys are configurable (config.AuthzInput), not
// fixed JSON tags.
type opaAllowedToolsResult struct {
	Result *[]map[string]any `json:"result"`
}

// maxOPAResponseSize は OPA の応答の最大バイト数。応答は判定 1 つか、送ったツールの一覧の一部なので、
// これより大きいのは異常な応答。超えたらエラーになり、判定は拒否になる。
const maxOPAResponseSize = 16 << 20

// OPADecider is a Decider backed by an OPA sidecar's REST data API.
type OPADecider struct {
	opaURL       string
	decisionPath config.AuthzDecisionPath
	input        config.AuthzInput
	httpClient   *http.Client
}

var _ Decider = (*OPADecider)(nil)

// NewOPADecider builds an OPADecider for cfg. When httpClient is nil, one is
// built from the shared internal transport with cfg.Timeout that does not
// follow redirects to another host — callers that
// need a different transport (e.g. for tests) pass their own client.
func NewOPADecider(cfg config.AuthzConfig, httpClient *http.Client) *OPADecider {
	cfg = cfg.WithDefaults()
	if httpClient == nil {
		httpClient = &http.Client{
			Transport:     client.CustomTransport(),
			Timeout:       cfg.Timeout,
			CheckRedirect: client.SameHostRedirect,
		}
	}
	return &OPADecider{
		opaURL:       cfg.OPAURL,
		decisionPath: cfg.DecisionPath,
		input:        cfg.Input,
		httpClient:   httpClient,
	}
}

// post sends {"input": input} to path and decodes the response body into
// out. A non-200 response is reported as an error without decoding.
func (d *OPADecider) post(ctx context.Context, path string, input, out any) (rErr error) {
	ctx = trace.StartSpan(ctx, "authz/OPADecider/post")
	defer func() { trace.EndSpan(ctx, rErr) }()

	body, err := json.Marshal(map[string]any{"input": input})
	if err != nil {
		return fmt.Errorf("authz: encode OPA request: %w", err)
	}

	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		d.opaURL+path,
		bytes.NewReader(body),
	)
	if err != nil {
		return fmt.Errorf("authz: build OPA request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := d.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("authz: call OPA: %w", err)
	}
	defer resp.Body.Close() //nolint: errcheck
	client.LimitResponseBody(resp, maxOPAResponseSize)

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("authz: OPA %s returned status %d", path, resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("authz: decode OPA response: %w", err)
	}
	// Decode は最初の値までしか読まない。応答の全体が上限に収まることを、判定を使う前に確かめる。
	if _, err := io.Copy(io.Discard, resp.Body); err != nil {
		return fmt.Errorf("authz: read OPA response: %w", err)
	}
	return nil
}

// withExtra adds p.Extra's fields to input as top-level keys. A field that
// would replace a key input already carries is an error rather than an
// overwrite: silently accepting it would let an inbound header rename the
// decision subject (input.user and friends). Startup validation already
// rejects such a fromHeaders field name, so this only catches a config that
// never went through it.
func withExtra(input map[string]any, p Principal) (map[string]any, error) {
	for field, value := range p.Extra {
		if _, exists := input[field]; exists {
			return nil, fmt.Errorf(
				"authz: input field %q from fromHeaders collides with a decision input key", field,
			)
		}
		input[field] = value
	}
	return input, nil
}

func (d *OPADecider) Allow(ctx context.Context, p Principal, t ToolRef) (bool, error) {
	return d.decide(ctx, "authz/OPADecider/Allow", d.decisionPath.Call, p, map[string]any{
		d.input.User:    p.UserID,
		d.input.Groups:  p.Groups,
		d.input.Server:  t.Server,
		d.input.Service: t.serviceCode(),
		d.input.Tool:    t.Name,
	})
}

func (d *OPADecider) AllowedTools(
	ctx context.Context, p Principal, tools []ToolRef,
) (_ []ToolRef, rErr error) {
	ctx = trace.StartSpan(ctx, "authz/OPADecider/AllowedTools")
	defer func() { trace.EndSpan(ctx, rErr) }()

	if len(tools) == 0 {
		return []ToolRef{}, nil
	}

	inputTools := make([]map[string]any, len(tools))
	for i, t := range tools {
		inputTools[i] = map[string]any{
			d.input.Server:   t.Server,
			d.input.Service:  t.serviceCode(),
			d.input.ToolName: t.Name,
		}
	}

	input := map[string]any{
		d.input.User:   p.UserID,
		d.input.Groups: p.Groups,
		d.input.Tools:  inputTools,
	}
	input, err := withExtra(input, p)
	if err != nil {
		return nil, err
	}

	var out opaAllowedToolsResult
	if err := d.post(ctx, d.decisionPath.List, input, &out); err != nil {
		return nil, err
	}
	if out.Result == nil {
		return nil, fmt.Errorf("authz: OPA response missing result")
	}

	// 結果の要素は {server, name} で照合する。service は server から一意に
	// 決まるため、ポリシーが結果に含めなくても（あるいは加工しても）照合に
	// 影響させない。
	type toolKey struct{ server, name string }
	allowed := make(map[toolKey]struct{}, len(*out.Result))
	for _, entry := range *out.Result {
		server, _ := entry[d.input.Server].(string)
		name, _ := entry[d.input.ToolName].(string)
		allowed[toolKey{server: server, name: name}] = struct{}{}
	}

	filtered := make([]ToolRef, 0, len(tools))
	for _, t := range tools {
		if _, ok := allowed[toolKey{server: t.Server, name: t.Name}]; ok {
			filtered = append(filtered, t)
		}
	}
	return filtered, nil
}

// AllowCatalog reports whether p may read the unfiltered tool catalog
// (GET /mcp/list?tools=true). scope.Server が空（全件）のときの input は user と groups
// だけで、従来と変わらない。Server があるときだけ、Allow と同じキーで server と service
// を足す。
func (d *OPADecider) AllowCatalog(
	ctx context.Context, p Principal, scope CatalogScope,
) (bool, error) {
	input := map[string]any{
		d.input.User:   p.UserID,
		d.input.Groups: p.Groups,
	}
	if scope.Server != "" {
		input[d.input.Server] = scope.Server
		input[d.input.Service] = scope.serviceCode()
	}
	return d.decide(ctx, "authz/OPADecider/AllowCatalog", d.decisionPath.Catalog, p, input)
}

// decide は Allow と AllowCatalog に共通する、真偽値を返す決定の問い合わせ。input に
// p.Extra を足して path へ送り、OPA が返した result をそのまま返す。fromHeaders の衝突・
// 通信や応答の異常・result の欠落はすべてエラーとし、そのとき許可（true）は返さない
// （fail-closed）。spanName は呼び出し元ごとのスパン名で、post のスパンはその子になる。
func (d *OPADecider) decide(
	ctx context.Context, spanName, path string, p Principal, input map[string]any,
) (_ bool, rErr error) {
	ctx = trace.StartSpan(ctx, spanName)
	defer func() { trace.EndSpan(ctx, rErr) }()

	input, err := withExtra(input, p)
	if err != nil {
		return false, err
	}

	var out opaAllowResult
	if err := d.post(ctx, path, input, &out); err != nil {
		return false, err
	}
	if out.Result == nil {
		return false, fmt.Errorf("authz: OPA response missing result")
	}
	return *out.Result, nil
}
