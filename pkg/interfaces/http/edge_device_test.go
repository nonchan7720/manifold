package httphandler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonchan7720/manifold/pkg/config"
	domainedge "github.com/nonchan7720/manifold/pkg/domain/edge"
	"github.com/nonchan7720/manifold/pkg/infrastructure/memory"
	"github.com/nonchan7720/manifold/pkg/infrastructure/store"
	"github.com/nonchan7720/manifold/pkg/internal/mcpsrv"
	edgeservices "github.com/nonchan7720/manifold/pkg/services/edge"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// deviceFixture は、provider: device のサーバーを持つゲートウェイ。
type deviceFixture struct {
	servers config.Servers
	store   *memory.Client
	pairing *edgeservices.PairingService
	gateway *mcpsrv.ReverseGateway
	handler *EdgeWSHandler
	url     string
	audit   string
}

func newDeviceFixture(
	t *testing.T, opts ...mcpsrv.ReverseGatewayOption,
) *deviceFixture {
	t.Helper()
	return newDeviceFixtureWithRegistry(t, edgeservices.NewInMemoryRegistry(), opts...)
}

func newDeviceFixtureWithRegistry(
	t *testing.T, registry domainedge.Registry, opts ...mcpsrv.ReverseGatewayOption,
) *deviceFixture {
	t.Helper()
	storeClient, err := memory.NewClient(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { _ = storeClient.Close() })
	servers := staticReverseServersForWS()
	servers["phone"] = &config.Server{
		Name: "phone", Description: "phone", Transport: config.MCPTransportReverse,
		Provider: config.ReverseProviderDevice, Packs: []string{"device", "browser"},
	}
	servers["tablet"] = &config.Server{
		Name: "tablet", Description: "tablet", Transport: config.MCPTransportReverse,
		Provider: config.ReverseProviderDevice,
	}
	auditPath := filepath.Join(t.TempDir(), "audit.jsonl")
	audit, err := mcpsrv.NewAuditLogger(config.AuditConfig{
		Enabled: true, Output: auditPath, IncludeArguments: true,
	}, config.AuthzHeaders{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = audit.Close() })

	pairing := edgeservices.NewPairingService(storeClient)
	gateway := mcpsrv.NewReverseGateway(
		registry, pairing, staticEdgeConfigForWS(), servers,
		append(opts, mcpsrv.WithDeviceEventAudit(audit))...,
	)
	gateway.Init(t.Context())
	handler := NewEdgeWSHandler(staticEdgeConfigForWS(), pairing, gateway)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return &deviceFixture{
		servers: servers,
		store:   storeClient,
		pairing: pairing,
		gateway: gateway,
		handler: handler,
		url:     wsURL(server),
		audit:   auditPath,
	}
}

// issueDeviceToken は、provider: device のサーバーのコードで発行した edge token を返す。
func issueDeviceToken(t *testing.T, pairing *edgeservices.PairingService) string {
	t.Helper()
	code, err := pairing.IssueDeviceCode(t.Context(), domainedge.StaticIdentityKey)
	require.NoError(t, err)
	token, err := pairing.ExchangeCode(t.Context(), code, "")
	require.NoError(t, err)
	return token
}

// fakeDevice は、/edge/ws へつなぐデバイス上のアプリ。
type fakeDevice struct {
	t          *testing.T
	conn       *websocket.Conn
	ready      mcpsrv.EdgeEnvelope
	appSession string
	app        *mcp.Server

	mu      sync.Mutex
	inbound chan json.RawMessage
	errors  chan string
	closed  chan websocket.StatusCode
}

// deviceTransport は、アプリの MCP サーバーを mcp フレームに載せる。
type deviceTransport struct{ d *fakeDevice }

func (tr deviceTransport) Connect(context.Context) (mcp.Connection, error) { return tr, nil }
func (tr deviceTransport) SessionID() string                               { return "" }
func (tr deviceTransport) Close() error                                    { return nil }

func (tr deviceTransport) Read(ctx context.Context) (jsonrpc.Message, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case raw, ok := <-tr.d.inbound:
		if !ok {
			return nil, io.EOF
		}
		return jsonrpc.DecodeMessage(raw)
	}
}

func (tr deviceTransport) Write(ctx context.Context, msg jsonrpc.Message) error {
	raw, err := jsonrpc.EncodeMessage(msg)
	if err != nil {
		return err
	}
	return tr.d.write(ctx, mcpsrv.EdgeEnvelope{
		Type: mcpsrv.EdgeFrameMCP, AppSession: tr.d.appSession, Payload: raw,
	})
}

func (d *fakeDevice) write(ctx context.Context, frame mcpsrv.EdgeEnvelope) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	frame.V = 1
	return wsjson.Write(ctx, d.conn, frame)
}

func (d *fakeDevice) send(frame mcpsrv.EdgeEnvelope) {
	d.t.Helper()
	require.NoError(d.t, d.write(d.t.Context(), frame))
}

func objectTool(name string) *mcp.Tool {
	return &mcp.Tool{Name: name, InputSchema: map[string]any{"type": "object"}}
}

func echoToolName(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: "called " + req.Params.Name}},
	}, nil
}

// dialDevice は、認証まで済ませたアプリを返す。device.up は送らない。
func (f *deviceFixture) dialDevice(t *testing.T, token, appSession string) *fakeDevice {
	t.Helper()
	conn, _, err := websocket.Dial(t.Context(), f.url, nil) //nolint:bodyclose
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.CloseNow() })
	d := &fakeDevice{
		t: t, conn: conn, appSession: appSession,
		inbound: make(chan json.RawMessage, 64),
		errors:  make(chan string, 16),
		closed:  make(chan websocket.StatusCode, 1),
	}
	d.send(mcpsrv.EdgeEnvelope{Type: mcpsrv.EdgeFrameAuth, Token: token})
	require.NoError(t, wsjson.Read(t.Context(), conn, &d.ready))
	require.Equal(t, mcpsrv.EdgeFrameReady, d.ready.Type)

	d.app = mcp.NewServer(&mcp.Implementation{Name: "app", Version: "0.0.1"}, nil)
	for _, name := range []string{"device_info", "browser_navigate", "files_list"} {
		d.app.AddTool(objectTool(name), echoToolName)
	}
	go func() {
		defer close(d.inbound)
		for {
			var frame mcpsrv.EdgeEnvelope
			if err := wsjson.Read(context.Background(), conn, &frame); err != nil {
				d.closed <- websocket.CloseStatus(err)
				return
			}
			if frame.V != 1 {
				d.errors <- "a frame without v: " + string(frame.Type)
			}
			if frame.Type == mcpsrv.EdgeFrameMCP {
				d.inbound <- frame.Payload
			}
			if frame.Type == mcpsrv.EdgeFrameError {
				d.errors <- frame.Message
			}
		}
	}()
	return d
}

func (d *fakeDevice) up(packs, state string) {
	d.t.Helper()
	// 知らない項目や、想定と型の違う項目があっても受け付ける。
	d.upAs(`{"platform":"android","model":42}`, packs, state)
}

func (d *fakeDevice) upAs(device, packs, state string) {
	d.t.Helper()
	_, err := d.app.Connect(d.t.Context(), deviceTransport{d}, nil)
	require.NoError(d.t, err)
	d.send(mcpsrv.EdgeEnvelope{
		Type:       mcpsrv.EdgeFrameDeviceUp,
		DeviceID:   d.ready.DeviceID,
		AppSession: d.appSession,
		Device: json.RawMessage(
			device,
		),
		Packs: json.RawMessage(packs),
		State: json.RawMessage(state),
	})
}

// agent は、name のサーバーへつないだエージェントのセッションを返す。
func (f *deviceFixture) agent(t *testing.T, name string) *mcp.ClientSession {
	t.Helper()
	ctx := domainedge.WithIdentityKey(t.Context(), domainedge.StaticIdentityKey)
	srv, err := f.gateway.ResolveServer(ctx, name)
	require.NoError(t, err)
	clientSide, serverSide := mcp.NewInMemoryTransports()
	_, err = srv.Connect(t.Context(), serverSide, nil)
	require.NoError(t, err)
	session, err := mcp.NewClient(&mcp.Implementation{Name: "agent", Version: "0.0.1"}, nil).
		Connect(t.Context(), clientSide, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func (f *deviceFixture) tools(t *testing.T, name string) []string {
	t.Helper()
	list, err := f.agent(t, name).ListTools(t.Context(), nil)
	require.NoError(t, err)
	names := make([]string, 0, len(list.Tools))
	for _, tool := range list.Tools {
		names = append(names, tool.Name)
	}
	return names
}

func (f *deviceFixture) eventuallyTools(t *testing.T, name string, want ...string) {
	t.Helper()
	require.Eventually(t, func() bool {
		return strings.Join(f.tools(t, name), ",") == strings.Join(want, ",")
	}, 5*time.Second, 10*time.Millisecond, "%s should list %v", name, want)
}

func (f *deviceFixture) call(t *testing.T, server, tool string) (text string, isError bool) {
	t.Helper()
	result, err := f.agent(t, server).CallTool(t.Context(), &mcp.CallToolParams{Name: tool})
	require.NoError(t, err)
	content, ok := result.Content[0].(*mcp.TextContent)
	require.True(t, ok)
	return content.Text, result.IsError
}

func (f *deviceFixture) requireCall(t *testing.T, tool, want string, isError bool) {
	t.Helper()
	text, gotError := f.call(t, "phone", tool)
	require.Contains(t, text, want)
	require.Equal(t, isError, gotError)
}

const deviceNotConnected = "デバイスが接続されていません"

func TestEdgeDevice_Ready_ListsServersAndDeviceID(t *testing.T) {
	f := newDeviceFixture(t)
	token := issueDeviceToken(t, f.pairing)
	d := f.dialDevice(t, token, "s1")
	require.Equal(t, 1, d.ready.V)
	require.Equal(t, edgeservices.DeviceID(token), d.ready.DeviceID)
	require.Equal(t, []mcpsrv.EdgeDeviceServer{
		{Name: "phone", Packs: []string{"device", "browser"}}, {Name: "tablet"},
	}, d.ready.Servers)
	require.Equal(t, []string{"https://app1.example.com"}, d.ready.Origins)
}

// packs で許可していないパックのツールは、一覧にも出ず、呼んでも通らない。
func TestEdgeDevice_Up_ExposesOnlyAllowedPacks(t *testing.T) {
	f := newDeviceFixture(t)
	f.dialDevice(t, issueDeviceToken(t, f.pairing), "s1").up(`[]`, `null`)

	f.eventuallyTools(t, "phone", "browser_navigate", "create_pairing_code", "device_info")
	f.eventuallyTools(t, "tablet",
		"browser_navigate", "create_pairing_code", "device_info", "files_list")
	f.requireCall(t, "device_info", "called device_info", false)

	_, err := f.agent(t, "phone").CallTool(t.Context(), &mcp.CallToolParams{Name: "files_list"})
	require.ErrorContains(t, err, "unknown tool")
}

func TestEdgeDevice_ToolListChanged_UpdatesCatalog(t *testing.T) {
	f := newDeviceFixture(t)
	d := f.dialDevice(t, issueDeviceToken(t, f.pairing), "s1")
	d.up(`[]`, `null`)
	f.eventuallyTools(t, "phone", "browser_navigate", "create_pairing_code", "device_info")

	d.app.RemoveTools("browser_navigate")
	f.eventuallyTools(t, "phone", "create_pairing_code", "device_info")
}

// 一度もつながっていなくても、エージェントには unknown tool ではなく案内を返す。
func TestEdgeDevice_NotConnected_ReturnsGuidance(t *testing.T) {
	f := newDeviceFixture(t)
	f.requireCall(t, "device_info", deviceNotConnected, true)
	f.requireCall(t, "create_pairing_code", "app on their device", false)
}

// キルスイッチ（device.down）では一覧が空になり、同じ接続で上げ直せる。
func TestEdgeDevice_Down_ClearsCatalogAndCanComeBack(t *testing.T) {
	f := newDeviceFixture(t)
	d := f.dialDevice(t, issueDeviceToken(t, f.pairing), "s1")
	d.up(`[]`, `null`)
	f.eventuallyTools(t, "phone", "browser_navigate", "create_pairing_code", "device_info")

	d.send(mcpsrv.EdgeEnvelope{Type: mcpsrv.EdgeFrameDeviceDown, AppSession: "s1"})
	f.eventuallyTools(t, "phone", "create_pairing_code")
	f.eventuallyTools(t, "tablet", "create_pairing_code")
	f.requireCall(t, "device_info", deviceNotConnected, true)
}

// 接続が切れただけなら一覧は残し、実行中の呼び出しはエラーで終わる。つなぎ直すと復旧する。
func TestEdgeDevice_Disconnect_FailsInFlightAndRecovers(t *testing.T) {
	f := newDeviceFixture(t)
	token := issueDeviceToken(t, f.pairing)
	d := f.dialDevice(t, token, "s1")
	started, release := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() { close(release) })
	d.app.AddTool(objectTool("device_slow"),
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			close(started)
			<-release
			return &mcp.CallToolResult{}, nil
		})
	d.up(`[]`, `null`)
	want := []string{"browser_navigate", "create_pairing_code", "device_info", "device_slow"}
	f.eventuallyTools(t, "phone", want...)

	session := f.agent(t, "phone")
	done := make(chan error, 1)
	go func() {
		_, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "device_slow"})
		done <- err
	}()
	<-started
	require.NoError(t, d.conn.CloseNow())
	select {
	case err := <-done:
		require.Error(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("the in-flight call must fail when the connection is lost")
	}
	f.waitDisconnected(t)
	require.Equal(t, want, f.tools(t, "phone"))

	f.dialDevice(t, token, "s2").up(`[]`, `null`)
	require.Eventually(t, func() bool {
		text, _ := f.call(t, "phone", "device_info")
		return text == "called device_info"
	}, 5*time.Second, 10*time.Millisecond)
}

