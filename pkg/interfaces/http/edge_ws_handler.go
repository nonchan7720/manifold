package httphandler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/google/uuid"
	"github.com/n-creativesystem/go-packages/lib/trace"
	"github.com/nonchan7720/manifold/pkg/config"
	domainedge "github.com/nonchan7720/manifold/pkg/domain/edge"
	"github.com/nonchan7720/manifold/pkg/interfaces/http/middleware"
	"github.com/nonchan7720/manifold/pkg/internal/mcpsrv"
	edgeservices "github.com/nonchan7720/manifold/pkg/services/edge"
)

const (
	edgeHeartbeatSec     = 20
	edgeHeartbeatTimeout = 2 * edgeHeartbeatSec * time.Second
	edgeAuthTimeout      = 5 * time.Second
	// edgeReauthInterval は、接続中の edge token を確かめ直す間隔。/edge/unpair を受けた Pod の
	// 接続はその場で切る（DisconnectRevoked）が、別の Pod の接続や、運用者がストアのキーを
	// 消した場合は、この間隔で気づいて閉じる。
	edgeReauthInterval = time.Minute
	// edgeMaxFrameBytes は、認証済みの edge 接続から受け取る 1 フレームの上限。
	// 超えるフレームを受け取ると、接続を 1009（Message Too Big）で閉じる。
	edgeMaxFrameBytes = 16 << 20
	// edgeMaxBufferedBytes は、1 接続のタブ向けチャネルに溜めておく payload の合計の上限。
	// チャネルの件数だけで制限すると、大きなフレームを読み取りの止まったタブへ送るだけで、
	// 1 タブあたり edgeMaxFrameBytes × edgeIncomingBuffer まで溜まる。
	edgeMaxBufferedBytes = 2 * edgeMaxFrameBytes
	// edgeIncomingBuffer は、1 つのタブ向けチャネルに溜めておくフレーム数の上限。
	edgeIncomingBuffer = 32
	// edgeMaxTabs は、1 接続で同時に扱うタブ（origin と appSession の組）の上限。
	edgeMaxTabs = 256
	// edgeMaxPendingAppUps は、1 接続で処理中の app.up の上限。同じタブの app.up は前のものを
	// 置き換えるので edgeMaxTabs には数えられず、繰り返し送られると処理が溜まる。
	edgeMaxPendingAppUps = 2 * edgeMaxTabs
	// edgeWriteTimeout は、拡張へ 1 フレームを書き終えるまでの上限。過ぎると接続を閉じる。
	// 上限が無いと、読まない相手への書き込みを待つ処理が残り続ける。
	edgeWriteTimeout = edgeHeartbeatTimeout
	// edgeMaxAppSessionLen は appSession の長さの上限（拡張が作るのは UUID 程度の長さ）。
	// appSession はタブが消えるまで保持するキーに入るので、edgeMaxBufferedBytes とは別に抑える。
	edgeMaxAppSessionLen = 256
	// closeStatusUnauthorized is a private-use WebSocket close code (RFC 6455
	// §7.4.2, 4000-4999 range) signalling a failed/absent edge token auth.
	closeStatusUnauthorized websocket.StatusCode = 4401
	// closeStatusReplaced は、同じ利用者があとから送った device.up（別のデバイスか、同じデバイスの新しい
	// 接続）に置き換えられた接続を閉じるコード。
	// 4401 と違い edge token は有効なまま。受け取ったアプリが自動で再接続すると、2 台が互いを
	// 切り合い続けるので、ほかの切断と見分けられるようにする。
	closeStatusReplaced websocket.StatusCode = 4409
	// edgeDeviceSerialKey は、device.up を順に処理するための lastAppUp のキー。タブのキー
	// （bindingChanKey）は必ず "|" を含むので重ならない。
	edgeDeviceSerialKey = "device"
	// edgeProtocolVersion は、送るフレームの v。
	edgeProtocolVersion = 1
	// deviceStoppedReason は、あとから張った接続の device.down で閉じるときの理由。
	deviceStoppedReason = "device.down was sent on a newer connection"
)

// EdgeWSHandler serves GET /edge/ws: the browser extension's outbound
// WebSocket connection for the WebMCP reverse-connection gateway (see
// docs/design/webmcp-reverse-gateway_ja.md), and that of a device app
// (provider: device, see docs/device-tools_ja.md).
type EdgeWSHandler struct {
	edgeCfg config.EdgeConfig
	pairing *edgeservices.PairingService
	gateway *mcpsrv.ReverseGateway
	conns   edgeDeviceConns
}

// edgeDeviceConns は、開いている接続を deviceId ごとに、張られた順で持つ。回線が切り替わると、切れたことに
// 気づくまで同じデバイスの接続が 2 本になる。device.down（キルスイッチ）は、残っている前の接続にも
// 効かせる。
type edgeDeviceConns struct {
	mu       sync.Mutex
	byDevice map[string][]*edgeConnSession
	// lastSeq は、最後に加えた接続の connSeq。
	lastSeq uint64
}

func (c *edgeDeviceConns) add(s *edgeConnSession) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.byDevice == nil {
		c.byDevice = map[string][]*edgeConnSession{}
	}
	c.lastSeq++
	s.connSeq = c.lastSeq
	c.byDevice[s.deviceID] = append(c.byDevice[s.deviceID], s)
}

func (c *edgeDeviceConns) remove(s *edgeConnSession) {
	c.mu.Lock()
	defer c.mu.Unlock()
	rest := slices.DeleteFunc(c.byDevice[s.deviceID], func(other *edgeConnSession) bool {
		return other == s
	})
	if len(rest) == 0 {
		delete(c.byDevice, s.deviceID)
		return
	}
	c.byDevice[s.deviceID] = rest
}

// earlier は、s と同じデバイスの、s より前に張られた接続を返す。
func (c *edgeDeviceConns) earlier(s *edgeConnSession) []*edgeConnSession {
	c.mu.Lock()
	defer c.mu.Unlock()
	conns := c.byDevice[s.deviceID]
	return slices.Clone(conns[:max(0, slices.Index(conns, s))])
}

// all は、deviceID のデバイスの開いている接続をすべて返す。
func (c *edgeDeviceConns) all(deviceID string) []*edgeConnSession {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.byDevice[deviceID])
}

