package mcpsrv

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonchan7720/manifold/pkg/config"
	domainedge "github.com/nonchan7720/manifold/pkg/domain/edge"
	edgeservices "github.com/nonchan7720/manifold/pkg/services/edge"
	"github.com/stretchr/testify/require"
)

func TestParseDeviceEvent(t *testing.T) {
	for name, tc := range map[string]struct {
		payload string
		params  string
		want    bool
	}{
		"event":          {`{"method":"notifications/device/event","params":{"a":1}}`, `{"a":1}`, true},
		"escaped slash":  {`{"method":"notifications\/device\/event","params":{}}`, `{}`, true},
		"escaped letter": {`{"method":"notifications/\u0064evice/event","params":{}}`, `{}`, true},
		"no params":      {`{"method":"notifications/device/event"}`, ``, true},
		"request":        {`{"id":1,"method":"notifications/device/event"}`, ``, false},
		"another method": {`{"method":"notifications/device/events"}`, ``, false},
		"tool result":    {`{"id":1,"result":{"text":"notifications/device/event"}}`, ``, false},
		"batch":          {`[{"method":"notifications/device/event"}]`, ``, false},
		"broken":         {`{"method":"notifications/device/event"`, ``, false},
	} {
		t.Run(name, func(t *testing.T) {
			params, ok := ParseDeviceEvent(json.RawMessage(tc.payload))
			require.Equal(t, tc.want, ok)
			if ok {
				require.Equal(t, tc.params, string(params))
			}
		})
	}
}

// stalledWriter は、release が閉じるまでどの書き込みも終わらない監査ログの出力先。
type stalledWriter struct {
	release chan struct{}
	mu      sync.Mutex
	lines   []string
}

func (w *stalledWriter) Write(p []byte) (int, error) {
	<-w.release
	w.mu.Lock()
	defer w.mu.Unlock()
	w.lines = append(w.lines, string(p))
	return len(p), nil
}

// 監査ログの出力先が詰まっても、接続の読み取りループを止めない。溜める数には上限がある。
func TestRecordDeviceEvent_StalledAudit_DoesNotBlock(t *testing.T) {
	w := &stalledWriter{release: make(chan struct{})}
	g := NewReverseGateway(nil, nil, config.EdgeConfig{}, nil,
		WithDeviceEventAudit(newAuditLoggerTo(w, config.AuthzHeaders{}, true)))
	keys := []domainedge.IdentityKey{domainedge.StaticIdentityKey}

	const devices = 6
	sent := make(chan struct{})
	go func() {
		defer close(sent)
		for i := range devices {
			device := &EdgeDevice{id: "dev_" + string(rune('a'+i))}
			for range deviceMaxEventsPerMinute {
				g.RecordDeviceEvent(t.Context(), keys, device, json.RawMessage(`{"type":"t"}`))
			}
		}
	}()
	select {
	case <-sent:
	case <-time.After(5 * time.Second):
		t.Fatal("RecordDeviceEvent must not wait for the audit log")
	}

	close(w.release)
	written := func() int {
		w.mu.Lock()
		defer w.mu.Unlock()
		return len(w.lines)
	}
	require.Eventually(t, func() bool {
		g.deviceEventQueue.mu.Lock()
		defer g.deviceEventQueue.mu.Unlock()
		return !g.deviceEventQueue.running
	}, 5*time.Second, 5*time.Millisecond)
	// 書き込み中の 1 件は、順番待ちには数えない。
	require.GreaterOrEqual(t, written(), deviceMaxQueuedEvents)
	require.LessOrEqual(t, written(), deviceMaxQueuedEvents+1)
	require.Contains(t, w.lines[0], "dev_a")
	require.Contains(t, w.lines[deviceMaxEventsPerMinute], "dev_b")
}

// stallLogs は、アプリケーションログの出力先を、詰まったものに替える。
func stallLogs(t *testing.T) *stalledWriter {
	t.Helper()
	w := &stalledWriter{release: make(chan struct{})}
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })
	slog.SetDefault(slog.New(slog.NewTextHandler(w, nil)))
	return w
}