func TestEdgeDevice_State_GatesPacksThatRequireForeground(t *testing.T) {
	f := newDeviceFixture(t)
	d := f.dialDevice(t, issueDeviceToken(t, f.pairing), "s1")
	d.up(`[{"name":"browser","enabled":true,"requires":["foreground","screenOn","future"]},
		{"name":"device","enabled":true}]`, `{"foreground":true,"screenOn":true}`)
	f.eventuallyTools(t, "phone", "browser_navigate", "create_pairing_code", "device_info")
	f.requireCall(t, "browser_navigate", "called browser_navigate", false)

	// 送った状態は、続けて送った ping の応答より先に反映されるとは限らないので待つ。
	state := func(raw, want string) {
		t.Helper()
		d.send(mcpsrv.EdgeEnvelope{
			Type: mcpsrv.EdgeFrameDeviceState, AppSession: "s1", State: json.RawMessage(raw),
		})
		require.Eventually(t, func() bool {
			text, _ := f.call(t, "phone", "browser_navigate")
			return strings.Contains(text, want)
		}, 5*time.Second, 10*time.Millisecond, "%s should lead to %q", raw, want)
	}
	state(`{"foreground":false,"network":{"any":"shape"}}`, "前景にありません")
	// 前提の無いパックは止めない。
	f.requireCall(t, "device_info", "called device_info", false)
	// 送られなかった項目は前の値のまま。
	state(`{"screenOn":false}`, "画面が消えています")
	state(`{"screenOn":true}`, "前景にありません")
	state(`{"foreground":true}`, "called browser_navigate")

	d.send(mcpsrv.EdgeEnvelope{
		Type: mcpsrv.EdgeFrameDeviceState, AppSession: "s1",
		State: json.RawMessage(`{"foreground":"no"}`),
	})
	require.Equal(t, "device.state failed: invalid state", d.nextError())
}

// 別のデバイスがつながると後勝ちになり、前の接続は 4409 で切れる。新しい接続は影響を受けない。
func TestEdgeDevice_SecondDevice_ReplacesAndClosesFirst(t *testing.T) {
	f := newDeviceFixture(t)
	first := f.dialDevice(t, issueDeviceToken(t, f.pairing), "s1")
	first.up(`[]`, `null`)
	f.eventuallyTools(t, "phone", "browser_navigate", "create_pairing_code", "device_info")

	// 同じ利用者へのコードの発行は 30 秒に 1 回なので、その印を消す。
	require.NoError(t, f.store.Del(t.Context(), "edge:pairing_ratelimit:static"))
	second := f.dialDevice(t, issueDeviceToken(t, f.pairing), "s2")
	require.NotEqual(t, first.ready.DeviceID, second.ready.DeviceID)
	second.app.RemoveTools("browser_navigate")
	second.up(`[]`, `null`)
	first.requireReplaced()
	f.eventuallyTools(t, "phone", "create_pairing_code", "device_info")
	f.requireCall(t, "device_info", "called device_info", false)
	require.Never(t, func() bool { return len(second.closed) > 0 },
		100*time.Millisecond, 10*time.Millisecond)
}

func TestEdgeDevice_Up_Rejected(t *testing.T) {
	f := newDeviceFixture(t)
	d := f.dialDevice(t, issueDeviceToken(t, f.pairing), "s1")
	id := d.ready.DeviceID
	for name, tc := range map[string]struct {
		frame mcpsrv.EdgeEnvelope
		want  string
	}{
		"another device's id": {
			mcpsrv.EdgeEnvelope{DeviceID: "dev_other", AppSession: "s1"},
			"deviceId does not match",
		},
		"no appSession": {mcpsrv.EdgeEnvelope{DeviceID: id}, "appSession is required"},
		"long appSession": {
			mcpsrv.EdgeEnvelope{DeviceID: id, AppSession: strings.Repeat("a", 257)},
			"appSession is too long",
		},
		"packs is too large": {
			mcpsrv.EdgeEnvelope{
				DeviceID: id, AppSession: "s1",
				Packs: json.RawMessage(`[{"name":"a","requires":[` +
					strings.Repeat(`"",`, 64<<10) + `""]}]`),
			},
			"packs is too large",
		},
		"packs is not a list": {
			mcpsrv.EdgeEnvelope{
				DeviceID: id, AppSession: "s1", Packs: json.RawMessage(`{"name":"x"}`),
			},
			"invalid packs",
		},
		"too many packs": {
			mcpsrv.EdgeEnvelope{
				DeviceID: id, AppSession: "s1",
				Packs: json.RawMessage(`[` + strings.Repeat(`{},`, 64) + `{}]`),
			},
			"too many packs",
		},
	} {
		t.Run(name, func(t *testing.T) {
			tc.frame.Type = mcpsrv.EdgeFrameDeviceUp
			d.send(tc.frame)
			require.Contains(t, d.nextError(), tc.want)
		})
	}

	d.up(`[]`, `null`)
	f.eventuallyTools(t, "phone", "browser_navigate", "create_pairing_code", "device_info")
	d.send(mcpsrv.EdgeEnvelope{
		Type: mcpsrv.EdgeFrameDeviceUp, DeviceID: id, AppSession: "s2",
	})
	require.Contains(t, d.nextError(), "another device session is up")
	f.requireCall(t, "device_info", "called device_info", false)
}

// 失敗した device.up は、前に公開した一覧を消さない。動いているセッションが終わるのは、同じ接続で同じ
// appSession を送り直したときだけ。
func TestEdgeDevice_FailedUp_KeepsPublishedCatalog(t *testing.T) {
	refuse := func(d *fakeDevice) {
		d.app.AddReceivingMiddleware(func(mcp.MethodHandler) mcp.MethodHandler {
			return func(context.Context, string, mcp.Request) (mcp.Result, error) {
				return nil, errors.New("not now")
			}
		})
	}
	f := newDeviceFixture(t)
	token := issueDeviceToken(t, f.pairing)
	first := f.dialDevice(t, token, "s1")
	first.up(`[]`, `null`)
	published := []string{"browser_navigate", "create_pairing_code", "device_info"}
	f.eventuallyTools(t, "phone", published...)

	later := f.dialDevice(t, token, "s1")
	refuse(later)
	_, err := later.app.Connect(t.Context(), deviceTransport{later}, nil)
	require.NoError(t, err)
	failUp := func(d *fakeDevice) {
		d.send(mcpsrv.EdgeEnvelope{
			Type: mcpsrv.EdgeFrameDeviceUp, DeviceID: d.ready.DeviceID, AppSession: "s1",
		})
		require.Contains(t, d.nextError(), "not now")
	}
	for range 2 { // 失敗したものの送り直しでも、ほかの接続のセッションは終わらない
		failUp(later)
		require.Equal(t, published, f.tools(t, "phone"))
		f.requireCall(t, "device_info", "called device_info", false)
	}

	refuse(first)
	failUp(first)
	require.Equal(t, published, f.tools(t, "phone"))
	f.requireCall(t, "device_info", deviceNotConnected, true)
}

// 動いているものと appSession の違う device.down は、効かなかったことをアプリに知らせる。
func TestEdgeDevice_DownWithAnotherAppSession_ReportsError(t *testing.T) {
	f := newDeviceFixture(t)
	d := f.dialDevice(t, issueDeviceToken(t, f.pairing), "s1")
	d.up(`[]`, `null`)
	f.eventuallyTools(t, "phone", "browser_navigate", "create_pairing_code", "device_info")

	for _, appSession := range []string{"", "s0"} {
		d.send(mcpsrv.EdgeEnvelope{Type: mcpsrv.EdgeFrameDeviceDown, AppSession: appSession})
		require.Contains(t, d.nextError(), "device.down ignored")
		f.requireCall(t, "device_info", "called device_info", false)
	}
	d.down("s1")
	f.eventuallyTools(t, "phone", "create_pairing_code")
}

func TestEdgeDevice_NoDeviceServer_RejectsDeviceUp(t *testing.T) {
	handler, pairing := newTestEdgeWSHandler(t, staticEdgeConfigForWS())
	server := httptest.NewServer(handler)
	defer server.Close()
	f := &deviceFixture{url: wsURL(server)}
	d := f.dialDevice(t, issueDeviceToken(t, pairing), "s1")
	require.Empty(t, d.ready.Servers)
	require.Empty(t, d.ready.DeviceID)
	d.send(mcpsrv.EdgeEnvelope{Type: mcpsrv.EdgeFrameDeviceUp, AppSession: "s1"})
	require.Contains(t, d.nextError(), "no server with provider: device")
}

// デバイスのイベントは監査ログに残り、セッションはそのまま使える。
func TestEdgeDevice_Event_IsAudited(t *testing.T) {
	f := newDeviceFixture(t)
	d := f.dialDevice(t, issueDeviceToken(t, f.pairing), "s1")
	d.up(`[]`, `null`)
	f.eventuallyTools(t, "phone", "browser_navigate", "create_pairing_code", "device_info")

	event := func(params string) {
		d.send(mcpsrv.EdgeEnvelope{
			Type: mcpsrv.EdgeFrameMCP, AppSession: "s1",
			Payload: json.RawMessage(
				`{"jsonrpc":"2.0","method":"notifications/device/event","params":` + params + `}`),
		})
	}
	event(`"broken"`)
	event(`{"type":"notification.received","at":"2027-01-01T00:51:00+09:00",` +
		`"data":{"title":"hi","token":"s3cr3t"}}`)
	f.requireCall(t, "device_info", "called device_info", false)

	var line []byte
	require.Eventually(t, func() bool {
		line, _ = os.ReadFile(f.audit)
		return len(line) > 0 && line[len(line)-1] == '\n'
	}, 5*time.Second, 10*time.Millisecond)
	var record map[string]any
	require.NoError(t, json.Unmarshal(line, &record), "exactly one record: %s", line)
	require.Equal(t, "device_event", record["event"])
	require.Equal(t, "notification.received", record["type"])
	require.Equal(t, "2027-01-01T00:51:00+09:00", record["at"])
	require.Equal(t, d.ready.DeviceID, record["device"])
	require.Equal(t, "static", record["identity"])
	require.Equal(t, map[string]any{"title": "hi", "token": "[REDACTED]"}, record["data"])
}

// serveSessions は、f.url を、認証を token ごとの identityKey に置き換えた接続先に差し替える。
// deviceId は "dev_" + token。
func (f *deviceFixture) serveSessions(
	t *testing.T,
	identityKeys map[string][]domainedge.IdentityKey,
	edit func(*edgeConnSession),
) {
	t.Helper()
	var connSeq atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow() //nolint: errcheck
		var auth mcpsrv.EdgeEnvelope
		_ = wsjson.Read(r.Context(), conn, &auth)
		deviceID := "dev_" + auth.Token
		_ = writeEdgeFrame(r.Context(), conn, mcpsrv.EdgeEnvelope{
			Type: mcpsrv.EdgeFrameReady, DeviceID: deviceID,
		})
		session := newEdgeConnSession(
			fmt.Sprintf("conn%d", connSeq.Add(1)), conn,
			edgeservices.Bindings{Device: identityKeys[auth.Token]}, f.gateway,
		)
		session.deviceID = deviceID
		session.authenticatedAt = time.Now()
		if edit != nil {
			edit(session)
		}
		session.run(r.Context())
	}))
	t.Cleanup(server.Close)
	f.url = wsURL(server)
}