// NewEdgeWSHandler creates an EdgeWSHandler.
func NewEdgeWSHandler(
	edgeCfg config.EdgeConfig,
	pairing *edgeservices.PairingService,
	gateway *mcpsrv.ReverseGateway,
) *EdgeWSHandler {
	return &EdgeWSHandler{edgeCfg: edgeCfg.WithDefaults(), pairing: pairing, gateway: gateway}
}

// DisconnectRevoked は、edge token が失効したデバイス（拡張を含む）の接続をすべて止め、公開していた
// ツールの一覧を消す。token を失効させたあとに呼ぶこと。
func (h *EdgeWSHandler) DisconnectRevoked(ctx context.Context, deviceID string) {
	for _, session := range h.conns.all(deviceID) {
		session.markRevoked()
		session.stop(ctx, closeStatusUnauthorized, "edge token revoked")
		// 先に閉じかけていた接続では stop は何もしない。処理中の device.up があれば、ここで止める。
		h.gateway.ForgetDevice(ctx, deviceID, session.deviceAtClose())
	}
	// 接続が無くても、前の接続が残した一覧がありうる。
	h.gateway.ForgetDevice(ctx, deviceID, nil)
}

// ServeHTTP implements http.Handler for GET /edge/ws.
func (h *EdgeWSHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ctx := trace.StartSpan(r.Context(), "httphandler/EdgeWSHandler/ServeHTTP")
	var err error
	defer func() { trace.EndSpan(ctx, err) }()

	if h.edgeCfg.Auth == config.EdgeAuthForwardAuth {
		http.Error(
			w,
			"edge.auth=forwardAuth is not implemented yet",
			http.StatusNotImplemented,
		)
		return
	}

	// /edge/ws は拡張とデバイスのアプリ専用。利用者のブラウザが開いた Web ページからの接続は拒否する
	// （WebSocket は CORS の対象外なので、ここで見ないと任意のサイトから届く）。
	if middleware.RejectWebPageOrigin(w, r) {
		return
	}

	// 拡張(chrome-extension://)からの接続は同一オリジンにならないため、ライブラリの
	// Origin 検証（Host との一致）は使わない。Web ページの Origin は上で弾いており、
	// 認証は first-message auth（edge token）で行う。
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer conn.CloseNow() //nolint: errcheck

	token, bindings, ok := h.authenticate(ctx, conn)
	if !ok {
		return
	}
	// 認証前はライブラリの既定（32KiB）のまま読む。auth フレームは小さく、未認証の相手に
	// 大きなフレームを読まされないようにするため。認証後は、タブの tools/list や
	// ツールの結果が載るので上限を上げる。既定のままだと、32KiB を超えるフレーム 1 つで
	// 接続全体（その拡張のすべてのタブ）が切れ、再接続しても同じフレームでまた切れる。
	conn.SetReadLimit(edgeMaxFrameBytes)

	deviceID := edgeservices.DeviceID(token)
	session := newEdgeConnSession(uuid.NewString(), conn, bindings, h.gateway)
	session.deviceID = deviceID
	h.useToken(session, token)
	// ready より前に加える。あとにすると、ready を受けたアプリがすぐ次の接続を張ったときに、
	// 張られた順と入れ替わることがある。
	session.conns = &h.conns
	h.conns.add(session)
	// 切れたあとも、処理中の device.up が一覧を公開することがある。それが終わるまでは、失効
	// （DisconnectRevoked）を伝えられるように残しておく。
	defer func() {
		go func() {
			session.appUps.Wait()
			h.conns.remove(session)
		}()
	}()
	ready := mcpsrv.EdgeEnvelope{
		Type:         mcpsrv.EdgeFrameReady,
		HeartbeatSec: edgeHeartbeatSec,
		Origins:      h.gateway.Origins(),
	}
	if servers := h.gateway.DeviceServers(); len(servers) > 0 && len(bindings.Device) > 0 {
		ready.DeviceID, ready.Servers = deviceID, servers
		if err = h.ensureRecorded(ctx, session, token); err != nil {
			h.closeUnauthenticated(ctx, conn, err)
			return
		}
	}
	// 認証してから加えるまでの間に失効すると、DisconnectRevoked はこの接続を見つけられない。初めて
	// 接続したデバイスの token の期限は、記録したあとの、この認証で延びる。
	if err = session.reauthenticate(ctx); err != nil {
		h.closeUnauthenticated(ctx, conn, err)
		return
	}
	err = writeEdgeFrame(ctx, conn, ready)
	if err != nil {
		return
	}

	session.run(ctx)
}

// useToken は、token を確かめ直す処理と、token のデバイスを記録する処理を session に持たせる。
func (h *EdgeWSHandler) useToken(session *edgeConnSession, token string) {
	// 接続している間に利用者を足すと、その利用者の一覧ができるまで token の期限は延びない。つなぎ直さない
	// アプリでも載せるように、最後に確かめたときの利用者で記録する。
	var identityKeys atomic.Pointer[[]domainedge.IdentityKey]
	identityKeys.Store(&session.bindings.Device)
	session.reauthenticate = func(ctx context.Context) error {
		bindings, err := h.pairing.Authenticate(ctx, token)
		if err == nil {
			identityKeys.Store(&bindings.Device)
		}
		return err
	}
	session.recordDevice = func(ctx context.Context, platform, model string) error {
		keys := *identityKeys.Load()
		if len(keys) == 0 {
			return nil
		}
		return h.pairing.RecordDevice(ctx, token, keys, platform, model)
	}
}

// authenticate reads the first frame (must arrive within edgeAuthTimeout) and
// validates it as an auth frame carrying a valid edge token. A token with no
// identityKey binding (edgeservices.ErrNotPaired) is rejected the same way
// as an unknown/expired one. ストアの障害では、拡張が再接続できるように別のコードで閉じる。
func (h *EdgeWSHandler) authenticate(
	ctx context.Context,
	conn *websocket.Conn,
) (token string, _ edgeservices.Bindings, ok bool) {
	authCtx, cancel := context.WithTimeout(ctx, edgeAuthTimeout)
	defer cancel()

	var frame mcpsrv.EdgeEnvelope
	if err := wsjson.Read(authCtx, conn, &frame); err != nil || frame.Type != mcpsrv.EdgeFrameAuth {
		_ = conn.Close(closeStatusUnauthorized, "auth required")
		return "", edgeservices.Bindings{}, false
	}

	bindings, err := h.pairing.Authenticate(ctx, frame.Token)
	if err != nil {
		h.closeUnauthenticated(ctx, conn, err)
		return "", edgeservices.Bindings{}, false
	}
	return frame.Token, bindings, true
}

