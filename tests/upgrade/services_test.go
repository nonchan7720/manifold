package upgrade

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/stretchr/testify/require"
)

// 外部のサービスの代わりに動かすイメージ。
const (
	miniStackImage = "ministackorg/ministack:1.6.4" +
		"@sha256:ed707ef229b63c780398228f8bd60d1c3fd537fdfc9aefbe69b515605abd4779"
	collectorImage = "otel/opentelemetry-collector:0.167.0" +
		"@sha256:5aa3a4501ec3748a48ec7bc1558ce8803d8250f3f859cd8fbc789f3f771dac83"
)

// startContainer は、コンテナを起動し、その port につながるホスト側のアドレスを返す。docker の無い環境では
// 飛ばすが、CI では失敗にする。
func startContainer(t *testing.T, options []string, image string, port int, args ...string) string {
	t.Helper()
	docker := func(args ...string) (string, error) {
		cmd := exec.CommandContext(
			context.WithoutCancel(t.Context()),
			"docker",
			args...) // 後片付けでも使う
		out, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	if out, err := docker("version"); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatalf("docker is not available: %s", out)
		}
		t.Skip("needs docker")
	}
	run := append(
		[]string{"run", "--detach", "--publish", fmt.Sprintf("127.0.0.1::%d", port)},
		options...)
	out, err := docker(append(append(run, image), args...)...)
	require.NoError(t, err, out)
	lines := strings.Split(out, "\n") // イメージの取得の経過に続けて、最後の行が ID
	id := lines[len(lines)-1]
	t.Cleanup(func() {
		if t.Failed() {
			logs, _ := docker("logs", "--tail", "40", id)
			t.Logf("log of %s:\n%s", image, logs)
		}
		_, _ = docker("rm", "--force", "--volumes", id)
	})
	address, err := docker("port", id, strconv.Itoa(port))
	require.NoError(t, err, address)
	return address
}

// startMiniStack は、AWS のエミュレーターを起動し、エンドポイントの URL を返す。
func startMiniStack(t *testing.T) string {
	t.Helper()
	endpoint := "http://" + startContainer(t, nil, miniStackImage, 4566)
	require.Eventually(t, func() bool {
		resp, err := http.Get(endpoint + "/_ministack/health") //nolint:noctx
		if err != nil {
			return false
		}
		_ = resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	}, time.Minute, 200*time.Millisecond)
	return endpoint
}

// awsEnv は、AWS SDK をエミュレーターに向ける環境変数。
func awsEnv(endpoint string) []string {
	return []string{
		"AWS_ENDPOINT_URL=" + endpoint, "AWS_S3_FORCE_PATH_STYLE=true", "AWS_REGION=us-east-1",
		"AWS_ACCESS_KEY_ID=id", "AWS_SECRET_ACCESS_KEY=secret",
	}
}

// awsConfig は、テストからエミュレーターを使うための設定。
func awsConfig(endpoint string) aws.Config {
	return aws.Config{
		Region: "us-east-1", BaseEndpoint: aws.String(endpoint),
		Credentials: aws.CredentialsProviderFunc(
			func(context.Context) (aws.Credentials, error) {
				return aws.Credentials{AccessKeyID: "id", SecretAccessKey: "secret"}, nil
			},
		),
	}
}

// openapiConfig は、OpenAPI バックエンドが 1 つだけの設定。
const openapiConfig = `
gateway: {port: {{port}}, encryptKey: ` + encryptKey + `, shutdown: {drainDelay: 1ms}}
mcpServers:
  openapi:
    description: OpenAPI backend
    spec: {{upstream}}/openapi.json
    baseURL: {{upstream}}/api
`

