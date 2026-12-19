# HTTP エンドポイント

[← ドキュメント一覧](../README_ja.md#ドキュメント) · [English](http-endpoints.md)

Manifold が公開する HTTP エンドポイントの一覧です。

## MCP

| メソッド | パス                 | 説明                                     |
| -------- | -------------------- | ---------------------------------------- |
| `POST`   | `/mcp/{server_name}` | MCP リクエスト（Streamable HTTP）。`{server_name}` は `mcpServers` または `agents` のエントリ |
| `GET`    | `/mcp/list`          | 登録済みサーバーの一覧（名前・説明・サービス）取得。`?tools=true` でツール一覧も取得（[ポリシー作成用のツール一覧](authorization_ja.md#ポリシー作成用のツール一覧)参照）。呼び出し元の認証が要るサーバーは問い合わせず `authRequired: true`（と `error` / `errorDetails`）を返す。`&server=<name>` でそのサーバーの項目だけを返し、`tools=true` のときは、呼び出し元の `Authorization: Bearer` をそのサーバーのカタログ取得にだけ使い、上流への渡り方はサーバーの認証方式で決まる（`forwardCallerToken` / `oauth2` は転送、`tokenExchange` は交換の元、それ以外は送らない）。`tools=true` なしは検証せず、名前・説明・サービスだけを返す（存在しない名前は `404`、`tools=true` で `auth.jwt` があるサーバーのトークンが無い・不正なら `401`） |

## OAuth 2.1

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

## その他

| メソッド | パス                   | 説明                                                          |
| -------- | ---------------------- | ------------------------------------------------------------- |
| `GET`    | `/media/download/{id}` | ストレージ保存コンテンツのダウンロード（`storage.type: s3` のときのみ） |
| `GET`    | `/healthz`             | Liveness プローブ。常に `200` |
| `GET`    | `/readyz`              | Readiness プローブ。`200`、グレースフルシャットダウン開始後は `503` |
| `GET`    | `/metrics`             | Prometheus メトリクス（`telemetry.metrics.exporterType: pull` 時のみ） |
