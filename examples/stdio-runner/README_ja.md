[English](README.md)

# stdio ランナー（エージェント単位のセッション）のサンプル

> **設計段階のサンプルです。まだ動きません。** `manifold runner`、`gateway.stdio.runners`、`session.workspace` / `catalog` / `runner` は [設計書](../../docs/design/stdio-agent-sessions_ja.md) の案で、まだ実装されていません。実装されたら、このサンプルをそのまま動く形にします。

stdio の MCP サーバーを、エージェントごとのプロセスで動かす構成のサンプルです。エージェントのファイルは S3 互換のオブジェクトストレージに保存するので、どの Pod・どのクラスターからでも続きを処理できます。

## 構成

| コンポーネント | イメージ | 役割 |
| -------------- | -------- | ---- |
| ゲートウェイ | 公式の distroless イメージ | 認証、エージェントの識別、OPA、ツール一覧（カタログ）、ランナーへの振り分け |
| ランナー（Node.js） | [`runner-node.Dockerfile`](runner-node.Dockerfile) | `files`（`@modelcontextprotocol/server-filesystem`）のプロセス |
| ランナー（Python） | [`runner-python.Dockerfile`](runner-python.Dockerfile) | `git`（`mcp-server-git`）のプロセス |
| オブジェクトストレージ | RustFS（compose のみ） | ワークスペースの正本と、エージェントごとの排他 |

ランタイム（Node.js、Python）はランナーのイメージにだけ入れます。ゲートウェイのイメージは distroless のままで、ランナーには `ENCRYPT_KEY` や Redis の接続情報を渡しません。

## ファイル

| ファイル | 内容 |
| -------- | ---- |
| [`config.yaml`](config.yaml) | ゲートウェイとランナーが共通で読む設定（compose 用。エージェントはヘッダーで識別） |
| [`git-tools.json`](git-tools.json) | `git` サーバーのツール一覧（`catalog.source: static` の例）。`mcp-server-git` 2026.12.11 の `tools/list` の結果そのもの |
| [`runner-node.Dockerfile`](runner-node.Dockerfile) / [`runner-python.Dockerfile`](runner-python.Dockerfile) | ランナーのイメージ。公式イメージから `manifold` のバイナリをコピーし、MCP サーバーはビルド時に入れる |
| [`compose.yaml`](compose.yaml) | ローカルで一式を動かす（ゲートウェイ、ランナー 2 種、RustFS、バケットの作成） |
| [`k8s/`](k8s/) | Kubernetes のマニフェスト（kustomize）。ゲートウェイ、ランナー 2 種（ヘッドレス Service、Pod ごとのボリューム）、NetworkPolicy、KEDA（Prometheus あり / なし） |

## ランナーのイメージを作る

```dockerfile
ARG MANIFOLD_VERSION=v1.28.1
FROM ghcr.io/nonchan7720/manifold:${MANIFOLD_VERSION} AS manifold

FROM node:24-trixie-slim
RUN npm install --global --omit=dev @modelcontextprotocol/server-filesystem@2.4.3
COPY --from=manifold /usr/local/bin/manifold /usr/local/bin/manifold
USER node
CMD ["manifold", "runner", "--config", "/etc/manifold/config.yaml"]
```

- `manifold` は静的リンクのバイナリなので、どのベースイメージでも動きます。
- MCP サーバーはビルド時に入れて、バージョンを固定します。`npx -y` や `uvx` で起動のたびに取りに行くと、起動が遅くなり、レジストリの障害で起動できなくなります。
- root 以外のユーザーで動かし、`runner.workspace.root` をそのユーザーが書けるようにします。

## ローカル（Docker Compose）

```bash
export ENCRYPT_KEY=$(openssl rand -base64 32) RUNNER_KEY=$(openssl rand -base64 32)
mkdir -p tmp
docker compose up --build
```

エージェントは `X-Agent-ID` ヘッダーで識別します（ローカル用。本番では `source: jwt` を使う）。

```bash
claude mcp add --transport http files http://localhost:9999/mcp/files \
  --header "Authorization: Bearer dummy" --header "X-Agent-ID: alice"
```

- `tools/list` はカタログから返すので、接続しただけではプロセスは起動しません。`files` はランナーのカタログ用プロセスから、`git` は `git-tools.json` から返します。
- 最初の `tools/call` で、ランナーが `alice` のワークスペースを復元してプロセスを起動します。結果を返す前に、変わったファイルを RustFS に保存します。
- ランナーを止めて（`docker compose restart runner-node`）から呼び出しても、保存済みのファイルは残っています。

## Kubernetes

```bash
kubectl create namespace manifold
kubectl -n manifold create secret generic manifold-gateway \
  --from-literal=ENCRYPT_KEY="$(openssl rand -base64 32)" \
  --from-literal=RUNNER_KEY="$RUNNER_KEY" \
  --from-literal=REDIS_PASSWORD="$REDIS_PASSWORD"
kubectl -n manifold create secret generic manifold-runner \
  --from-literal=RUNNER_KEY="$RUNNER_KEY"
kubectl apply -k k8s/
```

- **ゲートウェイ**は複数レプリカの Deployment です。認証セッションの共有に Redis を使います（[Kubernetes](../../docs/kubernetes_ja.md) を参照）。
- **ランナー**はプールごとの Deployment と、ヘッドレス Service です。ゲートウェイはヘッドレス Service の名前からランナーの Pod を列挙し、エージェントごとに送り先を決めます。
- **ワークスペースのボリューム**は Pod ごとの一時ボリュームです。中身はオブジェクトストレージの写しでしかないので、Pod が消えても失われるものはありません。容量は `runner.workspace.maxDiskSize` に合わせます。
- **オブジェクトストレージの認証**は、IRSA / EKS Pod Identity / GKE Workload Identity などで渡します。S3 互換のストレージなら、`manifold-runner` の Secret に `AWS_ENDPOINT_URL_S3`、`AWS_ACCESS_KEY_ID`、`AWS_SECRET_ACCESS_KEY` を足し、`forcePathStyle: true` にします。
- **マルチクラスター**では、すべてのクラスターから同じバケットを使います（リージョン間のレプリカは使えません）。
- **オートスケール**はランナーのプールごとに行います。Prometheus は要りません。
  - [`k8s/keda.yaml`](k8s/keda.yaml): ランナーが KEDA の外部スケーラーの API（gRPC、ポート 8092）を実装しているので、`type: external` のトリガーで直接つなぎます。必要なランナー数は、プロセス数と予約済みのディスクから Manifold が計算します（`runner.autoscaling.targetUtilization`）。ランナーが全部落ちたときのために `fallback` も設定しています。
  - [`k8s/keda-prometheus.yaml`](k8s/keda-prometheus.yaml): Prometheus がある場合の代わりの例。`manifold_stdio_processes` と `manifold_stdio_workspace_disk_bytes` でスケールします。`kustomization.yaml` の `keda.yaml` と差し替えて使います。
  - KEDA が無い環境や k8s 以外での方法は、[設計書](../../docs/design/stdio-agent-sessions_ja.md#オートスケール)を参照してください。

## オブジェクトストレージの要件

排他と版の管理に、`PutObject` の条件付き書き込み（`If-None-Match: *` と `If-Match`）を使います。対応していないストレージでは、ランナーは起動しません。

| ストレージ | 状況 |
| ---------- | ---- |
| AWS S3 | 対応 |
| RustFS 1.0.7 | 対応を確認済み（単一ノード。並行 30 件の条件付き書き込みで、成功が常に 1 件） |
| その他の S3 互換ストレージ | 実装時に確認する |
