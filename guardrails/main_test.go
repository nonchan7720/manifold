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
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// 1 回目のシグナルでは処理中の検査を待ち、2 回目ではすぐに終了する。
func TestMainExitCode_SecondSignalStopsWaiting(t *testing.T) {
	// 自分自身を子プロセスとして起動する。子は、環境変数で渡した引数でコマンド本体を動かす。
	const argsEnv = "MANIFOLD_GUARDRAIL_TEST_ARGS"
	if args := os.Getenv(argsEnv); args != "" {
		os.Args = append(os.Args[:1], strings.Split(args, " ")...)
		os.Exit(mainExitCode())
	}

	child := "^" + t.Name() + "$"
	for _, tc := range []struct {
		name string
		// wait は、1 回目のシグナルの後、終了待ちに入ったのを確かめてから 2 回目を送るか。
		wait bool
	}{
		{"while waiting", true},
		{"back to back", false},
	} {
		t.Run(tc.name, func(t *testing.T) { testSecondSignal(t, child, argsEnv, tc.wait) })
	}
}

func testSecondSignal(t *testing.T, child, argsEnv string, wait bool) {
	t.Helper()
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
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run", child)
	cmd.Env = append(os.Environ(), fmt.Sprintf(
		"%s=file --host 127.0.0.1 --port %d --downstream-url %s", argsEnv, port, downstream.URL,
	))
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
	if wait {
		waitLog("shutting down")
	} else {
		// 同じシグナルを続けて送ると、OS が 1 つにまとめることがあるので、別のものを送る。
		require.NoError(t, cmd.Process.Signal(syscall.SIGINT))
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	if wait {
		select {
		case <-exited:
			t.Fatal("the process did not wait for the check in progress")
		case <-time.After(300 * time.Millisecond):
		}
		require.NoError(t, cmd.Process.Signal(syscall.SIGTERM))
	}
	select {
	case <-exited:
	case <-time.After(10 * time.Second):
		t.Fatal("the second signal did not stop the process")
	}
	require.Equal(t, 1, cmd.ProcessState.ExitCode())
}
