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
	t *testing.T, configuredURLs ...string,
) (*sdktrace.TracerProvider, *tracetest.InMemoryExporter) {
	t.Helper()
	exporter := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithSyncer(newURLRedactingExporter(exporter, configuredURLs...)),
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

// 保存したファイルは、ID を知っていれば認証なしで取得できるので、サーバースパンに ID を残さない。
func TestURLRedactingExporter_ServerSpan_RedactsMediaID(t *testing.T) {
	tp, exporter := newRedactingTracerProvider(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/media/download/{id}", func(http.ResponseWriter, *http.Request) {})
	handler := otelhttp.NewHandler(mux, "gateway", otelhttp.WithTracerProvider(tp))

	const id = "01931b1e-7c4a-7000-8000-0123456789ab.pdf"
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/media/download/"+id, nil)
	handler.ServeHTTP(httptest.NewRecorder(), req)

	spans := exporter.GetSpans()
	require.Len(t, spans, 1)
	require.NotContains(t, spans[0].Name, id)
	requireNoSecret(t, spans[0], id)
	require.Equal(t, "/media/download/REDACTED", spanAttr(t, spans[0], "url.path"))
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

// 保存したファイルの署名付き URL が引数に渡されると、ゲートウェイが取得する。そのスパンにも ID を残さない。
func TestURLRedactingExporter_ClientSpan_RedactsPresignedMediaID(t *testing.T) {
	t.Setenv("TEST", "true")
	tp, exporter := newRedactingTracerProvider(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(upstream.Close)

	client := &http.Client{Transport: otelhttp.NewTransport(
		http.DefaultTransport, otelhttp.WithTracerProvider(tp),
	)}
	const id = "01931b1e-7c4a-7000-8000-0123456789ab.pdf"
	req, err := http.NewRequestWithContext(
		t.Context(),
		http.MethodGet,
		upstream.URL+"/bucket/files/"+id+
			"?X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Expires=60&x-id=GetObject&X-Amz-Signature=SIG",
		nil,
	)
	require.NoError(t, err)
	resp, err := client.Do(req)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())

	spans := exporter.GetSpans()
	require.Len(t, spans, 1)
	requireNoSecret(t, spans[0], id, "SIG")
	require.Contains(t, spanAttr(t, spans[0], "url.full"), "/bucket/files/REDACTED?")
}

// URL 属性を持たないスパンと、秘匿値の無いスパンは、そのまま（複製せずに）渡す。
func TestRedactURLAttributes_Unchanged_ReturnsSameSlice(t *testing.T) {
	attrs := []attribute.KeyValue{
		attribute.String("url.full", "https://api.example.com/pets?limit=10"),
		attribute.Int("http.response.status_code", 200),
		attribute.String("tool", "listpets"),
	}
	got, changed := urlRedactor{}.redactURLAttributes(attrs)
	require.False(t, changed)
	require.Equal(t, attrs, got)

	// 書き換えるときは元のスライスを変えない（スパンが保持する属性を壊さない）。
	withSecret := []attribute.KeyValue{attribute.String("url.query", "code=abc")}
	got, changed = urlRedactor{}.redactURLAttributes(withSecret)
	require.True(t, changed)
	require.Equal(t, "code=REDACTED", got[0].Value.AsString())
	require.Equal(t, "code=abc", withSecret[0].Value.AsString())
}

// MCP のリソースの URI は "://" を含まないことがある。
func TestRedactURLAttributes_ResourceURI_RedactsOpaqueURI(t *testing.T) {
	got, changed := urlRedactor{}.redactURLAttributes([]attribute.KeyValue{
		attribute.String("resource-uri", "memo:x?token=SECRET"),
	})
	require.True(t, changed)
	require.Equal(t, "memo:x?token=REDACTED", got[0].Value.AsString())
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

// 設定したバックエンドの URL のパスにある API キーが、成功しても失敗しても記録されない。
func TestURLRedactingExporter_ClientSpan_RedactsConfiguredPath(t *testing.T) {
	backend := httptest.NewServer(http.NotFoundHandler())
	configured := backend.URL + "/s/SECRETKEY/mcp"
	tp, exporter := newRedactingTracerProvider(t, configured)
	httpClient := &http.Client{
		Transport: otelhttp.NewTransport(http.DefaultTransport, otelhttp.WithTracerProvider(tp)),
	}
	call := func() error {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, configured, nil)
		require.NoError(t, err)
		res, err := httpClient.Do(req)
		if err != nil {
			return err
		}
		return res.Body.Close()
	}
	require.NoError(t, call())
	backend.Close()
	callErr := call()
	require.Error(t, callErr)
	_, span := tp.Tracer("test").Start(t.Context(), "tools/call")
	span.RecordError(callErr)
	span.SetStatus(codes.Error, callErr.Error())
	span.End()

	spans := exporter.GetSpans()
	require.Len(t, spans, 3)
	require.Equal(t, backend.URL+"/s/REDACTED/mcp", spanAttr(t, spans[0], "url.full"))
	for _, s := range spans {
		requireNoSecret(t, s, "SECRETKEY")
		require.NotContains(t, s.Status.Description, "SECRETKEY")
		for _, event := range s.Events {
			for _, kv := range event.Attributes {
				require.NotContains(t, kv.Value.String(), "SECRETKEY")
			}
		}
	}
}

// 伏せる処理が panic しても、プロセスを止めず、伏せていないスパンも送らない。
func TestURLRedactingExporter_PanicDropsBatch(t *testing.T) {
	inner := tracetest.NewInMemoryExporter()
	exporter := newURLRedactingExporter(inner)
	err := exporter.ExportSpans(t.Context(), []sdktrace.ReadOnlySpan{nil})
	require.ErrorContains(t, err, "dropped 1 spans")
	require.Empty(t, inner.GetSpans())
}
