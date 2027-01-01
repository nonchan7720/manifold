# 設定

[← ドキュメント一覧](../README_ja.md#ドキュメント) · [English](configuration.md)

設定ファイル（`config.yaml`）をカレントディレクトリまたは `config/` サブディレクトリに配置します。
設定値には `${VAR}` または `${VAR:-default}` 形式の環境変数展開が使えます。`$VAR` の形も展開するので、`$` そのものを書くときは `$$` と書いてください（`${VAR}` で取り込んだ値の中の `$` は展開しません）。

別のファイルを使うときは、`-c` / `--config` に拡張子なしの設定名を渡します（`manifold gateway -c config`）。

このページでは、設定ファイルの構成と、どのサーバーにも共通する設定を説明します。特定の機能に属する設定は、その機能のドキュメントにあります。

## トップレベルのキー

| キー | 設定する内容 | 説明のある場所 |
| ---- | ------------ | -------------- |
| `include` | 設定ファイルの分割 | [設定ファイルの分割](#設定ファイルの分割include) |
| `gateway` | ポート、TLS、暗号化キー、シャットダウン、タイムアウト | [`gateway`](#gateway) |
| `gateway.specRefresh` | OpenAPI の spec の定期的な再取得 | [OpenAPI / Swagger バックエンド](openapi_ja.md#spec-の定期的な再取得gatewayspecrefresh) |
| `gateway.edge` / `identities` | WebMCP reverse gateway | [設計ドキュメント](design/webmcp-reverse-gateway_ja.md) |
| `mcpServers.<name>` | MCP バックエンド、または OpenAPI / Swagger バックエンド | [`mcpServers.<name>`](#mcpserversname) |
| `agents.<name>` | A2A エージェント | [A2A エージェント](a2a-agents_ja.md#agentsname) |
| `oauth.cimd` | CIMD による下流クライアントの受け入れ | [下流クライアントの登録](oauth-clients_ja.md#oauthcimd-のリファレンス) |
| `redis` / `sqlite` / `memory` | セッションとトークンの保存先 | [セッションとトークンのストア](#セッションとトークンのストア) |
| `storage` | バイナリのレスポンスの保存 | [ファイル入力とバイナリレスポンス](files_ja.md#バイナリの保存とリソースリンクstorage) |
| `fileFetch` | URL からのファイルの取得 | [ファイル入力とバイナリレスポンス](files_ja.md#url-からのファイルの取得filefetch) |
| `authz` | ツール認可（OPA） | [ツール認可](authorization_ja.md) |
| `guardrail` | ガードレール | [ガードレール](guardrails_ja.md) |
| `audit` | 監査ログ | [監査ログ](audit-log_ja.md) |
| `toolMetrics` | ツール呼び出しメトリクスのキュー送信 | [ツール呼び出しメトリクス](tool-metrics_ja.md) |
| `telemetry` | OpenTelemetry | [オブザーバビリティ](observability_ja.md) |

## 設定ファイルの分割（`include`）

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

## サーバーをサービスでまとめる（`service`）

1 つのサービスが MCP サーバー・OpenAPI・A2A エージェントなど複数の API 群を提供することはよくあります。`service` を使うと、それらの `mcpServers` / `agents` のエントリを 1 つのサービスコードでまとめられます。[ツール認可](authorization_ja.md)ではトップキーを列挙する代わりに、サービス単位で許可できます。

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

ポリシーで `<server>/<tool>` の代わりに `<service>/<tool>` を照合すれば（[`examples/opa/policy.rego`](../examples/opa/policy.rego) と比較）、`billing/*` の 1 パターンで 3 つのエントリすべてを許可できます。

```rego
allow if {
	some group in input.groups
	some pattern in data.policies[group].tools
	glob.match(pattern, ["/"], sprintf("%s/%s", [input.service, input.tool]))
}
```

## `gateway`

| フィールド   | 型     | 説明                                                                              |
| ------------ | ------ | --------------------------------------------------------------------------------- |
| `port`       | int    | リスニングポート（デフォルト: 8081）                                              |
| `key`        | string | TLS 秘密鍵ファイルパス（オプション）                                              |
| `cert`       | string | TLS 証明書ファイルパス（オプション）                                              |
| `publicURL` | string | クライアントから見たゲートウェイの URL（スキームとホスト。例: `https://gateway.example.com`）。OAuth のメタデータと、上流に渡すコールバック URL に使う。未設定なら要求の `Host` と `X-Forwarded-Proto` から組み立てる。信頼できない相手が届くゲートウェイで OAuth を使うなら設定する（[公開 URL](oauth-clients_ja.md#公開-urlgatewaypublicurl)参照） |
| `encryptKey` | string | トークン暗号化キー。base64 エンコードした 32 バイトの AES-256 キー。`openssl rand -base64 32` で生成。**`redis` / `sqlite` を使う場合は必須**。インメモリストアで未設定なら起動時にランダムなキーを生成する |
| `specRefresh.interval` | duration | OpenAPI モードの spec を再取得する間隔（例: `5m`）。未設定または `0` でリフレッシュ無効 |
| `specRefresh.rejectOn` | string | 再取得した spec の変更がこのレベル（`ERR`・`WARN`・`INFO`）以上なら採用せず、現在のツールを提供し続ける。未設定・`""`・`NONE` では拒否しない（デフォルト）。[リフレッシュ時の破壊的変更の検出](openapi_ja.md#リフレッシュ時の破壊的変更の検出) 参照 |
| `shutdown.drainDelay` | duration | SIGTERM 受信後、`/readyz` が `503` を返し始めてから接続の受け付けを止めるまでの待機時間。この間に Kubernetes が Service のエンドポイントから Pod を外せる。`preStop` の sleep で待つ場合は `-1s`（無効）にする（デフォルト: `5s`。負の値で待機なし） |
| `shutdown.timeout` | duration | グレースフルシャットダウンで処理中のリクエストの完了を待つ上限（デフォルト: `30s`） |
| `timeouts.readHeader` | duration | リクエストヘッダーの読み取り上限（デフォルト: `10s`。負の値で無制限） |
| `timeouts.idle` | duration | keep-alive 接続のアイドル上限（デフォルト: `120s`。負の値で無制限） |
| `timeouts.read` | duration | 本文を含むリクエスト全体の読み取り上限（デフォルト: 無制限）。MCP の Streamable HTTP / SSE や edge の WebSocket は長時間接続なので、通常は未設定のままにする |
| `timeouts.write` | duration | レスポンス書き込みの上限（デフォルト: 無制限）。`timeouts.read` と同じ理由で通常は未設定 |
| `maxRequestBodySize` | int | `/mcp/{server_name}` のリクエスト本文の上限（バイト）。超えると `413`（デフォルト: `0` = 無制限）。base64 のファイル内容をツール引数で渡す場合はこの本文に含まれるため、利用するなら `fileFetch.maxSize` × 4/3（base64 のオーバーヘッド）に余裕を足した値以上にする
| `allowedOrigins` | []string | [呼び出し元を確かめないサーバー](authentication_ja.md#web-ページからの要求)の `/mcp/{server_name}` を呼んでよい Web ページの Origin（例: `https://chat.example.com`）。アプリの独自スキーム（`tauri://localhost` など）も指定できる。`"*"` ですべて許可する（デフォルト: 空 = Web ページからの要求を `403` で拒否） |

## `mcpServers.<name>`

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
| `env`           | map[string]string | stdio プロセスの環境変数。書いた名前のほかに、小文字にした名前でも渡す（`GITHUB_TOKEN` なら `github_token` も。小文字の名前を別に書けば、その値を使う。`env` 全体を `${VAR}` の JSON で渡したときは、書いた名前だけで渡す）。ゲートウェイ自身の環境変数も引き継ぐ。値が空のときは、大文字を含む名前では渡さず、引き継いだ値が残る。引用符なしの `true` / `false` は `1` / `0` として渡すので、そのまま渡したいときは `"true"` と引用符で囲む |
| `callTimeout`   | duration          | バックエンドへの 1 回のリクエストのタイムアウト。MCP バックエンド（`http` / `stdio` / `reverse`）では `tools/call` や `tools/list` など 1 回のリクエスト（既定 `60s`）、OpenAPI / Swagger サーバーでは `tools/call` が上流へ送る 1 回の HTTP リクエスト（既定 `10s`。spec の取得には効きません）。環境ごとに変えるには `${VAR:-default}` の展開を使います（例: `callTimeout: ${CRM_CALL_TIMEOUT:-10s}`）。前段の Ingress やロードバランサーのタイムアウトがこれより短いと、そちらで先に切れます。また、グレースフルシャットダウン時は `shutdown.timeout`（既定 `30s`）を超える呼び出しが打ち切られます。タイムアウトした呼び出しは呼び出し元にエラーを返します。`reverse` では、タイムアウトした `tools/call` はタブが応答しなかったことを伝えるツールエラーになり、タブ接続時の `tools/list` がタイムアウトするとその接続は失敗します。stdio のプロセスは止めません |
| `spec`          | string            | OpenAPI/Swagger 仕様ファイルのパス、URL、または `configmap://<namespace>/<name>/<key>` 形式の参照。`tools.file` を設定しない限り OpenAPI モードでは必須。`tools.file` があればゲートウェイは spec を一切読まないが、`manifold openapi generate`（および `--check`）と `openapi tools --from-spec` には必要 |
| `baseURL`       | string            | OpenAPI モードでの API ベース URL。`spec` があれば spec の最初の `servers`（相対 URL は spec の URL を基準に解決）がデフォルト。それでも絶対 http(s) URL にならない場合は、設定の検証（および起動）がエラーになる。ローカルの spec ファイルに `servers` が無い、または `/api/v1` のような相対 URL しか無い場合は `baseURL` を明示すること（1.19 での挙動変更）。`tools.file` だけの場合は必須。資格情報の送り先になるので、spec を API とは別のホストから取得する場合は設定を推奨（[詳細](openapi_ja.md#spec-の定期的な再取得gatewayspecrefresh)） |
| `headers`       | map[string]string | API リクエストに追加するヘッダー                           |
| `authValue`     | object            | 静的認証設定（`header`, `prefix`, `value`。[認証](authentication_ja.md#静的ヘッダーauthvalue)参照）                |
| `oauth2`        | object            | OAuth 2.0 設定（[認証](authentication_ja.md#oauth-20oauth2)参照）                                 |
| `tokenExchange` | object            | Token Exchange 設定（[認証](authentication_ja.md#api-キーの-token-exchangetokenexchange)参照）                            |
| `clientRegistration` | string | OAuth 自動検出時に、この上流 MCP サーバー（`http` トランスポート）へ Manifold が使うクライアント登録方式。`dcr` または `cimd`。未設定: `cimdClientID` があり上流が対応していれば CIMD、使えなければ DCR の順に試します。設定した場合はその方式のみを使いフォールバックしません。`cimd` は `cimdClientID` 必須で、CIMD 対応の認可サーバーが無ければ検出エラー。`dcr` は `cimdClientID` と併用不可で、`registration_endpoint` が必要。`oauth2` とは併用不可 |
| `cimdClientID`  | string            | この上流 MCP サーバー（`http` トランスポート）に対して Manifold が名乗る OAuth Client ID Metadata Document の URL（`https://`）。上流が CIMD 対応なら DCR の代わりに使います。`oauth2` とは併用不可。[docs/cimd/upstream-cimd_ja.md](cimd/upstream-cimd_ja.md) を参照 |
| `googleServiceAccount` | object     | Google サービスアカウント設定。OpenAPI モードと `http` トランスポートのみ（[認証](authentication_ja.md#google-サービスアカウントgoogleserviceaccount)参照） |
| `forwardCallerToken` | bool | 呼び出し元の `Authorization: Bearer` のトークンをバックエンドへ転送する（`http` トランスポートのみ。既定 `false`）。送り先は `url` のホストだけ。`authValue` / `oauth2` / `tokenExchange` / `googleServiceAccount` とは併用できず、このサーバーの上流 OAuth 自動検出も行わない（[認証](authentication_ja.md#呼び出し元のトークンの転送forwardcallertoken)参照） |
| `auth.jwt`      | object            | クライアントの Bearer JWT をゲートウェイで検証する（[認証](authentication_ja.md#クライアントの-jwt-をゲートウェイで検証するauthjwt)参照） |
| `specRefreshInterval` | duration    | `gateway.specRefresh.interval` のサーバー単位の上書き。`0` でこのサーバーのみリフレッシュ無効 |
| `specRefreshRejectOn` | string      | `gateway.specRefresh.rejectOn` のサーバー単位の上書き（`ERR`・`WARN`・`INFO`）。`NONE`（または `""`）でこのサーバーのみ拒否しない |
| `tools.file`    | string            | 生成物ファイルのパス（[`mcpServers.<name>.tools`](openapi-cli_ja.md#生成物ファイルtoolsfile) 参照）。設定すると、ゲートウェイは `spec` を取得せずこのファイルから起動する |
| `tools.include` / `tools.exclude` | []string | 公開するツールを選ぶ glob パターン。OpenAPI / Swagger のサーバーでは `exclude` は `operationId` にも照合され、一致した operation はカタログ自体から外れる（[公開するツールの選択](tool-selection_ja.md) 参照） |
| `tools.overrides` | map[string]object | ツールごと（元の名前）の `name`・`description`・`summary`（`/mcp/list?tools=true` にだけ出る）。`tool` で元のツール名を明示することもできる。キーは設定ファイルに書いた大文字小文字のまま扱うので、`getPetById:` はツール `getPetById` に一致する（大文字小文字だけが異なるキーはエラー） |
| `tools.operationOverrides` | []object | OpenAPI モードのみ。operation ごとの `operationId`（大文字小文字を区別して完全一致）と、spec の値を置き換える `summary` / `description`（`""` で消す）。カタログの構築時に当てるので、`tools.file` が無くても使える。`tools.operationOverridesFile` で別ファイルに分けることもできる（[operation の summary と description の上書き](openapi_ja.md#operation-の-summary-と-description-の上書きtoolsoperationoverrides) 参照） |
| `tools.operationOverridesFile` | string | OpenAPI モードのみ。同じ形の `operationOverrides` のリストを書いた YAML / JSON ファイルのパス。起動時に読み、直接書いたエントリの後ろに足す。上書きが多いときに専用の ConfigMap に分けるために使う（[上書きを別ファイルに分ける](openapi_ja.md#上書きを別ファイルに分けるtoolsoperationoverridesfile) 参照） |
| `agents`        | map[string]object | このサービスにぶら下げる A2A エージェント。スキルが `<agent>__<skill>` としてサービスのツールに加わる。`transport: reverse` では使えない（[`mcpServers.<name>.agents.<agent>`](a2a-agents_ja.md#mcpserversnameagentsagent) 参照） |
| `apps`          | bool              | リクエストごとに MCP Apps 対応を申告しないホストも対応とみなす。`http` / `stdio` のみ（[MCP Apps](mcp-backends_ja.md#mcp-appsapps) 参照） |
| `prompts.url` / `prompts.file` | string | OpenAPI モードのサーバーの prompts 定義ドキュメントの取得元。どちらか1つ（[OpenAPI バックエンドの prompts](openapi_ja.md#openapi-バックエンドの-promptsprompts) 参照） |
| `a2ui.forms`    | bool              | 書き込み系ツールに A2UI の入力フォームを付け、フォームの送信時に API を呼ぶ。OpenAPI モードのみ（[書き込み系ツールの A2UI フォーム](a2ui-forms_ja.md) 参照） |
| `a2ui.assumeSupport` | bool         | リクエストごとに A2UI 対応を申告しない（`_meta.a2ui`）呼び出し元も対応とみなす |
| `a2ui.inline`   | bool              | レイアウトをリソースで配信する代わりに、フォーム全体を A2UI Express の `<a2ui>` ブロックとしてツール結果で返し、エージェントにそのまま出力させる |
| `a2ui.catalog`  | string            | エージェントの A2UI カタログ（`catalog.json`）へのパス。フォームをその部品で書く。既定は v1.0 の basic カタログ |
| `a2ui.components` | map[string]object | 役割（`Text`・`Column`・`Card`・`Button`・`TextField`・`CheckBox`・`ChoicePicker`・`DateTimeInput`）ごとの指定。`component` はカタログの部品、`properties` は役割のプロパティ → 部品のプロパティ。`catalog` が必要 |

`authValue` / `oauth2` / `tokenExchange` / `googleServiceAccount` / `forwardCallerToken` は排他で、同時に設定できるのは 1 つだけです。`auth.jwt` はこれらとは独立していて、クライアントからゲートウェイまでの側を扱います（他はゲートウェイからバックエンドまでの側）。

## セッションとトークンのストア

セッションと OAuth トークンは、次の 3 つのストアのいずれかに保持します。どのストアが選ばれるかは [`memory`](#memory) の節を参照してください。

### `redis`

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

### `sqlite`

| フィールド | 型     | 説明                                                |
| ---------- | ------ | --------------------------------------------------- |
| `path`     | string | データベースファイルパス（`:memory:` でインメモリ） |

### `memory`

| フィールド | 型   | 説明 |
| ---------- | ---- | ---- |
| `enabled`  | bool | `redis` を設定していても、セッションとトークンをプロセスのメモリに保持する |

ストアは `sqlite.path` → `memory.enabled` → `redis` → インメモリ の順に選ばれます。インメモリのストアは再起動でセッションと OAuth トークンを失い、レプリカ間でも共有されません。本番では `redis` か `sqlite` を使ってください。
