package mcpsrv

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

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

	// deviceMaxEventsPerMinute は、1 台のデバイスから 1 分間に受け付けるイベントの上限。
	// deviceMaxEventData は、監査ログに残す data の上限（バイト）。無制限だと、1 台のデバイスが
	// 監査ログの出力先を埋め、ほかの利用者の記録まで書けなくなる。
	deviceMaxEventsPerMinute = 60
	deviceMaxEventData       = 16 << 10
)

// deviceSeq は、device.up を受け取った順に番号を振る。
var deviceSeq atomic.Uint64

// errDeviceSuperseded は、接続の準備をしている間に、後から device.up を送ったデバイスが先に
// バインドされていたことを表す。
var errDeviceSuperseded = errors.New("replaced by another device")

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
	// seq は device.up を受け取った順の番号。大きいほうが新しい。
	seq        uint64
	requires   map[string][]string
	disconnect func()
	// gone は、もう戻らない（device.down か失効）ことを表す。準備中の device.up が後から
	// 一覧を公開しても、後始末（ReleaseDevice）で消せるようにする。
	gone atomic.Bool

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
		seq:        deviceSeq.Add(1),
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
	err := g.connectApp(ctx, identityKeys, reverseApp{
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
	if errors.Is(err, errDeviceSuperseded) && device.disconnect != nil {
		device.disconnect()
	}
	return err
}

// displacedDevicesLocked は、handle が bindings を引き継ぐときに置き換えられる、ほかのデバイスの
// ハンドルを返す。後から device.up を送ったデバイスがすでに 1 つでも持っていれば、
// errDeviceSuperseded を返す。g.mu を持って呼ぶこと。
//
// Registry.Bind は、古いハンドルがほかの identityKey に残っていると置き換えを知らせない。タブは
// それでよいが、デバイスは 1 人 1 台なので、1 つでも奪われたら接続ごと切る。残すと、アプリは
// 一部の呼び出しが届かなくなったことに気づけない。
func (g *ReverseGateway) displacedDevicesLocked(
	ctx context.Context,
	bindings []domainedge.Binding,
	handle *deviceHandle,
) (displaced []any, err error) {
	for _, binding := range bindings {
		current, _ := g.registry.Resolve(ctx, binding.IdentityKey, binding.Origin)
		h, ok := current.(*deviceHandle)
		if !ok || h == handle {
			continue
		}
		if h.device.seq > handle.device.seq {
			return nil, errDeviceSuperseded
		}
		if !slices.Contains(displaced, current) {
			displaced = append(displaced, current)
		}
	}
	return displaced, nil
}

// HandleDeviceDown は device.down を処理する。device のバインドを外し、identityKeys に公開していた
// ツールの一覧も消す。device は、対応する device.up が無いか、失敗していれば nil。
//
// タブの app.down（HandleAppDown）と違って一覧を残さない。device.down は、利用者がアプリの
// キルスイッチを押したときにも届くので、エージェントから見える一覧も空にする。前の接続が残した
// 一覧も対象にする（つなぎ直しの途中でもキルスイッチは押せる）。接続が切れただけのとき
// （DropConnection）は、再接続で戻るので残す。
func (g *ReverseGateway) HandleDeviceDown(
	ctx context.Context,
	identityKeys []domainedge.IdentityKey,
	device *EdgeDevice,
) {
	if device == nil {
		g.clearDeviceCatalogs(ctx, identityKeys)
		return
	}
	device.gone.Store(true)
	g.ReleaseDevice(ctx, identityKeys, device)
}

// ReleaseDevice は、まだ device にバインドされている identityKey のバインドを外す。一覧は、
// device がもう戻らないとき（gone）だけ消す。device.up が途中で終わったときの後始末にも使う。
func (g *ReverseGateway) ReleaseDevice(
	ctx context.Context,
	identityKeys []domainedge.IdentityKey,
	device *EdgeDevice,
) {
	handles := make([]any, 0, len(identityKeys))
	for _, identityKey := range identityKeys {
		if handle, ok := g.registry.Unbind(
			ctx, identityKey, domainedge.DeviceOrigin, device.appSession, device.connID,
		); ok {
			handles = append(handles, handle)
		}
	}
	if device.gone.Load() {
		g.clearDeviceCatalogs(ctx, identityKeys)
	}
	closeUniqueHandles(handles, closeSessionHandle)
}

// clearDeviceCatalogs は、identityKeys のうちデバイスがつながっていないものの一覧を消す。
func (g *ReverseGateway) clearDeviceCatalogs(
	ctx context.Context,
	identityKeys []domainedge.IdentityKey,
) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, identityKey := range identityKeys {
		g.clearDeviceCatalogLocked(ctx, identityKey)
	}
}

func (g *ReverseGateway) clearDeviceCatalogLocked(
	ctx context.Context,
	identityKey domainedge.IdentityKey,
) {
	if _, live := g.registry.Resolve(ctx, identityKey, domainedge.DeviceOrigin); live {
		return
	}
	for _, srv := range g.deviceServers {
		delete(g.userServers, userServerKey(identityKey, serverScope(srv)))
	}
	delete(g.catalogDevices, identityKey)
}

// ForgetDevice は、失効したデバイスが公開したツールの一覧を消す。まだつながっているデバイスの
// ものは残す（接続を閉じる側が、閉じたあとに失効を確かめて呼び直す）。ほかのデバイスが公開した
// 一覧には触らない。device は、分かっていれば渡す。
func (g *ReverseGateway) ForgetDevice(ctx context.Context, deviceID string, device *EdgeDevice) {
	if device != nil {
		device.gone.Store(true)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	for identityKey, owner := range g.catalogDevices {
		if owner == deviceID {
			g.clearDeviceCatalogLocked(ctx, identityKey)
		}
	}
}

// HasDeviceCatalog は、deviceID のデバイスが公開したツールの一覧が残っているかを返す。
func (g *ReverseGateway) HasDeviceCatalog(deviceID string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, owner := range g.catalogDevices {
		if owner == deviceID {
			return true
		}
	}
	return false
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
	// 不正なイベントの警告もログを埋めうるので、内容を読む前に数える。
	if !g.deviceEvents.allow(ctx, deviceID, time.Now()) {
		return
	}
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

// deviceEventLimiter は、デバイスごとに 1 分あたりのイベント数を数える。数は接続ではなく
// deviceId に付けるので、つなぎ直しても戻らない。
type deviceEventLimiter struct {
	mu      sync.Mutex
	windows map[string]*deviceEventWindow
}

type deviceEventWindow struct {
	start time.Time
	count int
}

func (l *deviceEventLimiter) allow(ctx context.Context, deviceID string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	w, ok := l.windows[deviceID]
	if !ok || now.Sub(w.start) >= time.Minute {
		// 古いものをここで捨てるので、直近 1 分に送ってきたデバイスの分しか残らない。
		maps.DeleteFunc(l.windows, func(_ string, w *deviceEventWindow) bool {
			return now.Sub(w.start) >= time.Minute
		})
		w = &deviceEventWindow{start: now}
		if l.windows == nil {
			l.windows = map[string]*deviceEventWindow{}
		}
		l.windows[deviceID] = w
	}
	w.count++
	if w.count == deviceMaxEventsPerMinute+1 {
		slog.WarnContext(ctx, "dropping device events: too many in a minute",
			slog.String("deviceId", deviceID), slog.Int("limit", deviceMaxEventsPerMinute))
	}
	return w.count <= deviceMaxEventsPerMinute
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
