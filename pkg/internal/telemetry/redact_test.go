package telemetry

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// newRedactingTracerProvider は、NewTracerProvider と同じく伏せ字のエクスポーターを通す
// TracerProvider と、エクスポートされたスパンの記録先を返す。
func newRedactingTracerProvider(
	t *testing.T,
) (*sdktrace.TracerProvider, *tracetest.InMemoryExporter) {
	t.Helper()
	exporter := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithSyncer(newURLRedactingExporter(exporter)),
	)
	t.Cleanup(func() { _ = tp.Shutdown(t.Context()) })
	return tp, exporter
}

func spanAttr(t *testing.T, span tracetest.SpanStub, key string) string {
	t.Helper()
	for _, kv := range span.Attributes {
		if string(kv.Key) == key {
			return kv.Value.AsString()
		}
	}
	return ""
}

func requireNoSecret(t *testing.T, span tracetest.SpanStub, secrets ...string) {
	t.Helper()
	for _, kv := range span.Attributes {
		if kv.Value.Type() != attribute.STRING {
			continue
		}
		for _, secret := range secrets {
			require.NotContains(t, kv.Value.AsString(), secret, string(kv.Key))
		}
	}
}

// OAuth コールバックの認可コードと state が、サーバースパンに記録されない。
func TestURLRedactingExporter_ServerSpan_RedactsCodeAndState(t *testing.T) {
	tp, exporter := newRedactingTracerProvider(t)
	handler := otelhttp.NewHandler(
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}),
		"gateway",
		otelhttp.WithTracerProvider(tp),
	)

	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodGet,
		"/oauth/callback?code=UPSTREAM-AUTH-CODE&state=SESSION-STATE&server=petstore",
		nil,
	)
	handler.ServeHTTP(httptest.NewRecorder(), req)

	spans := exporter.GetSpans()
	require.Len(t, spans, 1)
	requireNoSecret(t, spans[0], "UPSTREAM-AUTH-CODE", "SESSION-STATE")
	// 秘匿でないパラメータは残す。
	require.Contains(t, spanAttr(t, spans[0], "url.query"), "server=petstore")
	require.Contains(t, spanAttr(t, spans[0], "url.query"), "code=REDACTED")
}

// 外向きのリクエスト（上流の認可サーバーなど）の URL の秘匿値も、クライアントスパンに
// 記録されない。
func TestURLRedactingExporter_ClientSpan_RedactsURLFull(t *testing.T) {
	t.Setenv("TEST", "true")
	tp, exporter := newRedactingTracerProvider(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(upstream.Close)

	client := &http.Client{Transport: otelhttp.NewTransport(
		http.DefaultTransport, otelhttp.WithTracerProvider(tp),
	)}
	req, err := http.NewRequestWithContext(
		t.Context(),
		http.MethodGet,
		upstream.URL+"/authorize?client_id=abc&state=SESSION-STATE&code_challenge=PKCE-CHALLENGE",
		nil,
	)
	require.NoError(t, err)
	resp, err := client.Do(req)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())

	spans := exporter.GetSpans()
	require.Len(t, spans, 1)
	requireNoSecret(t, spans[0], "SESSION-STATE", "PKCE-CHALLENGE")
	require.Contains(t, spanAttr(t, spans[0], "url.full"), "client_id=abc")
	require.Contains(t, spanAttr(t, spans[0], "url.full"), upstream.URL+"/authorize?")
}

func TestRedactURL(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "no query",
			in:   "https://api.example.com/v1/pets",
			want: "https://api.example.com/v1/pets",
		},
		{
			name: "non-sensitive query is untouched",
			in:   "https://api.example.com/pets?limit=10&status=sold",
			want: "https://api.example.com/pets?limit=10&status=sold",
		},
		{name: "api key in query", in: "https://mcp.example.com/mcp?api_key=SECRET",
			want: "https://mcp.example.com/mcp?api_key=REDACTED"},
		{
			name: "path and query",
			in:   "/oauth/callback?code=abc&x=1",
			want: "/oauth/callback?code=REDACTED&x=1",
		},
		{name: "userinfo password", in: "https://user:p4ss@example.com/x",
			want: "https://user:REDACTED@example.com/x"},
		{name: "unparsable query", in: "/x?a=%zz", want: "/x?REDACTED"},
		{
			name: "fragment is kept out of the query",
			in:   "https://api.example.com/pets?limit=10#details",
			want: "https://api.example.com/pets?limit=10#details",
		},
		{
			name: "secret query with fragment",
			in:   "https://api.example.com/pets?api_key=SECRET#details",
			want: "https://api.example.com/pets?api_key=REDACTED#details",
		},
		{
			name: "token in fragment",
			in:   "https://app.example.com/cb#access_token=SECRET&token_type=bearer",
			want: "https://app.example.com/cb#access_token=REDACTED&token_type=bearer",
		},
		{
			name: "userinfo password in unparsable URL",
			in:   "https://user:p4%ss@example.com/x?limit=10",
			want: "https://REDACTED@example.com/x?limit=10",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, redactURL(tt.in))
		})
	}
}

