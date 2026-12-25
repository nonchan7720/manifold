// Package upgrade は、直前のリリースと手元のコードのゲートウェイを両方動かし、アップグレードで
// 壊れるものが無いかを確かめる。run.sh がバイナリを作って実行する。
package upgrade

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// release は、比べる 2 つのバージョンのどちらか。
type release struct {
	name   string
	binary string
}

// releases は、比べる 2 つのバージョンを返す。run.sh を通さない `go test ./...` では飛ばす。
func releases(t *testing.T) (baseline, current release) {
	t.Helper()
	baseline = release{"baseline", os.Getenv("MANIFOLD_BASELINE_BIN")}
	current = release{"current", os.Getenv("MANIFOLD_BIN")}
	if baseline.binary == "" || current.binary == "" || baselineVersion() == "" {
		t.Skip("run tests/upgrade/run.sh")
	}
	return baseline, current
}

// baselineVersion は、直前のリリースのタグ（v1.2.3）。
func baselineVersion() string { return os.Getenv("MANIFOLD_BASELINE_VERSION") }

// gatewayProcess は、起動したゲートウェイ。
type gatewayProcess struct {
	url    string
	cmd    *exec.Cmd
	exited chan struct{}
}

// startGateway は、config を設定ファイルにしてゲートウェイを起動し、要求を受けられるまで待つ。
// config の {{port}} は、待ち受けるポートに置き換える。dir は作業ディレクトリ（SQLite のファイルの置き場）。
func startGateway(t *testing.T, r release, dir, config string, env ...string) *gatewayProcess {
	t.Helper()
	port := unusedPort(t)
	name := fmt.Sprintf("%s-%d.yaml", r.name, port)
	config = strings.ReplaceAll(config, "{{port}}", strconv.Itoa(port))
	require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(config), 0o600))
	return startProcess(t, port, "/readyz", env, dir, r.binary, "gateway", "-c", name)
}

// startProcess は、port で待ち受けるプログラムを起動し、readyPath が 200 を返すまで待つ。
func startProcess(
	t *testing.T, port int, readyPath string, env []string, dir, binary string, args ...string,
) *gatewayProcess {
	t.Helper()
	name := filepath.Base(binary)
	logPath := filepath.Join(dir, fmt.Sprintf("%s-%d.log", name, port))
	log, err := os.Create(logPath)
	require.NoError(t, err)

	cmd := exec.CommandContext(t.Context(), binary, args...)
	cmd.Dir = dir
	cmd.Env = append(releaseEnv(), env...)
	cmd.Stdout, cmd.Stderr = log, log
	require.NoError(t, cmd.Start())

	g := &gatewayProcess{
		url: fmt.Sprintf("http://127.0.0.1:%d", port), cmd: cmd, exited: make(chan struct{}),
	}
	go func() {
		defer close(g.exited)
		_ = cmd.Wait()
		_ = log.Close()
	}()
	t.Cleanup(func() {
		// 後片付けでは、グレースフルシャットダウン（数秒待つ）を待たない。
		_ = cmd.Process.Kill()
		<-g.exited
		if t.Failed() {
			output, _ := os.ReadFile(logPath)
			t.Logf("log of %s:\n%s", name, tail(string(output), 60))
		}
	})

	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-g.exited:
			t.Fatalf("%s exited while starting", name)
		case <-time.After(50 * time.Millisecond):
		}
		if resp, err := http.Get(g.url + readyPath); err == nil { //nolint:noctx
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return g
			}
		}
	}
	t.Fatalf("%s did not become ready", name)
	return nil
}

// stop はゲートウェイを終了させ、終わるまで待つ。
func (g *gatewayProcess) stop() {
	_ = g.cmd.Process.Signal(syscall.SIGTERM)
	<-g.exited
}

// releaseEnv は、公式の Docker イメージと同じ条件にした環境変数。CI などのテスト用の変数を消すので、
// ゲートウェイは本番と同じ HTTP クライアントを使う。
func releaseEnv() []string {
	env := []string{"SKIP_SECURE_CLIENT=true"}
	for _, kv := range os.Environ() {
		switch name, _, _ := strings.Cut(kv, "="); name {
		case "CI", "TEST", "LOCAL", "SKIP_SECURE_CLIENT":
		default:
			env = append(env, kv)
		}
	}
	return env
}

func unusedPort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0") //nolint:noctx
	require.NoError(t, err)
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port
}

func tail(s string, lines int) string {
	all := strings.Split(strings.TrimRight(s, "\n"), "\n")
	return strings.Join(all[max(0, len(all)-lines):], "\n")
}

