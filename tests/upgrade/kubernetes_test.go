package upgrade

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestKubernetes は、複数レプリカのゲートウェイを直前のリリースから手元のコードへローリングアップデートし、
// ロールバックする間も、利用者の要求が 1 件も失敗しないことを確かめる。kubernetes.sh が作ったクラスタで
// 動かす。
func TestKubernetes(t *testing.T) {
	g := &gatewayProcess{url: os.Getenv("MANIFOLD_KUBERNETES_URL")}
	if g.url == "" {
		t.Skip("run tests/upgrade/kubernetes.sh")
	}
	// Pod からは、k3d が用意する名前でテストのプロセスに接続する。
	upstream := newFakeUpstreamAt(t, "0.0.0.0", "host.k3d.internal")
	t.Cleanup(func() {
		if !t.Failed() {
			return
		}
		for _, args := range []string{
			"get pods -o wide", "get events", "logs -l app=manifold --tail 15 --prefix",
		} {
			cmd := exec.CommandContext(
				context.WithoutCancel(t.Context()),
				"kubectl",
				strings.Fields(args)...)
			out, _ := cmd.CombinedOutput()
			t.Logf("kubectl %s:\n%s", args, tail(string(out), 45))
		}
	})

	manifests, err := os.ReadFile("kubernetes.yaml")
	require.NoError(t, err)
	applySpecs(t, backendSpec)
	manifest := strings.NewReplacer(
		"{{image}}",
		os.Getenv("MANIFOLD_BASELINE_IMAGE"),
		"{{upstream}}",
		upstream.url,
		"{{gateway}}",
		g.url,
	).Replace(string(manifests))
	// ゲートウェイは起動時に Redis に接続できないと終了するので、先に Redis を動かす。
	kubectl(t, manifest, "apply", "-l", "app=redis", "-f", "-")
	waitForRollout(t, "redis")
	kubectl(t, manifest, "apply", "-f", "-")
	waitForRollout(t, "manifold")
	// Pod の準備ができてから、Service の経路がノードに反映されるまで、少し間がある。
	require.Eventually(t, func() bool {
		r, err := trySend(t.Context(), http.MethodGet, g.url+"/healthz", nil, "")
		return err == nil && r.status == http.StatusOK
	}, 30*time.Second, 200*time.Millisecond)

	login := func() *oauthLogin {
		l := newOAuthLogin("explicit")
		l.upstream = upstream
		require.Equal(t, "ok", firstFailure(
			l.register(t, g), l.start(t, g), l.callback(t, g), l.redeem(t, g), l.call(t, g),
		))
		return l
	}
	checkSpecs := func() {
		t.Helper()
		// 読めない spec のサーバーは、ツールが 0 件になるだけで、ゲートウェイは動く。
		require.Contains(t, listTools(t, g, "openapi"), "getitem")
		require.Empty(t, listTools(t, g, "forbidden"))
	}

	before := login()
	checkSpecs()
	stop := startClients(t, g, before.accessToken)

	kubectl(
		t,
		"",
		"set",
		"image",
		"deployment/manifold",
		"manifold="+os.Getenv("MANIFOLD_CURRENT_IMAGE"),
	)
	waitForRollout(t, "manifold")
	checkSpecs()
	// どのレプリカも、再起動せずに ConfigMap の変更を読み直す。
	applySpecs(t, strings.ReplaceAll(backendSpec, `"getCSV"`, `"getRenamedCSV"`))
	requireAllReplicas(t, func() bool {
		tools := listTools(t, g, "openapi")
		return slices.Contains(tools, "getrenamedcsv") && !slices.Contains(tools, "getcsv")
	})
	applySpecs(t, backendSpec)
	requireAllReplicas(
		t,
		func() bool { return slices.Contains(listTools(t, g, "openapi"), "getcsv") },
	)
	require.Equal(t, "ok", before.call(t, g))
	after := login()

	kubectl(t, "", "rollout", "undo", "deployment/manifold")
	waitForRollout(t, "manifold")
	checkSpecs()
	require.Equal(t, "ok", firstFailure(before.refresh(t, g), before.call(t, g)))
	require.Equal(t, "ok", firstFailure(after.call(t, g), after.refresh(t, g), after.call(t, g)))

	stop()
}

func kubectl(t *testing.T, stdin string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "kubectl", args...)
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "kubectl %s: %s", strings.Join(args, " "), out)
	return string(out)
}

// waitForRollout は、新しい Pod がそろい、古い Pod が終わるまで待つ。
func waitForRollout(t *testing.T, deployment string) {
	t.Helper()
	kubectl(t, "", "rollout", "status", "deployment/"+deployment, "--timeout", "120s")
	require.Eventually(t, func() bool {
		pods := kubectl(t, "", "get", "pods", "-l", "app="+deployment,
			"-o", "jsonpath={.items[*].metadata.deletionTimestamp}")
		return pods == ""
	}, time.Minute, 500*time.Millisecond)
}