func TestRedactQuery(t *testing.T) {
	require.Empty(t, redactQuery(""))
	require.Equal(t, "limit=10", redactQuery("limit=10"))
	require.Equal(t, "code=REDACTED&server=a", redactQuery("server=a&code=xyz"))
	require.Equal(t, "REDACTED", redactQuery("a=%zz"))
}

// URL 属性を持たないスパンと、秘匿値の無いスパンは、そのまま（複製せずに）渡す。
func TestRedactURLAttributes_Unchanged_ReturnsSameSlice(t *testing.T) {
	attrs := []attribute.KeyValue{
		attribute.String("url.full", "https://api.example.com/pets?limit=10"),
		attribute.Int("http.response.status_code", 200),
		attribute.String("tool", "listpets"),
	}
	got, changed := redactURLAttributes(attrs)
	require.False(t, changed)
	require.Equal(t, attrs, got)

	// 書き換えるときは元のスライスを変えない（スパンが保持する属性を壊さない）。
	withSecret := []attribute.KeyValue{attribute.String("url.query", "code=abc")}
	got, changed = redactURLAttributes(withSecret)
	require.True(t, changed)
	require.Equal(t, "code=REDACTED", got[0].Value.AsString())
	require.Equal(t, "code=abc", withSecret[0].Value.AsString())
}

func TestRedactText(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "no URL", in: "code=abc is not a URL", want: "code=abc is not a URL"},
		{
			name: "url.Error",
			in:   `Post "https://mcp.example.com/mcp?api_key=SECRET": dial tcp: refused`,
			want: `Post "https://mcp.example.com/mcp?api_key=REDACTED": dial tcp: refused`,
		},
		{
			name: "presigned URL",
			in:   `Get "https://b.s3.amazonaws.com/k?X-Amz-Signature=SECRET": dial tcp: refused`,
			want: `Get "https://b.s3.amazonaws.com/k?X-Amz-Signature=REDACTED": dial tcp: refused`,
		},
		{
			name: "URL without secrets keeps surrounding punctuation",
			in:   "fetch failed (https://api.example.com/pets?limit=10), retrying",
			want: "fetch failed (https://api.example.com/pets?limit=10), retrying",
		},
		{
			name: "multiple URLs",
			in:   "https://a.example.com/?token=S1 then redis://:S2@cache:6379/0",
			want: "https://a.example.com/?token=REDACTED then redis://:REDACTED@cache:6379/0",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, redactText(tt.in))
		})
	}
}

// 接続に失敗したバックエンドの URL は、エラー文としてステータスと exception イベントにも
// 載る。URL 属性だけを伏せても、そこから秘匿値が漏れる。
func TestURLRedactingExporter_ErrorStatusAndEvent_RedactURL(t *testing.T) {
	tp, exporter := newRedactingTracerProvider(t)
	backend := httptest.NewServer(http.NotFoundHandler())
	backendURL := backend.URL
	backend.Close() // 以後の接続は拒否される

	req, err := http.NewRequestWithContext(
		t.Context(), http.MethodPost, backendURL+"/mcp?api_key=SECRET-KEY", nil,
	)
	require.NoError(t, err)
	_, callErr := http.DefaultClient.Do(req) //nolint:bodyclose // 接続に失敗するので応答は無い
	require.ErrorContains(t, callErr, "SECRET-KEY")

	_, span := tp.Tracer("test").Start(t.Context(), "call")
	span.RecordError(callErr)
	span.SetStatus(codes.Error, callErr.Error())
	span.End()

	spans := exporter.GetSpans()
	require.Len(t, spans, 1)
	require.Equal(t, codes.Error, spans[0].Status.Code)
	require.Contains(t, spans[0].Status.Description, "api_key=REDACTED")
	require.NotContains(t, spans[0].Status.Description, "SECRET-KEY")
	require.Len(t, spans[0].Events, 1)
	for _, kv := range spans[0].Events[0].Attributes {
		require.NotContains(t, kv.Value.AsString(), "SECRET-KEY", string(kv.Key))
	}
}
