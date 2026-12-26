# MCP バックエンド

[← ドキュメント一覧](../README_ja.md#ドキュメント) · [English](mcp-backends.md)

外部の MCP サーバーを Manifold 経由で公開します。バックエンドのツールと prompts をそのまま中継し、その手前で認証・ツール認可・ガードレール・監査ログを掛けられます。

## MCP バックエンドへの接続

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

バックエンドのツール（`tools/list` / `tools/call`）と prompts（`prompts/list` / `prompts/get`）をそのまま中継します。prompts capability を広告しないバックエンドでは、`prompts/list` は空の一覧を、`prompts/get` は unknown prompt エラーを返します。prompts にはツールの使い方の指示が含まれうるため、`authz` はツールと同じ判定で prompts にも掛かります（[input / data の契約](authorization_ja.md#input--data-の契約) 参照）。`tools.include` / `exclude` / `overrides` は適用されません。また、バックエンドからの `notifications/prompts/list_changed` は中継しません。

## トランスポート

| `transport` | 接続先 | 接続のしかた |
| ----------- | ------ | ------------ |
| `http` | `url` の MCP エンドポイント | リクエストごとに接続を確立し、呼び出し元をまたいでセッションを共有しません |
| `stdio` | `command` / `args` / `env` で起動するプロセス | 初回リクエスト時に接続を確立します（ゲートウェイの起動はバックエンドに依存しません）。全呼び出し元で 1 つのセッションを共有します |
| `reverse` | ブラウザのタブが公開する WebMCP ツール | [WebMCP reverse gateway の設計ドキュメント](design/webmcp-reverse-gateway_ja.md)と[ブラウザ拡張](../tools/extension/README_ja.md)を参照してください |

バックエンドへの 1 回のリクエスト（`tools/call` や `tools/list` など）には、`callTimeout`（既定 `60s`）の上限が掛かります。フィールドの一覧は [`mcpServers.<name>`](configuration_ja.md#mcpserversname) を参照してください。

## MCP Apps（`apps`）

MCP バックエンド（`http` / `stdio`）は [MCP Apps](https://modelcontextprotocol.io/docs/extensions/apps) を提供できます。ツールの `_meta.ui.resourceUri` に `ui://` リソース（`text/html;profile=mcp-app`）を指定し、ホストがそれを描画する仕組みです。Manifold は `resources/list`・`resources/templates/list`・`resources/read` をバックエンドへ転送し、これらのエンドポイントで `resources` capability を広告します。 [認可](authorization_ja.md)を有効にしている場合、リソースもポリシーで判定します。ホストが UI を描画できるよう、`<server>/resource:ui://**` を許可してください。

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

リソースは `tools.include` / `exclude` の対象外です。掛かるのはエンドポイントの認証と、有効にしている場合は[認可](authorization_ja.md)です。

## Skills over MCP（`skill://`）

上流の MCP サーバーのスキルをパススルーします（`skills/list`・`skills/get`、`skill://` の URI の `resources/list`・`resources/read`）。別のサーバーのスキルと衝突しないよう、URI にサーバー名を挟み（`skill://pdf/SKILL.md` は `skill://<サーバー名>/pdf/SKILL.md`）、上流へ渡すときは元に戻します。別のスキームの URI は書き換えません。上流が拡張を宣言していなければ、`skills/list` は空の一覧を返します。

[`authz`](authorization_ja.md) が有効なら、`skills/list`・`skills/get`・`resources/*` は、サーバー名を挟んだ URI を `resource:<uri>` の名前で判定します（`resource:skill://<サーバー名>/...`）。スキルを許可するには `<サーバー名>/resource:skill://**` のようなルールを書きます。

OpenAPI の spec に宣言したスキルの配信は [Skills over MCP](openapi_ja.md#skills-over-mcpx-mcpskills) を参照してください。

## カタログのツールの summary

[`/mcp/list?tools=true`](authorization_ja.md#ポリシー作成用のツール一覧) の各ツールには、`description` とは別に `summary` があります。長い説明を出さずにツールを UI に表示するためのものです。MCP バックエンドのツールの `summary` は、次のうち空白だけでない最初の値です。

1. ツールの `title`（MCP の仕様で定められた表示名）
2. `annotations.title`
3. `_meta["manifold.summary"]` の文字列（表示名は無いが、短い説明を UI に出したいバックエンド向け）

どれも無ければ `summary` は `""` です。`_meta["manifold.summary"]` が文字列でなければ無視します。`_meta` だけを設定するバックエンドは、次のようになります。

```json
{
  "name": "search_issues",
  "description": "キーワード・ラベル・状態で Issue を検索します。……",
  "_meta": {"manifold.summary": "Issue を検索する"}
}
```

`summary` が付くのは `/mcp/list` だけです。`tools/list` には `summary` を足さず、バックエンドの `title` や `_meta` も従来どおり中継します。

[A2A エージェント](a2a-agents_ja.md)のスキルも同じ考え方で、`summary` はスキルの `name` です。A2A の仕様で人が読むための名前とされているもので、`tools/list` ではツールの `title` にもなります。Agent Card のスキルには `_meta` のような拡張用のフィールドが無いため、代わりに読む値はありません。

変更できないバックエンドなどで、MCP バックエンドのツールの `summary` を自分で決めたい場合は、[`tools.overrides.<tool>.summary`](tool-selection_ja.md) を使います。ツールの `title`・`annotations.title`・`_meta` より優先されます。A2A エージェントのスキルの `summary` は上書きできません（トップレベルの `agents` でも、`mcpServers.<name>.agents` でぶら下げたものでも同じです）。

## 関連ドキュメント

- [認証](authentication_ja.md) — バックエンドへの認証。`oauth2` を書かない `http` バックエンドでは、OAuth 2.1 を自動検出します（[下流クライアントの登録](oauth-clients_ja.md#下流クライアントと上流クライアントのマッピング)と[上流向け CIMD](cimd/upstream-cimd_ja.md) を参照）
- [公開するツールの選択](tool-selection_ja.md)、[ツールの結果を絞り込む](result-filter_ja.md)
- [ツール認可](authorization_ja.md)、[ガードレール](guardrails_ja.md)、[監査ログ](audit-log_ja.md)
