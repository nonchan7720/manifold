package mcpsrv

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonchan7720/manifold/pkg/domain/toolmetrics"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// ToolCallEventRecorder は tools/call 1 回ごとのイベントを受け取る。
// 実装は services/toolmetrics の *Recorder。
type ToolCallEventRecorder interface {
	Record(ctx context.Context, e *toolmetrics.Event)
}

// NewToolCallEventMiddleware はサーバー serverName（サービス serviceCode）への
// tools/call ごとに toolmetrics.Event を作り、rec に渡す（toolMetrics 設定。OTel の
// メトリクスを記録する newToolMetricsMiddleware とは別物）。認可で拒否された
// 呼び出しも記録するため、authz より外側に置くこと（pkg/cmd は authz の
// ミドルウェアより前に連結し、ServerToolMiddlewares の authzMiddlewares として
// 渡す）。userHeader が空でなければ、その HTTP ヘッダーの値を Event.User に
// 記録する（authz がユーザー ID を読むのと同じヘッダー）。tools/call 以外の
// メソッドはそのまま通す。
func NewToolCallEventMiddleware(
	serverName, serviceCode, userHeader string,
	rec ToolCallEventRecorder,
) mcp.Middleware {
	recovering := newRecoverMiddleware(serverName)
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		// 記録は next が戻った後に行うので、panic が通り抜けるとイベントが欠ける。内側の
		// panic はここでエラーに変え、失敗した呼び出しとして記録する。
		next = recovering(next)
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method != authzMethodToolsCall {
				return next(ctx, method, req)
			}
			start := time.Now()
			res, err := next(ctx, method, req)

			e := &toolmetrics.Event{
				MessageId: newMessageID(),
				Timestamp: timestamppb.New(start),
				Server:    eventField(serverName),
				Service:   eventField(serviceCode),
				Duration:  durationpb.New(time.Since(start)),
			}
			if params, ok := req.GetParams().(*mcp.CallToolParamsRaw); ok {
				e.Tool = eventField(params.Name)
			}
			if extra := req.GetExtra(); extra != nil && userHeader != "" {
				e.User = eventField(extra.Header.Get(userHeader))
			}
			if sc := trace.SpanContextFromContext(ctx); sc.HasTraceID() {
				e.TraceId = sc.TraceID().String()
			}
			setToolCallEventStatus(e, res, err)
			rec.Record(ctx, e)
			return res, err
		}
	}
}

// newMessageID はメッセージ ID（UUID v7）を発行する。v7 の生成は乱数の取得に
// 失敗したときだけエラーになる。その場合も記録を止めないよう v4 で代用する。
func newMessageID() string {
	id, err := uuid.NewV7()
	if err != nil {
		return uuid.NewString()
	}
	return id.String()
}

func setToolCallEventStatus(e *toolmetrics.Event, res mcp.Result, err error) {
	if err != nil {
		e.Status = toolmetrics.StatusError
		if rpcErr, ok := errors.AsType[*jsonrpc.Error](err); ok {
			e.ErrorCode = int32(rpcErr.Code) //nolint: gosec // JSON-RPC のエラーコードは int32 の範囲
			e.ErrorMessage = eventErrorMessage(rpcErr.Message)
		} else {
			e.ErrorMessage = eventErrorMessage(err.Error())
		}
		return
	}
	if result, ok := res.(*mcp.CallToolResult); ok && result.IsError {
		e.Status = toolmetrics.StatusToolError
		// 上流 API のエラーは、ボディ（上流が何を入れるか分からない）を記録せず、ステータスだけにする。
		// Go の型（UpstreamHTTPError）ではなく _meta で判別する。別の Manifold を MCP バックエンドとして
		// 中継した結果でも _meta はそのまま届くため、中継側でもボディを記録しない。
		if status, ok := upstreamHTTPStatus(result); ok {
			e.ErrorMessage = eventErrorMessage(fmt.Sprintf(
				"upstream returned HTTP %d %s", status, http.StatusText(status),
			))
			return
		}
		e.ErrorMessage = eventErrorMessage(callToolResultText(result))
		return
	}
	e.Status = toolmetrics.StatusSuccess
}

// upstreamHTTPStatusMetaKey は、上流 API の HTTP ステータスを入れる結果の _meta のキー。
const upstreamHTTPStatusMetaKey = "manifold.httpStatus"

// upstreamHTTPStatus は、結果の _meta から上流 API の HTTP ステータスを取り出す。
// 同じプロセスで作った結果は int、中継で JSON を経た結果は float64 になる。
func upstreamHTTPStatus(r *mcp.CallToolResult) (int, bool) {
	switch v := r.Meta[upstreamHTTPStatusMetaKey].(type) {
	case int:
		return v, true
	case float64:
		if v == math.Trunc(v) && v >= 100 && v <= 999 {
			return int(v), true
		}
	case json.Number:
		if n, err := v.Int64(); err == nil && n >= 100 && n <= 999 {
			return int(n), true
		}
	}
	return 0, false
}

// callToolResultText は r のテキストコンテンツを連結する。isError の結果では、
// ツールは人が読めるエラーメッセージをここに入れる。
func callToolResultText(r *mcp.CallToolResult) string {
	var parts []string
	for _, c := range r.Content {
		if t, ok := c.(*mcp.TextContent); ok && t.Text != "" {
			parts = append(parts, t.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// validUTF8 は s の不正な UTF-8 のバイト列を U+FFFD に置き換える。ヘッダーや
// エラー文には呼び出し元・上流が任意のバイト列を入れられるが、proto3 の string は
// UTF-8 でなければ Marshal できない。Marshal できないイベントは送信が成功する
// まで再試行され続け、Recorder を止めてしまう（全 tools/call が待たされる）ので、
// イベントに入れる文字列はすべてここを通す。
func validUTF8(s string) string {
	return strings.ToValidUTF8(s, string(utf8.RuneError))
}

// eventField は s を Event の server / service / tool / user に入れられる形
// （正しい UTF-8 で toolmetrics.MaxFieldLength バイト以内）にする。
func eventField(s string) string {
	return truncateUTF8(validUTF8(s), toolmetrics.MaxFieldLength)
}

// eventErrorMessage は s を Event.ErrorMessage に入れられる形（正しい UTF-8 で
// toolmetrics.MaxErrorMessageLength バイト以内）にする。
func eventErrorMessage(s string) string {
	return truncateUTF8(validUTF8(s), toolmetrics.MaxErrorMessageLength)
}

// truncateUTF8 は s を、文字の途中で切らずに最大 n バイトに切り詰める。
func truncateUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