// TestObjectStorage は、S3 に保存したファイルを、応答の署名付き URL から元のままダウンロードできることと、
// 保存のしかたが直前のリリースと同じことを確かめる。
func TestObjectStorage(t *testing.T) {
	old, now := releases(t)
	endpoint := startMiniStack(t)
	client := s3.NewFromConfig(awsConfig(endpoint), func(o *s3.Options) { o.UsePathStyle = true })
	storedID := regexp.MustCompile(`[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}`)

	run := func(r release) string {
		bucket := "files-" + r.name
		_, err := client.CreateBucket(t.Context(), &s3.CreateBucketInput{Bucket: &bucket})
		require.NoError(t, err)
		upstream := newFakeUpstream(t)
		g := startGateway(
			t,
			r,
			t.TempDir(),
			strings.ReplaceAll(openapiConfig, "{{upstream}}", upstream.url)+
				"storage: {type: s3, s3: {bucket: "+bucket+", keyPrefix: files}}\n",
			awsEnv(endpoint)...)

		var results []string
		for tool, path := range map[string]string{
			"getpng": "/api/png", "getpdf": "/api/pdf", "getbinary": "/api/bin",
		} {
			answer := callMCP(t, g, mcpCall{
				server: "openapi", method: "tools/call", token: "caller",
				params: map[string]any{"name": tool, "arguments": map[string]any{}},
			})
			var body struct {
				Result struct {
					Content []struct {
						Type, URI, MimeType, Name string
					}
				}
			}
			require.NoError(t, json.Unmarshal([]byte(answer.body), &body), answer.body)
			links := 0
			for _, content := range body.Result.Content {
				if content.Type != "resource_link" {
					continue
				}
				links++
				downloaded := send(t, http.MethodGet, content.URI, nil, "")
				require.Equal(t, http.StatusOK, downloaded.status, downloaded.body)
				require.Equal(
					t,
					send(t, http.MethodGet, upstream.url+path, nil, "").body,
					downloaded.body,
				)
				link, err := url.Parse(content.URI)
				require.NoError(t, err)
				results = append(
					results,
					fmt.Sprintf(
						"%s: %s %s %s expires=%s type=%s disposition=%s",
						tool,
						content.MimeType,
						content.Name,
						link.Path,
						link.Query().Get("X-Amz-Expires"),
						downloaded.header.Get(
							"Content-Type",
						),
						downloaded.header.Get("Content-Disposition"),
					),
				)
			}
			require.Equal(t, 1, links, answer.body)
		}
		slices.Sort(results)
		return strings.ReplaceAll(
			storedID.ReplaceAllString(strings.Join(results, "\n"), "ID"), bucket, "BUCKET",
		)
	}
	expectSame(t, "services/storage", run(old), run(now))
}

// TestToolMetrics は、ツールの呼び出しの記録が、キューに直前のリリースと同じ形で届くことを確かめる。
func TestToolMetrics(t *testing.T) {
	releases(t) // 比べる相手が無ければ、コンテナを起動する前に飛ばす
	t.Run("redis", func(t *testing.T) { compareToolMetrics(t, "redis", redisStream) })
	t.Run("sqs", func(t *testing.T) {
		endpoint := startMiniStack(t)
		for name, fifo := range map[string]bool{"standard": false, "fifo": true} {
			t.Run(name, func(t *testing.T) {
				compareToolMetrics(t, "sqs-"+name, func(t *testing.T, r release) metricsQueue {
					t.Helper()
					return sqsQueue(t, endpoint, name+"-"+r.name, fifo)
				})
			})
		}
	})
}

// metricsQueue は、ツールの呼び出しの記録を送る先。
type metricsQueue struct {
	config  string
	env     []string
	receive func() []map[string]string // 届いた記録。本文は event、ほかは属性
}

