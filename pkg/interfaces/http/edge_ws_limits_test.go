package httphandler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	domainedge "github.com/nonchan7720/manifold/pkg/domain/edge"
	"github.com/nonchan7720/manifold/pkg/internal/mcpsrv"
	edgeservices "github.com/nonchan7720/manifold/pkg/services/edge"
	"github.com/stretchr/testify/require"
)

const edgeTestOrigin = "https://app1.example.com"

type wsEnvelopeSender struct{ conn *websocket.Conn }

func (s *wsEnvelopeSender) SendEdgeFrame(ctx context.Context, f mcpsrv.EdgeEnvelope) error {
	return wsjson.Write(ctx, s.conn, f)
}

// connectFakeExtension は拡張とページの役をする。認証して app.up を送り、page を
// MCP サーバーとして edge 接続の向こう側に繋ぐ。readErr には、拡張側の読み取りが
// 終わった理由が届く。
func connectFakeExtension(
	ctx context.Context,
	t *testing.T,
	server *httptest.Server,
	token string,
	page *mcp.Server,
) (conn *websocket.Conn, readErr chan error) {
	t.Helper()
	conn, _, err := websocket.Dial(ctx, wsURL(server), nil) //nolint:bodyclose
	require.NoError(t, err)
	conn.SetReadLimit(-1)
	require.NoError(t, wsjson.Write(
		ctx, conn, mcpsrv.EdgeEnvelope{Type: mcpsrv.EdgeFrameAuth, Token: token},
	))
	var ready mcpsrv.EdgeEnvelope
	require.NoError(t, wsjson.Read(ctx, conn, &ready))
	require.Equal(t, mcpsrv.EdgeFrameReady, ready.Type)

	const appSession = "sess-1"
	toPage := make(chan json.RawMessage, 64)
	readErr = make(chan error, 1)
	go func() {
		defer close(toPage)
		for {
			var f mcpsrv.EdgeEnvelope
			if err := wsjson.Read(ctx, conn, &f); err != nil {
				readErr <- err
				return
			}
			if f.Type == mcpsrv.EdgeFrameMCP {
				toPage <- f.Payload
			}
		}
	}()
	_, err = page.Connect(ctx, &mcpsrv.EdgeTransport{
		Origin: edgeTestOrigin, AppSession: appSession,
		Sender: &wsEnvelopeSender{conn: conn}, Incoming: toPage,
	}, nil)
	require.NoError(t, err)
	require.NoError(t, wsjson.Write(ctx, conn, mcpsrv.EdgeEnvelope{
		Type: mcpsrv.EdgeFrameAppUp, Origin: edgeTestOrigin, AppSession: appSession,
	}))
	return conn, readErr
}

func resolveTabSession(
	t *testing.T, registry interface {
		Resolve(context.Context, domainedge.IdentityKey, string) (any, bool)
	},
) *mcp.ClientSession {
	t.Helper()
	var session *mcp.ClientSession
	require.Eventually(t, func() bool {
		h, ok := registry.Resolve(t.Context(), domainedge.StaticIdentityKey, edgeTestOrigin)
		if ok {
			session, _ = h.(*mcp.ClientSession)
		}
		return ok && session != nil
	}, 5*time.Second, 10*time.Millisecond)
	return session
}

