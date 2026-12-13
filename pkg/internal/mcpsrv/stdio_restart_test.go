package mcpsrv

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/nonchan7720/manifold/pkg/infrastructure/memory"
	"github.com/nonchan7720/manifold/pkg/infrastructure/store"
	"github.com/nonchan7720/manifold/pkg/services/agentaffinity"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

func newHistoryStore(t *testing.T) store.Client {
	t.Helper()
	s, err := memory.NewClient(t.Context())
	require.NoError(t, err)
	return s
}

func withHistory(s store.Client) stdioTestClientOption {
	return func(c *MCPBackendClient) { c.history = agentaffinity.NewHistory(s) }
}

// attrSum は name のメトリクスのうち、属性 key が value のデータポイントの合計を返す。
func (c *stdioTestClient) attrSum(t *testing.T, name, key, value string) int64 {
	t.Helper()
	var rm metricdata.ResourceMetrics
	require.NoError(t, c.reader.Collect(t.Context(), &rm))
	var total int64
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != name {
				continue
			}
			d, ok := m.Data.(metricdata.Sum[int64])
			require.True(t, ok)
			for _, dp := range d.DataPoints {
				if v, ok := dp.Attributes.Value(attribute.Key(key)); ok && v.AsString() == value {
					total += dp.Value
				}
			}
		}
	}
	return total
}

func (c *stdioTestClient) callIncrement(t *testing.T, agent string) *mcp.CallToolResult {
	t.Helper()
	res, err := c.CallTool(agentCtx(t, agent), "increment", json.RawMessage(`{}`))
	require.NoError(t, err)
	return res
}

func requireRestartNotice(t *testing.T, res *mcp.CallToolResult) {
	t.Helper()
	require.True(t, res.IsError)
	require.Len(t, res.Content, 1)
	tc, ok := res.Content[0].(*mcp.TextContent)
	require.True(t, ok)
	require.Equal(t, agentProcessRestartedMessage, tc.Text)
}

func TestMCPBackendClient_AgentScope_NotifiesRestartAfterIdle(t *testing.T) {
	c := newAgentStdioTestClient(t, &config.StdioSession{IdleTimeout: 100 * time.Millisecond},
		withHistory(newHistoryStore(t)))
	c.reapInterval = 10 * time.Millisecond

	// 初めてのエージェントには知らせない
	require.Equal(t, "1", c.increment(t, agentCtx(t, "a")))
	require.Equal(t, "2", c.increment(t, agentCtx(t, "a")))
	require.Eventually(t, func() bool { return c.processes(t) == 0 },
		5*time.Second, 10*time.Millisecond)

	// 戻ってきたエージェントは、ツールの一覧では知らせず、最初の tools/call で
	// 一度だけ知らせる（その呼び出しは実行しない）
	_, err := c.ListTools(agentCtx(t, "a"), &mcp.ListToolsParams{})
	require.NoError(t, err)
	requireRestartNotice(t, c.callIncrement(t, "a"))
	require.Equal(t, "1", c.increment(t, agentCtx(t, "a")),
		"the notified call must not have run on the new process")
	require.Equal(t, "2", c.increment(t, agentCtx(t, "a")))

	require.Equal(t, int64(2), c.attrSum(t, "manifold.stdio.process_starts", "result", "ok"))
	require.Equal(t, int64(1), c.attrSum(t, "manifold.stdio.process_stops", "reason", "idle"))
}

func TestMCPBackendClient_AgentScope_NotifiesRestartOnAnotherPod(t *testing.T) {
	shared := newHistoryStore(t)
	podA := newAgentStdioTestClient(t, nil, withHistory(shared))
	podB := newAgentStdioTestClient(t, nil, withHistory(shared))

	require.Equal(t, "1", podA.increment(t, agentCtx(t, "a")))
	// pod-a が入れ替わり、エージェントは pod-b で新しいプロセスを持つ
	podA.Close()
	require.Equal(
		t,
		int64(1),
		podA.attrSum(t, "manifold.stdio.process_stops", "reason", "shutdown"),
	)
	requireRestartNotice(t, podB.callIncrement(t, "a"))
	require.Equal(t, "1", podB.increment(t, agentCtx(t, "a")))
	// 他のエージェントには関係しない
	require.Equal(t, "1", podB.increment(t, agentCtx(t, "b")))
}

func TestMCPBackendClient_AgentScope_NotifiesRestartAfterExit(t *testing.T) {
	c := newAgentStdioTestClient(t, nil, withHistory(newHistoryStore(t)))

	require.Equal(t, "1", c.increment(t, agentCtx(t, "a")))
	_, err := c.CallTool(agentCtx(t, "a"), "exit", json.RawMessage(`{}`))
	require.Error(t, err)
	require.Eventually(t, func() bool { return c.processes(t) == 0 },
		5*time.Second, 10*time.Millisecond)
	require.Equal(t, int64(1), c.attrSum(t, "manifold.stdio.process_stops", "reason", "exited"))
	requireRestartNotice(t, c.callIncrement(t, "a"))
	require.Equal(t, "1", c.increment(t, agentCtx(t, "a")))
}

func TestMCPBackendClient_AgentScope_NotifyRestartDisabled(t *testing.T) {
	c := newAgentStdioTestClient(t, &config.StdioSession{
		IdleTimeout:   100 * time.Millisecond,
		NotifyRestart: new(false),
	}, withHistory(newHistoryStore(t)))
	c.reapInterval = 10 * time.Millisecond

	require.Equal(t, "1", c.increment(t, agentCtx(t, "a")))
	require.Eventually(t, func() bool { return c.processes(t) == 0 },
		5*time.Second, 10*time.Millisecond)
	require.Equal(t, "1", c.increment(t, agentCtx(t, "a")))
}

func TestMCPBackendClient_SharedScope_DoesNotNotifyRestart(t *testing.T) {
	s := newHistoryStore(t)
	c := newAgentStdioTestClient(t, &config.StdioSession{Scope: config.StdioSessionScopeShared},
		withHistory(s))
	require.Equal(t, "1", c.increment(t, agentCtx(t, "a")))
	c.Close()

	c2 := newAgentStdioTestClient(t, &config.StdioSession{Scope: config.StdioSessionScopeShared},
		withHistory(s))
	require.Equal(t, "1", c2.increment(t, agentCtx(t, "a")))
}