// 失効したデバイスは戻ってこないので、接続を切るときに一覧も消す。
func TestEdgeDevice_Revoked_ClearsCatalog(t *testing.T) {
	f := newDeviceFixture(t)
	var revoked atomic.Bool
	const untilRecheck = time.Second
	f.serveSessions(t, map[string][]domainedge.IdentityKey{
		"1": {domainedge.StaticIdentityKey},
	}, func(session *edgeConnSession) {
		session.authenticatedAt = time.Now().Add(untilRecheck - edgeReauthInterval)
		session.reauthenticate = func(context.Context) error {
			if revoked.Load() {
				return edgeservices.ErrInvalidToken
			}
			return nil
		}
	})

	d := f.dialDevice(t, "1", "s1")
	d.up(`[]`, `null`)
	f.eventuallyTools(t, "phone", "browser_navigate", "create_pairing_code", "device_info")

	revoked.Store(true)
	time.Sleep(untilRecheck)
	d.send(mcpsrv.EdgeEnvelope{Type: mcpsrv.EdgeFramePing})
	require.Equal(t, closeStatusUnauthorized, <-d.closed)
	f.eventuallyTools(t, "phone", "create_pairing_code")
}

// unpair は /edge/unpair で token を失効させる。
func (f *deviceFixture) unpair(t *testing.T, token string) {
	t.Helper()
	require.Equal(t, http.StatusNoContent, f.requestUnpair(t.Context(), f.pairing, token))
}

// requestUnpair は、pairing を使う /edge/unpair の応答の状態コードを返す。
func (f *deviceFixture) requestUnpair(
	ctx context.Context, pairing *edgeservices.PairingService, token string,
) int {
	handler := NewEdgePairHandler(pairing, staticEdgeConfigForWS(),
		WithOnUnpair(f.handler.DisconnectRevoked))
	rec := httptest.NewRecorder()
	handler.Unpair(rec, httptest.NewRequestWithContext(ctx, http.MethodPost,
		"/edge/unpair", strings.NewReader(`{"token":"`+token+`"}`)))
	return rec.Code
}

// waitDisconnected は、デバイスのバインドが外れるまで待つ。
func (f *deviceFixture) waitDisconnected(t *testing.T) {
	t.Helper()
	session := f.agent(t, "phone")
	require.Eventually(t, func() bool {
		// 切断と重なった呼び出しは、案内ではなく通信のエラーで終わることがある。
		result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "device_info"})
		if err != nil {
			return false
		}
		text, ok := result.Content[0].(*mcp.TextContent)
		return ok && strings.Contains(text.Text, deviceNotConnected)
	}, 5*time.Second, 10*time.Millisecond)
}

// 失効の直後に接続を閉じても、切断したあとに失効させても、一覧は残らない。
func TestEdgeDevice_Unpaired_ClearsCatalog(t *testing.T) {
	for name, unpairFirst := range map[string]bool{
		"unpair then disconnect": true, "disconnect then unpair": false,
	} {
		t.Run(name, func(t *testing.T) {
			f := newDeviceFixture(t)
			token := issueDeviceToken(t, f.pairing)
			d := f.dialDevice(t, token, "s1")
			d.up(`[]`, `null`)
			published := []string{"browser_navigate", "create_pairing_code", "device_info"}
			f.eventuallyTools(t, "phone", published...)

			if unpairFirst {
				f.unpair(t, token)
				_ = d.conn.CloseNow() // ゲートウェイも切るので、先に閉じられていることがある
			} else {
				require.NoError(t, d.conn.CloseNow())
				f.waitDisconnected(t)
				require.Equal(t, published, f.tools(t, "phone"))
				f.unpair(t, token)
			}
			f.eventuallyTools(t, "phone", "create_pairing_code")
			f.eventuallyTools(t, "tablet", "create_pairing_code")
		})
	}
}

// 失効させたら、次の確認を待たずに接続を切り、呼び出しを止める。ほかのデバイスの接続は切らない。
func TestEdgeDevice_Unpair_DisconnectsImmediately(t *testing.T) {
	f := newDeviceFixture(t)
	other := f.dialDevice(t, issueDeviceToken(t, f.pairing), "other")
	require.NoError(t, f.store.Del(t.Context(), "edge:pairing_ratelimit:static"))
	token := issueDeviceToken(t, f.pairing)
	idle := f.dialDevice(t, token, "s1")
	d := f.dialDevice(t, token, "s2")
	d.up(`[]`, `null`)
	f.eventuallyTools(t, "phone", "browser_navigate", "create_pairing_code", "device_info")

	f.unpair(t, token)
	require.Equal(t, []string{"create_pairing_code"}, f.tools(t, "phone"))
	f.requireCall(t, "device_info", deviceNotConnected, true)
	require.Equal(t, closeStatusUnauthorized, <-d.closed)
	require.Equal(t, closeStatusUnauthorized, <-idle.closed)

	other.up(`[]`, `null`)
	f.eventuallyTools(t, "phone", "browser_navigate", "create_pairing_code", "device_info")
}

// つなぎ直しの途中でキルスイッチが押されても、前の接続が残した一覧を消す。
func TestEdgeDevice_DownWhileReconnecting_ClearsCatalog(t *testing.T) {
	for name, sendUp := range map[string]bool{
		"before device.up": false, "while device.up is pending": true,
	} {
		t.Run(name, func(t *testing.T) {
			f := newDeviceFixture(t)
			token := issueDeviceToken(t, f.pairing)
			first := f.dialDevice(t, token, "s1")
			first.up(`[]`, `null`)
			f.eventuallyTools(t, "phone", "browser_navigate", "create_pairing_code", "device_info")
			require.NoError(t, first.conn.CloseNow())
			f.waitDisconnected(t)

			second := f.dialDevice(t, token, "s2")
			if sendUp {
				second.sendUpOnly()
			}
			second.send(mcpsrv.EdgeEnvelope{Type: mcpsrv.EdgeFrameDeviceDown, AppSession: "s2"})
			f.eventuallyTools(t, "phone", "create_pairing_code")
		})
	}
}

// nextError は、次に届く error フレームの message を返す。
func (d *fakeDevice) nextError() string {
	d.t.Helper()
	select {
	case message := <-d.errors:
		return message
	case <-time.After(5 * time.Second):
		require.Fail(d.t, "no error frame arrived")
		return ""
	}
}

// down は device.down を送り、ゲートウェイが処理し終えるまで待つ。
func (d *fakeDevice) down(appSession string) {
	d.t.Helper()
	d.send(mcpsrv.EdgeEnvelope{Type: mcpsrv.EdgeFrameDeviceDown, AppSession: appSession})
	d.send(mcpsrv.EdgeEnvelope{Type: "unknown"})
	require.Contains(d.t, d.nextError(), "unknown frame type")
}

// sendUpOnly は device.up だけを送り、initialize が届くまで待つ。アプリはまだ応答しない。
func (d *fakeDevice) sendUpOnly() {
	d.t.Helper()
	d.send(mcpsrv.EdgeEnvelope{
		Type: mcpsrv.EdgeFrameDeviceUp, DeviceID: d.ready.DeviceID, AppSession: d.appSession,
	})
	require.Eventually(d.t, func() bool { return len(d.inbound) > 0 },
		5*time.Second, 10*time.Millisecond)
}

func (d *fakeDevice) requireReplaced() {
	d.t.Helper()
	select {
	case code := <-d.closed:
		require.Equal(d.t, closeStatusReplaced, code)
	case <-time.After(5 * time.Second):
		d.t.Fatal("the replaced device's connection must be closed")
	}
}

// 後勝ちは device.up を送った順で決まる。先に送ったデバイスの応答が遅れても、後のものを奪わない。
func TestEdgeDevice_SlowerEarlierDevice_DoesNotReplaceLater(t *testing.T) {
	f := newDeviceFixture(t)
	keys := []domainedge.IdentityKey{domainedge.StaticIdentityKey}
	f.serveSessions(t, map[string][]domainedge.IdentityKey{"slow": keys, "later": keys}, nil)

	slow := f.dialDevice(t, "slow", "s1")
	slow.sendUpOnly()
	later := f.dialDevice(t, "later", "s2")
	later.app.RemoveTools("browser_navigate")
	later.up(`[]`, `null`)
	f.eventuallyTools(t, "phone", "create_pairing_code", "device_info")

	_, err := slow.app.Connect(t.Context(), deviceTransport{slow}, nil)
	require.NoError(t, err)
	slow.requireReplaced()
	require.Equal(t, []string{"create_pairing_code", "device_info"}, f.tools(t, "phone"))
	f.requireCall(t, "device_info", "called device_info", false)
	require.Empty(t, later.closed)
}

// 複数の identityKey を持つデバイスは、その一部だけを奪われても切断される。
func TestEdgeDevice_PartlyReplaced_ClosesFirst(t *testing.T) {
	f := newDeviceFixture(t)
	f.serveSessions(t, map[string][]domainedge.IdentityKey{
		"both": {domainedge.StaticIdentityKey, "other"},
		"one":  {domainedge.StaticIdentityKey},
	}, nil)
	both := f.dialDevice(t, "both", "s1")
	both.up(`[]`, `null`)
	f.eventuallyTools(t, "phone", "browser_navigate", "create_pairing_code", "device_info")

	one := f.dialDevice(t, "one", "s2")
	one.app.RemoveTools("browser_navigate")
	one.up(`[]`, `null`)
	both.requireReplaced()
	f.eventuallyTools(t, "phone", "create_pairing_code", "device_info")
	f.requireCall(t, "device_info", "called device_info", false)
	require.Empty(t, one.closed)
}

// 1 台のデバイスが監査ログを埋められないよう、イベントの数と data の大きさを制限する。
func TestEdgeDevice_Event_IsLimited(t *testing.T) {
	f := newDeviceFixture(t)
	d := f.dialDevice(t, issueDeviceToken(t, f.pairing), "s1")
	d.up(`[]`, `null`)
	f.eventuallyTools(t, "phone", "browser_navigate", "create_pairing_code", "device_info")

	const limit = 60
	large := strings.Repeat("x", 16<<10)
	for range limit + 5 {
		d.send(mcpsrv.EdgeEnvelope{
			Type: mcpsrv.EdgeFrameMCP, AppSession: "s1",
			Payload: json.RawMessage(`{"jsonrpc":"2.0","method":"notifications/device/event",` +
				`"params":{"type":"t","data":{"body":"` + large + `"}}}`),
		})
	}
	// 一気に送っても、同じ接続で返る結果は捨てられない。
	f.requireCall(t, "device_info", "called device_info", false)

	var raw []byte
	require.Eventually(t, func() bool {
		raw, _ = os.ReadFile(f.audit)
		return bytes.Count(raw, []byte("\n")) == limit
	}, 5*time.Second, 10*time.Millisecond)
	require.NotContains(t, string(raw), "xxxx")
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	require.Len(t, lines, limit)
	var record map[string]any
	require.NoError(t, json.Unmarshal([]byte(lines[0]), &record))
	require.NotContains(t, record, "data")
	require.InDelta(t, len(large)+len(`{"body":""}`), record["data_omitted_bytes"], 0)
}

// 知らない要求に応答しないアプリともつながるよう、最初の要求は initialize にする。
func TestEdgeDevice_Up_StartsWithInitialize(t *testing.T) {
	f := newDeviceFixture(t)
	d := f.dialDevice(t, issueDeviceToken(t, f.pairing), "s1")
	d.sendUpOnly()
	var first struct {
		Method string `json:"method"`
	}
	require.NoError(t, json.Unmarshal(<-d.inbound, &first))
	require.Equal(t, "initialize", first.Method)
}

// タブ向けの app.down は、デバイスセッションに影響しない。
func TestEdgeDevice_AppDown_DoesNotTouchDevice(t *testing.T) {
	f := newDeviceFixture(t)
	d := f.dialDevice(t, issueDeviceToken(t, f.pairing), "s1")
	d.up(`[]`, `null`)
	f.eventuallyTools(t, "phone", "browser_navigate", "create_pairing_code", "device_info")

	for _, origin := range []string{"", domainedge.DeviceOrigin} {
		d.send(mcpsrv.EdgeEnvelope{
			Type: mcpsrv.EdgeFrameAppDown, Origin: origin, AppSession: "s1",
		})
	}
	// error の応答が返れば、その前に送った app.down は処理済み。
	d.send(mcpsrv.EdgeEnvelope{Type: "unknown"})
	require.Contains(t, d.nextError(), "unknown frame type")
	f.requireCall(t, "device_info", "called device_info", false)

	d.send(mcpsrv.EdgeEnvelope{Type: mcpsrv.EdgeFrameDeviceDown, AppSession: "s1"})
	f.eventuallyTools(t, "phone", "create_pairing_code")
}

