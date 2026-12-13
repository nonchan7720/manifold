package mcpsrv

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonchan7720/manifold/pkg/config"
	domainedge "github.com/nonchan7720/manifold/pkg/domain/edge"
	"github.com/nonchan7720/manifold/pkg/services/agentaffinity"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/metric/noop"
)

// ErrProcessLimitReached は stdio バックエンドのプロセス数が上限に達していて、
// 新しいプロセスを起動できないことを示す。他のエージェントのプロセスを止めて
// 枠を空けることはしない（そのエージェントの状態を黙って失わせないため）。
var ErrProcessLimitReached = errors.New("stdio process limit reached")

// errSlotRetired は、取得したスロットがアイドル回収で引退済みだったことを示す。
// 呼び出し側はスロットを引き直す。
var errSlotRetired = errors.New("session slot retired")

// catalogSessionKey は agent スコープの stdio バックエンドで、/mcp/list の
// ツールカタログ（ListToolInfos）を問い合わせるためのセッションのキー。
// エージェントの identityKey は必ず ':' を含む（identity.encodeIdentityKey）ので
// 衝突しない。
const catalogSessionKey domainedge.IdentityKey = "manifold-catalog"

// processLimiter は同時に起動しておけるプロセス数を数えるセマフォ。
// 上限に達していれば待たずに失敗する。nil や max <= 0 は無制限。
type processLimiter struct {
	mu   sync.Mutex
	max  int
	used int
}

func newProcessLimiter(maxProcesses int) *processLimiter {
	if maxProcesses <= 0 {
		return nil
	}
	return &processLimiter{max: maxProcesses}
}

