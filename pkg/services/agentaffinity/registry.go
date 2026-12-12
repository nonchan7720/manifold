// Package agentaffinity keeps each agent of an agent-scoped stdio backend
// (mcpServers.<name>.session.scope: agent) on the one gateway replica that
// runs its backend process, across replicas.
//
// The process lives in one pod's memory, so a request that reaches another
// pod is forwarded to the owner pod (Forwarder) instead of starting a second
// process there. Ownership is recorded in the shared store (Registry):
//
//   - owner record: (server, identityKey) → the owner pod. Claimed with SetNX
//     by the first pod that sees the agent, and kept alive by the owner on every
//     request it serves (lease).
//   - pod record: each pod's liveness, refreshed by a heartbeat and deleted when
//     shutdown starts. A pod whose record is gone (or names another URL) is
//     dead, and its agents are taken over (CompareAndDelete + SetNX), so
//     requests are never sent to a pod IP that may have been reused.
package agentaffinity

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"

	"github.com/n-creativesystem/go-packages/lib/trace"
	domainedge "github.com/nonchan7720/manifold/pkg/domain/edge"
	"github.com/nonchan7720/manifold/pkg/infrastructure/store"
)

const (
	ownerKeyPrefix = "stdio:owner:"
	podKeyPrefix   = "stdio:pod:"

	// DefaultPodTTL is how long a pod record lives without a heartbeat. A
	// crashed pod's agents are taken over at most this long after it died.
	DefaultPodTTL = 15 * time.Second

	// resolveAttempts bounds Resolve's claim/takeover retries under contention.
	resolveAttempts = 4
)

// ErrUnsettled is returned by Resolve when the owner could not be settled
// within resolveAttempts (constant contention on the same agent).
var ErrUnsettled = errors.New("agentaffinity: owner could not be settled")

// Peer identifies one gateway replica: a random Instance per process, and
// the URL other replicas reach it at (gateway.stdio.advertiseURL).
type Peer struct {
	Instance string `json:"i"`
	URL      string `json:"u"`
}

// Registry records which pod owns each agent's process, in the shared store.
type Registry struct {
	store  store.Client
	self   Peer
	podTTL time.Duration

	stopOnce sync.Once
	stop     chan struct{}
	done     chan struct{}
}

// NewRegistry returns a Registry for self. Start must be called before use.
func NewRegistry(s store.Client, self Peer) *Registry {
	return &Registry{
		store:  s,
		self:   self,
		podTTL: DefaultPodTTL,
		stop:   make(chan struct{}),
		done:   make(chan struct{}),
	}
}

// Self returns this replica's Peer.
func (r *Registry) Self() Peer { return r.self }

// ownerKey is the store key of the owner record. identityKey can carry a
// credential (an unhashed header value), so the key is a SHA-256 hash, never
// the identityKey itself (see secretStoreKey in pkg/interfaces/http).
func ownerKey(server string, identityKey domainedge.IdentityKey) string {
	sum := sha256.Sum256([]byte(server + "\x00" + string(identityKey)))
	return ownerKeyPrefix + hex.EncodeToString(sum[:])
}

func podKey(instance string) string {
	return podKeyPrefix + instance
}

// Start publishes this pod's liveness and keeps refreshing it until Stop.
// The first publish happens before Start returns, so other pods can forward
// to this pod as soon as it owns an agent.
func (r *Registry) Start(ctx context.Context) error {
	if err := r.heartbeat(ctx); err != nil {
		return fmt.Errorf("agentaffinity: publish pod record: %w", err)
	}
	go r.heartbeatLoop(context.WithoutCancel(ctx))
	return nil
}

func (r *Registry) heartbeat(ctx context.Context) error {
	return r.store.Set(ctx, podKey(r.self.Instance), r.self.URL, r.podTTL)
}

func (r *Registry) heartbeatLoop(ctx context.Context) {
	defer close(r.done)
	ticker := time.NewTicker(r.podTTL / 3)
	defer ticker.Stop()
	for {
		select {
		case <-r.stop:
			return
		case <-ticker.C:
			r.heartbeatOnce(ctx)
		}
	}
}