// 切断しているだけのデバイスの一覧は、ほかのデバイスの device.down では消えない。
func TestEdgeDevice_DownFromAnotherDevice_KeepsCatalog(t *testing.T) {
	f := newDeviceFixture(t)
	keys := []domainedge.IdentityKey{domainedge.StaticIdentityKey}
	f.serveSessions(t, map[string][]domainedge.IdentityKey{"a": keys, "b": keys}, nil)
	a := f.dialDevice(t, "a", "s1")
	a.up(`[]`, `null`)
	published := []string{"browser_navigate", "create_pairing_code", "device_info"}
	f.eventuallyTools(t, "phone", published...)
	require.NoError(t, a.conn.CloseNow())
	f.waitDisconnected(t)

	down := func(d *fakeDevice) {
		d.send(mcpsrv.EdgeEnvelope{Type: mcpsrv.EdgeFrameDeviceDown, AppSession: d.appSession})
		d.send(mcpsrv.EdgeEnvelope{Type: "unknown"})
		require.Contains(t, d.nextError(), "unknown frame type")
	}
	b := f.dialDevice(t, "b", "s2")
	down(b)
	require.Equal(t, published, f.tools(t, "phone"))
	b.sendUpOnly()
	down(b)
	require.Equal(t, published, f.tools(t, "phone"))

	// 公開した本人なら、つなぎ直して device.up を送る前でも消せる。
	down(f.dialDevice(t, "a", "s3"))
	require.Equal(t, []string{"create_pairing_code"}, f.tools(t, "phone"))
}

// 前の接続がまだ切れていなくても、キルスイッチは同じデバイスの呼び出しをすべて止める。
func TestEdgeDevice_DownWhilePreviousConnectionLives_StopsBoth(t *testing.T) {
	for name, secondUp := range map[string]bool{
		"before device.up": false, "while device.up is pending": true,
	} {
		t.Run(name, func(t *testing.T) {
			f := newDeviceFixture(t)
			token := issueDeviceToken(t, f.pairing)
			first := f.dialDevice(t, token, "s1")
			first.up(`[]`, `null`)
			f.eventuallyTools(t, "phone", "browser_navigate", "create_pairing_code", "device_info")

			second := f.dialDevice(t, token, "s2")
			if secondUp {
				second.sendUpOnly()
			}
			second.send(mcpsrv.EdgeEnvelope{Type: mcpsrv.EdgeFrameDeviceDown, AppSession: "s2"})
			second.send(mcpsrv.EdgeEnvelope{Type: "unknown"})
			require.Contains(t, second.nextError(), "unknown frame type")
			require.Equal(t, []string{"create_pairing_code"}, f.tools(t, "phone"))
			f.requireCall(t, "device_info", deviceNotConnected, true)
			first.requireReplaced()
			require.Equal(t, []string{"create_pairing_code"}, f.tools(t, "phone"))

			// device.down を送った接続は残り、上げ直せる。
			second.appSession = "s3"
			second.drainInbound()
			second.up(`[]`, `null`)
			f.eventuallyTools(t, "phone", "browser_navigate", "create_pairing_code", "device_info")
		})
	}
}

// 前の接続の準備が終わっていなくても、あとからツールを公開しない。
func TestEdgeDevice_DownWhilePreviousConnectionIsPending_StopsBoth(t *testing.T) {
	f := newDeviceFixture(t)
	token := issueDeviceToken(t, f.pairing)
	first := f.dialDevice(t, token, "s1")
	first.sendUpOnly()
	second := f.dialDevice(t, token, "s2")
	second.send(mcpsrv.EdgeEnvelope{Type: mcpsrv.EdgeFrameDeviceDown, AppSession: "s2"})
	first.requireReplaced()
	f.requireCall(t, "device_info", deviceNotConnected, true)
	require.Equal(t, []string{"create_pairing_code"}, f.tools(t, "phone"))
}

// drainInbound は、応答しなかった前のデバイスセッション宛ての要求を捨てる。
func (d *fakeDevice) drainInbound() {
	for len(d.inbound) > 0 {
		<-d.inbound
	}
}

// 古い接続の後始末や、遅れて届いた device.down は、あとから張った接続のデバイスを止めない。
func TestEdgeDevice_DownOnOlderConnection_KeepsNewer(t *testing.T) {
	f := newDeviceFixture(t)
	token := issueDeviceToken(t, f.pairing)
	older := f.dialDevice(t, token, "s1")
	newer := f.dialDevice(t, token, "s2")
	newer.up(`[]`, `null`)
	published := []string{"browser_navigate", "create_pairing_code", "device_info"}
	f.eventuallyTools(t, "phone", published...)

	older.send(mcpsrv.EdgeEnvelope{Type: mcpsrv.EdgeFrameDeviceDown, AppSession: "s1"})
	older.send(mcpsrv.EdgeEnvelope{Type: "unknown"})
	require.Contains(t, older.nextError(), "unknown frame type")
	require.Equal(t, published, f.tools(t, "phone"))
	f.requireCall(t, "device_info", "called device_info", false)
	require.Empty(t, newer.closed)
}

// 許可していないパックのツールでは、状態や接続の案内をしない。案内に従っても呼べない。
func TestEdgeDevice_DisallowedPack_IsUnknownTool(t *testing.T) {
	f := newDeviceFixture(t)
	requireUnknown := func() {
		t.Helper()
		_, err := f.agent(t, "phone").CallTool(t.Context(), &mcp.CallToolParams{Name: "files_list"})
		require.ErrorContains(t, err, "unknown tool")
	}
	requireUnknown()

	d := f.dialDevice(t, issueDeviceToken(t, f.pairing), "s1")
	d.up(`[{"name":"files","enabled":true,"requires":["foreground"]}]`, `{"foreground":false}`)
	f.eventuallyTools(t, "phone", "browser_navigate", "create_pairing_code", "device_info")
	requireUnknown()
	// 許可しているサーバーでは案内する。
	text, isError := f.call(t, "tablet", "files_list")
	require.Contains(t, text, "前景にありません")
	require.True(t, isError)
}

// 準備中に止めたか、接続が切れたデバイスは、使われているほかのデバイスを置き換えない。
func TestEdgeDevice_StoppedDuringUp_KeepsOtherDevice(t *testing.T) {
	disconnect := func(t *testing.T, f *deviceFixture, d *fakeDevice) {
		t.Helper()
		session := f.handler.conns.all(d.ready.DeviceID)[0]
		require.NoError(t, d.conn.CloseNow())
		require.Eventually(t, func() bool {
			session.mu.Lock()
			defer session.mu.Unlock()
			return session.closed
		}, 5*time.Second, 5*time.Millisecond)
	}
	for name, stop := range map[string]func(*testing.T, *deviceFixture, *fakeDevice, string){
		"device.down": func(_ *testing.T, _ *deviceFixture, d *fakeDevice, _ string) { d.down("s2") },
		"disconnect": func(t *testing.T, f *deviceFixture, d *fakeDevice, _ string) {
			disconnect(t, f, d)
		},
		"disconnect after resent up": func(
			t *testing.T, f *deviceFixture, d *fakeDevice, _ string,
		) {
			d.up(`[]`, `null`)
			d.send(mcpsrv.EdgeEnvelope{Type: "unknown"})
			require.Contains(t, d.nextError(), "unknown frame type") // 送り直した device.up は受け取り済み
			disconnect(t, f, d)
		},
		"unpair after disconnect": func(
			t *testing.T, f *deviceFixture, d *fakeDevice, token string,
		) {
			disconnect(t, f, d)
			require.NoError(t, f.pairing.Revoke(t.Context(), token))
			f.handler.DisconnectRevoked(t.Context(), d.ready.DeviceID)
		},
	} {
		t.Run(name, func(t *testing.T) {
			var armed atomic.Bool
			building, release := make(chan struct{}), make(chan struct{})
			f := newDeviceFixture(t, mcpsrv.WithReverseServerMiddleware(
				func(string) []mcp.Middleware {
					if armed.CompareAndSwap(true, false) {
						close(building)
						<-release
					}
					return nil
				}))
			used := f.dialDevice(t, issueDeviceToken(t, f.pairing), "s1")
			used.up(`[]`, `null`)
			f.eventuallyTools(t, "phone", "browser_navigate", "create_pairing_code", "device_info")

			require.NoError(t, f.store.Del(t.Context(), "edge:pairing_ratelimit:static"))
			token := issueDeviceToken(t, f.pairing)
			stopped := f.dialDevice(t, token, "s2")
			session := f.handler.conns.all(stopped.ready.DeviceID)[0]
			armed.Store(true)
			stopped.up(`[]`, `null`)
			<-building
			stop(t, f, stopped, token)
			close(release)

			// 止めた device.up の処理が終わってから確かめる。
			require.Eventually(t, func() bool {
				session.mu.Lock()
				defer session.mu.Unlock()
				return session.pendingAppUps == 0
			}, 5*time.Second, 5*time.Millisecond)
			f.requireCall(t, "device_info", "called device_info", false)
			require.Empty(t, used.closed)
		})
	}
}

// device.up を送り直したあとの device.down は、先の device.up の処理がまだ終わっていなくても
// 効く。先の処理が、あとからツールを公開したままにしない。
func TestEdgeDevice_DownAfterResentUp_StopsEarlierUp(t *testing.T) {
	var armed atomic.Bool
	building, release := make(chan struct{}), make(chan struct{})
	// tools/list の応答を受けてから公開するまでの間で、先の device.up を止める。
	f := newDeviceFixture(t, mcpsrv.WithReverseServerMiddleware(func(string) []mcp.Middleware {
		if armed.CompareAndSwap(true, false) {
			close(building)
			<-release
		}
		return nil
	}))
	d := f.dialDevice(t, issueDeviceToken(t, f.pairing), "s1")
	armed.Store(true)
	d.up(`[]`, `null`)
	<-building
	d.send(mcpsrv.EdgeEnvelope{
		Type: mcpsrv.EdgeFrameDeviceUp, DeviceID: d.ready.DeviceID, AppSession: "s1",
	})
	d.send(mcpsrv.EdgeEnvelope{Type: mcpsrv.EdgeFrameDeviceDown, AppSession: "s1"})
	d.send(mcpsrv.EdgeEnvelope{Type: "unknown"})
	require.Contains(t, d.nextError(), "unknown frame type")
	close(release)

	// require.Never は、期限が来ると実行中の確認を待たずに戻るので使わない。
	for deadline := time.Now().Add(300 * time.Millisecond); time.Now().Before(deadline); {
		require.Equal(t, []string{"create_pairing_code"}, f.tools(t, "phone"))
		time.Sleep(10 * time.Millisecond)
	}
	f.requireCall(t, "device_info", deviceNotConnected, true)
}

// 運用者が deviceId で失効させたデバイスは、つなぎ直せない。
func TestEdgeDevice_RevokedByOperator_CannotReconnect(t *testing.T) {
	f := newDeviceFixture(t)
	token := issueDeviceToken(t, f.pairing)
	operator := edgeservices.NewPairingService(f.store)
	d := f.dialDevice(t, token, "s1")
	devices, err := operator.Devices(t.Context(), domainedge.StaticIdentityKey)
	require.NoError(t, err)
	require.Len(t, devices, 1, "a connected device must be listed before device.up")

	d.upAs(`{"platform":"android","model":"SC-54G"}`, `[]`, `null`)
	f.eventuallyTools(t, "phone", "browser_navigate", "create_pairing_code", "device_info")
	f.dialDevice(t, token, "s2")
	devices, err = operator.Devices(t.Context(), domainedge.StaticIdentityKey)
	require.NoError(t, err)
	require.Len(t, devices, 1)
	require.Equal(t, "android", devices[0].Platform)
	require.Equal(t, "SC-54G", devices[0].Model, "reconnecting keeps the model")
	require.Equal(t, d.ready.DeviceID, devices[0].ID)
	_, err = operator.RevokeDevice(t.Context(), devices[0].ID)
	require.NoError(t, err)

	conn, _, err := websocket.Dial(t.Context(), f.url, nil) //nolint:bodyclose
	require.NoError(t, err)
	defer conn.CloseNow() //nolint: errcheck
	require.NoError(t, wsjson.Write(t.Context(), conn,
		mcpsrv.EdgeEnvelope{Type: mcpsrv.EdgeFrameAuth, Token: token}))
	var frame mcpsrv.EdgeEnvelope
	err = wsjson.Read(t.Context(), conn, &frame)
	require.Equal(t, closeStatusUnauthorized, websocket.CloseStatus(err))
}