// ensureRecorded は、つないできたデバイスを記録する。device.up を送らなくても、つないでいるだけで
// token は有効なままなので、ここで記録する。
//
// 記録の無いデバイスは運用者が失効させられないので、エラーを返して受け付けない。前の記録があり、
// この接続のどの利用者の一覧にも載っていれば、更新に失敗しても受け付ける。
func (h *EdgeWSHandler) ensureRecorded(
	ctx context.Context, session *edgeConnSession, token string,
) error {
	recordErr := session.record(ctx, nil)
	if recordErr == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, edgeAuthTimeout)
	defer cancel()
	recorded, err := h.pairing.DeviceRecorded(ctx, token, session.bindings.Device)
	if err != nil || !recorded {
		return errors.Join(fmt.Errorf("record the device: %w", recordErr), err)
	}
	session.warnRecordNotUpdated(ctx, recordErr)
	return nil
}

func (h *EdgeWSHandler) closeUnauthenticated(
	ctx context.Context,
	conn *websocket.Conn,
	err error,
) {
	if isEdgeTokenRejected(err) {
		_ = conn.Close(closeStatusUnauthorized, "invalid edge token")
		return
	}
	slog.ErrorContext(ctx, "edge: could not authenticate the connection", slog.Any("error", err))
	_ = conn.Close(websocket.StatusTryAgainLater, "temporarily unavailable")
}

// isEdgeTokenRejected は、err が token そのものの拒否（同じ token では何度試しても
// 通らない）かを返す。それ以外はストアの障害など、一時的なもの。
func isEdgeTokenRejected(err error) bool {
	return errors.Is(err, edgeservices.ErrInvalidToken) ||
		errors.Is(err, edgeservices.ErrNotPaired)
}

// edgeConnSession demultiplexes one physical edge WebSocket connection's
// envelope frames across its live (origin, appSession) bindings. A connection
// authenticated with a multi-profile edge token carries every bound
// identityKey, so the same tab becomes reachable from each of them (see
// "ペアリングのプロファイル対応" in docs/design/webmcp-reverse-gateway-phase2_ja.md).
type edgeConnSession struct {
	connID string
	// connSeq は、接続を張った順の番号（edgeDeviceConns.add）。
	connSeq uint64
	// deviceID は、この接続の edge token に対応するデバイスの識別子。
	deviceID string
	conn     *websocket.Conn
	// bindings は、この接続の edge token に結び付いた identityKey。タブとデバイスで分かれている。
	bindings edgeservices.Bindings
	gateway  *mcpsrv.ReverseGateway
	sender   mcpsrv.EdgeFrameSender
	// conns は、同じデバイスの前の接続を引くためのもの。
	conns *edgeDeviceConns

	// reauthenticate は、この接続の edge token がまだ有効かを確かめる。
	reauthenticate func(context.Context) error
	// recordDevice は、この接続のデバイスをストアに記録する。運用者が deviceId で失効させられる
	// ようにするため。nil なら記録しない。
	recordDevice func(ctx context.Context, platform, model string) error
	// authenticatedAt は最後に確かめた時刻。run のゴルーチンだけが触る。
	authenticatedAt time.Time

	mu       sync.Mutex
	channels map[string]*edgeTabChannel
	// pendingAppUps は処理中の app.up の数。
	pendingAppUps int
	// appUps は処理中の app.up と device.up を待つのに使う。closed にしたあとは増えない。
	appUps sync.WaitGroup
	// lastAppUp は、タブごとの最後の app.up の ready。処理中のものだけを持つ。app.down で
	// channels から消えたあとも残り、次の app.up が前の処理の終了を待てるようにする。
	lastAppUp map[string]chan struct{}
	// closing は、閉じたあとも未読の payload が残っているチャネル。セッションが読み終わる
	// まではメモリに残るので、edgeMaxBufferedBytes に数える。
	closing []*edgeTabChannel
	// closed は closeAllChannels のあと true。以後の app.up / device.up は受け付けない。
	closed bool
	// deviceStopped は、同じデバイスのあとから張った接続で device.down を受けたあと true。以後の
	// device.up は受け付けない。
	deviceStopped bool
	// closedDevice は、接続を閉じたときに動いていた（準備中を含む）デバイス。無ければ nil。
	closedDevice *mcpsrv.EdgeDevice
	// tokenRevoked は、この接続の edge token が失効したと分かっていれば true。
	tokenRevoked bool
}

// edgeTabChannel は、1 つのタブ向けのチャネル。送信も close も edgeConnSession.mu の下で行う。
type edgeTabChannel struct {
	ch chan json.RawMessage
	// sizes は直近に送った payload のバイト数（古い順）。受信側は先頭から読むので、
	// 末尾の len(ch) 件がチャネルに残っている分になる。
	sizes []int
	// ready は、このチャネルを作った app.up の処理が終わると閉じる。
	ready chan struct{}
	// device は、デバイスのチャネルのときだけ持つ。
	device *mcpsrv.EdgeDevice
}

// send は payload をチャネルへ入れる。満杯なら false を返す。
func (c *edgeTabChannel) send(payload json.RawMessage) bool {
	select {
	case c.ch <- payload:
	default:
		return false
	}
	c.sizes = append(c.sizes, len(payload))
	if extra := len(c.sizes) - cap(c.ch); extra > 0 {
		c.sizes = slices.Delete(c.sizes, 0, extra)
	}
	return true
}

// bufferedBytes は、まだ受信されていない payload の合計バイト数を返す。
func (c *edgeTabChannel) bufferedBytes() int {
	total := 0
	for _, size := range c.sizes[len(c.sizes)-min(len(c.ch), len(c.sizes)):] {
		total += size
	}
	return total
}

