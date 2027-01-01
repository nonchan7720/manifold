package mcpsrv

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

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

	// deviceProtocolVersion は、アプリの MCP サーバーとの接続に使う MCP のバージョン。
	// SDK の既定（2026-07-28）は、最初に server/discover を送って応答を待つ。知らない要求に
	// 応答しないアプリではそこで止まり、一覧の変更も subscriptions/listen でしか受け取れない。
	// 接続はデバイスごとに張り続けるので、initialize から始める版で足りる。
	deviceProtocolVersion = "2025-11-25"

	deviceMaxPacks = 64
	// deviceMaxPacksBytes は、device.up の packs の上限（バイト）。
	deviceMaxPacksBytes = 64 << 10
	// deviceMaxLabelLen は、デバイスが申告した短い文字列をログに残すときの上限（バイト）。
	deviceMaxLabelLen = 128

	// deviceMaxEventsPerMinute は、1 台のデバイスから 1 分間に受け付けるイベントの上限。
	// deviceMaxEventData は、監査ログに残す data の上限（バイト）。無制限だと、1 台のデバイスが
	// 監査ログの出力先を埋め、ほかの利用者の記録まで書けなくなる。
	deviceMaxEventsPerMinute = 60
	deviceMaxEventData       = 16 << 10
	// deviceMaxQueuedEvents は、監査ログへの書き込みを待つイベントの上限（全デバイスの合計）。
	deviceMaxQueuedEvents = 256
	// deviceEventFlushTimeout は、終了時に書き込みを待つ上限。
	deviceEventFlushTimeout = 5 * time.Second
	// deviceMaxQueuedLogs は、書き込みを待つデバイスごとの警告の種類の上限。
	deviceMaxQueuedLogs = 256
	// deviceLogFlushTimeout は、終了時にアプリケーションログの書き込みを待つ上限。
	deviceLogFlushTimeout = time.Second
)

// deviceSeq は、device.up を受け取った順に番号を振る。
var deviceSeq atomic.Uint64

// errDeviceSuperseded は、接続の準備をしている間に、後から device.up を送ったデバイスが先に
// バインドされていたことを表す。
var errDeviceSuperseded = errors.New("replaced by another device")

// errDeviceStopped は、接続の準備をしている間に、device.down、失効、切断で止められたことを表す。
var errDeviceStopped = errors.New("stopped while connecting")