// アプリケーションログだけが詰まっても、監査ログには書き続け、終了もできる。
func TestRecordDeviceEvent_StalledLog_DoesNotStopAudit(t *testing.T) {
	w := stallLogs(t)
	var audit bytes.Buffer
	g := NewReverseGateway(nil, nil, config.EdgeConfig{}, nil,
		WithDeviceEventAudit(newAuditLoggerTo(&audit, config.AuthzHeaders{}, true)))
	// 監査ログを書くゴルーチンがログを出しても、監査ログの書き込みは止まらない。
	require.True(t, g.deviceEventQueue.push(func() { panic("boom") }))
	for _, params := range []string{`{"type":1}`, `{"type":"first"}`, `{"type":1}`, `{"type":"last"}`} {
		g.RecordDeviceEvent(t.Context(), []domainedge.IdentityKey{domainedge.StaticIdentityKey},
			&EdgeDevice{id: "dev_1"}, json.RawMessage(params))
	}

	closed := make(chan struct{})
	go func() {
		defer close(closed)
		g.Close(t.Context())
	}()
	select {
	case <-closed:
	case <-time.After(deviceEventFlushTimeout):
		close(w.release)
		t.Fatal("Close must not wait for the application log")
	}
	require.Contains(t, audit.String(), `"type":"first"`)
	require.Contains(t, audit.String(), `"type":"last"`)

	close(w.release)
	g.deviceEventQueue.logs.wait(t.Context())
	require.Equal(t, 2, warnedTimes(t, w.lines, "invalid device event"))
	require.Equal(t, 1, warnedTimes(t, w.lines, "panicked"))
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("no space left on device") }

// 監査ログに書けなかったイベントは、捨てたものと同じように件数を知らせる。
func TestRecordDeviceEvent_FailedWrite_IsLogged(t *testing.T) {
	w := stallLogs(t)
	close(w.release)
	g := NewReverseGateway(nil, nil, config.EdgeConfig{}, nil,
		WithDeviceEventAudit(newAuditLoggerTo(failingWriter{}, config.AuthzHeaders{}, false)))
	for range 3 {
		g.RecordDeviceEvent(t.Context(), []domainedge.IdentityKey{"user:a", "user:b"},
			&EdgeDevice{id: "dev_1"}, json.RawMessage(`{"type":"x"}`))
	}
	g.Close(t.Context())
	require.Equal(t, 3, warnedTimes(t, w.lines, "no space left on device"))
}

// 監査ログが詰まったまま終了するときは、待つのを諦め、書けなかった件数を知らせる。
func TestReverseGateway_Close_StalledAudit_ReportsLostEvents(t *testing.T) {
	w := stallLogs(t)
	close(w.release)
	synctest.Test(t, func(t *testing.T) {
		audit := &stalledWriter{release: make(chan struct{})}
		defer close(audit.release)
		g := NewReverseGateway(nil, nil, config.EdgeConfig{}, nil,
			WithDeviceEventAudit(newAuditLoggerTo(audit, config.AuthzHeaders{}, false)))
		for range 3 {
			g.RecordDeviceEvent(t.Context(), []domainedge.IdentityKey{"user:a"},
				&EdgeDevice{id: "dev_1"}, json.RawMessage(`{"type":"x"}`))
		}
		start := time.Now()
		g.Close(t.Context())
		require.Equal(t, deviceEventFlushTimeout, time.Since(start))
	})
	require.Equal(t, 3, warnedTimes(t, w.lines, "before shutdown"))
}