// reply は、ゲートウェイの応答のうち、利用者から見える部分。
type reply struct {
	status int
	header http.Header
	body   string
}

// String は、毎回変わるヘッダーを除いた、比べるための形。
func (r reply) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "status: %d\n", r.status)
	for _, name := range []string{
		"Content-Type", "Cache-Control", "Location", "Www-Authenticate",
		"Access-Control-Allow-Origin", "Access-Control-Allow-Methods",
		"Access-Control-Allow-Headers", "Access-Control-Allow-Credentials",
	} {
		if v := r.header.Get(name); v != "" {
			fmt.Fprintf(&b, "%s: %s\n", name, v)
		}
	}
	b.WriteString(indentJSON(r.body))
	return b.String()
}

// indentJSON は、JSON をキーの順にそろえて改行する。JSON でなければそのまま返す。
func indentJSON(s string) string {
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		return s
	}
	out, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return s
	}
	return string(out)
}

// send は要求を送る。リダイレクトは追わない。
func send(t *testing.T, method, url string, header http.Header, body string) reply {
	t.Helper()
	r, err := trySend(t.Context(), method, url, header, body)
	require.NoError(t, err)
	return r
}

func trySend(
	ctx context.Context, method, url string, header http.Header, body string,
) (reply, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, strings.NewReader(body))
	if err != nil {
		return reply{}, err
	}
	if header != nil {
		req.Header = header
	}
	client := http.Client{
		Timeout: 60 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return reply{}, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return reply{}, err
	}
	return reply{resp.StatusCode, resp.Header, string(data)}, nil
}

// mcpCall は、MCP の 1 回の呼び出し。
type mcpCall struct {
	server   string
	method   string
	params   map[string]any
	token    string // 空なら Authorization を送らない
	protocol string // 空なら 2025-06-18
	// newConnection は、要求ごとに接続し直す。
	newConnection bool
}

// callMCP は initialize から始めて call を送り、その応答（initialize が失敗したら、その応答）を返す。
// SDK のクライアントは応答を解釈して違いを隠すので、使わない。
func callMCP(t *testing.T, g *gatewayProcess, call mcpCall) reply {
	t.Helper()
	r, err := tryCallMCP(t.Context(), g, call)
	require.NoError(t, err)
	return r
}

func tryCallMCP(ctx context.Context, g *gatewayProcess, call mcpCall) (reply, error) {
	protocol := call.protocol
	if protocol == "" {
		protocol = "2025-06-18"
	}
	header := http.Header{
		"Accept":       {"application/json, text/event-stream"},
		"Content-Type": {"application/json"},
	}
	header.Set("MCP-Protocol-Version", protocol)
	if call.token != "" {
		header.Set("Authorization", "Bearer "+call.token)
	}
	if call.newConnection {
		header.Set("Connection", "close")
	}
	post := func(message map[string]any) (reply, error) {
		message["jsonrpc"] = "2.0"
		body, err := json.Marshal(message)
		if err != nil {
			return reply{}, err
		}
		r, err := trySend(
			ctx, http.MethodPost, g.url+"/mcp/"+call.server, header.Clone(), string(body),
		)
		if strings.HasPrefix(r.header.Get("Content-Type"), "text/event-stream") {
			r.body = responseEvent(r.body)
		}
		return r, err
	}

	initialized, err := post(
		map[string]any{"id": 1, "method": "initialize", "params": map[string]any{
			"protocolVersion": protocol,
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "upgrade-test", "version": "1"},
		}},
	)
	if err != nil || initialized.status != http.StatusOK || call.method == "initialize" {
		return initialized, err
	}
	if session := initialized.header.Get("Mcp-Session-Id"); session != "" {
		header.Set("Mcp-Session-Id", session)
	}
	if r, err := post(map[string]any{"method": "notifications/initialized"}); err != nil {
		return r, err
	}
	params := call.params
	if params == nil {
		params = map[string]any{}
	}
	return post(map[string]any{"id": 2, "method": call.method, "params": params})
}

// responseEvent は、SSE の本文から JSON-RPC の応答を取り出す。
func responseEvent(stream string) string {
	scanner := bufio.NewScanner(strings.NewReader(stream))
	scanner.Buffer(nil, len(stream)+1)
	for scanner.Scan() {
		data, ok := bytes.CutPrefix(scanner.Bytes(), []byte("data:"))
		if !ok {
			continue
		}
		var message struct {
			ID *int `json:"id"`
		}
		if json.Unmarshal(data, &message) == nil && message.ID != nil {
			return string(bytes.TrimSpace(data))
		}
	}
	return stream
}