// エージェントがそのままユーザーに案内できる文面（docs/device-tools_ja.md「エラー」）。
var (
	errDeviceNotConnected = errors.New(
		"デバイスが接続されていません。アプリを開いてペアリングしてください",
	)
	errDeviceNotForeground = errors.New("アプリが前景にありません。画面を開いてください")
	errDeviceScreenOff     = errors.New("端末の画面が消えています。画面を点けてください")
	errDeviceSwitched      = errors.New("デバイスが切り替わりました。ツールの一覧を取得し直してください")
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

// deviceRequirement は、パックのツールを呼ぶのに要る状態。申告（Requires）のうち使うものだけを、
// 接続の間持ち続ける。
type deviceRequirement struct{ foreground, screenOn bool }

// deviceState は、呼び出しの前に確かめる状態。nil は未申告。
type deviceState struct {
	Foreground *bool `json:"foreground"`
	ScreenOn   *bool `json:"screenOn"`
}

// catalogDevice は、一覧を公開したデバイスの deviceId と順番（EdgeDevice の connSeq と seq）。
type catalogDevice struct {
	id      string
	connSeq uint64
	seq     uint64
}

// newerThan は、c が other よりあとのデバイスセッションかを返す。違うデバイスは device.up を受け取った順、
// 同じデバイスは接続を張った順で決まる。切れかけた前の接続に残っていた device.up は、使っている接続の
// ものよりあとに届くことがある。
func (c catalogDevice) newerThan(other catalogDevice) bool {
	if c.id == other.id && c.connSeq != other.connSeq {
		return c.connSeq > other.connSeq
	}
	return c.seq > other.seq
}

// EdgeDevice は、edge 接続の上で動く 1 つのデバイスセッション（device.up 1 回分）。
type EdgeDevice struct {
	id         string
	appSession string
	connID     string
	// connSeq は接続を張った順の番号。同じデバイスの接続どうしで比べる。
	connSeq uint64
	// seq は device.up を受け取った順の番号。大きいほうが新しい。
	seq        uint64
	requires   map[string]deviceRequirement
	disconnect func(*EdgeDevice)
	// gone は、もう戻らない（device.down か失効）ことを表す。準備中の device.up が後から
	// 一覧を公開しても、後始末（ReleaseDevice）で消せるようにする。同じ appSession の device.up を
	// 送り直したときは、前のものと共有する（Replaces）。
	gone *atomic.Bool
	// disconnected は、接続が閉じたことを表す。gone と違い、前に公開した一覧は再接続で戻るので残す。
	// 送り直したときの扱いは gone と同じ。
	disconnected *atomic.Bool
	// info は、つながったときにログに残す、申告された情報。
	info []any

	// platform と model は、デバイスが申告した表示用の情報（切り詰め済み）。
	platform, model string

	mu    sync.Mutex
	state deviceState
}

// NewEdgeDevice は device.up フレームからデバイスセッションを作る。connSeq は、同じデバイスの接続のうち
// あとから張ったものほど大きい番号。disconnect は、別の接続のデバイスに置き換えられたときに、この接続を
// 切るために、置き換えられたデバイスを渡して呼ぶ。遅れて呼ぶことがあるので、そのデバイスがまだ接続で
// 動いているかは受け取った側で確かめること。
func NewEdgeDevice(
	frame EdgeEnvelope,
	connID string,
	connSeq uint64,
	disconnect func(*EdgeDevice),
) (*EdgeDevice, error) {
	d := &EdgeDevice{
		id:           frame.DeviceID,
		appSession:   frame.AppSession,
		connID:       connID,
		connSeq:      connSeq,
		seq:          deviceSeq.Add(1),
		requires:     map[string]deviceRequirement{},
		disconnect:   disconnect,
		gone:         &atomic.Bool{},
		disconnected: &atomic.Bool{},
	}
	if len(frame.Packs) > deviceMaxPacksBytes {
		return nil, errors.New("packs is too large")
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
		d.requires[pack.Name] = deviceRequirement{
			foreground: slices.Contains(pack.Requires, deviceRequiresForeground),
			screenOn:   slices.Contains(pack.Requires, deviceRequiresScreenOn),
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
	d.platform, d.model = truncateDeviceLabel(info.Platform), truncateDeviceLabel(info.Model)
	d.info = []any{
		slog.String("deviceId", d.id),
		slog.String("platform", d.platform),
		slog.String("model", d.model),
		slog.String("osVersion", truncateDeviceLabel(info.OSVersion)),
		slog.String("appVersion", truncateDeviceLabel(info.AppVersion)),
		slog.Any("packs", summary),
	}
	return d, nil
}

// Platform は、デバイスが申告した OS の名前を返す。信用できないので、表示にだけ使うこと。
func (d *EdgeDevice) Platform() string { return d.platform }

// Model は、デバイスが申告した機種を返す。信用できないので、表示にだけ使うこと。
func (d *EdgeDevice) Model() string { return d.model }

// Replaces は、d が同じ接続の previous を置き換えることを伝える。previous の device.up がまだ処理中
// でも、以後に d を止めるか接続が閉じれば、previous も止まる。d を HandleDeviceUp に渡す前に呼ぶこと。
func (d *EdgeDevice) Replaces(previous *EdgeDevice) {
	d.gone, d.disconnected = previous.gone, previous.disconnected
}

// Disconnected は、d の接続が閉じたことを伝える。以後、処理中の device.up は一覧を公開せず、使われている
// ほかのデバイスも置き換えない。公開したあとに切れたものは防げないので、一覧は呼び出し元の後始末で消す。
func (d *EdgeDevice) Disconnected() { d.disconnected.Store(true) }

func truncateDeviceLabel(s string) string {
	if len(s) > deviceMaxLabelLen {
		// 切り詰めたものを持ち続けても、元の長い文字列がメモリに残らないようにする。
		s = strings.Clone(s[:deviceMaxLabelLen])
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
	d.mu.Lock()
	state := d.state
	d.mu.Unlock()
	off := func(value *bool) bool { return value != nil && !*value }
	switch {
	case requires.screenOn && off(state.ScreenOn):
		return errDeviceScreenOff
	case requires.foreground && off(state.Foreground):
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
		},
		sessionOptions: &mcp.ClientSessionOptions{ProtocolVersion: deviceProtocolVersion},
		newHandle: func(session *mcp.ClientSession) any {
			return &deviceHandle{session: session, device: device}
		},
	})
	if errors.Is(err, errDeviceSuperseded) && device.disconnect != nil {
		device.disconnect(device)
	}
	if err == nil {
		slog.InfoContext(ctx, "edge: device is up", device.info...)
	}
	return err
}

// order は、d の順番を返す。
func (d *EdgeDevice) order() catalogDevice {
	return catalogDevice{id: d.id, connSeq: d.connSeq, seq: d.seq}
}

// displacedDevicesLocked は、handle が bindings を引き継ぐときに置き換えられる、ほかのデバイスの
// ハンドルを返す。handle より新しい（newerThan）デバイスがすでに 1 つでも持っているか、別のデバイスが
// 切れたあとに残した一覧のほうが新しければ errDeviceSuperseded を、handle のデバイスが止められているか
// 接続が閉じていれば errDeviceStopped を返す。g.mu を持って呼ぶこと。
//
// Registry.Bind は、古いハンドルがほかの identityKey に残っていると置き換えを知らせない。タブは
// それでよいが、デバイスは 1 人 1 台なので、1 つでも奪われたら接続ごと切る。残すと、アプリは
// 一部の呼び出しが届かなくなったことに気づけない。
func (g *ReverseGateway) displacedDevicesLocked(
	ctx context.Context,
	bindings []domainedge.Binding,
	handle *deviceHandle,
) (displaced []any, err error) {
	if handle.device.gone.Load() || handle.device.disconnected.Load() {
		return nil, errDeviceStopped
	}
	for _, binding := range bindings {
		// 同じデバイスの新しい接続が残した一覧は妨げない。その接続が切れていれば、残っている前の接続で
		// 使い続けられる。
		owner := g.catalogDevices[binding.IdentityKey]
		if owner.id != handle.device.id && owner.newerThan(handle.device.order()) {
			return nil, errDeviceSuperseded
		}
		current, _ := g.registry.Resolve(ctx, binding.IdentityKey, binding.Origin)
		h, ok := current.(*deviceHandle)
		if !ok || h == handle {
			continue
		}
		if !h.device.disconnected.Load() && h.device.order().newerThan(handle.device.order()) {
			return nil, errDeviceSuperseded
		}
		if !slices.Contains(displaced, current) {
			displaced = append(displaced, current)
		}
	}
	return displaced, nil
}

// HandleDeviceDown は device.down を処理する。device のバインドを外し、deviceID のデバイスが公開して
// いたツールの一覧も消す。device は、対応する device.up が無いか、失敗していれば nil。
//
// タブの app.down（HandleAppDown）と違って一覧を残さない。device.down は、利用者がアプリの
// キルスイッチを押したときにも届くので、エージェントから見える一覧も空にする。同じデバイスの前の
// 接続が残した一覧も対象にする（つなぎ直しの途中でもキルスイッチは押せる）。ほかのデバイスが
// 公開した一覧と、接続が切れただけのとき（DropConnection）の一覧は、再接続で戻るので残す。
func (g *ReverseGateway) HandleDeviceDown(
	ctx context.Context,
	identityKeys []domainedge.IdentityKey,
	deviceID string,
	device *EdgeDevice,
) {
	if device == nil {
		g.ForgetDevice(ctx, deviceID, nil)
		return
	}
	device.gone.Store(true)
	g.ReleaseDevice(ctx, identityKeys, device)
	g.ForgetDevice(ctx, deviceID, device)
}

// ReleaseDevice は、まだ device にバインドされている identityKey のバインドを外す。一覧は、
// device がもう戻らないとき（gone）だけ消す。device.up が途中で終わったときの後始末にも使う。そのときは
// 止めてから時間が経っていることがあるので、あとから公開された一覧は残す。
func (g *ReverseGateway) ReleaseDevice(
	ctx context.Context,
	identityKeys []domainedge.IdentityKey,
	device *EdgeDevice,
) {
	var handles []any
	for _, identityKey := range identityKeys {
		if handle, ok := g.registry.Unbind(
			ctx, identityKey, domainedge.DeviceOrigin, device.appSession, device.connID,
		); ok && !slices.Contains(handles, handle) {
			handles = append(handles, handle)
		}
	}
	if device.gone.Load() {
		g.ForgetStoppedDevice(ctx, device)
	}
	g.closeStoppedDevices(ctx, handles)
}

// closeStoppedDevices は、バインドを外したデバイスのセッションを閉じる。接続は閉じない。
//
// セッションの Close は書き込みの終わりを待つことがある。切れかけた接続では長く掛かるので、呼び出し元
// （接続の読み取りループ）を待たせない。
func (g *ReverseGateway) closeStoppedDevices(ctx context.Context, handles []any) {
	for _, handle := range handles {
		if h, ok := handle.(*deviceHandle); ok {
			go closeDisplacedSession(
				context.WithoutCancel(ctx), domainedge.DeviceOrigin, h.device.connID, handle,
			)
		}
	}
}

// ForgetDevice は、もう戻らないデバイス（device.down か失効）が公開したツールの一覧を消す。まだ
// つながっていて、止められてもいない接続のものは残す（失効なら、その接続が閉じたあとに呼び直す）。
// ほかのデバイスが公開した一覧には触らない。device は、分かっていれば渡す。
func (g *ReverseGateway) ForgetDevice(ctx context.Context, deviceID string, device *EdgeDevice) {
	if device != nil {
		device.gone.Store(true)
	}
	g.forgetCatalogs(ctx, catalogDevice{
		id: deviceID, connSeq: math.MaxUint64, seq: math.MaxUint64,
	})
}

// ForgetStoppedDevice は、device.down で止めた device の後始末で一覧を消す。止めたあとに同じデバイスが
// 公開し直したものは残す。切断だけなら残すものなので、遅れた後始末で消さない。
func (g *ReverseGateway) ForgetStoppedDevice(ctx context.Context, device *EdgeDevice) {
	device.gone.Store(true)
	g.forgetCatalogs(ctx, device.order())
}

// forgetCatalogs は、last のデバイスが last の順番までに公開した一覧を消す。つながっているものは残す。
//
// 止められた（gone）デバイスのバインドは、つながっているとはみなさず、一緒に外す。公開してよいと判定した
// 直後に止められると、止める側がバインドを外したあとで、バインドと一覧が増えるため。公開は g.mu を持って
// 行うので、gone を記録してから呼べば、戻ったときにはどちらも残っていない。
func (g *ReverseGateway) forgetCatalogs(ctx context.Context, last catalogDevice) {
	var stopped []any
	defer func() { g.closeStoppedDevices(ctx, stopped) }()
	g.mu.Lock()
	defer g.mu.Unlock()
	for identityKey, owner := range g.catalogDevices {
		if owner.id != last.id || owner.newerThan(last) {
			continue
		}
		if handle, live := g.registry.Resolve(ctx, identityKey, domainedge.DeviceOrigin); live {
			h, ok := handle.(*deviceHandle)
			if !ok || !h.device.gone.Load() {
				continue
			}
			g.registry.Unbind(
				ctx, identityKey, domainedge.DeviceOrigin, h.device.appSession, h.device.connID,
			)
			if !slices.Contains(stopped, handle) {
				stopped = append(stopped, handle)
			}
		}
		for _, srv := range g.deviceServers {
			delete(g.userServers, userServerKey(identityKey, serverScope(srv)))
		}
		delete(g.catalogDevices, identityKey)
	}
}

// HasDeviceCatalog は、deviceID のデバイスが公開したツールの一覧が残っているかを返す。
func (g *ReverseGateway) HasDeviceCatalog(deviceID string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, owner := range g.catalogDevices {
		if owner.id == deviceID {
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
// packs で許可していないツールは、つないでも画面を開いても呼べないので、案内せずに next へ渡す。
func (g *ReverseGateway) deviceGuardMiddleware(
	srv *config.Server,
	identityKey domainedge.IdentityKey,
) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method != authzMethodToolsCall {
				return next(ctx, method, req)
			}
			params, ok := req.GetParams().(*mcp.CallToolParamsRaw)
			if !ok || params.Name == createPairingCodeToolName ||
				!srv.AllowsDeviceTool(params.Name) {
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

// ParseDeviceEvent は、payload がデバイスのイベントの通知なら、その params を返す。
func ParseDeviceEvent(payload json.RawMessage) (params json.RawMessage, ok bool) {
	// ほとんどのフレームはツールの結果で、大きいこともある。関係の無いものは読み解かない。
	// JSON の書き手によっては "/" を "\/" にするので、メソッド名の全体では探さない。\u の
	// エスケープがあれば、文字列の比較では決められないので読み解く。
	if !bytes.Contains(payload, []byte(`\u`)) &&
		(!bytes.Contains(payload, []byte("device")) || !bytes.Contains(payload, []byte("event"))) {
		return nil, false
	}
	var msg struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal(payload, &msg); err != nil {
		return nil, false
	}
	return msg.Params, msg.Method == deviceEventMethod && len(msg.ID) == 0
}

// RecordDeviceEvent は、デバイスのイベントを監査ログに残す。エージェントへは中継しない。
//
// 接続の読み取りループから呼ばれるので、書き込みは待たない。待つと、出力先が詰まったときに、同じ接続で
// 返ってきたツールの結果まで受け取れなくなる。捨てたことの警告も、監査ログと同じ標準出力に出ることが
// あるので、ここでは書かない。
func (g *ReverseGateway) RecordDeviceEvent(
	ctx context.Context,
	identityKeys []domainedge.IdentityKey,
	device *EdgeDevice,
	params json.RawMessage,
) {
	if g.audit == nil {
		return
	}
	ctx = context.WithoutCancel(ctx)
	// 不正なイベントの警告もログを埋めうるので、内容を読む前に数える。
	if count := g.deviceEvents.add(device.id, time.Now()); count > deviceMaxEventsPerMinute {
		if count == deviceMaxEventsPerMinute+1 { // 超えている間に何度も書かない
			g.warnDeviceEvent(ctx, "dropping device events: too many in a minute", device.id)
		}
		return
	}
	// 長すぎる type と at は切り詰めない。切れ目にかかった秘匿値が、伏せるパターンに一致しなくなる。
	var event deviceEvent
	if err := json.Unmarshal(params, &event); err != nil || event.Type == "" ||
		len(event.Type) > deviceMaxLabelLen || len(event.At) > deviceMaxLabelLen {
		g.warnDeviceEvent(ctx, "ignoring an invalid device event", device.id)
		return
	}
	if size := len(event.Data); size > deviceMaxEventData {
		// 途中で切ると JSON として読めず、キー名で伏せられなくなるので、丸ごと省く。
		event.Data, event.omittedBytes = nil, size
	}
	if !g.deviceEventQueue.push(func() {
		var err error
		for _, identityKey := range identityKeys {
			err = errors.Join(err, g.audit.recordDeviceEvent(ctx, identityKey, device.id, event))
		}
		if err != nil {
			const message = "failed to write device events to the audit log"
			g.deviceEventQueue.logs.add(deviceLogKey{message: message}, 1, func(count int) {
				slog.ErrorContext(ctx, message, slog.Any("error", err), slog.Int("count", count))
			})
		}
	}) {
		g.warnDeviceEvent(
			ctx, "dropping a device event: the audit queue is full or closed", device.id,
		)
	}
}

// warnDeviceEvent は、イベントを捨てたことの警告を、書き終えるのを待たずに出す。
func (g *ReverseGateway) warnDeviceEvent(ctx context.Context, message, deviceID string) {
	g.deviceEventQueue.logs.add(deviceLogKey{message, deviceID}, 1, func(count int) {
		slog.WarnContext(ctx, message,
			slog.String("deviceId", deviceID), slog.Int("count", count))
	})
}

// deviceEventQueue は、監査ログへの書き込みを 1 つずつ、届いた順に行う。溜まっている間だけ
// ゴルーチンを動かすので、止める操作は要らない。
type deviceEventQueue struct {
	mu      sync.Mutex
	pending []func()
	running bool
	// idle は、running の間だけ持ち、溜まったものを書き終えると閉じる。
	idle   chan struct{}
	closed bool
	// writing は、いま書いている（pending から外した）ものがあることを表す。
	writing bool
	// logs は、イベントの処理で出すアプリケーションログ。出力先が監査ログと別なら、片方が詰まっても
	// もう片方を止めないよう、別に書く。
	logs deviceLogQueue
}

// deviceLogQueue は、アプリケーションログへの書き込みを、呼び出し元を待たせずに行う。書けない間に溜まった
// 同じ key のものは、件数だけを足して 1 つにまとめる。
type deviceLogQueue struct {
	mu      sync.Mutex
	pending map[deviceLogKey]*deviceLog
	// idle は、書き込むゴルーチンが動いている間だけ持ち、溜まったものを書き終えると閉じる。
	idle chan struct{}
}

// deviceLogKey の deviceID は、デバイスごとの警告でなければ空。
type deviceLogKey struct{ message, deviceID string }

type deviceLog struct {
	write func(count int)
	count int
}

// add は write を順番待ちに加える。デバイスごとの警告は、種類が多すぎれば捨てる。
func (q *deviceLogQueue) add(key deviceLogKey, count int, write func(count int)) {
	q.mu.Lock()
	defer q.mu.Unlock()
	entry, ok := q.pending[key]
	if !ok {
		if key.deviceID != "" && len(q.pending) >= deviceMaxQueuedLogs {
			return
		}
		if q.pending == nil {
			q.pending = map[deviceLogKey]*deviceLog{}
		}
		entry = &deviceLog{write: write}
		q.pending[key] = entry
	}
	entry.count += count
	if q.idle == nil {
		q.idle = make(chan struct{})
		go q.drain()
	}
}

func (q *deviceLogQueue) drain() {
	for entry := q.next(); entry != nil; entry = q.next() {
		func() {
			// ログを書く処理の panic なので、記録しようとすると繰り返す。
			defer func() { _ = recover() }()
			entry.write(entry.count)
		}()
	}
}

// next は、次に書くものを取り出す。無ければ、書き終えたことを記録して nil を返す。
func (q *deviceLogQueue) next() *deviceLog {
	q.mu.Lock()
	defer q.mu.Unlock()
	for key, entry := range q.pending {
		delete(q.pending, key)
		return entry
	}
	close(q.idle)
	q.idle = nil
	return nil
}

// wait は、溜まったものを書き終えるか、ctx が終わるまで待つ。
func (q *deviceLogQueue) wait(ctx context.Context) {
	q.mu.Lock()
	idle := q.idle
	q.mu.Unlock()
	if idle == nil {
		return
	}
	select {
	case <-idle:
	case <-ctx.Done():
	}
}

// push は write を順番待ちに加える。いっぱいか、close のあとなら false を返す。
func (q *deviceEventQueue) push(write func()) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed || len(q.pending) >= deviceMaxQueuedEvents {
		return false
	}
	q.pending = append(q.pending, write)
	if !q.running {
		q.running, q.idle = true, make(chan struct{})
		go q.drain()
	}
	return true
}

func (q *deviceEventQueue) drain() {
	for {
		q.mu.Lock()
		q.writing = false
		if len(q.pending) == 0 {
			q.running, q.pending = false, nil
			close(q.idle)
			q.mu.Unlock()
			return
		}
		write := q.pending[0]
		q.pending = slices.Delete(q.pending, 0, 1)
		q.writing = true
		q.mu.Unlock()
		q.run(write)
	}
}

// close は、以後の push を断り、溜まったものを書き終えるまで待つ。その前に ctx が終われば、
// 書けていない数を返す。
func (q *deviceEventQueue) close(ctx context.Context) (left int) {
	q.mu.Lock()
	q.closed = true
	running, idle := q.running, q.idle
	q.mu.Unlock()
	if !running {
		return 0
	}
	select {
	case <-idle:
		return 0
	case <-ctx.Done():
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	left = len(q.pending)
	if q.writing {
		left++
	}
	return left
}

// Close は、受け付けたデバイスのイベントを監査ログに書き終えるまで待つ。監査ログを閉じる前に
// 呼ぶこと。出力先が詰まっていても、deviceEventFlushTimeout と deviceLogFlushTimeout で諦める。
func (g *ReverseGateway) Close(ctx context.Context) {
	ctx = context.WithoutCancel(ctx)
	eventCtx, cancel := context.WithTimeout(ctx, deviceEventFlushTimeout)
	defer cancel()
	if left := g.deviceEventQueue.close(eventCtx); left > 0 {
		const message = "device events were not written to the audit log before shutdown"
		g.deviceEventQueue.logs.add(deviceLogKey{message: message}, left, func(count int) {
			slog.WarnContext(ctx, message, slog.Int("count", count))
		})
	}
	logCtx, cancel := context.WithTimeout(ctx, deviceLogFlushTimeout)
	defer cancel()
	g.deviceEventQueue.logs.wait(logCtx)
}

// run は write を呼ぶ。内容は信頼できない入力なので、panic でプロセスを落とさない。
func (q *deviceEventQueue) run(write func()) {
	defer func() {
		if r := recover(); r != nil {
			stack := string(debug.Stack())
			const message = "recording a device event panicked"
			q.logs.add(deviceLogKey{message: message}, 1, func(count int) {
				slog.Error(message, slog.Any("panic", r),
					slog.String("stack", stack), slog.Int("count", count))
			})
		}
	}()
	write()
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

// add は、deviceID のイベントを 1 件数え、直近 1 分の件数を返す。
func (l *deviceEventLimiter) add(deviceID string, now time.Time) int {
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
	return w.count
}

// deviceEvent は notifications/device/event の params。
type deviceEvent struct {
	Type string          `json:"type"`
	At   string          `json:"at"`
	Data json.RawMessage `json:"data"`
	// omittedBytes は、大きすぎて省いた Data のバイト数。省いていなければ 0。
	omittedBytes int
}

// appLabel は、origin をログとエラー文に出すときの表記を返す。
func appLabel(origin string) string {
	if origin == domainedge.DeviceOrigin {
		return "device"
	}
	return fmt.Sprintf("app %s", origin)
}