// 記録の無いデバイスは、運用者が失効させられないのでつながせない。前の記録があれば、更新に失敗しても
// つなげる。
func TestEdgeDevice_RecordFails_IsRefusedUnlessRecordedBefore(t *testing.T) {
	const listPrefix = "sha256/edge:identity_devices:"
	for _, keyPrefix := range []string{"edge:device:", listPrefix} {
		t.Run(keyPrefix, func(t *testing.T) {
			f := newDeviceFixture(t)
			token := issueDeviceToken(t, f.pairing)
			pairing := edgeservices.NewPairingService(&failingSetStore{
				Client: f.store, keyPrefix: keyPrefix, err: errors.New("down"),
			})
			server := httptest.NewServer(
				NewEdgeWSHandler(staticEdgeConfigForWS(), pairing, f.gateway))
			defer server.Close()
			connect := func() (mcpsrv.EdgeEnvelope, error) {
				conn, _, err := websocket.Dial(t.Context(), wsURL(server), nil) //nolint:bodyclose
				require.NoError(t, err)
				defer conn.CloseNow() //nolint: errcheck
				require.NoError(t, wsjson.Write(t.Context(), conn,
					mcpsrv.EdgeEnvelope{Type: mcpsrv.EdgeFrameAuth, Token: token}))
				var frame mcpsrv.EdgeEnvelope
				err = wsjson.Read(t.Context(), conn, &frame)
				return frame, err
			}

			_, err := connect()
			require.Equal(t, websocket.StatusTryAgainLater, websocket.CloseStatus(err))

			// ほかの利用者の一覧にだけ載っていても、この接続の利用者からは見つけられない。一覧に書ければ、
			// 前の記録と合わせて失効させられる。
			require.NoError(t, f.pairing.RecordDevice(t.Context(), token,
				[]domainedge.IdentityKey{"oauth:other"}, "android", "SC-54G"))
			_, err = connect()
			if keyPrefix == listPrefix {
				require.Equal(t, websocket.StatusTryAgainLater, websocket.CloseStatus(err))
			} else {
				require.NoError(t, err)
			}

			require.NoError(t, f.pairing.RecordDevice(t.Context(), token,
				[]domainedge.IdentityKey{domainedge.StaticIdentityKey}, "android", "SC-54G"))
			frame, err := connect()
			require.NoError(t, err)
			require.Equal(t, mcpsrv.EdgeFrameReady, frame.Type)
		})
	}
}

// 拡張だけの token は、デバイスとして記録しない。
func TestEdgeConnSession_Record_SkipsTokenWithoutDevice(t *testing.T) {
	f := newDeviceFixture(t)
	handler := NewEdgeWSHandler(staticEdgeConfigForWS(), f.pairing, f.gateway)
	session := newEdgeConnSession("conn", nil, edgeservices.Bindings{
		WebMCP: []domainedge.IdentityKey{domainedge.StaticIdentityKey},
	}, f.gateway)
	handler.useToken(session, "token")
	require.NoError(t, session.record(t.Context(), nil))
	recorded, err := f.pairing.DeviceRecorded(t.Context(), "token", nil)
	require.NoError(t, err)
	require.False(t, recorded)
}

// 接続中のデバイスは、次に token を確かめ直したときに記録を更新し、失効していれば切る。
func TestEdgeDevice_RevokedByOperator_DisconnectsOnRecheck(t *testing.T) {
	f := newDeviceFixture(t)
	token := issueDeviceToken(t, f.pairing)
	var recheck atomic.Bool
	var recorded atomic.Int64
	var toolsAtFirstRecord atomic.Value
	f.serveSessions(t, map[string][]domainedge.IdentityKey{
		"1": {domainedge.StaticIdentityKey},
	}, func(session *edgeConnSession) {
		// 毎回確かめ直す。
		session.authenticatedAt = time.Time{}
		session.reauthenticate = func(ctx context.Context) error {
			session.authenticatedAt = time.Time{}
			if !recheck.Load() {
				return errors.New("store down")
			}
			_, err := f.pairing.Authenticate(ctx, token)
			return err
		}
		session.recordDevice = func(ctx context.Context, platform, model string) error {
			if recorded.Add(1) == 1 {
				// 機種などは、呼び出せるようになる前に記録する。
				toolsAtFirstRecord.Store(f.tools(t, "phone")) //nolint: contextcheck
			}
			return f.pairing.RecordDevice(ctx, token, session.bindings.Device, platform, model)
		}
	})
	d := f.dialDevice(t, "1", "s1")
	d.up(`[]`, `null`)
	f.eventuallyTools(t, "phone", "browser_navigate", "create_pairing_code", "device_info")
	require.EqualValues(t, 1, recorded.Load())
	require.Equal(t, []string{"create_pairing_code"}, toolsAtFirstRecord.Load())

	recheck.Store(true)
	d.send(mcpsrv.EdgeEnvelope{Type: mcpsrv.EdgeFramePing})
	require.Eventually(t, func() bool { return recorded.Load() > 1 },
		5*time.Second, 10*time.Millisecond, "the record is refreshed while connected")
	d.send(mcpsrv.EdgeEnvelope{Type: mcpsrv.EdgeFrameDeviceDown, AppSession: "s1"})
	f.eventuallyTools(t, "phone", "create_pairing_code")
	whenDown := recorded.Load()
	d.send(mcpsrv.EdgeEnvelope{Type: mcpsrv.EdgeFramePing})
	d.send(mcpsrv.EdgeEnvelope{Type: mcpsrv.EdgeFramePing})
	require.Eventually(t, func() bool { return recorded.Load() >= whenDown+2 },
		5*time.Second, 10*time.Millisecond,
		"the token stays valid while connected, so the record must too")

	_, err := f.pairing.RevokeDevice(t.Context(), edgeservices.DeviceID(token))
	require.NoError(t, err)
	d.send(mcpsrv.EdgeEnvelope{Type: mcpsrv.EdgeFramePing})
	require.Equal(t, closeStatusUnauthorized, <-d.closed)
	f.eventuallyTools(t, "phone", "create_pairing_code")
}

// キルスイッチのあとに、前の接続に残っていた最初の device.up が届いても、ツールを公開しない。
func TestEdgeDevice_LateUpOnEarlierConnectionAfterDown_IsRefused(t *testing.T) {
	f := newDeviceFixture(t)
	token := issueDeviceToken(t, f.pairing)
	earlier := f.dialDevice(t, token, "s1")
	newer := f.dialDevice(t, token, "s2")
	newer.send(mcpsrv.EdgeEnvelope{Type: mcpsrv.EdgeFrameDeviceDown, AppSession: "s2"})
	newer.send(mcpsrv.EdgeEnvelope{Type: "unknown"})
	require.Contains(t, newer.nextError(), "unknown frame type")

	earlier.up(`[]`, `null`)
	earlier.requireReplaced()
	require.Equal(t, []string{"create_pairing_code"}, f.tools(t, "phone"))
	f.requireCall(t, "device_info", deviceNotConnected, true)

	// キルスイッチを戻したあとの接続は受け付ける。
	later := f.dialDevice(t, token, "s3")
	later.up(`[]`, `null`)
	f.eventuallyTools(t, "phone", "browser_navigate", "create_pairing_code", "device_info")
}

// 接続が閉じかけているときに失効し、ストアの障害で失効を確かめられなくても、一覧は残らない。
func TestEdgeDevice_UnpairWhileClosing_StoreDown_ClearsCatalog(t *testing.T) {
	f := newDeviceFixture(t)
	sessions := make(chan *edgeConnSession, 1)
	f.serveSessions(t, map[string][]domainedge.IdentityKey{
		"1": {domainedge.StaticIdentityKey},
	}, func(session *edgeConnSession) {
		session.reauthenticate = func(context.Context) error { return errors.New("store down") }
		session.conns = &f.handler.conns
		session.conns.add(session)
		sessions <- session
	})
	d := f.dialDevice(t, "1", "s1")
	d.up(`[]`, `null`)
	f.eventuallyTools(t, "phone", "browser_navigate", "create_pairing_code", "device_info")

	// run が後始末を始めてチャネルを閉じ、まだバインドを外していないところで失効する。
	(<-sessions).closeAllChannels()
	f.handler.DisconnectRevoked(t.Context(), d.ready.DeviceID)
	f.eventuallyTools(t, "phone", "create_pairing_code")
}

// 端末のコードで発行した token では WebMCP のツールを公開できず、拡張の token では端末のツールを
// 公開できない。エージェントの create_pairing_code から通しで確かめる。
func TestEdgeDevice_TokenKinds_AreNotInterchangeable(t *testing.T) {
	webmcp := ""
	for name, server := range staticReverseServersForWS() {
		if server.Origin == edgeTestOrigin {
			webmcp = name
		}
	}
	require.NotEmpty(t, webmcp)
	for _, tt := range []struct {
		name, issuer string
		frame        mcpsrv.EdgeEnvelope
		want         string
		device       bool
	}{
		{
			"device token cannot bring a tab up", "phone",
			mcpsrv.EdgeEnvelope{
				Type: mcpsrv.EdgeFrameAppUp, Origin: edgeTestOrigin, AppSession: "s1",
			}, "is for a device", true,
		},
		{
			"extension token cannot bring a device up", webmcp,
			mcpsrv.EdgeEnvelope{Type: mcpsrv.EdgeFrameDeviceUp, AppSession: "s1"},
			"is not for a device", false,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newDeviceFixture(t)
			text, isError := f.call(t, tt.issuer, "create_pairing_code")
			require.False(t, isError, text)
			token, err := f.pairing.ExchangeCode(
				t.Context(), regexp.MustCompile(`\d{8}`).FindString(text), "")
			require.NoError(t, err)
			d := f.dialDevice(t, token, "s1")
			require.Equal(t, tt.device, d.ready.DeviceID != "")
			require.Equal(t, tt.device, len(d.ready.Servers) > 0)

			tt.frame.DeviceID = edgeservices.DeviceID(token)
			d.send(tt.frame)
			require.Contains(t, d.nextError(), tt.want)
			require.Equal(t, []string{"create_pairing_code"}, f.tools(t, "phone"))
			require.Equal(t, []string{"create_pairing_code"}, f.tools(t, webmcp))
		})
	}
}

// afterExpireStore は、最初の Expire（token の認証の最後の操作）の直後に hook を呼ぶ。
type afterExpireStore struct {
	store.Client

	once sync.Once
	hook func()
}

func (s *afterExpireStore) Expire(ctx context.Context, key string, ttl time.Duration) error {
	err := s.Client.Expire(ctx, key, ttl)
	s.once.Do(s.hook)
	return err
}

// 認証してから接続を一覧に加えるまでの間に失効しても、失効した token でつながったままにしない。
func TestEdgeDevice_UnpairBeforeRegistration_IsRefused(t *testing.T) {
	f := newDeviceFixture(t)
	token := issueDeviceToken(t, f.pairing)
	racing := &afterExpireStore{Client: f.store}
	handler := NewEdgeWSHandler(
		staticEdgeConfigForWS(), edgeservices.NewPairingService(racing), f.gateway,
	)
	racing.hook = func() {
		assert.NoError(t, f.pairing.Revoke(context.Background(), token))
		handler.DisconnectRevoked(context.Background(), edgeservices.DeviceID(token))
	}
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	conn, _, err := websocket.Dial(t.Context(), wsURL(server), nil) //nolint:bodyclose
	require.NoError(t, err)
	defer conn.CloseNow() //nolint: errcheck
	require.NoError(t, wsjson.Write(t.Context(), conn,
		mcpsrv.EdgeEnvelope{Type: mcpsrv.EdgeFrameAuth, Token: token}))
	var frame mcpsrv.EdgeEnvelope
	err = wsjson.Read(t.Context(), conn, &frame)
	require.Equal(t, closeStatusUnauthorized, websocket.CloseStatus(err), "got %+v", frame)
}

// tokenExpireStore は、edge token の期限を延ばした回数を数える。
type tokenExpireStore struct {
	store.Client
	extended atomic.Int32
}

func (s *tokenExpireStore) Expire(ctx context.Context, key string, ttl time.Duration) error {
	if strings.Contains(key, "edge:token:") {
		s.extended.Add(1)
	}
	return s.Client.Expire(ctx, key, ttl)
}

