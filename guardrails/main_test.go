package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestMain は、環境変数があるときだけ、テストの代わりにコマンド本体として動く。
func TestMain(m *testing.M) {
	if os.Getenv("MANIFOLD_GUARDRAIL_TEST_MAIN") != "" {
		os.Exit(mainExitCode())
	}
	os.Exit(m.Run())
}

// 1 回目のシグナルでは処理中の検査を待ち、2 回目ではすぐに終了する。
func TestMain_SecondSignalStopsWaiting(t *testing.T) {
	checking := make(chan struct{})
	release := make(chan struct{})
	downstream := httptest.NewServer(http.HandlerFunc(
		func(http.ResponseWriter, *http.Request) {
			close(checking)
			<-release
		}))
	defer downstream.Close()
	defer close(release)

	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := l.Addr().(*net.TCPAddr).Port
	require.NoError(t, l.Close())

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "file", "--host", "127.0.0.1",
		"--port", strconv.Itoa(port), "--downstream-url", downstream.URL)
	cmd.Env = append(os.Environ(), "MANIFOLD_GUARDRAIL_TEST_MAIN=1")
	stderr, err := cmd.StderrPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	defer func() { _ = cmd.Process.Kill() }()
	logs := bufio.NewReader(stderr)
	waitLog := func(want string) {
		t.Helper()
		for {
			line, err := logs.ReadString('\n')
			require.NoError(t, err)
			if strings.Contains(line, want) {
				return
			}
		}
	}

	waitLog("file guardrail listening")
	go func() {
		url := fmt.Sprintf("http://127.0.0.1:%d/beta/litellm_basic_guardrail_api", port)
		for ctx.Err() == nil {
			resp, err := http.Post(url, "application/json", //nolint:noctx // 子プロセスの終了で終わる。
				strings.NewReader(`{"texts":["a"],"input_type":"request"}`))
			if err == nil {
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
				return
			}
			select {
			case <-checking:
				return
			case <-time.After(10 * time.Millisecond):
			}
		}
	}()
	select {
	case <-checking:
	case <-ctx.Done():
		t.Fatal("the check did not reach the downstream guardrail")
	}

	require.NoError(t, cmd.Process.Signal(syscall.SIGTERM))
	waitLog("shutting down")
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	select {
	case <-exited:
		t.Fatal("the process did not wait for the check in progress")
	case <-time.After(300 * time.Millisecond):
	}
	require.NoError(t, cmd.Process.Signal(syscall.SIGTERM))
	select {
	case <-exited:
	case <-time.After(10 * time.Second):
		t.Fatal("the second signal did not stop the process")
	}
	status, ok := cmd.ProcessState.Sys().(syscall.WaitStatus)
	require.True(t, ok)
	require.Equal(t, syscall.SIGTERM, status.Signal())
}