func newEdgeConnSession(
	connID string,
	conn *websocket.Conn,
	bindings edgeservices.Bindings,
	gateway *mcpsrv.ReverseGateway,
) *edgeConnSession {
	return &edgeConnSession{
		connID:   connID,
		conn:     conn,
		bindings: bindings,
		gateway:  gateway,
		sender:   newWSFrameSender(conn),
		conns:    &edgeDeviceConns{},
		channels: map[string]*edgeTabChannel{},

		authenticatedAt: time.Now(),
	}
}

// revoked は、前回から edgeReauthInterval が過ぎていれば edge token を確かめ直し、失効して
// いれば true を返す。ストアの障害では切らず、次の機会に確かめ直す。
func (s *edgeConnSession) revoked(ctx context.Context) bool {
	if s.reauthenticate == nil || time.Since(s.authenticatedAt) < edgeReauthInterval {
		return false
	}
	s.authenticatedAt = time.Now()
	ctx, cancel := context.WithTimeout(ctx, edgeAuthTimeout)
	defer cancel()
	err := s.reauthenticate(ctx)
	if err != nil && !isEdgeTokenRejected(err) {
		slog.WarnContext(ctx, "edge: could not re-check the edge token", slog.Any("error", err))
		return false
	}
	if err == nil {
		s.refreshRecord(ctx, s.runningDevice())
	}
	return err != nil
}

// record は、この接続のデバイスをストアに記録する。device は動いているデバイスで、nil なら機種などは
// 前の記録のままにする。
func (s *edgeConnSession) record(ctx context.Context, device *mcpsrv.EdgeDevice) error {
	if s.recordDevice == nil {
		return nil
	}
	var platform, model string
	if device != nil {
		platform, model = device.Platform(), device.Model()
	}
	ctx, cancel := context.WithTimeout(ctx, edgeAuthTimeout)
	defer cancel()
	return s.recordDevice(ctx, platform, model)
}

// refreshRecord は、接続したときの記録を新しくする。失敗しても、前の記録で失効させられるので接続は
// 続け、次に token を確かめ直すときに記録し直す。
func (s *edgeConnSession) refreshRecord(ctx context.Context, device *mcpsrv.EdgeDevice) {
	if err := s.record(ctx, device); err != nil {
		s.warnRecordNotUpdated(ctx, err)
	}
}

func (s *edgeConnSession) warnRecordNotUpdated(ctx context.Context, err error) {
	slog.WarnContext(ctx, "edge: could not update the device record",
		slog.String("deviceId", s.deviceID), slog.Any("error", err))
}

// edgeFrameBuffers は、フレームを読むバッファを使い回す。毎回作ると、大きなフレームのたびに広げ直す。
var edgeFrameBuffers = sync.Pool{New: func() any { return new(bytes.Buffer) }}

var errEdgeTokenRevoked = errors.New("edge token revoked")

// readEdgeFrame は 1 フレームを読む。データが idle の間まったく届かなければ、接続を閉じてエラーを返す。
//
// 期限は、フレーム全体ではなくデータが届くたびに数え直す。全体に掛けると、遅い回線で大きな結果を
// 送っているデバイスが、送っている途中で切れる。つなぎ直しても同じ結果でまた切れるので、先へ進めない。
//
// check は、データが届くたびに（最後まで読み終えたときを含む）呼び、エラーなら読むのをやめて返す。
// フレームの間だけで確かめると、少しずつ送り続ける相手の失効に気づけない。
func readEdgeFrame(
	ctx context.Context,
	conn *websocket.Conn,
	idle time.Duration,
	check func() error,
	frame *mcpsrv.EdgeEnvelope,
) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	timer := time.AfterFunc(idle, cancel)
	defer timer.Stop()

	_, r, err := conn.Reader(ctx)
	if err != nil {
		return err
	}
	// 読み取ったものは下の Unmarshal がコピーするので、バッファは使い回せる（wsjson.Read と同じ）。
	buf, _ := edgeFrameBuffers.Get().(*bytes.Buffer)
	defer func() {
		buf.Reset()
		edgeFrameBuffers.Put(buf)
	}()
	_, err = buf.ReadFrom(readerFunc(func(p []byte) (int, error) {
		n, err := r.Read(p)
		timer.Reset(idle)
		if checkErr := check(); checkErr != nil {
			return n, checkErr
		}
		return n, err
	}))
	if err != nil {
		return err
	}
	if err := json.Unmarshal(buf.Bytes(), frame); err != nil {
		_ = conn.Close(websocket.StatusInvalidFramePayloadData, "failed to unmarshal JSON")
		return err
	}
	return nil
}

