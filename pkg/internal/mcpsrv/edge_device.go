package mcpsrv

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"slices"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonchan7720/manifold/pkg/config"
	domainedge "github.com/nonchan7720/manifold/pkg/domain/edge"
)

const (
	// deviceEventMethod は、デバイスで起きたことを伝える通知のメソッド名。
	deviceEventMethod = "notifications/device/event"

	// パックが requires で申告できる、呼び出しの前提。
	deviceRequiresForeground = "foreground"
	deviceRequiresScreenOn   = "screenOn"

	deviceMaxPacks = 64
	// deviceMaxLabelLen は、デバイスが申告した短い文字列をログに残すときの上限（バイト）。
	deviceMaxLabelLen = 128
)

// エージェントがそのままユーザーに案内できる文面（docs/device-tools_ja.md「エラー」）。
var (
	errDeviceNotConnected = errors.New(
		"デバイスが接続されていません。アプリを開いてペアリングしてください",
	)
	errDeviceNotForeground = errors.New("アプリが前景にありません。画面を開いてください")
	errDeviceScreenOff     = errors.New("端末の画面が消えています。画面を点けてください")
)

// devicePack は device.up で申告されたパック。Enabled と Reason は診断用で、公開するかどうかは
// packs の許可リストと tools/list の実物で決める。
type devicePack struct {
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
	Reason  string `json:"reason"`
	// Requires は、このパックのツールを呼ぶのに要る状態（foreground / screenOn）。知らない値は
	// 無視する。
	Requires []string `json:"requires"`
}

// deviceState は、呼び出しの前に確かめる状態。nil は未申告。
type deviceState struct {
	Foreground *bool `json:"foreground"`
	ScreenOn   *bool `json:"screenOn"`
}

// EdgeDevice は、edge 接続の上で動く 1 つのデバイスセッション（device.up 1 回分）。
type EdgeDevice struct {
	id         string
	appSession string
	connID     string
	requires   map[string][]string
	disconnect func()

	mu    sync.Mutex
	state deviceState
}

// NewEdgeDevice は device.up フレームからデバイスセッションを作る。disconnect は、別の接続の
// デバイスに置き換えられたときに、この接続を切るために呼ぶ。
func NewEdgeDevice(
	ctx context.Context,
	frame EdgeEnvelope,
	connID string,
	disconnect func(),
) (*EdgeDevice, error) {
	d := &EdgeDevice{
		id:         frame.DeviceID,
		appSession: frame.AppSession,
		connID:     connID,
		requires:   map[string][]string{},
		disconnect: disconnect,
	}
	var packs []devicePack
	if len(frame.Packs) > 0 {
		// デコードのエラー文は申告の値を含みうるので、返さない。
		if err := json.Unmarshal(frame.Packs, &packs); err != nil {
			return nil, errors.New("invalid packs")
		}
	}
	if len(packs) > deviceMaxPacks {
		return nil, errors.New("too many packs")
	}
	summary := make([]string, 0, len(packs))
	for _, pack := range packs {
		if len(pack.Requires) > 0 {
			d.requires[pack.Name] = pack.Requires
		}
		label := truncateDeviceLabel(pack.Name)
		if !pack.Enabled {
			label += "(disabled:" + truncateDeviceLabel(pack.Reason) + ")"
		}
		summary = append(summary, label)
	}
	if err := d.UpdateState(frame.State); err != nil {
		return nil, err
	}
	var info struct {
		Platform   string `json:"platform"`
		Model      string `json:"model"`
		OSVersion  string `json:"osVersion"`
		AppVersion string `json:"appVersion"`
	}
	// 表示用の情報なので、読めなくても接続は受け付ける。
	_ = json.Unmarshal(frame.Device, &info)
	slog.InfoContext(ctx, "edge: device is up",
		slog.String("deviceId", d.id),
		slog.String("platform", truncateDeviceLabel(info.Platform)),
		slog.String("model", truncateDeviceLabel(info.Model)),
		slog.String("osVersion", truncateDeviceLabel(info.OSVersion)),
		slog.String("appVersion", truncateDeviceLabel(info.AppVersion)),
		slog.Any("packs", summary))
	return d, nil
}

func truncateDeviceLabel(s string) string {
	if len(s) > deviceMaxLabelLen {
		s = s[:deviceMaxLabelLen]
	}
	return strings.ToValidUTF8(s, "")
}

// UpdateState は、申告された状態を反映する。raw に無い項目は前の値のまま残す。
func (d *EdgeDevice) UpdateState(raw json.RawMessage) error {
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil
	}
	var next deviceState
	if err := json.Unmarshal(raw, &next); err != nil {
		return errors.New("invalid state")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if next.Foreground != nil {
		d.state.Foreground = next.Foreground
	}
	if next.ScreenOn != nil {
		d.state.ScreenOn = next.ScreenOn
	}
	return nil
}

// checkCallable は、tool のパックが要る状態をデバイスが満たしていなければ、利用者への案内を
// 返す。状態が申告されていなければ止めない（最終的な判断はアプリがする）。
func (d *EdgeDevice) checkCallable(tool string) error {
	requires := d.requires[config.DevicePack(tool)]
	if len(requires) == 0 {
		return nil
	}
	d.mu.Lock()
	state := d.state
	d.mu.Unlock()
	missing := func(name string, value *bool) bool {
		return value != nil && !*value && slices.Contains(requires, name)
	}
	switch {
	case missing(deviceRequiresScreenOn, state.ScreenOn):
		return errDeviceScreenOff
	case missing(deviceRequiresForeground, state.Foreground):
		return errDeviceNotForeground
	}
	return nil
}

// deviceHandle は、デバイスのバインドが Registry に持つハンドル。
type deviceHandle struct {
	session *mcp.ClientSession
	device  *EdgeDevice
}