// 捨てたことの警告も、読み取りループからは書かない。監査ログとアプリケーションログは、どちらも標準出力に
// 出せるので、一緒に詰まる。
func TestRecordDeviceEvent_StalledLog_DoesNotBlock(t *testing.T) {
	w := stallLogs(t)
	g := NewReverseGateway(nil, nil, config.EdgeConfig{}, nil,
		WithDeviceEventAudit(newAuditLoggerTo(w, config.AuthzHeaders{}, true)))
	record := func(id, params string) {
		g.RecordDeviceEvent(t.Context(), []domainedge.IdentityKey{domainedge.StaticIdentityKey},
			&EdgeDevice{id: id}, json.RawMessage(params))
	}

	sent := make(chan struct{})
	go func() {
		defer close(sent)
		record("dev_long", `{"type":"`+strings.Repeat("x", deviceMaxLabelLen+1)+`"}`)
		record("dev_long", `{"type":1}`)
		for range deviceMaxEventsPerMinute + 2 {
			record("dev_many", `{"type":"t"}`)
		}
		for i := range deviceMaxQueuedEvents + 2 {
			record("dev_"+strconv.Itoa(i), `{"type":"t"}`)
		}
	}()
	select {
	case <-sent:
	case <-time.After(5 * time.Second):
		close(w.release)
		t.Fatal("RecordDeviceEvent must not wait for the application log")
	}
	close(w.release)
	require.Zero(t, g.deviceEventQueue.close(t.Context()))
	g.deviceEventQueue.logs.wait(t.Context())

	w.mu.Lock()
	defer w.mu.Unlock()
	logged := strings.Join(w.lines, "")
	require.Contains(t, logged, `msg="ignoring an invalid device event" deviceId=dev_long`)
	require.Contains(
		t,
		logged,
		`msg="dropping device events: too many in a minute" deviceId=dev_many`,
	)
	require.Contains(t, logged, `msg="dropping a device event: the audit queue is full or closed"`)
	require.Equal(t, 2, warnedTimes(t, w.lines, "invalid device event"))
	require.Equal(t, 1, warnedTimes(t, w.lines, "too many in a minute"))
	// 受け付けた数と、満杯で捨てた数の合計は、送った数になる。
	require.Equal(t, deviceMaxEventsPerMinute+deviceMaxQueuedEvents+2,
		strings.Count(logged, `"event":"device_event"`)+warnedTimes(t, w.lines, "queue is full"))
}

// warnedTimes は、lines のうち message を含む警告の count を合計する。
func warnedTimes(t *testing.T, lines []string, message string) int {
	t.Helper()
	total := 0
	for _, line := range lines {
		if !strings.Contains(line, message) {
			continue
		}
		_, times, ok := strings.Cut(strings.TrimSpace(line), "count=")
		require.True(t, ok, line)
		n, err := strconv.Atoi(times)
		require.NoError(t, err)
		total += n
	}
	return total
}

// data には個人情報が入りうるので、includeArguments が false なら大きさも含めて残さない。
// type と at も、アプリが決める値なので伏せる対象にする。
func TestRecordDeviceEvent_Privacy(t *testing.T) {
	for name, tt := range map[string]struct {
		includeArguments bool
		data             string
		want             map[string]any
	}{
		"data is left out":               {false, `{"body":"hello"}`, map[string]any{}},
		"size of large data is left out": {false, `"` + strings.Repeat("x", 20<<10) + `"`, map[string]any{}},
		"data is recorded with arguments": {true, `{"body":"hello"}`, map[string]any{
			"data": map[string]any{"body": "hello"},
		}},
		"size of large data is recorded": {true, `"` + strings.Repeat("x", 20<<10) + `"`, map[string]any{
			"data_omitted_bytes": float64(20<<10 + 2),
		}},
	} {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			logger := newAuditLoggerTo(&out, config.AuthzHeaders{}, tt.includeArguments)
			redactor, err := newAuditRedactor(
				config.AuditRedactConfig{Patterns: []string{`sk-\w+`}},
			)
			require.NoError(t, err)
			logger.redactor = redactor
			g := NewReverseGateway(nil, nil, config.EdgeConfig{}, nil, WithDeviceEventAudit(logger))
			g.RecordDeviceEvent(
				t.Context(), []domainedge.IdentityKey{"someone"}, &EdgeDevice{id: "dev_1"},
				json.RawMessage(`{"type":"t sk-abc","at":"now sk-abc","data":`+tt.data+`}`),
			)
			g.Close(t.Context())

			var got map[string]any
			require.NoError(t, json.Unmarshal(out.Bytes(), &got))
			for _, key := range []string{"time", "level", "msg"} {
				delete(got, key)
			}
			want := map[string]any{
				"event": "device_event", "device": "dev_1", "identity": "someone",
				"type": "t " + config.AuditRedactReplacement,
				"at":   "now " + config.AuditRedactReplacement,
			}
			maps.Copy(want, tt.want)
			require.Equal(t, want, got)
		})
	}
}