// タブの tools/list が 32KiB（WebSocket ライブラリの既定の読み取り上限）を超えても、
// edge 接続は切れない。以前は接続全体が 1009 で切れ、再接続しても同じフレームでまた切れた。
func TestEdgeWSHandler_FrameLargerThanDefaultReadLimit_KeepsConnection(t *testing.T) {
	handler, pairing, registry, _ := newTestEdgeWSHandlerWithDeps(t, staticEdgeConfigForWS())
	server := httptest.NewServer(handler)
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()

	// 説明 1KiB のツール 40 個で、tools/list の応答は 40KiB を超える。結果も 64KiB。
	page := mcp.NewServer(&mcp.Implementation{Name: "page", Version: "0.0.1"}, nil)
	for i := range 40 {
		page.AddTool(&mcp.Tool{
			Name:        fmt.Sprintf("tool_%d", i),
			Description: strings.Repeat("x", 1024),
			InputSchema: map[string]any{"type": "object"},
		}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{
				&mcp.TextContent{Text: strings.Repeat("y", 64<<10)},
			}}, nil
		})
	}
	conn, readErr := connectFakeExtension(ctx, t, server, issueEdgeToken(t, pairing), page)
	defer conn.CloseNow()

	session := resolveTabSession(t, registry)
	tools, err := session.ListTools(ctx, nil)
	require.NoError(t, err)
	require.Len(t, tools.Tools, 40)
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "tool_0"})
	require.NoError(t, err)
	require.Len(t, res.Content[0].(*mcp.TextContent).Text, 64<<10)

	select {
	case err := <-readErr:
		t.Fatalf("edge connection was closed: %v", err)
	default:
	}
}

// 上限（edgeMaxFrameBytes）を超えるフレームは、接続を 1009 で閉じる。
func TestEdgeWSHandler_FrameLargerThanLimit_ClosesWithMessageTooBig(t *testing.T) {
	handler, pairing, _, _ := newTestEdgeWSHandlerWithDeps(t, staticEdgeConfigForWS())
	server := httptest.NewServer(handler)
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, wsURL(server), nil) //nolint:bodyclose
	require.NoError(t, err)
	defer conn.CloseNow()
	require.NoError(t, wsjson.Write(ctx, conn, mcpsrv.EdgeEnvelope{
		Type: mcpsrv.EdgeFrameAuth, Token: issueEdgeToken(t, pairing),
	}))
	var ready mcpsrv.EdgeEnvelope
	require.NoError(t, wsjson.Read(ctx, conn, &ready))

	// 送信側のエラーは見ない（相手が読み取りの途中で閉じるので、書き込みが失敗し得る）。
	_ = wsjson.Write(ctx, conn, mcpsrv.EdgeEnvelope{
		Type:    mcpsrv.EdgeFrameMCP,
		Payload: json.RawMessage(`"` + strings.Repeat("z", edgeMaxFrameBytes) + `"`),
	})
	var frame mcpsrv.EdgeEnvelope
	err = wsjson.Read(ctx, conn, &frame)
	require.Equal(t, websocket.StatusMessageTooBig, websocket.CloseStatus(err))
}

// 認証前は既定の上限（32KiB）のまま。未認証の相手に大きなフレームを読まされない。
// token は有効なものを使う。無効だと、上限が無くても認証の失敗で閉じるので区別できない。
func TestEdgeWSHandler_OversizedFrameBeforeAuth_Closed(t *testing.T) {
	handler, pairing, _, _ := newTestEdgeWSHandlerWithDeps(t, staticEdgeConfigForWS())
	server := httptest.NewServer(handler)
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, wsURL(server), nil) //nolint:bodyclose
	require.NoError(t, err)
	defer conn.CloseNow()
	_ = wsjson.Write(ctx, conn, mcpsrv.EdgeEnvelope{
		Type: mcpsrv.EdgeFrameAuth, Token: issueEdgeToken(t, pairing),
		Payload: json.RawMessage(`"` + strings.Repeat("z", 64<<10) + `"`),
	})
	var frame mcpsrv.EdgeEnvelope
	err = wsjson.Read(ctx, conn, &frame)
	require.Error(t, err)
	require.NotEqual(t, mcpsrv.EdgeFrameReady, frame.Type)
}

