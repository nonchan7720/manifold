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

## トレースとログに記録する URL

HTTP のスパンには、リクエストの URL が属性として付きます（受けたリクエストは `url.query`、バックエンドや認可サーバーへのリクエストは `url.full`）。Manifold は、エクスポートの前に、次のクエリパラメータの値を `REDACTED` に置き換えます。アクセスログと同じ規則です。

`code`、`state`、`code_challenge`、`code_verifier`、`client_secret`、`client_assertion`、`access_token`、`refresh_token`、`id_token`、`id_token_hint`、`token`、`device_code`、`user_code`、`password`、`key`、`api_key` で終わる名前（`apikey`、`X-Api-Key` など）、`X-Amz-Signature`、`X-Amz-Credential`、`X-Amz-Security-Token`、`X-Goog-Signature`、`X-Goog-Credential`、`Signature`、`sig`

URL の userinfo（`user:password@`）は、ユーザー名も含めて置き換えます。スパンのステータスや例外イベントのエラー文に含まれる URL も、同じ規則で置き換えます。ログのメッセージとエラーに含まれる URL も同じです。

パスに API キーを含むバックエンドもあるので、設定に書いた URL（`mcpServers` の `url`・`baseURL`・`spec`・`prompts.url`・`tokenExchange.url` 、`agents` の `url`・`tokenExchange.url`、`guardrail.url`、`authz.opaURL`、`identities` の `url`）は、パスの要素のうち 5 文字以上のものと、クエリの引数の値も置き換えます。`https://host.example.com/s/<キー>/mcp` は `https://host.example.com/s/REDACTED/mcp` になります。同じホストの別の URL（ゲートウェイが組み立てる `/.well-known/...` など）に同じ要素があれば、それも置き換えます。設定した URL が別の URL のクエリやパスに入っている場合（OAuth の `resource` など）や、設定したクエリにほかの引数が加わった場合も同じです。OpenAPI の operation のように、設定した URL に無い部分は、そのまま記録します。OAuth の `authURL`・`tokenURL` と `jwksURL` のパスも、そのまま記録します。

[`storage`](files_ja.md#バイナリの保存とリソースリンクstorage) に保存したファイルのダウンロード URL は、ファイルの ID を置き換えて `/media/download/REDACTED` と記録します。ID を知っていれば、認証なしでファイルを取得できるためです。アクセスログの `path`・`request-uri`、スパンの `url.path`、ほかの URL の引数に入っている場合も同じです。`hostURL` が未設定のときに返す S3 の署名付き URL も、同じ理由で、ID を `REDACTED` に置き換えます。対象は、その URL をツールの引数などに渡したときの、スパンの `url.full`・`resource-uri` とログです。クエリが `X-Amz-` で始まることで署名付き URL と見分けるので、クエリを消したり並べ替えたりした URL の ID は残ります。S3 の操作が失敗したときのエラー文からも、ID を取り除きます。どのホストの URL でも置き換えるので、同じ形のパス（`/media/download/...`）を持つバックエンドへのリクエストや、パスの末尾が UUID（と拡張子）でクエリが `X-Amz-` で始まる、ほかの署名付き URL も対象になります。URL の ID と同じ UUID は、同じ文字列のほかの部分にあっても置き換えます。URL を伴わない ID（ファイル名として渡されたものなど）は、置き換えません。

これ以外の名前のクエリパラメータ（OpenAPI ツールの引数など）は、そのまま記録します。資格情報をクエリに載せる API では、上の名前を使うか、ヘッダーで送る設定（[`authValue`](authentication_ja.md#静的ヘッダーauthvalue)）にしてください。

## オートスケール用のメトリクス

Go ランタイムのメトリクスと `otelhttp` のリクエストメトリクス（`http_server_request_duration_seconds_*`）に加えて、ゲートウェイは次を出力します（名前は Prometheus の `/metrics` での表記。OTLP ではドット区切りの名前）。

| メトリクス | 種類 | 説明 |
| ---------- | ---- | ---- |
| `http_server_active_requests` | UpDownCounter | 処理中の HTTP リクエスト数（`http.server.active_requests`）。長時間接続の SSE / WebSocket も接続中は数える。`/healthz`・`/readyz`・`/metrics` は数えない |
| `manifold_tool_calls_total` | counter | `tools/call` の回数。ラベルは `server`・`tool`・`status`（`ok` / `error`） |
| `manifold_tool_call_duration_seconds` | histogram | `tools/call` の所要時間。ラベルは同じ |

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