// applySpecs は、OpenAPI の spec を ConfigMap に置く。baseURL は設定で上書きするので、servers は使わない。
func applySpecs(t *testing.T, spec string) {
	t.Helper()
	for _, name := range []string{"specs", "forbidden-specs"} {
		manifest, err := json.Marshal(map[string]any{
			"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": name},
			"data": map[string]any{
				"openapi.json": strings.ReplaceAll(spec, "{{url}}", "http://unused.invalid"),
			},
		})
		require.NoError(t, err)
		kubectl(t, string(manifest), "apply", "-f", "-")
	}
}

func listTools(t *testing.T, g *gatewayProcess, server string) []string {
	t.Helper()
	answer := callMCP(t, g, mcpCall{
		server: server, method: "tools/list", token: "caller", newConnection: true,
	})
	var body struct {
		Result struct{ Tools []struct{ Name string } }
	}
	require.Equal(t, http.StatusOK, answer.status, answer.body)
	require.NoError(t, json.Unmarshal([]byte(answer.body), &body), answer.body)
	// 失敗した応答を、ツールが 0 件の一覧と取り違えない。
	require.NotNil(t, body.Result.Tools, answer.body)
	names := make([]string, 0, len(body.Result.Tools))
	for _, tool := range body.Result.Tools {
		names = append(names, tool.Name)
	}
	return names
}

// toolSucceeded は、ツールの呼び出しが成功し、結果に want を含むかを返す。エラーの応答も HTTP のステータスは
// 200 で、本文にはツールの名前が入る。
func toolSucceeded(answer reply, want string) bool {
	var body struct {
		Error  json.RawMessage
		Result *struct {
			IsError bool
			Content json.RawMessage
		}
	}
	return answer.status == http.StatusOK && json.Unmarshal([]byte(answer.body), &body) == nil &&
		body.Error == nil && body.Result != nil && !body.Result.IsError &&
		strings.Contains(string(body.Result.Content), want)
}

// requireAllReplicas は、check が続けて成功するまで待つ。要求はレプリカに無作為に振り分けられるので、
// 3 つのうち 1 つだけが失敗する状態を見逃す確率は、(2/3)^20 で 0.1% に満たない。
func requireAllReplicas(t *testing.T, check func() bool) {
	t.Helper()
	const streak = 20
	deadline := time.Now().Add(time.Minute)
	for passed := 0; passed < streak; {
		require.True(t, time.Now().Before(deadline), "some replicas did not follow in time")
		if check() {
			passed++
			continue
		}
		passed = 0
		time.Sleep(200 * time.Millisecond)
	}
}

// startClients は、ツールを呼び続ける利用者を動かす。返した関数は、利用者を止めて、失敗が無かったことを
// 確かめる。
func startClients(t *testing.T, g *gatewayProcess, token string) (stop func()) {
	t.Helper()
	running, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		calls    = map[string]int{}
		failures []string
	)
	for _, client := range []struct {
		name, server, tool, token, want string
	}{
		{"openapi", "openapi", "getitem", "caller", "/api/items/1"},
		{"http", "http", "whoami", "caller", "authorization="},
		{"logged-in", "explicit", "whoami", token, upstreamTokenPrefix},
		// Pod の終了が始まってからも応答を待つ、時間のかかる呼び出し。
		{"slow", "openapi", "getslow", "caller", "slow"},
		{"slow", "openapi", "getslow", "caller", "slow"},
		{"slow", "openapi", "getslow", "caller", "slow"},
	} {
		wg.Go(func() {
			for running.Err() == nil {
				// 接続を使い回すと、サーバーが閉じる瞬間に送った要求が失敗しうる。これは HTTP の性質で、
				// 実際の環境ではロードバランサーが送り直すので、要求ごとに接続する。
				started := time.Now()
				answer, err := tryCallMCP(context.WithoutCancel(running), g, mcpCall{
					server:        client.server,
					method:        "tools/call",
					token:         client.token,
					newConnection: true,
					params: map[string]any{
						"name": client.tool, "arguments": map[string]any{"id": "1"},
					},
				})
				mu.Lock()
				calls[client.name]++
				if err != nil || !toolSucceeded(answer, client.want) {
					failures = append(failures, fmt.Sprintf(
						"%s %s after %s: %v status=%d %s",
						started.Format(
							time.TimeOnly,
						),
						client.name,
						time.Since(started).Round(time.Millisecond),
						err,
						answer.status,
						answer.body,
					))
				}
				mu.Unlock()
				time.Sleep(20 * time.Millisecond)
			}
		})
	}
	return func() {
		cancel()
		wg.Wait()
		t.Logf("calls during the rollout and the rollback: %v", calls)
		for _, name := range []string{"openapi", "http", "logged-in", "slow"} {
			require.Positive(t, calls[name], name)
		}
		require.Empty(t, failures)
	}
}