func (l *processLimiter) tryAcquire() bool {
	if l == nil {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.used >= l.max {
		return false
	}
	l.used++
	return true
}

func (l *processLimiter) release() {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.used > 0 {
		l.used--
	}
}

// stdioMetrics は stdio バックエンドのプロセス数のメトリクス。Pod あたりの
// プロセス数でオートスケールさせるために使う（docs/observability.md）。
type stdioMetrics struct {
	processes     metric.Int64UpDownCounter
	rejections    metric.Int64Counter
	starts        metric.Int64Counter
	startDuration metric.Float64Histogram
	stops         metric.Int64Counter
}

func newStdioMetrics(mp metric.MeterProvider) *stdioMetrics {
	meter := mp.Meter("github.com/nonchan7720/manifold/pkg/internal/mcpsrv")
	noopMeter := noop.NewMeterProvider().Meter("")
	processes, err := meter.Int64UpDownCounter(
		"manifold.stdio.processes",
		metric.WithUnit("{process}"),
		metric.WithDescription("running (or starting) stdio backend processes, by server"),
	)
	if err != nil {
		slog.Warn("failed to create metric", slog.String("metric", "manifold.stdio.processes"),
			slog.Any("error", err))
		processes, _ = noopMeter.Int64UpDownCounter("manifold.stdio.processes")
	}
	rejections, err := meter.Int64Counter(
		"manifold.stdio.process_rejections",
		metric.WithUnit("{process}"),
		metric.WithDescription(
			"stdio backend process starts rejected by a process limit, by server and limit",
		),
	)
	if err != nil {
		slog.Warn("failed to create metric",
			slog.String("metric", "manifold.stdio.process_rejections"), slog.Any("error", err))
		rejections, _ = noopMeter.Int64Counter("manifold.stdio.process_rejections")
	}
	starts, err := meter.Int64Counter(
		"manifold.stdio.process_starts",
		metric.WithUnit("{process}"),
		metric.WithDescription(
			"stdio backend process starts (launch and initialize), by server and result",
		),
	)
	if err != nil {
		slog.Warn("failed to create metric",
			slog.String("metric", "manifold.stdio.process_starts"), slog.Any("error", err))
		starts, _ = noopMeter.Int64Counter("manifold.stdio.process_starts")
	}
	startDuration, err := meter.Float64Histogram(
		"manifold.stdio.process_start_duration",
		metric.WithUnit("s"),
		metric.WithDescription(
			"time to launch and initialize a stdio backend process, by server and result",
		),
		metric.WithExplicitBucketBoundaries(0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60),
	)
	if err != nil {
		slog.Warn("failed to create metric",
			slog.String("metric", "manifold.stdio.process_start_duration"), slog.Any("error", err))
		startDuration, _ = noopMeter.Float64Histogram("manifold.stdio.process_start_duration")
	}
	stops, err := meter.Int64Counter(
		"manifold.stdio.process_stops",
		metric.WithUnit("{process}"),
		metric.WithDescription(
			"stdio backend processes stopped, by server and reason (idle, exited, shutdown)",
		),
	)
	if err != nil {
		slog.Warn("failed to create metric",
			slog.String("metric", "manifold.stdio.process_stops"), slog.Any("error", err))
		stops, _ = noopMeter.Int64Counter("manifold.stdio.process_stops")
	}
	return &stdioMetrics{
		processes:     processes,
		rejections:    rejections,
		starts:        starts,
		startDuration: startDuration,
		stops:         stops,
	}
}

// プロセスが止まった理由（manifold.stdio.process_stops の reason 属性とログ）。
const (
	// stopReasonIdle は idleTimeout によるアイドル回収。
	stopReasonIdle = "idle"
	// stopReasonExited はプロセスが自分で終了した（異常終了を含む）か、
	// セッションが使えなくなった。
	stopReasonExited = "exited"
	// stopReasonShutdown はゲートウェイ（クライアント）の停止。
	stopReasonShutdown = "shutdown"
)

// stdioLimitLabel は rejections の limit 属性の値。
const (
	stdioLimitServer  = "server"
	stdioLimitGateway = "gateway"
)

// acquireProcess は stdio バックエンドのプロセスを 1 つ起動してよいかを、
// サーバー単位（session.maxProcesses）とゲートウェイ全体
// （gateway.stdio.maxProcesses）の上限で判定し、枠を確保する。返す release は
// プロセスが終わったときに 1 回だけ呼ぶ（2 回目以降は何もしない）。stdio 以外は
// プロセスを持たないので、上限も数えない。
func (c *MCPBackendClient) acquireProcess(ctx context.Context) (func(), error) {
	if c.cfg.Transport != config.MCPTransportStdio {
		return func() {}, nil
	}
	attrs := metric.WithAttributes(attribute.String("server", c.name))
	reject := func(limit string, limitMax int) (func(), error) {
		if c.metrics != nil {
			c.metrics.rejections.Add(ctx, 1, metric.WithAttributes(
				attribute.String("server", c.name), attribute.String("limit", limit)))
		}
		slog.WarnContext(ctx, "stdio backend process limit reached",
			slog.String("backend", c.name), slog.String("limit", limit), slog.Int("max", limitMax))
		return nil, fmt.Errorf("backend %s: %w (%s limit: %d)",
			c.name, ErrProcessLimitReached, limit, limitMax)
	}
	if !c.serverLimit.tryAcquire() {
		return reject(stdioLimitServer, c.serverLimit.max)
	}
	if !c.gatewayLimit.tryAcquire() {
		c.serverLimit.release()
		return reject(stdioLimitGateway, c.gatewayLimit.max)
	}
	if c.metrics != nil {
		c.metrics.processes.Add(ctx, 1, attrs)
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			c.gatewayLimit.release()
			c.serverLimit.release()
			if c.metrics != nil {
				// プロセスの終了はリクエストと無関係に起こるので、ctx の
				// キャンセルに影響されないよう切り離す。
				c.metrics.processes.Add(context.WithoutCancel(ctx), -1, attrs)
			}
		})
	}, nil
}

// connectAttempt は進行中の接続試行を待機者と共有するためのもの。
// err は done がクローズされた後にのみ読んでよい。
type connectAttempt struct {
	done chan struct{}
	err  error
}