// edge 接続が切れたら、実行中の tools/call はすぐ失敗する。以前は呼び出し側の期限
// （callTimeout、既定 60 秒）まで待たされた。
func TestEdgeWSHandler_Disconnect_FailsInFlightCallPromptly(t *testing.T) {
	handler, pairing, registry, _ := newTestEdgeWSHandlerWithDeps(t, staticEdgeConfigForWS())
	server := httptest.NewServer(handler)
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()

	page := mcp.NewServer(&mcp.Implementation{Name: "page", Version: "0.0.1"}, nil)
	started := make(chan struct{})
	page.AddTool(&mcp.Tool{Name: "slow", InputSchema: map[string]any{"type": "object"}},
		func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			close(started)
			<-ctx.Done() // 応答しない
			return nil, ctx.Err()
		})
	conn, _ := connectFakeExtension(ctx, t, server, issueEdgeToken(t, pairing), page)
	session := resolveTabSession(t, registry)

	const callDeadline = 30 * time.Second
	callCtx, callCancel := context.WithTimeout(ctx, callDeadline)
	defer callCancel()
	done := make(chan error, 1)
	go func() {
		_, err := session.CallTool(callCtx, &mcp.CallToolParams{Name: "slow"})
		done <- err
	}()
	<-started
	disconnectedAt := time.Now()
	require.NoError(t, conn.CloseNow()) // ブラウザや拡張が落ちた

	select {
	case err := <-done:
		require.Error(t, err)
		require.NotErrorIs(t, err, context.DeadlineExceeded)
		require.Less(t, time.Since(disconnectedAt), 5*time.Second)
	case <-time.After(10 * time.Second):
		t.Fatal("in-flight call was not failed after the edge connection dropped")
	}
}

// タブが読み取らない間に溜まる payload は、接続全体で edgeMaxBufferedBytes までに抑える。
// 件数だけで制限すると、1 タブあたり 16MiB × 32 件まで溜まる。
func TestEdgeConnSession_RouteMCPFrame_BoundsBufferedBytes(t *testing.T) {
	s := newEdgeConnSession("conn-1", nil, edgeservices.Bindings{}, nil)
	newTab := func(appSession string) *edgeTabChannel {
		tab := &edgeTabChannel{ch: make(chan json.RawMessage, edgeIncomingBuffer)}
		s.channels[bindingChanKey(edgeTestOrigin, appSession)] = tab
		return tab
	}
	stuck, other := newTab("stuck"), newTab("other")
	route := func(appSession string, size int) {
		s.routeMCPFrame(mcpsrv.EdgeEnvelope{
			Type: mcpsrv.EdgeFrameMCP, Origin: edgeTestOrigin, AppSession: appSession,
			Payload: make(json.RawMessage, size),
		})
	}

	const half = edgeMaxBufferedBytes / 2
	for range 5 {
		route("stuck", half)
	}
	require.Len(t, stuck.ch, 2)
	require.Equal(t, edgeMaxBufferedBytes, stuck.bufferedBytes())
	// 上限は接続全体で数える。
	route("other", 1)
	require.Empty(t, other.ch)

	// 読み取られた分だけ、また受け付ける。
	<-stuck.ch
	require.Equal(t, half, stuck.bufferedBytes())
	route("other", 1)
	require.Len(t, other.ch, 1)
}

// 閉じたチャネルにも未読の payload が残る。読み終わるまでは、接続全体の上限に数える。
func TestEdgeConnSession_RouteMCPFrame_CountsUnreadBytesOfClosedTabs(t *testing.T) {
	s := newEdgeConnSession("conn-1", nil, edgeservices.Bindings{}, nil)
	open := func() *edgeTabChannel {
		tab := &edgeTabChannel{ch: make(chan json.RawMessage, edgeIncomingBuffer)}
		s.channels[bindingChanKey(edgeTestOrigin, "tab")] = tab
		return tab
	}
	route := func(size int) {
		s.routeMCPFrame(mcpsrv.EdgeEnvelope{
			Type: mcpsrv.EdgeFrameMCP, Origin: edgeTestOrigin, AppSession: "tab",
			Payload: make(json.RawMessage, size),
		})
	}

	old := open()
	route(edgeMaxBufferedBytes)
	require.Len(t, old.ch, 1)
	s.mu.Lock()
	s.closeTabLocked(old)
	s.mu.Unlock()

	current := open()
	route(1)
	require.Empty(t, current.ch)

	// 閉じる前に届いた分は、そのセッションがまだ読める。
	require.Len(t, <-old.ch, edgeMaxBufferedBytes)
	route(1)
	require.Len(t, current.ch, 1)
	require.Empty(t, s.closing)
}

