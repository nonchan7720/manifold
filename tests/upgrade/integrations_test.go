package upgrade

import (
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestBehindProxy は、外への通信がプロキシ経由だけの環境でも、バックエンドの呼び出しとログインが
// できることを確かめる。
func TestBehindProxy(t *testing.T) {
	old, now := releases(t)
	// httptest の証明書が有効なホスト名。プロキシを通らない要求は、本物の example.com に届いて失敗する。
	const host = "example.com"
	run := func(r release) string {
		dir, upstream := t.TempDir(), newFakeUpstream(t)
		backend := httptest.NewTLSServer(upstream.handler)
		t.Cleanup(backend.Close)
		upstream.url = "https://" + host
		certificate := filepath.Join(dir, "ca.pem")
		require.NoError(t, os.WriteFile(certificate, pem.EncodeToMemory(&pem.Block{
			Type: "CERTIFICATE", Bytes: backend.Certificate().Raw,
		}), 0o600))
		proxy := startProxy(t, host, backend.Listener.Addr().String())

		config := strings.NewReplacer("{{upstream}}", upstream.url, "{{executable}}", "/bin/false").
			Replace(responsesConfig)
		g := startGateway(t, r, dir, config, "SSL_CERT_FILE="+certificate,
			"HTTP_PROXY="+proxy.url, "http_proxy=", "HTTPS_PROXY="+proxy.url, "https_proxy=",
			"NO_PROXY=", "no_proxy=")

		var results []string
		for _, call := range []mcpCall{
			{server: "openapi", params: map[string]any{
				"name": "getitem", "arguments": map[string]any{"id": "1"},
			}},
			{server: "http", params: map[string]any{"name": "whoami"}},
			{server: "agent", params: map[string]any{
				"name": "translate", "arguments": map[string]any{"sessionId": "s", "message": "a"},
			}},
		} {
			call.method, call.token = "tools/call", "caller"
			answer := callMCP(t, g, call)
			require.Equal(t, http.StatusOK, answer.status, answer.body)
			require.NotContains(t, answer.body, `"error"`)
			require.NotContains(t, answer.body, `"isError":true`)
			results = append(results, call.server, indentJSON(answer.body))
		}
		for _, server := range []string{"explicit", "discovered"} {
			l := newOAuthLogin(server)
			l.upstream = upstream
			results = append(results, server, firstFailure(
				l.register(t, g), l.start(t, g), l.callback(t, g), l.redeem(t, g), l.call(t, g),
			))
			require.Equal(t, "ok", results[len(results)-1], "%s: %s", r.name, server)
		}
		require.Positive(t, proxy.connections.Load())
		return strings.Join(results, "\n")
	}
	expectSame(t, "proxy", run(old), run(now))
}

// connectProxy は、CONNECT だけを受け付けるプロキシ。
type connectProxy struct {
	url         string
	connections atomic.Int64
}

// startProxy は、host への接続を target につなぐプロキシを起動する。ほかのホストは断る。
func startProxy(t *testing.T, host, target string) *connectProxy {
	t.Helper()
	proxy := &connectProxy{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect || r.Host != net.JoinHostPort(host, "443") {
			http.Error(w, "refused by the proxy", http.StatusForbidden)
			return
		}
		upstream, err := net.Dial("tcp", target) //nolint:noctx
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer upstream.Close()
		client, buffered, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer client.Close()
		proxy.connections.Add(1)
		_, _ = io.WriteString(client, "HTTP/1.1 200 Connection Established\r\n\r\n")
		go func() {
			_, _ = io.Copy(upstream, buffered)
			_ = upstream.(*net.TCPConn).CloseWrite()
		}()
		_, _ = io.Copy(client, upstream)
	}))
	t.Cleanup(srv.Close)
	proxy.url = srv.URL
	return proxy
}

// TestTranscribedFiles は、manifold-guardrail が LLM にファイルを書き起こさせ、その内容で通すか拒否するかを
// 決めることを、リリース済みのものと手元のコードの両方で確かめる。
func TestTranscribedFiles(t *testing.T) {
	t.Parallel()
	_, now := releases(t)
	for name, binary := range map[string]string{
		"released": os.Getenv("MANIFOLD_GUARDRAIL_BIN"),
		"current":  os.Getenv("MANIFOLD_GUARDRAIL_CURRENT_BIN"),
	} {
		for _, tt := range []struct {
			extractor string
			// setup は、LLM の代わりのサーバーに向ける環境変数と引数を返す。
			setup func(t *testing.T, upstream *fakeUpstream) (env, args []string)
			// denied は、PDF の書き起こしに、拒否される文字列を含められるか。
			denied bool
			// transcribed は、書き起こしに含まれる文字列。
			transcribed string
		}{
			{"google", func(_ *testing.T, u *fakeUpstream) (env, args []string) {
				return []string{"GOOGLE_GEMINI_BASE_URL=" + u.url + "/gemini", "GEMINI_API_KEY=gemini-key"}, nil
			}, true, "a harmless picture"},
			{"azure", func(_ *testing.T, u *fakeUpstream) (env, args []string) {
				return []string{"AZURE_OPENAI_API_KEY=azure-key"}, []string{"--azure-endpoint", u.url + "/azure"}
			}, true, "a harmless picture"},
			{"bedrock", func(t *testing.T, _ *fakeUpstream) (env, args []string) {
				return awsEnv(startMiniStack(t)), nil
			}, false, "[ministack mock"},
		} {
			t.Run(name+"/"+tt.extractor, func(t *testing.T) {
				t.Parallel()
				dir, upstream, port := t.TempDir(), newFakeUpstream(t), unusedPort(t)
				env, args := tt.setup(t, upstream)
				checker := startProcess(t, port, "/healthz", env, dir, binary, append([]string{
					"file",
					"--host",
					"127.0.0.1",
					"--port",
					strconv.Itoa(port),
					"--downstream-url",
					upstream.url + "/text-guardrail",
					"--extractor",
					tt.extractor,
					"--model",
					"anthropic.claude-3-haiku-20240307-v1:0",
				}, args...)...)
				g := startGateway(t, now, dir, strings.NewReplacer(
					"{{upstream}}", upstream.url, "{{guardrail}}", checker.url,
				).Replace(checkedFilesConfig))
				call := func(tool string) string {
					return callMCP(t, g, mcpCall{
						server: "openapi", method: "tools/call", token: "caller",
						params: map[string]any{"name": tool, "arguments": map[string]any{}},
					}).body
				}

				require.Contains(t, call("getpng"), `"type":"image"`)
				require.Contains(t, upstream.takeReceived(), tt.transcribed)
				if tt.denied {
					require.Contains(t, call("getpdf"), "denied by the text guardrail")
				}
			})
		}
	}
}