type readerFunc func(p []byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

func bindingChanKey(origin, appSession string) string {
	return origin + "|" + appSession
}

// run reads frames until the connection closes or no data arrives for
// edgeHeartbeatTimeout, then drops every binding this connection owned.
func (s *edgeConnSession) run(ctx context.Context) {
	// 失効と切断の後始末は、接続の ctx が終わっていても行う。
	cleanupCtx := context.WithoutCancel(ctx)
	checkToken := func() error {
		if s.revoked(ctx) {
			return errEdgeTokenRevoked
		}
		return nil
	}
	for {
		var frame mcpsrv.EdgeEnvelope
		err := readEdgeFrame(ctx, s.conn, edgeHeartbeatTimeout, checkToken, &frame)
		if errors.Is(err, errEdgeTokenRevoked) {
			// Close は相手の応答を待つので、先にタブのチャネルを閉じて呼び出しを止める。
			device := s.closeAllChannels()
			s.gateway.DropConnection(cleanupCtx, s.connID)
			s.gateway.ForgetDevice(cleanupCtx, s.deviceID, device)
			_ = s.conn.Close(closeStatusUnauthorized, "edge token revoked")
			break
		}
		if err != nil {
			break
		}
		s.dispatch(ctx, frame)
	}
	// 先にチャネルを閉じる。タブ向けの各 MCP セッションは、チャネルが閉じると読み取りが
	// EOF になり、実行中の tools/call がすぐ失敗する。DropConnection（セッションの Close）を
	// 先に呼ぶと、Close が実行中の呼び出しの終了を待ち、その呼び出しは応答の来ない接続を
	// callTimeout まで待ち続ける。
	s.closeAllChannels()
	s.gateway.DropConnection(cleanupCtx, s.connID)
	// 先に stop や closeReplaced が閉じていることもあるので、閉じたときに動いていたものを使う。
	s.forgetIfStopped(cleanupCtx, s.deviceAtClose())
}

// forgetIfStopped は、切れた接続のデバイスが失効したか、あとから張った接続で device.down を受けていれば、
// 公開していたツールの一覧を消す。アプリは失効（/edge/unpair）の直後に接続を閉じるので、接続中の定期的な
// 確認（revoked）だけでは気づけない。
//
// バインドを外す側は、外したあとに必ず呼ぶ。失効や device.down が先なら、ここで気づいて消す。あとなら、
// それを処理する側（ForgetDevice）が、外れていることを見て消す。先に確かめると、確認とバインドの解除の
// 間に止められたとき、ForgetDevice もつながっているとみなして残してしまう。
func (s *edgeConnSession) forgetIfStopped(ctx context.Context, device *mcpsrv.EdgeDevice) {
	s.mu.Lock()
	// device.down は、この接続でデバイスを動かしていたときだけ効かせる。動かしていなければ、残って
	// いるのは、ほかの接続があとから公開した一覧かもしれない。
	revoked, stopped := s.tokenRevoked, device != nil && s.deviceStopped
	s.mu.Unlock()
	if revoked {
		// 知らされているので、ストアに確かめない。障害で確かめられないと、一覧が残る。
		s.gateway.ForgetDevice(ctx, s.deviceID, device)
		return
	}
	if stopped {
		// 失効と違い、止めたあとに公開し直していることがある。失効の確認は続ける。
		s.gateway.ForgetStoppedDevice(ctx, device)
	}
	if s.reauthenticate == nil || (device == nil && !s.gateway.HasDeviceCatalog(s.deviceID)) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, edgeAuthTimeout)
	defer cancel()
	if isEdgeTokenRejected(s.reauthenticate(ctx)) {
		s.gateway.ForgetDevice(ctx, s.deviceID, device)
	}
}

// closeAllChannels closes and forgets every channel this connection still
// owns. s is the sole closer of any channel it holds: whoever closes one removes
// it from s.channels under s.mu in the same step (closeTabLocked's callers and
// this method), so a channel is never closed twice.
//
// 動いていた（準備中を含む）デバイスセッションを返す。無ければ nil。
func (s *edgeConnSession) closeAllChannels() (device *mcpsrv.EdgeDevice) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closeAllChannelsLocked()
}

func (s *edgeConnSession) closeAllChannelsLocked() (device *mcpsrv.EdgeDevice) {
	s.closed = true
	for key, tab := range s.channels {
		if tab.device != nil {
			device = tab.device
			device.Disconnected()
			s.closedDevice = device
		}
		close(tab.ch)
		delete(s.channels, key)
	}
	return device
}

// deviceAtClose は、接続を閉じたときに動いていたデバイスを返す。無ければ nil。
func (s *edgeConnSession) deviceAtClose() *mcpsrv.EdgeDevice {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closedDevice
}

// markRevoked は、この接続の edge token が失効したことを記録する。接続がすでに閉じかけていて stop が
// 何もしなくても、run が後始末で一覧を消せるようにする。
func (s *edgeConnSession) markRevoked() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tokenRevoked = true
}

// stopDevice は、同じデバイスのあとから張った接続で device.down を受けたときに呼ぶ。この接続でデバイス
// セッションが動いて（準備中を含む）いれば、止めて接続を閉じる。動いていなければ、遅れて届く
// device.up を断る（startUp）。切れかけた回線に残っていたものを受け付けると、キルスイッチのあとに
// ツールがまた公開される。
func (s *edgeConnSession) stopDevice(ctx context.Context) {
	s.mu.Lock()
	s.deviceStopped = true
	running := s.hasDeviceLocked()
	s.mu.Unlock()
	if !running {
		return // ブラウザのタブをつないでいる接続かもしれないので、device.up が届くまでは閉じない
	}
	s.stop(ctx, closeStatusReplaced, deviceStoppedReason)
}

// stop は、この接続での呼び出しをすぐに止め、code で接続を閉じる。別のゴルーチンから呼んでよい。
// タブのバインドは、接続が閉じたときに run が外す。
func (s *edgeConnSession) stop(ctx context.Context, code websocket.StatusCode, reason string) {
	if device := s.closeAllChannels(); device != nil {
		s.gateway.HandleDeviceDown(ctx, s.bindings.Device, s.deviceID, device)
	}
	// 切れかけた接続では Close も待たされるので、呼び出し元を待たせない。
	go func() { _ = s.conn.Close(code, reason) }()
}

// closeReplaced は、device が別のデバイスに置き換えられた接続を閉じる。別の接続のゴルーチンから
// 呼ばれる。Close は相手の応答を待つので、先にチャネルを閉じて実行中の呼び出しを止める。
//
// 遅れて呼ばれるまでの間に、アプリが device.down や device.up を送り直していれば閉じない。閉じると、
// あとから始めたセッションまで 4409 で切れ、利用者が操作するまで戻らない。
func (s *edgeConnSession) closeReplaced(device *mcpsrv.EdgeDevice) {
	s.mu.Lock()
	running := false
	for _, tab := range s.channels {
		running = running || tab.device == device
	}
	if !running {
		s.mu.Unlock()
		return
	}
	s.closeAllChannelsLocked()
	s.mu.Unlock()
	_ = s.conn.Close(closeStatusReplaced, "replaced by another device")
}

// reply は、拡張へフレームを返す。書けなければ接続が閉じ、読み取りループが終わる。
func (s *edgeConnSession) reply(ctx context.Context, frame mcpsrv.EdgeEnvelope) {
	_ = writeEdgeFrame(ctx, s.conn, frame)
}

// closeTabLocked は、channels から外した tab を閉じる。s.mu を持って呼ぶこと。
// 未読の payload は捨てない。結果を返した直後にページが移動して app.down が届いても、
// その結果は呼び出し元に渡せるようにするため。
func (s *edgeConnSession) closeTabLocked(tab *edgeTabChannel) {
	close(tab.ch)
	s.closing = append(s.closing, tab)
	s.pruneClosingLocked()
}