// 登録に失敗したタブの未読分は、読むセッションがいない。捨てないと、上限の枠が埋まったままになる。
func TestEdgeConnSession_FailedAppUp_ReleasesUnreadBytes(t *testing.T) {
	s := newEdgeConnSession("conn-1", nil, edgeservices.Bindings{}, nil)
	tab := &edgeTabChannel{ch: make(chan json.RawMessage, edgeIncomingBuffer)}
	key := bindingChanKey(edgeTestOrigin, "tab")
	s.channels[key] = tab
	require.True(t, tab.send(make(json.RawMessage, edgeMaxBufferedBytes)))

	s.discardTab(key, tab)

	require.NotContains(t, s.channels, key)
	require.Zero(t, tab.bufferedBytes())
}

// app.up に付いた余分なフィールドは、登録の間（タブが initialize に応答するまで）保持しない。
// 保持すると、応答しないタブの数だけ edgeMaxFrameBytes が溜まる。
func TestEdgeWSHandler_AppUp_DoesNotRetainPayload(t *testing.T) {
	handler, pairing, _, _ := newTestEdgeWSHandlerWithDeps(t, staticEdgeConfigForWS())
	server := httptest.NewServer(handler)
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, wsURL(server), nil) //nolint:bodyclose
	require.NoError(t, err)
	defer conn.CloseNow()
	require.NoError(t, wsjson.Write(ctx, conn, mcpsrv.EdgeEnvelope{
		Type: mcpsrv.EdgeFrameAuth, Token: issueEdgeToken(t, pairing),
	}))

	const tabs, payloadSize = 16, 8 << 20
	payload := json.RawMessage(`"` + strings.Repeat("z", payloadSize) + `"`)
	for i := range tabs {
		require.NoError(t, wsjson.Write(ctx, conn, mcpsrv.EdgeEnvelope{
			Type: mcpsrv.EdgeFrameAppUp, Origin: edgeTestOrigin,
			AppSession: fmt.Sprintf("tab-%d", i), Payload: payload,
		}))
	}
	// どのタブも initialize に応答しないまま、すべての app.up が処理中になるまで待つ。
	for initialized := 0; initialized < tabs; {
		var f mcpsrv.EdgeEnvelope
		require.NoError(t, wsjson.Read(ctx, conn, &f))
		if f.Type == mcpsrv.EdgeFrameMCP {
			initialized++
		}
	}
	require.Eventually(t, func() bool {
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return m.HeapAlloc < tabs*payloadSize/2
	}, 10*time.Second, 50*time.Millisecond)
}

func TestEdgeTabChannel_BufferedBytes_TracksUnreadFrames(t *testing.T) {
	tab := &edgeTabChannel{ch: make(chan json.RawMessage, 3)}
	require.Zero(t, tab.bufferedBytes())
	for _, size := range []int{1, 2, 3} {
		require.True(t, tab.send(make(json.RawMessage, size)))
	}
	require.False(t, tab.send(make(json.RawMessage, 100)), "the channel is full")
	require.Equal(t, 6, tab.bufferedBytes())
	<-tab.ch
	<-tab.ch
	require.Equal(t, 3, tab.bufferedBytes())
	require.True(t, tab.send(make(json.RawMessage, 10)))
	require.Equal(t, 13, tab.bufferedBytes())
}

