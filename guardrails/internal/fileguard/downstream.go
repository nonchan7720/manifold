package fileguard

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/nonchan7720/manifold/guardrails/internal/extract"
)

// Downstream は下流のテキスト用ガードレール（Generic Guardrail API）のクライアント。
type Downstream struct {
	url        string
	headers    map[string]string
	httpClient *http.Client
}

// NewDownstream は url（<base>/beta/litellm_basic_guardrail_api）を呼ぶ Downstream を
// 返す。headers は認証用のトークン等。
func NewDownstream(url string, headers map[string]string, httpClient *http.Client) *Downstream {
	return &Downstream{url: url, headers: headers, httpClient: httpClient}
}

// maxDownstreamResponseSize は sent バイトの本文を送ったときの、応答の最大バイト数を返す。
// 書き換えた応答には送ったテキストがすべて載る。その大きさは、断片の重なりや取得した
// ファイル、書き起こしの長さで変わり、受け付けるリクエストの上限からは決まらないので、
// 送った量から決める。JSON のエスケープの仕方が違うと、同じ文字列でも最大 6 倍になる
// （1 バイトの文字が \u003c のような 6 バイトになる）。
func maxDownstreamResponseSize(sent int) int64 {
	return 16<<20 + 6*int64(sent)
}

// anyTexts は、書き換えたテキストの数を問わないことを表す。
const anyTexts = -1

// Apply は body を下流へ送り、判定を返す。texts は body に入れたテキストの数で、
// 下流が不正な応答（未知の action、書き換えたテキストの数の不一致）を返した場合は
// エラーにする。書き換えたテキストを使わないときは anyTexts を渡す（数を確かめない）。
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
	if resp.StatusCode == http.StatusRequestEntityTooLarge {
		// 大きさはファイルの送り手が決められる。障害（502）として返すと、障害のときは通す設定の
		// 呼び出し側で、ファイルを大きくするだけで検査を外せてしまう。
		return apiResponse{
			Action:        actionBlocked,
			BlockedReason: "the content is too large for the guardrail check",
		}, nil
	}
	if resp.StatusCode != http.StatusOK {
		return apiResponse{}, fmt.Errorf("downstream: returned status %d", resp.StatusCode)
	}
	limit := maxDownstreamResponseSize(len(raw))
	rawResp, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return apiResponse{}, fmt.Errorf(
			"downstream: read response: %s",
			extract.RequestFailure(err),
		)
	}
	if int64(len(rawResp)) > limit {
		return apiResponse{}, fmt.Errorf("downstream: response exceeds %d bytes", limit)
	}
	var out apiResponse
	if err := json.Unmarshal(rawResp, &out); err != nil {
		return apiResponse{}, fmt.Errorf("downstream: decode response: %w", err)
	}
	switch out.Action {
	case actionNone:
		return apiResponse{Action: actionNone}, nil
	case actionIntervened:
		if texts != anyTexts && len(out.Texts) != texts {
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