func compareToolMetrics(
	t *testing.T, name string, newQueue func(t *testing.T, r release) metricsQueue,
) {
	t.Helper()
	old, now := releases(t)
	run := func(r release) string {
		queue, upstream := newQueue(t, r), newFakeUpstream(t)
		g := startGateway(
			t,
			r,
			t.TempDir(),
			strings.ReplaceAll(
				openapiConfig,
				"{{upstream}}",
				upstream.url,
			)+queue.config,
			queue.env...)
		// 1 回に送れる件数（10 件）を超えるように呼ぶ。
		const calls = 13
		for i := range calls {
			callMCP(t, g, mcpCall{
				server: "openapi", method: "tools/call", token: "caller",
				params: map[string]any{
					"name":      []string{"getitem", "geterror", "missing"}[min(i, 2)],
					"arguments": map[string]any{"id": "1"},
				},
			})
		}
		g.stop() // 残りを送り切ってから終わる

		messages := queue.receive()
		require.Len(t, messages, calls)
		ids := map[string]bool{}
		results := make([]string, 0, calls)
		for _, message := range messages {
			var event map[string]any
			require.NoError(t, json.Unmarshal([]byte(message["event"]), &event))
			require.Equal(t, event["messageId"], message["messageId"])
			ids[message["messageId"]] = true
			for _, varying := range []string{"messageId", "timestamp", "duration", "traceId"} {
				if _, ok := event[varying]; ok {
					event[varying] = "*"
				}
			}
			body, err := json.Marshal(event)
			require.NoError(t, err)
			results = append(results, fmt.Sprintf(
				"%s %s %s", message["schema"], message["contentType"], body,
			))
		}
		require.Len(t, ids, calls)
		slices.Sort(results)
		return strings.ReplaceAll(strings.Join(results, "\n"), upstream.url, "UPSTREAM")
	}
	expectSame(t, "services/tool-metrics/"+name, run(old), run(now))
}

func sqsQueue(t *testing.T, endpoint, name string, fifo bool) metricsQueue {
	t.Helper()
	client := sqs.NewFromConfig(awsConfig(endpoint))
	input, group := &sqs.CreateQueueInput{QueueName: &name}, ""
	if fifo {
		input.QueueName = aws.String(name + ".fifo")
		input.Attributes = map[string]string{"FifoQueue": "true"}
		group = ", messageGroupID: tools"
	}
	queue, err := client.CreateQueue(t.Context(), input)
	require.NoError(t, err)

	receive := func() []map[string]string {
		var messages []map[string]string
		for {
			got, err := client.ReceiveMessage(t.Context(), &sqs.ReceiveMessageInput{
				QueueUrl:              queue.QueueUrl,
				MaxNumberOfMessages:   10,
				MessageAttributeNames: []string{"All"},
			})
			require.NoError(t, err)
			if len(got.Messages) == 0 {
				return messages
			}
			for _, m := range got.Messages {
				message := map[string]string{"event": aws.ToString(m.Body)}
				for name, value := range m.MessageAttributes {
					message[name] = aws.ToString(value.StringValue)
				}
				messages = append(messages, message)
				_, err := client.DeleteMessage(t.Context(), &sqs.DeleteMessageInput{
					QueueUrl: queue.QueueUrl, ReceiptHandle: m.ReceiptHandle,
				})
				require.NoError(t, err)
			}
		}
	}
	config := fmt.Sprintf("toolMetrics: {enabled: true, type: sqs, sqs: {queueURL: %q%s}}\n",
		*queue.QueueUrl, group)
	return metricsQueue{config, awsEnv(endpoint), receive}
}

func redisStream(t *testing.T, _ release) metricsQueue {
	t.Helper()
	server := miniredis.RunT(t)
	receive := func() []map[string]string {
		entries, err := server.Stream("manifold:tool-metrics")
		require.NoError(t, err)
		messages := make([]map[string]string, 0, len(entries))
		for _, entry := range entries {
			message := map[string]string{}
			for pair := range slices.Chunk(entry.Values, 2) {
				message[pair[0]] = pair[1]
			}
			messages = append(messages, message)
		}
		return messages
	}
	config := fmt.Sprintf(
		"toolMetrics: {enabled: true, type: redis, redis: {client: {addrs: [%q]}}}\n",
		server.Addr(),
	)
	return metricsQueue{config, nil, receive}
}

