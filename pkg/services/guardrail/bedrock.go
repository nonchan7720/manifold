package guardrail

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"
	"golang.org/x/sync/errgroup"
)

// APIPath は Generic Guardrail API のエンドポイントのパス。
const APIPath = "/beta/litellm_basic_guardrail_api"

// DefaultBedrockMaxRequestBytes は BedrockHandler が受け付けるリクエストの最大バイト数の
// 既定値。ファイルは検査しないが、本文には含まれるので、guardrail.files.maxBytes の既定
// （100MiB。base64 で約 134MiB）とテキストが収まる大きさにしている。
const DefaultBedrockMaxRequestBytes = 160 << 20

// bedrockApplyConcurrency は1リクエストの texts を並行して ApplyGuardrail する数。
const bedrockApplyConcurrency = 4

// BedrockApplier は ApplyGuardrail を呼ぶクライアント（*bedrockruntime.Client）。
type BedrockApplier interface {
	ApplyGuardrail(
		ctx context.Context,
		params *bedrockruntime.ApplyGuardrailInput,
		optFns ...func(*bedrockruntime.Options),
	) (*bedrockruntime.ApplyGuardrailOutput, error)
}

// BedrockHandler は Generic Guardrail API を受け、AWS Bedrock Guardrails の
// ApplyGuardrail に変換する http.Handler。manifold guardrail bedrock が
// サイドカーとして配信する。
//
// ApplyGuardrail の outputs は入力のテキストと 1 対 1 で対応する保証が無いため、
// texts を1件ずつ ApplyGuardrail し、結果を同じ順序で返す。いずれかが拒否
// （BLOCKED のポリシーがある）なら全体を BLOCKED、書き換えがあれば
// GUARDRAIL_INTERVENED、どれも変更が無ければ NONE を返す。
type BedrockHandler struct {
	client          BedrockApplier
	id              string
	version         string
	maxRequestBytes int64
}

// NewBedrockHandler は guardrail id / version の Bedrock Guardrail を使う
// BedrockHandler を返す。maxRequestBytes を超えるリクエストは 413 で断る。
func NewBedrockHandler(
	client BedrockApplier, id, version string, maxRequestBytes int64,
) *BedrockHandler {
	return &BedrockHandler{
		client: client, id: id, version: version, maxRequestBytes: maxRequestBytes,
	}
}

func (h *BedrockHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	req, ok := h.readRequest(w, r)
	if !ok {
		return
	}
	res, err := h.apply(r.Context(), req)
	if err != nil {
		slog.ErrorContext(r.Context(), "bedrock guardrail failed", slog.Any("error", err))
		writeJSONError(w, http.StatusBadGateway, "bedrock guardrail failed")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(res)
}

// readRequest はリクエストの本文を読む。読めなければ、エラーの応答を書いて false を返す。
func (h *BedrockHandler) readRequest(
	w http.ResponseWriter, r *http.Request,
) (req bedrockRequest, ok bool) {
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, h.maxRequestBytes)).Decode(&req)
	if err == nil {
		return req, true
	}
	if _, tooLarge := errors.AsType[*http.MaxBytesError](err); !tooLarge {
		writeJSONError(w, http.StatusBadRequest, "invalid request body")
		return req, false
	}
	slog.WarnContext(r.Context(), "bedrock guardrail refused a request over the size limit",
		slog.Int64("limit", h.maxRequestBytes))
	writeJSONError(w, http.StatusRequestEntityTooLarge, "request body too large")
	return req, false
}

// bedrockTextResult は texts の1件を ApplyGuardrail した結果。
type bedrockTextResult struct {
	intervened bool
	blocked    bool
	reason     string
	text       string
}

// bedrockRequest は、リクエストのうち ApplyGuardrail に使うフィールド。検査しないファイルは
// 読み捨てる。残すと、Bedrock の応答を待つ間、大きな base64 がメモリに残る。
type bedrockRequest struct {
	Texts     []string  `json:"texts"`
	InputType InputType `json:"input_type"`
}

func (h *BedrockHandler) apply(ctx context.Context, req bedrockRequest) (apiResponse, error) {
	source := types.GuardrailContentSourceInput
	if req.InputType == InputTypeResponse {
		source = types.GuardrailContentSourceOutput
	}

	// 拒否は、失敗（502）より優先して返す。失敗として返すと、障害のときは通す設定の呼び出し側で、
	// 拒否するはずのものが通る。拒否と決まったら残りを打ち切り、1 件が失敗したら、始まっている
	// ものは待つが、残りは送らない。
	results := make([]bedrockTextResult, len(req.Texts))
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var failed atomic.Bool
	var eg errgroup.Group
	eg.SetLimit(bedrockApplyConcurrency)
	for i, text := range req.Texts {
		eg.Go(func() error {
			if failed.Load() || ctx.Err() != nil {
				return ctx.Err()
			}
			res, err := h.applyText(ctx, source, text)
			if err != nil {
				failed.Store(true)
				return fmt.Errorf("texts[%d]: %w", i, err)
			}
			results[i] = res
			if res.blocked {
				cancel()
			}
			return nil
		})
	}
	err := eg.Wait()

	out := apiResponse{Action: ActionNone}
	texts := make([]string, len(req.Texts))
	for i, res := range results {
		if res.blocked {
			reason := res.reason
			if reason == "" {
				reason = "blocked by guardrail"
			}
			return apiResponse{Action: ActionBlocked, BlockedReason: reason}, nil
		}
		texts[i] = req.Texts[i]
		if res.intervened {
			out.Action = ActionIntervened
			texts[i] = res.text
		}
	}
	if err != nil {
		return apiResponse{}, err
	}
	if out.Action == ActionIntervened {
		out.Texts = texts
	}
	return out, nil
}