// DeviceServers は、ready フレームで伝える provider: device のサーバーを名前順に返す。
func (g *ReverseGateway) DeviceServers() []EdgeDeviceServer {
	out := make([]EdgeDeviceServer, 0, len(g.deviceServers))
	for _, srv := range g.deviceServers {
		out = append(out, EdgeDeviceServer{Name: srv.Name, Packs: srv.Packs})
	}
	return out
}

// HandleDeviceUp は、デバイス上のアプリの MCP サーバーへ接続し、identityKeys のすべてに
// バインドする。1 つのデバイスが provider: device のサーバーすべてを担当し、サーバーごとに
// packs で許可したツールだけを公開する。
//
// identityKey ごとに 1 台だけを持つ。ほかの接続のデバイスを置き換えたら、その接続を切る。
func (g *ReverseGateway) HandleDeviceUp(
	ctx context.Context,
	identityKeys []domainedge.IdentityKey,
	device *EdgeDevice,
	sender EdgeFrameSender,
	incoming <-chan json.RawMessage,
) error {
	if len(g.deviceServers) == 0 {
		return errors.New("no server with provider: device is configured")
	}
	return g.connectApp(ctx, identityKeys, reverseApp{
		origin:  domainedge.DeviceOrigin,
		connID:  device.connID,
		servers: g.deviceServers,
		transport: &EdgeTransport{
			AppSession: device.appSession,
			Sender:     sender,
			Incoming:   incoming,
			Intercept: func(req *jsonrpc.Request) bool {
				if req.Method != deviceEventMethod {
					return false
				}
				g.recordDeviceEvent(ctx, identityKeys, device.id, req.Params)
				return true
			},
		},
		newHandle: func(session *mcp.ClientSession) any {
			return &deviceHandle{session: session, device: device}
		},
	})
}

// HandleDeviceDown は device.down を処理する。まだこのデバイスセッションにバインドされている
// identityKey のバインドを外し、公開していたツールの一覧も消す。
//
// タブの app.down（HandleAppDown）と違って一覧を残さない。device.down は、利用者がアプリの
// キルスイッチを押したときにも届くので、エージェントから見える一覧も空にする。接続が切れた
// だけのとき（DropConnection）は、再接続で戻るので残す。
func (g *ReverseGateway) HandleDeviceDown(
	ctx context.Context,
	identityKeys []domainedge.IdentityKey,
	device *EdgeDevice,
) {
	handles := make([]any, 0, len(identityKeys))
	g.mu.Lock()
	for _, identityKey := range identityKeys {
		handle, ok := g.registry.Unbind(
			ctx, identityKey, domainedge.DeviceOrigin, device.appSession, device.connID,
		)
		if !ok {
			continue
		}
		handles = append(handles, handle)
		for _, srv := range g.deviceServers {
			delete(g.userServers, userServerKey(identityKey, serverScope(srv)))
		}
	}
	g.mu.Unlock()
	closeUniqueHandles(handles, closeSessionHandle)
}

// deviceGuardMiddleware は、provider: device のサーバーの tools/call を、デバイスの状態で
// 先に判定する。接続が無いか、パックの前提を満たさなければ、利用者への案内をツールエラーで
// 返す。
//
// ツールの登録の有無より先に見る。device.down のあとや再起動の直後はツールが登録されて
// いないので、以前の一覧を覚えているエージェントには「unknown tool」ではなく案内を返す。
func (g *ReverseGateway) deviceGuardMiddleware(identityKey domainedge.IdentityKey) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method != authzMethodToolsCall {
				return next(ctx, method, req)
			}
			params, ok := req.GetParams().(*mcp.CallToolParamsRaw)
			if !ok || params.Name == createPairingCodeToolName {
				return next(ctx, method, req)
			}
			err := errDeviceNotConnected
			handle, _ := g.registry.Resolve(ctx, identityKey, domainedge.DeviceOrigin)
			if h, ok := handle.(*deviceHandle); ok {
				err = h.device.checkCallable(params.Name)
			}
			if err != nil {
				result := &mcp.CallToolResult{}
				result.SetError(err)
				return result, nil
			}
			return next(ctx, method, req)
		}
	}
}

// recordDeviceEvent は、デバイスのイベントを監査ログに残す。エージェントへは中継しない。
//
// SDK の読み取りゴルーチンで動き、内容は信頼できない入力なので、panic でプロセスを落とさない。
func (g *ReverseGateway) recordDeviceEvent(
	ctx context.Context,
	identityKeys []domainedge.IdentityKey,
	deviceID string,
	params json.RawMessage,
) {
	defer func() {
		if r := recover(); r != nil {
			slog.ErrorContext(ctx, "recording a device event panicked",
				slog.String("deviceId", deviceID), slog.Any("panic", r),
				slog.String("stack", string(debug.Stack())))
		}
	}()
	var event deviceEvent
	if err := json.Unmarshal(params, &event); err != nil || event.Type == "" {
		slog.WarnContext(ctx, "ignoring an invalid device event",
			slog.String("deviceId", deviceID))
		return
	}
	event.Type = truncateDeviceLabel(event.Type)
	event.At = truncateDeviceLabel(event.At)
	for _, identityKey := range identityKeys {
		g.audit.recordDeviceEvent(ctx, identityKey, deviceID, event)
	}
}

// deviceEvent は notifications/device/event の params。
type deviceEvent struct {
	Type string          `json:"type"`
	At   string          `json:"at"`
	Data json.RawMessage `json:"data"`
}

// appLabel は、origin をログとエラー文に出すときの表記を返す。
func appLabel(origin string) string {
	if origin == domainedge.DeviceOrigin {
		return "device"
	}
	return fmt.Sprintf("app %s", origin)
}
