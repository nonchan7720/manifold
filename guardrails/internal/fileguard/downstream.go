package fileguard

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"

	"github.com/nonchan7720/manifold/guardrails/internal/extract"
)

// Downstream は下流のテキスト用ガードレール（Generic Guardrail API）のクライアント。
type Downstream struct {
	url        string
	headers    map[string]string
	httpClient *http.Client
	// maxResponseBytes は応答の最大バイト数。
	maxResponseBytes int64
}

// NewDownstream は url（<base>/beta/litellm_basic_guardrail_api）を呼ぶ Downstream を
// 返す。headers は認証用のトークン等。maxResponseBytes は応答の最大バイト数。書き換えた応答には、
// 送ったテキストがすべて載るので、受け付けるリクエストの上限（Config.MaxRequestBytes）に
// 合わせる。
func NewDownstream(
	url string, headers map[string]string, httpClient *http.Client, maxResponseBytes int64,
) *Downstream {
	return &Downstream{
		url: url, headers: headers, httpClient: httpClient,
		// 読むときに 1 を足すので、あふれないようにする。
		maxResponseBytes: min(maxResponseBytes, math.MaxInt64-1),
	}
}

// Apply は body を下流へ送り、判定を返す。texts は body に入れたテキストの数で、
// 下流が不正な応答（未知の action、書き換えたテキストの数の不一致）を返した場合は
// エラーにする。
func (d *Downstream) Apply(
	ctx context.Context, body map[string]json.RawMessage, texts int,
) (apiResponse, error) {
	raw, err := marshalUnescaped(body)
	if err != nil {
		return apiResponse{}, fmt.Errorf("downstream: encode request: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, d.url, bytes.NewReader(raw))
	if err != nil {
		return apiResponse{}, fmt.Errorf("downstream: build request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	for k, v := range d.headers {
		httpReq.Header.Set(k, v)
	}
	resp, err := d.httpClient.Do(httpReq)
	if err != nil {
		// URL は認証用のクエリを含みうるので、エラー文には出さない。
		return apiResponse{}, fmt.Errorf("downstream: call: %s", extract.RequestFailure(err))
	}
	defer resp.Body.Close() //nolint: errcheck
	if resp.StatusCode != http.StatusOK {
		return apiResponse{}, fmt.Errorf("downstream: returned status %d", resp.StatusCode)
	}
	rawResp, err := io.ReadAll(io.LimitReader(resp.Body, d.maxResponseBytes+1))
	if err != nil {
		return apiResponse{}, fmt.Errorf(
			"downstream: read response: %s",
			extract.RequestFailure(err),
		)
	}
	if int64(len(rawResp)) > d.maxResponseBytes {
		return apiResponse{}, fmt.Errorf(
			"downstream: response exceeds %d bytes", d.maxResponseBytes,
		)
	}
	var out apiResponse
	if err := json.Unmarshal(rawResp, &out); err != nil {
		return apiResponse{}, fmt.Errorf("downstream: decode response: %w", err)
	}
	switch out.Action {
	case actionNone:
		return apiResponse{Action: actionNone}, nil
	case actionIntervened:
		if len(out.Texts) != texts {
			return apiResponse{}, fmt.Errorf(
				"downstream: GUARDRAIL_INTERVENED returned %d texts for %d inputs",
				len(out.Texts), texts,
			)
		}
		// texts 以外の書き換え（tools・tool_calls・structured_messages など）は、
		// 呼び出し側が適用できるように中身を見ずに引き継ぐ。
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(rawResp, &fields); err != nil {
			return apiResponse{}, fmt.Errorf("downstream: decode response: %w", err)
		}
		delete(fields, keyAction)
		delete(fields, keyBlockedReason)
		delete(fields, keyTexts)
		return apiResponse{Action: actionIntervened, Texts: out.Texts, passthrough: fields}, nil
	case actionBlocked:
		return apiResponse{Action: actionBlocked, BlockedReason: out.BlockedReason}, nil
	default:
		return apiResponse{}, fmt.Errorf("downstream: unknown action %q", out.Action)
	}
}

// marshalUnescaped は v を JSON にする。json.Marshal と違い、< > & を \u003c などにしない。
// これらは 1 文字が 6 バイトになるので、大きな HTML や XML のテキストだと、受け取れた
// ファイルなのに、下流へ送る本文が下流の上限を超えてしまう。
func marshalUnescaped(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
