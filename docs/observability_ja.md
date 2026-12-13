# オブザーバビリティ（`telemetry`）

[← ドキュメント一覧](../README_ja.md#ドキュメント) · [English](observability.md)

OpenTelemetry によるトレース・メトリクス・ログの出力設定です。

| フィールド        | 型     | 説明                                                               |
| ----------------- | ------ | ------------------------------------------------------------------ |
| `serviceName`     | string | サービス名                                                         |
| `environment`     | string | 環境名（`deployment.environment` 属性）                            |
| `gzipCompression` | bool   | OTLP エクスポート時の gzip 圧縮                                    |
| `trace`           | object | トレース設定（`enabled`, `http`, `grpc`）                          |
| `metrics`         | object | メトリクス設定（`enabled`, `exporterType`: `push` / `pull`, `http`, `grpc`） |
| `logs`            | object | ログ設定（`enabled`, `http`, `grpc`）                              |

`http` / `grpc` エクスポーターには `addr`（ホスト:ポート）または `url`、加えて任意の `headers`（追加の HTTP ヘッダーの map）を指定できます。`Authorization` ヘッダーを要求する SaaS の OTLP エンドポイントなどで使います。`grpc` は `insecure` も指定できます。`metrics.exporterType: pull` の場合は OTLP push の代わりに `/metrics` エンドポイントで Prometheus 形式のメトリクスを公開します。

`headers` は入れ子の YAML map の代わりに、JSON オブジェクトを 1 つの環境変数に入れて丸ごと渡すこともできます。トークンなどの値を `config.yaml` に書かずデプロイ時に注入したい場合に使います。

```yaml
telemetry:
  trace:
    enabled: true
    http:
      url: ${OTEL_EXPORTER_OTLP_TRACES_ENDPOINT}
      headers: ${OTEL_EXPORTER_OTLP_HEADERS_JSON}
```

```sh
export OTEL_EXPORTER_OTLP_TRACES_ENDPOINT='https://otlp.example.com/v1/traces'
export OTEL_EXPORTER_OTLP_HEADERS_JSON='{"Authorization":"Basic xxxxx"}'
```

```yaml
telemetry:
  serviceName: manifold
  trace:
    enabled: true
    grpc:
      addr: localhost:4317
      insecure: true
  metrics:
    enabled: true
    exporterType: push
    grpc:
      addr: localhost:4317
      insecure: true
  logs:
    enabled: true
    grpc:
      addr: localhost:4317
      insecure: true
```

## オートスケール用のメトリクス

Go ランタイムのメトリクスと `otelhttp` のリクエストメトリクス（`http_server_request_duration_seconds_*`）に加えて、ゲートウェイは次を出力します（名前は Prometheus の `/metrics` での表記。OTLP ではドット区切りの名前）。

| メトリクス | 種類 | 説明 |
| ---------- | ---- | ---- |
| `http_server_active_requests` | UpDownCounter | 処理中の HTTP リクエスト数（`http.server.active_requests`）。長時間接続の SSE / WebSocket も接続中は数える。`/healthz`・`/readyz`・`/metrics` は数えない |
| `manifold_tool_calls_total` | counter | `tools/call` の回数。ラベルは `server`・`tool`・`status`（`ok` / `error`） |
| `manifold_tool_call_duration_seconds` | histogram | `tools/call` の所要時間。ラベルは同じ |
| `manifold_stdio_processes` | gauge | 動いている（起動中を含む）stdio バックエンドのプロセス数。ラベルは `server` |
| `manifold_stdio_process_starts_total` | counter | stdio バックエンドのプロセスの起動（起動と `initialize`）。ラベルは `server`・`result`（`ok` / `error`） |
| `manifold_stdio_process_start_duration_seconds` | histogram | stdio バックエンドのプロセスの起動と `initialize` にかかった時間。ラベルは `server`・`result` |
| `manifold_stdio_process_stops_total` | counter | 止まった stdio バックエンドのプロセス。ラベルは `server`・`reason`（`idle`: `idleTimeout` / `exited`: 自分で終了 / `shutdown`: ゲートウェイの停止） |
| `manifold_stdio_forwards_total` | counter | エージェントの stdio プロセスを動かす Pod へ転送したリクエスト数。ラベルは `server`・`result`（`ok` / `error`）（[stdio のエージェントを持ち主の Pod に届ける](kubernetes_ja.md#stdio-のエージェントを持ち主の-pod-に届ける) 参照） |
| `manifold_stdio_process_rejections_total` | counter | プロセス数の上限でプロセスの起動を断った回数。ラベルは `server`・`limit`（`server`: `session.maxProcesses` / `gateway`: `gateway.stdio.maxProcesses`） |

ゲートウェイは I/O バウンドで、時間の大半をバックエンドの応答待ちに費やします。そのため同時接続数が増えても CPU・メモリはあまり上がらず、CPU / メモリ基準の HPA は実際の負荷に遅れます。リクエストレートか処理中リクエスト数でスケールさせてください。たとえば [KEDA](https://keda.sh) の Prometheus トリガーを使う場合は次のようにします。

```yaml
apiVersion: keda.sh/v1alpha1
kind: ScaledObject
metadata:
  name: manifold
spec:
  scaleTargetRef:
    name: manifold
  minReplicaCount: 2
  maxReplicaCount: 20
  triggers:
    - type: prometheus
      metadata:
        serverAddress: http://prometheus.monitoring.svc:9090
        # Pod あたりの平均処理中リクエスト数
        query: sum(http_server_active_requests{job="manifold"})
        threshold: "50"
    - type: prometheus
      metadata:
        serverAddress: http://prometheus.monitoring.svc:9090
        # 全 Pod 合計のリクエストレート
        query: sum(rate(http_server_request_duration_seconds_count{job="manifold"}[2m]))
        threshold: "100"
```

KEDA は `threshold` を 1 レプリカあたりの目標値として扱うので、必要なレプリカ数は query の値を `threshold` で割った数になります。ラベルセレクタ（`job`）はスクレイプ設定に合わせてください。複数レプリカで動かす際の要件は、[Kubernetes / 複数レプリカでの運用](kubernetes_ja.md)を参照してください。

### stdio のプロセス数でスケールする

stdio バックエンドを `session.scope: agent` で使う場合（[エージェント単位のセッション](mcp-backends_ja.md#エージェント単位のセッションsession)）、Pod の上限になるのはリクエスト数よりも同時に動かせるプロセス数です。Pod あたりのプロセス数が `gateway.stdio.maxProcesses` に達する前に Pod を増やすよう、目標値を上限より小さく（例: 80%）します。

```yaml
apiVersion: keda.sh/v1alpha1
kind: ScaledObject
metadata:
  name: manifold
spec:
  scaleTargetRef:
    name: manifold
  minReplicaCount: 2
  maxReplicaCount: 20
  advanced:
    horizontalPodAutoscalerConfig:
      behavior:
        scaleDown:
          # Pod の終了でエージェントの状態が失われるので、スケールインは緩やかに
          stabilizationWindowSeconds: 1800
          policies:
            - type: Pods
              value: 1
              periodSeconds: 600
  triggers:
    - type: prometheus
      metadata:
        serverAddress: http://prometheus.monitoring.svc:9090
        # 全 Pod 合計の stdio プロセス数。gateway.stdio.maxProcesses: 50 の 80% を Pod あたりの目標にする
        query: sum(manifold_stdio_processes{job="manifold"})
        threshold: "40"
```

[Prometheus Adapter](https://github.com/kubernetes-sigs/prometheus-adapter) 経由で HPA を使う場合は、`manifold_stdio_processes` を Pod 単位の合計（`sum by (pod)`）として公開し、`Pods` メトリクスの `AverageValue` を目標にします。

```yaml
apiVersion: autoscaling/v2
kind: HorizontalPodAutoscaler
metadata:
  name: manifold
spec:
  scaleTargetRef:
    apiVersion: apps/v1
    kind: Deployment
    name: manifold
  minReplicas: 2
  maxReplicas: 20
  metrics:
    - type: Pods
      pods:
        metric:
          name: manifold_stdio_processes
        target:
          type: AverageValue
          averageValue: "40"
  behavior:
    scaleDown:
      stabilizationWindowSeconds: 1800
```

注意点:

- スケールアウトしても、既存のエージェントのプロセスは新しい Pod へ移りません。新しい Pod には、最初のリクエストがそこへ届いた新しいエージェントのプロセスが起動します。
- `manifold_stdio_process_rejections_total` が増えている場合は、スケールアウトが間に合っていません。目標値を下げるか `maxReplicaCount` を見直してください。アラートの例: `sum(rate(manifold_stdio_process_rejections_total[5m])) > 0`。
- 異常終了するプロセスと遅い起動も監視します。`sum by (server) (rate(manifold_stdio_process_stops_total{reason="exited"}[5m])) > 0`（異常終了のたびにエージェントの状態が失われます）と、`histogram_quantile(0.95, sum by (le, server) (rate(manifold_stdio_process_start_duration_seconds_bucket[5m])))`（最初の呼び出しは起動を待ちます。起動のたびにパッケージをダウンロードする `npx` のサーバーはここに表れます）。
- 複数レプリカでは `gateway.stdio.advertiseURL` を設定し、エージェントのリクエストを持ち主の Pod に届けてください（[stdio のエージェントを持ち主の Pod に届ける](kubernetes_ja.md#stdio-のエージェントを持ち主の-pod-に届ける) 参照）。