// TestBedrockGuardrail は、manifold guardrail bedrock を通して、Bedrock のガードレールが拒否したものと
// 伏せたものが、呼び出し元に正しく返ることを確かめる。
func TestBedrockGuardrail(t *testing.T) {
	old, now := releases(t)
	endpoint := startMiniStack(t)
	created := send(t, http.MethodPost, endpoint+"/guardrails", http.Header{
		"Content-Type": {"application/json"},
		// エミュレーターは、署名を検証せず、サービスを見分けるためだけに使う。
		"Authorization": {
			"AWS4-HMAC-SHA256 Credential=id/20260101/us-east-1/bedrock/aws4_request, " +
				"SignedHeaders=host, Signature=0",
		},
	}, `{
		"name": "e2e", "blockedInputMessaging": "blocked input", "blockedOutputsMessaging": "blocked output",
		"wordPolicyConfig": {"wordsConfig": [{"text": "forbidden"}]},
		"sensitiveInformationPolicyConfig": {"piiEntitiesConfig": [{"type": "EMAIL", "action": "ANONYMIZE"}]}
	}`)
	var guardrail struct{ GuardrailID string }
	require.NoError(t, json.Unmarshal([]byte(created.body), &guardrail), created.body)
	require.NotEmpty(t, guardrail.GuardrailID, created.body)

	run := func(r release) map[string]string {
		dir, upstream, port := t.TempDir(), newFakeUpstream(t), unusedPort(t)
		sidecar := startProcess(t, port, "/healthz", awsEnv(endpoint), dir, r.binary,
			"guardrail", "bedrock", "--port", strconv.Itoa(port),
			"--guardrail-id", guardrail.GuardrailID, "--guardrail-version", "DRAFT")
		g := startGateway(
			t,
			r,
			dir,
			strings.ReplaceAll(openapiConfig, "{{upstream}}", upstream.url)+
				"guardrail: {enabled: true, url: "+sidecar.url+"/beta/litellm_basic_guardrail_api}\n",
		)
		results := map[string]string{}
		for name, id := range map[string]string{
			"allowed": "plain", "blocked": "a forbidden word", "masked": "mail user@example.com now",
		} {
			results[name] = indentJSON(callMCP(t, g, mcpCall{
				server: "openapi", method: "tools/call", token: "caller",
				params: map[string]any{"name": "getitem", "arguments": map[string]any{"id": id}},
			}).body)
		}
		require.Contains(t, results["allowed"], "/api/items/plain")
		require.Contains(t, results["blocked"], "blocked")
		require.NotContains(t, results["blocked"], "/api/items")
		require.NotContains(t, results["masked"], "user@example.com")
		require.Contains(t, results["masked"], "EMAIL")
		return results
	}
	baseline, current := run(old), run(now)
	for name := range baseline {
		expectSame(t, "services/bedrock-guardrail/"+name, baseline[name], current[name])
	}
}