// sessionSlot は stdio バックエンドの 1 本の長寿命セッション（= 1 プロセス）を
// 保持する。shared スコープではクライアントに 1 つ、agent スコープでは
// エージェントの identityKey ごとに 1 つ持つ。
//
// 接続は遅延方式で、同時呼び出しは最初の 1 つ（リーダー）だけが接続を試行し、
// 他は結果を待つ。接続失敗時は次のリクエストでリトライできる。
// ゼロ値のまま使える（MCPBackendClient.shared）。
type sessionSlot struct {
	mu      sync.Mutex
	session *mcp.ClientSession
	// release はプロセスの停止の後始末（枠の返却・メトリクス・履歴）。引数は
	// 止まった理由。session と同じ寿命で、呼ぶのは 1 回だけ。
	release    func(reason string)
	connecting *connectAttempt // 進行中の接続試行。なければ nil
	// retired はアイドル回収またはクライアントの Close で引退したこと。
	// 引退したスロットは二度と接続しない。
	retired bool
	// inflight は処理中の呼び出し数。0 のときだけアイドル回収の対象になる。
	inflight int
	// lastUsed は最後に呼び出しが終わった（または接続した）時刻。
	lastUsed time.Time
	// agentKey はこのスロットのエージェント。shared スコープとツールカタログの
	// スロットでは空。
	agentKey domainedge.IdentityKey
	// restarted は、前にプロセスを持っていたエージェントに新しいプロセスを
	// 起動し、それをまだ tools/call で知らせていないこと（session.notifyRestart）。
	restarted bool

	// waiting は進行中の接続試行を待っている呼び出し数。
	// テストが待機者の合流を決定的に検知するために参照する。
	waiting atomic.Int32
}

// acquire はセッションを保証し、処理中の呼び出しとして数えた上で返す。
// 呼び出し側は使い終わったら done を呼ぶ。待機は ctx を尊重するため、
// バックエンド障害時でも呼び出し元の期限を超えてブロックしない。
func (s *sessionSlot) acquire(
	ctx context.Context, c *MCPBackendClient,
) (_ *mcp.ClientSession, done func(), _ error) {
	for {
		if c.isClosed() {
			return nil, nil, fmt.Errorf("backend %s: client closed", c.name)
		}
		s.mu.Lock()
		switch {
		case s.retired:
			s.mu.Unlock()
			return nil, nil, errSlotRetired
		case s.session != nil:
			session := s.session
			s.inflight++
			s.mu.Unlock()
			return session, s.doneFunc(), nil
		case s.connecting != nil:
			att := s.connecting
			s.mu.Unlock()
			s.waiting.Add(1)
			select {
			case <-att.done:
				s.waiting.Add(-1)
			case <-ctx.Done():
				s.waiting.Add(-1)
				return nil, nil, fmt.Errorf("backend %s: wait for connect: %w", c.name, ctx.Err())
			}
			if att.err != nil {
				// リーダーの ctx 起因の失敗はこの呼び出しの成否を意味しないので、
				// 自分の ctx で試行し直す。それ以外の失敗は共有して即座に返す
				// （待機者が順番に同じ失敗を繰り返さないため）。
				if errors.Is(att.err, context.Canceled) ||
					errors.Is(att.err, context.DeadlineExceeded) {
					continue
				}
				return nil, nil, att.err
			}
			continue
		default:
			att := &connectAttempt{done: make(chan struct{})}
			s.connecting = att
			s.mu.Unlock()
			if err := s.leadConnect(ctx, c, att); err != nil {
				return nil, nil, err
			}
			continue
		}
	}
}

func (s *sessionSlot) doneFunc() func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			s.inflight--
			s.lastUsed = time.Now()
			s.mu.Unlock()
		})
	}
}

