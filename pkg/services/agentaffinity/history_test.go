package agentaffinity

import (
	"strings"
	"testing"

	domainedge "github.com/nonchan7720/manifold/pkg/domain/edge"
	"github.com/stretchr/testify/require"
)

func TestHistory_ReportsReturningAgents(t *testing.T) {
	h := NewHistory(newTestStore(t))
	alice := domainedge.IdentityKey("agents:alice")

	restarted, err := h.ProcessStarted(t.Context(), testServer, alice)
	require.NoError(t, err)
	require.False(t, restarted, "the first process of an agent is not a restart")

	require.NoError(t, h.ProcessStopped(t.Context(), testServer, alice))
	restarted, err = h.ProcessStarted(t.Context(), testServer, alice)
	require.NoError(t, err)
	require.True(t, restarted)

	// 別のエージェント・別のサーバーは独立
	restarted, err = h.ProcessStarted(t.Context(), testServer, "agents:bob")
	require.NoError(t, err)
	require.False(t, restarted)
	restarted, err = h.ProcessStarted(t.Context(), "other", alice)
	require.NoError(t, err)
	require.False(t, restarted)
}

func TestHistory_KeyDoesNotContainIdentity(t *testing.T) {
	key := historyKey(testServer, "header:secret-token")
	require.NotContains(t, key, "secret-token")
	require.True(t, strings.HasPrefix(key, historyKeyPrefix))
	require.NotEqual(t, ownerKey(testServer, "header:secret-token"),
		strings.Replace(key, historyKeyPrefix, ownerKeyPrefix, 1))
}