// 初めての接続で token の期限を延ばさないと、30 日以内に使ったデバイスが期限切れになる。
func TestEdgeDevice_FirstConnection_ExtendsToken(t *testing.T) {
	f := newDeviceFixture(t)
	token := issueDeviceToken(t, f.pairing)
	counting := &tokenExpireStore{Client: f.store}
	server := httptest.NewServer(NewEdgeWSHandler(
		staticEdgeConfigForWS(), edgeservices.NewPairingService(counting), f.gateway,
	))
	t.Cleanup(server.Close)
	conn, _, err := websocket.Dial(t.Context(), wsURL(server), nil) //nolint:bodyclose
	require.NoError(t, err)
	defer conn.CloseNow() //nolint: errcheck
	require.NoError(t, wsjson.Write(t.Context(), conn,
		mcpsrv.EdgeEnvelope{Type: mcpsrv.EdgeFrameAuth, Token: token}))
	var ready mcpsrv.EdgeEnvelope
	require.NoError(t, wsjson.Read(t.Context(), conn, &ready))
	require.Equal(t, mcpsrv.EdgeFrameReady, ready.Type)
	require.Positive(t, counting.extended.Load())
}

// 接続中に利用者を足し、つなぎ直さずに使い続けても、token が期限切れにならない。
func TestEdgeDevice_UserAddedWhileConnected_KeepsExtendingToken(t *testing.T) {
	f := newDeviceFixture(t)
	token := issueDeviceToken(t, f.pairing)
	counting := &tokenExpireStore{Client: f.store}
	pairing := edgeservices.NewPairingService(counting)
	handler := NewEdgeWSHandler(staticEdgeConfigForWS(), pairing, f.gateway)
	for name, device := range map[string][]domainedge.IdentityKey{
		"device": {domainedge.StaticIdentityKey}, "browser extension": nil,
	} {
		t.Run(name, func(t *testing.T) {
			session := newEdgeConnSession(
				"conn",
				nil,
				edgeservices.Bindings{Device: device},
				f.gateway,
			)
			handler.useToken(session, token)
			user := domainedge.IdentityKey("oauth:" + name)
			code, err := pairing.IssueDeviceCode(t.Context(), user)
			require.NoError(t, err)
			_, err = pairing.ExchangeDeviceCode(t.Context(), code, token)
			require.NoError(t, err)

			require.NoError(t, session.reauthenticate(t.Context()))
			require.NoError(t, session.record(t.Context(), nil))
			counting.extended.Store(0)
			require.NoError(t, session.reauthenticate(t.Context()))
			require.Positive(t, counting.extended.Load())
			devices, err := pairing.Devices(t.Context(), user)
			require.NoError(t, err)
			require.Len(t, devices, 1)
		})
	}
}

// device.up の処理中に接続が切れ、後始末が済んでから失効しても、あとから公開した一覧を残さない。
func TestEdgeDevice_RevokedAfterDisconnectDuringUp_ClearsCatalog(t *testing.T) {
	for name, tt := range map[string]struct{ resend, elsewhere bool }{
		"unpair":                   {},
		"unpair after resent up":   {resend: true},
		"revoked on another pod":   {elsewhere: true},
		"another pod after resent": {resend: true, elsewhere: true},
	} {
		t.Run(name, func(t *testing.T) {
			var armed atomic.Bool
			building, release := make(chan struct{}), make(chan struct{})
			// tools/list の応答を受けてから公開するまでの間で、device.up を止める。
			f := newDeviceFixture(t, mcpsrv.WithReverseServerMiddleware(
				func(string) []mcp.Middleware {
					if armed.CompareAndSwap(true, false) {
						close(building)
						<-release
					}
					return nil
				}))
			token := issueDeviceToken(t, f.pairing)
			d := f.dialDevice(t, token, "s1")
			conns := func() []*edgeConnSession { return f.handler.conns.all(d.ready.DeviceID) }
			session := conns()[0]
			armed.Store(true)
			d.up(`[]`, `null`)
			<-building
			if tt.resend {
				// 先の device.up の処理が止まったまま、同じ appSession で送り直す。
				d.send(mcpsrv.EdgeEnvelope{
					Type: mcpsrv.EdgeFrameDeviceUp, DeviceID: d.ready.DeviceID, AppSession: "s1",
				})
				d.send(mcpsrv.EdgeEnvelope{Type: "unknown"})
				require.Contains(t, d.nextError(), "unknown frame type")
			}
			require.NoError(t, d.conn.CloseNow())
			require.Eventually(t, func() bool {
				session.mu.Lock()
				defer session.mu.Unlock()
				return session.closed
			}, 5*time.Second, 5*time.Millisecond)
			time.Sleep(20 * time.Millisecond) // 切断の後始末を先に済ませる
			// 処理中の device.up がある間は、失効を伝えられる。
			require.Len(t, conns(), 1)

			require.NoError(t, f.pairing.Revoke(t.Context(), token))
			if !tt.elsewhere {
				f.handler.DisconnectRevoked(t.Context(), d.ready.DeviceID)
			}
			close(release)
			require.Eventually(t, func() bool {
				return len(conns()) == 0
			}, 5*time.Second, 5*time.Millisecond)
			require.Equal(t, []string{"create_pairing_code"}, f.tools(t, "phone"))
		})
	}
}

// hookedRegistry は、デバイスのバインドとその解除の前後に処理を挟む Registry。
type hookedRegistry struct {
	domainedge.Registry

	beforeBind, beforeUnbind, afterUnbind func()
	// beforeDrop は、接続のバインドをまとめて外す直前に呼ぶ。nil なら何もしない。
	beforeDrop func()
	// dropped は、最初に接続のバインドがまとめて外されたときに閉じる。
	dropped  chan struct{}
	dropOnce sync.Once
}

func (r *hookedRegistry) Bind(
	ctx context.Context, binding domainedge.Binding, handle any,
) (any, bool) {
	r.beforeBind()
	return r.Registry.Bind(ctx, binding, handle)
}

func (r *hookedRegistry) Unbind(
	ctx context.Context, identityKey domainedge.IdentityKey, origin, appSession, connID string,
) (any, bool) {
	r.beforeUnbind()
	defer r.afterUnbind()
	return r.Registry.Unbind(ctx, identityKey, origin, appSession, connID)
}

func (r *hookedRegistry) DropConnection(
	ctx context.Context, connID string,
) []domainedge.DroppedBinding {
	if r.beforeDrop != nil {
		r.beforeDrop()
	}
	defer r.dropOnce.Do(func() { close(r.dropped) })
	return r.Registry.DropConnection(ctx, connID)
}

// 公開してよいと判定したあと、バインドする前に接続が切れると、切断の後始末には外すものが無い。その
// バインドが残っている間に失効しても、一覧を残さない。ほかで失効したときは、device.up の後始末が消す。
func TestEdgeDevice_DisconnectBeforeBind_RevokedAroundUnbind_ClearsCatalog(t *testing.T) {
	for name, tt := range map[string]struct{ afterUnbind, elsewhere bool }{
		"unpair while still bound":           {},
		"revoked elsewhere while bound":      {elsewhere: true},
		"unpair after the unbind":            {afterUnbind: true},
		"revoked elsewhere after the unbind": {afterUnbind: true, elsewhere: true},
	} {
		t.Run(name, func(t *testing.T) {
			registry := &hookedRegistry{
				Registry: edgeservices.NewInMemoryRegistry(), dropped: make(chan struct{}),
			}
			f := newDeviceFixtureWithRegistry(t, registry)
			token := issueDeviceToken(t, f.pairing)
			d := f.dialDevice(t, token, "s1")
			deviceID := d.ready.DeviceID

			registry.beforeBind = func() {
				_ = d.conn.CloseNow()
				<-registry.dropped
				time.Sleep(20 * time.Millisecond) // 切断の後始末を、失効の確認まで済ませる
			}
			// 失効させ、その時点でバインドが残っていたか、一覧が残っていたかを記録する。
			type observation struct{ bound, before, after bool }
			observed := make(chan observation, 1)
			var revoked atomic.Bool
			revoke := func() {
				if !revoked.CompareAndSwap(false, true) {
					return // 失効の処理がバインドを外すときにも呼ばれる
				}
				var o observation
				_, o.bound = registry.Resolve(
					t.Context(), domainedge.StaticIdentityKey, domainedge.DeviceOrigin)
				o.before = f.gateway.HasDeviceCatalog(deviceID)
				assert.NoError(t, f.pairing.Revoke(t.Context(), token))
				if !tt.elsewhere {
					f.handler.DisconnectRevoked(t.Context(), deviceID)
				}
				o.after = f.gateway.HasDeviceCatalog(deviceID)
				observed <- o
			}
			registry.beforeUnbind, registry.afterUnbind = revoke, func() {}
			if tt.afterUnbind {
				registry.beforeUnbind, registry.afterUnbind = func() {}, revoke
			}
			d.up(`[]`, `null`)

			select {
			case o := <-observed:
				// 狙った順序になっていること。
				require.Equal(t, observation{
					bound: !tt.afterUnbind, before: true, after: tt.elsewhere,
				}, o)
			case <-time.After(5 * time.Second):
				require.Fail(t, "device.up was not released after the disconnect")
			}
			require.Eventually(t, func() bool {
				return len(f.handler.conns.all(deviceID)) == 0
			}, 5*time.Second, 5*time.Millisecond)
			require.False(t, f.gateway.HasDeviceCatalog(deviceID))
			require.Equal(t, []string{"create_pairing_code"}, f.tools(t, "phone"))
		})
	}
}

// イベントは、ツールの結果と同じバッファに入れない。続けて届いても、結果が押し出されない。
func TestEdgeDevice_Event_DoesNotUseResponseBuffer(t *testing.T) {
	f := newDeviceFixture(t)
	device, err := mcpsrv.NewEdgeDevice(
		mcpsrv.EdgeEnvelope{DeviceID: "dev_1", AppSession: "s1"},
		"conn-1",
		0,
		nil,
	)
	require.NoError(t, err)
	session := newEdgeConnSession("conn-1", nil, edgeservices.Bindings{}, f.gateway)
	tab := &edgeTabChannel{ch: make(chan json.RawMessage, 1), device: device}
	session.channels[bindingChanKey("", "s1")] = tab

	send := func(payload string) {
		session.dispatch(t.Context(), mcpsrv.EdgeEnvelope{
			Type: mcpsrv.EdgeFrameMCP, AppSession: "s1", Payload: json.RawMessage(payload),
		})
	}
	send(`{"method":"notifications/device/event","params":{"type":"t"}}`)
	require.Empty(t, tab.ch)
	send(`{"id":1,"result":{}}`)
	require.Len(t, tab.ch, 1)
}

// キルスイッチ（device.down）は、切れた前の接続で処理中の device.up にも効く。あとから公開した一覧を
// 残さない。
func TestEdgeDevice_DownAfterPreviousDisconnectedDuringUp_ClearsCatalog(t *testing.T) {
	for name, upFirst := range map[string]bool{"down only": false, "up and down": true} {
		t.Run(name, func(t *testing.T) {
			var armed atomic.Bool
			building, release := make(chan struct{}), make(chan struct{})
			f := newDeviceFixture(t, mcpsrv.WithReverseServerMiddleware(
				func(string) []mcp.Middleware {
					if armed.CompareAndSwap(true, false) {
						close(building)
						<-release
					}
					return nil
				}))
			token := issueDeviceToken(t, f.pairing)
			previous := f.dialDevice(t, token, "s1")
			deviceID := previous.ready.DeviceID
			session := f.handler.conns.all(deviceID)[0]
			armed.Store(true)
			previous.up(`[]`, `null`)
			<-building
			require.NoError(t, previous.conn.CloseNow())
			require.Eventually(t, func() bool {
				session.mu.Lock()
				defer session.mu.Unlock()
				return session.closed
			}, 5*time.Second, 5*time.Millisecond)

			d := f.dialDevice(t, token, "s2")
			if upFirst {
				d.up(`[]`, `null`)
				f.eventuallyTools(
					t,
					"phone",
					"browser_navigate",
					"create_pairing_code",
					"device_info",
				)
			}
			d.down("s2")
			close(release)
			require.Eventually(t, func() bool {
				return len(f.handler.conns.all(deviceID)) == 1
			}, 5*time.Second, 5*time.Millisecond)
			require.Equal(t, []string{"create_pairing_code"}, f.tools(t, "phone"))
		})
	}
}