// TestTelemetry は、トレース・メトリクス・ログが OpenTelemetry Collector に届き、ダッシュボードが使う
// 名前と属性が直前のリリースと同じことを確かめる。秘匿値が含まれないことも確かめる。
func TestTelemetry(t *testing.T) {
	t.Parallel()
	old, now := releases(t)
	for _, protocol := range []struct {
		name string
		port int
	}{{"http", 4318}, {"grpc", 4317}} {
		t.Run(protocol.name, func(t *testing.T) {
			t.Parallel()
			run := func(r release) map[string]string {
				received := startTelemetryReceiver(t)
				settings := filepath.Join(t.TempDir(), "collector.yaml")
				require.NoError(t, os.WriteFile(settings, []byte(`
receivers:
  otlp: {protocols: {http: {endpoint: 0.0.0.0:4318}, grpc: {endpoint: 0.0.0.0:4317}}}
exporters:
  otlp_http: {endpoint: "http://host.docker.internal:`+received.address+`", encoding: json, compression: none}
service:
  telemetry: {metrics: {level: none}}
  pipelines:
    traces: {receivers: [otlp], exporters: [otlp_http]}
    metrics: {receivers: [otlp], exporters: [otlp_http]}
    logs: {receivers: [otlp], exporters: [otlp_http]}
`), 0o644)) // コンテナの中の別のユーザーが読む
				address := startContainer(t, []string{
					"--add-host", "host.docker.internal:host-gateway",
					"--volume", settings + ":/etc/collector.yaml:ro",
				}, collectorImage, protocol.port, "--config", "/etc/collector.yaml")
				waitForCollector(t, address)

				exporter := fmt.Sprintf(
					"{enabled: true, %s: {addr: %q, insecure: true}}",
					protocol.name,
					address,
				)
				if protocol.name == "http" {
					exporter = fmt.Sprintf(
						"{enabled: true, http: {url: \"http://%s/v1/SIGNAL\"}}",
						address,
					)
				}
				config := strings.ReplaceAll(responsesConfig, "{{executable}}", "/bin/false") +
					"telemetry:\n  serviceName: manifold-e2e\n"
				exporter = strings.Replace(exporter, "true,", "true, exporterType: push,", 1)
				for key, signal := range map[string]string{"trace": "traces", "metrics": "metrics", "logs": "logs"} {
					config += "  " + key + ": " + strings.ReplaceAll(
						exporter,
						"SIGNAL",
						signal,
					) + "\n"
				}
				upstream := newFakeUpstream(t)
				g := startGateway(
					t,
					r,
					t.TempDir(),
					strings.ReplaceAll(config, "{{upstream}}", upstream.url),
				)

				l := newOAuthLogin("explicit")
				require.Equal(t, "ok", firstFailure(
					l.register(t, g), l.start(t, g), l.callback(t, g), l.redeem(t, g), l.call(t, g),
				))
				for _, tool := range []string{"getitem", "geterror"} {
					callMCP(t, g, mcpCall{
						server: "openapi",
						method: "tools/call",
						token:  "caller-secret",
						params: map[string]any{
							"name":      tool,
							"arguments": map[string]any{"id": "1"},
						},
					})
				}
				g.stop() // 残りを送り切ってから終わる
				received.waitUntilQuiet(t)
				if r == now {
					raw := received.raw()
					for _, secret := range []string{
						"caller-secret", "gateway-secret", "fixed-token", "agent-token", "client-state",
						upstreamTokenPrefix, "upstream-refresh-", "upstream-code-", l.code, l.verifier,
						l.accessToken, l.refreshToken,
					} {
						require.NotContains(t, raw, secret)
					}
				}
				return received.summary(t)
			}
			baseline, current := run(old), run(now)
			for _, signal := range []string{"traces", "metrics", "logs"} {
				require.NotEmpty(t, baseline[signal], signal)
				// 増えた分は、既存のダッシュボードに影響しないので問わない。
				known := strings.Split(baseline[signal], "\n")
				kept := slices.DeleteFunc(
					strings.Split(current[signal], "\n"),
					func(line string) bool { return !slices.Contains(known, line) },
				)
				expectSame(t, "services/telemetry/"+protocol.name+"/"+signal,
					baseline[signal], strings.Join(kept, "\n"))
			}
		})
	}
}

// waitForCollector は、Collector が受信を始めるまで待つ。docker はコンテナの中で待ち受けが始まる前から接続を
// 受け付け、すぐに切るので、切られずに残ることを確かめる。HTTP も gRPC も、接続した側から話し始める。
func waitForCollector(t *testing.T, address string) {
	t.Helper()
	require.Eventually(t, func() bool {
		conn, err := net.DialTimeout("tcp", address, time.Second) //nolint:noctx
		if err != nil {
			return false
		}
		defer func() { _ = conn.Close() }()
		_ = conn.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		_, err = conn.Read(make([]byte, 1))
		return err == nil || errors.Is(err, os.ErrDeadlineExceeded)
	}, time.Minute, 100*time.Millisecond)
}

// telemetryReceiver は、Collector から OTLP/JSON を受け取る。
type telemetryReceiver struct {
	address string // ポートと、推測できないパス

	mu     sync.Mutex
	bodies map[string][]string // traces、metrics、logs ごと
}

func startTelemetryReceiver(t *testing.T) *telemetryReceiver {
	t.Helper()
	received := &telemetryReceiver{bodies: map[string][]string{}}
	listener, err := net.Listen("tcp", ":0") //nolint:noctx // コンテナから接続できるようにする
	require.NoError(t, err)
	// 全インターフェースで待ち受けるので、Collector 以外から届いたものを、パスで区別して受け取らない。
	path := "/" + rand.Text()
	received.address = strconv.Itoa(listener.Addr().(*net.TCPAddr).Port) + path
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			signal, ok := strings.CutPrefix(r.URL.Path, path+"/v1/")
			if !ok {
				http.NotFound(w, r)
				return
			}
			body, _ := io.ReadAll(r.Body)
			received.mu.Lock()
			defer received.mu.Unlock()
			received.bodies[signal] = append(received.bodies[signal], string(body))
			respondJSON(w, http.StatusOK, map[string]any{})
		}),
	}
	go func() { _ = srv.Serve(listener) }()
	t.Cleanup(func() { _ = srv.Close() })
	return received
}

