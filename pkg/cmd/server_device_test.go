package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/nonchan7720/manifold/pkg/util"
	"github.com/stretchr/testify/require"
)

// 起動したゲートウェイで、デバイスの失効とイベントの監査が配線されていることを確かめる。
func TestRunGatewayServer_Device_UnpairDisconnectsAndEventsAreAudited(t *testing.T) {
	t.Setenv("TEST", "true")
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })
	auditPath := filepath.Join(t.TempDir(), "audit.jsonl")
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := listener.Addr().(*net.TCPAddr).Port //nolint:forcetypeassert
	require.NoError(t, listener.Close())
	withGlobalConfig(t, &config.Config{
		Gateway: config.Gateway{
			Port:               port,
			MaxRequestBodySize: 1 << 20,
			// http.Server.Shutdown は、要求がまだ来ていない接続を 5 秒ほど使用中とみなす。
			Shutdown: config.ShutdownConfig{DrainDelay: -1, Timeout: 15 * time.Second},
			Edge: config.EdgeConfig{
				Pairing: config.PairingConfig{Type: config.PairingTypeStatic},
			},
		},
		Memory: &config.MemoryConfig{Enabled: true},
		Audit:  config.AuditConfig{Enabled: true, Output: auditPath},
		MCPServer: config.Servers{"phone": {
			Name: "phone", Description: "d",
			Transport: config.MCPTransportReverse, Provider: config.ReverseProviderDevice,
		}},
	})

	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	stopped := make(chan error, 1)
	go func() { stopped <- runGatewayServer(ctx, util.NewURLRedactor()) }()
	host := fmt.Sprintf("127.0.0.1:%d", port)
	post := func(path, body string) (status int, response []byte) {
		req, err := http.NewRequestWithContext(
			t.Context(), http.MethodPost, "http://"+host+path, strings.NewReader(body))
		require.NoError(t, err)
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close() //nolint:errcheck
		response, err = io.ReadAll(resp.Body)
		require.NoError(t, err)
		return resp.StatusCode, response
	}
	require.Eventually(t, func() bool {
		conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", host)
		if err != nil {
			return len(stopped) > 0 // 起動に失敗していれば、待たずに下で落とす
		}
		return conn.Close() == nil
	}, 20*time.Second, 20*time.Millisecond)
	select {
	case err := <-stopped:
		require.Fail(t, "the gateway stopped before listening", "%v", err)
	default:
	}

	agent, err := mcp.NewClient(&mcp.Implementation{Name: "agent", Version: "0.0.1"}, nil).Connect(
		t.Context(), &mcp.StreamableClientTransport{Endpoint: "http://" + host + "/mcp/phone"}, nil)
	require.NoError(t, err)
	defer agent.Close() //nolint:errcheck
	result, err := agent.CallTool(t.Context(), &mcp.CallToolParams{Name: "create_pairing_code"})
	require.NoError(t, err)
	text, ok := result.Content[0].(*mcp.TextContent)
	require.True(t, ok)
	code, _, ok := strings.Cut(strings.TrimPrefix(text.Text, "Pairing code: "), " ")
	require.True(t, ok)
	var paired struct{ Token, DeviceID string }
	status, response := post("/edge/pair", `{"code":"`+code+`"}`)
	require.Equal(t, http.StatusOK, status)
	require.NoError(t, json.Unmarshal(response, &paired))

	conn, _, err := websocket.Dial(t.Context(), "ws://"+host+"/edge/ws", nil) //nolint:bodyclose
	require.NoError(t, err)
	defer conn.CloseNow() //nolint:errcheck
	for _, frame := range []map[string]any{
		{"type": "auth", "token": paired.Token},
		{"type": "device.up", "deviceId": paired.DeviceID, "appSession": "s1"},
		{"type": "mcp", "appSession": "s1", "payload": map[string]any{
			"jsonrpc": "2.0", "method": "notifications/device/event",
			"params": map[string]any{"type": "test.event"},
		}},
		{"type": "ping"},
	} {
		require.NoError(t, wsjson.Write(t.Context(), conn, frame))
	}
	readCtx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	read := func() (kind string, err error) {
		var frame struct{ Type string }
		err = wsjson.Read(readCtx, conn, &frame)
		return frame.Type, err
	}
	for kind := ""; kind != "pong"; { // ここまでのフレームは処理済み
		kind, err = read()
		require.NoError(t, err)
	}

	status, _ = post("/edge/unpair", `{"token":"`+paired.Token+`"}`)
	require.Equal(t, http.StatusNoContent, status)
	for err == nil {
		_, err = read()
	}
	// 1 分ごとの確かめ直しを待たずに切れる。
	require.Equal(t, websocket.StatusCode(4401), websocket.CloseStatus(err), "%v", err)

	stop()
	select {
	case err := <-stopped:
		require.NoError(t, err)
	case <-time.After(20 * time.Second):
		require.Fail(t, "the gateway did not stop")
	}
	audit, err := os.ReadFile(auditPath)
	require.NoError(t, err)
	require.Contains(t, string(audit), `"type":"test.event","device":"`+paired.DeviceID+`"`)
}
