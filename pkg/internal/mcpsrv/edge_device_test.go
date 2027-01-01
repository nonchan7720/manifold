package mcpsrv

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nonchan7720/manifold/pkg/config"
	domainedge "github.com/nonchan7720/manifold/pkg/domain/edge"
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

func TestTruncateDeviceLabel(t *testing.T) {
	require.Equal(t, "short", truncateDeviceLabel("short"))
	require.Len(t, truncateDeviceLabel(strings.Repeat("a", 1000)), deviceMaxLabelLen)
	// 文字の途中で切れても、壊れた文字を残さない。
	require.Equal(t, strings.Repeat("あ", 42), truncateDeviceLabel(strings.Repeat("あ", 100)))
}
