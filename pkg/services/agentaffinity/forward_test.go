package agentaffinity

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	domainedge "github.com/nonchan7720/manifold/pkg/domain/edge"
	"github.com/nonchan7720/manifold/pkg/infrastructure/store"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/metric/noop"
)

var testSecret = []byte("0123456789abcdef0123456789abcdef")

// testPod は 1 つのレプリカ。identityKey を x-agent ヘッダーから取り（実際は
// agentIdentityMiddleware）、Forwarder の後ろのハンドラは自分の名前を返す。
type testPod struct {
	name      string
	srv       *httptest.Server
	registry  *Registry
	forwarder *Forwarder
	// sawMarker は後ろのハンドラが ForwardedHeader を見たか（剥がされているべき）。
	sawMarker bool
}

func newTestPod(t *testing.T, s store.Client, name string, next http.Handler) *testPod {
	t.Helper()
	t.Setenv("TEST", "true")
	pod := &testPod{name: name}
	if next == nil {
		next = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get(ForwardedHeader) != "" {
				pod.sawMarker = true
			}
			_, _ = io.WriteString(w, name)
		})
	}
	var handler http.Handler
	pod.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := domainedge.IdentityKey("agents:" + r.Header.Get("x-agent"))
		handler.ServeHTTP(w, r.WithContext(domainedge.WithIdentityKey(r.Context(), key)))
	}))
	t.Cleanup(pod.srv.Close)
	pod.registry = newStartedRegistry(t, s, name, pod.srv.URL)
	pod.forwarder = NewForwarder(pod.registry, testSecret, http.DefaultTransport,
		noop.NewMeterProvider())
	handler = pod.forwarder.Wrap(testServer, testLease, next)
	return pod
}

func get(t *testing.T, pod *testPod, agent string, header http.Header) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost,
		pod.srv.URL+"/mcp/"+testServer, strings.NewReader(`{"jsonrpc":"2.0"}`))
	require.NoError(t, err)
	maps.Copy(req.Header, header)
	req.Header.Set("x-agent", agent)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close() //nolint: errcheck
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(body)
}

func TestForwarder_SendsAgentToOwnerPod(t *testing.T) {
	s := newTestStore(t)
	a := newTestPod(t, s, "pod-a", nil)
	b := newTestPod(t, s, "pod-b", nil)

	// 最初に届いた Pod が持ち主になり、以降はどの Pod に届いても持ち主が処理する
	_, body := get(t, a, "alice", nil)
	require.Equal(t, "pod-a", body)
	status, body := get(t, b, "alice", nil)
	require.Equal(t, http.StatusOK, status)
	require.Equal(t, "pod-a", body)
	require.False(t, a.sawMarker, "the marker must be stripped before the MCP handler")

	_, body = get(t, b, "bob", nil)
	require.Equal(t, "pod-b", body)
	_, body = get(t, a, "bob", nil)
	require.Equal(t, "pod-b", body)
}

func TestForwarder_TakesOverWhenOwnerStops(t *testing.T) {
	s := newTestStore(t)
	a := newTestPod(t, s, "pod-a", nil)
	b := newTestPod(t, s, "pod-b", nil)

	_, body := get(t, a, "alice", nil)
	require.Equal(t, "pod-a", body)
	a.registry.Stop(t.Context())
	_, body = get(t, b, "alice", nil)
	require.Equal(t, "pod-b", body)
}

func TestForwarder_OwnerUnreachableIs502(t *testing.T) {
	s := newTestStore(t)
	a := newTestPod(t, s, "pod-a", nil)
	b := newTestPod(t, s, "pod-b", nil)

	_, _ = get(t, a, "alice", nil)
	// 生存記録はまだあるが、接続できない（落ちた直後）
	a.srv.Close()
	status, body := get(t, b, "alice", nil)
	require.Equal(t, http.StatusBadGateway, status)
	require.JSONEq(t, `{"error":"owner_unavailable"}`, body)
}