// leadConnect はリーダーとして接続試行を実行し、結果を待機者へ公開する。
// ロックを保持せずにプロセスの起動や I/O を行うため、Close や待機者を
// ブロックしない。
func (s *sessionSlot) leadConnect(
	ctx context.Context, c *MCPBackendClient, att *connectAttempt,
) error {
	var session *mcp.ClientSession
	release, err := c.acquireProcess(ctx)
	if errors.Is(err, ErrProcessLimitReached) {
		// この Pod ではエージェントのプロセスを起動できない。複数レプリカでは
		// 持ち主を手放し、次のリクエストを空きのある Pod が受けられるようにする。
		agentaffinity.ReleaseOwnership(ctx)
	}
	if err == nil {
		started := time.Now()
		session, err = c.connect(ctx)
		c.recordStart(ctx, s.agentKey, started, err)
		if err != nil {
			release()
			err = fmt.Errorf("backend %s: connect: %w", c.name, err)
		}
	}
	var stop func(reason string)
	restarted := false
	if err == nil {
		stop = c.stopFunc(ctx, s.agentKey, release)
		restarted = c.recordHistoryStart(ctx, s.agentKey)
	}

	// ロック順は c.mu → s.mu（reapIdleAgentsOnce）なので、s.mu を取る前に読む。
	// この後に Close が割り込んでも、Close は closed を立ててからスロットを
	// retire するので、採用したセッションは retire が閉じる。
	closed := c.isClosed()
	adopted := false
	s.mu.Lock()
	s.connecting = nil
	if err == nil {
		if s.retired || closed {
			// 接続中に Close / 回収された場合はこのセッションを採用せず破棄する。
			err = fmt.Errorf("backend %s: client closed", c.name)
		} else {
			s.session = session
			s.release = stop
			s.lastUsed = time.Now()
			s.restarted = restarted && c.cfg.Session.NotifyRestartOrDefault()
			adopted = true
		}
	}
	s.mu.Unlock()

	if adopted {
		go s.watch(c, session)
	} else if session != nil {
		session.Close()
		stop(stopReasonShutdown)
	}
	att.err = err
	close(att.done)
	return err
}

// takeRestarted は、プロセスの作り直しをまだ知らせていなければ true を返し、
// 知らせたことにする（知らせるのは 1 回だけ）。
func (s *sessionSlot) takeRestarted() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	restarted := s.restarted
	s.restarted = false
	return restarted
}

// watch はセッション（プロセス）の終了を待ち、終了したらスロットから外して
// プロセスの枠を返す。プロセスが自分で落ちた場合も、次の呼び出しを待たずに
// プロセス数のメトリクスと上限に反映するため。
func (s *sessionSlot) watch(c *MCPBackendClient, session *mcp.ClientSession) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("panic while watching stdio backend session",
				slog.String("backend", c.name), slog.Any("panic", r),
				slog.String("stack", string(debug.Stack())))
			s.invalidate(session)
		}
	}()
	_ = session.Wait()
	s.invalidate(session)
}

// invalidate は session がまだこのスロットの現在のセッションであれば破棄し、
// 次の呼び出しで再接続させる。既に別のセッションへ入れ替わっている場合は
// 何もしない。
func (s *sessionSlot) invalidate(session *mcp.ClientSession) {
	s.mu.Lock()
	if s.session != session {
		s.mu.Unlock()
		return
	}
	release := s.release
	s.session = nil
	s.release = nil
	s.mu.Unlock()
	session.Close()
	if release != nil {
		release(stopReasonExited)
	}
}

// retire はスロットを引退させ、保持しているセッションを閉じる関数を返す
// （プロセスの終了を待つことがあるため、呼び出し側がロックの外で呼ぶ）。
func (s *sessionSlot) retire(reason string) (closeFn func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.retireLocked(reason)
}

// retireLocked は s.mu を保持した状態で retire する。
func (s *sessionSlot) retireLocked(reason string) (closeFn func()) {
	s.retired = true
	session, release := s.session, s.release
	s.session, s.release = nil, nil
	return func() {
		if session != nil {
			session.Close()
		}
		if release != nil {
			release(reason)
		}
	}
}

