package agentaffinity

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"

	domainedge "github.com/nonchan7720/manifold/pkg/domain/edge"
	"github.com/nonchan7720/manifold/pkg/infrastructure/store"
)

const (
	historyKeyPrefix = "stdio:agent:"

	// DefaultHistoryRetention is how long History remembers that an agent had
	// a process after it last started or stopped one. An agent returning
	// within it is told that its previous process (and its state) is gone; one
	// returning later is treated as new.
	DefaultHistoryRetention = 7 * 24 * time.Hour
)

// History remembers, in the store shared by every replica, which agents had
// a stdio backend process, so a new process for a returning agent (after
// idleness, a crash or a pod replacement, on any pod) is known to have lost
// the previous state.
type History struct {
	store     store.Client
	retention time.Duration
}

// NewHistory returns a History kept in s for DefaultHistoryRetention.
func NewHistory(s store.Client) *History {
	return &History{store: s, retention: DefaultHistoryRetention}
}

// historyKey is the store key of the agent's history. identityKey can carry a
// credential, so the key is a SHA-256 hash, never the identityKey itself.
func historyKey(server string, identityKey domainedge.IdentityKey) string {
	sum := sha256.Sum256([]byte("history\x00" + server + "\x00" + string(identityKey)))
	return historyKeyPrefix + hex.EncodeToString(sum[:])
}

// ProcessStarted records that a process was started for the agent, and
// reports whether the agent had one before (within the retention).
func (h *History) ProcessStarted(
	ctx context.Context, server string, identityKey domainedge.IdentityKey,
) (restarted bool, _ error) {
	key := historyKey(server, identityKey)
	won, err := h.store.SetNX(ctx, key, "1", h.retention)
	if err != nil || won {
		return false, err
	}
	if err := h.store.Expire(ctx, key, h.retention); err != nil &&
		!errors.Is(err, store.ErrNotFound) {
		return true, err
	}
	return true, nil
}

// ProcessStopped extends the retention from the time the agent's process
// stopped, so an agent that used one process for longer than the retention is
// still recognized when it returns.
func (h *History) ProcessStopped(
	ctx context.Context, server string, identityKey domainedge.IdentityKey,
) error {
	return h.store.Set(ctx, historyKey(server, identityKey), "1", h.retention)
}