// heartbeatOnce refreshes the pod record. A panic or a store error must not
// take the gateway down: the next tick tries again.
func (r *Registry) heartbeatOnce(ctx context.Context) {
	defer func() {
		if rec := recover(); rec != nil {
			slog.ErrorContext(ctx, "panic in stdio affinity heartbeat",
				slog.Any("panic", rec), slog.String("stack", string(debug.Stack())))
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, r.podTTL/3)
	defer cancel()
	if err := r.heartbeat(ctx); err != nil {
		slog.WarnContext(ctx, "failed to refresh stdio affinity pod record",
			slog.String("error", err.Error()))
	}
}

// Stop stops the heartbeat and deletes this pod's record, so other pods take
// over its agents right away instead of after the record expires. Call it
// when shutdown starts. Safe to call more than once.
func (r *Registry) Stop(ctx context.Context) {
	r.stopOnce.Do(func() {
		close(r.stop)
		<-r.done
		if _, err := r.store.CompareAndDelete(
			ctx,
			podKey(r.self.Instance),
			r.self.URL,
		); err != nil {
			slog.WarnContext(ctx, "failed to delete stdio affinity pod record",
				slog.String("error", err.Error()))
		}
	})
}

// Resolve returns the pod that owns the agent's process for server, claiming
// it for this pod when nobody (alive) does. self reports whether that is this
// pod. lease is how long the owner record lives without a request.
func (r *Registry) Resolve(
	ctx context.Context,
	server string,
	identityKey domainedge.IdentityKey,
	lease time.Duration,
) (_ Peer, self bool, rErr error) {
	ctx = trace.StartSpan(ctx, "agentaffinity/Registry/Resolve")
	defer func() { trace.EndSpan(ctx, rErr) }()

	key := ownerKey(server, identityKey)
	selfValue, err := json.Marshal(r.self)
	if err != nil {
		return Peer{}, false, err
	}
	for range resolveAttempts {
		raw, err := r.store.Get(ctx, key)
		if errors.Is(err, store.ErrNotFound) {
			won, err := r.store.SetNX(ctx, key, string(selfValue), lease)
			if err != nil {
				return Peer{}, false, err
			}
			if won {
				return r.self, true, nil
			}
			continue // 別の Pod が先に取った。その Pod を読み直す。
		}
		if err != nil {
			return Peer{}, false, err
		}

		var owner Peer
		if json.Unmarshal([]byte(raw), &owner) == nil && owner == r.self {
			// リースを延ばす。直前に期限切れになっていたら、次の周回で取り直す。
			if err := r.store.Expire(ctx, key, lease); err != nil {
				if errors.Is(err, store.ErrNotFound) {
					continue
				}
				return Peer{}, false, err
			}
			return r.self, true, nil
		}
		alive, err := r.alive(ctx, owner)
		if err != nil {
			return Peer{}, false, err
		}
		if alive {
			return owner, false, nil
		}
		// 持ち主の Pod は死んでいる（壊れた値も含む）。値が変わっていなければ
		// 消してから取り直す。同時に引き継ごうとした Pod とは SetNX で決着する。
		if _, err := r.store.CompareAndDelete(ctx, key, raw); err != nil {
			return Peer{}, false, err
		}
	}
	return Peer{}, false, ErrUnsettled
}

// alive reports whether owner's pod record still names owner's URL. A missing
// record (crashed or shut down) or one naming another URL means the owner
// is gone.
func (r *Registry) alive(ctx context.Context, owner Peer) (bool, error) {
	if owner.Instance == "" || owner.URL == "" {
		return false, nil
	}
	url, err := r.store.Get(ctx, podKey(owner.Instance))
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return url == owner.URL, nil
}

// Touch keeps this pod's ownership of the agent alive for a request another
// pod forwarded here: claims the record when it is gone, and extends the
// lease when it names this pod. A record naming another pod is left alone.
func (r *Registry) Touch(
	ctx context.Context, server string, identityKey domainedge.IdentityKey, lease time.Duration,
) error {
	key := ownerKey(server, identityKey)
	selfValue, err := json.Marshal(r.self)
	if err != nil {
		return err
	}
	won, err := r.store.SetNX(ctx, key, string(selfValue), lease)
	if err != nil || won {
		return err
	}
	raw, err := r.store.Get(ctx, key)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		return err
	}
	if raw != string(selfValue) {
		return nil
	}
	if err := r.store.Expire(ctx, key, lease); err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	return nil
}