// retireIfIdle は、処理中の呼び出しも進行中の接続も無く、最後の利用から
// idle 以上経っていればスロットを引退させ、セッションを閉じる関数を返す。
// 判定と引退は同じロックの中で行う（間に呼び出しが入って、使用中の
// セッションを閉じないようにするため）。
func (s *sessionSlot) retireIfIdle(now time.Time, idle time.Duration) (closeFn func(), ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inflight > 0 || s.connecting != nil || now.Sub(s.lastUsed) < idle {
		return nil, false
	}
	return s.retireLocked(stopReasonIdle), true
}

// agentSessions は agent スコープの stdio バックエンドのスロットを、
// エージェントの identityKey ごとに持つ。
type agentSessions struct {
	slots map[domainedge.IdentityKey]*sessionSlot
	stop  chan struct{}
	done  chan struct{}
}

// agentReapInterval はアイドル回収の間隔を idle から決める。テストでは
// MCPBackendClient.reapInterval で上書きする。
func agentReapInterval(idle time.Duration) time.Duration {
	return min(max(idle/2, time.Second), 30*time.Second)
}

// agentSlot は key のスロットを返す（無ければ作る）。Close 済みなら nil。
// 初めてスロットを作るときにアイドル回収のゴルーチンを始める。
func (c *MCPBackendClient) agentSlot(key domainedge.IdentityKey) *sessionSlot {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	if c.agents == nil {
		c.agents = &agentSessions{
			slots: map[domainedge.IdentityKey]*sessionSlot{},
			stop:  make(chan struct{}),
			done:  make(chan struct{}),
		}
		go c.reapIdleAgents(c.agents)
	}
	slot, ok := c.agents.slots[key]
	if !ok {
		slot = &sessionSlot{lastUsed: time.Now()}
		if key != catalogSessionKey {
			slot.agentKey = key
		}
		c.agents.slots[key] = slot
	}
	return slot
}

// reapIdleAgents は session.idleTimeout の間使われていないエージェントの
// プロセスを定期的に終了する。Close で止まる。
func (c *MCPBackendClient) reapIdleAgents(agents *agentSessions) {
	defer close(agents.done)
	idle := c.cfg.Session.IdleTimeoutOrDefault()
	interval := c.reapInterval
	if interval <= 0 {
		interval = agentReapInterval(idle)
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-agents.stop:
			return
		case now := <-ticker.C:
			c.reapIdleAgentsOnce(agents, now, idle)
		}
	}
}

// reapIdleAgentsOnce は 1 回分のアイドル回収。panic してもゲートウェイを
// 落とさず、次の周期で続ける。
func (c *MCPBackendClient) reapIdleAgentsOnce(
	agents *agentSessions, now time.Time, idle time.Duration,
) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("panic while reaping idle stdio backend sessions",
				slog.String("backend", c.name), slog.Any("panic", r),
				slog.String("stack", string(debug.Stack())))
		}
	}()
	var closers []func()
	c.mu.Lock()
	for key, slot := range agents.slots {
		if closeFn, ok := slot.retireIfIdle(now, idle); ok {
			delete(agents.slots, key)
			closers = append(closers, closeFn)
		}
	}
	c.mu.Unlock()
	closeConcurrently(closers)
	if len(closers) > 0 {
		slog.Debug("reaped idle stdio backend sessions",
			slog.String("backend", c.name), slog.Int("count", len(closers)))
	}
}

// closeAgents は全エージェントのプロセスを終了し、アイドル回収を止める。
// c.closed を立てた後に呼ぶ（以降スロットは作られない）。
func (c *MCPBackendClient) closeAgents() {
	c.mu.Lock()
	agents := c.agents
	// 2 回目の Close で stop を二重にクローズしないよう外す。closed が立って
	// いるので、以降 agentSlot が作り直すことはない。
	c.agents = nil
	var closers []func()
	if agents != nil {
		for key, slot := range agents.slots {
			closers = append(closers, slot.retire(stopReasonShutdown))
			delete(agents.slots, key)
		}
	}
	c.mu.Unlock()
	if agents != nil {
		close(agents.stop)
		<-agents.done
	}
	closeConcurrently(closers)
}

