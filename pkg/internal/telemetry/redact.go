package telemetry

import (
	"context"
	"net/url"
	"regexp"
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

const redactedValue = "REDACTED"

// urlInText は、文章（エラー文など）に含まれる絶対 URL に一致する。
var urlInText = regexp.MustCompile("(?i)\\b[a-z][a-z0-9+.-]*://[^\\s\"'<>`]+")

// urlRedactingExporter は、スパンが運ぶ URL から秘匿値を取り除いてからエクスポートする。
//
// otelhttp はクエリ文字列をそのまま記録し、伏せるのは署名付き URL の一部のキーだけ
// （X-Amz-Signature など）。ゲートウェイの OAuth コールバック
// （/oauth/callback?code=...&state=...）や、上流の認可サーバーへのリクエストの URL には
// 認可コードや state が載るので、そのままではトレースのバックエンドへ送られる。
// アクセスログ（middleware.Logging）と同じ規則（util.RedactRequestURI）で値を伏せる。
//
// URL は属性のほか、エラー文にも載る。net/http の *url.Error は URL をクエリごと文言に含み、
// trace.EndSpan はそれをステータスの説明と exception イベントに記録するので、それらも対象にする。
//
// SpanProcessor の OnStart ではなくエクスポート時に行う。otelhttp のクライアントスパンは
// url.full を開始後に付けるので OnStart では見えず、OnEnd のスパンは読み取り専用で
// 書き換えられない。
type urlRedactingExporter struct {
	sdktrace.SpanExporter
}

// newURLRedactingExporter は、URL の秘匿値を伏せてから next へ渡す SpanExporter を返す。
func newURLRedactingExporter(next sdktrace.SpanExporter) sdktrace.SpanExporter {
	return urlRedactingExporter{SpanExporter: next}
}

func (e urlRedactingExporter) ExportSpans(
	ctx context.Context,
	spans []sdktrace.ReadOnlySpan,
) error {
	var out []sdktrace.ReadOnlySpan
	for i, span := range spans {
		redacted, changed := redactSpan(span)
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
func redactSpan(span sdktrace.ReadOnlySpan) (_ sdktrace.ReadOnlySpan, changed bool) {
	attrs, attrsChanged := redactURLAttributes(span.Attributes())
	events, eventsChanged := redactEvents(span.Events())
	status := span.Status()
	description := redactText(status.Description)
	statusChanged := description != status.Description
	if !attrsChanged && !eventsChanged && !statusChanged {
		return span, false
	}
	status.Description = description
	return redactedSpan{ReadOnlySpan: span, attrs: attrs, status: status, events: events}, true
}

// redactEvents は events の属性（exception.message など）の秘匿値を伏せる。書き換えが
// 無ければ events をそのまま返す。
func redactEvents(events []sdktrace.Event) (_ []sdktrace.Event, changed bool) {
	var out []sdktrace.Event
	for i, event := range events {
		attrs, attrsChanged := redactURLAttributes(event.Attributes)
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
			replaced = redactText(value)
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
	rawURL = redactUserinfo(rawURL)
	// フラグメントはクエリの一部ではないので、分けてから伏せる。OAuth の implicit flow の
	// ようにフラグメントにトークンが載る場合だけ、クエリと同じ規則で置き換える。
	base, fragment, hasFragment := strings.Cut(rawURL, "#")
	if strings.Contains(base, "?") {
		base = util.RedactRequestURI(base)
	}
	if !hasFragment {
		return base
	}
	if redacted := redactQuery(fragment); addsRedaction(fragment, redacted) {
		fragment = redacted
	}
	return base + "#" + fragment
}

// redactUserinfo は、URL の userinfo のパスワードを伏せる。
func redactUserinfo(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		// 解析できない URL では userinfo の範囲を決められない。漏らさないよう、
		// "://" から最後の "@" までをまとめて伏せる。
		scheme, rest, ok := strings.Cut(rawURL, "://")
		at := strings.LastIndex(rest, "@")
		if !ok || at < 0 {
			return rawURL
		}
		return scheme + "://" + redactedValue + rest[at:]
	}
	if _, hasPassword := u.User.Password(); !hasPassword {
		return rawURL
	}
	u.User = url.UserPassword(u.User.Username(), redactedValue)
	return u.String()
}

// redactText は、文章に含まれる絶対 URL の秘匿値を伏せる。秘匿値の無い URL は、
// 前後の記号を巻き込んで書き換えないようにそのまま残す。
func redactText(text string) string {
	if !strings.Contains(text, "://") {
		return text
	}
	return urlInText.ReplaceAllStringFunc(text, func(rawURL string) string {
		if redacted := redactURL(rawURL); addsRedaction(rawURL, redacted) {
			return redacted
		}
		return rawURL
	})
}

// addsRedaction は、after で伏せた値が before より増えたかを返す。
func addsRedaction(before, after string) bool {
	return strings.Count(after, redactedValue) > strings.Count(before, redactedValue)
}
