# Kubernetes / 複数レプリカでの運用

[← ドキュメント一覧](../README_ja.md#ドキュメント) · [English](kubernetes.md)

複数レプリカで動かす場合（およびリクエストを落とさずにローリングアップデートする場合）のチェックリストです。

- **Redis を使う。** `memory` と `sqlite` のストアはプロセスごとのため、セッション・OAuth の状態・トークンが Pod 間で共有されません。単一 Pod 専用です。インメモリストアで起動すると、起動時に警告ログを出します。
- **`gateway.encryptKey` を設定し、全 Pod で共有する**（Secret から渡すなど）。未設定でインメモリストアの場合は Pod ごとにランダムな鍵を生成するため、ある Pod が発行したトークンを別の Pod が読めません。`redis` では必須です。
- **WebMCP リバースゲートウェイ（`transport: reverse`）は単一レプリカ専用。** ブラウザ拡張の WebSocket と、それ宛ての `/mcp` 呼び出しが同じプロセスに届く必要があるため、専用の単一レプリカ Deployment として動かしてください。グレースフルシャットダウンが待つのは処理中の HTTP リクエストだけで、この WebSocket は対象外です。プロセスの終了時に切断され、拡張が再接続するまでタブには届きません。
- **stdio のエージェント単位のセッション（`session.scope: agent`）では、`gateway.stdio.advertiseURL` を設定する。** エージェントのプロセスは 1 つの Pod（持ち主）の中で動きます。`advertiseURL` を設定すると、別の Pod に届いたリクエストは持ち主の Pod に転送されるので、ロードバランサーの振り分け方を問いません。設定しないと Pod ごとにそのエージェントのプロセスを起動するため、どの Pod に届いたかで状態が変わります（[詳細は下](#stdio-のエージェントを持ち主の-pod-に届ける)）。
- **stdio バックエンドを使うなら、ゾンビプロセスを回収させる**: Pod に `shareProcessNamespace: true` を設定します（pause コンテナが PID 1 になって回収します）。設定しないとゲートウェイが PID 1 になり、止めた stdio プロセスの子がゾンビとして残ります（[分離とリソース](mcp-backends_ja.md#分離とリソース) 参照）。シャットダウン時の stdio プロセスの停止は、処理中のリクエストの完了待ちの後に行い、最大で 20 秒ほどかかります（全プロセスを並行に止めます）。`terminationGracePeriodSeconds` にその分の余裕を持たせてください。
- **プローブ**: liveness に `/healthz`、readiness に `/readyz` を使います。`/readyz` はシャットダウンが始まると直ちに `503` を返します。
- **グレースフルシャットダウン**: Kubernetes 標準の `lifecycle.preStop.sleep` を使います（イメージは distroless のため、`exec` で `sleep` を呼ぶフックは動きません）。終了中の Pod は readiness に関係なく Service のエンドポイントから外され、SIGTERM は `preStop` の完了後に送られるので、この sleep の間にエンドポイントの更新が反映されます。そのうえで `gateway.shutdown.drainDelay: -1s` でゲートウェイ側の待機を無効にします。SIGTERM を受けると、`gateway.shutdown.timeout`（デフォルト `30s`）を上限に処理中のリクエストの完了を待ちます。`terminationGracePeriodSeconds` は `preStop` の sleep + `timeout` に余裕を足した値（例: `60`）以上にしてください。`preStop` を使わない場合は `drainDelay` をデフォルト（`5s`）のままにすると、`/readyz` を失敗させたうえでその間は受け付けを続けてから接続の受け付けを止めます。
- **タイムアウト**: `gateway.timeouts.readHeader`（`10s`）と `idle`（`120s`）にはデフォルトがあります。`read` / `write` は MCP の Streamable HTTP / SSE や edge の WebSocket が長時間接続のためデフォルトで無制限で、設定するとそれらの接続も切れます。`gateway.maxRequestBodySize` はデフォルトで無効です。base64 のファイル内容をツール引数で渡す呼び出し元がいる場合は、`fileFetch.maxSize` × 4/3 より大きく設定してください。
- **メモリ**: `GOMEMLIMIT` をコンテナのメモリ上限の 80〜90% 程度に設定し、OOM Kill される前に Go の GC が働くようにします。
- **オートスケール**: CPU ではなく処理中リクエスト数かリクエストレートでスケールさせます（[オートスケール用のメトリクス](observability_ja.md#オートスケール用のメトリクス) 参照）。stdio のプロセスを持つ場合は、プロセス数でもスケールさせます（[stdio のプロセス数でスケールする](observability_ja.md#stdio-のプロセス数でスケールする) 参照）。

```yaml
spec:
  terminationGracePeriodSeconds: 60
  shareProcessNamespace: true # stdio バックエンドを使う場合: ゾンビプロセスを回収させる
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

## stdio のエージェントを持ち主の Pod に届ける

`session.scope: agent` では、エージェントのプロセスは 1 つの Pod の中で動きます。そのエージェントの最初のリクエストを受けた Pod が持ち主になり、Redis に記録します。`gateway.stdio.advertiseURL` に他の Pod からこの Pod に届くアドレスを設定すると、どの Pod もそのエージェントのリクエストを持ち主に転送します。ロードバランサーがどの Pod に振り分けても、エージェントのプロセスは 1 つのままです。

```yaml
# 設定
gateway:
  encryptKey: ${ENCRYPT_KEY}
  stdio:
    advertiseURL: http://${POD_IP}:8081 # IPv6 では http://[${POD_IP}]:8081
redis:
  addrs: ["redis:6379"]
```

```yaml
# Deployment: Downward API で Pod の IP を渡す
      env:
        - name: POD_IP
          valueFrom:
            fieldRef: { fieldPath: status.podIP }
```

- `advertiseURL` には `redis` ストアが必要です。`http` / `https` で、ホストとポートだけを書きます（パスは不可）。
- Pod どうしは、Pod の IP とゲートウェイのポートで直接通信します。NetworkPolicy で受信を絞っている場合は、ゲートウェイの Pod 間の通信を許可してください。ループバック・リンクローカルのアドレスには転送しません。接続は 5 秒で諦めるので、応答しなくなった Pod の IP（ノードごと落ちた場合）でリクエストが何分も止まることはありません。
- 転送したリクエストは、呼び出し元のヘッダーを `Authorization` も含めてそのまま運びます。`http://` では、TLS を終端する ingress からの通信と同じく、Pod のネットワークを暗号化せずに流れます。NetworkPolicy でゲートウェイのポートに届く相手を絞るか、mTLS のサービスメッシュを使ってください。`https://` では、ゲートウェイの証明書が Pod の IP に対して有効である必要があります。
- 転送は応答（Streamable HTTP / SSE）を流しながら中継します。転送したリクエストには `gateway.encryptKey` で署名したヘッダーが付き、持ち主はそれを自分で処理するので、転送は 1 回までです。クライアントがこのヘッダーを偽造することはできません。
- 持ち主はエージェントが呼び出しを続ける間は変わりません。最後のリクエストから `idleTimeout` + 1 分で期限が切れます（プロセスの終了より後）。
- 持ち主の Pod がシャットダウンを始めると、その Pod のエージェントはすぐに手放されます。クラッシュした Pod のエージェントは 15 秒以内に手放されます。次のリクエストで別の Pod が新しいプロセスを起動し、元のプロセスの状態は失われます。
- 持ち主に届かない場合、呼び出しは `502`（`{"error":"owner_unavailable"}`）になります。Redis に届かない場合はその Pod で処理するので、一時的にそのエージェントのプロセスが 2 つになることがあります。
- プロセス数の上限に達していてエージェントのプロセスを起動できない Pod は、その呼び出しを失敗させ、エージェントの持ち主を降ります。再試行は、空きのある Pod が引き受けられます。空いている Pod を自分で選んで回すことはしないので、上限に達する前に Pod を増やしてください（[stdio のプロセス数でスケールする](observability_ja.md#stdio-のプロセス数でスケールする) 参照）。
- ストアの負荷: 持ち主は、エージェントごとにおよそ 5 秒に 1 回だけストアを確かめます（リクエストごとではありません）。転送する側の Pod はリクエストごとに 2 つのキーを読むので、持ち主に直接届く割合が低いほど読み取りが増えます（[スティッキー](#ロードバランサーのスティッキーで転送を減らす任意) 参照）。プロセスの起動と終了のたびに、エージェントの履歴も書き込みます（[エージェントが戻ってきたとき](mcp-backends_ja.md#エージェントが戻ってきたとき) 参照）。
- 転送を持たないバージョンからのローリングアップデート中（または `advertiseURL` を有効にする途中）は、転送しない Pod がそのエージェントのプロセスを別に起動します。すべての Pod が転送するようになれば、エージェントごとに持ち主は 1 つに戻ります。

転送したリクエストの数は `manifold_stdio_forwards_total` で見られます（[可観測性](observability_ja.md#stdio-のプロセス数でスケールする) 参照）。

### ロードバランサーのスティッキーで転送を減らす（任意）

転送すると、クラスタ内の通信が 1 回増えます。ロードバランサーのスティッキーで同じエージェントのリクエストを持ち主の Pod に寄せると、その分を減らせます。転送があればエージェントのプロセスは 1 つに保たれるので、設定は任意です。

- **Cookie によるスティッキー（Traefik、AWS ALB）** は、リクエスト間で Cookie を保持するクライアントにしか効きません。保持しない MCP クライアントも多く、その場合は効果がありません。
- **ヘッダーのハッシュ（Envoy Gateway、Istio）** は、エージェントごとに変わらないヘッダー（例: エージェント基盤が付ける `X-Agent-Id`）を送るクライアントなら効きます。`Authorization` はトークンの更新で変わるので、キーにしないでください。レプリカ数が変わると一部のエージェントは別の Pod にハッシュされますが、持ち主は変わらず、そのリクエストは転送されます。

```yaml
# Traefik (IngressRoute): Cookie によるスティッキー
apiVersion: traefik.io/v1alpha1
kind: IngressRoute
metadata:
  name: manifold
spec:
  entryPoints: [websecure]
  routes:
    - match: Host(`mcp.example.com`)
      kind: Rule
      services:
        - name: manifold
          port: 8081
          sticky:
            cookie:
              name: manifold_affinity
              httpOnly: true
              secure: true
```

```yaml
# AWS Load Balancer Controller (Ingress): ALB の Cookie によるスティッキー
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: manifold
  annotations:
    alb.ingress.kubernetes.io/target-type: ip # ノードポートではなく Pod に振り分ける
    alb.ingress.kubernetes.io/target-group-attributes: stickiness.enabled=true,stickiness.lb_cookie.duration_seconds=3600
spec:
  ingressClassName: alb
  rules:
    - host: mcp.example.com
      http:
        paths:
          - path: /
            pathType: Prefix
            backend:
              service:
                name: manifold
                port: { number: 8081 }
```

コントローラーの Gateway API 対応を使う場合は、`TargetGroupConfiguration` の `targetGroupAttributes` に同じ `stickiness.enabled` を設定します。`target-type: instance` では ALB はノードに寄せるだけで、Pod は kube-proxy が選ぶため、スティッキーが Pod まで届きません。

```yaml
# Envoy Gateway (Gateway API): HTTPRoute にヘッダーのハッシュを設定する
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: BackendTrafficPolicy
metadata:
  name: manifold
spec:
  targetRefs:
    - group: gateway.networking.k8s.io
      kind: HTTPRoute
      name: manifold
  loadBalancer:
    type: ConsistentHash
    consistentHash:
      type: Headers
      headers:
        - name: x-agent-id
---
# Istio
apiVersion: networking.istio.io/v1
kind: DestinationRule
metadata:
  name: manifold
spec:
  host: manifold
  trafficPolicy:
    loadBalancer:
      consistentHash:
        httpHeaderName: x-agent-id
```

### 状態が失われる場合

エージェントのプロセスの状態は、持ち主の Pod が終了したとき（スケールイン・ローリングアップデート・退避）と、`idleTimeout` でプロセスが終了したときに失われます。スケールアウトや、他の Pod のスケールインではエージェントは移りません。スケールインでの状態の喪失を減らすため、スケールインは緩やかにしてください（[stdio のプロセス数でスケールする](observability_ja.md#stdio-のプロセス数でスケールする) の `scaleDown` を参照）。

ローリングアップデートやロールバックの前には、[アップグレードノート](upgrading_ja.md)を確認してください。新旧の Pod が混在する間の注意点を、バージョンごとに書いています。