// 1 接続で扱うタブの数と appSession の長さには上限がある。超えた app.up はエラーを返し、接続は切らない。
func TestEdgeWSHandler_TooManyTabsOrLongAppSession_RejectsAppUp(t *testing.T) {
	handler, pairing, _, _ := newTestEdgeWSHandlerWithDeps(t, staticEdgeConfigForWS())
	server := httptest.NewServer(handler)
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, wsURL(server), nil) //nolint:bodyclose
	require.NoError(t, err)
	defer conn.CloseNow()
	require.NoError(t, wsjson.Write(ctx, conn, mcpsrv.EdgeEnvelope{
		Type: mcpsrv.EdgeFrameAuth, Token: issueEdgeToken(t, pairing),
	}))

	// ゲートウェイは app.up のたびに initialize を送ってくるので、並行して読み続ける。
	rejected := make(chan string, 1)
	pong := make(chan struct{}, 1)
	go func() {
		for {
			var f mcpsrv.EdgeEnvelope
			if wsjson.Read(ctx, conn, &f) != nil {
				return
			}
			if f.Type == mcpsrv.EdgeFrameError {
				rejected <- f.Message
			}
			if f.Type == mcpsrv.EdgeFramePong {
				pong <- struct{}{}
			}
		}
	}()
	for i := range edgeMaxTabs + 1 {
		require.NoError(t, wsjson.Write(ctx, conn, mcpsrv.EdgeEnvelope{
			Type:       mcpsrv.EdgeFrameAppUp,
			Origin:     edgeTestOrigin,
			AppSession: fmt.Sprintf("tab-%d", i),
		}))
	}
	select {
	case msg := <-rejected:
		require.Contains(t, msg, "too many tabs")
	case <-ctx.Done():
		t.Fatal("the app.up over the limit was not rejected")
	}
	require.NoError(t, wsjson.Write(ctx, conn, mcpsrv.EdgeEnvelope{
		Type: mcpsrv.EdgeFrameAppUp, Origin: edgeTestOrigin,
		AppSession: strings.Repeat("x", edgeMaxAppSessionLen+1),
	}))
	select {
	case msg := <-rejected:
		require.Contains(t, msg, "appSession is too long")
	case <-ctx.Done():
		t.Fatal("the app.up with an oversized appSession was not rejected")
	}
	require.NoError(t, wsjson.Write(ctx, conn, mcpsrv.EdgeEnvelope{Type: mcpsrv.EdgeFramePing}))
	select {
	case <-pong:
	case <-ctx.Done():
		t.Fatal("the connection did not survive the rejected app.up")
	}
}

// blockingFrameSender は、release が閉じるまでどの書き込みも終わらない（読まない相手）。
type blockingFrameSender struct{ blocked, release chan struct{} }

func (s *blockingFrameSender) SendEdgeFrame(context.Context, mcpsrv.EdgeEnvelope) error {
	select {
	case s.blocked <- struct{}{}:
	default:
	}
	<-s.release
	return errors.New("closed")
}

// 同じタブの app.up を繰り返しても、処理中の数は上限で止まり、ゲートウェイの処理は 1 つずつ進む。
func TestEdgeConnSession_AppUpFlood_BoundsPendingWork(t *testing.T) {
	handler, _, _, _ := newTestEdgeWSHandlerWithDeps(t, staticEdgeConfigForWS())
	replies := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		var f mcpsrv.EdgeEnvelope
		if wsjson.Read(r.Context(), conn, &f) == nil {
			replies <- f.Message
		}
	}))
	defer server.Close()
	conn, _, err := websocket.Dial(t.Context(), wsURL(server), nil) //nolint:bodyclose
	require.NoError(t, err)
	defer conn.CloseNow()

	sess := newEdgeConnSession(
		"conn-1", conn, edgeservices.Bindings{
			WebMCP: []domainedge.IdentityKey{domainedge.StaticIdentityKey},
		}, handler.gateway,
	)
	sender := &blockingFrameSender{
		blocked: make(chan struct{}, 1), release: make(chan struct{}),
	}
	sess.sender = sender
	pending := func() int {
		sess.mu.Lock()
		defer sess.mu.Unlock()
		return sess.pendingAppUps
	}
	up := mcpsrv.EdgeEnvelope{
		Type: mcpsrv.EdgeFrameAppUp, Origin: edgeTestOrigin, AppSession: "tab",
	}
	sess.handleAppUp(t.Context(), up)
	<-sender.blocked // ここから後の app.up は、これが終わるまで進まない
	for range edgeMaxPendingAppUps {
		sess.handleAppUp(t.Context(), up)
	}
	require.Contains(t, <-replies, "too many app.up")
	require.Equal(t, edgeMaxPendingAppUps, pending())

	sess.closeAllChannels()
	close(sender.release)
	require.Eventually(t, func() bool { return pending() == 0 }, 5*time.Second, 10*time.Millisecond)
}

