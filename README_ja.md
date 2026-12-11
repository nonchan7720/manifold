# Manifold

**One interface. Many connections. Manifold.**

[![CI](https://github.com/nonchan7720/manifold/actions/workflows/ci.yaml/badge.svg)](https://github.com/nonchan7720/manifold/actions/workflows/ci.yaml)
[![Release](https://img.shields.io/github/v/release/nonchan7720/manifold)](https://github.com/nonchan7720/manifold/releases)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

[English](README.md) | 日本語

Manifold は MCP サーバーとして振る舞いながら、バックエンドで複数の外部 MCP サーバーや OpenAPI / Swagger 準拠の REST API へ接続するゲートウェイです。

## Why "Manifold"?

**Manifold**（マニフォールド）はエンジンの**吸気マニフォールド**から来ています。

吸気マニフォールドは、エンジンの単一の入口から複数のシリンダーへ、均等かつ効率的に空気と燃料を分配する部品です。このプロジェクトの構造と似ていることから **Manifold** と名付けました。

| エンジンのマニフォールド | このプロジェクト                 |
| ------------------------ | -------------------------------- |
| 単一の入口               | MCP クライアントからのリクエスト |
| 分配・整流               | プロトコル変換・ルーティング     |
| 複数のシリンダーへ       | 複数の外部 MCP / REST API へ     |

## アーキテクチャ

```mermaid
flowchart TD
    client["MCP Client"] --> manifold["Manifold<br/>（このサーバー）"]
    manifold --> mcp["外部 MCP サーバー"]
    manifold --> rest["OpenAPI / Swagger<br/>REST API サーバー"]
    manifold --> a2a["A2A エージェント"]
```

## 主な機能

- **OpenAPI / Swagger → MCP 自動変換**: OpenAPI 3.x / Swagger 2.x 仕様から MCP ツールを自動生成
- **静的ツールカタログ**: ゲートウェイを起動する前に OpenAPI 仕様から生成される MCP ツールを確認でき（`manifold openapi tools`）、設定ファイルなしで単一の spec ファイルが読み込めるかを検証でき（`manifold openapi dry-run`）、起動時に spec を取得する代わりに、コミットして diff できる生成物ファイルから起動できる（`manifold openapi generate`、`mcpServers.<name>.tools.file`）
- **破壊的変更の検出**: 上流 spec の変更が破壊的かどうかを [oasdiff](https://github.com/oasdiff/oasdiff) で判定し、影響を受ける MCP ツールと対応付けて表示（`manifold openapi diff`、`manifold openapi generate --check`）
- **MCP バックエンド統合**: 外部 MCP サーバーへの透過的なリバースプロキシ（ツールと prompts を中継）
- **ツールの絞り込みと名前変更**: 必要なツールだけを、好きな名前と説明で公開（`mcpServers.<name>.tools.include` / `exclude` / `overrides`）
- **ツールの結果の絞り込み**: エージェントが呼び出しに [JMESPath](https://jmespath.org/) の式を添えると、結果のうち選んだフィールドだけを返し、エージェントのコンテキストを節約する。結果にどんなフィールドがあるかは、OpenAPI のレスポンス定義かツールの `outputSchema` から読み取って `tools/list` で伝える。条件や位置・件数での絞り込みは、ツールごとに有効にできる（`mcpServers.<name>.tools.resultFilter`）
- **監査ログ**: ツール呼び出しごとに JSON 1 行を記録（`audit`）
- **A2A エージェントの MCP サーバー化**: [A2A（Agent2Agent）](https://a2a-protocol.org/)エージェントの Agent Card のスキルを MCP ツールとして公開。単独で公開（`agents`）することも、サービスにぶら下げる（`mcpServers.<name>.agents`。スキルはサービス自身のツールと並んで `<agent>__<skill>` のツールになる）こともできる。呼び出し元のセッション ID を A2A の `contextId` として渡し、レスポンスのコンテキストを `_meta.a2a` で返す
- **OAuth 2.1 サーバー**: PKCE (S256) 対応の認証サーバーを内蔵。下流クライアントは DCR（RFC 7591）または Client ID Metadata Document（CIMD）で登録でき、上流の OAuth クライアントへ 1 対 1 にマッピングできる
- **バックエンド認証方式の選択**: 静的ヘッダー（`authValue`）/ OAuth 2.0（`oauth2`）/ API キーの Token Exchange（`tokenExchange`）/ Google サービスアカウント（`googleServiceAccount`）から 1 つを選択
- **Skills over MCP**: OpenAPI の spec に宣言した [Agent Skills](https://agentskills.io/)（`x-mcp.skills`）を、MCP の [Skills 拡張](https://modelcontextprotocol.io/seps/2640-skills-extension)（`io.modelcontextprotocol/skills`、SEP-2640）で `skill://` のリソースとして配信する。本文のツール名は `operationId` から描画し、MCP バックエンドのスキルもパススルーする
- **MCP Apps 対応**: MCP バックエンドの [MCP Apps](https://modelcontextprotocol.io/docs/extensions/apps)（`io.modelcontextprotocol/ui`）の UI（ツールの `_meta.ui` と、`resources/list`・`resources/read` で取得する `ui://` リソース）を対応ホストへそのまま通し、非対応ホストには取り除いて返す（`mcpServers.<name>.apps`）
- **リソースリンク対応**: ツールのレスポンスに含まれるバイナリ等（JSON レスポンス内の `format: binary` のフィールドを含む）を S3 へ保存し、ダウンロード URL（リソースリンク）として返却
- **遅延接続（stdio）/ ステートレス接続（http）**: stdio バックエンドは初回リクエスト時に接続を確立（ゲートウェイ起動時のバックエンド依存性を排除）。http バックエンドはリクエストごとに接続を確立し、呼び出し元をまたいでセッションを共有しない
- **ストレージ選択可能**: インメモリ（デフォルト）・Redis・SQLite によるセッション・トークン管理
- **OpenTelemetry 対応**: トレース・メトリクス・ログの OTLP エクスポート（メトリクスは Prometheus 形式の pull にも対応）

## 必要要件

- ビルド済みバイナリ・Docker イメージなら追加の依存なし。ソースからビルドする場合は Go 1.26+
- 任意: Redis または SQLite。セッションや OAuth トークンを再起動後も保持したい場合や、レプリカ間で共有したい場合に使う。どちらも無ければメモリ上に保持する

## インストール

### バイナリダウンロード

[Releases](https://github.com/nonchan7720/manifold/releases) から最新バイナリをダウンロードしてください。

### ソースからビルド

```bash
git clone https://github.com/nonchan7720/manifold.git
cd manifold
go build -o manifold .
```

### Docker

```bash
docker pull ghcr.io/nonchan7720/manifold:latest
```

## 使い方

### 起動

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

### Docker Compose（開発環境）

Redis を含む開発環境を一括起動します。

```bash
docker compose up -d
```

すぐに動かせる設定例は [`examples/`](examples/) ディレクトリにあります。

### 生成される MCP ツールの確認と生成

OpenAPI モードのサーバー（`spec` および/または `tools.file` を設定したサーバー）について、`manifold openapi` サブコマンドでゲートウェイが登録するツールを確認でき、起動時に spec を取得しないファイルへ書き出すこともできます。

```bash
# 全 OpenAPI モードサーバーで登録されるツールを表示する（ゲートウェイは起動しない）
manifold openapi tools -c config

# 1 サーバーだけ、inputSchema まで含めて表示する
manifold openapi tools -c config --server petstore --json

# tools.file が設定されている全サーバーの生成物ファイルを書き出す
# （spec が未設定のサーバーはエラーになる）
manifold openapi generate -c config

# CI: コミット済みファイルが最新の spec と一致するか確認する（何も書き込まない）
manifold openapi generate -c config --check

# コミット済みファイルと最新の spec の間の破壊的変更を表示する（oasdiff）
manifold openapi diff -c config

# OpenAPI / Swagger のファイル 1 つが読み込めるか検証する（設定ファイル不要）
manifold openapi dry-run ./specs/petstore.openapi.yaml
```

`openapi tools` の出力例:

```text
SERVER    TOOL          OPERATION          DESCRIPTION
petstore  addpet        POST /pet          Add a new pet to the store.
petstore  getpetbyid    GET /pet/{petId}   Find pet by ID.
```

生成物ファイル（`tools.file`）は YAML で、diff しやすい `tools` セクションのあとに解決済みの spec が続きます。

```yaml
version: 1
generatedBy: manifold 1.12.0
source:
  spec: https://petstore3.swagger.io/api/v3/openapi.json
  sha256: "..."
  fetchedAt: "2026-09-04T00:00:00Z"
format: openapi3
tools:
  - name: getpetbyid
    operation: GET /pet/{petId}
    description: Find pet by ID.
    binaryResponse: false
    inputSchema: { ... }
spec: { ... }   # openapi3 ドキュメント（外部 $ref を内部化済み）
```

#### 単一の spec ファイルの検証（`openapi dry-run`）

`manifold openapi dry-run <file>` は、OpenAPI 3.x / Swagger 2.x のファイル 1 つを読み込めるかどうかを、設定ファイルなし・ゲートウェイを起動せずに検証します。ゲートウェイが起動時に行うのと同じ手順（spec の解析、`$ref` の解決、MCP ツールの組み立て、各ツールの MCP サーバーへの登録）を実行しますが、API へのリクエストは送りません。

```bash
manifold openapi dry-run ./specs/petstore.openapi.yaml
```

```text
OK: ./specs/petstore.openapi.yaml
  format:   OpenAPI 3.0.3 (from file name)
  base URL: https://petstore.example.com/v1
  tools:    2

TOOL        OPERATION         DESCRIPTION
addpet      POST /pet         Add a new pet to the store
getpetbyid  GET /pet/{petId}  Find pet by ID
```

- **フォーマット**: `<name>.openapi.yaml` / `.openapi.yml` という名前のファイルは OpenAPI 3.x として、`<name>.swagger.yaml` / `.swagger.yml` は Swagger 2.x として読み込みます。それ以外のファイル名（`.json` を含む）は YAML/JSON として読み、トップレベルの `openapi: 3.x` または `swagger: 2.x` フィールドで判定します。ファイル名とバージョンフィールドが食い違う場合（`petstore.openapi.yaml` の中身が `swagger: "2.0"` など）はエラーです。
- **結果**: 1 行目に `OK: <file>` または `NG: <file>` を出力します。ファイルを読めない・解析できない、対応するバージョンフィールドがない、選んだフォーマットとして読み込めない（解決できない `$ref`、Swagger の `swagger: 2.0` を `"2.0"` ではなく数値で書いている、など）、または MCP SDK が定義を受け付けずゲートウェイが登録をスキップするツールがある（`invalid:` に列挙）場合は、非ゼロで終了します。
- **警告**: spec（`servers` / `host`）から絶対 URL の base URL を導出できない場合は、成功扱いのまま、`mcpServers.<name>.baseURL` の設定が必要である旨を標準エラーに警告します。operation が 1 つもない spec も、警告付きで成功扱いです。
- 対象はローカルファイルのみで、設定ファイルに依存する設定（`baseURL`、`tools.exclude`、認証）は適用しません。設定済みのサーバーを確認するときは `manifold openapi tools -c config` を使ってください。

#### パラメータ名とリクエストボディ

- **`[` `]` を含む名前**: MCP の input schema のプロパティ名には `[` と `]` を使えないため（`^[a-zA-Z0-9_.-]{1,64}$` に合わない名前があると、クライアントがツール一覧ごと拒否することがある）、パラメータ名とリクエストボディのプロパティ名は `[` を `_` に置き換え、`]` を取り除いて公開します（`ids[]` → `ids_`、`filter[status]` → `filter_status`）。上流 API へ送るときは元の名前に戻します。OpenAPI 3.x・Swagger 2.x のどちらでも、path / query / form のパラメータと、JSON ボディのプロパティ（ネストした object を含む）が対象です。
- **GET / DELETE のリクエストボディ**: spec がリクエストボディ（OpenAPI 3.x の `requestBody`、Swagger 2.x の `in: body` / `in: formData`）を定義していれば、メソッドに関係なく input schema に載り、呼び出し側が値を渡したときに送信します。GET / DELETE で値が渡されなければ、ボディも `Content-Type` も送りません。
- **Swagger 2.x の `in: formData` の配列**: `collectionFormat` に従って送ります。既定の `csv` は `a,b`、`ssv` は空白、`tsv` はタブ、`pipes` は `|` で連結し、`multi` は同じ名前のフィールドを要素ごとに繰り返します。

#### バイナリのフィールドとレスポンス

`multipart/form-data`・`application/x-www-form-urlencoded`・`application/json` のリクエストボディ内で `format: binary` のプロパティ（Swagger 2 では `type: file` の form パラメータと、`in: body` スキーマ内の `format: binary` のフィールド。ネストした object・配列・`$ref`・`allOf` を含む）は、単なる文字列としては公開されない。文字列（base64 の内容、またはファイルを取得する URL）か、入力元を明示するオブジェクト（`url` / `base64` / `text` / `content` のいずれか 1 つと、任意の `filename` / `contentType`）を受け付ける `oneOf` になり、クライアントがファイル入力と判別できるよう `_meta.manifold.file: true` が付く。成功レスポンスがバイナリ（`image/png` や `application/octet-stream` など）の operation は `binaryResponse: true` になり、実行時のレスポンスはバイナリとして扱われ、`storage` を設定していれば resource link として返される（[`storage`](#storage) 参照）。バイナリとして扱うのは、成功（2xx）かつ実際の `Content-Type` がテキスト系でないレスポンスだけで、`binaryResponse: true` のツールでもエラーレスポンス・3xx・テキスト/JSON/XML/YAML（`+json` / `+xml` を含む）のボディはそのまま返す。アップロード 1 つとダウンロード 1 つを持つ spec から生成した例:

```yaml
tools:
  - name: uploadfile
    operation: POST /files
    description: Upload a file
    binaryResponse: false
    inputSchema:
      properties:
        file:
          _meta:
            manifold:
              file: true
              fileInputHint: 'Provide the file content as a base64-encoded string, or as a URL (e.g. a presigned URL) to download the file from. For explicit control, an object may be passed instead with one of these keys: {url:"..."} ...'
          description: File to upload
          oneOf:
            - description: Base64-encoded file content, or a URL (e.g. a presigned URL) to download the file from.
              type: string
            - description: Explicit file source; provide exactly one of url/base64/text/content.
              properties:
                base64: { type: string, description: Base64-encoded file content. }
                url: { type: string, description: URL to download the file content from. }
                text: { type: string, description: Raw (non-base64-encoded) text file content. }
                content: { type: string, description: Legacy auto-detected base64 or URL content. }
                filename: { type: string, description: Filename to use for the upload. }
                contentType: { type: string, description: MIME content type to use for the upload. }
              type: object
        label:
          _meta: {}
          description: ""
          type: string
      required:
        - file
      type: object
  - name: downloadfile
    operation: GET /files/{fileId}/content
    description: Download a file
    binaryResponse: true
    inputSchema:
      properties:
        fileId:
          description: ""
          type: string
      required:
        - fileId
      type: object
```

JSON のリクエストボディでも、バイナリのフィールドの値は同じ方法（base64・URL・明示オブジェクト）で解決し、base64 にして上流 API へ送る。逆に、2xx の JSON レスポンス内の `format: binary` のフィールド（Swagger 2 では `format: binary` または `type: file`。ネストした object・配列も対象で、OpenAPI 3.1 の `contentMediaType` があればそれを Content-Type に使う）は、[`storage`](#storage) を設定していればアップロードされ、JSON 内の base64 の値がダウンロード URL に置き換わり、アップロードしたフィールドごとに resource link が結果に追加される。`storage` 未設定時や、値が `null`・base64 としてデコードできない場合は JSON をそのまま返す。

推奨するワークフロー:

1. サーバーの設定に `tools.file` を追加し（[`mcpServers.<name>.tools`](#mcpserversnametools) 参照）、`manifold openapi generate -c config` を実行する
2. 生成物ファイルをコミットする。`tools` セクションにより、上流 spec の変更が通常の PR diff としてレビューできる
3. ゲートウェイを起動する（`manifold gateway -c config`）。起動時にファイルからツールを読み込み、`spec` へのネットワークアクセスは発生しない
4. 上流の spec が変わったら `manifold openapi generate -c config` を再実行してコミットし直す。`tools.file` を使うとゲートウェイはライブの spec を読まず、コミット済みのファイルの内容で動き続け、起動時にはファイルの中身どうし（`tools` 節と埋め込んだ spec）の整合性しか確認しない。そのため再生成し忘れは起動時には検出されない。手順 5 の CI の `generate --check` で検出する
5. CI に `manifold openapi generate -c config --check` を追加する。上流 spec を変更したのに再生成し忘れた PR をマージ前に検出できる

**CI**: `--check` は `tools.file` が設定されているサーバーのみをチェックする（未設定のサーバーは stderr にメモを出してスキップされ、`--server` で 1 台に絞り込める）。各サーバーについてライブの spec からカタログを再構築し、コミット済みファイルと比較する: `source.sha256`（上流 spec の生バイト列）、`tools` セクション、そして埋め込まれた `spec` セクション（ゲートウェイが実際に実行時に使う internalize 済みドキュメント）—— `generatedBy` と `source.fetchedAt` は比較対象から除く。差分があれば（`tools` の一覧が同じでも spec 自体が変わっていれば、それだけで）exit 1 になる。埋め込まれた spec は `tools` セクションだけでなくランタイムのリクエスト構築にも使われるため。ファイルへの書き込みは一切行わない。GitHub Actions のステップ例:

```yaml
- name: Check generated OpenAPI tools files are up to date
  run: manifold openapi generate -c config --check
```

埋め込まれた spec に差分がある場合、`--check` はそのサーバーについて [oasdiff](https://github.com/oasdiff/oasdiff) による破壊的変更のサマリーもあわせて表示する。破壊的変更は影響を受ける MCP ツールとともに 1 行ずつ出力し、非破壊的な変更は件数のみ表示する（全件の一覧は後述の `openapi diff` を参照）。終了コードの扱いは変わらず、差分があれば破壊的かどうかに関わらず失敗する:

```text
server "petstore": drift detected (generated/petstore.yaml)
  spec changed (sha256 a31896bb… → 3958dc03…)
  embedded spec differs from what the live spec produces
  compatibility: 2 breaking changes (2 errors, 0 warnings), 2 non-breaking
    error    GET /pet/{petId} (getpetbyid)  new-required-request-parameter: added the new required `query` request parameter `verbose`
    error    POST /pet/{petId}/uploadImage (uploadfile)  api-path-removed-without-deprecation: api path removed without deprecation
  + added: listpets (GET /pet)
  - removed: uploadfile (POST /pet/{petId}/uploadImage)
  ~ changed: getpetbyid (inputSchema)
  run "manifold openapi generate" to update
```

#### ツールのアノテーション

OpenAPI / Swagger のツールには、HTTP メソッドから決まる MCP の [tool annotations](https://modelcontextprotocol.io/specification/2025-06-18/server/tools#tool-annotations) が付きます。

| メソッド | 種別 | `readOnlyHint` | `destructiveHint` | `idempotentHint` |
|---|---|---|---|---|
| `GET` / `HEAD` / `OPTIONS` / `TRACE` | `readOnly`（読み取り専用） | `true` | `false` | `true` |
| `POST` / `PUT` / `PATCH`（ほか） | `write`（書き込み） | `false` | `false` | `false` |
| `DELETE` | `destructive`（破壊的） | `false` | `true` | `false` |

operation に `x-mcp.annotations` 拡張を書くと上書きできます。`kind` はメソッドから決まるプリセットを置き換え、個別のヒント（`readOnlyHint`・`destructiveHint`・`idempotentHint`・`openWorldHint`）と `title` はさらにその上から上書きします。

```yaml
paths:
  /pets/search:
    post:
      operationId: searchPets
      x-mcp:
        annotations:
          kind: readOnly # readOnly | write | destructive
  /pets/{petId}:
    put:
      operationId: replacePet
      x-mcp:
        annotations:
          kind: destructive
          idempotentHint: true
          title: Replace a pet
```

未知の `kind` やキー、型の合わない値があると、その operation の `x-mcp.annotations` 全体を無視し、operation 名入りの警告ログを出します。ツールにはメソッドから決まる annotations が付きます。

#### Skills over MCP（`x-mcp.skills`）

「複数のツールをどう組み合わせて使うか」をツールの `description` に詰め込むと、`tools/list` が肥大化します。OpenAPI の spec のルートに `x-mcp.skills` で [Agent Skills](https://agentskills.io/) を宣言すると、Manifold が MCP の [Skills 拡張](https://modelcontextprotocol.io/seps/2640-skills-extension)（SEP-2640、`io.modelcontextprotocol/skills`）で配信します。スキルはツールではなくリソースとして公開するので、`tools/list` は増えません。

```yaml
openapi: 3.1.0
info: { title: Petstore, version: 1.0.0 }
x-mcp:
  skills:
    - name: adopt-pet                # 小文字英数と単一のハイフン、1〜64 文字
      description: ペットを検索して注文まで進める手順   # 1〜1024 文字
      instructions: |                # SKILL.md の本文。文字列か { $ref: ./SKILL.md }
        1. {{tool "findPetsByStatus"}} で available を探す
        2. {{tool "getPetById"}} で詳細を確認する
        3. {{tool "placeOrder"}} で注文する
      files:                         # 任意。補助ファイル: パス -> { $ref }
        references/status.md: { $ref: ./skills/adopt-pet/status.md }
      frontmatter:                   # 任意。frontmatter の追加項目（license・metadata など）
        license: Apache-2.0
```

- **ツールの参照**: `instructions` の中で `{{tool "<operationId>"}}` と書くと、`tools.overrides` を適用した後の、最終的に公開するツール名に置き換わります。本文は Go の [`text/template`](https://pkg.go.dev/text/template) なので、`{{` を文字として出すには `{{"{{"}}` と書きます。存在しない `operationId`、または `tools.exclude` や `tools.include` でカタログから外れた `operationId` を参照すると、`manifold openapi generate` と起動時にエラーになります。
- **`$ref`** は spec の場所を基準に解決します。ファイルの spec なら相対パス、http(s) の spec なら spec の URL を基準にした URL、または絶対の http(s) URL です。`configmap://` の spec では使えません（`instructions` を直接書いてください）。各 `$ref` は、そのスキルに残っている 16 MiB の予算までしか読みません（全体を読んでから判定はしません）。解決後の URL が spec と同じオリジン（スキーム・ホスト・ポート）になる `$ref` は、相対・絶対のどちらで書いても spec 自体と同じ方法で取得します（リダイレクトも同じオリジンの中だけ）。それ以外の http(s) の `$ref`（別オリジンや、ファイルの spec に書いた http(s) URL）は、運用者ではなく spec の作者が選んだ URL なので、`SKIP_SECURE_CLIENT=true` でもプライベート・ループバック・リンクローカルのアドレスへ接続しない厳格なクライアントで取得します。
- **検証**（generate と起動時）: Agent Skills 仕様の `name` の規約、1024 文字以内で空でない `description`、相対パスとして正規なファイルのパス（`SKILL.md` は予約）、`name` と `description` を `frontmatter` に重ねて書かないこと、SEP-2640 の上限（1 スキルあたり 512 ファイル・合計 16 MiB、`SKILL.md` を含む）。宣言が不正なら、`tools.file` が無くても起動を止めます。
- **配信するもの**: `SKILL.md` は `name`・`description`・`frontmatter` と、描画した `instructions` から組み立てます。各ファイルは `skill://<サーバー名>/<スキル名>/<パス>`（スキル自体は `.../SKILL.md`）のリソースで、`resources/read` で読めます。`skills/list` と `skills/get` は、スキルの frontmatter と、全ファイルの `sha256` の digest と size を配列で返します（ホストが検証・キャッシュできます）。`capabilities.extensions["io.modelcontextprotocol/skills"]` と `resources` は、サーバーが 1 つ以上のスキルを配信している間だけ宣言します。`x-mcp.skills` の無い spec のサーバーは変わりません。`resources/directory/read` は実装していません。
- **生成物**: `manifold openapi generate` は `$ref` を解決し、`tools.file` に `skills` 節（instructions のテンプレート、ファイルの内容、描画後の各ファイルの digest と size）を書きます。ゲートウェイは起動時に spec も `$ref` 先も必要としません。digest は起動時に照合します。`tools.overrides`・`tools.include`・`tools.exclude` を変えて描画後のツール名が変わった場合や、ファイルを手で編集した場合は、`generated skills are stale ... (run "manifold openapi generate")` で起動に失敗します。`manifold openapi generate --check` はスキルの追加・削除・変更（`$ref` 先のファイルだけの変更も）を差分として報告し、`manifold openapi diff` は参考情報の行として並べます（スキルは API ではないので `--fail-on` には影響しません）。
- **`tools.file` が無いとき**は、稼働中の spec からスキルを読み、`specRefresh` が spec や `$ref` 先のファイルの変更を取り込みます。リモートの `$ref` の取得に失敗した場合（一時的なエラー）は起動を止めません。そのサーバーのツールは通常どおり登録し、スキルは配信せず、警告をログに出します（`$ref` のクエリ文字列は出しません）。再試行するのは `specRefresh` だけです（既定では無効）。無効のままなら再起動するまでスキルは配信されず、警告にもそう書きます。有効なら次回のリフレッシュで再試行します。スキルの `$ref` の取得に失敗したリフレッシュは、spec の取得失敗と同じく丸ごと不成立にします。ツールもスキルも入れ替えないので（改名・削除されたツールを参照するスキルを配信しません）、次回のリフレッシュで再試行します。宣言・名前・`operationId`・上限・レンダリングの誤りと、ローカルの `$ref` ファイルが無い場合は、これまでどおり起動を止めます。
- **MCP バックエンド**: 上流の MCP サーバーのスキルをパススルーします（`skills/list`・`skills/get`、`skill://` の URI の `resources/list`・`resources/read`）。別のサーバーのスキルと衝突しないよう、URI にサーバー名を挟み（`skill://pdf/SKILL.md` は `skill://<サーバー名>/pdf/SKILL.md`）、上流へ渡すときは元に戻します。別のスキームの URI は書き換えません。上流が拡張を宣言していなければ、`skills/list` は空の一覧を返します。
- スキルのリソースは、MCP Apps のリソースと同じく `authz` の対象外で、エンドポイントの認証だけが掛かります。

#### 破壊的変更の検出（`openapi diff`）

`manifold openapi diff` は「この上流 spec の変更は MCP クライアントにとって安全か」を確認するためのコマンドです。`tools.file` が設定されている各サーバーについて（未設定のサーバーは stderr にメモを出してスキップ）、コミット済みの生成物ファイルに埋め込まれた spec（base）と、ライブの spec から今生成される spec（revision）を [oasdiff](https://github.com/oasdiff/oasdiff) の後方互換性チェックで比較し、変更ごとにレベル（`error` と `warning` は破壊的、`info` は非破壊的）と、その operation に対応する MCP ツール名を出力する。ファイルへの書き込みは一切行わない。

| フラグ      | デフォルト | 説明 |
| ----------- | ---------- | ---- |
| `--server`  | （全サーバー） | 対象を 1 サーバーに絞り込む |
| `--fail-on` | `ERR`      | このレベル以上の変更が 1 件でもあれば exit 1 にする: `ERR` / `WARN` / `INFO`。`""` または `NONE` を指定すると変更があっても失敗しない（読み込みエラーは引き続き失敗扱い） |
| `--format`  | `text`     | `text` / `json` / `markdown` |
| `--by-tool` | `false`    | 変更を一覧ではなく MCP ツールごとにまとめて出力する（後述） |

```bash
# error レベルの変更があれば失敗する（デフォルト）
manifold openapi diff -c config

# warning でも失敗させ、Markdown の表で出力する
manifold openapi diff -c config --fail-on WARN --format markdown

# レポートのみ（変更があっても失敗しない）
manifold openapi diff -c config --server petstore --format json --fail-on NONE

# どのツール呼び出しが壊れるかを確認する
manifold openapi diff -c config --by-tool
```

`text` の出力例:

```text
petstore: 2 breaking changes (2 errors, 0 warnings), 2 non-breaking
  error    GET /pet/{petId} (getpetbyid)  new-required-request-parameter: added the new required `query` request parameter `verbose`
  error    POST /pet/{petId}/uploadImage (uploadfile)  api-path-removed-without-deprecation: api path removed without deprecation
  info     -  api-version-not-bumped: a breaking change was detected but the version is still `1.0.0`
  info     GET /pet (listpets)  endpoint-added: endpoint added
```

spec に変更がないサーバーは `petstore: no API changes` と表示される。`json` はサーバー名をキーとするオブジェクトで、各サーバーに `breaking` / `errors` / `warnings` / `infos` の件数と、`{level, id, operation, message, tool}` からなる `changes` 配列を持つ（`api-version-not-bumped` のような `paths` 以外の変更では `operation` と `tool` は省略される）。`markdown` はサーバーごとに `### <server>` 見出しと表を出力するので、PR コメントやジョブサマリーにそのまま使える。

`--by-tool` を指定すると、同じ結果を MCP ツールごとにまとめて出力し、「どのツール呼び出しが壊れるか」がわかる。影響を受けるツールごとにステータスと最も高いレベルを表示し（深刻なものから順）、その下に変更をインデントして並べる。影響のないツールは出力せず、サマリー行の件数にのみ反映される。どのツールにも紐づかない変更（components、security、`api-version-not-bumped` など）は最後に `(spec-wide)` としてまとめる:

```text
petstore: 3 of 5 tools affected, 2 breaking changes (2 errors, 0 warnings), 2 non-breaking
  error    changed  getpetbyid (GET /pet/{petId})
    error    new-required-request-parameter: added the new required `query` request parameter `verbose`
  error    removed  uploadfile (POST /pet/{petId}/uploadImage)
    error    api-path-removed-without-deprecation: api path removed without deprecation
  info     added    listpets (GET /pet)
    info     endpoint-added: endpoint added
  (spec-wide)
    info     -  api-version-not-bumped: a breaking change was detected but the version is still `1.0.0`
```

ツールのステータスには、生成されるツール自体の差分（`generate --check` が表示するものと同じ比較）も反映される。`removed` はツールが生成されなくなったことを表し、呼び出しているクライアントはすべて壊れるため、oasdiff が何も報告していなくても（`operationId` の変更によるリネームなど）常に `error` として扱う。`added` は新しく追加されたツール、`changed` は oasdiff がその operation の変更を報告したか、生成された `inputSchema` が変わったツールを表す。oasdiff の報告がなく `inputSchema` だけが変わった場合（パラメータの description の変更など）は、レベル `none` とメモ付きで表示される。`json` はサーバーごとに `{affected, total, tools: [{name, operation, status, level, note?, changes: [{level, id, message}]}], specWide: [...]}` の形になり、`markdown` はサーバーごとに `Tool | Operation | Status | Level | Rule | Message` 列の表を 1 つ出力する（1 行 1 変更）。`--fail-on` は引き続き最も高いレベルと比較し、`removed` のツールは `error` として数える。

CI では再生成の前に実行しておくと、破壊的な上流変更を取り込む PR を、どのツールが壊れるかとあわせて検出できる:

```yaml
- name: Check upstream OpenAPI changes for breaking changes
  run: manifold openapi diff -c config --format markdown >> "$GITHUB_STEP_SUMMARY"
```

`>>` でリダイレクトしてもステップの終了コードは `manifold` のものなので、`ERR` レベルの変更があればジョブは失敗し、レポートはジョブサマリーに残る。Swagger 2.x の spec も比較できる。oasdiff は OpenAPI 3.x しか読めないため、比較のときだけ両側を OpenAPI 3.x に変換する。変換を使うのはここ（と `generate --check` の互換性サマリー）だけで、ツールは Swagger 2.x の文書から作る。

## 設定

設定ファイル（`config.yaml`）をカレントディレクトリまたは `config/` サブディレクトリに配置します。
設定値には `${VAR}` または `${VAR:-default}` 形式の環境変数展開が使えます。

### 設定ファイルの分割（`include`）

トップレベルの `include` に列挙した YAML ファイルの `mcpServers` と `agents` セクションを設定にマージできます（LiteLLM の include ディレクティブと同様）。

```yaml
# config.yaml
include:
  - serviceA.yaml       # このファイルからの相対パス（`mcpServers` / `agents` のみ記述可）
  - serviceB.yaml
  - services.d/*.yaml   # glob も可（辞書順でマージ）
gateway:
  port: 9998
  encryptKey: ${ENCRYPT_KEY}
sqlite:
  path: ./tmp/manifold.db
```

```yaml
# serviceA.yaml
mcpServers:
  notion:
    transport: http
    url: https://mcp.notion.com/mcp
    description: Notion MCP サーバー
```

```yaml
# serviceB.yaml
mcpServers:
  google:
    baseURL: https://www.googleapis.com/calendar/v3
    spec: https://example.com/calendar/openapi.yaml
    description: Google Calendar API
```

- include するファイルに書けるのは `mcpServers` と `agents` キーだけです。それ以外のキー（ネストした `include` を含む）はエラーになります。
- include したファイルはリスト順にマージされ、最後にメインの設定ファイル自身がマージされます（メインの値が優先）。名前の異なるサーバーはすべて登録され、同じ名前のサーバーが複数のファイルにある場合は設定がマージされます。
- map は再帰的にマージされ、リストやスカラー値は丸ごと置き換えられます。
- パスはメインの設定ファイルからの相対パスで、`${VAR}` 展開が使えます。存在しないファイルはエラーになります（一致なしの glob はエラーになりません）。

### MCP バックエンドへの接続

外部 MCP サーバーを Manifold 経由で公開します。

```yaml
gateway:
  port: 9999
  # openssl rand -base64 32
  encryptKey: ${ENCRYPT_KEY}

mcpServers:
  my-mcp-server:
    description: 外部 MCP サーバー
    transport: http
    url: http://localhost:8080/mcp

sqlite:
  path: ./tmp/manifold.db
```

バックエンドのツール（`tools/list` / `tools/call`）と prompts（`prompts/list` / `prompts/get`）をそのまま中継します。prompts capability を広告しないバックエンドでは、`prompts/list` は空の一覧を、`prompts/get` は unknown prompt エラーを返します。prompts にはツールの使い方の指示が含まれうるため、`authz` はツールと同じ判定で prompts にも掛かります（[input / data の契約](#input--data-の契約) 参照）。`tools.include` / `exclude` / `overrides` は適用されません。また、バックエンドからの `notifications/prompts/list_changed` は中継しません。

### MCP Apps（`apps`）

MCP バックエンド（`http` / `stdio`）は [MCP Apps](https://modelcontextprotocol.io/docs/extensions/apps) を提供できます。ツールの `_meta.ui.resourceUri` に `ui://` リソース（`text/html;profile=mcp-app`）を指定し、ホストがそれを描画する仕組みです。Manifold は `resources/list`・`resources/templates/list`・`resources/read` をバックエンドへ転送し、これらのエンドポイントで `resources` capability を広告します。

呼び出し元が MCP Apps に対応しているかで返す内容が変わります。

- **対応ホスト**: バックエンドの `tools/list` を `_meta.ui` を含めてそのまま返します。
- **それ以外のホスト**: `tools/list` から `_meta.ui` を取り除き、UI からしか呼ばないツール（`_meta.ui.visibility` に `"model"` を含まないもの）を外します。

ホストは `capabilities.extensions["io.modelcontextprotocol/ui"]` で対応を申告します。Manifold は MCP を Stateless な HTTP で配信するため、申告が分かるのはホストがリクエストごとに送ってくる場合（プロトコル `2026-07-28` 以降）だけです。それより前のホストが `initialize` で申告した内容は、次のリクエストでは分かりません。`apps: true` にすると、リクエストに申告が無いホストも MCP Apps 対応とみなします。

```yaml
mcpServers:
  browser:
    description: 画面表示付きの Chrome DevTools
    transport: stdio
    command: browser-mcp
    apps: true
```

バックエンドに対しては、`http` バックエンドには呼び出し元を対応とみなしたときだけ（`initialize` で）MCP Apps 対応を伝えます。`stdio` バックエンドは全呼び出し元で1セッションを共有するため常に伝え、非対応の呼び出し元には Manifold が UI を取り除きます。そうした呼び出し元のために、UI 付きのツールもテキストの内容を返すようにしてください。

リソースはツールの認可・`tools.include` / `exclude` の対象外で、エンドポイントの認証のみが掛かります。

### A2A エージェントへの接続

[A2A（Agent2Agent）](https://a2a-protocol.org/)エージェントを Manifold 経由で公開します。`agents` の各エントリは `mcpServers` と同じく `/mcp/<name>` で提供されます（[`agents.<name>`](#agentsname) 参照）。

```yaml
agents:
  translator:
    url: https://translator.example.com   # Agent Card は <url>/.well-known/agent-card.json から取得
    description: |
      翻訳エージェント。呼び出し元のセッション ID を必ず sessionId に渡すこと。
      _meta.a2a.state が input-required のときは、同じ sessionId と返ってきた taskId で続きを送ること。
    skills: [translate, summarize]        # 任意: このスキルだけをこの順で公開
    timeout: 30s                          # 任意: message/send 1 回のタイムアウト（既定 60s）
    oauth2:
      clientID: ${TRANSLATOR_CLIENT_ID}
      clientSecret: ${TRANSLATOR_CLIENT_SECRET}
      authURL: https://auth.example.com/authorize
      tokenURL: https://auth.example.com/token
```

- `skills` は、Agent Card のスキルのうちツールにするものを絞ります。列挙したスキル ID だけを列挙した順に公開し、Card にない ID は警告ログを出して読み飛ばします（起動には影響しません）。`skills` を省略すると Card の全スキルを公開します。公開していないスキルは呼び出せません。`tools/call` は、Card にないスキルと同じ `unknown skill` エラーを返します。
- Manifold は `url`（と `agentCardPath`。既定 `/.well-known/agent-card.json`）から **Agent Card**（v0.3・v1.0 の両形式）を取得し、メッセージは Card に書かれたエンドポイントへ送ります。`url` 自体をメッセージの送信先には使いません。Card は起動時に取得を試み（失敗しても警告ログのみ）、必要なら最初のリクエストで取り直し、以降はプロセスが終了するまでキャッシュします。
- 公開対象の **スキル**（`skills` を設定しない限り Card の全スキル）が 1 つずつ MCP ツールになり、ツール名はスキル ID です。ツールの description は `description`（呼び出し元エージェントへの指示文）の後に、Card のスキル名・説明・タグ・例が続きます。`/mcp/list?tools=true` はスキルの一覧を返します。
- `tools/call` の引数: `sessionId`（**必須**。呼び出し元エージェントのセッション ID で、A2A の `contextId` として転送）、`taskId`（任意。`input-required` の続きなどタスクを継続するとき）、および `message`（テキスト）・`data`（JSON オブジェクト。data パートとして送信）・`files`（各要素は OpenAPI のファイル入力と同じ書き方 — base64 文字列 / URL、または `{url|base64|text, filename, contentType}`。[バイナリのフィールドとレスポンス](#バイナリのフィールドとレスポンス) 参照）のうち 1 つ以上。message のテキストはそのまま送られ、選ばれたスキル ID はメッセージの `metadata.skillId` に入れます（A2A にはリクエスト単位でスキルを指定するフィールドがないため）。
- 結果: text・data パートはテキスト content になり（data パートは `structuredContent` にも入ります。常に JSON オブジェクトで、オブジェクト 1 つならそのまま、配列または複数なら `{"items": [...]}`、スカラー 1 つならテキストのみ）、ファイル URL はリソースリンク、ファイルのバイト列は OpenAPI のバイナリレスポンスと同じ扱い（[`storage`](#storage) 設定時はアップロードしてリソースリンク、未設定ならインライン）になります。`_meta.a2a` には `protocolVersion`・`contextId`・`taskId`・`state`（`completed`、`input-required` など）・`messageId`・`artifacts` の一覧が入ります。タスクが `failed` / `rejected` のときは `isError` の結果になります。
- 認証（`authValue` / `oauth2` / `tokenExchange`）、`headers`、[ツール認可](#ツール認可opa-サイドカー)は `mcpServers` と同様に動作します。ポリシーへの入力は `server=<name>`、`service=<service.code、既定は name>`、`tool=<スキル ID>` です。
- ストリーミング（`message/stream`）、タスクのポーリング、push 通知は使いません。すべての呼び出しはブロッキングの `message/send` です。

#### サービスにエージェントをぶら下げる

サービスに属するエージェントをそのサービスの利用者へ渡したいときは、その `mcpServers` エントリの `agents` に書きます（`reverse` 以外のどのトランスポートでも、OpenAPI モードでも可）。サービスはこれまでどおり `/mcp/<name>` で提供され、設定も変わりません。`tools/list` は、サービス自身のツールに**各エージェントの公開スキルごとに 1 つのツール**を加えたものを返します。

```yaml
mcpServers:
  billing:                       # これまでどおり設定するサービス
    transport: http
    url: https://billing.example.com/mcp
    description: 請求サービス
    agents:                      # このサービスにぶら下げる A2A エージェント
      translator:
        url: https://translator.example.com
        description: 翻訳に使う。
        skills: [translate]      # 任意
        timeout: 30s
      reviewer:
        url: https://reviewer.example.com
        description: レビューに使う。
```

- ツール名は `<agent>__<skill>`（アンダースコア 2 つ）で、例は `translator__translate` です。この名前への `tools/call` は、トップレベルの `agents` のスキルツールと同じく、そのエージェントのスキルへの `message/send` になります。`sessionId`・`taskId`・`message` / `data` / `files` や結果の形式も上記と同じです。
- 並び順は、サービス自身のツールが先、続いてエージェントが名前順、各エージェントのスキルは Card の順（`skills` を設定した場合はその順）です。`/mcp/list?tools=true` も同じ一覧を返します。ぶら下げたエージェントの `<agent>__` で始まらない名前の `tools/call` は、これまでどおりサービスへ渡ります。
- 名前の衝突: ぶら下げたエージェントのツール名がサービス自身のツールと同じ場合（例: サービスに `translator__translate` というツールがあり、エージェント `translator` に `translate` スキルがある）、サービスのツールが優先されます。一覧には 1 つだけ載り、`tools/call` はサービスへ届き、エージェントの衝突したスキルは警告ログを出して一覧から外れます。解消するにはエージェントの名前を変えてください。
- Agent Card を取得できないエージェントは、エラーログを出して `tools/list`（と `/mcp/list?tools=true`）から除外されます。サービス自身のツールと他のエージェントのツールは返り、Card は次のリクエストで取り直します。
- これらのエージェントでは `oauth2` は使えません。OAuth のフローはサーバー単位で、RoundTripper が転送するのは呼び出し元のサーバー単位の上流トークンなので、エージェント個別の `oauth2` クライアント設定は黙って無視されてしまうためです。`authValue`・`tokenExchange`・`headers` を使うか、トップレベルの `agents` に書いてください。理由の詳細は `docs/design/service-agents.ja.md` を参照してください。
- `transport: reverse` では使えません（reverse のサーバーはユーザーごとに reverse ゲートウェイが解決します）。
- [ツール認可](#ツール認可opa-サイドカー)には、サーバー名・そのサービスコード・組み立てたツール名（`server=<サーバー>`、`service=<サーバーの service.code>`、`tool=<agent>__<skill>`）が渡ります。そのため同じポリシーがサービス自身のツールとエージェントのスキルの両方に適用され、`tools/list` もそれに従って絞り込まれます。

### サーバーをサービスでまとめる（`service`）

1 つのサービスが MCP サーバー・OpenAPI・A2A エージェントなど複数の API 群を提供することはよくあります。`service` を使うと、それらの `mcpServers` / `agents` のエントリを 1 つのサービスコードでまとめられます。[ツール認可](#ツール認可opa-サイドカー)ではトップキーを列挙する代わりに、サービス単位で許可できます。

```yaml
mcpServers:
  billing-api:
    description: 請求 REST API
    baseURL: https://billing.example.com/api
    spec: https://billing.example.com/openapi.yaml
    service:
      code: billing       # ポリシーには input.service として渡る
      name: 請求サービス   # UI などでの表示名（/mcp/list）
  billing-mcp:
    transport: http
    url: https://billing.example.com/mcp
    description: 請求 MCP サーバー
    service:
      code: billing       # name 省略時は billing-api の「請求サービス」が使われる
agents:
  billing-assistant:
    url: https://billing-agent.example.com
    description: 請求に関する質問に使う。
    service:
      code: billing
```

- `service.code` の既定はそのエントリ自身の名前（トップキー）です。`service` を書かない既存の設定では、サーバー 1 つがそのまま 1 サービスになります。文字種はサーバー名と同じ（英数字・`_`・`-`）です。
- `service.name` は表示専用で、既定はコードと同じです。同じコードを持つエントリ同士で異なる名前を設定するとエラーになります。省略したエントリは、同じサービスの他のエントリに設定された名前を使います。
- URL パス（`/mcp/{name}`）や OAuth エンドポイントなど、サーバー名をキーにする仕組みはそのままです。`service` が追加するのは authz の判定 input の `input.service` と、`/mcp/list` の各エントリの `service` だけです。
- `mcpServers.<name>.agents` 配下のエージェントに設定した `service` は無視されます。スキルはそのサーバーのツールとして並ぶため、サーバーのサービスに属します。

ポリシーで `<server>/<tool>` の代わりに `<service>/<tool>` を照合すれば（[`examples/opa/policy.rego`](examples/opa/policy.rego) と比較）、`billing/*` の 1 パターンで 3 つのエントリすべてを許可できます。

```rego
allow if {
	some group in input.groups
	some pattern in data.policies[group].tools
	glob.match(pattern, ["/"], sprintf("%s/%s", [input.service, input.tool]))
}
```

### OpenAPI / Swagger バックエンドへの接続

OpenAPI 仕様から MCP ツールを自動生成します。

```yaml
gateway:
  port: 9999
  encryptKey: ${ENCRYPT_KEY}

mcpServers:
  my-api:
    description: サンプル REST API
    spec: https://example.com/api/openapi.json
    baseURL: https://example.com
```

### OAuth 2.0 認証付きの OpenAPI バックエンド

```yaml
gateway:
  port: 9999
  encryptKey: ${ENCRYPT_KEY}

mcpServers:
  my-api:
    description: OAuth 認証付き API
    spec: https://example.com/api/openapi.json
    baseURL: https://example.com
    oauth2:
      clientID: YOUR_CLIENT_ID
      clientSecret: YOUR_CLIENT_SECRET
      authURL: https://example.com/oauth/authorize
      tokenURL: https://example.com/oauth/token
      scopes:
        - read
        - write

redis:
  addrs:
    - "${REDIS_ADDRS:-localhost:6379}"
  db: ${REDIS_DB:-0}
```

### OpenAPI バックエンドの prompts（`prompts`）

OpenAPI の spec には MCP の prompts を表す仕組みが無いため、OpenAPI モードのサーバーは `spec` とは別の prompts 定義ドキュメントから prompts を返せます。`mcpServers.<name>.prompts` に取得元をどちらか1つ指定します。

- **`url`**: `prompts/list`・`prompts/get` のたびに、この絶対 http(s) URL からドキュメントを取得します。バックエンドはゲートウェイのリリースと合わせずに prompts を変更できます。リクエストにはツール呼び出しと同じ認証（`authValue` / `oauth2` / `tokenExchange`）と `headers` が付きます。取得に失敗した場合は呼び出し元にエラーを返します。
- **`file`**: 起動時にドキュメントを読み込み（読めない・不正な場合は起動に失敗します）、変更されるたびに読み直します。ディレクトリを監視するため、`..data` シンボリックリンクの張り替えで更新される Kubernetes の ConfigMap のボリュームマウントも再起動なしで反映されます。不正な内容に変わった場合はログに出し、直前の prompts を返し続けます。

```yaml
mcpServers:
  petstore:
    description: Swagger Petstore
    spec: https://petstore3.swagger.io/api/v3/openapi.json
    prompts:
      file: /etc/manifold/prompts/petstore.yaml   # または url: https://petstore.example.com/mcp-prompts.yaml
```

ドキュメントは YAML または JSON（最大 1 MiB）です。

```yaml
prompts:
  - name: summarize_pet
    title: Summarize a pet            # 省略可
    description: Summarize a pet's profile
    arguments:
      - name: petId
        description: ID of the pet
        required: true
      - name: tone
    messages:                         # role は user または assistant
      - role: user
        content: "Summarize the pet {{.petId}}.{{if .tone}} Tone: {{.tone}}.{{end}}"
```

`content` は Go の [`text/template`](https://pkg.go.dev/text/template) で、引数を名前で参照します（`-` を含む名前は `{{index . "pet-id"}}`）。必須引数が無い場合は invalid params エラーになり、省略された任意引数は空文字列に展開されます。`authz` はツールと同じ判定でこれらの prompts にも掛かります（[input / data の契約](#input--data-の契約) 参照）。`tools.include` / `exclude` / `overrides` は適用されません。

### 公開するツールの選択（`tools.include` / `exclude` / `overrides`）

OpenAPI から生成した API は、エージェントが必要とするより遥かに多くのツールを持ちがちです。`tools.include` / `tools.exclude` には元のツール名に照合する [`path.Match`](https://pkg.go.dev/path#Match) の glob パターンを書きます。`include` のいずれかに一致し（`include` が空なら常に一致）、`exclude` のどれにも一致しないツールが公開されます。`tools.overrides` は元のツール名をキーに、ツールの名前や説明を置き換えます。すべての種類のサーバー（OpenAPI・MCP バックエンド・`agents` で単独公開した A2A エージェント・WebMCP）で使えます。

OpenAPI / Swagger のサーバーでは `tools.exclude` はもう一歩踏み込んで、カタログ構築の時点で適用されます。各 operation の `operationId` と、そこから導出した（小文字の）ツール名の両方に照合するので、`"deletePet"` でも `"deletepet"` でも書けます。`operationId` が無い operation は、ツール名の元になる `<method>_<path>` 形式の導出 ID（例: `get__pets_{id}`、これがそのままツール名になります）に照合します。一致した operation はツール化されません。`tools/list` にも `manifold openapi tools` にも生成物 `tools.file` にも現れず、`openapi diff` / `specRefresh` にはその変更を対応付けるツールが無くなります。spec 自体は変更しないため、除外した operation の変更も検出自体は引き続き行われます（下記参照）。`include` と `overrides` は従来どおりツール一覧を返す時点で適用されます。

```yaml
mcpServers:
  petstore:
    description: Swagger Petstore
    spec: https://petstore3.swagger.io/api/v3/openapi.json
    tools:
      include: ["get*", "find*", "addpet"]
      exclude: ["*inventory*"]
      overrides:
        getpetbyid:
          name: get_pet
          description: Look up a single pet by its numeric ID.
        documents:          # tool で元のツール名を明示すれば、キーは任意の名前でよい
          tool: listDocuments
          name: list_documents
```

- リネームしたツールは新しい名前でしか呼べません。新しい名前が別のツールの元の名前と同じ場合は、リネームした側が優先され、もう一方は隠れます。
- 絞り込みは authz より前に行われるため、authz と `/mcp/list?tools=true` はすべて公開名だけを見ます。OPA のポリシーも公開名で書いてください。
- 絞り込みで外したツールは、存在しないツールとまったく同じに振る舞います（`unknown tool`）。
- `tools.file` と併用する場合、`exclude` は `manifold openapi generate` の時点で適用され、ゲートウェイが起動時にファイルからカタログを再構築する際にも同じリストが適用されます。そのため `exclude` を変えるとコミット済みのファイルは stale になります（`generated tools are stale … (run "manifold openapi generate")`）。再生成してください。ただし、除外対象のツールがまだ載っているファイルは例外として扱います。たとえば 1.25.0 より前の `generate`（まだ `exclude` を適用していなかった）で生成したファイルや、パターンを追加した後に再生成していないファイルです。`exclude` を外して構築したカタログと一致すれば、ゲートウェイは起動し、除外対象のツールを外したうえで再生成を促す警告ログを出します。`manifold openapi generate --check` は従来どおり厳密に判定し、stale として報告します。
- 除外した operation に対して `openapi diff` や `specRefresh` が検出した破壊的変更は、引き続き報告され `--fail-on` / `rejectOn` の判定にも含まれます。対応するツールは無いため、`--by-tool` では `(spec-wide)` に入ります。
- reverse（WebMCP）サーバーでは絞り込みはタブ由来のツールだけに適用されます。`create_pairing_code` はゲートウェイ自身が登録するツールなので、`include` に一致しなくても常にその名前で公開され、ペアリングは引き続き行えます。同様に `mcpServers.<name>.agents` の `<agent>__<skill>` ツールも絞り込み・リネームの対象になりません。絞り込みはサービス自身のツールだけに適用され、名前がたまたま `<agent>__` で始まるサービスのツールも対象になります。

### ツールの結果を絞り込む（`tools.resultFilter`）

ツールの結果は、エージェントが必要とする量よりずっと大きいことがよくあります（一覧 API が全フィールドを返す、など）。`tools.resultFilter` を有効にすると、エージェントは呼び出しごとに [JMESPath](https://jmespath.org/) の式を渡して、結果のうち必要なフィールドだけを受け取れます。JMESPath は AWS CLI や Azure CLI の `--query` と同じ言語なので、エージェント（LLM）は説明なしで書けます。

```yaml
mcpServers:
  github:
    description: GitHub
    transport: http
    url: https://api.githubcopilot.com/mcp/
    tools:
      resultFilter:
        enabled: true
```

有効にしたサーバーでは次のように動きます。

1. `tools/list` で、各ツールの input schema に文字列の引数 `_jmespath` が足されます。
2. エージェントが `tools/call` の引数に `_jmespath` を入れると、ゲートウェイはそれを取り除いてからバックエンドを呼びます（バックエンドには届きません）。
3. 結果に含まれる JSON に式を適用し、式の結果だけを返します。

```jsonc
// tools/call の params
{"name": "list_issues", "arguments": {"repo": "acme/app", "_jmespath": "items[].{number: number, title: title}"}}

// 結果の content[0].text
[{"number":12,"title":"Fix login"},{"number":15,"title":"Add docs"}]
```

式でできるのは、返すフィールドを選ぶことです。条件で絞る構文と、位置・件数で絞る構文は、`features` でツールごとに有効にします。集計・並べ替え・変換などの関数（`length()`、`sort_by()` など）は使えません。

| できること | 式の例 | 使えるツール |
| ---------- | ------ | ------------ |
| フィールドを選ぶ | `items[].{id: id, title: title}`、`items[].labels[].name`、`user.login` | 対象の全ツール |
| 条件で絞る | ``items[?state=='open' && comments > `10`].title`` | `features.conditions` に挙げたツール |
| 位置・件数で絞る | `items[0]`、`items[:5]` | `features.indexing` に挙げたツール |

```yaml
mcpServers:
  github:
    # ...
    tools:
      resultFilter:
        enabled: true
        argument: _jmespath              # 式を渡す引数の名前（既定）
        include: ["list_*", "search_*", "get_*"]  # 対象のツール（既定は全ツール）
        exclude: ["get_file_contents"]
        features:
          conditions: ["list_*", "search_*"]  # 条件で絞る構文を使えるツール
          indexing: ["list_*"]                # 位置・件数で絞る構文を使えるツール
```

- `include` / `exclude` と `features` の値は `tools.include` / `exclude` と同じ glob で、**元のツール名**に照合します（`overrides` でリネームしていても元の名前）。
- `features.conditions` / `features.indexing` は、書かなければどのツールでも無効です。`["*"]` で対象の全ツールに有効になります。
- 足した引数の説明には、結果にどんなフィールドがあるかが分かる場合、その一覧が載ります（`Result fields: items[]{id, title, user{login}}, total.`）。エージェントは、どんなフィールドがあるかを知っていて初めて、必要なものだけを指定できます（下の[結果のフィールド一覧](#引数の説明に載る結果のフィールド一覧)を参照）。
- 説明には、そのツールで使える構文と使えない構文も載ります。エージェントは使えない構文を試さずに済みます。
- 説明は対象の全ツールの `tools/list` に載ります（フィールド一覧は 1 ツールあたり最大 1024 バイト）。結果が大きいツールだけを `include` すれば、`tools/list` を小さく保てます。

動きの詳細:

- **適用する対象**: 結果の `structuredContent` と、JSON のオブジェクトか配列であるテキスト（`content` の `text`）。それぞれに同じ式を適用します。JSON でないテキスト・画像・リソースリンクはそのまま返ります（32 MiB を超えるテキストの扱いは、下の「評価の上限」を参照）。式は `_jmespath` を付けずに呼んだときに見える JSON に対して書きます。OpenAPI のツールのレスポンスが `application/json` の配列の場合は `{"items": [...]}` に包まれているので、`items[...]` から始めます。`profile` パラメータが `application/json` のメディアタイプ（`application/hal+json; profile="application/json"`）も同じです。それ以外の JSON のメディアタイプ（`profile` の無い `application/hal+json` など）の配列は配列のまま返るので、`[...]` から始めます。
- **返し方**: 式の結果を、空白のない JSON のテキストで返します。バックエンドが `structuredContent` を返していた場合は `structuredContent` でも返します。オブジェクトはそのまま、配列やスカラーは `{"result": ...}` に包みます（`structuredContent` はオブジェクトでなければならないため）。キーの順序と数値の表記は元の JSON のままで、2^53 を超える整数の ID も桁を失いません。（MCP バックエンドの `structuredContent` は、`_jmespath` の有無によらず、ゲートウェイに届く時点で数値が 64 ビットの浮動小数点数に丸められています。バックエンドが同じ JSON をテキストでも返していれば、絞り込んだ結果の桁はテキストから取ります。`structuredContent` だけを返す場合は、丸められたままです。「同じ JSON」とは、テキストの全体と `structuredContent` が、数値を丸めれば同じ値になることです。丸めると同じになる整数だけが違う 2 つの文書を意図して返すバックエンドでは、`structuredContent` にテキスト側の値が入ります。）
- **式を渡さなければ**（空文字列・`null` も同じ）、今までどおり結果の全体が返ります。
- **式の誤り**: 構文エラー、そのツールで有効にしていない構文、関数の呼び出しは、バックエンドを呼ぶ前に `isError: true` の結果で返します（`invalid _jmespath: functions are not supported (length()): an expression can only select and filter at offset 0. The tool was not called.`）。呼び出しの後に失敗するのは、下記の評価の上限を超えたときだけです。このときバックエンドの呼び出し自体は完了しており、メッセージにもそう書かれます。
- **`null` になったとき**: 式が `null` を返すのは、たいてい最上位のキーの見当が外れているときです。結果の形を添えて返すので（`_jmespath returned null. The result is an object with keys: items, total.`）、エージェントは全体を取り直さずに式を直せます。識別子として書けないキーは、式に書く形（`"x-rate"`）で示します。結果を `structuredContent` でも返す場合は、同じ文を `hint` として添えます（`{"result": null, "hint": "..."}`）。
- **エラーの結果**（`isError: true`）は絞り込まず、そのまま返します。
- **`outputSchema`**: `include` / `exclude` で対象になったツールでは、`tools/list` から外します。式を渡した呼び出しの結果は式が選んだ形になり、ツールのスキーマには合わなくなります。TypeScript / Python の SDK は、広告された `outputSchema` に合わない `structuredContent` を拒否します。スキーマが伝えていたフィールドは、代わりに引数の説明に載せます（[結果のフィールド一覧](#引数の説明に載る結果のフィールド一覧)を参照）。`structuredContent` は今までどおり返します。あるツールの `outputSchema` を残したい場合は、そのツールを `exclude` で対象から外してください。

**使える JMESPath の構文**:

- **フィールドの選択（常に使える）**: フィールド（`a.b`、`"x-rate"`）、射影（`items[*].id`、`by_id.*.name`）、平坦化（`items[].labels[]`）、複数選択（`{id: id, author: user.login}`、`[id, title]`）、パイプ（`|`）、リテラル（`'text'`、`` `1` ``）。
- **条件（`features.conditions`）**: `[?条件]` と、比較（`==` `!=` `<` `<=` `>` `>=`）・論理（`&&` `||` `!`）の演算子。AWS CLI が使う Python 版と同じく、大小比較は文字列どうしでも使えます（`items[?created_at >= '2024-01-01']`）。数値は丸めずに比べるので、2^53 を超える整数の ID も正しく比較できます。
- **位置・件数（`features.indexing`）**: 添字（`items[0]`、`items[-1]`）とスライス（`items[:5]`、`items[::2]`）。条件で絞った結果の先頭を取るには、パイプで区切ります（`items[?state=='open'] | [:5]`）。

**評価の上限**: 式は呼び出し元が書く外部入力なので、評価には上限があります。式は 4096 バイトまで。評価の作業量と、評価が作る値に使うメモリは、結果の大きさに比例した上限で打ち切ります（`[@,@][]` を `|` でつないで結果を倍々に増やす式や、要素ごとに新しいオブジェクトを何重にも作る式は、途中でエラーになります）。式の結果が元の JSON より 64 KiB を超えて大きくなる場合はエラーにします。32 MiB を超える JSON と、値が 2,097,152 個を超える JSON もエラーにします（それほど大きな結果は絞り込めません。`_jmespath` を付けずに呼ぶか、リクエストを絞ってください）。32 MiB を超えるテキストは全体を読みません。先頭 64 KiB の中に JSON の構文の誤りが見つかれば（`[INFO]` で始まるログなど）、ほかの JSON でないテキストと同じくそのまま返します。それ以外（先頭 64 KiB が、値の途中で終わる場合も含めて、そこまで JSON として読める）は、32 MiB を超える JSON と同じくエラーにします。呼び出し元が切断したら、評価は途中でやめます。

その他:

- バックエンドのツールが `argument` と同じ名前の引数を持つ場合は、ゲートウェイの引数が優先されます（バックエンドの引数は呼び出し元から使えなくなり、警告ログが出ます）。`argument` を別の名前にするか、そのツールを `exclude` してください。`include` / `exclude` で対象から外したツールでは、同じ名前の引数もそのままバックエンドへ渡ります。
- ツールの input schema が引数の数を制限している場合（`maxProperties`）は、足した引数の分として、広告する上限を 1 増やします。バックエンドには `_jmespath` を除いた呼び出しが届き、バックエンド自身の上限が適用されます。
- 絞り込みはサーバー自身のツールだけが対象です。`mcpServers.<name>.agents` の `<agent>__<skill>` ツールと、reverse（WebMCP）サーバーの `create_pairing_code` は絞り込みません。
- MCP Apps の UI を持つツールには、`tools/list` で引数を足しません（結果を UI が描画に使うため）。それでも呼び出し元が `_jmespath` を送ってきた場合は絞り込みます（ツール自身が同じ名前の引数を持つ場合は、上と同じくゲートウェイの引数が優先されます）。`tools/call` からは、そのツールが UI を持つかがゲートウェイには分からないためです。同じ理由で、`outputSchema` も他の対象ツールと同じく外します。結果と `outputSchema` をそのまま残したい場合は、そのツールを `exclude` してください。
- 絞り込みは authz・ガードレール・監査ログより内側で行います。authz はツール名で判定するので式には左右されません。ガードレール（`post_call`）は絞り込み後の結果を検査し、監査ログ（`includeArguments`）には呼び出し元が送った式が残ります。`manifold openapi tools` と生成物（`tools.file`）に `_jmespath` は現れません（`tools/list` を返す時点で足すため）。
- 絞り込むのはゲートウェイです。バックエンドは今までどおり全体を返すので、減るのは呼び出し元へ返す量（エージェントのコンテキスト）で、バックエンドとの通信量ではありません。
- 複数レプリカで使う場合は、全レプリカを対応バージョンにしてから有効にしてください。未対応のレプリカは `_jmespath` をそのままバックエンドへ渡します。

#### 引数の説明に載る結果のフィールド一覧

フィールドの一覧は、GraphQL のスキーマのように、エージェントに何を選べるかを伝えます。

```
Result fields: items[]{id, labels[]{name}, title, user{id, login}}, total.
```

- **表記**: `[]` は配列、`{}` はオブジェクトのフィールド、`...` は載せていないフィールドがあることを表します（`user{...}`）。結果そのものが配列のときは、`[]` から始まります（`[]{id, name}`）。名前は式に書く形で載せるので、識別子として書けない名前は引用符つきになります（`"x-rate"`）。並びは名前順です。上の一覧からは、たとえば `items[].{id: id, author: user.login}` と書けます。
- **何から作るか**: OpenAPI のサーバーでは、spec のレスポンス定義から作ります。JSON のボディを宣言している最も小さい `2xx` のステータスを読みます（個別のステータスが無ければ範囲指定の `2XX`。`application/json` を優先）。`application/json` の配列のボディは、ツールが返す `{"items": [...]}` に合わせて `items[]{...}` と載せます。それ以外のツール（MCP バックエンド、WebMCP のタブ）では、バックエンドが広告する `outputSchema` から作ります（ゲートウェイは、`tools/list` から外す前にこれを読みます）。どちらも無いツールには一覧を載せません。その場合も、式の結果が `null` になれば結果の形が返ります。
- **スキーマの読み方**: `$ref` をたどり、`allOf` / `anyOf` / `oneOf` の枝はまとめて載せます。自分自身へ戻る参照は、そこで止めます（`parent{...}`）。`writeOnly` のプロパティは載せません。`outputSchema` では、同じ文書の中を指す `$ref`（`#/$defs/...`）だけをたどります。
- **上限**: 一覧は 1 ツールあたり最大 1024 バイトです。浅い階層を先に載せ、収まらない階層は、収まる分だけ載せて残りを `...` と省きます（`items[]{id, title, ...}`）。64 バイトを超える名前は載せません。読む深さは 6 階層までです。
- 一覧はスキーマから作るもので、実際のレスポンスから作るものではありません。バックエンドが違う形を返した場合は、上の `null` の手がかりに実際の形が出ます。
- 一覧は `manifold openapi tools` と生成物（`tools.file`）には出ません。`tools/list` を返す時点で足し、spec の再取得ではツールと一緒に更新されます。

### 監査ログ（`audit`）

```yaml
audit:
  enabled: true
  output: /var/log/manifold/audit.jsonl   # stdout・stderr（デフォルト）・ファイルパス
  includeArguments: false                 # 引数には個人情報や秘密情報が含まれうる
```

`tools/call` ごとに、アプリケーションログとは別に JSON を 1 行書きます。

```json
{"time":"2026-10-03T05:00:00Z","level":"INFO","msg":"audit","event":"tool_call","server":"petstore","service":"petstore","tool":"get_pet","outcome":"success","duration_ms":42,"user":"alice","groups":"dev","token":"9f86d081884c"}
```

- `outcome` は `success`・`tool_error`（ツールがエラーの結果を返した）・`denied`（authz が拒否した）・`error`（存在しないツール、バックエンドの障害など）のいずれか。後ろの 2 つでは `error` にメッセージが入ります。
- `user` / `groups` は `authz.headers.userID` / `userGroups` のヘッダーがあればその値です（authz が無効でも記録する）。`token` は呼び出し元の bearer トークンの SHA-256 の先頭 12 桁（16 進）で、トークン自体を残さずに呼び出しを突き合わせられます。
- `identity` は reverse（WebMCP）サーバーが呼び出しの振り分けに使った identityKey です（static ペアリングなら `static`、remote ペアリングなら解決したユーザー）。これらのエンドポイントは JWT を検証しないため `user` / `groups` / `token` は空になり、呼び出し元を示すのはこの項目だけです。

#### 秘密情報を伏せる（`audit.redact`）

記録を書く前に、記録する `arguments` と `error` から秘密情報を `[REDACTED]` に置き換えます。外部は呼ばず、プロセス内で処理します。

- **キー名**: キー名が `password`・`passwd`・`secret`・`token`・`apikey`・`authorization`・`cookie`・`privatekey`・`credential`・`credentials` のいずれかで終わる引数の値を、階層を問わず伏せます。大文字小文字と `-`・`_`・`.` は無視します（`githubToken`・`client_secret`・`X-Api-Key` は一致し、`max_tokens` は一致しません）。`redact.keys` でこの一覧に名前を足せます。
- **パターン**: `redact.patterns` は正規表現（Go の RE2）で、文字列の引数の値とエラーメッセージの中の一致した部分を伏せます。

```yaml
audit:
  enabled: true
  includeArguments: true
  redact:
    keys: [ssn, cardNumber]
    patterns:
      - '[\w.+-]+@[\w-]+\.[\w.]+'  # メールアドレス
      - 'AKIA[0-9A-Z]{16}'            # AWS のアクセスキー ID
```

### ガードレール（`guardrail`）

ガードレールは、authz と同じくゲートウェイを通る `tools/call` を検査します。引数はバックエンドへ送る前（`pre_call`）、結果のテキストは呼び出し元へ返す前（`post_call`）に検査します。`mode` に `resource_read` を指定すると、`resources/read` の結果も検査します。ガードレールの API には標準化された仕様が無いため、Manifold は [LiteLLM の Generic Guardrail API](https://docs.litellm.ai/docs/adding_provider/generic_guardrail_api) の形で呼び出します。LiteLLM 向けに作られたガードレールのサービスはそのまま使え、AWS Bedrock Guardrails は同梱のサイドカー（後述）を挟んで使います。

```yaml
guardrail:
  enabled: true
  url: http://localhost:8090/beta/litellm_basic_guardrail_api
  headers:                    # 省略可。ガードレールの API キー等
    X-Api-Key: ${GUARDRAIL_API_KEY}
  timeout: 5s                 # 1回の呼び出しのタイムアウト（デフォルト 5s）
  mode: [pre_call, post_call] # デフォルトはこの2つ。resource_read は明示したときだけ
  files:                      # 省略可。結果に含まれるファイルも検査する
    enabled: true             # デフォルト false（ファイルは検査せずに通す）
    maxBytes: 8388608         # 1回の呼び出しで送るファイルの合計の上限（デフォルト 8MiB）
```

Manifold は `{"texts": [...], "input_type": "request" | "response", ...}` を POST し、`additional_provider_specific_params` に `server`・`service`・`method`（`tools/call` または `resources/read`）と、`tools/call` では `tool`、`resources/read` では `uri` を渡します。

- **`pre_call`** は引数を1つの JSON テキストとして送ります。`GUARDRAIL_INTERVENED` なら、書き換えた引数（JSON のオブジェクトである必要があります）でバックエンドを呼びます。
- **`post_call`** は結果の `text` の Content と埋め込みリソース（`resource`）のテキストをすべて、続けて `structuredContent` があれば JSON として送ります。`GUARDRAIL_INTERVENED` なら書き換えたものを返します。画像・音声・埋め込みリソースの blob は、`files.enabled` が `true` のときだけ送ります（下記）。リソースリンクの先は取得しません。呼び出し元がそれを `resources/read` で読むときに `resource_read` で検査します。
- **`resource_read`** は `resources/read` の結果の各 content のテキストを送ります（`input_type` は `response`）。`GUARDRAIL_INTERVENED` なら書き換えたものを返します。blob の扱いは `post_call` と同じです。`mode` に明示したときだけ有効で、`mode` を省略したときの既定には含まれません。
- **`files`**: `files.enabled` が `true` なら、検査する結果に含まれるファイルもガードレールへ送ります。画像（種類が `image/*` のもの、または中身から画像と判定できるもの）は Generic Guardrail API の `images`（base64）で、それ以外は `files`（`[{"uri": ..., "mime_type": ..., "data": <base64>}]`）で送ります。`files` は LiteLLM の仕様に無い Manifold の拡張フィールドなので、これを読まないガードレールはそのファイルを検査しません（未知のフィールドを拒否するガードレールでは呼び出しが失敗し、fail closed になります）。ガードレールはファイルを書き換えられないので、判定は通すか `BLOCKED` かだけです。ガードレールが画像の書き換え（`GUARDRAIL_INTERVENED` で元と異なる `images`。空の配列を含む）を返した場合は、元のファイルを通さずに `blocked by guardrail: the guardrail would rewrite a file, which cannot be rewritten` で拒否します。ファイルの合計が `files.maxBytes` を超える結果は検査できないため、ガードレールを呼ばずに `blocked by guardrail: files exceed the size limit of the guardrail check` で拒否します。
- **`BLOCKED`** は `blocked by guardrail: <blocked_reason>` で呼び出しを拒否します。`pre_call` ではバックエンドを呼びません。
- **fail closed**: ガードレールの呼び出しの失敗・200 以外・不正な応答は、`guardrail check failed` で呼び出しを拒否します。理由は呼び出し元に返さず、ログに出します。

ガードレールは同期的に呼ぶため、その応答時間がそのまま `tools/call`（と `resources/read`）の遅延に加わります。必要な側だけに `mode` で絞ってください。ガードレールは authz の内側で動き（拒否された呼び出しは送りません）、reverse（WebMCP）を含む全サーバーに掛かります。監査ログには、呼び出し元が送ったままの引数が（[`audit.redact`](#秘密情報を伏せるauditredact) で伏せた上で）記録されます。

#### AWS Bedrock Guardrails のサイドカー（`manifold guardrail bedrock`）

`manifold guardrail bedrock` は Generic Guardrail API を受け、Bedrock の `ApplyGuardrail` に変換します。ゲートウェイの隣で（同じイメージで）動かし、`guardrail.url` をこれに向けます。Manifold の設定ファイルは不要です。AWS の認証情報とリージョンは AWS SDK の既定の解決順（環境変数・共有設定・IRSA 等）で取得し、ロールにはそのガードレールへの `bedrock:ApplyGuardrail` が必要です。

```yaml
# Kubernetes: ゲートウェイの Pod にサイドカーとして追加する
- name: guardrail
  image: ghcr.io/nonchan7720/manifold:latest
  command: ["manifold", "guardrail", "bedrock", "--port", "8090"]
  env:
    - {name: BEDROCK_GUARDRAIL_ID, value: abc123xyz}   # または --guardrail-id
    - {name: BEDROCK_GUARDRAIL_VERSION, value: "1"}    # または --guardrail-version（DRAFT 等）
    - {name: AWS_REGION, value: ap-northeast-1}        # または --region
```

テキストは1件ずつ `ApplyGuardrail` に送るので（`input_type: request` は source `INPUT`、`response` は `OUTPUT`）、応答の `texts` はリクエストと 1 対 1 で対応します。機密情報フィルタが `ANONYMIZE` したテキストはマスキングして返し（`GUARDRAIL_INTERVENED`）、いずれかのポリシーが `BLOCKED` した場合（または Bedrock が書き換え後のテキストを返さずに介入した場合）は、リクエスト全体を Bedrock の `actionReason` 付きで `BLOCKED` にします。Bedrock のエラーは `502` を返し、ゲートウェイは `guardrail check failed` として扱います。`GET /healthz` はプローブ用に `200` を返します。

このサイドカーが検査するのは `texts` だけです。`images` と `files` はまだ見ないので、`files.enabled` を `true` にしても、サイドカー経由ではファイルは検査されずに通ります。ファイルを検査するには、手前に[ファイル用ガードレール](#ファイル用ガードレールmanifold-guardrail-file)を置いてください。

#### ファイル用ガードレール（`manifold-guardrail file`）

結果に含まれるファイル（`guardrail.files.enabled` で送られる `images` / `files`）の中身を検査するには、[`manifold-guardrail file`](guardrails/README_ja.md) をゲートウェイとテキスト用ガードレールの間に置きます。ファイルをテキストに起こし（LLM、または OpenAPI で記述された OCR サービス）、そのテキストを下流のテキスト用ガードレールで検査するので、ファイルに埋め込まれた指示（プロンプトインジェクション）を既存のテキスト用のポリシーで検出できます。

```
Manifold ──▶ manifold-guardrail file ──▶ テキスト用ガードレール（guardrail bedrock など）
                      └──▶ 書き起こし（LLM または OCR サービス）
```

```yaml
guardrail:
  enabled: true
  url: http://localhost:8091/beta/litellm_basic_guardrail_api
  timeout: 180s          # ファイルの取得（30s）と書き起こし（120s）、下流の判定を待てる長さにする
  files:
    enabled: true
```

`manifold-guardrail` は Manifold 本体とは別の Go モジュール（[`guardrails/`](guardrails)）で、別のバイナリ・別のイメージです。LLM や OCR の SDK の依存を本体に持ち込まないために分けており、バージョンも本体とは独立しています（現在は実験的な 0.x）。LiteLLM のガードレールとしても単体で使えます。書き起こしの方法、フラグ、注意点は [`guardrails/README_ja.md`](guardrails/README_ja.md) を参照してください。

### 設定リファレンス

#### `gateway`

| フィールド   | 型     | 説明                                                                              |
| ------------ | ------ | --------------------------------------------------------------------------------- |
| `port`       | int    | リスニングポート（デフォルト: 8081）                                              |
| `key`        | string | TLS 秘密鍵ファイルパス（オプション）                                              |
| `cert`       | string | TLS 証明書ファイルパス（オプション）                                              |
| `encryptKey` | string | トークン暗号化キー。base64 エンコードした 32 バイトの AES-256 キー。`openssl rand -base64 32` で生成。**`redis` / `sqlite` を使う場合は必須**。インメモリストアで未設定なら起動時にランダムなキーを生成する |
| `specRefresh.interval` | duration | OpenAPI モードの spec を再取得する間隔（例: `5m`）。未設定または `0` でリフレッシュ無効 |
| `specRefresh.rejectOn` | string | 再取得した spec の変更がこのレベル（`ERR`・`WARN`・`INFO`）以上なら採用せず、現在のツールを提供し続ける。未設定・`""`・`NONE` では拒否しない（デフォルト）。[リフレッシュ時の破壊的変更の検出](#リフレッシュ時の破壊的変更の検出) 参照 |
| `shutdown.drainDelay` | duration | SIGTERM 受信後、`/readyz` が `503` を返し始めてから接続の受け付けを止めるまでの待機時間。この間に Kubernetes が Service のエンドポイントから Pod を外せる。`preStop` の sleep で待つ場合は `-1s`（無効）にする（デフォルト: `5s`。負の値で待機なし） |
| `shutdown.timeout` | duration | グレースフルシャットダウンで処理中のリクエストの完了を待つ上限（デフォルト: `30s`） |
| `timeouts.readHeader` | duration | リクエストヘッダーの読み取り上限（デフォルト: `10s`。負の値で無制限） |
| `timeouts.idle` | duration | keep-alive 接続のアイドル上限（デフォルト: `120s`。負の値で無制限） |
| `timeouts.read` | duration | 本文を含むリクエスト全体の読み取り上限（デフォルト: 無制限）。MCP の Streamable HTTP / SSE や edge の WebSocket は長時間接続なので、通常は未設定のままにする |
| `timeouts.write` | duration | レスポンス書き込みの上限（デフォルト: 無制限）。`timeouts.read` と同じ理由で通常は未設定 |
| `maxRequestBodySize` | int | `/mcp/{server_name}` のリクエスト本文の上限（バイト）。超えると `413`（デフォルト: `0` = 無制限）。base64 のファイル内容をツール引数で渡す場合はこの本文に含まれるため、利用するなら `fileFetch.maxSize` × 4/3（base64 のオーバーヘッド）に余裕を足した値以上にする

#### `gateway.specRefresh`

OpenAPI モードのサーバー（`mcpServers.<name>.spec`）の spec を定期的に取り直し、Manifold を再起動せずに MCP ツール定義を更新します。増えたツールは登録され、消えたツールは登録解除され、接続中のクライアントには `notifications/tools/list_changed` が通知されます。

```yaml
gateway:
  specRefresh:
    interval: 5m
```

変更検知は取得した spec 本体のハッシュで行うため、外部 `$ref` 先だけが更新された場合はハッシュが変わらず検知できません。取得やパースに失敗した場合は既存のツール定義を維持し、次の間隔で再試行します。

##### リフレッシュ時の破壊的変更の検出

再取得した spec が現在提供中のものと異なる場合、ツールを入れ替える前に [`openapi diff`](#破壊的変更の検出openapi-diff) と同じ [oasdiff](https://github.com/oasdiff/oasdiff) のチェックで両者を比較します。

- **ログ**: サーバー名と `error` / `warning` / `info` ごとの件数を含むサマリーを 1 行出力します。破壊的変更（`error` または `warning`）があれば `WARN`、なければ `INFO` レベルです。あわせて破壊的変更ごとに `level`・`id`・`operation`・影響を受ける `tool`・`message` を含む `WARN` ログを 1 行ずつ出力します。
- **メトリクス**: OpenTelemetry のカウンター `manifold.openapi.spec_refresh.changes`（属性 `server`、`level` = `error` / `warning` / `info`）を検出した変更 1 件ごとに加算します。
- **拒否**: `rejectOn`（`gateway.specRefresh.rejectOn`、またはサーバー単位の `mcpServers.<name>.specRefreshRejectOn`）を設定すると、最も重い変更がそのレベル以上の spec は採用しません。以前の spec とツールを提供し続け、拒否の原因になった変更を列挙した `ERROR` ログを出力し、`manifold.openapi.spec_refresh.rejected`（属性 `server`、`level` = 最も重い変更のレベル）を加算します。

```yaml
gateway:
  specRefresh:
    interval: 5m
    rejectOn: ERR   # 上流に error レベルの破壊的変更が入ったら現在のツールを維持する
```

拒否は、提供中の spec と比較してチェックを通る spec を上流が公開するまで続きます。拒否したものと同じ spec を再取得しても、diff・ログ出力・計上はやり直しません。ゲートウェイを再起動すると（再起動を伴う設定の再読み込みを含む）、起動時に取得した spec をチェックなしでそのまま採用します。検出はベストエフォートで、diff 自体に失敗した場合は警告ログを出して従来どおり新しい spec を採用します。起動時の spec 取得に失敗していた場合の最初の取得成功時や、Swagger 2.x の spec では比較対象が無いため検出を行いません。

#### `mcpServers.<name>`

サーバー名（`<name>`）は URL パスに使われるため、英数字・`_`・`-` のみ使用できます。

| フィールド      | 型                | 説明                                                       |
| --------------- | ----------------- | ---------------------------------------------------------- |
| `description`   | string            | サーバーの説明（**必須**。`/mcp/list` のレスポンスに含まれる） |
| `service.code`  | string            | 他のエントリとまとめるためのサービスコード（既定: サーバー名）。authz に `input.service` として渡る（[サーバーをサービスでまとめる](#サーバーをサービスでまとめるservice) 参照） |
| `service.name`  | string            | UI などで使うサービスの表示名（既定: サービスコード）。`/mcp/list` で返される |
| `transport`     | string            | MCP バックエンド用トランスポート（`http` または `stdio`）  |
| `url`           | string            | HTTP トランスポートのエンドポイント                        |
| `command`       | string            | stdio トランスポートのコマンド                             |
| `args`          | []string          | stdio コマンドの引数                                       |
| `env`           | map[string]string | stdio プロセスの環境変数                                   |
| `callTimeout`   | duration          | MCP バックエンド（`http` / `stdio` / `reverse`）への 1 回のリクエスト（`tools/call` や `tools/list` など）のタイムアウト（既定 `60s`）。タイムアウトした呼び出しは呼び出し元にエラーを返します。`reverse` では、タイムアウトした `tools/call` はタブが応答しなかったことを伝えるツールエラーになり、タブ接続時の `tools/list` がタイムアウトするとその接続は失敗します。stdio のプロセスは止めません |
| `spec`          | string            | OpenAPI/Swagger 仕様ファイルのパス、URL、または `configmap://<namespace>/<name>/<key>` 形式の参照。`tools.file` を設定しない限り OpenAPI モードでは必須。`tools.file` があればゲートウェイは spec を一切読まないが、`manifold openapi generate`（および `--check`）と `openapi tools --from-spec` には必要 |
| `baseURL`       | string            | OpenAPI モードでの API ベース URL。`spec` があれば spec の最初の `servers`（相対 URL は spec の URL を基準に解決）がデフォルト。それでも絶対 http(s) URL にならない場合は、設定の検証（および起動）がエラーになる。ローカルの spec ファイルに `servers` が無い、または `/api/v1` のような相対 URL しか無い場合は `baseURL` を明示すること（1.19 での挙動変更）。`tools.file` だけの場合は必須 |
| `headers`       | map[string]string | API リクエストに追加するヘッダー                           |
| `authValue`     | object            | 静的認証設定（`header`, `prefix`, `value`）                |
| `oauth2`        | object            | OAuth 2.0 設定（下記参照）                                 |
| `tokenExchange` | object            | Token Exchange 設定（下記参照）                            |
| `clientRegistration` | string | OAuth 自動検出時に、この上流 MCP サーバー（`http` トランスポート）へ Manifold が使うクライアント登録方式。`dcr` または `cimd`。未設定: `cimdClientID` があり上流が対応していれば CIMD、使えなければ DCR の順に試します。設定した場合はその方式のみを使いフォールバックしません。`cimd` は `cimdClientID` 必須で、CIMD 対応の認可サーバーが無ければ検出エラー。`dcr` は `cimdClientID` と併用不可で、`registration_endpoint` が必要。`oauth2` とは併用不可 |
| `cimdClientID`  | string            | この上流 MCP サーバー（`http` トランスポート）に対して Manifold が名乗る OAuth Client ID Metadata Document の URL（`https://`）。上流が CIMD 対応なら DCR の代わりに使います。`oauth2` とは併用不可。[docs/cimd/upstream-cimd.ja.md](docs/cimd/upstream-cimd.ja.md) を参照 |
| `googleServiceAccount` | object     | Google サービスアカウント設定。OpenAPI モードと `http` トランスポートのみ（下記参照） |
| `auth.jwt`      | object            | クライアントの Bearer JWT をゲートウェイで検証する（下記参照） |
| `specRefreshInterval` | duration    | `gateway.specRefresh.interval` のサーバー単位の上書き。`0` でこのサーバーのみリフレッシュ無効 |
| `specRefreshRejectOn` | string      | `gateway.specRefresh.rejectOn` のサーバー単位の上書き（`ERR`・`WARN`・`INFO`）。`NONE`（または `""`）でこのサーバーのみ拒否しない |
| `tools.file`    | string            | 生成物ファイルのパス（[`mcpServers.<name>.tools`](#mcpserversnametools) 参照）。設定すると、ゲートウェイは `spec` を取得せずこのファイルから起動する |
| `tools.include` / `tools.exclude` | []string | 公開するツールを選ぶ glob パターン。OpenAPI / Swagger のサーバーでは `exclude` は `operationId` にも照合され、一致した operation はカタログ自体から外れる（[公開するツールの選択](#公開するツールの選択toolsinclude--exclude--overrides) 参照） |
| `tools.overrides` | map[string]object | ツールごと（元の名前）の `name`・`description`。`tool` で元のツール名を明示することもできる。キーは設定ファイルに書いた大文字小文字のまま扱うので、`getPetById:` はツール `getPetById` に一致する（大文字小文字だけが異なるキーはエラー） |
| `agents`        | map[string]object | このサービスにぶら下げる A2A エージェント。スキルが `<agent>__<skill>` としてサービスのツールに加わる。`transport: reverse` では使えない（[`mcpServers.<name>.agents.<agent>`](#mcpserversnameagentsagent) 参照） |
| `apps`          | bool              | リクエストごとに MCP Apps 対応を申告しないホストも対応とみなす。`http` / `stdio` のみ（[MCP Apps](#mcp-appsapps) 参照） |
| `prompts.url` / `prompts.file` | string | OpenAPI モードのサーバーの prompts 定義ドキュメントの取得元。どちらか1つ（[OpenAPI バックエンドの prompts](#openapi-バックエンドの-promptsprompts) 参照） |

`authValue` / `oauth2` / `tokenExchange` / `googleServiceAccount` は排他で、同時に設定できるのは 1 つだけです。`auth.jwt` はこれらとは独立していて、クライアントからゲートウェイまでの側を扱います（他はゲートウェイからバックエンドまでの側）。

##### ConfigMap から `spec` を読む

`spec: configmap://<namespace>/<name>/<key>` は、Kubernetes の ConfigMap の `data[<key>]` から spec を取得します（in-cluster の Kubernetes API を `client-go` で呼び出す。別途 kubeconfig の設定は不要）。ゲートウェイの ServiceAccount には、その ConfigMap への `get` 権限（RBAC）が必要です。

```yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  namespace: my-namespace
  name: manifold-spec-reader
rules:
  - apiGroups: [""]
    resources: ["configmaps"]
    resourceNames: ["my-specs"]
    verbs: ["get"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  namespace: my-namespace
  name: manifold-spec-reader
subjects:
  - kind: ServiceAccount
    name: manifold
roleRef:
  kind: Role
  name: manifold-spec-reader
  apiGroup: rbac.authorization.k8s.io
```

起動時に `spec` の取得・パースに失敗した場合（ファイル・URL・`configmap://` のいずれでも）、そのサーバーはゲートウェイ全体を起動失敗させることなく、ツール 0 件・サーバー名とエラーを含む警告ログで起動します。以後は通常どおり `specRefreshInterval` / `gateway.specRefresh.interval` の間隔で再取得を試み、spec が取得できるようになった時点でツールが反映されます。`tools.file` にはこの挙動は適用されません。生成物ファイルが古い・読めない場合は従来どおり起動が失敗します（後述）。

#### `mcpServers.<name>.tools`

`tools.file` は `manifold openapi generate` が書き出す生成物ファイルを指す（[生成される MCP ツールの確認と生成](#生成される-mcp-ツールの確認と生成) 参照）。設定すると、ゲートウェイは起動時にも `specRefresh` でも `spec` を取得しない。ツールと（すでに解決済みの）spec をファイルから直接読み込み、ネットワークアクセスは発生しない。

```yaml
mcpServers:
  petstore:
    description: Swagger Petstore
    spec: https://petstore3.swagger.io/api/v3/openapi.json   # ここでは任意 — generate/--check/--from-spec を使う場合のみ必要
    baseURL: https://petstore3.swagger.io/api/v3
    tools:
      file: ./generated/petstore.yaml
```

- `baseURL` は引き続き必須。`tools.file` を設定していれば `spec` は任意 — ゲートウェイは `spec` を一切読まないが、`manifold openapi generate`（および `--check`）がファイルを再生成する際に必要になるため、それらのコマンドを使うなら config に残しておくこと
- `manifold openapi tools` は `tools.file` が設定されていれば生成物ファイルを読む。`--from-spec` は代わりに live spec を読むが、`spec` が未設定だとエラーになる
- 起動時、Manifold はファイルに埋め込まれた spec からツールカタログを再構築し、ファイルの `tools` セクションと突き合わせる。一致しない場合（ファイルが埋め込まれた spec に対して古い、あるいは手で編集された場合）、起動は失敗する。例: `server "petstore": generated tools are stale: tool "addpet" description differs (run "manifold openapi generate")`
- `tools.exclude` はファイル生成時と、ゲートウェイがファイルからカタログを再構築する時の両方で適用されるため、変更するとファイルは stale になる — リストを編集したら再生成すること
- `tools.file` と正の値の `specRefreshInterval` は排他。`tools.file` を持つサーバーは `gateway.specRefresh` の対象からも除外される — 取り直す元の spec が無いため
- `tools.file` はローカルパスのみ指定可能。URL は拒否される
- OpenAPI 3.x と Swagger 2.x の spec に対応する。Swagger 2.x の spec は OpenAPI 3.x に変換せず、そのまま埋め込む（`format: swagger2`）。ゲートウェイは `spec` を読むときと同じ方法でここからツールを作り直すので、`tools.file` を使わない場合と同じツールになる。`spec` を直接読む場合と同様、Swagger 2.x の `$ref` は文書内（`#/definitions/...`、`#/parameters/...`）だけを解決する。`format: swagger2` のファイルを読むには 1.26.0 以降が必要（[1.25.x 以前からのアップグレード](#125x-以前からのアップグレード)を参照）
- `x-mcp.skills` を書くと、ファイルに `skills` 節が加わる（[Skills over MCP](#skills-over-mcpx-mcpskills) を参照）。`version` は `1` のまま。
- 生成物ファイルには解決済みの spec がそのまま埋め込まれるため、内部ホスト名や spec 中の例示値も含まれる。公開リポジトリへコミットする前に内容を確認すること

`tools.resultFilter` は、呼び出し元が JMESPath の式で、ツールの結果から返すフィールドを選べるようにする（[ツールの結果を絞り込む](#ツールの結果を絞り込むtoolsresultfilter) 参照）。

| フィールド                         | 型       | 説明 |
| ---------------------------------- | -------- | ---- |
| `resultFilter.enabled`             | bool     | 対象のツールの input schema に式の引数を足し、渡された式を結果に適用する（デフォルト: `false`） |
| `resultFilter.argument`            | string   | 式を渡す引数の名前（デフォルト: `_jmespath`）。英数字・`_`・`-`・`.` の 1〜64 文字 |
| `resultFilter.include`             | []string | 対象にするツールの glob。元のツール名に照合する（デフォルト: 全ツール） |
| `resultFilter.exclude`             | []string | 対象から外すツールの glob。`include` より優先する |
| `resultFilter.features.conditions` | []string | 条件で絞る構文（`[?...]`）を使えるツールの glob（デフォルト: なし。`["*"]` で対象の全ツール） |
| `resultFilter.features.indexing`   | []string | 位置・件数で絞る構文（`[0]`、`[:5]`）を使えるツールの glob（デフォルト: なし） |

#### `mcpServers.<name>.oauth2`

| フィールド      | 型                | 説明                                                                                    |
| --------------- | ----------------- | --------------------------------------------------------------------------------------- |
| `clientID`      | string            | 共用の上流クライアント ID（実効的な `unknownClient` が `default` のとき**必須**。下記参照） |
| `clientSecret`  | string            | 共用の上流クライアントシークレット（必須条件は `clientID` と同じ）                       |
| `authURL`       | string            | Authorization Endpoint（**必須**。絶対 URL）                                            |
| `tokenURL`      | string            | Token Endpoint（**必須**。絶対 URL）                                                    |
| `scopes`        | []string          | リクエストするスコープ                                                                  |
| `clients`       | []object          | 下流 `client_id` と、それに使う上流クライアントの対応（[下流クライアントの登録](#下流クライアントの登録)を参照） |
| `unknownClient` | string            | `clients` に無い下流クライアントの扱い。`reject` または `default`                        |
| `authParams`    | map[string]string | 上流の認可リクエストに追加するクエリパラメータ                                          |

`clients` の各要素は `downstreamClientID` / `clientID` / `clientSecret` を取ります。`downstreamClientID` は下流 `client_id` と完全一致で照合し（正規化しません）、重複は指定できません。`authParams` には Manifold 自身が組み立てるパラメータ（`client_id` / `redirect_uri` / `response_type` / `scope` / `state` / `code_challenge` / `code_challenge_method`）を指定できません。

`unknownClient` を省略した場合、`clients` が非空なら `reject`、空なら `default` になります。つまり `clients` を書かない設定は従来どおり動作します。共用の `clientID` / `clientSecret` は、実効値が `default` のときにちょうど必須になります。`clients` で全ての下流クライアントを網羅していても `unknownClient: default` を明示していれば必須のままで、欠けていると起動時に落ちます。

| `unknownClient` | `clients` | 共用 `clientID` / `clientSecret` |
| --------------- | --------- | -------------------------------- |
| `default`（明示） | 問わない  | 必須                             |
| `reject`（明示）  | 問わない  | 不要                             |
| 未指定          | 非空      | 不要（実効 `reject`）            |
| 未指定          | 空        | 必須（実効 `default`）           |

`clients` は JSON 配列として、`authParams` は JSON オブジェクトとして、1 つの環境変数からまとめて注入することもできます。

```yaml
mcpServers:
  my-api:
    oauth2:
      clients: ${UPSTREAM_CLIENTS_JSON}
```

> **Note**
> 設定ファイルに書いた `authParams` のパラメータ名は設定ローダーによって小文字化されるため、小文字の名前（OAuth 2.0 / OpenID Connect が定めている形）を使ってください。大文字小文字をそのまま保ちたい場合は、環境変数から JSON でまとめて渡してください。

#### `mcpServers.<name>.tokenExchange`

クライアントから受け取った API キーを、指定 URL のトークン交換エンドポイントで OAuth トークンに交換してバックエンドへのリクエストに使用します。交換結果はキャッシュされ、レートリミット（429）にも追従します。

| フィールド | 型     | 説明                                             |
| ---------- | ------ | ------------------------------------------------ |
| `url`      | string | トークン交換エンドポイントの絶対 URL（**必須**） |

#### `mcpServers.<name>.googleServiceAccount`

Google のアクセストークンでバックエンドへのリクエストを認証します。トークンはサービスアカウントキー（ゲートウェイが鍵で JWT に署名し、鍵の `token_uri` で交換）から、鍵を設定しない場合は Application Default Credentials（ADC）から取得します。トークンは期限までキャッシュし、`Authorization: Bearer <token>` として送ります。呼び出し元自身のトークンは転送しません。OpenAPI モードと `http` トランスポートで使えます（`stdio`・`reverse`・A2A エージェントでは不可）。クラウドプロバイダ向け認証の最初のオプションで、他のプロバイダは同じ階層の兄弟キーとして追加する想定です。

```yaml
mcpServers:
  ga4:
    description: Google Analytics Data API
    spec: ./specs/analyticsdata-v1beta.openapi.yaml   # OpenAPI 3 / Swagger 2 の文書（下記参照）
    baseURL: https://analyticsdata.googleapis.com
    googleServiceAccount:
      credentialsJSON: ${GA4_SERVICE_ACCOUNT_JSON}   # または credentialsFile: /path/to/key.json
      scopes:
        - https://www.googleapis.com/auth/analytics.readonly
```

`spec` には OpenAPI 3 または Swagger 2 の文書を指定してください。Google の API が公開しているのは [Google API Discovery](https://developers.google.com/discovery) 形式の文書（`analyticsdata/v1beta/analyticsdata-api.json` や `https://<service>.googleapis.com/$discovery/rest` など）で、形式が異なります。これを `spec` に指定するとツールが 1 つも無い状態で起動するため、事前に OpenAPI へ変換するか、必要な operation だけを書いた spec を用意してください。

| フィールド        | 型       | 説明                                                                        |
| ----------------- | -------- | --------------------------------------------------------------------------- |
| `credentialsJSON` | string   | サービスアカウントキー（JSON）そのもの。環境変数からの注入を想定。`credentialsFile` とは排他で、どちらも未設定なら ADC を使う |
| `credentialsFile` | string   | サービスアカウントキー（JSON ファイル）のパス                               |
| `scopes`          | []string | 要求する OAuth 2.0 スコープ（**必須**）                                     |

明示した鍵は設定ロード時にパースするため、形式が不正な鍵や読めない `credentialsFile` は、最初のリクエストではなく起動時にエラーになります。

**Application Default Credentials（GKE / GCE / Cloud Run では推奨）。** `credentialsJSON` と `credentialsFile` の両方を省略して `scopes` だけを指定すると、Google のクライアントライブラリと同じ順序で資格情報を解決します。`GOOGLE_APPLICATION_CREDENTIALS`（サービスアカウントキー、または Workload Identity 連携の設定ファイル）、gcloud のユーザー資格情報、GCE/GKE のメタデータサーバー（GKE Workload Identity を含む）の順です。実行環境が ID を提供できるなら、保管やローテーションが必要な長期キーよりこちらを使ってください。

```yaml
mcpServers:
  ga4:
    baseURL: https://analyticsdata.googleapis.com
    spec: ./specs/analyticsdata-v1beta.openapi.yaml
    googleServiceAccount:
      scopes:
        - https://www.googleapis.com/auth/analytics.readonly   # 資格情報は ADC / Workload Identity から
```

ADC は設定ロード時ではなく最初のリクエストで遅延して解決します（起動時にメタデータサーバーやネットワークへは接続しません）。資格情報が見つからない場合はリクエストのエラーになります。

トークンは設定したバックエンドのホスト（`baseURL`、`http` トランスポートでは `url`。`prompts.url` も対象）にだけ、かつ `https` でのみ送ります（平文の `http` は loopback アドレスのみ許可。loopback 以外の `http://` URL は設定エラー）。リダイレクト先など他のホストへのリクエストは `Authorization` ヘッダーを付けずに転送します。

#### `mcpServers.<name>.auth.jwt`

既定では、ゲートウェイは `/mcp/<name>` のリクエストに Bearer トークンがあることだけを確認し、判断はバックエンドに任せてそのまま渡します。`auth.jwt` を設定すると、転送の前にゲートウェイがトークンを検証します。検証は `identities`（`source: jwt`）と同じ実装で、JWKS による署名、`iss`、`aud`、`exp` を確認します（`exp` の無いトークンは拒否）。検証に失敗したトークンには、従来と同じ `WWW-Authenticate: Bearer resource_metadata=...` を付けて `401` を返します。`auth.jwt` の無いサーバーは従来どおり素通しです。JWKS は起動時に取得し（`jwksURL` に到達できないと起動エラー）、以降は検証器がキャッシュ・更新します。`transport: reverse` のサーバーは `identity` で認証するため `auth` は指定できません。

```yaml
mcpServers:
  ga4:
    auth:
      jwt:
        issuer: https://issuer.example.com
        jwksURL: https://issuer.example.com/keys
        audience: manifold
```

| フィールド | 型     | 説明                                                                      |
| ---------- | ------ | ------------------------------------------------------------------------- |
| `issuer`   | string | 期待する `iss`（絶対 URL、**必須**）                                      |
| `jwksURL`  | string | 署名の検証に使う JWKS の URL（絶対 URL、**必須**）                        |
| `audience` | string | 期待する `aud`（**必須**。別のリソース向けに発行されたトークンを通さないため） |

#### `agents.<name>`

A2A エージェント（[A2A エージェントへの接続](#a2a-エージェントへの接続) 参照）。名前は `mcpServers` と同じ名前空間で、文字種の制限も同じです。両方で同じ名前を使うと設定エラーになります。

| フィールド      | 型                | 説明                                                       |
| --------------- | ----------------- | ---------------------------------------------------------- |
| `description`   | string            | 呼び出し元エージェントへの指示文（**必須**）。各スキルのツール description の先頭に付き、`/mcp/list` でも返される |
| `service.code`  | string            | サービスコード。[`mcpServers.<name>`](#mcpserversname) と同じ（既定: エージェント名） |
| `service.name`  | string            | サービスの表示名。[`mcpServers.<name>`](#mcpserversname) と同じ（既定: サービスコード） |
| `url`           | string            | Agent Card を取得するベース URL（**必須**）。メッセージは Card に書かれたエンドポイントへ送られる |
| `agentCardPath` | string            | `url` からの Agent Card のパス（既定 `/.well-known/agent-card.json`） |
| `headers`       | map[string]string | Agent Card 取得とメッセージ送信に追加するヘッダー          |
| `authValue`     | object            | 静的認証設定（`header`, `prefix`, `value`）                |
| `oauth2`        | object            | OAuth 2.0 設定（[`mcpServers.<name>.oauth2`](#mcpserversnameoauth2) と同じ）。呼び出し元のトークンを付けるのはメッセージ送信のみで、Agent Card は `headers` / `authValue` だけで取得する |
| `tokenExchange` | object            | Token Exchange 設定（[`mcpServers.<name>.tokenExchange`](#mcpserversnametokenexchange) と同じ） |
| `skills`        | []string          | ツールとして公開する Agent Card のスキル ID。この順で公開し、Card にない ID は警告ログを出して読み飛ばす。省略すると全スキルを公開 |
| `timeout`       | duration          | `message/send` 1 回のタイムアウト（既定 `60s`）            |

`authValue` / `oauth2` / `tokenExchange` は排他で、同時に 1 つだけ設定できます。

#### `mcpServers.<name>.agents.<agent>`

サービスにぶら下げる A2A エージェント（[サービスにエージェントをぶら下げる](#サービスにエージェントをぶら下げる) 参照）。`<agent>` はサーバー名と同じ文字種（英数字・`_`・`-`）で、ツール名（`<agent>__<skill>`）でエージェントとスキルを区切る `__` を含められません。エージェント名はサービスごとに独立しているため、別のサービスと重複しても、トップレベルの名前と同じでも構いません。

| フィールド      | 型                | 説明                                                       |
| --------------- | ----------------- | ---------------------------------------------------------- |
| `description`   | string            | 呼び出し元エージェントへの指示文（**必須**）。各スキルのツール description の先頭に付き、`/mcp/list` でも返される |
| `url`           | string            | Agent Card を取得するベース URL（**必須**）。メッセージは Card に書かれたエンドポイントへ送られる |
| `agentCardPath` | string            | `url` からの Agent Card のパス（既定 `/.well-known/agent-card.json`） |
| `headers`       | map[string]string | Agent Card 取得とメッセージ送信に追加するヘッダー          |
| `authValue`     | object            | 静的認証設定（`header`, `prefix`, `value`）                |
| `tokenExchange` | object            | Token Exchange 設定（[`mcpServers.<name>.tokenExchange`](#mcpserversnametokenexchange) と同じ） |
| `skills`        | []string          | ツールとして公開する Agent Card のスキル ID。この順で公開し、Card にない ID は警告ログを出して読み飛ばす。省略すると全スキルを公開 |
| `timeout`       | duration          | `message/send` 1 回のタイムアウト（既定 `60s`）            |

[`agents.<name>`](#agentsname) から **`oauth2` を除いたもの**と同じです。`oauth2` はここでは拒否されます。OAuth のフローはサーバー単位のため、`authValue`・`tokenExchange`・`headers` を使うか、トップレベルの `agents` に書いてください。`service` はここでは無視されます（エージェントのスキルはサーバーのサービスに属するため）。`authValue` / `tokenExchange` は排他です。

#### `oauth.cimd`

DCR で登録する代わりに、Client ID Metadata Document を指す HTTPS の `client_id` を提示した下流クライアントを受け入れます（[下流クライアントの登録](#下流クライアントの登録)を参照）。既定は無効です。

| フィールド        | 型       | 説明                                                                                     |
| ----------------- | -------- | ---------------------------------------------------------------------------------------- |
| `enabled`         | bool     | CIMD によるクライアント登録を有効にする（既定: `false`）                                 |
| `allowedOrigins`  | []string | 指定時は、この origin の `client_id` URL のみ受け入れる。ドキュメント取得前に適用される  |
| `cacheTTL`        | duration | 解決済みクライアントをキャッシュする上限（既定: `1h`）。より短い `Cache-Control: max-age` があればそちらを優先 |
| `maxDocumentSize` | int      | ドキュメントから読み取る最大バイト数（既定: `65536`）                                    |

#### `redis`

| フィールド     | 型       | 説明                                                  |
| -------------- | -------- | ----------------------------------------------------- |
| `url`          | string   | Redis URL（例: `redis://user:pass@localhost:6379/0`。TLS なら `rediss://...`）。解析できない場合、ゲートウェイは起動に失敗する |
| `addrs`        | []string | ホスト:ポートのリスト（Cluster/Sentinel 用）          |
| `user`         | string   | ユーザー名                                            |
| `password`     | string   | パスワード                                            |
| `db`           | int      | データベース番号                                      |
| `master_name`  | string   | Sentinel マスター名                                   |
| `tls`          | bool     | TLS 1.2 以上で接続し、サーバー証明書をシステムの信頼ストア（または `tls_ca_file`）で検証する。`url` にも適用する（`rediss://` の URL なら指定しなくても TLS になる）。Amazon ElastiCache など、転送中の暗号化が必要なサービスで使う |
| `tls_ca_file`  | string   | サーバー証明書の検証に使う CA 証明書の PEM ファイル。指定すると、システムの信頼ストアの代わりにこの CA だけで検証する。`tls: true` か `rediss://` の URL が必要 |
| `tls_cert_file` | string  | サーバーに提示するクライアント証明書の PEM ファイル（mTLS）。`tls_key_file` と一緒に指定する。`tls: true` か `rediss://` の URL が必要 |
| `tls_key_file` | string   | `tls_cert_file` の秘密鍵の PEM ファイル |
| `tls_server_name` | string | サーバー証明書と照合するホスト名（既定: 接続先のホスト名）。`tls: true` か `rediss://` の URL が必要 |
| `cluster_mode` | bool     | Cluster モード有効化                                  |
| `key_prefix`   | string   | Redis に保存するすべてのキーの先頭に付ける接頭辞（既定: 空） |

`tls: true` も `rediss://` の URL もないまま `tls_*` を指定すると、平文で接続せず、起動時の検証でエラーになります。`cluster_mode` と `master_name` の構成は `url` を読まないので、`tls: true` が必要です。証明書のファイルは起動時に一度だけ読むので、差し替えたらゲートウェイを再起動してください。Manifold には、サーバー証明書の検証を無効にする設定はありません。ただし、`rediss://` の URL のクエリ `skip_verify=true`（go-redis のオプション）は検証を無効にし、`tls_*` を指定してもこれは上書きされません。プライベート CA を使う場合は、`skip_verify` を外し、`tls_ca_file` にその CA を指定してください。

`cluster_mode` や `master_name` を使う場合、`tls_server_name` はすべてのノードに適用されます。ノードごとに自分のホスト名の証明書を提示する構成では、指定しないでください。

プライベート CA とクライアント証明書を使う例:

```yaml
redis:
  addrs: ["redis.internal:6380"]
  tls: true
  tls_ca_file: /etc/manifold/redis/ca.pem
  tls_cert_file: /etc/manifold/redis/client.pem
  tls_key_file: /etc/manifold/redis/client-key.pem
```

#### `sqlite`

| フィールド | 型     | 説明                                                |
| ---------- | ------ | --------------------------------------------------- |
| `path`     | string | データベースファイルパス（`:memory:` でインメモリ） |

#### `memory`

| フィールド | 型   | 説明 |
| ---------- | ---- | ---- |
| `enabled`  | bool | `redis` を設定していても、セッションとトークンをプロセスのメモリに保持する |

ストアは `sqlite.path` → `memory.enabled` → `redis` → インメモリ の順に選ばれます。インメモリのストアは再起動でセッションと OAuth トークンを失い、レプリカ間でも共有されません。本番では `redis` か `sqlite` を使ってください。

#### `storage`

OpenAPI/Swagger ツールのレスポンスに含まれるコンテンツ（画像・バイナリ等）を外部ストレージへ保存し、リソースリンク（ダウンロード URL）として返します。JSON レスポンス内の `format: binary` のフィールドもアップロードし、ダウンロード URL に置き換えます（[バイナリのフィールドとレスポンス](#バイナリのフィールドとレスポンス) 参照）。未設定の場合はストレージ保存を行いません。

| フィールド     | 型     | 説明                                                                         |
| -------------- | ------ | ---------------------------------------------------------------------------- |
| `type`         | string | ストレージ種別。現在は `s3` のみ対応                                          |
| `hostURL`      | string | ダウンロード URL のホスト（設定時は Manifold の `/media/download/{id}` で配信） |
| `s3.bucket`    | string | S3 バケット名（`type: s3` の場合必須）                                        |
| `s3.keyPrefix` | string | S3 オブジェクトキーのプレフィックス（`type: s3` の場合必須）                  |

保存するオブジェクトには、コンテンツの型に応じた拡張子を付けます（例: `<uuid>.pdf`）。上流の API が `application/octet-stream` しか返さない場合は、実体のバイト列から型を判定します。拡張子はオブジェクトキー、ダウンロード URL、リソースリンクの name に現れるため、AI エージェントがダウンロードしたファイルを読むツールを正しく選べます。型を判定できないコンテンツには拡張子を付けません。以前のバージョンが保存したオブジェクト（拡張子なし）も、そのままダウンロードできます。

```yaml
storage:
  type: s3
  hostURL: https://manifold.example.com
  s3:
    bucket: my-bucket
    keyPrefix: manifold/media
```

#### `audit`

| フィールド         | 型     | 説明 |
| ------------------ | ------ | ---- |
| `enabled`          | bool   | `tools/call` ごとに JSON を 1 行書く（[監査ログ](#監査ログaudit) 参照） |
| `output`           | string | `stdout`・`stderr`（デフォルト）・ファイルパス（追記） |
| `includeArguments` | bool   | 呼び出しの引数も記録する（デフォルト: `false`） |
| `redact.keys`      | []string | 既定に加えて値を伏せる引数のキー名（[秘密情報を伏せる](#秘密情報を伏せるauditredact) 参照） |
| `redact.patterns`  | []string | 文字列の引数の値とエラーメッセージから伏せる正規表現 |

#### `guardrail`

| フィールド | 型                | 説明 |
| --------- | ----------------- | ---- |
| `enabled` | bool              | すべての `tools/call` をガードレールで検査する（[ガードレール](#ガードレールguardrail) 参照） |
| `url`     | string            | Generic Guardrail API のエンドポイント（有効時は**必須**。絶対 http(s) URL） |
| `headers` | map[string]string | ガードレールへのリクエストに付けるヘッダー |
| `timeout` | duration          | ガードレールの1回の呼び出しのタイムアウト（デフォルト `5s`） |
| `mode`    | []string          | `pre_call`・`post_call`・`resource_read` の組み合わせ（デフォルト: `pre_call` と `post_call`） |
| `files.enabled`  | bool       | 検査する結果に含まれるファイル（画像・音声・リソースの blob）もガードレールへ送る（デフォルト: `false`） |
| `files.maxBytes` | int        | 1回の呼び出しで送るファイルの合計バイト数の上限。超えた呼び出しは拒否する（デフォルト: `8388608`） |

#### `fileFetch`

OpenAPI/Swagger ツールのファイル入力フィールド（または A2A の `files[]`）に URL が渡された場合、Manifold が呼び出し元に代わってその URL からファイルをダウンロードします。SSRF 対策として、ダウンロードは 3 つの層で検査されます。

- **スキーム**: `allowLocal` を設定しない限り `https://` のみ。
- **接続先 IP**（接続ごとに DNS 解決後のアドレスで検査するため、内部アドレスに解決されるホスト名も対象）:
  - ループバック、リンクローカル（`169.254.169.254` などクラウドのメタデータエンドポイントを含む）、未指定アドレス、`0.0.0.0/8`、マルチキャスト、ブロードキャストは**常に**拒否。
  - プライベートレンジ（RFC 1918、`100.64.0.0/10`、`fc00::/7`）は既定で拒否。ただし環境変数 `SKIP_SECURE_CLIENT=true` が設定されていれば許可。Kubernetes 内では署名付き URL がクラスタ内サービス（ClusterIP）を指すのが普通で、レンジを列挙するのは現実的でないため、公式 Docker イメージはこれを設定しています。
  - `deniedCIDRs` は `SKIP_SECURE_CLIENT` に関係なく常に拒否。
- **ホスト**: `allowedHosts`（許可リスト）と `deniedHosts`（拒否リスト）。リクエスト前とリダイレクトの各ホップで検査。

`SKIP_SECURE_CLIENT` は、運用者が設定した上流 URL（OAuth の token/discovery エンドポイント）に対しては IP 検査をすべて外します。CIMD の `client_id` URL には影響せず、こちらはプライベートレンジの遮断を常に維持します。

| フィールド     | 型       | 説明                                                                                                                      |
| -------------- | -------- | ------------------------------------------------------------------------------------------------------------------------- |
| `allowLocal`   | bool     | ループバックを含む任意の IP への接続と `http://` を許可（ローカルスタック等でのテスト用。デフォルト: `false`）            |
| `allowedHosts` | []string | 許可するホストの許可リスト（ホスト名、または `host:port`）。空なら全ホスト許可（IP の検査は別途有効）                      |
| `deniedHosts`  | []string | 拒否するホストのリスト（ホスト名、または `host:port`）。`allowedHosts` の後、リダイレクトの各ホップでも検査                |
| `deniedCIDRs`  | []string | `SKIP_SECURE_CLIENT=true` でも接続してはならない CIDR（内部の管理用ネットワークなど）                                     |
| `maxSize`      | int64    | ダウンロード/base64/text コンテンツの最大バイト数。0 または未指定でデフォルト 524288000（500MiB）                         |

各フィールドは環境変数でも上書きできます（`FILEFETCH_MAXSIZE`, `FILEFETCH_ALLOWLOCAL`, `FILEFETCH_ALLOWEDHOSTS`, `FILEFETCH_DENIEDHOSTS`, `FILEFETCH_DENIEDCIDRS`）。

```yaml
fileFetch:
  allowLocal: false
  maxSize: 524288000 # 500MiB
  # allowedHosts:
  #   - example.com
  #   - files.example.com:8443
  # deniedHosts:
  #   - vault.internal
  # deniedCIDRs:
  #   - 10.100.0.0/16
```

#### `telemetry`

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
    http:
      url: ${OTEL_EXPORTER_OTLP_TRACES_ENDPOINT}
      headers: ${OTEL_EXPORTER_OTLP_HEADERS_JSON}
```

```sh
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

##### オートスケール用のメトリクス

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

KEDA は `threshold` を 1 レプリカあたりの目標値として扱うので、必要なレプリカ数は query の値を `threshold` で割った数になります。ラベルセレクタ（`job`）はスクレイプ設定に合わせてください。複数レプリカで動かす際の要件は下の「Kubernetes / 複数レプリカでの運用」を参照してください。

## Kubernetes / 複数レプリカでの運用

複数レプリカで動かす場合（およびリクエストを落とさずにローリングアップデートする場合）のチェックリストです。

- **Redis を使う。** `memory` と `sqlite` のストアはプロセスごとのため、セッション・OAuth の状態・トークンが Pod 間で共有されません。単一 Pod 専用です。インメモリストアで起動すると、起動時に警告ログを出します。
- **`gateway.encryptKey` を設定し、全 Pod で共有する**（Secret から渡すなど）。未設定でインメモリストアの場合は Pod ごとにランダムな鍵を生成するため、ある Pod が発行したトークンを別の Pod が読めません。`redis` では必須です。
- **WebMCP リバースゲートウェイ（`transport: reverse`）は単一レプリカ専用。** ブラウザ拡張の WebSocket と、それ宛ての `/mcp` 呼び出しが同じプロセスに届く必要があるため、専用の単一レプリカ Deployment として動かしてください。
- **プローブ**: liveness に `/healthz`、readiness に `/readyz` を使います。`/readyz` はシャットダウンが始まると直ちに `503` を返します。
- **グレースフルシャットダウン**: Kubernetes 標準の `lifecycle.preStop.sleep` を使います（イメージは distroless のため、`exec` で `sleep` を呼ぶフックは動きません）。終了中の Pod は readiness に関係なく Service のエンドポイントから外され、SIGTERM は `preStop` の完了後に送られるので、この sleep の間にエンドポイントの更新が反映されます。そのうえで `gateway.shutdown.drainDelay: -1s` でゲートウェイ側の待機を無効にします。SIGTERM を受けると、`gateway.shutdown.timeout`（デフォルト `30s`）を上限に処理中のリクエストの完了を待ちます。`terminationGracePeriodSeconds` は `preStop` の sleep + `timeout` に余裕を足した値（例: `60`）以上にしてください。`preStop` を使わない場合は `drainDelay` をデフォルト（`5s`）のままにすると、`/readyz` を失敗させたうえでその間は受け付けを続けてから接続の受け付けを止めます。
- **タイムアウト**: `gateway.timeouts.readHeader`（`10s`）と `idle`（`120s`）にはデフォルトがあります。`read` / `write` は MCP の Streamable HTTP / SSE や edge の WebSocket が長時間接続のためデフォルトで無制限で、設定するとそれらの接続も切れます。`gateway.maxRequestBodySize` はデフォルトで無効です。base64 のファイル内容をツール引数で渡す呼び出し元がいる場合は、`fileFetch.maxSize` × 4/3 より大きく設定してください。
- **メモリ**: `GOMEMLIMIT` をコンテナのメモリ上限の 80〜90% 程度に設定し、OOM Kill される前に Go の GC が働くようにします。
- **オートスケール**: CPU ではなく処理中リクエスト数かリクエストレートでスケールさせます（[オートスケール用のメトリクス](#オートスケール用のメトリクス) 参照）。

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

### 1.28.x 以前からのアップグレード

1.29.0 から、Manifold は Agent Skills を MCP の Skills 拡張（SEP-2640）で配信できます（[Skills over MCP](#skills-over-mcpx-mcpskills) を参照）。`x-mcp.skills` の無い spec の挙動は従来と変わりません。

- **`tools.file`**: `skills` 節が加わりますが、`version` は `1` のままです。旧バージョンのゲートウェイはファイルを読むときに未知のキーを無視する（厳密なデコードをしない）ので、`skills` 節のあるファイルでも 1.28.x 以前は起動し、ツールは配信します（スキルを配信しないだけです）。ローリングアップデートとロールバックに特別な順序は要りません。すでに `tools.file` を使っている spec に `x-mcp.skills` を足すときは、1.29.0 をデプロイする前に `manifold openapi generate` でファイルを作り直してください。`tools.file` を使うとゲートウェイはライブの spec を読まないので、ライブの spec にだけ足したスキルは検出できず、ファイルにあるもの（スキルなし）をそのまま配信します。再生成の漏れは、CI の `manifold openapi generate --check` で検出してください。起動時の照合（`generated skills are stale`）は、ファイルとその中身、および現在の設定との整合性を見るものです。ファイルに埋め込んだ spec の `x-mcp.skills` の宣言が `skills` 節と食い違う場合や、描画後のファイルが記録した digest と合わない場合（`tools.overrides`・`tools.include`・`tools.exclude` を変えた、ファイルを手で編集した、など）に起動に失敗します。
- **ツール名を変えた後**: スキルがあると、`tools.overrides`・`tools.include`・`tools.exclude` は `SKILL.md` の描画結果にも効きます。これらを編集したら `tools.file` を作り直してください（`tools.exclude` ではすでに必要でした）。
- **MCP バックエンド**: MCP バックエンドのサーバーには、`io.modelcontextprotocol/skills` 拡張を常に宣言し、`skills/list`（上流にスキルが無ければ空の一覧）と `skills/get` に答えるようになります。これまでそのまま転送していた上流の `skill://` リソースは、`skill://<サーバー名>/...` で公開します。上流のスキルを元の URI のままゲートウェイ経由で読んでいたクライアントは、新しい URI を使う必要があります。

1.29.0 で `redis.tls_ca_file`、`tls_cert_file`、`tls_key_file`、`tls_server_name` を追加しました。既存の設定の変更は不要です。1.28.x 以前はこれらを無視し、サーバー証明書をシステムの信頼ストアで検証します。そのため、プライベート CA を使う構成では、旧バージョンの Pod は起動時に接続に失敗します。検証なしの接続に切り替わることはありません。

- **ローリングアップデート中は**、すべての Pod が 1.29.0 以降になってから `tls_*` を追加してください。
- **1.28.x 以前へロールバックする場合は**、旧バージョンに `tls_*` がないことに注意してください。旧バージョンは、サーバー証明書をシステムの信頼ストアと接続先のホスト名で検証し、クライアント証明書を提示しません。1.29.0 のうちに、この条件で接続できる設定へ次の順で変えてください。
  1. Redis にプライベート CA やクライアント証明書が必要な場合は、先に Redis 側を、システムの信頼ストアで検証できる証明書に切り替え、クライアント証明書を要求しないようにしてください。そのまま `tls_*` を外すと、1.29.0 でも接続できなくなります。切り替えられない場合、ロールバックには停止が伴います。
  2. 接続先が証明書に含まれないために `tls_server_name` を設定している場合は、クライアントが接続するすべてのホストを証明書に含めてください。対象は `addrs` または `url` のホスト、Cluster が通知するノードのアドレス（`cluster_mode`）、Sentinel が返すマスターのアドレス（`master_name`）です。接続先を変えるか、証明書を発行し直してください。IP アドレスには IP の SAN が必要です。
  3. そのあとで `tls_*` を外してください。`tls_*` には `tls: true` か `rediss://` の URL が必要なので、外しても TLS は有効なままです。

  手順 3 までは、1.29.0 が `tls_ca_file` と `tls_server_name` で検証を続けます。そのため、手順 1 と 2 の変更は、この検証にも通る必要があります。`tls_ca_file` はシステムの信頼ストアを置き換えるので、Redis の証明書を切り替える前に、現在の CA と新しい CA の両方を `tls_ca_file` に入れて再起動してください。発行し直す証明書には、現在の `tls_server_name` の名前も残してください。

  `cluster_mode` と `master_name` を使わない通常の `url` 接続で、`rediss://...?skip_verify=true` を使う場合は、どのバージョンでも証明書の検証を省くため、上の信頼ストアとホスト名の条件は当てはまりません。`cluster_mode` と `master_name` は `url` を読まないため、`skip_verify` は効きません。1.28.0 以前へ戻す場合は、`url` と `tls: true` の組み合わせについて [1.28.0 以前からのアップグレード](#1280-以前からのアップグレード) も参照してください。

**`transport: reverse` にも `callTimeout` が効くようになります。** 1.28.x 以前は、ドキュメントでは `callTimeout` が効くことになっていましたが、タブへ転送した `tools/call` は呼び出し元が諦めるまで待ち続けていました。今後は `callTimeout`（既定 `60s`。未設定でも適用）で打ち切り、タブが応答しなかったことを伝えるツールエラーを返します。タブ接続時に送る `tools/list` にも同じ上限が掛かります。時間内に応答がなければ、ほかの `tools/list` のエラーと同じく、その接続は失敗します。タブ側で 60 秒を超える処理をするツールがある場合は、アップグレードの前にそのサーバーの `callTimeout` を延ばしてください。旧バージョンは reverse サーバーの `callTimeout` を受け付けて無視するので、ローリングアップデートとロールバックで設定を変える必要はありません。

### 1.28.0 以前からのアップグレード

1.28.1 から Redis クライアントが go-redis v9.24 になり、`redis.url` の扱いが厳しくなります。今動いている URL なら設定の変更は不要です。

- **`tls: true` が `url` にも効くようになります。** 1.28.0 以前は `url` を指定すると `tls` を無視していたため、`url: redis://...` と `tls: true` の組み合わせは平文で接続していました。今後は TLS で接続します。この設定で TLS を使わない Redis に接続している場合は、`tls: true` を外してください。
- **解析できない `url` は panic ではなく、起動時に `invalid redis url: ...` のエラーになります。** go-redis v9.24 は、もともと動かない値（負のデータベース番号、負の `pool_size` / `read_buffer_size` / `write_buffer_size` など）も拒否します。エラー文には URL を含めないので、パスワードはログに出ません。

1.28.0 以前へのロールバックに設定の変更は不要です。ただし `url: redis://...` と `tls: true` の組み合わせは例外です。1.28.0 以前はこの組み合わせで `tls` を無視し、平文で接続します（Redis が TLS を必須にしていれば接続に失敗します）。ロールバックの前に、URL を `rediss://...` に変えてください。`rediss://` はどのバージョンでも TLS を有効にします。保存データの形式も変わりません。

### 1.26.x 以前からのアップグレード

1.27.0 から、ガードレールの `post_call` は、結果に含まれる埋め込みリソース（`resource`）のテキストも検査します。1.26.x 以前は `text` の Content と `structuredContent` だけを検査し、埋め込みリソースは検査せずに通していました。設定の変更は不要ですが、`post_call` が有効な環境では次の点が変わります。

- 埋め込みリソースのテキストを返すツールでは、ガードレールへ送る `texts` の件数が増えます。これまで通っていた結果が、書き換えられたり `BLOCKED` になったりすることがあります。
- `additional_provider_specific_params` に `method`（`tools/call`）が加わります。既存の `server`・`service`・`tool` は変わりません。

`resources/read` の検査（`mode` の `resource_read`）とファイルの検査（`files.enabled`）は、設定したときだけ有効になります。どちらも 1.26.x 以前は知らない設定です。`mode` に `resource_read` を書いた設定は旧バージョンでは検証エラーで起動できないため、ローリングアップデートではすべての Pod が 1.27.0 以降になってから追加し、ロールバックの前に外してください。`files` は旧バージョンでは無視されます。

### 1.25.x 以前からのアップグレード

1.26.0 から、`manifold openapi generate` は `spec` が Swagger 2.x のサーバーにも生成物ファイルを書きます（`format: swagger2`）。1.25.x 以前はこうしたサーバーをスキップしていました。既存の `format: openapi3` のファイルは変わらないので、再生成は不要です。`openapi tools`、`openapi generate --check`、`openapi diff` も Swagger 2.x のサーバーをスキップしなくなります。

旧バージョンのゲートウェイは `format: swagger2` のファイルを読めず、起動時に `generated tools file: unsupported format "swagger2"` で失敗します。

- **ローリングアップデート中**: Swagger 2.x のサーバーに `tools.file` を追加するのは、すべての Pod が 1.26.0 以降になってからにしてください。その設定を受け取った旧バージョンの Pod は起動に失敗します。
- **ロールバック**: 1.25.x 以前へ戻す前に、Swagger 2.x のサーバーから `tools.file` を外してください。外すと起動時に `spec` を読む動作に戻り、1.25.x でもそのまま動きます。

1.26.0 では、Swagger 2.x の spec から作るツールを OpenAPI 3.x と同じ規則に揃えました。設定の変更は不要ですが、Swagger 2.x のツールの input schema と一部の挙動が変わります。

- **`[` `]` を含む名前**: パラメータ名とリクエストボディのプロパティ名を `ids[]` → `ids_` のように変換して公開します（[パラメータ名とリクエストボディ](#パラメータ名とリクエストボディ) 参照）。これまでは元の名前のまま公開していたため、プロパティ名を検証するクライアントではツール一覧の取得自体が失敗していました。該当するツールを元の名前で呼び出していたクライアントは、新しい名前で呼び出す必要があります。JSON ボディの中のキーは、元の名前のまま渡しても上流へそのまま送ります。
- **input schema**: `in: body` のプロパティと `in: formData` のパラメータが、ネストした object、配列の `items`、`enum`、`required` まで展開されます。これまでは型と説明だけでした。
- **`in: formData` の配列**: `collectionFormat` に従って送ります。これまでは Go の表記（`[a b]`）がそのまま 1 つの値として送られていました。
- **バイナリのレスポンス**: 2xx のレスポンスのスキーマが `type: file`（または `format: binary`）の operation は `binaryResponse: true` になり、OpenAPI 3.x と同じくバイナリとして扱います。
- **GET / DELETE のリクエストボディ**: spec がボディを定義していて値が渡されれば送ります。これまでは GET / DELETE では渡された値を捨てていました（OpenAPI 3.x も同様に変わります）。
- **400 以上のレスポンス**: 上流 API が 400 以上を返したとき、レスポンスボディ（空なら HTTP ステータスの文言）と `Content-Type` をそのままツールの結果として返します。これまで Swagger 2.x のツールだけはツールのエラー（`isError: true`）として返していました。`isError` で失敗を判定していたクライアントは、結果の内容で判定してください。

### 1.24.x 以前からのアップグレード

1.25.0 から、OAuth の `state`、ゲートウェイが発行する認可コード、上流のリフレッシュセッションを、値そのものを含むキーではなく SHA-256 のキーで保存します。これらの値はストアのキー・Redis のコマンド・トレースに現れなくなります。旧バージョンが書いたエントリは 1.25.0 でも読めるため、アップグレード後も既存のログインとリフレッシュトークンはそのまま使えます。逆方向は読めないため、新旧の Pod が混在する間は次の点に注意してください。

- **ローリングアップデート中**: 1.25.0 の Pod が保存したログイン・認可コード・トークン更新を旧バージョンの Pod が処理すると失敗します（`invalid or expired session`、`invalid or expired code`、`invalid_grant`）。保存済みのエントリは削除されないので、新しい Pod に届いた再試行は成功します。再ログインが必要になるかはクライアントの動作によります。ロールアウトを短く保つか、バージョンの混在を避けたい場合は `strategy: Recreate`（短い停止を伴う）を使ってください。
- **ロールバック**: 1.25.0 で運用した後に 1.24.x へ戻すと、1.25.0 が発行・更新したリフレッシュセッションは旧バージョンで読めないため、該当するクライアントは再ログインが必要です。

## 下流クライアントの登録

Manifold は、前段の MCP クライアントに対しては OAuth 2.1 認可サーバーとして、プロキシ先のバックエンドに対しては OAuth クライアントとして振る舞います。下流クライアントを Manifold に認識させる方法は 2 つあります。

- **動的クライアント登録（RFC 7591）** — クライアントが `/{server_name}/auth/clients` にメタデータを POST し、生成された `client_id` を受け取る。常に利用可能
- **Client ID Metadata Document（CIMD）** — クライアントが HTTPS URL を `client_id` として提示し、Manifold がその URL からメタデータドキュメントを取得する。`oauth.cimd.enabled` で有効化

```mermaid
flowchart LR
  C[MCP クライアント] -->|client_id| L[認可エンドポイント]
  L --> R{クライアント解決}
  R -->|DCR 登録済み| OK[クライアント登録情報]
  R -->|HTTPS URL かつ CIMD 有効| D[メタデータドキュメント取得]
  D --> OK
  R -->|それ以外| E[401 invalid_client]
  OK --> U{上流クライアント解決}
  U -->|clients に一致| A[上流の認可エンドポイントへリダイレクト]
  U -->|不一致かつ unknownClient が default| A
  U -->|不一致かつ unknownClient が reject| E
```

### Client ID Metadata Document

```yaml
oauth:
  cimd:
    enabled: true
    allowedOrigins:
      - https://client-a.example.com
    cacheTTL: 1h
    maxDocumentSize: 65536
```

有効にすると `/.well-known/oauth-authorization-server/mcp/{server_name}` が `client_id_metadata_document_supported: true` を広告し、DCR 登録済みでない `client_id` はドキュメント URL として扱われます。受け入れるのは以下をすべて満たす場合だけです。

- `https` スキームで、ホストが IP リテラルでも `localhost` でもないホスト名、パスが `/` 以外、fragment と userinfo が無い
- `allowedOrigins` が指定されている場合、その origin に含まれる
- レスポンスが `200` かつ `Content-Type: application/json` で、`maxDocumentSize` 以下、リダイレクトを追従せずに取得できる
- ドキュメントの `client_id` が要求された `client_id` と文字列として完全一致する（正規化しない）
- `redirect_uris` が非空で、各要素が `https` を使うか、`http` の場合はホストが loopback（`localhost` / `127.0.0.1` / `[::1]`。ポートは任意）であること
- `token_endpoint_auth_method` が未指定または `none`（CIMD クライアントはパブリッククライアント）
- `grant_types` が指定されている場合、`authorization_code` を含む

解決したクライアントは `cacheTTL` とレスポンスの `Cache-Control: max-age` の短い方の期間キャッシュされます（`no-store` / `no-cache` ならキャッシュしません）。それ以外はすべて `invalid_client` として拒否し、理由はログにのみ記録します。CIMD クライアントは特定の MCP サーバーに紐づかないため、`/authorize` エイリアスではなくサーバー名を含む認可エンドポイント（`/{server_name}/auth/login`）へアクセスする必要があります。

`private_key_jwt` と `jwks_uri` には対応していません。

### 下流クライアントと上流クライアントのマッピング

マッピングが無い場合、すべての下流クライアントが 1 つの上流クライアントを共用するため、上流の同意画面には常に Manifold として表示されます。そのクライアントに対する上流セッションが既にあると、別の下流クライアントがユーザーの同意なしに認可コードを取得できてしまいます（confused deputy）。Manifold 自身は同意ページを持たないため、代わりに下流 `client_id` ごとに専用の上流クライアントを割り当て、上流の認可サーバーにそのクライアント名で同意画面を出させ、同意状態もクライアント単位で管理させます。

```yaml
mcpServers:
  my-api:
    spec: https://example.com/api/openapi.json
    baseURL: https://example.com
    oauth2:
      authURL: https://example.com/oauth/authorize
      tokenURL: https://example.com/oauth/token
      scopes: [read, write]

      clients:
        - downstreamClientID: "https://client-a.example.com/oauth-client.json"
          clientID: client-a
          clientSecret: ${CLIENT_A_SECRET}
        - downstreamClientID: "https://client-b.example.com/.well-known/oauth-client"
          clientID: client-b
          clientSecret: ${CLIENT_B_SECRET}

      unknownClient: reject
```

`clients` を下流 `client_id` をキーにした map ではなくリストにしているのは、設定ローダーが map のキーを小文字化し、さらに `.` で分割してしまうためです。CIMD の URL も DCR が発行する `client_id` もそのままでは残らないので、値の位置（`downstreamClientID`）に置いて 1 バイトも変えずに保持しています。

このマッピングは whitelist も兼ねます。`unknownClient: reject`（`clients` を指定した時点での既定値）では、マッピングの無い下流クライアントは `invalid_client` で拒否され、拒否した `client_id` ・クライアント名・サーバー名が監査用にログへ出力されます。Manifold が上流へのリダイレクトを省略する経路は無く、同意の判断は常に上流で行われます。

`clients` / `unknownClient` とは独立に、DCR で登録したクライアントは登録元の MCP サーバーでしか使えません（CIMD クライアントは横断して使えます）。詳細は `docs/design/dcr-client-server-binding.ja.md` を参照してください。

`unknownClient: default` を指定すると、マッピングの無いクライアントは従来どおり共用の `clientID` / `clientSecret` にフォールバックします。

```yaml
      unknownClient: default
      clientID: manifold
      clientSecret: ${MANIFOLD_SECRET}
      authParams:
        prompt: consent
```

ただし `default` では confused deputy を完全には防げません（マッピングの無いクライアントは上流から見ると Manifold のままです）。`authParams` で `prompt: consent` を付与すると軽減できますが、`prompt` は OpenID Connect のパラメータであり、純粋な OAuth 2.0 認可サーバーでは無視されることがあります。本番用途では `reject` と明示的な `clients` の whitelist を推奨します。

なお、`oauth2` を書かない MCP バックエンド向けの OAuth 2.1 自動検出は、`cimdClientID` が設定されていて上流が CIMD に対応していれば CIMD を使い、それ以外は Manifold 自身を DCR で登録します。`clientRegistration: cimd` / `dcr` を指定するとその方式のみを使い、フォールバックしません（上流が非対応なら検出エラー）。`clients` はどちらの方式にも適用されません。

## ツール認可（OPA サイドカー）

Manifold は `tools/call` / `tools/list` に対して、呼び出し元がどの `server/tool` を使えるかを外部の [OPA](https://www.openpolicyagent.org/) サイドカーへの問い合わせで判定・強制できます。既定は無効（`authz.enabled: false`、既存動作を維持）です。認証・グループ解決・ポリシー保存は Manifold の責務外で、前段が注入するアイデンティティヘッダーをそのまま信頼し、判定だけを OPA に問い合わせます。

```yaml
authz:
  enabled: true
  opaURL: http://localhost:8181
  timeout: 3s
  decisionPath:
    list: /v1/data/mcp/authz/allowed_tools
    call: /v1/data/mcp/authz/allow
    catalog: /v1/data/mcp/authz/allow_catalog
  headers:
    userID: x-user-id
    userGroups: x-user-groups
  input:
    user: user
    groups: groups
    server: server
    service: service
    tool: tool
    tools: tools
    toolName: name
    fromHeaders:
      tenant:
        header: x-tenant-id
        required: true
```

| フィールド | 型 | 既定値 | 説明 |
| ---------- | -- | ------ | ---- |
| `enabled` | bool | `false` | authz ミドルウェアを有効化します。以下のフィールドは `true` のときのみ参照されます |
| `opaURL` | string | `http://localhost:8181` | OPA サイドカーのベース URL（`http` または `https`） |
| `timeout` | duration | `3s` | 判定 1 回あたりの HTTP タイムアウト |
| `decisionPath.list` | string | `/v1/data/mcp/authz/allowed_tools` | `tools/list` ごとに 1 回問い合わせる OPA のデータパス |
| `decisionPath.call` | string | `/v1/data/mcp/authz/allow` | `tools/call` ごとに問い合わせる OPA のデータパス |
| `decisionPath.catalog` | string | `/v1/data/mcp/authz/allow_catalog` | `GET /mcp/list?tools=true` ごとに問い合わせる OPA のデータパス（後述の「ポリシー作成用のツール一覧」参照） |
| `headers.userID` | string | `x-user-id` | 呼び出し元のユーザー ID を運ぶ受信ヘッダー名 |
| `headers.userGroups` | string | `x-user-groups` | 呼び出し元のグループをカンマ区切りで運ぶ受信ヘッダー名 |
| `headers.bypass` | string | `x-authz-bypass` | 完全一致で文字列 `true` を設定すると、そのリクエスト 1 件の authz 強制を無効化する受信ヘッダー名（後述の「テナントごとに認可を無効化する」参照） |
| `input.user` | string | `user` | 全ての判定 input で呼び出し元のユーザー ID に使う JSON キー |
| `input.groups` | string | `groups` | 全ての判定 input で呼び出し元のグループに使う JSON キー |
| `input.server` | string | `server` | `tools/call` の input、および `tools/list` の各配列要素でサーバー名に使う JSON キー |
| `input.service` | string | `service` | `tools/call` の input、および `tools/list` の各配列要素でサービスコード（`service.code`、未設定ならサーバー名）に使う JSON キー |
| `input.tool` | string | `tool` | `tools/call` の input でツール名に使う JSON キー |
| `input.tools` | string | `tools` | `tools/list` の input でツール配列に使う JSON キー |
| `input.toolName` | string | `name` | `tools/list` の各配列要素でツール名に使う JSON キー |
| `input.fromHeaders` | map[string]object | `{}` | 判定 input のフィールド名 → その値を読み取る受信ヘッダーの定義のマップ。既定は空で、何も追加しない。後述の「マルチテナントのポリシーデータ」参照 |
| `input.fromHeaders.<field>.header` | string | — | そのフィールドの値を運ぶ受信ヘッダー名。必須で、有効な HTTP ヘッダー名であること |
| `input.fromHeaders.<field>.required` | bool | `true` | `true`（既定。キーを省略した場合も同じ）ならヘッダーの欠落・空で拒否する。`false` なら拒否せず、そのフィールドを判定 input に入れない |
| `input.fromHeaders.<field>.type` | string | `string` | ヘッダーの生値を JSON のどの型にするか: `string` / `list` / `number`。空文字は `string` と同義で、それ以外の値は起動時に拒否される |

Manifold は `headers.userID` の値を不透明な文字列として扱います。中身を解釈せず、そのまま判定 input のうち `authz.input.user` が指すキー（既定 `user`）に渡すだけです。マルチテナント環境ではテナントを含む形式（例: `{tenant}:{user}`）にして、ポリシー側がテナントを区別できるようにすることを推奨します。または `input.fromHeaders` を使う方法もあります（後述の「マルチテナントのポリシーデータ」参照）。この場合 `headers.userID` にテナントを埋め込む必要はありません。`headers.userGroups` の値も同様に、表示名ではなく不変の不透明 ID（[ULID](https://github.com/ulid/spec) など）を推奨します。表示名は変わりうるためです。

`input` を使うと、ポリシー側の既存の input 契約に Manifold を合わせられる（ポリシー側を Manifold の既定名に書き換える必要がない）。同じ input オブジェクトに同居するキーは互いに異なる値でなければならない: `user` / `groups` / `server` / `service` / `tool`（`tools/call` の input）、`user` / `groups` / `tools`（`tools/list` の input）、`server` / `service` / `toolName`（`tools/list` の各配列要素）。いずれかの組で衝突すると起動時のバリデーションで拒否される。各キーは空文字も不可。`input.fromHeaders` のフィールド名も同様に空文字不可で、上記のトップレベルのキー（改名されていれば改名後の `user` / `groups` / `server` / `service` / `tool` / `tools`）と衝突してはならない。OPA に渡る JSON のキーは case-sensitive なので比較も case-sensitive で、既定のままなら `User` という名前のフィールドは `input.user` とは別キーなので通る。`toolName` は予約されない: `tools` 配列の要素内のキーであってトップレベルには出ないため。同じヘッダーを複数のフィールドに割り当てることは可能。

### 前提条件

Manifold は `headers.userID` / `headers.userGroups`（設定していれば `headers.bypass` および `input.fromHeaders` に列挙した全ヘッダーも含む）を検証せずそのまま信頼します — WebMCP reverse gateway の `forwardAuth` モードと同じ注意点です（`docs/design/webmcp-reverse-gateway.md` の Trust boundary 節を参照）。`authz.enabled` を有効にする前に以下を満たしてください。

- 前段のプロキシが、クライアント由来の同名ヘッダーを必ず strip または上書きし、呼び出し元が自分のアイデンティティを偽装できないようにする
- そのプロキシを経由しない Manifold への直接アクセスを、ネットワーク層（Kubernetes の `NetworkPolicy` 等）で遮断する
- **`headers.bypass` は識別用ヘッダーよりもさらに機微です**: 呼び出し元がこれを `true` に設定できると、アイデンティティやグループ所属に関係なく自分のリクエストの認可を完全に無効化できます。前段のプロキシは同じ厳格さで strip または上書きし、そのプロキシを経由せず Manifold に到達しうるネットワーク経路はすべて（別レイヤーでの認証で済ませるのではなく）ネットワーク層で完全に遮断してください

### input / data の契約

Manifold は `tools/call` ごとに `opaURL + decisionPath.call` へ、`tools/list` ごとに `opaURL + decisionPath.list` へ（ツールごとではなく一括で）、`GET /mcp/list?tools=true` ごとに `opaURL + decisionPath.catalog` へ `{"input": ...}` を POST します。prompts にはツールの使い方の指示が含まれうるため、ツールと同じ2つの判定に同じ形の入力で掛けます。`prompts/get` は prompt 名を `tool` として `decisionPath.call` へ、`prompts/list` は各 prompt を `tools` の要素として `decisionPath.list` へ問い合わせます。同じ名前のツールと区別できるよう、prompt 名には `prompt:` を付けて渡します（prompt `summarize_pet` は `prompt:summarize_pet` として判定されます）。`:` は MCP がツール名に推奨する文字に含まれないため、ツール名と衝突しにくくなっています。ポリシーでは `<server>/prompt:<name>` のルールで prompt を許可します（例: `petstore` の全 prompt なら `petstore/prompt:*`）。以下の例は既定の `authz.input` キー名を使っている。各キーは変更可能（前述の `input` の表を参照）。

```jsonc
// tools/call
{"input": {"user": "user-042", "groups": ["team-finance"], "server": "billing-svc", "service": "billing", "tool": "create_invoice"}}
// → {"result": true}

// tools/list
{"input": {"user": "user-042", "groups": ["team-finance"], "tools": [{"server": "billing-svc", "service": "billing", "name": "create_invoice"}, ...]}}
// → {"result": [{"server": "billing-svc", "service": "billing", "name": "create_invoice"}, ...]}

// GET /mcp/list?tools=true
{"input": {"user": "user-042", "groups": ["team-finance"]}}
// → {"result": true}
```

`service` はサーバーの `service.code` です（未設定ならサーバー名なので、`service` を書かない設定では `server` と同じ値になります）。`server` の代わりに `service` で照合するポリシーは、サービスに属するサーバーとエージェントをまとめて許可できます（[サーバーをサービスでまとめる](#サーバーをサービスでまとめるservice) 参照）。`tools/list` の結果は `server` と `name` だけでリクエストと照合するため、ポリシーは input の要素をそのまま返しても、`{server, name}` だけを返しても構いません。

> **注意: 既存のポリシーと prompts**
> ツールの判定は変わりませんが、prompts も同じ2つの判定に掛かるため、既存のポリシーが prompts も判定します。
>
> - サーバー全体を許可するルール（`*` は `prompt:summarize_pet` にも一致するので、例えば `petstore/*`）や名前を見ないルール（「このグループは全部許可」など）は、そのサーバーの prompts も許可します。ツール名を列挙したルール（`petstore/getpetbyid`、`*/getpetbyid` など）はどの prompt も許可しないため、`<server>/prompt:<name>` のルールで許可するまで prompts は見えません。
> - MCP バックエンドが prompts を広告するようになり、クライアントが `prompts/list` / `prompts/get` を呼ぶため、OPA への問い合わせが増えます（prompt を持たないバックエンドでは増えません）。
> - prompt 名は `prompt:<name>` として `tool` / `tools[].name` に現れます。OPA の decision log にも同じ名前で記録されます。

OPA 側の `data` の形は Manifold が規定しません。ポリシー側で自由に構成できます。[`examples/opa/`](examples/opa/) に動作する `policy.rego` と `data.json`（`data.policies[<group id>].tools` を `<server>/<tool>` の glob パターン一覧、`data.policies[<group id>].catalog` を真偽値とする例）があります。

### マルチテナントのポリシーデータ

`input.fromHeaders` は判定 input のフィールド名を受信ヘッダーにマッピングする。前段のアイデンティティ層がすでに知っている値（テナント ID・リージョンなど）を、`headers.userID` にエンコードすることなくポリシーへ渡せる。設定した各フィールドは全ての判定種別（`tools/call`、`tools/list`、`GET /mcp/list?tools=true`）で解決され、`user` / `groups` などと並ぶトップレベルのフィールドとして追加される。

```yaml
authz:
  input:
    fromHeaders:
      tenant:
        header: x-tenant-id
        required: true
      roles:
        header: x-roles
        required: false
        type: list
      seat_count:
        header: x-seat-count
        type: number
```

```jsonc
// tools/call
{"input": {"user": "user-042", "groups": ["team-finance"], "server": "billing-svc", "tool": "create_invoice", "tenant": "acme", "roles": ["admin", "auditor"], "seat_count": 42}}
```

`type` はヘッダーの生値を JSON のどの型にするかを決める。

| `type` | 判定 input の値 | 備考 |
| ------ | --------------- | ---- |
| `string`（既定） | ヘッダーの生値そのまま | |
| `list` | 文字列の配列 | `,` で分割し各要素を trim、空要素は除去する（`headers.userGroups` と同じ規則） |
| `number` | JSON の数値 | 生値の桁をそのまま送り、丸めない。数値として解釈できない値は `required` の真偽にかかわらず拒否する |

`required` の既定は `true`。キーを省略すればアイデンティティヘッダーと同じ fail-closed のままになる。`required: false` を指定した場合、ヘッダーの欠落・空（`list` で非空要素が 1 つも無い場合を含む）では空の値を送るのではなく、そのフィールドを**判定 input から丸ごと省く**。ポリシー側では存在チェックを入れること。

```rego
# x-roles ヘッダーが無かったリクエストでは input.roles 自体が存在しないため、
# 直接参照せず既定値付きで読む。
roles := object.get(input, "roles", [])
```

この `tenant` フィールドがあれば、`data` をフラットではなくテナント単位で構成できる。`user` に規約を埋め込まなくても 1 つの bundle で全テナントに対応できる。

```rego
package mcp.authz

default allow := false

allow if {
	tenant_policies := data.tenants[input.tenant].policies
	some group in input.groups
	some pattern in tenant_policies[group].tools
	glob.match(pattern, ["/"], sprintf("%s/%s", [input.server, input.tool]))
}
```

これは前述の `headers.userID` に対する `{tenant}:{user}` 形式の規約の代替になる。`input.fromHeaders` がテナントを明示的に解決するため、`headers.userID` はそのテナント内でユーザーを識別できれば十分になる。

#### テナントごとのデータ配布

Manifold が知っているのは `opaURL` と `decisionPath.*` だけで、policy と `data` をサイドカーへ届ける経路は OPA 側の責務になる（bundle を HTTP で配る方法は後述の「運用上の推奨事項」を参照）。`data` をテナントで引く構成にしたら、どこまで細かく分割するかを選べる。

```mermaid
flowchart LR
    M[Manifold] -->|"POST /v1/data/mcp/authz/allow<br/>input.tenant = acme"| O[OPA sidecar]
    O -.->|poll| B[(bundle サービス)]
    B -.->|"mcp-authz/policy.tar.gz<br/>roots: mcp/authz"| O
    B -.->|"tenants/acme/bundle.tar.gz<br/>roots: tenants/acme"| O
    B -.->|"tenants/globex/bundle.tar.gz<br/>roots: tenants/globex"| O
```

1 つの OPA に複数の bundle を読み込ませ、それぞれが `data` の重ならない部分木を所有する形にできる。あるテナントのポリシーデータを、他のテナントと独立に配布・ロールバックできるようになる。OPA 側の設定は次のようになる。

```yaml
services:
  bundles:
    url: https://bundles.example.com
bundles:
  policy:
    service: bundles
    resource: mcp-authz/policy.tar.gz
  tenant-acme:
    service: bundles
    resource: tenants/acme/bundle.tar.gz
  tenant-globex:
    service: bundles
    resource: tenants/globex/bundle.tar.gz
```

各 bundle の `.manifest` で所有する部分木を宣言する。前述の Rego は `data.tenants[input.tenant]` のまま変更不要。

```jsonc
// mcp-authz/policy.tar.gz
{"revision": "2026-08-29-01", "roots": ["mcp/authz"]}
// tenants/acme/bundle.tar.gz
{"revision": "2026-08-29-01", "roots": ["tenants/acme"]}
```

OPA が bundle をマージする仕組み上、制約が 3 つある。

- **roots は重複できない。** 別の bundle の root と衝突する bundle（`["tenants"]` と `["tenants/acme"]` の同居など）は OPA が activate を拒否する。分割するなら全テナントを分割する必要があり、共通のデータをテナント固有データと同じ部分木に置くこともできない
- **分割は分離ではない。** どの bundle も最終的には 1 つの OPA プロセスの 1 つの `data` ツリーに載るため、`data.tenants.globex` を読むポリシーは読める。テナント境界を担保するのは `input.tenant` で引くポリシーの書き方であり、bundle の境界は更新の粒度と障害の影響範囲を区切るだけ
- **テナント追加は OPA の設定変更になる。** `bundles:` は静的な設定なので、テナントが増えるたびにサイドカーの再設定が要る。OPA の [discovery](https://www.openpolicyagent.org/docs/management-discovery) で bundle 一覧そのものを配ることもできるが、可動部品が 1 つ増える。また bundle ごとに独立して poll するため、テナント数が非常に多い場合はこの方法では素直にスケールしない

もう 1 つの選択肢は、サイドカーを共有しないこと。テナントごとに Manifold + OPA のペアを立てれば、サイドカー自体がテナントを表すので `data` にテナント階層は不要になり、`input.fromHeaders` で解決すべきものも無くなる。

| 構成 | `input.fromHeaders` での `tenant` |
| ---- | --------------------------------- |
| 1 つの Manifold + OPA が複数テナントを捌く | 必要 — テナントを区別できるのは判定 input だけ |
| テナントごとに Manifold + OPA のペアを立てる | 不要 — サイドカーが暗黙にテナントを識別する |

### ポリシー作成用のツール一覧

ポリシーを書くには存在する全ての `<server>/<tool>` の組を把握する必要がありますが、`tools/list` は呼び出し元がすでに使える範囲しか返しません。`GET /mcp/list?tools=true` は絞り込みのない一覧を返します。`authz.enabled` が `false` なら誰でも取得できる。`true` なら `tools/call` が `decisionPath.call` に問い合わせるのと同様に `decisionPath.catalog` に問い合わせる — `headers.userID` / `headers.userGroups` で識別し、アイデンティティの欠落・ポリシーでの拒否・Decider のエラーのいずれでも（静的な許可リストにフォールバックすることなく）`403 {"error": "forbidden"}` を返す。

```jsonc
{
  "mcp": [
    {
      "name": "petstore",
      "description": "Swagger Petstore sample API",
      // service.code / service.name。未設定ならサーバー名
      "service": {"code": "pets", "name": "Pet Store"},
      "tools": [
        {"name": "getpetbyid", "summary": "Find pet by ID.", "description": "Returns a single pet."}
      ]
    },
    // WebMCP reverse サーバーのツールはブラウザ接続後にしか決まらないため、
    // ツール一覧の代わりに "dynamic" を返す
    {"name": "billing-svc", "description": "browser app", "service": {"code": "billing-svc", "name": "billing-svc"}, "dynamic": true},
    // 接続に失敗したバックエンドも "tools" の代わりに "error" を付けて一覧には残る
    {"name": "crm", "description": "CRM MCP backend", "service": {"code": "crm", "name": "crm"}, "error": "connect: dial tcp: connection refused"}
  ]
}
```

### テナントごとに認可を無効化する

1 台の Manifold の手前で複数テナントを振り分ける前段プロキシは、`authz.enabled` をグローバルに切り替えなくても、`headers.bypass`（既定 `x-authz-bypass`）を完全一致で文字列 `true` に設定することで、リクエスト 1 件単位で authz を無効化できます。それ以外の値（`True`、`1`、空、ヘッダー自体が無い場合を含む）は通常の authz 判定（fail-closed）に従います。

無効化された場合、そのリクエストでは:

- `tools/call` は OPA に問い合わせず、ツールに直接到達する
- `tools/list` は絞り込みなしでバックエンドの全ツール一覧を返す
- `GET /mcp/list?tools=true` は `decisionPath.catalog` に問い合わせず `200` で全カタログを返す

これはそのリクエスト 1 件に限り `authz.enabled: false` と同じ挙動になります。Manifold は `decision: bypass` をログに出します（`server` / `method` は出ますが、アイデンティティは解決していないため出ません）。これにより監査ログ上で `allow` / `deny` と区別できます。

### fail-closed の挙動

判定が曖昧・失敗するケースはすべて許可ではなく拒否になります。

- `headers.userID` / `headers.userGroups` が欠落・空の場合、OPA に問い合わせず拒否
- `input.fromHeaders` に設定した**必須**フィールドのヘッダーが欠落・空の場合も同様に、OPA に問い合わせず拒否。`required` の既定は `true` で、`required: false` のフィールドは拒否ではなく input からの省略になる
- `input.fromHeaders` の値が設定した `type` として解釈できない場合（`type: number` に数値でないヘッダーが来た等）も、`required` の真偽にかかわらず OPA に問い合わせず拒否
- OPA からの非 200 応答、期待する `result` フィールドが無い応答、タイムアウト、接続失敗はすべて拒否
- `tools/list` での絞り込みは補助的なもの — 呼び出し元が使えないツールをクライアントのツール一覧から隠すためのものであり、強制の本体ではありません。強制は `tools/call` で行われるため、（古い一覧などから）ツール名を知っているクライアントでもそこで拒否されます
- reverse（WebMCP）の `mcpServers` エントリは常に `create_pairing_code` というツールを登録します（`docs/design/webmcp-reverse-gateway.md` を参照）。`authz.enabled` は他のツールと同様にこれも対象にするため、そのサーバーとペアリングできるべきグループには `<server>/create_pairing_code` をポリシーに含める必要があります。含めなければペアリング自体が拒否されます
- これは OPA 自身の内部でも一段成り立ちます: bundle の取得に失敗しても、OPA は最後に activate 済みの bundle で判定を継続します — bundle サーバーの障害が止めるのはポリシーの更新であって、判定そのものではありません。ただし起動後に一度も bundle を activate できていない場合（起動時に bundle サーバーへ到達できなかった等）は `data` が空のままなので、すべての判定が `false` / `[]` になり、同じく fail-closed になります。bundle の取得失敗はそれでも監視・アラートの対象にする価値があります — 後述の「運用上の推奨事項」参照

### 運用上の推奨事項

- すべての `allow` / `allowed_tools` / `allow_catalog` 問い合わせを追跡できるよう、OPA の [decision log](https://www.openpolicyagent.org/docs/management-decision-logs) を有効にする。各イベントには判定結果と、その判定の input と同じフィールド、判定に使ったポリシーデータのリビジョンを含めること — リビジョンが無いと、ある判定がどのポリシー版で下されたのか追跡できない。input のフィールドは判定種別ごとに異なる（前述の「input / data の契約」参照）。以下は `authz.input` の既定名で、それぞれ変更可能:

  | 判定 | 問い合わせ | input のフィールド |
  | ---- | ---------- | ------------------- |
  | `allow` | `tools/call` | `user`, `groups`, `server`, `service`, `tool` |
  | `allowed_tools` | `tools/list` | `user`, `groups`、および `{server, service, name}` の配列 `tools` |
  | `allow_catalog` | `GET /mcp/list?tools=true` | `user`, `groups` |

  解決できた `input.fromHeaders` のフィールドは、上記 3 種すべてにトップレベルで入る。`required: false` のフィールドはヘッダーが無かったリクエストの input には現れないので、decision log に出ていないのは想定どおりであってフィールドの取りこぼしではない。

- ローカルファイルのマウントではなく、ポリシーとデータを OPA の [bundle](https://www.openpolicyagent.org/docs/management-bundles) として HTTP 配布し、ポリシー更新のたびにサイドカーを再起動しなくて済むようにする。bundle 運用にすると decision log の各イベントに `bundles.<name>.revision` が入るようになり、そのリビジョンはここから得られる
- OPA の bundle 取得状況を監視する（取得失敗時の判定への影響は前述の「fail-closed の挙動」参照）: OPA の Health API（`GET /health?bundles=true`）は、設定した全 bundle が少なくとも一度 activate されるまで unhealthy を返すため、readiness probe としても使える。status API や decision log からも取得失敗を検知できる

動作する OPA サイドカーとサンプルのポリシー・データは [`examples/opa/`](examples/opa/) を参照してください。

## HTTP エンドポイント

Manifold が公開する HTTP エンドポイントの一覧です。

### MCP

| メソッド | パス                 | 説明                                     |
| -------- | -------------------- | ---------------------------------------- |
| `POST`   | `/mcp/{server_name}` | MCP リクエスト（Streamable HTTP）。`{server_name}` は `mcpServers` または `agents` のエントリ |
| `GET`    | `/mcp/list`          | 登録済みサーバーの一覧（名前・説明・サービス）取得。`?tools=true` でツール一覧も取得（前述の「ポリシー作成用のツール一覧」参照） |

### OAuth 2.1

| メソッド | パス                                                        | 説明                            |
| -------- | ----------------------------------------------------------- | ------------------------------- |
| `GET`    | `/.well-known/oauth-authorization-server/mcp/{server_name}` | Authorization Server メタデータ |
| `GET`    | `/.well-known/oauth-protected-resource/mcp/{server_name}`   | Protected Resource メタデータ   |
| `GET`    | `/{server_name}/auth/login`                                 | ログインページへリダイレクト    |
| `GET`    | `/{server_name}/auth/callback`                              | OAuth コールバック              |
| `POST`   | `/{server_name}/auth/token`                                 | トークン発行                    |
| `POST`   | `/{server_name}/auth/clients`                               | クライアント動的登録 (RFC 7591) |
| `GET`    | `/authorize`, `/callback`                                   | サーバー名なしのエイリアス      |
| `POST`   | `/token`, `/register`                                       | サーバー名なしのエイリアス      |

### その他

| メソッド | パス                   | 説明                                                          |
| -------- | ---------------------- | ------------------------------------------------------------- |
| `GET`    | `/media/download/{id}` | ストレージ保存コンテンツのダウンロード（`storage.hostURL` 設定時のみ） |
| `GET`    | `/healthz`             | Liveness プローブ。常に `200` |
| `GET`    | `/readyz`              | Readiness プローブ。`200`、グレースフルシャットダウン開始後は `503` |
| `GET`    | `/metrics`             | Prometheus メトリクス（`telemetry.metrics.exporterType: pull` 時のみ） |

## 開発

開発環境のセットアップと変更の提出方法は [CONTRIBUTING.md](CONTRIBUTING.md) を参照してください。

### テスト

ConfigMap からの spec 読み込みテストは [envtest](https://book.kubebuilder.io/reference/envtest.html) を使用しており、`setup-envtest` で取得する `kube-apiserver`/`etcd` バイナリ一式が必要です。`mise install` を一度実行してください（`setup-envtest` は [`mise.toml`](mise.toml) に定義済み）。`make test` はテストの前にバイナリを取得し、テストは `KUBEBUILDER_ASSETS` を設定しなくても setup-envtest の既定の保存先からバイナリを見つけます。`go test` を直接実行する場合は、先に `setup-envtest use 1.36.2` で一度バイナリを取得してください。バイナリが無いとテストは失敗します。

```bash
make test
```

### 結合テスト（runn）

`make runn` はゲートウェイをビルドし、OPA とスタブの Petstore API を起動して、[`tests/runn/`](tests/runn/) の [runn](https://github.com/k1LoW/runn) ランブックを実行します。ツールの絞り込み・ツール認可・プロトコルのエッジケース・監査ログをまとめて検証するもので、runn は `mise install` で入ります（[`mise.toml`](mise.toml) の `runn`）。CI では PR ごとに実行します。

### Lint

```bash
make lint
```

## インスピレーション

このプロジェクトは [LiteLLM](https://github.com/BerriAI/litellm) の **Agent / MCP Gateway** からインスピレーションを受けています。

LiteLLM の MCP Gateway が複数の MCP サーバーへの統一アクセスポイントを提供するように、Manifold も単一の MCP インターフェースから多数の MCP サーバー / REST API へ接続できるゲートウェイを目指しています。

## ライセンス

MIT License
