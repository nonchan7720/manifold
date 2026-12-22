package httphandler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	domainedge "github.com/nonchan7720/manifold/pkg/domain/edge"
	"github.com/nonchan7720/manifold/pkg/internal/mcpsrv"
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
func TestEdgeWSHandler_OversizedFrameBeforeAuth_Closed(t *testing.T) {
	handler, _, _, _ := newTestEdgeWSHandlerWithDeps(t, staticEdgeConfigForWS())
	server := httptest.NewServer(handler)
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, wsURL(server), nil) //nolint:bodyclose
	require.NoError(t, err)
	defer conn.CloseNow()
	_ = wsjson.Write(ctx, conn, mcpsrv.EdgeEnvelope{
		Type: mcpsrv.EdgeFrameAuth, Token: strings.Repeat("t", 64<<10),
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