// 長すぎる type と at は、切れ目にかかった秘匿値を伏せられないので、切り詰めずに捨てる。
func TestRecordDeviceEvent_TooLongLabel_IsDropped(t *testing.T) {
	fits := strings.Repeat("x", deviceMaxLabelLen-10)
	for name, tt := range map[string]struct {
		event   map[string]string
		written bool
	}{
		"longest type": {map[string]string{"type": fits + " sk-abcdef"}, true},
		"long type":    {map[string]string{"type": fits + " sk-abcdefg"}, false},
		"long at":      {map[string]string{"type": "t", "at": fits + " sk-abcdefg"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			logger := newAuditLoggerTo(&out, config.AuthzHeaders{}, false)
			redactor, err := newAuditRedactor(
				config.AuditRedactConfig{Patterns: []string{`sk-\w{6,}`}},
			)
			require.NoError(t, err)
			logger.redactor = redactor
			g := NewReverseGateway(nil, nil, config.EdgeConfig{}, nil, WithDeviceEventAudit(logger))
			raw, err := json.Marshal(tt.event)
			require.NoError(t, err)
			g.RecordDeviceEvent(
				t.Context(), []domainedge.IdentityKey{"someone"}, &EdgeDevice{id: "dev_1"}, raw,
			)
			g.Close(t.Context())
			require.Equal(t, tt.written, out.Len() > 0, out.String())
			require.NotContains(t, out.String(), "sk-")
		})
	}
}

// 1 件の書き込みで panic しても、プロセスも後の書き込みも止めない。
func TestDeviceEventQueue_PanickingWrite_DoesNotStopOthers(t *testing.T) {
	var q deviceEventQueue
	written := false
	require.True(t, q.push(func() { panic("boom") }))
	require.True(t, q.push(func() { written = true }))
	require.Zero(t, q.close(t.Context()))
	require.True(t, written)
}

// 終了時は、受け付けたイベントを書き終えてから戻る。出力先が詰まっていれば期限で諦める。
func TestDeviceEventQueue_Close(t *testing.T) {
	var q deviceEventQueue
	require.Zero(t, q.close(t.Context()))
	require.False(t, q.push(func() {}), "closed")

	q = deviceEventQueue{}
	release := make(chan struct{})
	written := 0
	for range 3 {
		require.True(t, q.push(func() { <-release; written++ }))
	}
	expired, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	require.Equal(t, 3, q.close(expired))
	close(release)
	require.Zero(t, q.close(t.Context()))
	require.Equal(t, 3, written)
}

// 書けなかった数には、書き始める前のものを二重に数えない。
func TestDeviceEventQueue_Close_CountsUnwrittenEvents(t *testing.T) {
	expired, cancel := context.WithCancel(t.Context())
	cancel()

	// push は書き込むゴルーチンを起こすだけなので、始まる前の状態を作る。
	notStarted := deviceEventQueue{
		pending: []func(){func() {}}, running: true, idle: make(chan struct{}),
	}
	require.Equal(t, 1, notStarted.close(expired))

	var started deviceEventQueue
	writing, release := make(chan struct{}), make(chan struct{})
	require.True(t, started.push(func() { close(writing); <-release }))
	<-writing
	require.True(t, started.push(func() {}))
	require.Equal(t, 2, started.close(expired))
	close(release)
	require.Zero(t, started.close(t.Context()))
}

