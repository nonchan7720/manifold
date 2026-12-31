package httphandler

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
	"github.com/nonchan7720/manifold/pkg/internal/mcpsrv"
	edgeservices "github.com/nonchan7720/manifold/pkg/services/edge"
	"github.com/stretchr/testify/require"
)

// deviceFixture は、provider: device のサーバーを持つゲートウェイ。
type deviceFixture struct {
	store   *memory.Client
	pairing *edgeservices.PairingService
	gateway *mcpsrv.ReverseGateway
	url     string
	audit   string
}

func newDeviceFixture(t *testing.T) *deviceFixture {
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
		edgeservices.NewInMemoryRegistry(), pairing, staticEdgeConfigForWS(), servers,
		mcpsrv.WithDeviceEventAudit(audit),
	)
	gateway.Init(t.Context())
	server := httptest.NewServer(NewEdgeWSHandler(staticEdgeConfigForWS(), pairing, gateway))
	t.Cleanup(server.Close)
	return &deviceFixture{
		store:   storeClient,
		pairing: pairing,
		gateway: gateway,
		url:     wsURL(server),
		audit:   auditPath,
	}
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
	_, err := d.app.Connect(d.t.Context(), deviceTransport{d}, nil)
	require.NoError(d.t, err)
	d.send(mcpsrv.EdgeEnvelope{
		Type: mcpsrv.EdgeFrameDeviceUp, DeviceID: d.ready.DeviceID, AppSession: d.appSession,
		// 知らない項目や、想定と型の違う項目があっても受け付ける。
		Device: json.RawMessage(`{"platform":"android","model":42}`),
		Packs:  json.RawMessage(packs), State: json.RawMessage(state),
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
	token := issueEdgeToken(t, f.pairing)
	d := f.dialDevice(t, token, "s1")
	require.Equal(t, edgeservices.DeviceID(token), d.ready.DeviceID)
	require.Equal(t, []mcpsrv.EdgeDeviceServer{
		{Name: "phone", Packs: []string{"device", "browser"}}, {Name: "tablet"},
	}, d.ready.Servers)
	require.Equal(t, []string{"https://app1.example.com"}, d.ready.Origins)
}

// packs で許可していないパックのツールは、一覧にも出ず、呼んでも通らない。
func TestEdgeDevice_Up_ExposesOnlyAllowedPacks(t *testing.T) {
	f := newDeviceFixture(t)
	f.dialDevice(t, issueEdgeToken(t, f.pairing), "s1").up(`[]`, `null`)

	f.eventuallyTools(t, "phone", "browser_navigate", "create_pairing_code", "device_info")
	f.eventuallyTools(t, "tablet",
		"browser_navigate", "create_pairing_code", "device_info", "files_list")
	f.requireCall(t, "device_info", "called device_info", false)

	_, err := f.agent(t, "phone").CallTool(t.Context(), &mcp.CallToolParams{Name: "files_list"})
	require.ErrorContains(t, err, "unknown tool")
}

func TestEdgeDevice_ToolListChanged_UpdatesCatalog(t *testing.T) {
	f := newDeviceFixture(t)
	d := f.dialDevice(t, issueEdgeToken(t, f.pairing), "s1")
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
	d := f.dialDevice(t, issueEdgeToken(t, f.pairing), "s1")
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
	token := issueEdgeToken(t, f.pairing)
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
	require.Eventually(t, func() bool {
		text, _ := f.call(t, "phone", "device_info")
		return strings.Contains(text, deviceNotConnected)
	}, 5*time.Second, 10*time.Millisecond)
	require.Equal(t, want, f.tools(t, "phone"))

	f.dialDevice(t, token, "s2").up(`[]`, `null`)
	require.Eventually(t, func() bool {
		text, _ := f.call(t, "phone", "device_info")
		return text == "called device_info"
	}, 5*time.Second, 10*time.Millisecond)
}

func TestEdgeDevice_State_GatesPacksThatRequireForeground(t *testing.T) {
	f := newDeviceFixture(t)
	d := f.dialDevice(t, issueEdgeToken(t, f.pairing), "s1")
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
	require.Equal(t, "device.state failed: invalid state", <-d.errors)
}

// 別のデバイスがつながると後勝ちになり、前の接続は 4409 で切れる。新しい接続は影響を受けない。
func TestEdgeDevice_SecondDevice_ReplacesAndClosesFirst(t *testing.T) {
	f := newDeviceFixture(t)
	first := f.dialDevice(t, issueEdgeToken(t, f.pairing), "s1")
	first.up(`[]`, `null`)
	f.eventuallyTools(t, "phone", "browser_navigate", "create_pairing_code", "device_info")

	// 同じ利用者へのコードの発行は 30 秒に 1 回なので、その印を消す。
	require.NoError(t, f.store.Del(t.Context(), "edge:pairing_ratelimit:static"))
	second := f.dialDevice(t, issueEdgeToken(t, f.pairing), "s2")
	require.NotEqual(t, first.ready.DeviceID, second.ready.DeviceID)
	second.app.RemoveTools("browser_navigate")
	second.up(`[]`, `null`)
	select {
	case code := <-first.closed:
		require.Equal(t, closeStatusReplaced, code)
	case <-time.After(5 * time.Second):
		t.Fatal("the replaced device's connection must be closed")
	}
	f.eventuallyTools(t, "phone", "create_pairing_code", "device_info")
	f.requireCall(t, "device_info", "called device_info", false)
	require.Never(t, func() bool { return len(second.closed) > 0 },
		100*time.Millisecond, 10*time.Millisecond)
}

func TestEdgeDevice_Up_Rejected(t *testing.T) {
	f := newDeviceFixture(t)
	d := f.dialDevice(t, issueEdgeToken(t, f.pairing), "s1")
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
		"packs is not a list": {
			mcpsrv.EdgeEnvelope{
				DeviceID: id, AppSession: "s1", Packs: json.RawMessage(`{"name":"x"}`),
			},
			"invalid packs",
		},
	} {
		t.Run(name, func(t *testing.T) {
			tc.frame.Type = mcpsrv.EdgeFrameDeviceUp
			d.send(tc.frame)
			require.Contains(t, <-d.errors, tc.want)
		})
	}

	d.up(`[]`, `null`)
	f.eventuallyTools(t, "phone", "browser_navigate", "create_pairing_code", "device_info")
	d.send(mcpsrv.EdgeEnvelope{
		Type: mcpsrv.EdgeFrameDeviceUp, DeviceID: id, AppSession: "s2",
	})
	require.Contains(t, <-d.errors, "another device session is up")
	f.requireCall(t, "device_info", "called device_info", false)
}