// 前の接続の device.up が一覧を公開したあとでも、そのバインドを外す前と後のどちらで device.down が
// 届いても、一覧は残らない。
func TestEdgeDevice_DownAroundPreviousUnbind_ClearsCatalog(t *testing.T) {
	for name, afterUnbind := range map[string]bool{"still bound": false, "after the unbind": true} {
		t.Run(name, func(t *testing.T) {
			registry := &hookedRegistry{
				Registry: edgeservices.NewInMemoryRegistry(), dropped: make(chan struct{}),
			}
			f := newDeviceFixtureWithRegistry(t, registry)
			token := issueDeviceToken(t, f.pairing)
			previous := f.dialDevice(t, token, "s1")
			d := f.dialDevice(t, token, "s2")
			deviceID := d.ready.DeviceID

			registry.beforeBind = func() {
				_ = previous.conn.CloseNow()
				<-registry.dropped
				time.Sleep(20 * time.Millisecond) // 切断の後始末を、失効の確認まで済ませる
			}
			published := make(chan bool, 1)
			down := func() {
				published <- f.gateway.HasDeviceCatalog(deviceID)
				d.down("s2")
			}
			registry.beforeUnbind, registry.afterUnbind = down, func() {}
			if afterUnbind {
				registry.beforeUnbind, registry.afterUnbind = func() {}, down
			}
			previous.up(`[]`, `null`)

			select {
			case ok := <-published:
				require.True(t, ok, "the catalog must be published before device.down")
			case <-time.After(5 * time.Second):
				require.Fail(t, "device.up was not released after the disconnect")
			}
			require.Eventually(t, func() bool {
				return len(f.handler.conns.all(deviceID)) == 1
			}, 5*time.Second, 5*time.Millisecond)
			require.Equal(t, []string{"create_pairing_code"}, f.tools(t, "phone"))
		})
	}
}

// 断った device.up を「up」と記録しない。
func TestEdgeDevice_Up_LogsOnlyWhenConnected(t *testing.T) {
	var logs syncBuffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	f := newDeviceFixture(t)
	d := f.dialDevice(t, issueDeviceToken(t, f.pairing), "s1")
	d.up(`[{"name":"files","reason":"denied"}]`, `null`)
	f.eventuallyTools(t, "phone", "browser_navigate", "create_pairing_code", "device_info")
	d.send(mcpsrv.EdgeEnvelope{
		Type: mcpsrv.EdgeFrameDeviceUp, DeviceID: d.ready.DeviceID, AppSession: "s2",
	})
	require.Contains(t, d.nextError(), "another device session is up")
	require.Eventually(t, func() bool {
		return strings.Contains(logs.String(), "edge: device is up")
	}, 5*time.Second, 5*time.Millisecond)
	require.Equal(t, 1, strings.Count(logs.String(), "edge: device is up"))
	require.Contains(t, logs.String(), "platform=android")
	require.Contains(t, logs.String(), "files(disabled:denied)")
}

// syncBuffer は、複数のゴルーチンから書ける bytes.Buffer。
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// 一覧を公開したあとに切れた接続は、チャネルを閉じてからバインドを外すまでの間も、次の接続からの
// device.down に従う。キルスイッチのあとに一覧を残さない。
func TestEdgeDevice_DownWhilePreviousIsDropped_ClearsCatalog(t *testing.T) {
	for name, afterDrop := range map[string]bool{"still bound": false, "after the drop": true} {
		t.Run(name, func(t *testing.T) {
			noop := func() {}
			dropping, release := make(chan struct{}), make(chan struct{})
			registry := &hookedRegistry{
				Registry: edgeservices.NewInMemoryRegistry(), dropped: make(chan struct{}),
				beforeBind: noop, beforeUnbind: noop, afterUnbind: noop,
			}
			registry.beforeDrop = sync.OnceFunc(func() {
				close(dropping)
				<-release
			})
			f := newDeviceFixtureWithRegistry(t, registry)
			token := issueDeviceToken(t, f.pairing)
			previous := f.dialDevice(t, token, "s1")
			deviceID := previous.ready.DeviceID
			previous.up(`[]`, `null`)
			f.eventuallyTools(t, "phone", "browser_navigate", "create_pairing_code", "device_info")
			d := f.dialDevice(t, token, "s2")

			require.NoError(t, previous.conn.CloseNow())
			<-dropping
			if afterDrop {
				close(release)
				<-registry.dropped
			}
			require.True(t, f.gateway.HasDeviceCatalog(deviceID))
			d.down("s2")
			if !afterDrop {
				close(release)
			}
			require.Eventually(t, func() bool {
				return len(f.handler.conns.all(deviceID)) == 1
			}, 5*time.Second, 5*time.Millisecond)
			require.Equal(t, []string{"create_pairing_code"}, f.tools(t, "phone"))
		})
	}
}

// 前の接続で受けた停止は、その接続でデバイスを動かしていなければ、あとから公開した一覧を消さない。
func TestEdgeDevice_IdlePreviousCloses_KeepsLaterCatalog(t *testing.T) {
	f := newDeviceFixture(t)
	token := issueDeviceToken(t, f.pairing)
	idle := f.dialDevice(t, token, "s1")
	deviceID := idle.ready.DeviceID
	d := f.dialDevice(t, token, "s2")
	d.down("s2")
	d.up(`[]`, `null`)
	f.eventuallyTools(t, "phone", "browser_navigate", "create_pairing_code", "device_info")

	for i, conn := range []*fakeDevice{d, idle} {
		require.NoError(t, conn.conn.CloseNow())
		require.Eventually(t, func() bool {
			return len(f.handler.conns.all(deviceID)) == 1-i
		}, 5*time.Second, 5*time.Millisecond)
	}
	require.Equal(t,
		[]string{"browser_navigate", "create_pairing_code", "device_info"}, f.tools(t, "phone"))
}

// blockFirst は、最初の呼び出しだけを release が閉じるまで止める関数を返す。止まったら reached を閉じる。
func blockFirst() (hook func(), reached <-chan struct{}, release func()) {
	var used atomic.Bool
	reachedCh, releaseCh := make(chan struct{}), make(chan struct{})
	return func() {
		if used.CompareAndSwap(false, true) {
			close(reachedCh)
			<-releaseCh
		}
	}, reachedCh, func() { close(releaseCh) }
}

func (f *deviceFixture) waitConns(t *testing.T, deviceID string, want int) {
	t.Helper()
	require.Eventually(t, func() bool {
		return len(f.handler.conns.all(deviceID)) == want
	}, 5*time.Second, 5*time.Millisecond)
}

// device.down で止めた接続の後始末が遅れても、そのあとに公開した一覧は消さない。一覧は、切断だけなら
// 残すため。
func TestEdgeDevice_LateCleanupAfterDown_KeepsLaterCatalog(t *testing.T) {
	later := []string{"browser_navigate", "create_pairing_code", "device_info"}

	t.Run("dropped connection", func(t *testing.T) {
		noop := func() {}
		hook, dropping, release := blockFirst()
		registry := &hookedRegistry{
			Registry: edgeservices.NewInMemoryRegistry(), dropped: make(chan struct{}),
			beforeBind: noop, beforeUnbind: noop, afterUnbind: noop, beforeDrop: hook,
		}
		f := newDeviceFixtureWithRegistry(t, registry)
		token := issueDeviceToken(t, f.pairing)
		previous := f.dialDevice(t, token, "s1")
		deviceID := previous.ready.DeviceID
		previous.up(`[]`, `null`)
		f.eventuallyTools(t, "phone", later...)
		d := f.dialDevice(t, token, "s2")
		require.NoError(t, previous.conn.CloseNow())
		<-dropping

		d.down("s2")
		d.up(`[]`, `null`)
		f.eventuallyCall(t, "device_info", "called device_info")
		require.NoError(t, d.conn.CloseNow())
		f.waitConns(t, deviceID, 1)
		release()
		f.waitConns(t, deviceID, 0)
		require.Equal(t, later, f.tools(t, "phone"))
	})

	t.Run("pending device.up", func(t *testing.T) {
		var armed atomic.Bool
		hook, building, release := blockFirst()
		f := newDeviceFixture(t, mcpsrv.WithReverseServerMiddleware(
			func(string) []mcp.Middleware {
				if armed.Load() {
					hook()
				}
				return nil
			}))
		token := issueDeviceToken(t, f.pairing)
		pending := f.dialDevice(t, token, "s1")
		deviceID := pending.ready.DeviceID
		session := f.handler.conns.all(deviceID)[0]
		armed.Store(true)
		pending.up(`[]`, `null`)
		<-building
		pending.down("s1")

		d := f.dialDevice(t, token, "s2")
		d.up(`[]`, `null`)
		f.eventuallyCall(t, "device_info", "called device_info")
		require.NoError(t, d.conn.CloseNow())
		f.waitConns(t, deviceID, 1)
		release()
		require.Eventually(t, func() bool {
			session.mu.Lock()
			defer session.mu.Unlock()
			return session.pendingAppUps == 0
		}, 5*time.Second, 5*time.Millisecond)
		require.Equal(t, later, f.tools(t, "phone"))
	})
}

func (f *deviceFixture) eventuallyCall(t *testing.T, tool, want string) {
	t.Helper()
	require.Eventually(t, func() bool {
		result, err := f.agent(t, "phone").CallTool(t.Context(), &mcp.CallToolParams{Name: tool})
		if err != nil {
			return false
		}
		text, ok := result.Content[0].(*mcp.TextContent)
		return ok && strings.Contains(text.Text, want)
	}, 5*time.Second, 10*time.Millisecond)
}

// 一部の identityKey だけを別のデバイスに奪われて切られた接続も、後始末が終わるまでは次の接続からの
// device.down に従う。
func TestEdgeDevice_DownWhilePartlyReplacedIsDropped_ClearsCatalog(t *testing.T) {
	noop := func() {}
	hook, dropping, release := blockFirst()
	registry := &hookedRegistry{
		Registry: edgeservices.NewInMemoryRegistry(), dropped: make(chan struct{}),
		beforeBind: noop, beforeUnbind: noop, afterUnbind: noop, beforeDrop: hook,
	}
	f := newDeviceFixtureWithRegistry(t, registry)
	f.serveSessions(t, map[string][]domainedge.IdentityKey{
		"both": {domainedge.StaticIdentityKey, "other"},
		"one":  {domainedge.StaticIdentityKey},
	}, func(session *edgeConnSession) {
		session.conns = &f.handler.conns
		session.conns.add(session)
	})
	both := f.dialDevice(t, "both", "s1")
	both.up(`[]`, `null`)
	f.eventuallyTools(t, "phone", "browser_navigate", "create_pairing_code", "device_info")
	f.dialDevice(t, "one", "s2").up(`[]`, `null`)
	both.requireReplaced()
	<-dropping

	again := f.dialDevice(t, "both", "s3")
	again.down("s3")
	require.True(t, f.gateway.HasDeviceCatalog("dev_both"))
	release()
	require.Eventually(t, func() bool {
		return !f.gateway.HasDeviceCatalog("dev_both")
	}, 3*time.Second, 5*time.Millisecond)
}

// 置き換えられた接続を切る処理が遅れても、その間に同じ接続で始め直したセッションは切らない。
func TestEdgeDevice_LateCloseReplaced_KeepsRestartedSession(t *testing.T) {
	f := newDeviceFixture(t)
	d := f.dialDevice(t, issueDeviceToken(t, f.pairing), "s1")
	d.up(`[]`, `null`)
	f.eventuallyTools(t, "phone", "browser_navigate", "create_pairing_code", "device_info")
	session := f.handler.conns.all(d.ready.DeviceID)[0]
	session.mu.Lock()
	replaced := session.channels[bindingChanKey("", "s1")].device
	session.mu.Unlock()
	require.NotNil(t, replaced)

	d.down("s1")
	d.send(mcpsrv.EdgeEnvelope{
		Type: mcpsrv.EdgeFrameDeviceUp, DeviceID: d.ready.DeviceID, AppSession: "s2",
	})
	require.Eventually(t, func() bool {
		session.mu.Lock()
		defer session.mu.Unlock()
		return session.channels[bindingChanKey("", "s2")] != nil
	}, 5*time.Second, 5*time.Millisecond)
	session.closeReplaced(replaced)
	d.down("s2") // 接続が切れていれば、応答が返らない
	require.Empty(t, d.closed)
}

// device.down は、届いた時点で残っている同じデバイスの一覧をすべて消す。処理中の device.up より
// あとに、別の接続が公開したものも残さない。
func TestEdgeDevice_DownWhilePending_ClearsLaterCatalog(t *testing.T) {
	var armed atomic.Bool
	hook, building, release := blockFirst()
	f := newDeviceFixture(t, mcpsrv.WithReverseServerMiddleware(
		func(string) []mcp.Middleware {
			if armed.Load() {
				hook()
			}
			return nil
		}))
	defer release()
	token := issueDeviceToken(t, f.pairing)
	pending := f.dialDevice(t, token, "s1")
	armed.Store(true)
	pending.up(`[]`, `null`)
	<-building

	d := f.dialDevice(t, token, "s2")
	d.up(`[]`, `null`)
	f.eventuallyCall(t, "device_info", "called device_info")
	require.NoError(t, d.conn.CloseNow())
	f.waitConns(t, d.ready.DeviceID, 1)
	require.True(t, f.gateway.HasDeviceCatalog(d.ready.DeviceID))
	pending.down("s1")
	require.Equal(t, []string{"create_pairing_code"}, f.tools(t, "phone"))
}

