package mcpsrv

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/stretchr/testify/require"
)

// processRunning は pid のプロセスが動いているか（存在し、ゾンビでない）を返す。
func processRunning(pid int) bool {
	stat, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return false
	}
	// "pid (comm) S ..." の S が状態。comm に空白や括弧が入りうるので最後の ')' の後を見る。
	rest := string(stat[strings.LastIndexByte(string(stat), ')')+1:])
	fields := strings.Fields(rest)
	return len(fields) > 0 && fields[0] != "Z"
}

func (c *stdioTestClient) spawnChild(t *testing.T, agent string) int {
	t.Helper()
	res, err := c.CallTool(agentCtx(t, agent), "spawn", json.RawMessage(`{}`))
	require.NoError(t, err)
	pid, err := strconv.Atoi(stdioResultText(t, res))
	require.NoError(t, err)
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	require.True(t, processRunning(pid))
	return pid
}

func TestMCPBackendClient_Close_TerminatesChildProcesses(t *testing.T) {
	for _, scope := range []config.StdioSessionScope{
		config.StdioSessionScopeShared, config.StdioSessionScopeAgent,
	} {
		t.Run(string(scope), func(t *testing.T) {
			c := newAgentStdioTestClient(t, &config.StdioSession{Scope: scope})
			pid := c.spawnChild(t, "a")

			c.Close()
			require.Eventually(t, func() bool { return !processRunning(pid) },
				10*time.Second, 50*time.Millisecond,
				"a child of the stdio backend must not outlive it")
		})
	}
}

func TestMCPBackendClient_AgentScope_ReapTerminatesChildProcesses(t *testing.T) {
	c := newAgentStdioTestClient(t, &config.StdioSession{IdleTimeout: 100 * time.Millisecond})
	c.reapInterval = 10 * time.Millisecond
	pid := c.spawnChild(t, "a")

	require.Eventually(t, func() bool { return !processRunning(pid) },
		10*time.Second, 50*time.Millisecond, "reaping must stop the whole process tree")
}

func TestMCPBackendClient_AgentScope_PrivateTempDirPerProcess(t *testing.T) {
	c := newAgentStdioTestClient(t, nil)
	tmpdir := func(agent string) string {
		res, err := c.CallTool(agentCtx(t, agent), "tmpdir", json.RawMessage(`{}`))
		require.NoError(t, err)
		return stdioResultText(t, res)
	}
	a, b := tmpdir("a"), tmpdir("b")
	require.NotEqual(t, a, b)
	require.NotEqual(t, filepath.Clean(os.TempDir()), filepath.Clean(a))
	require.FileExists(t, filepath.Join(a, "state"))
	require.FileExists(t, filepath.Join(b, "state"))

	c.Close()
	require.NoDirExists(t, a)
	require.NoDirExists(t, b)
}

func TestMCPBackendClient_SharedScope_KeepsTempDir(t *testing.T) {
	c := newAgentStdioTestClient(t, &config.StdioSession{Scope: config.StdioSessionScopeShared})
	res, err := c.CallTool(agentCtx(t, "a"), "tmpdir", json.RawMessage(`{}`))
	require.NoError(t, err)
	dir := stdioResultText(t, res)
	t.Cleanup(func() { _ = os.Remove(filepath.Join(dir, "state")) })
	require.Equal(t, filepath.Clean(os.TempDir()), filepath.Clean(dir))
}