func (h *BedrockHandler) applyText(
	ctx context.Context, source types.GuardrailContentSource, text string,
) (bedrockTextResult, error) {
	out, err := h.client.ApplyGuardrail(ctx, &bedrockruntime.ApplyGuardrailInput{
		GuardrailIdentifier: aws.String(h.id),
		GuardrailVersion:    aws.String(h.version),
		Source:              source,
		Content: []types.GuardrailContentBlock{
			&types.GuardrailContentBlockMemberText{
				Value: types.GuardrailTextBlock{Text: aws.String(text)},
			},
		},
	})
	if err != nil {
		return bedrockTextResult{}, err
	}
	if out.Action != types.GuardrailActionGuardrailIntervened {
		return bedrockTextResult{}, nil
	}
	reason := aws.ToString(out.ActionReason)
	// outputs が空の介入は、書き換え後のテキストが分からないので拒否として扱う。
	if bedrockBlocked(out.Assessments) || len(out.Outputs) == 0 {
		return bedrockTextResult{blocked: true, reason: reason}, nil
	}
	var b strings.Builder
	for _, o := range out.Outputs {
		b.WriteString(aws.ToString(o.Text))
	}
	return bedrockTextResult{intervened: true, text: b.String()}, nil
}

// bedrockBlocked は assessments のいずれかのポリシーが BLOCKED と判定したかを
// 返す。機密情報フィルタの ANONYMIZED（マスキング）は拒否ではない。
func bedrockBlocked(assessments []types.GuardrailAssessment) bool {
	for _, a := range assessments {
		if sensitiveInformationBlocked(a.SensitiveInformationPolicy) ||
			contentBlocked(a.ContentPolicy) ||
			topicBlocked(a.TopicPolicy) ||
			wordBlocked(a.WordPolicy) ||
			contextualGroundingBlocked(a.ContextualGroundingPolicy) {
			return true
		}
	}
	return false
}

func sensitiveInformationBlocked(p *types.GuardrailSensitiveInformationPolicyAssessment) bool {
	if p == nil {
		return false
	}
	const blocked = types.GuardrailSensitiveInformationPolicyActionBlocked
	return anyEntryBlocked(p.PiiEntities, piiEntityAction, blocked) ||
		anyEntryBlocked(p.Regexes, regexAction, blocked)
}

func contentBlocked(p *types.GuardrailContentPolicyAssessment) bool {
	if p == nil {
		return false
	}
	for _, f := range p.Filters {
		if f.Action == types.GuardrailContentPolicyActionBlocked {
			return true
		}
	}
	return false
}

func topicBlocked(p *types.GuardrailTopicPolicyAssessment) bool {
	if p == nil {
		return false
	}
	for _, tp := range p.Topics {
		if tp.Action == types.GuardrailTopicPolicyActionBlocked {
			return true
		}
	}
	return false
}

func wordBlocked(p *types.GuardrailWordPolicyAssessment) bool {
	if p == nil {
		return false
	}
	const blocked = types.GuardrailWordPolicyActionBlocked
	return anyEntryBlocked(p.CustomWords, customWordAction, blocked) ||
		anyEntryBlocked(p.ManagedWordLists, managedWordAction, blocked)
}

func contextualGroundingBlocked(p *types.GuardrailContextualGroundingPolicyAssessment) bool {
	if p == nil {
		return false
	}
	for _, f := range p.Filters {
		if f.Action == types.GuardrailContextualGroundingPolicyActionBlocked {
			return true
		}
	}
	return false
}

// anyEntryBlocked は entries のいずれかのアクションが blocked と等しいかを返す。Bedrock の
// 評価結果はポリシー・項目ごとに要素型とアクション型が異なるため、要素からアクションを取り出す
// action を受け取って 1 つの走査にまとめる。
func anyEntryBlocked[E any, A comparable](entries []E, action func(E) A, blocked A) bool {
	return slices.ContainsFunc(entries, func(e E) bool { return action(e) == blocked })
}

func piiEntityAction(
	e types.GuardrailPiiEntityFilter,
) types.GuardrailSensitiveInformationPolicyAction {
	return e.Action
}

func regexAction(e types.GuardrailRegexFilter) types.GuardrailSensitiveInformationPolicyAction {
	return e.Action
}

func customWordAction(w types.GuardrailCustomWord) types.GuardrailWordPolicyAction {
	return w.Action
}

func managedWordAction(w types.GuardrailManagedWord) types.GuardrailWordPolicyAction {
	return w.Action
}

func writeJSONError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}