// 公開してよいと判定したあと、バインドする前に /edge/unpair や device.down を受けても、それらが戻った時点で
// バインドも一覧も残っていない。
func TestEdgeDevice_StoppedBetweenPublishAndBind_LeavesNothing(t *testing.T) {
	for name, stop := range map[string]func(*deviceFixture, string){
		"unpair": func(f *deviceFixture, token string) { f.unpair(t, token) },
		"device.down on a newer connection": func(f *deviceFixture, token string) {
			f.dialDevice(t, token, "s2").down("s2")
		},
	} {
		t.Run(name, func(t *testing.T) {
			bindHook, binding, releaseBind := blockFirst()
			cleanupHook, cleaning, releaseCleanup := blockFirst()
			noop := func() {}
			registry := &hookedRegistry{
				Registry: edgeservices.NewInMemoryRegistry(), dropped: make(chan struct{}),
				beforeBind: bindHook, afterUnbind: noop,
			}
			// device.up の後始末だけを止めておく。止める側も、そのあと g.mu を持ったまま外すので、
			// 呼ばれた回数では見分けられない。
			var once sync.Once
			unbinding := make(chan struct{})
			registry.beforeUnbind = func() {
				if bytes.Contains(debug.Stack(), []byte(").bringAppUp(")) {
					cleanupHook()
					return
				}
				once.Do(func() { close(unbinding) })
			}
			f := newDeviceFixtureWithRegistry(t, registry)
			token := issueDeviceToken(t, f.pairing)
			d := f.dialDevice(t, token, "s1")
			d.up(`[]`, `null`)
			<-binding

			done := make(chan struct{})
			go func() {
				defer close(done)
				stop(f, token)
			}()
			<-unbinding
			time.Sleep(20 * time.Millisecond) // 止める側が、公開の終わりを待つところまで進める
			releaseBind()
			<-cleaning
			<-done
			_, bound := registry.Resolve(
				t.Context(), domainedge.StaticIdentityKey, domainedge.DeviceOrigin)
			assert.False(t, bound)
			assert.False(t, f.gateway.HasDeviceCatalog(d.ready.DeviceID))
			assert.Equal(t, []string{"create_pairing_code"}, f.tools(t, "phone"))
			releaseCleanup()
		})
	}
}

// 準備の遅れた古い device.up は、あとから公開した別のデバイスの一覧を、そのデバイスが切れたあとでも
// 上書きしない。
func TestEdgeDevice_LateOlderUp_KeepsCatalogOfDisconnectedNewer(t *testing.T) {
	var armed atomic.Bool
	hook, building, release := blockFirst()
	f := newDeviceFixture(t, mcpsrv.WithReverseServerMiddleware(
		func(string) []mcp.Middleware {
			if armed.Load() {
				hook()
			}
			return nil
		}))
	keys := []domainedge.IdentityKey{domainedge.StaticIdentityKey}
	f.serveSessions(t, map[string][]domainedge.IdentityKey{"older": keys, "newer": keys}, nil)
	older := f.dialDevice(t, "older", "s1")
	armed.Store(true)
	older.up(`[]`, `null`)
	<-building

	newer := f.dialDevice(t, "newer", "s2")
	newer.app.RemoveTools("browser_navigate")
	newer.up(`[]`, `null`)
	want := []string{"create_pairing_code", "device_info"}
	f.eventuallyTools(t, "phone", want...)
	require.NoError(t, newer.conn.CloseNow())
	f.waitDisconnected(t)

	release()
	older.requireReplaced()
	require.Equal(t, want, f.tools(t, "phone"))
	f.requireCall(t, "device_info", deviceNotConnected, true)
}

// initialize に答えないアプリには、edge の ping が続いていても期限でエラーを返す。答えたものは、期限を
// 過ぎても使える。
func TestEdgeDevice_Initialize_HasDeadline(t *testing.T) {
	const timeout = 300 * time.Millisecond
	f := newDeviceFixture(t)
	f.servers["phone"].CallTimeout = timeout
	f.servers["tablet"].CallTimeout = timeout / 10 // 最も長いものを使う
	d := f.dialDevice(t, issueDeviceToken(t, f.pairing), "s1")
	silent := mcpsrv.EdgeEnvelope{
		Type: mcpsrv.EdgeFrameDeviceUp, DeviceID: d.ready.DeviceID, AppSession: "silent",
	}
	started := time.Now()
	d.send(silent)
	ping := time.NewTicker(timeout / 10)
	defer ping.Stop()
	deadline := time.After(10 * timeout)
	for failed := false; !failed; {
		select {
		case message := <-d.errors:
			require.Contains(t, message, "connect to device")
			failed = true
		case <-ping.C:
			d.send(mcpsrv.EdgeEnvelope{Type: mcpsrv.EdgeFramePing})
		case <-deadline:
			t.Fatal("device.up must fail when the app does not answer initialize")
		}
	}
	require.GreaterOrEqual(t, time.Since(started), timeout)
	for len(d.inbound) > 0 {
		<-d.inbound // 答えなかった initialize を、次のセッションに渡さない
	}

	d.up(`[]`, `null`)
	f.eventuallyCall(t, "device_info", "called device_info")
	time.Sleep(2 * timeout)
	f.requireCall(t, "device_info", "called device_info", false)
}

// 同じデバイスの接続どうしは、張った順で新しさが決まる。切れかけた前の接続に残っていた device.up が
// あとから届いても、使っている接続を切らない。
func TestEdgeDevice_LateUpOnEarlierConnection_KeepsNewer(t *testing.T) {
	for name, newerIsPending := range map[string]bool{
		"newer is connected": false, "newer is being prepared": true,
	} {
		t.Run(name, func(t *testing.T) {
			f := newDeviceFixture(t)
			token := issueDeviceToken(t, f.pairing)
			older := f.dialDevice(t, token, "s1")
			older.app.RemoveTools("browser_navigate")
			newer := f.dialDevice(t, token, "s2")
			newerTools := []string{"browser_navigate", "create_pairing_code", "device_info"}
			if newerIsPending {
				newer.sendUpOnly()
				older.up(`[]`, `null`)
				f.eventuallyTools(t, "phone", "create_pairing_code", "device_info")
				_, err := newer.app.Connect(t.Context(), deviceTransport{newer}, nil)
				require.NoError(t, err)
			} else {
				newer.up(`[]`, `null`)
				f.eventuallyTools(t, "phone", newerTools...)
				older.up(`[]`, `null`)
			}

			older.requireReplaced()
			f.eventuallyTools(t, "phone", newerTools...)
			f.requireCall(t, "device_info", "called device_info", false)
			require.Empty(t, newer.closed)
		})
	}
}

// 新しい接続が切れていれば、残っている前の接続で使い続けられる。
func TestEdgeDevice_UpOnEarlierConnection_AfterNewerDisconnected(t *testing.T) {
	f := newDeviceFixture(t)
	token := issueDeviceToken(t, f.pairing)
	older := f.dialDevice(t, token, "s1")
	older.app.RemoveTools("browser_navigate")
	newer := f.dialDevice(t, token, "s2")
	newer.up(`[]`, `null`)
	f.eventuallyCall(t, "device_info", "called device_info")
	require.NoError(t, newer.conn.CloseNow())
	f.waitDisconnected(t)

	older.up(`[]`, `null`)
	f.eventuallyCall(t, "device_info", "called device_info")
	require.Equal(t, []string{"create_pairing_code", "device_info"}, f.tools(t, "phone"))
	require.Empty(t, older.closed)
}

// failingDelStore は、fail が true の間、Del を失敗させる。cancel があれば、失効の印を書いたところで呼ぶ。
type failingDelStore struct {
	store.Client
	fail   atomic.Bool
	cancel func()
}

func (s *failingDelStore) Set(
	ctx context.Context, key string, value any, ttl time.Duration,
) error {
	err := s.Client.Set(ctx, key, value, ttl)
	if s.cancel != nil {
		s.cancel()
	}
	return err
}

func (s *failingDelStore) Del(ctx context.Context, key string) error {
	if s.fail.Load() {
		return errors.New("store down")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.Client.Del(ctx, key)
}

// 失効したあとの後片付けに失敗しても、接続はその場で切る。やり直せば片付く。
func TestEdgeDevice_Unpair_CleanupFails_DisconnectsImmediately(t *testing.T) {
	f := newDeviceFixture(t)
	token := issueDeviceToken(t, f.pairing)
	d := f.dialDevice(t, token, "s1")
	d.up(`[]`, `null`)
	f.eventuallyCall(t, "device_info", "called device_info")

	failing := &failingDelStore{Client: f.store}
	failing.fail.Store(true)
	pairing := edgeservices.NewPairingService(failing)
	require.Equal(t, http.StatusInternalServerError, f.requestUnpair(t.Context(), pairing, token))
	require.Equal(t, []string{"create_pairing_code"}, f.tools(t, "phone"))
	f.requireCall(t, "device_info", deviceNotConnected, true)
	require.Equal(t, closeStatusUnauthorized, <-d.closed)

	failing.fail.Store(false)
	require.Equal(t, http.StatusNoContent, f.requestUnpair(t.Context(), pairing, token))
}

// 応答を待たずに切ったアプリの要求も、途中で止めない。
func TestEdgeDevice_Unpair_CanceledRequest_IsFinished(t *testing.T) {
	f := newDeviceFixture(t)
	token := issueDeviceToken(t, f.pairing)
	ctx, cancel := context.WithCancel(t.Context())
	pairing := edgeservices.NewPairingService(&failingDelStore{Client: f.store, cancel: cancel})
	require.Equal(t, http.StatusNoContent, f.requestUnpair(ctx, pairing, token))
	require.Error(t, ctx.Err())
}

// 失効などで止めた接続に、閉じ切るまでの間に届いた device.up は受け付けない。
func TestEdgeDevice_UpAfterStop_IsIgnored(t *testing.T) {
	f := newDeviceFixture(t)
	d := f.dialDevice(t, issueDeviceToken(t, f.pairing), "s1")
	session := f.handler.conns.all(d.ready.DeviceID)[0]
	session.closeAllChannels()
	d.up(`[]`, `null`)
	d.send(mcpsrv.EdgeEnvelope{Type: "unknown"})
	require.Contains(t, d.nextError(), "unknown frame type")
	session.mu.Lock()
	defer session.mu.Unlock()
	require.Empty(t, session.channels)
}

// 動いているものと違う appSession の device.down は、前の接続も止めない。
func TestEdgeDevice_DownWithAnotherAppSession_KeepsEarlierConnection(t *testing.T) {
	f := newDeviceFixture(t)
	token := issueDeviceToken(t, f.pairing)
	idle := f.dialDevice(t, token, "s0")
	d := f.dialDevice(t, token, "s1")
	d.up(`[]`, `null`)
	f.eventuallyCall(t, "device_info", "called device_info")
	d.send(mcpsrv.EdgeEnvelope{Type: mcpsrv.EdgeFrameDeviceDown, AppSession: "old"})
	require.Contains(t, d.nextError(), "device.down ignored")
	session := f.handler.conns.all(idle.ready.DeviceID)[0]
	session.mu.Lock()
	defer session.mu.Unlock()
	require.False(t, session.deviceStopped)
}

// 別のプロセスで失効したときは、device.up を送っていない接続が切れたときにも、前の接続が残した一覧を消す。
func TestEdgeDevice_RevokedElsewhere_IdleConnectionCloses_ClearsCatalog(t *testing.T) {
	f := newDeviceFixture(t)
	token := issueDeviceToken(t, f.pairing)
	d := f.dialDevice(t, token, "s1")
	id := d.ready.DeviceID
	d.up(`[]`, `null`)
	f.eventuallyCall(t, "device_info", "called device_info")
	require.NoError(t, d.conn.CloseNow())
	f.waitConns(t, id, 0)
	idle := f.dialDevice(t, token, "s2")
	require.True(t, f.gateway.HasDeviceCatalog(id))

	require.NoError(t, f.pairing.Revoke(t.Context(), token))
	require.NoError(t, idle.conn.CloseNow())
	require.Eventually(t, func() bool { return !f.gateway.HasDeviceCatalog(id) },
		5*time.Second, 10*time.Millisecond)
}