// discardTab は、登録に失敗した（または登録の間に閉じられた）tab を閉じ、未読の payload を捨てる。
//
// channels から外すと closeAllChannels の対象でなくなるので、ここで閉じる。閉じないと、
// HandleAppUp が止められなかった SDK の読み取りゴルーチンがこのチャネルを待ち続けて残る。
// 読むセッションがいないこともあるので、未読分は自分で読み捨てる。残すと、接続が切れるまで
// edgeMaxBufferedBytes の枠を使い続ける。
func (s *edgeConnSession) discardTab(key string, tab *edgeTabChannel) {
	s.mu.Lock()
	// A later app.up for the same key may have already replaced (and closed) it.
	if s.channels[key] == tab {
		delete(s.channels, key)
		s.closeTabLocked(tab)
	}
	s.mu.Unlock()
	for range tab.ch { // tab は必ず閉じているので終わる
	}
}

// pruneClosingLocked は、読み終わったチャネルを closing から外す。s.mu を持って呼ぶこと。
func (s *edgeConnSession) pruneClosingLocked() {
	s.closing = slices.DeleteFunc(s.closing, func(tab *edgeTabChannel) bool {
		return len(tab.ch) == 0
	})
}

func (s *edgeConnSession) dispatch(ctx context.Context, frame mcpsrv.EdgeEnvelope) {
	switch frame.Type {
	case mcpsrv.EdgeFrameAppUp:
		s.handleAppUp(ctx, frame)
	case mcpsrv.EdgeFrameAppDown:
		s.handleAppDown(ctx, frame)
	case mcpsrv.EdgeFrameDeviceUp:
		s.handleDeviceUp(ctx, frame)
	case mcpsrv.EdgeFrameDeviceDown:
		s.handleDeviceDown(ctx, frame)
	case mcpsrv.EdgeFrameDeviceState:
		s.handleDeviceState(ctx, frame)
	case mcpsrv.EdgeFrameMCP:
		if device := s.deviceFor(frame); device != nil {
			// イベントは MCP の応答と同じバッファに入れない。続けて届くと溢れ、応答まで捨てる。
			if params, ok := mcpsrv.ParseDeviceEvent(frame.Payload); ok {
				s.gateway.RecordDeviceEvent(ctx, s.bindings.Device, device, params)
				return
			}
		}
		s.routeMCPFrame(frame)
	case mcpsrv.EdgeFramePing:
		s.reply(ctx, mcpsrv.EdgeEnvelope{Type: mcpsrv.EdgeFramePong})
	case mcpsrv.EdgeFramePong:
		// heartbeat の応答。特に処理は無い。
	case mcpsrv.EdgeFrameAuth, mcpsrv.EdgeFrameReady, mcpsrv.EdgeFrameError:
		// これらは M → 拡張方向専用のフレーム。拡張から送られてきたら不正入力として扱う。
		fallthrough
	default:
		s.reply(ctx, mcpsrv.EdgeEnvelope{
			Type:    mcpsrv.EdgeFrameError,
			Message: "unknown frame type: " + string(frame.Type),
		})
	}
}

func (s *edgeConnSession) handleAppUp(ctx context.Context, frame mcpsrv.EdgeEnvelope) {
	if !s.gateway.IsKnownOrigin(frame.Origin) {
		s.reply(ctx, mcpsrv.EdgeEnvelope{
			Type:    mcpsrv.EdgeFrameError,
			Message: "origin not allowed: " + frame.Origin,
		})
		return
	}

	if len(s.bindings.WebMCP) == 0 {
		s.reply(ctx, mcpsrv.EdgeEnvelope{
			Type:    mcpsrv.EdgeFrameError,
			Message: "this edge token is for a device; pair with a code from a WebMCP server",
		})
		return
	}

	if len(frame.AppSession) > edgeMaxAppSessionLen {
		s.reply(ctx, mcpsrv.EdgeEnvelope{
			Type:    mcpsrv.EdgeFrameError,
			Message: "appSession is too long",
		})
		return
	}

	// 以下の処理は、タブが initialize に応答するまで frame を持ち続ける。app.up に要らない
	// フィールド（最大 edgeMaxFrameBytes）が残らないよう、使うものだけにする。
	frame = mcpsrv.EdgeEnvelope{
		Type: frame.Type, Origin: frame.Origin, AppSession: frame.AppSession,
	}
	key := bindingChanKey(frame.Origin, frame.AppSession)
	s.startUp(ctx, frame, key, nil)
}

