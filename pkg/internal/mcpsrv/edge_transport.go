package mcpsrv

import (
	"context"
	"encoding/json"
	"io"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// EdgeFrameSender sends a single envelope frame over the edge WebSocket
// connection that owns a binding.
type EdgeFrameSender interface {
	SendEdgeFrame(ctx context.Context, frame EdgeEnvelope) error
}

// EdgeTransport is an mcp.Transport that carries one (Origin, AppSession)
// binding's JSON-RPC traffic over a shared edge WebSocket connection,
// multiplexed via "mcp" envelope frames. Incoming is fed raw MCP payloads by
// the WebSocket connection's frame-dispatch loop; it must be dedicated to
// this binding (not shared across bindings).
type EdgeTransport struct {
	Origin     string
	AppSession string
	Sender     EdgeFrameSender
	Incoming   <-chan json.RawMessage
	// Intercept は、届いた通知を SDK に渡す前に受け取る。true を返した通知は SDK に渡さない。
	// SDK は知らないメソッドの通知を黙って捨てるため、MCP の仕様に無い通知はここで扱う。
	// 読み取りのゴルーチンで動くので、panic させないこと。nil なら何もしない。
	Intercept func(*jsonrpc.Request) bool
}

// Connect implements [mcp.Transport].
func (t *EdgeTransport) Connect(context.Context) (mcp.Connection, error) {
	return &edgeConnection{transport: t, closed: make(chan struct{})}, nil
}

type edgeConnection struct {
	transport *EdgeTransport
	closeOnce sync.Once
	closed    chan struct{}
}

func (c *edgeConnection) SessionID() string { return c.transport.AppSession }

func (c *edgeConnection) Read(ctx context.Context) (jsonrpc.Message, error) {
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-c.closed:
			return nil, io.EOF
		case raw, ok := <-c.transport.Incoming:
			if !ok {
				return nil, io.EOF
			}
			msg, err := jsonrpc.DecodeMessage(raw)
			if err == nil && c.intercepted(msg) {
				continue
			}
			return msg, err
		}
	}
}

func (c *edgeConnection) intercepted(msg jsonrpc.Message) bool {
	if c.transport.Intercept == nil {
		return false
	}
	req, ok := msg.(*jsonrpc.Request)
	return ok && !req.IsCall() && c.transport.Intercept(req)
}

func (c *edgeConnection) Write(ctx context.Context, msg jsonrpc.Message) error {
	select {
	case <-c.closed:
		return mcp.ErrConnectionClosed
	default:
	}
	raw, err := jsonrpc.EncodeMessage(msg)
	if err != nil {
		return err
	}
	return c.transport.Sender.SendEdgeFrame(ctx, EdgeEnvelope{
		Type:       EdgeFrameMCP,
		Origin:     c.transport.Origin,
		AppSession: c.transport.AppSession,
		Payload:    raw,
	})
}

// Close は接続を閉じ、以後に届くフレームを読み捨てる。
//
// セッションは WebSocket が生きたまま終わることがある（タブが不正な JSON-RPC を送った
// ときなど）。Incoming を読む者がいなくなると、届いたフレームがチャネルに溜まって残る。
// 読み捨ては、edge 接続が Incoming を閉じる（app.down、置き換え、切断）まで続く。
func (c *edgeConnection) Close() error {
	c.closeOnce.Do(func() {
		close(c.closed)
		go func() {
			for range c.transport.Incoming {
			}
		}()
	})
	return nil
}