// persistentSlot は stdio の呼び出し ctx に対応するスロットを返す。shared
// スコープはクライアント共有のスロット、agent スコープは ctx の identityKey
// （mcpAuthMiddleware が載せる）のスロット。forCatalog はエージェントに
// 紐づかないツールカタログ用のスロットを使う。
func (c *MCPBackendClient) persistentSlot(
	ctx context.Context, forCatalog bool,
) (*sessionSlot, error) {
	if !c.agentScoped() {
		return &c.shared, nil
	}
	key := catalogSessionKey
	if !forCatalog {
		var ok bool
		key, ok = domainedge.IdentityKeyFromContext(ctx)
		if !ok || key == "" {
			// mcpAuthMiddleware が必ず解決するので、ここに来るのは配線の不具合。
			// 別のエージェントのプロセスへ混ぜないよう、推測せずに拒否する。
			return nil, fmt.Errorf("backend %s: agent identity is not resolved", c.name)
		}
	}
	slot := c.agentSlot(key)
	if slot == nil {
		return nil, fmt.Errorf("backend %s: client closed", c.name)
	}
	return slot, nil
}

// withPersistentSession は fn を stdio の長寿命セッションで実行する。
// セッション失効時は破棄して次の呼び出しで再接続させる。
func (c *MCPBackendClient) withPersistentSession(
	ctx context.Context, forCatalog bool, fn func(*mcp.ClientSession) error,
) error {
	return c.withPersistentSessionNotice(ctx, forCatalog, false, fn)
}

// errAgentProcessRestarted は、エージェントのプロセスが作り直され、前の状態が
// 失われたことを tools/call で知らせるためのもの（呼び出しは実行していない）。
var errAgentProcessRestarted = errors.New("agent process restarted")

// withPersistentSessionNotice は withPersistentSession に、プロセスの作り直しの
// 通知を足したもの。notice が true で、スロットに知らせていない作り直しが
// あれば、fn を実行せずに errAgentProcessRestarted を返す。
func (c *MCPBackendClient) withPersistentSessionNotice(
	ctx context.Context, forCatalog, notice bool, fn func(*mcp.ClientSession) error,
) error {
	for {
		slot, err := c.persistentSlot(ctx, forCatalog)
		if err != nil {
			return err
		}
		session, done, err := slot.acquire(ctx, c)
		if errors.Is(err, errSlotRetired) {
			// アイドル回収と競合した。新しいスロットを引き直す。
			continue
		}
		if err != nil {
			return err
		}
		if notice && slot.takeRestarted() {
			done()
			return errAgentProcessRestarted
		}
		err = func() error {
			defer done()
			return fn(session)
		}()
		if isDeadSessionError(err) {
			slot.invalidate(session)
		}
		return err
	}
}

// agentScoped は、このクライアントがエージェントごとにプロセスを起動する
// （session.scope: agent）かどうかを返す。
func (c *MCPBackendClient) agentScoped() bool {
	return c.cfg.IsAgentScopedStdio()
}

func (c *MCPBackendClient) isClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

// StdioAgentHistory は、エージェントが前に stdio バックエンドのプロセスを
// 持っていたかを、レプリカをまたいで覚える（agentaffinity.History）。
// プロセスの作り直しで状態が失われたことをエージェントに知らせるために使う。
type StdioAgentHistory interface {
	// ProcessStarted はプロセスを起動したことを記録し、前にも起動していたかを返す。
	ProcessStarted(ctx context.Context, server string, key domainedge.IdentityKey) (bool, error)
	// ProcessStopped はプロセスが止まったことを記録する（保持期間を延ばす）。
	ProcessStopped(ctx context.Context, server string, key domainedge.IdentityKey) error
}

