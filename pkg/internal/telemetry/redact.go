package telemetry

import (
	"context"
	"fmt"
	"slices"

	"github.com/nonchan7720/manifold/pkg/util"
	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// URL を運ぶスパン属性。otelhttp はサーバースパンに url.query を、クライアントスパンに
// url.full を記録する（旧 semconv では http.target / http.url）。
const (
	attrURLQuery   = attribute.Key("url.query")
	attrURLFull    = attribute.Key("url.full")
	attrHTTPTarget = attribute.Key("http.target")
	attrHTTPURL    = attribute.Key("http.url")
	// attrResourceURI は、MCP の resources/read のスパンに付ける URI（mcpsrv）。"memo:x?token=..."
	// のように "://" の無い URI もあるので、文中の URL ではなく値全体を URL として扱う。
	attrResourceURI = attribute.Key("resource-uri")
)

// urlRedactingExporter は、スパンが運ぶ URL から秘匿値を取り除いてからエクスポートする。
//
// otelhttp はクエリ文字列をそのまま記録し、伏せるのは署名付き URL の一部のキーだけ
// （X-Amz-Signature など）。ゲートウェイの OAuth コールバック
// （/oauth/callback?code=...&state=...）や、上流の認可サーバーへのリクエストの URL には
// 認可コードや state が載るので、そのままではトレースのバックエンドへ送られる。
// アクセスログ（middleware.Logging）と同じ規則（util.RedactURL）で値を伏せる。
//
// URL は属性のほか、エラー文にも載る。net/http の *url.Error は URL をクエリごと文言に含み、
// trace.EndSpan はそれをステータスの説明と exception イベントに記録するので、それらも対象にする。
//
// SpanProcessor の OnStart ではなくエクスポート時に行う。otelhttp のクライアントスパンは
// url.full を開始後に付けるので OnStart では見えず、OnEnd のスパンは読み取り専用で
// 書き換えられない。
type urlRedactingExporter struct {
	sdktrace.SpanExporter
	urlRedactor
}

// urlRedactor は、スパンの属性・ステータス・イベントに規則を当てる。
type urlRedactor struct {
	*util.URLRedactor
}

// newURLRedactingExporter は、URL の秘匿値を伏せてから next へ渡す SpanExporter を返す。
// configuredURLs は、パスも伏せる設定済みの URL（util.URLRedactor を参照）。
func newURLRedactingExporter(
	next sdktrace.SpanExporter, configuredURLs ...string,
) sdktrace.SpanExporter {
	return urlRedactingExporter{
		SpanExporter: next,
		urlRedactor:  urlRedactor{util.NewURLRedactor(configuredURLs...)},
	}
}

// ExportSpans は、BatchSpanProcessor のゴルーチンで動く。属性には呼び出し元が決める文字列（User-Agent
// など）も含まれるので、伏せる処理で panic してもプロセスを止めない。伏せられなかったスパンは送らない。
func (e urlRedactingExporter) ExportSpans(
	ctx context.Context,
	spans []sdktrace.ReadOnlySpan,
) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("telemetry: dropped %d spans: redaction panicked", len(spans))
		}
	}()
	var out []sdktrace.ReadOnlySpan
	for i, span := range spans {
		redacted, changed := e.redactSpan(span)
		if !changed {
			if out != nil {
				out[i] = span
			}
			continue
		}
		if out == nil {
			// 書き換えが要るスパンが出て初めて複製する（大半のスパンは秘匿値を持たない）。
			out = make([]sdktrace.ReadOnlySpan, len(spans))
			copy(out, spans[:i])
		}
		out[i] = redacted
	}
	if out == nil {
		out = spans
	}
	return e.SpanExporter.ExportSpans(ctx, out)
}

// redactedSpan は、属性・ステータス・イベントを差し替えた ReadOnlySpan。
type redactedSpan struct {
	sdktrace.ReadOnlySpan

	attrs  []attribute.KeyValue
	status sdktrace.Status
	events []sdktrace.Event
}

func (s redactedSpan) Attributes() []attribute.KeyValue { return s.attrs }
func (s redactedSpan) Status() sdktrace.Status          { return s.status }
func (s redactedSpan) Events() []sdktrace.Event         { return s.events }

// redactSpan は span が運ぶ URL の秘匿値を伏せる。書き換えが無ければ changed は false。
func (r urlRedactor) redactSpan(
	span sdktrace.ReadOnlySpan,
) (_ sdktrace.ReadOnlySpan, changed bool) {
	attrs, attrsChanged := r.redactURLAttributes(span.Attributes())
	events, eventsChanged := r.redactEvents(span.Events())
	status := span.Status()
	description := r.Text(status.Description)
	statusChanged := description != status.Description
	if !attrsChanged && !eventsChanged && !statusChanged {
		return span, false
	}
	status.Description = description
	return redactedSpan{ReadOnlySpan: span, attrs: attrs, status: status, events: events}, true
}

// redactEvents は events の属性（exception.message など）の秘匿値を伏せる。書き換えが
// 無ければ events をそのまま返す。
func (r urlRedactor) redactEvents(
	events []sdktrace.Event,
) (_ []sdktrace.Event, changed bool) {
	var out []sdktrace.Event
	for i, event := range events {
		attrs, attrsChanged := r.redactURLAttributes(event.Attributes)
		if !attrsChanged {
			continue
		}
		if out == nil {
			out = slices.Clone(events)
		}
		out[i].Attributes = attrs
	}
	if out == nil {
		return events, false
	}
	return out, true
}

// redactURLAttributes は attrs の秘匿値を伏せる。URL 属性は値全体を URL として、ほかの
// 文字列の属性は文中の URL だけを扱う。書き換えが無ければ attrs をそのまま返す
// （changed は false）。
func (r urlRedactor) redactURLAttributes(
	attrs []attribute.KeyValue,
) (_ []attribute.KeyValue, changed bool) {
	var out []attribute.KeyValue
	for i, kv := range attrs {
		if kv.Value.Type() != attribute.STRING {
			continue
		}
		value := kv.Value.AsString()
		var replaced string
		switch kv.Key {
		case attrURLQuery:
			replaced = util.RedactQuery(value)
		case attrURLFull, attrHTTPURL, attrHTTPTarget, attrResourceURI:
			replaced = r.URL(value)
		default:
			replaced = r.Text(value)
		}
		if replaced == value {
			continue
		}
		if out == nil {
			out = slices.Clone(attrs)
		}
		out[i] = kv.Key.String(replaced)
	}
	if out == nil {
		return attrs, false
	}
	return out, true
}
