# Manifold

**One interface. Many connections. Manifold.**

[![CI](https://github.com/nonchan7720/manifold/actions/workflows/ci.yaml/badge.svg)](https://github.com/nonchan7720/manifold/actions/workflows/ci.yaml)
[![Release](https://img.shields.io/github/v/release/nonchan7720/manifold)](https://github.com/nonchan7720/manifold/releases)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

[English](README.md) | 日本語

Manifold は、1 つの MCP サーバーとして振る舞いながら、背後にある複数のバックエンド（外部の MCP サーバー、OpenAPI / Swagger の REST API、A2A エージェント）へ接続するゲートウェイです。MCP クライアントは Manifold に接続するだけで、どのバックエンドも MCP ツールとして使えます。

```mermaid
flowchart TD
    client["MCP Client"] --> manifold["Manifold<br/>（このサーバー）"]
    manifold --> mcp["外部 MCP サーバー"]
    manifold --> rest["OpenAPI / Swagger<br/>REST API サーバー"]
    manifold --> a2a["A2A エージェント"]
```

## 主な機能

**バックエンドをつなぐ**

- **OpenAPI / Swagger → MCP**: OpenAPI 3.x / Swagger 2.x の spec から MCP ツールを自動生成します（[OpenAPI / Swagger バックエンド](docs/openapi_ja.md)）
- **静的ツールカタログ**: 生成されるツールを起動前に確認でき、コミットして diff できるファイルから起動できます。上流 spec の破壊的変更は [oasdiff](https://github.com/oasdiff/oasdiff) で検出します（[静的ツールカタログ](docs/openapi-cli_ja.md)）
- **MCP バックエンド**: 外部 MCP サーバーのツールと prompts を中継します。[MCP Apps](https://modelcontextprotocol.io/docs/extensions/apps) の UI にも対応します（[MCP バックエンド](docs/mcp-backends_ja.md)）
- **Skills over MCP**: OpenAPI の spec に宣言した [Agent Skills](https://agentskills.io/)（`x-mcp.skills`）を、MCP の [Skills 拡張](https://modelcontextprotocol.io/seps/2640-skills-extension)（`io.modelcontextprotocol/skills`、SEP-2640）で `skill://` のリソースとして配信する。本文のツール名は `operationId` から描画し、MCP バックエンドのスキルもパススルーする（[Skills over MCP](docs/openapi_ja.md#skills-over-mcpx-mcpskills)）
- **A2A エージェント**: [A2A（Agent2Agent）](https://a2a-protocol.org/)エージェントのスキルを MCP ツールとして公開します（[A2A エージェント](docs/a2a-agents_ja.md)）

**ツールを整える**

- **ツールの選択と名前変更**: 必要なツールだけを、好きな名前と説明で公開します（[公開するツールの選択](docs/tool-selection_ja.md)）
- **結果の絞り込み**: エージェントが [JMESPath](https://jmespath.org/) の式を添えて、結果のうち必要なフィールドだけを受け取ります（[ツールの結果を絞り込む](docs/result-filter_ja.md)）
- **ファイルの受け渡し**: ファイルの引数を base64 または URL で受け取り、バイナリのレスポンスを S3 に保存してダウンロード URL（リソースリンク）で返します（[ファイル入力とバイナリレスポンス](docs/files_ja.md)）

**守る・観測する**

- **認証**: PKCE 対応の OAuth 2.1 サーバーを内蔵しています。下流クライアントは DCR または CIMD で登録します。バックエンドへの認証は、静的ヘッダー・OAuth 2.0・Token Exchange・Google サービスアカウントから選べます（[認証](docs/authentication_ja.md)、[下流クライアントの登録](docs/oauth-clients_ja.md)）
- **ツール認可**: 呼び出し元ごとに使えるツールを OPA サイドカーで判定します（[ツール認可](docs/authorization_ja.md)）
- **ガードレール**: ツールの引数と結果を外部のガードレールで検査します（[ガードレール](docs/guardrails_ja.md)）
- **監査ログ**: ツール呼び出しごとに JSON を 1 行記録します（[監査ログ](docs/audit-log_ja.md)）
- **ツール呼び出しメトリクスのキュー送信**: `tools/call` ごとのイベント（ステータス・エラーメッセージ・所要時間）を Amazon SQS / Redis Streams へ非同期送信します（[ツール呼び出しメトリクス](docs/tool-metrics_ja.md)）
- **OpenTelemetry**: トレース・メトリクス・ログを OTLP でエクスポートします。メトリクスは Prometheus 形式でも公開できます（[オブザーバビリティ](docs/observability_ja.md)）

**運用する**

- **ストアの選択**: セッションとトークンを、メモリ（デフォルト）・Redis・SQLite のいずれかに保持します（[設定](docs/configuration_ja.md)）
- **複数レプリカ**: Kubernetes でのローリングアップデートとオートスケールに対応します（[Kubernetes / 複数レプリカでの運用](docs/kubernetes_ja.md)）

## クイックスタート

### 1. インストール

次のいずれかを選びます。ビルド済みバイナリと Docker イメージには、追加の依存はありません。

- **バイナリ**: [Releases](https://github.com/nonchan7720/manifold/releases) から最新のバイナリをダウンロードします。
- **Docker**: `docker pull ghcr.io/nonchan7720/manifold:latest`
- **ソースからビルド**（Go 1.27.5+）:

  ```bash
  git clone https://github.com/nonchan7720/manifold.git
  cd manifold
  go build -o manifold .
  ```

### 2. 設定ファイルを書く

カレントディレクトリに `config.yaml` を置きます。次の例は、公開されている Swagger Petstore API を MCP ツールにします。

```yaml
gateway:
  port: 9999

mcpServers:
  petstore:
    description: Swagger Petstore sample API
    spec: https://petstore3.swagger.io/api/v3/openapi.json
    baseURL: https://petstore3.swagger.io/api/v3
```

ストアを設定しない場合、セッションと OAuth トークンはメモリ上に保持され、再起動で失われます。保持するには `sqlite` か `redis` と `gateway.encryptKey` を設定してください（[設定](docs/configuration_ja.md) 参照）。

### 3. 起動する

```bash
# バイナリ実行
manifold gateway

# 設定ファイルを明示指定（-c / --config、拡張子なしの設定名）
manifold gateway -c config

# ソースから実行
go run main.go gateway

# Docker（作業ディレクトリは /home/nonroot）
docker run -p 9999:9999 \
  -v $(pwd)/config.yaml:/home/nonroot/config.yaml \
  ghcr.io/nonchan7720/manifold:latest
```

### 4. クライアントを接続する

各サーバーは `/mcp/{server_name}` で Streamable HTTP として提供されます。ここへのリクエストには Bearer トークンが必要です（WebMCP の `transport: reverse` サーバーは、代わりにペアリングまたは `identity` プロファイルで呼び出し元を識別し、トークンが要るかどうかはその設定で決まります。[認証](docs/authentication_ja.md)を参照）。既定では、Manifold はトークンがあることだけを確認し、この例のような OpenAPI バックエンドにはそのまま渡します。Petstore API は認証が不要なので、任意の値で構いません。たとえば [Claude Code](https://claude.com/claude-code) の場合は次のとおりです。

```bash
claude mcp add --transport http petstore http://localhost:9999/mcp/petstore \
  --header "Authorization: Bearer dummy"
```

実際のバックエンドに対する認証の設定は、[認証](docs/authentication_ja.md)を参照してください。登録済みサーバーの一覧は次で確認できます。

```bash
curl http://localhost:9999/mcp/list
```

すぐに動かせる設定例（MCP バックエンド、A2A エージェント、OAuth、OPA）は [`examples/`](examples/README_ja.md) にあります。

## ドキュメント

詳細は [`docs/`](docs/) 配下に、トピックごとに 1 ページずつあります。

| トピック | 内容 |
| -------- | ---- |
| **はじめに** | |
| [設定](docs/configuration_ja.md) | 設定ファイルの置き場所、環境変数の展開、`include` による分割、`service` によるグループ化、`gateway`・`mcpServers.<name>`・ストアのリファレンス |
| [HTTP エンドポイント](docs/http-endpoints_ja.md) | ゲートウェイが公開するエンドポイントの一覧 |
| [サンプル集](examples/README_ja.md) | すぐに動かせる設定例 |
| **バックエンド** | |
| [OpenAPI / Swagger バックエンド](docs/openapi_ja.md) | REST API への接続、operation からツールへの変換規則、prompts、Skills over MCP（`x-mcp.skills`）、spec の定期的な再取得 |
| [静的ツールカタログ](docs/openapi-cli_ja.md) | `manifold openapi tools` / `generate` / `validate` / `dry-run` / `diff`、コミットしたファイルからの起動（`tools.file`）、CI でのチェック |
| [MCP バックエンド](docs/mcp-backends_ja.md) | `http` / `stdio` の MCP サーバーの中継、prompts、MCP Apps、スキル |
| [A2A エージェント](docs/a2a-agents_ja.md) | Agent Card のスキルをツールとして公開する、サービスにエージェントをぶら下げる |
| [WebMCP reverse gateway](docs/design/webmcp-reverse-gateway_ja.md) | ブラウザのタブが公開する WebMCP ツールを呼び出す（設計ドキュメント。[ブラウザ拡張](tools/extension/README_ja.md)も参照） |
| **ツール** | |
| [公開するツールの選択](docs/tool-selection_ja.md) | `tools.include` / `exclude` / `overrides` |
| [ツールの結果を絞り込む](docs/result-filter_ja.md) | エージェントが JMESPath で結果のフィールドを選ぶ（`tools.resultFilter`） |
| [ファイル入力とバイナリレスポンス](docs/files_ja.md) | ファイルの引数、URL からの取得（`fileFetch`）、リソースリンク（`storage`） |
| **セキュリティ** | |
| [認証](docs/authentication_ja.md) | バックエンドへの認証（`authValue` / `oauth2` / `tokenExchange` / `googleServiceAccount`）と、ゲートウェイでの JWT 検証（`auth.jwt`） |
| [下流クライアントの登録](docs/oauth-clients_ja.md) | DCR、Client ID Metadata Document（CIMD）、下流クライアントと上流クライアントのマッピング |
| [ツール認可](docs/authorization_ja.md) | OPA サイドカーによる呼び出し元ごとのツール認可（`authz`） |
| [ガードレール](docs/guardrails_ja.md) | ツールの引数と結果の検査（`guardrail`） |
| [監査ログ](docs/audit-log_ja.md) | ツール呼び出しごとの JSON 1 行の記録（`audit`） |
| [ツール呼び出しメトリクス](docs/tool-metrics_ja.md) | ツール呼び出しごとのイベントを Amazon SQS / Redis Streams へ送信（`toolMetrics`） |
| **運用** | |
| [Kubernetes / 複数レプリカでの運用](docs/kubernetes_ja.md) | レプリカ、プローブ、グレースフルシャットダウン、オートスケールのチェックリスト |
| [オブザーバビリティ](docs/observability_ja.md) | OpenTelemetry のトレース・メトリクス・ログ（`telemetry`） |
| [アップグレードノート](docs/upgrading_ja.md) | アップグレード前、ローリングアップデート中、ロールバック前に確認すること |
| **設計ドキュメント** | |
| [上流向け CIMD](docs/cimd/upstream-cimd_ja.md) | 上流 MCP サーバーに対して Client ID Metadata Document で Manifold を名乗る |
| [`docs/design/`](docs/design/) | 個別機能の背景と設計判断 |

以前のバージョンからアップグレードする場合は、先に[アップグレードノート](docs/upgrading_ja.md)を確認してください。

## 開発

開発環境のセットアップと変更の提出方法は [CONTRIBUTING.md](CONTRIBUTING.md) を参照してください。

### Docker Compose

Redis を含む開発環境を一括で起動します。

```bash
docker compose up -d
```

### テスト

ConfigMap からの spec 読み込みテストは [envtest](https://book.kubebuilder.io/reference/envtest.html) を使用しており、`setup-envtest` で取得する `kube-apiserver`/`etcd` バイナリ一式が必要です。`mise install` を一度実行してください（`setup-envtest` は [`mise.toml`](mise.toml) に定義済み）。`make test` はテストの前にバイナリを取得し、テストは `KUBEBUILDER_ASSETS` を設定しなくても setup-envtest の既定の保存先からバイナリを見つけます。`go test` を直接実行する場合は、先に `setup-envtest use 1.36.2` で一度バイナリを取得してください。バイナリが無いとテストは失敗します。

```bash
make test
```

### 結合テスト（runn）

`make runn` はゲートウェイをビルドし、OPA とスタブの Petstore API を起動して、[`tests/runn/`](tests/runn/) の [runn](https://github.com/k1LoW/runn) ランブックを実行します。ツールの絞り込み・ツール認可・プロトコルのエッジケース・監査ログをまとめて検証するもので、runn は `mise install` で入ります（[`mise.toml`](mise.toml) の `runn`）。CI では PR ごとに実行します。

### アップグレードのテスト

`make upgrade`・`make upgrade-kubernetes`・`make upgrade-webmcp` は、直前のリリースと手元のコードを並べて動かし、アップグレードした利用者が気付く違いのうち、意図した変更の一覧に無いものがあれば失敗します（[`tests/upgrade/`](tests/upgrade/README_ja.md) を参照）。CI ではリリース PR のたびに実行します。

### Lint

```bash
make lint
```

## Why "Manifold"?

**Manifold**（マニフォールド）はエンジンの**吸気マニフォールド**から来ています。

吸気マニフォールドは、エンジンの単一の入口から複数のシリンダーへ、均等かつ効率的に空気と燃料を分配する部品です。このプロジェクトの構造と似ていることから **Manifold** と名付けました。

| エンジンのマニフォールド | このプロジェクト                 |
| ------------------------ | -------------------------------- |
| 単一の入口               | MCP クライアントからのリクエスト |
| 分配・整流               | プロトコル変換・ルーティング     |
| 複数のシリンダーへ       | 複数の外部 MCP / REST API へ     |

## インスピレーション

このプロジェクトは [LiteLLM](https://github.com/BerriAI/litellm) の **Agent / MCP Gateway** からインスピレーションを受けています。

LiteLLM の MCP Gateway が複数の MCP サーバーへの統一アクセスポイントを提供するように、Manifold も単一の MCP インターフェースから多数の MCP サーバー / REST API へ接続できるゲートウェイを目指しています。

## ライセンス

MIT License
