# Kubernetes / 複数レプリカでの運用

[← ドキュメント一覧](../README_ja.md#ドキュメント) · [English](kubernetes.md)

複数レプリカで動かす場合（およびリクエストを落とさずにローリングアップデートする場合）のチェックリストです。

- **Redis を使う。** `memory` と `sqlite` のストアはプロセスごとのため、セッション・OAuth の状態・トークンが Pod 間で共有されません。単一 Pod 専用です。インメモリストアで起動すると、起動時に警告ログを出します。
- **`gateway.encryptKey` を設定し、全 Pod で共有する**（Secret から渡すなど）。未設定でインメモリストアの場合は Pod ごとにランダムな鍵を生成するため、ある Pod が発行したトークンを別の Pod が読めません。`redis` では必須です。
- **WebMCP リバースゲートウェイ（`transport: reverse`）は単一レプリカ専用。** ブラウザ拡張の WebSocket と、それ宛ての `/mcp` 呼び出しが同じプロセスに届く必要があるため、専用の単一レプリカ Deployment として動かしてください。グレースフルシャットダウンが待つのは処理中の HTTP リクエストだけで、この WebSocket は対象外です。プロセスの終了時に切断され、拡張が再接続するまでタブには届きません。
- **OAuth を使うなら `gateway.publicURL` を設定する。** 未設定だと、コールバック URL を要求の `Host` から組み立てます（[公開 URL](oauth-clients_ja.md#公開-urlgatewaypublicurl)参照）。
- **プローブ**: liveness に `/healthz`、readiness に `/readyz` を使います。`/readyz` はシャットダウンが始まると直ちに `503` を返します。
- **グレースフルシャットダウン**: Kubernetes 標準の `lifecycle.preStop.sleep` を使います（イメージは distroless のため、`exec` で `sleep` を呼ぶフックは動きません）。終了中の Pod は readiness に関係なく Service のエンドポイントから外され、SIGTERM は `preStop` の完了後に送られるので、この sleep の間にエンドポイントの更新が反映されます。そのうえで `gateway.shutdown.drainDelay: -1s` でゲートウェイ側の待機を無効にします。SIGTERM を受けると、`gateway.shutdown.timeout`（デフォルト `30s`）を上限に処理中のリクエストの完了を待ちます。`terminationGracePeriodSeconds` は `preStop` の sleep + `timeout`（[`toolMetrics`](tool-metrics_ja.md#kubernetes-で運用する場合の停止猶予) を有効にしている場合は `toolMetrics.shutdownTimeout` も、[デバイスのイベント](device-tools_ja.md#イベント)を監査ログに書く場合は 6 秒も）に余裕を足した値（例: `60`）以上にしてください。`preStop` を使わない場合は `drainDelay` をデフォルト（`5s`）のままにすると、`/readyz` を失敗させたうえでその間は受け付けを続けてから接続の受け付けを止めます。
- **タイムアウト**: `gateway.timeouts.readHeader`（`10s`）と `idle`（`120s`）にはデフォルトがあります。`read` / `write` は MCP の Streamable HTTP / SSE や edge の WebSocket が長時間接続のためデフォルトで無制限で、設定するとそれらの接続も切れます。`gateway.maxRequestBodySize` はデフォルトで無効です。base64 のファイル内容をツール引数で渡す呼び出し元がいる場合は、`fileFetch.maxSize` × 4/3 より大きく設定してください。
- **メモリ**: `GOMEMLIMIT` をコンテナのメモリ上限の 80〜90% 程度に設定し、OOM Kill される前に Go の GC が働くようにします。
- **オートスケール**: CPU ではなく処理中リクエスト数かリクエストレートでスケールさせます（[オートスケール用のメトリクス](observability_ja.md#オートスケール用のメトリクス) 参照）。

```yaml
spec:
  terminationGracePeriodSeconds: 60
  containers:
    - name: manifold
      lifecycle:
        preStop:
          sleep: { seconds: 10 } # gateway.shutdown.drainDelay: -1s と組み合わせる
      env:
        - name: GOMEMLIMIT
          value: 900MiB # コンテナの上限: 1Gi
      readinessProbe:
        httpGet: { path: /readyz, port: 8081 }
      livenessProbe:
        httpGet: { path: /healthz, port: 8081 }
      resources:
        limits:
          memory: 1Gi
```

ローリングアップデートやロールバックの前には、[アップグレードノート](upgrading_ja.md)を確認してください。新旧の Pod が混在する間の注意点を、バージョンごとに書いています。