// startUp は、app.up（device が nil）か device.up のチャネルを登録し、接続を非同期に始める。
func (s *edgeConnSession) startUp(
	ctx context.Context,
	frame mcpsrv.EdgeEnvelope,
	key string,
	device *mcpsrv.EdgeDevice,
) {
	tab := &edgeTabChannel{
		ch:     make(chan json.RawMessage, edgeIncomingBuffer),
		ready:  make(chan struct{}),
		device: device,
	}
	// 同じ serialKey の処理は 1 つずつ進める。タブは appSession ごとに独立しているが、
	// デバイスはどの appSession も同じバインドを取り合うので、まとめて順に処理する。
	serialKey := key
	if device != nil {
		serialKey = edgeDeviceSerialKey
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	if device != nil && s.deviceStopped {
		s.mu.Unlock()
		s.stop(ctx, closeStatusReplaced, deviceStoppedReason)
		return
	}
	// A second app.up for the same (origin, appSession) replaces the
	// binding; close the entry it displaces so its HandleAppUp goroutine
	// doesn't leak (see routeMCPFrame/closeAllChannels for the rest of this
	// channel's ownership contract: s is always the one that closes it).
	previous, replaced := s.channels[key]
	rejected := ""
	switch {
	case !replaced && len(s.channels) >= edgeMaxTabs:
		rejected = "too many tabs on this connection"
	case s.pendingAppUps >= edgeMaxPendingAppUps:
		rejected = "too many app.up frames in progress on this connection"
	case device != nil && !replaced && s.hasDeviceLocked():
		rejected = "another device session is up on this connection; send device.down first"
	}
	if rejected != "" {
		s.mu.Unlock()
		s.reply(ctx, mcpsrv.EdgeEnvelope{Type: mcpsrv.EdgeFrameError, Message: rejected})
		return
	}
	if replaced {
		s.closeTabLocked(previous)
		if device != nil && previous.device != nil {
			device.Replaces(previous.device)
		}
	}
	s.channels[key] = tab
	s.pendingAppUps++
	s.appUps.Add(1)
	previousReady := s.lastAppUp[serialKey]
	if s.lastAppUp == nil {
		s.lastAppUp = map[string]chan struct{}{}
	}
	s.lastAppUp[serialKey] = tab.ready
	s.mu.Unlock()

	// HandleAppUp が initialize/tools-list のために往復通信を行うため、読み取りループを
	// 塞がないよう非同期に実行する。
	go func() {
		defer s.appUps.Done()
		defer func() {
			close(tab.ready)
			s.mu.Lock()
			s.pendingAppUps--
			if s.lastAppUp[serialKey] == tab.ready {
				delete(s.lastAppUp, serialKey)
			}
			s.mu.Unlock()
		}()
		if previousReady != nil {
			// 前の app.up が後から終わって、新しいほうのバインドを置き換えたり外したり
			// しないように待つ。前のチャネルは閉じてあるので、待つのは短い間だけ。
			<-previousReady
		}
		s.bringAppUp(ctx, frame, key, tab)
	}()
}

// hasDeviceLocked は、この接続でデバイスセッションが動いているかを返す。s.mu を持って呼ぶこと。
func (s *edgeConnSession) hasDeviceLocked() bool { return s.runningDeviceLocked() != nil }

func (s *edgeConnSession) runningDeviceLocked() *mcpsrv.EdgeDevice {
	for _, tab := range s.channels {
		if tab.device != nil {
			return tab.device
		}
	}
	return nil
}

// runningDevice は、この接続で動いている（準備中を含む）デバイスセッションを返す。無ければ nil。
func (s *edgeConnSession) runningDevice() *mcpsrv.EdgeDevice {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.runningDeviceLocked()
}

// handleDeviceUp は device.up を処理する。サーバーとパックの申告は信用せず、公開するものは
// 設定と tools/list の実物から決める（mcpsrv.ReverseGateway.HandleDeviceUp）。
func (s *edgeConnSession) handleDeviceUp(ctx context.Context, frame mcpsrv.EdgeEnvelope) {
	reject := func(message string) {
		s.reply(ctx, mcpsrv.EdgeEnvelope{Type: mcpsrv.EdgeFrameError, Message: message})
	}
	switch {
	case len(s.gateway.DeviceServers()) == 0:
		reject("no server with provider: device is configured")
		return
	case len(s.bindings.Device) == 0:
		reject(
			"this edge token is not for a device; pair with a code from a provider: device server",
		)
		return
	case frame.DeviceID != s.deviceID:
		reject("deviceId does not match the paired device")
		return
	case frame.AppSession == "":
		reject("appSession is required")
		return
	case len(frame.AppSession) > edgeMaxAppSessionLen:
		reject("appSession is too long")
		return
	}
	device, err := mcpsrv.NewEdgeDevice(frame, s.connID, s.connSeq, s.closeReplaced)
	if err != nil {
		reject("device.up failed: " + err.Error())
		return
	}
	// handleAppUp と同じく、処理の間に持ち続けるものは使うフィールドだけにする。
	frame = mcpsrv.EdgeEnvelope{Type: frame.Type, AppSession: frame.AppSession}
	s.startUp(ctx, frame, bindingChanKey("", frame.AppSession), device)
}

func (s *edgeConnSession) handleDeviceDown(ctx context.Context, frame mcpsrv.EdgeEnvelope) {
	key := bindingChanKey("", frame.AppSession)
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return // 置き換えられた接続に遅れて届いたもの。新しいほうを止めない
	}
	tab, ok := s.channels[key]
	if !ok && s.hasDeviceLocked() {
		s.mu.Unlock()
		// 別の appSession のデバイスセッションが動いている。遅れて届いた古いものかもしれないので
		// 止めない。キルスイッチが効いたと誤解されないように知らせる。
		s.reply(ctx, mcpsrv.EdgeEnvelope{
			Type:    mcpsrv.EdgeFrameError,
			Message: "device.down ignored: appSession does not match the running device session",
		})
		return
	}
	// device.up が無いか失敗していても、このデバイスの前の接続が残した一覧は消す。
	var device *mcpsrv.EdgeDevice
	if ok {
		device = tab.device
		delete(s.channels, key)
		s.closeTabLocked(tab)
	}
	s.mu.Unlock()
	// 回線の切り替えなどで前の接続が残っていると、そちらで呼び出しが通り続ける。あとから張った
	// 接続には触らない。古い接続の後始末や、遅れて届いた device.down で、使っている接続まで
	// 4409 で切れると、利用者が操作するまで戻らない。
	for _, previous := range s.conns.earlier(s) {
		previous.stopDevice(ctx)
	}
	s.gateway.HandleDeviceDown(ctx, s.bindings.Device, s.deviceID, device)
}

// deviceFor は、frame の宛先のデバイスセッションを返す。無ければ nil。
func (s *edgeConnSession) deviceFor(frame mcpsrv.EdgeEnvelope) *mcpsrv.EdgeDevice {
	s.mu.Lock()
	defer s.mu.Unlock()
	if tab, ok := s.channels[bindingChanKey(frame.Origin, frame.AppSession)]; ok {
		return tab.device
	}
	return nil
}

func (s *edgeConnSession) handleDeviceState(ctx context.Context, frame mcpsrv.EdgeEnvelope) {
	frame.Origin = ""
	device := s.deviceFor(frame)
	if device == nil {
		return // mcp フレームと同じく、対応する device.up の無いものは無視する
	}
	if err := device.UpdateState(frame.State); err != nil {
		s.reply(ctx, mcpsrv.EdgeEnvelope{
			Type: mcpsrv.EdgeFrameError, Message: "device.state failed: " + err.Error(),
		})
	}
}

// isCurrent は、tab がまだ key のチャネルかを返す。置き換え、app.down、切断のあとは false。
func (s *edgeConnSession) isCurrent(key string, tab *edgeTabChannel) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.channels[key] == tab
}