func TestEdgeDevice_NoDeviceServer_RejectsDeviceUp(t *testing.T) {
	handler, pairing := newTestEdgeWSHandler(t, staticEdgeConfigForWS())
	server := httptest.NewServer(handler)
	defer server.Close()
	f := &deviceFixture{url: wsURL(server)}
	d := f.dialDevice(t, issueEdgeToken(t, pairing), "s1")
	require.Empty(t, d.ready.Servers)
	require.Empty(t, d.ready.DeviceID)
	d.send(mcpsrv.EdgeEnvelope{Type: mcpsrv.EdgeFrameDeviceUp, AppSession: "s1"})
	require.Contains(t, <-d.errors, "no server with provider: device")
}

// デバイスのイベントは監査ログに残り、セッションはそのまま使える。
func TestEdgeDevice_Event_IsAudited(t *testing.T) {
	f := newDeviceFixture(t)
	d := f.dialDevice(t, issueEdgeToken(t, f.pairing), "s1")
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

// 失効したデバイスは戻ってこないので、接続を切るときに一覧も消す。
func TestEdgeDevice_Revoked_ClearsCatalog(t *testing.T) {
	f := newDeviceFixture(t)
	var revoked atomic.Bool
	const untilRecheck = time.Second
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow() //nolint: errcheck
		var auth mcpsrv.EdgeEnvelope
		_ = wsjson.Read(r.Context(), conn, &auth)
		_ = writeEdgeFrame(r.Context(), conn, mcpsrv.EdgeEnvelope{
			Type: mcpsrv.EdgeFrameReady, DeviceID: "dev_1",
		})
		session := newEdgeConnSession(
			"conn", conn, []domainedge.IdentityKey{domainedge.StaticIdentityKey}, f.gateway,
		)
		session.deviceID = "dev_1"
		session.authenticatedAt = time.Now().Add(untilRecheck - edgeReauthInterval)
		session.reauthenticate = func(context.Context) error {
			if revoked.Load() {
				return edgeservices.ErrInvalidToken
			}
			return nil
		}
		session.run(r.Context())
	}))
	t.Cleanup(server.Close)
	f.url = wsURL(server)

	d := f.dialDevice(t, "token", "s1")
	d.up(`[]`, `null`)
	f.eventuallyTools(t, "phone", "browser_navigate", "create_pairing_code", "device_info")

	revoked.Store(true)
	time.Sleep(untilRecheck)
	d.send(mcpsrv.EdgeEnvelope{Type: mcpsrv.EdgeFramePing})
	require.Equal(t, closeStatusUnauthorized, <-d.closed)
	f.eventuallyTools(t, "phone", "create_pairing_code")
}