func TestForwarder_IgnoresForgedMarker(t *testing.T) {
	s := newTestStore(t)
	a := newTestPod(t, s, "pod-a", nil)
	b := newTestPod(t, s, "pod-b", nil)
	_, _ = get(t, a, "alice", nil)

	forge := func(value string) http.Header {
		h := http.Header{}
		h.Set(ForwardedHeader, value)
		return h
	}
	// 署名の無い・壊れた・別の鍵の印では、持ち主の判定を飛ばせない
	other := &Forwarder{registry: b.registry, secret: []byte("another-key"), now: time.Now}
	for _, h := range []http.Header{
		forge("v1.0.deadbeef"),
		forge("garbage"),
		forge(other.marker(testServer, "agents:alice", "pod-b")),
	} {
		_, body := get(t, b, "alice", h)
		require.Equal(t, "pod-a", body)
	}
	require.False(t, b.sawMarker)
}

func TestForwarder_ValidMarker(t *testing.T) {
	s := newTestStore(t)
	b := newTestPod(t, s, "pod-b", nil)
	f := b.forwarder
	key := domainedge.IdentityKey("agents:alice")

	marker := f.marker(testServer, key, "pod-b")
	require.True(t, f.validMarker(marker, testServer, key))
	// 別のエージェント・サーバー・宛先の印は通さない
	require.False(t, f.validMarker(marker, testServer, "agents:bob"))
	require.False(t, f.validMarker(marker, "other", key))
	require.False(t, f.validMarker(f.marker(testServer, key, "pod-a"), testServer, key))
	// 古い印は通さない
	f.now = func() time.Time { return time.Now().Add(2 * forwardMarkerMaxAge) }
	require.False(t, f.validMarker(marker, testServer, key))
}

func TestForwarder_StreamsSSEFromOwner(t *testing.T) {
	s := newTestStore(t)
	release := make(chan struct{})
	a := newTestPod(t, s, "pod-a", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "data: first\n\n")
		w.(http.Flusher).Flush() //nolint: forcetypeassert
		<-release
		_, _ = fmt.Fprint(w, "data: second\n\n")
	}))
	b := newTestPod(t, s, "pod-b", nil)
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})

	// alice の持ち主を pod-a にする
	_, _, err := a.registry.Resolve(t.Context(), testServer, "agents:alice", testLease)
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.srv.URL+"/mcp/"+testServer, nil)
	require.NoError(t, err)
	req.Header.Set("x-agent", "alice")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close() //nolint: errcheck
	reader := bufio.NewReader(resp.Body)
	// 持ち主の応答が終わる前に、最初のイベントが届く（バッファしない）
	line, err := reader.ReadString('\n')
	require.NoError(t, err)
	require.Equal(t, "data: first\n", line)
	close(release)
	rest, err := io.ReadAll(reader)
	require.NoError(t, err)
	require.Contains(t, string(rest), "data: second")
}

func TestForwarder_FullOwnerReleasesAgent(t *testing.T) {
	s := newTestStore(t)
	// pod-a は満杯で、エージェントのプロセスを起動できない（mcpsrv が
	// ReleaseOwnership を呼ぶ）
	full := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ReleaseOwnership(r.Context())
		w.WriteHeader(http.StatusServiceUnavailable)
	})
	a := newTestPod(t, s, "pod-a", full)
	b := newTestPod(t, s, "pod-b", nil)

	status, _ := get(t, a, "alice", nil)
	require.Equal(t, http.StatusServiceUnavailable, status)
	// 次のリクエストは、満杯の pod-a へ送られずに pod-b が持ち主になる
	_, body := get(t, b, "alice", nil)
	require.Equal(t, "pod-b", body)
	status, body = get(t, a, "alice", nil)
	require.Equal(t, http.StatusOK, status)
	require.Equal(t, "pod-b", body)
}

func TestForwarder_FullOwnerReleasesForwardedAgent(t *testing.T) {
	s := newTestStore(t)
	var full atomic.Bool
	a := newTestPod(t, s, "pod-a", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if full.Load() {
			ReleaseOwnership(r.Context())
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = io.WriteString(w, "pod-a")
	}))
	b := newTestPod(t, s, "pod-b", nil)

	_, body := get(t, a, "alice", nil)
	require.Equal(t, "pod-a", body)
	// pod-a のプロセスが落ち、作り直そうとしたら満杯だった（転送されてきた要求）
	full.Store(true)
	status, _ := get(t, b, "alice", nil)
	require.Equal(t, http.StatusServiceUnavailable, status)
	_, body = get(t, b, "alice", nil)
	require.Equal(t, "pod-b", body)
}