// bringAppUp は 1 つの app.up を処理する。失敗したとき、または処理の間にタブが閉じたときは、
// このタブのバインドを残さない（残ると、死んだセッションがそのタブとして見え続ける）。
func (s *edgeConnSession) bringAppUp(
	ctx context.Context,
	frame mcpsrv.EdgeEnvelope,
	key string,
	tab *edgeTabChannel,
) {
	if !s.isCurrent(key, tab) {
		// 待っている間に置き換えられたか、閉じられた
		s.discardTab(key, tab)
		return
	}
	if tab.device != nil {
		// 接続したときの記録に、機種などを足す。
		s.refreshRecord(ctx, tab.device)
	}
	err := s.runAppUp(ctx, frame, tab)
	current := s.isCurrent(key, tab)
	if err == nil && current {
		return
	}
	if tab.device != nil {
		s.gateway.ReleaseDevice(context.WithoutCancel(ctx), s.bindings.Device, tab.device)
		if !current {
			// 切断の後始末が済んだあとに公開していると、その間の失効や device.down では一覧が消えて
			// いない。
			s.forgetIfStopped(context.WithoutCancel(ctx), tab.device)
		}
	} else {
		s.gateway.HandleAppDown(
			context.WithoutCancel(ctx), s.bindings.WebMCP, frame.Origin, frame.AppSession, s.connID,
		)
	}
	s.discardTab(key, tab)
	if err == nil || !current {
		return
	}
	slog.ErrorContext(ctx, "edge "+string(frame.Type)+" failed",
		slog.String("origin", frame.Origin), slog.Any("error", err))
	s.reply(ctx, mcpsrv.EdgeEnvelope{Type: mcpsrv.EdgeFrameError, Message: err.Error()})
}

// runAppUp runs HandleAppUp for one app.up frame and converts a panic into an
// error. The call runs on its own goroutine, outside middleware.Recover, so
// without this guard a panic raised while handling one tab's tools/list (an
// untrusted peer's input) would terminate the whole gateway process.
func (s *edgeConnSession) runAppUp(
	ctx context.Context,
	frame mcpsrv.EdgeEnvelope,
	tab *edgeTabChannel,
) (err error) {
	defer func() {
		if r := recover(); r != nil {
			slog.ErrorContext(ctx, "edge "+string(frame.Type)+" panicked",
				slog.String("origin", frame.Origin), slog.Any("panic", r),
				slog.String("stack", string(debug.Stack())))
			err = errors.New(string(frame.Type) + " failed: internal error")
		}
	}()
	if tab.device != nil {
		return s.gateway.HandleDeviceUp(ctx, s.bindings.Device, tab.device, s.sender, tab.ch)
	}
	return s.gateway.HandleAppUp(
		ctx,
		s.bindings.WebMCP,
		frame.Origin,
		frame.AppSession,
		s.connID,
		s.sender,
		tab.ch,
	)
}

func (s *edgeConnSession) handleAppDown(ctx context.Context, frame mcpsrv.EdgeEnvelope) {
	// デバイスセッションは origin の無いチャネルと DeviceOrigin のバインドを持つ。app.down で
	// 閉じると片方だけが残るので、app.up を受け付ける origin だけを扱う。
	if !s.gateway.IsKnownOrigin(frame.Origin) {
		return
	}
	key := bindingChanKey(frame.Origin, frame.AppSession)
	s.mu.Lock()
	if tab, ok := s.channels[key]; ok {
		delete(s.channels, key)
		s.closeTabLocked(tab)
	}
	s.mu.Unlock()

	s.gateway.HandleAppDown(ctx, s.bindings.WebMCP, frame.Origin, frame.AppSession, s.connID)
}

// routeMCPFrame sends under s.mu so it can never race with the close calls in
// closeTabLocked/closeAllChannelsLocked; a full buffer (by frame count
// for the tab, or by total bytes for the connection) drops the frame rather
// than blocking the read loop that every dispatch runs on.
func (s *edgeConnSession) routeMCPFrame(frame mcpsrv.EdgeEnvelope) {
	key := bindingChanKey(frame.Origin, frame.AppSession)
	s.mu.Lock()
	defer s.mu.Unlock()
	tab, ok := s.channels[key]
	if !ok {
		return // 対応する app.up の無い遅延/不正フレームは無視する
	}
	buffered := len(frame.Payload)
	for _, c := range s.channels {
		buffered += c.bufferedBytes()
	}
	s.pruneClosingLocked()
	for _, c := range s.closing {
		buffered += c.bufferedBytes()
	}
	if buffered > edgeMaxBufferedBytes || !tab.send(frame.Payload) {
		slog.Warn("dropping edge mcp frame: incoming buffer is full",
			slog.String("origin", frame.Origin), slog.String("appSession", frame.AppSession),
			slog.Int("bufferedBytes", buffered))
	}
}

// wsFrameSender adapts a *websocket.Conn to mcpsrv.EdgeFrameSender.
type wsFrameSender struct {
	conn *websocket.Conn
	// slot は、書き込みを 1 つずつにする。websocket のロックと違い、待っている間に ctx が
	// 終わっても接続に影響しない。
	slot chan struct{}
}

func newWSFrameSender(conn *websocket.Conn) *wsFrameSender {
	return &wsFrameSender{conn: conn, slot: make(chan struct{}, 1)}
}

// SendEdgeFrame は 1 フレームを書く。ctx が終われば、書き終わるのを待たずに戻る。
//
// 書き始めたフレームは、呼び出し元が戻ったあとも書き切る。websocket は、書き込みの途中で ctx が
// 取り消されると接続ごと閉じる。1 本の接続には複数のタブやセッションが載っているので、1 つの
// 呼び出しの取り消しやセッションの Close で、ほかまで切れてしまう。止まった相手は
// edgeWriteTimeout で切る。
func (s *wsFrameSender) SendEdgeFrame(ctx context.Context, frame mcpsrv.EdgeEnvelope) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case s.slot <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	done := make(chan error, 1)
	go func() {
		defer func() { <-s.slot }()
		done <- writeEdgeFrame(context.WithoutCancel(ctx), s.conn, frame)
	}()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// writeEdgeFrame は 1 フレームを書く。ctx が終わると接続ごと閉じる。
func writeEdgeFrame(ctx context.Context, conn *websocket.Conn, frame mcpsrv.EdgeEnvelope) error {
	ctx, cancel := context.WithTimeout(ctx, edgeWriteTimeout)
	defer cancel()
	frame.V = edgeProtocolVersion
	return wsjson.Write(ctx, conn, frame)
}