// app.down を挟んでも、同じタブの次の app.up は前の処理の終了を待つ。待たないと、遅れて終わった
// 前の処理の後始末が、新しいバインドを外してしまう。
func TestEdgeConnSession_AppUpAfterAppDown_WaitsForPrevious(t *testing.T) {
	handler, _, registry, _ := newTestEdgeWSHandlerWithDeps(t, staticEdgeConfigForWS())
	key := domainedge.StaticIdentityKey
	sess := newEdgeConnSession(
		"conn-1",
		nil,
		edgeservices.Bindings{WebMCP: []domainedge.IdentityKey{key}},
		handler.gateway,
	)
	sender := &blockingFrameSender{
		blocked: make(chan struct{}, 1), release: make(chan struct{}),
	}
	sess.sender = sender
	frame := mcpsrv.EdgeEnvelope{Origin: edgeTestOrigin, AppSession: "tab"}
	sess.handleAppUp(t.Context(), frame)
	<-sender.blocked
	sess.handleAppDown(t.Context(), frame)

	connectFakeTabToSession(t, sess, edgeTestOrigin, "tab")
	time.Sleep(50 * time.Millisecond)
	_, ok := registry.Resolve(t.Context(), key, edgeTestOrigin)
	require.False(t, ok, "the second app.up must wait for the first")

	close(sender.release)
	require.Eventually(t, func() bool {
		_, ok := registry.Resolve(t.Context(), key, edgeTestOrigin)
		return ok
	}, 5*time.Second, 10*time.Millisecond)
	require.Never(t, func() bool {
		_, ok := registry.Resolve(t.Context(), key, edgeTestOrigin)
		return !ok
	}, 100*time.Millisecond, 10*time.Millisecond)
	sess.mu.Lock()
	defer sess.mu.Unlock()
	require.Empty(t, sess.lastAppUp)
}

// app.up の処理の間にタブが閉じたら、バインドを残さない。
func TestEdgeConnSession_AppDownDuringAppUp_LeavesNoBinding(t *testing.T) {
	handler, _, registry, _ := newTestEdgeWSHandlerWithDeps(t, staticEdgeConfigForWS())
	key := domainedge.StaticIdentityKey
	sess := newEdgeConnSession(
		"conn-1",
		nil,
		edgeservices.Bindings{WebMCP: []domainedge.IdentityKey{key}},
		handler.gateway,
	)
	bind := func(connID string) {
		registry.Bind(t.Context(), domainedge.Binding{
			IdentityKey: key, Origin: edgeTestOrigin, AppSession: "tab", ConnID: connID,
		}, nil)
	}
	sess.sender = &detachingSender{sess: sess, key: "k"}
	up := mcpsrv.EdgeEnvelope{Origin: edgeTestOrigin, AppSession: "tab"}

	bind("conn-1")
	tab := &edgeTabChannel{ch: make(chan json.RawMessage)}
	sess.channels["k"] = tab
	sess.bringAppUp(t.Context(), up, "k", tab)
	_, ok := registry.Resolve(t.Context(), key, edgeTestOrigin)
	require.False(t, ok)

	// 同じタブが新しい接続でつながり直していれば、そのバインドには触らない。
	bind("conn-2")
	tab = &edgeTabChannel{ch: make(chan json.RawMessage)}
	sess.channels["k"] = tab
	sess.bringAppUp(t.Context(), up, "k", tab)
	_, ok = registry.Resolve(t.Context(), key, edgeTestOrigin)
	require.True(t, ok)
}

// detachingSender は、最初の書き込みのときにタブのチャネルを閉じて外す（app.down と同じ）。
type detachingSender struct {
	sess *edgeConnSession
	key  string
}

func (s *detachingSender) SendEdgeFrame(context.Context, mcpsrv.EdgeEnvelope) error {
	s.sess.mu.Lock()
	defer s.sess.mu.Unlock()
	if tab, ok := s.sess.channels[s.key]; ok {
		delete(s.sess.channels, s.key)
		close(tab.ch)
	}
	return nil
}