// raw は、届いたものをすべてつないだもの。
func (r *telemetryReceiver) raw() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var b strings.Builder
	for _, bodies := range r.bodies {
		for _, body := range bodies {
			b.WriteString(body)
		}
	}
	return b.String()
}

// waitUntilQuiet は、Collector が受け取った分を送り終えるまで待つ。
func (r *telemetryReceiver) waitUntilQuiet(t *testing.T) {
	t.Helper()
	size, since := 0, time.Now()
	require.Eventually(t, func() bool {
		if n := len(r.raw()); n != size {
			size, since = n, time.Now()
		}
		return size > 0 && time.Since(since) > 2*time.Second
	}, 30*time.Second, 100*time.Millisecond)
}

// otlpAttributes は、OTLP/JSON の属性の一覧。
type otlpAttributes []struct{ Key string }

func (a otlpAttributes) String() string {
	keys := make([]string, 0, len(a))
	for _, attribute := range a {
		keys = append(keys, attribute.Key)
	}
	slices.Sort(keys)
	return strings.Join(keys, ",")
}

// otlpScope は、計装ごとのまとまり。スパン・メトリクス・ログで共通の形にしている。
type otlpScope struct {
	Scope      struct{ Name string }
	Spans      []otlpItem
	Metrics    []otlpItem
	LogRecords []otlpItem
}

type otlpItem struct {
	Name, Unit, SeverityText string
	Kind                     int
	Body                     struct{ StringValue string }
	Attributes               otlpAttributes
	Sum, Gauge, Histogram    *struct {
		DataPoints []struct{ Attributes otlpAttributes }
	}
}

// summary は、届いたスパン・メトリクス・ログの、名前と属性のキーを並べたもの。
func (r *telemetryReceiver) summary(t *testing.T) map[string]string {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	summary := map[string]string{}
	for signal, bodies := range r.bodies {
		lines := map[string]bool{}
		for _, body := range bodies {
			var request struct {
				ResourceSpans   []struct{ ScopeSpans []otlpScope }
				ResourceMetrics []struct{ ScopeMetrics []otlpScope }
				ResourceLogs    []struct{ ScopeLogs []otlpScope }
			}
			require.NoError(t, json.Unmarshal([]byte(body), &request))
			var scopes []otlpScope
			for _, resource := range request.ResourceSpans {
				scopes = append(scopes, resource.ScopeSpans...)
			}
			for _, resource := range request.ResourceMetrics {
				scopes = append(scopes, resource.ScopeMetrics...)
			}
			for _, resource := range request.ResourceLogs {
				scopes = append(scopes, resource.ScopeLogs...)
			}
			for _, scope := range scopes {
				for _, item := range slices.Concat(scope.Spans, scope.Metrics, scope.LogRecords) {
					for _, line := range item.describe() {
						lines[scope.Scope.Name+" "+line] = true
					}
				}
			}
		}
		summary[signal] = strings.Join(slices.Sorted(maps.Keys(lines)), "\n")
	}
	return summary
}

func (i otlpItem) describe() []string {
	for kind, data := range map[string]*struct {
		DataPoints []struct{ Attributes otlpAttributes }
	}{"sum": i.Sum, "gauge": i.Gauge, "histogram": i.Histogram} {
		if data == nil {
			continue
		}
		lines := make([]string, 0, len(data.DataPoints))
		for _, point := range data.DataPoints {
			lines = append(
				lines,
				fmt.Sprintf("%s %s %s [%s]", i.Name, kind, i.Unit, point.Attributes),
			)
		}
		return lines
	}
	return []string{fmt.Sprintf(
		"%s%s%s kind=%d [%s]", i.SeverityText+" ", i.Name, i.Body.StringValue, i.Kind, i.Attributes,
	)}
}