// historyTimeout は履歴の読み書きの上限。ストアが遅くても呼び出しを長く
// 止めない（失敗しても通知が出ないだけ）。
const historyTimeout = 2 * time.Second

// recordHistoryStart はエージェントのプロセスの起動を履歴に記録し、作り直しか
// （前の状態が失われたか）を返す。履歴が無い・読めない場合は false。
func (c *MCPBackendClient) recordHistoryStart(
	ctx context.Context, key domainedge.IdentityKey,
) bool {
	if c.history == nil || key == "" {
		return false
	}
	hctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), historyTimeout)
	defer cancel()
	restarted, err := c.history.ProcessStarted(hctx, c.name, key)
	if err != nil {
		slog.WarnContext(ctx, "failed to record stdio agent process start",
			slog.String("backend", c.name), slog.String("error", err.Error()))
		return false
	}
	return restarted
}

// recordStart はプロセスの起動（起動と initialize）の結果をメトリクスとログに残す。
func (c *MCPBackendClient) recordStart(
	ctx context.Context, key domainedge.IdentityKey, started time.Time, err error,
) {
	elapsed := time.Since(started)
	result := "ok"
	if err != nil {
		result = "error"
	}
	if c.metrics != nil {
		attrs := metric.WithAttributes(
			attribute.String("server", c.name), attribute.String("result", result))
		c.metrics.starts.Add(context.WithoutCancel(ctx), 1, attrs)
		c.metrics.startDuration.Record(context.WithoutCancel(ctx), elapsed.Seconds(), attrs)
	}
	attrs := []any{
		slog.String("backend", c.name),
		slog.Duration("duration", elapsed),
	}
	if key != "" {
		attrs = append(attrs, slog.String("agent", agentLogID(key)))
	}
	if err != nil {
		slog.WarnContext(ctx, "failed to start stdio backend process",
			append(attrs, slog.String("error", err.Error()))...)
		return
	}
	slog.InfoContext(ctx, "started stdio backend process", attrs...)
}

// stopFunc は、プロセスが止まったときの後始末（枠の返却・メトリクス・ログ・
// 履歴）をする関数を返す。2 回目以降は何もしない。
func (c *MCPBackendClient) stopFunc(
	ctx context.Context, key domainedge.IdentityKey, release func(),
) func(reason string) {
	// プロセスの停止はリクエストと無関係に起こるので、ctx のキャンセルや
	// 期限に影響されないよう切り離す（トレースの関連づけだけ残す）。
	ctx = context.WithoutCancel(ctx)
	started := time.Now()
	var once sync.Once
	return func(reason string) {
		once.Do(func() {
			release()
			if c.metrics != nil {
				c.metrics.stops.Add(ctx, 1, metric.WithAttributes(
					attribute.String("server", c.name), attribute.String("reason", reason)))
			}
			attrs := []any{
				slog.String("backend", c.name),
				slog.String("reason", reason),
				slog.Duration("lifetime", time.Since(started)),
			}
			if key == "" {
				slog.InfoContext(ctx, "stopped stdio backend process", attrs...)
				return
			}
			slog.InfoContext(ctx, "stopped stdio backend process",
				append(attrs, slog.String("agent", agentLogID(key)))...)
			if c.history != nil {
				hctx, cancel := context.WithTimeout(ctx, historyTimeout)
				defer cancel()
				if err := c.history.ProcessStopped(hctx, c.name, key); err != nil {
					slog.WarnContext(ctx, "failed to record stdio agent process stop",
						slog.String("backend", c.name), slog.String("error", err.Error()))
				}
			}
		})
	}
}

// agentLogID はログでエージェントを見分けるための識別子。identityKey は
// 秘匿値（ヘッダーの値など）を含みうるので、SHA-256 の先頭だけを出す。
func agentLogID(key domainedge.IdentityKey) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:6])
}
