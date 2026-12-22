package telemetry

import (
	"context"
	"net/url"
	"slices"
	"strings"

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
)

// urlRedactingExporter は、スパンの URL 属性から秘匿値を取り除いてからエクスポートする。
//
// otelhttp はクエリ文字列をそのまま記録し、伏せるのは署名付き URL の一部のキーだけ
// （X-Amz-Signature など）。ゲートウェイの OAuth コールバック
// （/oauth/callback?code=...&state=...）や、上流の認可サーバーへのリクエストの URL には
// 認可コードや state が載るので、そのままではトレースのバックエンドへ送られる。
// アクセスログ（middleware.Logging）と同じ規則（util.RedactRequestURI）で値を伏せる。
//
// SpanProcessor の OnStart ではなくエクスポート時に行う。otelhttp のクライアントスパンは
// url.full を開始後に付けるので OnStart では見えず、OnEnd のスパンは読み取り専用で
// 書き換えられない。
type urlRedactingExporter struct {
	sdktrace.SpanExporter
}

// newURLRedactingExporter は、URL 属性の秘匿値を伏せてから next へ渡す SpanExporter を返す。
func newURLRedactingExporter(next sdktrace.SpanExporter) sdktrace.SpanExporter {
	return urlRedactingExporter{SpanExporter: next}
}

func (e urlRedactingExporter) ExportSpans(
	ctx context.Context,
	spans []sdktrace.ReadOnlySpan,
) error {
	var out []sdktrace.ReadOnlySpan
	for i, span := range spans {
		attrs, changed := redactURLAttributes(span.Attributes())
		if !changed {
			if out != nil {
				out[i] = span
			}
			continue
		}
		if out == nil {
			// 書き換えが要るスパンが出て初めて複製する（大半のスパンは URL 属性を持たない）。
			out = make([]sdktrace.ReadOnlySpan, len(spans))
			copy(out, spans[:i])
		}
		out[i] = redactedSpan{ReadOnlySpan: span, attrs: attrs}
	}
	if out == nil {
		out = spans
	}
	return e.SpanExporter.ExportSpans(ctx, out)
}

// redactedSpan は、属性だけを差し替えた ReadOnlySpan。
type redactedSpan struct {
	sdktrace.ReadOnlySpan

	attrs []attribute.KeyValue
}

func (s redactedSpan) Attributes() []attribute.KeyValue { return s.attrs }

// redactURLAttributes は attrs の URL 属性の秘匿値を伏せる。書き換えが無ければ attrs を
// そのまま返す（changed は false）。
func redactURLAttributes(attrs []attribute.KeyValue) (_ []attribute.KeyValue, changed bool) {
	var out []attribute.KeyValue
	for i, kv := range attrs {
		if kv.Value.Type() != attribute.STRING {
			continue
		}
		value := kv.Value.AsString()
		var replaced string
		switch kv.Key {
		case attrURLQuery:
			replaced = redactQuery(value)
		case attrURLFull, attrHTTPURL, attrHTTPTarget:
			replaced = redactURL(value)
		default:
			continue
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

// redactQuery は、クエリ文字列（先頭の "?" なし）の秘匿パラメータの値を伏せる。
func redactQuery(rawQuery string) string {
	if rawQuery == "" {
		return rawQuery
	}
	return strings.TrimPrefix(util.RedactRequestURI("?"+rawQuery), "?")
}

// redactURL は、URL（絶対 URL、またはパスとクエリ）の秘匿パラメータの値と、
// userinfo のパスワードを伏せる。
func redactURL(rawURL string) string {
	if u, err := url.Parse(rawURL); err == nil && u.User != nil {
		if _, hasPassword := u.User.Password(); hasPassword {
			u.User = url.UserPassword(u.User.Username(), "REDACTED")
			rawURL = u.String()
		}
	}
	if !strings.Contains(rawURL, "?") {
		return rawURL
	}
	return util.RedactRequestURI(rawURL)
}
