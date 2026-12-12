package agentaffinity

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	domainedge "github.com/nonchan7720/manifold/pkg/domain/edge"
	"github.com/nonchan7720/manifold/pkg/infrastructure/memory"
	"github.com/nonchan7720/manifold/pkg/infrastructure/store"
	"github.com/stretchr/testify/require"
)

const (
	testServer = "browser"
	testLease  = time.Minute
)

func newTestStore(t *testing.T) store.Client {
	t.Helper()
	s, err := memory.NewClient(t.Context())
	require.NoError(t, err)
	return s
}

func newStartedRegistry(t *testing.T, s store.Client, instance, url string) *Registry {
	t.Helper()
	r := NewRegistry(s, Peer{Instance: instance, URL: url})
	require.NoError(t, r.Start(t.Context()))
	t.Cleanup(func() { r.Stop(context.Background()) })
	return r
}

func TestRegistry_FirstPodClaimsAndOthersFollow(t *testing.T) {
	s := newTestStore(t)
	a := newStartedRegistry(t, s, "pod-a", "http://10.0.0.1:8081")
	b := newStartedRegistry(t, s, "pod-b", "http://10.0.0.2:8081")
	agent := domainedge.IdentityKey("agents:alice")

	owner, self, err := a.Resolve(t.Context(), testServer, agent, testLease)
	require.NoError(t, err)
	require.True(t, self)
	require.Equal(t, a.Self(), owner)

	owner, self, err = b.Resolve(t.Context(), testServer, agent, testLease)
	require.NoError(t, err)
	require.False(t, self)
	require.Equal(t, a.Self(), owner)

	// 別のエージェント、別のサーバーは独立
	owner, self, err = b.Resolve(t.Context(), testServer, "agents:bob", testLease)
	require.NoError(t, err)
	require.True(t, self)
	require.Equal(t, b.Self(), owner)
	_, self, err = b.Resolve(t.Context(), "other", agent, testLease)
	require.NoError(t, err)
	require.True(t, self)
}

func TestRegistry_TakesOverFromStoppedPod(t *testing.T) {
	s := newTestStore(t)
	a := newStartedRegistry(t, s, "pod-a", "http://10.0.0.1:8081")
	b := newStartedRegistry(t, s, "pod-b", "http://10.0.0.2:8081")
	agent := domainedge.IdentityKey("agents:alice")

	_, self, err := a.Resolve(t.Context(), testServer, agent, testLease)
	require.NoError(t, err)
	require.True(t, self)

	// シャットダウンが始まった Pod のエージェントは、すぐに引き継ぐ
	a.Stop(t.Context())
	owner, self, err := b.Resolve(t.Context(), testServer, agent, testLease)
	require.NoError(t, err)
	require.True(t, self)
	require.Equal(t, b.Self(), owner)
}

func TestRegistry_DoesNotForwardToReusedPodIP(t *testing.T) {
	s := newTestStore(t)
	a := newStartedRegistry(t, s, "pod-a", "http://10.0.0.1:8081")
	b := newStartedRegistry(t, s, "pod-b", "http://10.0.0.2:8081")
	agent := domainedge.IdentityKey("agents:alice")

	_, _, err := a.Resolve(t.Context(), testServer, agent, testLease)
	require.NoError(t, err)
	// pod-a が落ちて記録が切れ、同じ IP を別の Pod（pod-c）が使い始めた
	a.Stop(t.Context())
	newStartedRegistry(t, s, "pod-c", "http://10.0.0.1:8081")

	owner, self, err := b.Resolve(t.Context(), testServer, agent, testLease)
	require.NoError(t, err)
	require.True(t, self, "an owner whose instance is gone must be taken over, not reached by IP")
	require.Equal(t, b.Self(), owner)
}

func TestRegistry_ConcurrentClaimsSettleOnOneOwner(t *testing.T) {
	s := newTestStore(t)
	const pods = 8
	registries := make([]*Registry, pods)
	for i := range pods {
		registries[i] = newStartedRegistry(t, s,
			"pod-"+string(rune('a'+i)), "http://10.0.0."+string(rune('1'+i))+":8081")
	}
	agent := domainedge.IdentityKey("agents:alice")

	owners := make([]Peer, pods)
	var wg sync.WaitGroup
	for i, r := range registries {
		wg.Go(func() {
			owner, _, err := r.Resolve(t.Context(), testServer, agent, testLease)
			require.NoError(t, err)
			owners[i] = owner
		})
	}
	wg.Wait()
	for _, owner := range owners {
		require.Equal(t, owners[0], owner, "every pod must agree on one owner")
	}
}

func TestRegistry_OwnerKeyDoesNotContainIdentity(t *testing.T) {
	key := ownerKey(testServer, "agents:secret-api-key")
	require.True(t, strings.HasPrefix(key, ownerKeyPrefix))
	require.NotContains(t, key, "secret-api-key")
	require.NotEqual(t, key, ownerKey("other", "agents:secret-api-key"))
}

func TestRegistry_Touch(t *testing.T) {
	s := newTestStore(t)
	a := newStartedRegistry(t, s, "pod-a", "http://10.0.0.1:8081")
	b := newStartedRegistry(t, s, "pod-b", "http://10.0.0.2:8081")
	agent := domainedge.IdentityKey("agents:alice")

	// 記録が無ければ自分が取る
	require.NoError(t, a.Touch(t.Context(), testServer, agent, testLease))
	owner, _, err := b.Resolve(t.Context(), testServer, agent, testLease)
	require.NoError(t, err)
	require.Equal(t, a.Self(), owner)

	// 他の Pod の記録は書き換えない
	require.NoError(t, b.Touch(t.Context(), testServer, agent, testLease))
	owner, _, err = b.Resolve(t.Context(), testServer, agent, testLease)
	require.NoError(t, err)
	require.Equal(t, a.Self(), owner)
}

func TestRegistry_StopIsIdempotent(t *testing.T) {
	r := newStartedRegistry(t, newTestStore(t), "pod-a", "http://10.0.0.1:8081")
	r.Stop(t.Context())
	require.NotPanics(t, func() { r.Stop(t.Context()) })
}