// 書けない間に溜まる警告は、同じものをまとめ、種類の数にも上限を設ける。デバイスごとでないものは、
// 種類が決まっているので、上限に達していても捨てない。
func TestDeviceLogQueue_IsBounded(t *testing.T) {
	var q deviceLogQueue
	writing, release := make(chan struct{}), make(chan struct{})
	q.add(deviceLogKey{message: "first"}, 1, func(int) { close(writing); <-release })
	<-writing
	var counts []int
	for i := range deviceMaxQueuedLogs + 1 {
		for range 3 {
			q.add(deviceLogKey{"warning", strconv.Itoa(i)}, 1, func(count int) {
				counts = append(counts, count)
			})
		}
	}
	failures := 0
	q.add(deviceLogKey{message: "failure"}, 1, func(count int) { failures += count })
	close(release)
	q.wait(t.Context())
	require.Equal(t, slices.Repeat([]int{3}, deviceMaxQueuedLogs), counts)
	require.Equal(t, 1, failures)
}

// ログの書き込みで panic しても、プロセスも後の書き込みも止めない。
func TestDeviceLogQueue_PanickingWrite_DoesNotStopOthers(t *testing.T) {
	var q deviceLogQueue
	q.add(deviceLogKey{message: "first"}, 1, func(int) { panic("boom") })
	q.wait(t.Context())
	written := false
	q.add(deviceLogKey{message: "second"}, 1, func(int) { written = true })
	q.wait(t.Context())
	require.True(t, written)
}

func TestTruncateDeviceLabel(t *testing.T) {
	require.Equal(t, "short", truncateDeviceLabel("short"))
	require.Len(t, truncateDeviceLabel(strings.Repeat("a", 1000)), deviceMaxLabelLen)
	// 文字の途中で切れても、壊れた文字を残さない。
	require.Equal(t, strings.Repeat("あ", 42), truncateDeviceLabel(strings.Repeat("あ", 100)))
}

// 状態を確かめたあとにデバイスが入れ替わったら、呼び出しを送る新しいデバイスの状態で判定し直す。
func TestDeviceCall_ReplacedAfterCheck_ChecksNewDevice(t *testing.T) {
	for name, tt := range map[string]struct {
		newID, newState string
		want            error
	}{
		"new connection is in the background": {
			"phone-1", `{"foreground":false}`, errDeviceNotForeground,
		},
		"new connection is callable": {"phone-1", `{"foreground":true}`, nil},
		"another device took over":   {"phone-2", `{"foreground":true}`, errDeviceSwitched},
	} {
		t.Run(name, func(t *testing.T) {
			phone := &config.Server{
				Name: "phone", Transport: config.MCPTransportReverse,
				Provider: config.ReverseProviderDevice,
			}
			registry := edgeservices.NewInMemoryRegistry()
			g := NewReverseGateway(
				registry, nil, config.EdgeConfig{}, config.Servers{"phone": phone},
			)
			binding := domainedge.Binding{
				IdentityKey: domainedge.StaticIdentityKey, Origin: domainedge.DeviceOrigin,
			}
			connect := func(deviceID, connID, state string) *deviceHandle {
				device, err := NewEdgeDevice(EdgeEnvelope{
					DeviceID: deviceID, AppSession: "s", State: json.RawMessage(state),
					Packs: json.RawMessage(
						`[{"name":"browser","enabled":true,"requires":["foreground"]}]`,
					),
				}, connID, 0, nil)
				require.NoError(t, err)
				handle := &deviceHandle{session: &mcp.ClientSession{}, device: device}
				binding.ConnID, binding.AppSession = connID, "s"
				registry.Bind(t.Context(), binding, handle)
				return handle
			}
			publisher := connect("phone-1", "old", `{"foreground":true}`)

			reached := false
			call := g.deviceGuardMiddleware(phone, binding.IdentityKey)(
				func(ctx context.Context, _ string, _ mcp.Request) (mcp.Result, error) {
					reached = true
					replacement := connect(tt.newID, "new", tt.newState)
					session, err := g.sessionResolver(binding, publisher)(ctx, "browser_navigate")
					require.ErrorIs(t, err, tt.want)
					if tt.want == nil {
						require.Same(t, replacement.session, session)
					}
					return &mcp.CallToolResult{}, nil
				})
			_, err := call(t.Context(), authzMethodToolsCall, &mcp.CallToolRequest{
				Params: &mcp.CallToolParamsRaw{Name: "browser_navigate"},
			})
			require.NoError(t, err)
			require.True(t, reached)
		})
	}
}
