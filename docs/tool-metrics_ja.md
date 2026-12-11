# ツール呼び出しメトリクス（`toolMetrics`）

[← ドキュメント一覧](../README_ja.md#ドキュメント) · [English](tool-metrics.md)

`tools/call` 1 回ごとのイベント（呼び出し回数・ステータス・エラーメッセージ・所要時間）をキューサービスへ非同期送信します。イベントはメモリ上にバッファされ、バックグラウンドのワーカーがまとめて送信します。既定では無効です。標準出力やファイルに JSON 行で書く [`audit`](audit-log_ja.md) と違い、別のサービスが受け取れるようキューへ送ります。

```yaml
toolMetrics:
  enabled: true
  type: sqs
  sqs:
    queueURL: https://sqs.ap-northeast-1.amazonaws.com/123456789012/manifold-tool-metrics
```

```yaml
toolMetrics:
  enabled: true
  type: redis
  redis:
    stream: manifold:tool-metrics
    maxLen: 100000
```

イベントは記録として扱い、破棄しません。

- 送信に失敗したバッチは、成功するまで指数バックオフ（0.5 秒から倍々、最大 30 秒）で再試行します。配送は at-least-once のため、受信側はイベントの `messageId`（イベントごとに 1 回だけ発行し、再送でも変わらない UUID v7）で重複を判定してください。
- キューが遅い・止まっている間にバッファ（`bufferSize`）が満杯になると、空きが出るまでツール呼び出しが待ちます。
- 停止時は未送信のイベントを送り切るまで最大 `shutdownTimeout` 待ちます。それでも送れなかったイベントは、全文を error ログ（`tool metrics: event could not be delivered to the queue`）に出力します。

| フィールド             | 型       | 説明                                                                                                     |
| ---------------------- | -------- | -------------------------------------------------------------------------------------------------------- |
| `enabled`              | bool     | ツールメトリクスを有効化（既定: `false`）                                                                |
| `type`                 | string   | 送信先: `sqs`（Amazon SQS）または `redis`（Redis Streams）                                               |
| `bufferSize`           | int      | メモリ上のバッファ長。満杯の間はツール呼び出しが待つ（既定: `1024`）                                     |
| `batchSize`            | int      | 1 回の送信にまとめる最大件数（既定: `10`。SQS はこれとは別に 10 件ずつに分割）                            |
| `flushInterval`        | duration | 件数に満たなくても送信する間隔（既定: `1s`）                                                             |
| `publishTimeout`       | duration | 1 回の送信のタイムアウト（既定: `5s`）                                                                   |
| `shutdownTimeout`      | duration | 停止時に未送信イベントを送り切るまで待つ上限（既定: `10s`）。超えた分は error ログに出力               |
| `sqs.queueURL`         | string   | SQS キューの URL（`type: sqs` の場合必須）。認証情報・リージョンは `storage.s3` と同じく AWS SDK の既定に従う |
| `sqs.messageGroupID`   | string   | FIFO キューの場合に設定。イベントの `messageId` を `MessageDeduplicationId` に使う                       |
| `redis.stream`         | string   | ストリームのキー。そのまま使い、トップレベルの `redis.key_prefix` は付けない（既定: `manifold:tool-metrics`） |
| `redis.maxLen`         | int      | 正の値ならストリームを概ねこの長さに保つ（`XADD MAXLEN ~`）                                              |
| `redis.client`         | object   | 接続先（[`redis`](configuration_ja.md#redis) と同じフィールド）。省略時はトップレベルの `redis` を使う                        |

イベントは authz（とガードレール）の外側で記録するため、ポリシーで拒否された呼び出しも記録されます。

## メッセージのスキーマ

メッセージのスキーマは Protocol Buffers の [`proto/manifold/toolmetrics/v1/tool_metrics.proto`](../proto/manifold/toolmetrics/v1/tool_metrics.proto)（`manifold.toolmetrics.v1.ToolCallEvent`）で管理しています。SQS のメッセージ本文 / ストリームエントリの `event` フィールドは、その [Protocol Buffers 正規 JSON 表現](https://protobuf.dev/programming-guides/json/)です。受信側はこの `.proto` から各言語のコードを生成し（例: `buf generate`）、生成されたコードの JSON パーサーで読み込めます。

```json
{
  "messageId": "0199a1b2-3c4d-7e5f-8a9b-0c1d2e3f4a5b",
  "timestamp": "2026-10-01T02:11:25.123Z",
  "server": "billing-svc",
  "service": "billing",
  "tool": "create_invoice",
  "user": "user-042",
  "status": "TOOL_CALL_STATUS_ERROR",
  "duration": "0.012s",
  "errorCode": -32603,
  "errorMessage": "tool not allowed by policy",
  "traceId": "0af7651916cd43dd8448eb211c80319c"
}
```

- `status`: `TOOL_CALL_STATUS_SUCCESS`、`TOOL_CALL_STATUS_TOOL_ERROR`（ツールが `isError: true` を返した。`errorMessage` はそのテキスト）、`TOOL_CALL_STATUS_ERROR`（JSON-RPC エラー。`errorCode` / `errorMessage` はそのコードとメッセージ）
- `messageId`: イベントごとに 1 回だけ発行する UUID v7。再送でも同じ値になる。先頭が作成時刻（ミリ秒）なので作成順に並び、重複判定用のインデックスにもそのまま使える
- `user`: `authz.headers.userID` のヘッダー（既定 `x-user-id`）の値（ある場合のみ）
- `errorMessage`・`server`・`service`・`tool`・`user` はそれぞれ 1024 バイトで切り詰める。呼び出し元は任意の長さのツール名やヘッダーを送れるため、どのイベントもキューのメッセージサイズ上限に収まるようにしている
- `tool`・`user`・`errorMessage` に含まれる不正な UTF-8 のバイト列（ヘッダーや上流のエラーには任意のバイト列が入りうる）は U+FFFD に置き換える。proto3 の string は UTF-8 でなければならないため
- 値がゼロ値（空文字・0）のフィールドは JSON に出力しない（proto3 JSON の仕様）

SQS では、SQS がメッセージ本文に許さない U+FFFE と U+FFFF を JSON のエスケープ（`\ufffe` / `\uffff`）で書きます。デコード後の値は変わりません。バッチは 10 件または合計 256KiB のどちらか先に達した時点で分割します。1 メッセージは最大 32KiB なので、キューの `MaximumMessageSize` は 32KiB 以上にしてください（既定値のままで問題ありません）。これより小さいと該当するメッセージが拒否され、拒否されたバッチは再試行され続けるため送信が止まります。

本文のスキーマ名と形式はメッセージにも付けます。

| 送信先 | スキーマ名（`manifold.toolmetrics.v1.ToolCallEvent`） | 形式（`application/json`） | メッセージ ID（本文の `messageId`） |
| ------ | ------------------------------------------------------ | -------------------------- | ----------------------------------- |
| SQS    | メッセージ属性 `schema`                                | メッセージ属性 `contentType` | メッセージ属性 `messageId`        |
| Redis  | エントリのフィールド `schema`                          | エントリのフィールド `contentType` | エントリのフィールド `messageId` |

スキーマの変更では、フィールド番号の変更・再利用をしないでください（削除したフィールドは `reserved` にする）。後方互換のない変更は `v2` パッケージとして追加します。CI は `buf lint`、生成コード（`pkg/proto`）が最新であること、`buf breaking` による破壊的変更の有無を検査します。生成コードは `make proto` で更新します。

## 重複受信への対処

同じイベントを受信側が複数回受け取ることがあります。

- Manifold 側の再送: 送信失敗時の再試行で、同じイベントが別のメッセージとして届く（SQS の `MessageId` や Redis のエントリ ID は変わる）
- キュー側の再配信: コンシューマが処理途中で落ちると、同じメッセージが再度配信される（SQS の可視性タイムアウト切れ、Redis Streams の pending エントリの `XCLAIM` / `XAUTOCLAIM`）

どちらの場合も `messageId` は変わりません。受信側は処理済みの `messageId` を記録し（例: DB の一意制約、Redis の `SET NX` と TTL）、記録済みならスキップしてください。

## Kubernetes で運用する場合の停止猶予

SIGTERM を受けると、Manifold は次の順に停止します。

1. ドレイン待ち: `/readyz` を `503` にしたうえで、`gateway.shutdown.drainDelay`（既定 `5s`。`preStop` の sleep を使う場合は `-1s`。[Kubernetes / 複数レプリカでの運用](kubernetes_ja.md) を参照）の間は受け付けを続ける
2. HTTP サーバーの graceful shutdown（処理中のリクエストを最大 `gateway.shutdown.timeout`、既定 `30s` 待つ）
3. 未送信のツールメトリクスの送信（最大 `toolMetrics.shutdownTimeout`、既定 `10s`）

`terminationGracePeriodSeconds` がこの合計（`preStop` の sleep があればそれも足す）より短いと、送信途中で SIGKILL され、メモリ上の未送信イベントはログにも残らず失われます。既定値なら合計は 5 + 30 + 10 = 45 秒なので、`terminationGracePeriodSeconds` は 60 程度にしてください。Kubernetes の既定値（30 秒）では足りません。

```yaml
spec:
  terminationGracePeriodSeconds: 60
```
