# 認証

[← ドキュメント一覧](../README_ja.md#ドキュメント) · [English](authentication.md)

Manifold の認証は 2 つの区間に分かれ、それぞれ独立に設定します。

| 区間 | 既定の動作 | 設定 |
| ---- | ---------- | ---- |
| MCP クライアント → Manifold | `/mcp/<name>` へのリクエストに Bearer トークンがあることだけを確認します（無ければ `401` を返します）。値は検証しません。`transport: reverse` のサーバーはこの確認を通らず、ペアリングまたは `identity` プロファイルで呼び出し元を識別します。static ペアリングではトークンが要りません。`identity` プロファイルを使う場合は、そのプロファイルが読む資格情報（`source: jwt` なら Bearer の JWT）が必要で、無ければ `401` を返します（[設計文書](design/webmcp-reverse-gateway_ja.md)参照） | [`auth.jwt`](#クライアントの-jwt-をゲートウェイで検証するauthjwt) でトークンをゲートウェイで検証できます。内蔵の OAuth 2.1 サーバーは下流クライアントにトークンを発行します（[下流クライアントの登録](oauth-clients_ja.md)参照） |
| Manifold → バックエンド | バックエンドの種類によって異なります。[バックエンドが受け取るもの](#バックエンドが受け取るもの)を参照 | [`authValue`](#静的ヘッダーauthvalue)、[`oauth2`](#oauth-20oauth2)、[`tokenExchange`](#api-キーの-token-exchangetokenexchange)、[`googleServiceAccount`](#google-サービスアカウントgoogleserviceaccount) のいずれか 1 つ |

認証済みの呼び出し元がどのツールを使えるかを決めるには、[ツール認可](authorization_ja.md)を参照してください。

## バックエンドが受け取るもの

[バックエンドへの認証](#バックエンドへの認証)の設定がどれも無い場合は、次のとおりです。

| バックエンド | 送られる `Authorization` ヘッダー |
| ------------ | --------------------------------- |
| OpenAPI / Swagger | 呼び出し元のトークン（`Authorization: Bearer`） |
| MCP の `http` | 呼び出し元のトークン。ただし、バックエンドが OAuth 2.1 を広告していることを Manifold が検出した後（下記）か、[`forwardCallerToken`](#呼び出し元のトークンの転送forwardcallertoken) を設定した場合だけです。それ以外は送りません |
| A2A エージェント | 送りません |
| MCP の `stdio` | 送りません（HTTP リクエストがありません） |

検出は `tools/list` や `tools/call` では始まりません。クライアントがゲートウェイ経由でログインしたとき（`/{server_name}/auth/login`）に実行し、結果はそのログインを処理したゲートウェイのプロセスがメモリに保持します。それまでの間と、そのプロセスを再起動した後は、`/mcp/<name>` に送った Bearer トークンをバックエンドへ転送しません。

`forwardCallerToken: true` を設定した場合は、MCP の `http` バックエンドへ、検出なしで毎回呼び出し元のトークンを送ります。OAuth を広告しない、単純な Bearer 認証のバックエンド向けです。

`oauth2` を設定した場合は、MCP の `http` バックエンド（設定したエンドポイントを使い、自動検出はしません）と、トップレベルの `agents` のエージェント（`message/send` だけで、Agent Card の取得時には送りません）にも呼び出し元のトークンを渡します。

`headers` に書いたヘッダーは設定値であり、呼び出し元のトークンではありません。優先順位は最も低く、上記の転送や、バックエンドへの認証の設定がリクエストに `Authorization` ヘッダーを付けるときは、`headers` に書いた値はバックエンドに届きません。`headers` に書いた `Authorization` がそのまま届くのは、ほかに `Authorization` を付けるものが無い場合だけです。

- OAuth を使わない（検出もされず、`oauth2` も `forwardCallerToken` も設定していない）MCP の `http` バックエンド。`forwardCallerToken` を設定した場合も、呼び出し元のトークンが空のときは `headers` の値が届きます。`headers` に `Authorization` を書いた `http` バックエンドでは、OAuth 2.1 の自動検出を行いません（`authValue` と同じ扱いです）。値に資格情報が無い場合（空、または環境変数が未設定で `Bearer` だけ）は、これまでどおり検出の対象です。検出されると、呼び出し元のトークンが `headers` の `Authorization` を上書きしてしまうためです。自動検出の probe は `headers` を付けて送るので、`X-Api-Key` のようなヘッダーで認証できるバックエンドも、OAuth が必要だとは検出されません
- `oauth2` を設定していない A2A エージェント
- A2A エージェントの Agent Card の取得（`authValue` が `Authorization` を付ける場合を除く）。このリクエストに適用されるのは `authValue` と `headers` だけです。そのため `oauth2` を設定したエージェントには、Agent Card の取得時は `headers` の値が、`message/send` では呼び出し元のトークンが届きます

OpenAPI / Swagger バックエンドには届きません。呼び出し元のトークンで置き換わり、`Authorization` を付けるバックエンドへの認証の設定があればそれで置き換わります。固定の資格情報を送るには [`authValue`](#静的ヘッダーauthvalue) を使います。

## バックエンドへの認証

`authValue`・`oauth2`・`tokenExchange`・`googleServiceAccount`・`forwardCallerToken` は排他で、1 つのサーバーに設定できるのは 1 つだけです。

| 設定 | 使いどころ |
| ---- | ---------- |
| `authValue` | API キーなど、全呼び出し元で共通の固定の資格情報を使う |
| `oauth2` | ユーザーごとに、上流の OAuth 2.0 認可サーバーでログインさせる |
| `tokenExchange` | クライアントが送ってきた API キーを OAuth トークンに交換して使う |
| `googleServiceAccount` | サービスアカウント（または Application Default Credentials）で Google の API を呼ぶ |
| `forwardCallerToken` | MCP の `http` バックエンドが単純な Bearer 認証で OAuth を広告せず、呼び出し元自身のトークンを渡したい |

どの設定でも、資格情報は設定したバックエンドのホスト（とポート）にだけ送ります。対象は OpenAPI / Swagger の `baseURL`、MCP の `http` トランスポートの `url`、`prompts.url`、A2A エージェントの Agent Card の取得先（`url`）と、`message/send` の送信先（Agent Card が宣言したエンドポイント）です。バックエンドが別のホストへリダイレクトした場合、そのリクエストからは `Authorization`、`authValue` のヘッダー、`headers` のヘッダーを外します。設定が `https` のときは、同じホストへの平文の `http` にも送りません。A2A エージェントの `message/send` の送信先は Agent Card が決めます。Card を配信するホストを信頼できるエージェントだけを設定してください。

### 静的ヘッダー（`authValue`）

バックエンドへのすべてのリクエストに、固定のヘッダーを付けます。

```yaml
mcpServers:
  my-api:
    description: 固定のトークンで認証する API
    spec: https://example.com/api/openapi.json
    authValue:
      header: Authorization
      prefix: Bearer
      value: ${MY_API_TOKEN}
```

| フィールド | 型 | 説明 |
| ---------- | -- | ---- |
| `header` | string | 付けるヘッダーの名前 |
| `prefix` | string | 省略可。指定すると、ヘッダーの値は `<prefix> <value>` になります |
| `value` | string | ヘッダーの値 |

### OAuth 2.0（`oauth2`）

ユーザーを上流の OAuth 2.0 認可サーバーでログインさせ、取得したトークンでバックエンドを呼びます。MCP クライアントに対しては、Manifold 自身が OAuth 2.1 認可サーバーとして振る舞います（[下流クライアントの登録](oauth-clients_ja.md)参照）。トークンを再起動後も保持するには、`redis` か `sqlite` を設定してください。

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

| フィールド      | 型                | 説明                                                                                    |
| --------------- | ----------------- | --------------------------------------------------------------------------------------- |
| `clientID`      | string            | 共用の上流クライアント ID（実効的な `unknownClient` が `default` のとき**必須**。下記参照） |
| `clientSecret`  | string            | 共用の上流クライアントシークレット（必須条件は `clientID` と同じ。ただし `clientID` が CIMD の URL なら省略できます） |
| `authURL`       | string            | Authorization Endpoint（**必須**。絶対 URL）                                            |
| `tokenURL`      | string            | Token Endpoint（**必須**。絶対 URL）                                                    |
| `scopes`        | []string          | リクエストするスコープ                                                                  |
| `clients`       | []object          | 下流 `client_id` と、それに使う上流クライアントの対応（[下流クライアントの登録](oauth-clients_ja.md)を参照） |
| `unknownClient` | string            | `clients` に無い下流クライアントの扱い。`reject` または `default`                        |
| `authParams`    | map[string]string | 上流の認可リクエストに追加するクエリパラメータ                                          |

`clients` の各要素は `downstreamClientID` / `clientID` / `clientSecret` を取ります。`downstreamClientID` は下流 `client_id` と完全一致で照合し（正規化しません）、重複は指定できません。`authParams` には Manifold 自身が組み立てるパラメータ（`client_id` / `redirect_uri` / `response_type` / `scope` / `state` / `code_challenge` / `code_challenge_method`）を指定できません。

`unknownClient` を省略した場合、`clients` が非空なら `reject`、空なら `default` になります。つまり `clients` を書かない設定は従来どおり動作します。共用の `clientID` / `clientSecret` は、実効値が `default` のときにちょうど必須になります。`clients` で全ての下流クライアントを網羅していても `unknownClient: default` を明示していれば必須のままで、欠けていると起動時に落ちます。例外は、`clientID` が CIMD のクライアント ID の場合の `clientSecret` です。CIMD のクライアント ID とは、ホストと `/` 以外のパスを持ち、userinfo・フラグメント・`.` / `..` のパス要素を含まない `https` の URL です（`https://example.com/` は該当しません）。このクライアントはパブリッククライアントなので、必須なのは `clientID` だけです。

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

### API キーの Token Exchange（`tokenExchange`）

クライアントから受け取った API キーを、指定 URL のトークン交換エンドポイントで OAuth トークンに交換してバックエンドへのリクエストに使用します。交換結果はキャッシュされ、レートリミット（429）にも追従します。

| フィールド | 型     | 説明                                             |
| ---------- | ------ | ------------------------------------------------ |
| `url`      | string | トークン交換エンドポイントの絶対 URL（**必須**） |

### 呼び出し元のトークンの転送（`forwardCallerToken`）

`/mcp/<name>` の呼び出し元の `Authorization: Bearer` のトークンを、そのままバックエンドへ送ります。対象は MCP の `http` バックエンドだけです（`stdio`・`reverse`・OpenAPI のサーバーは読み込み時にエラーになります。OpenAPI バックエンドは元から呼び出し元のトークンを受け取ります）。既定は `false` で、既存のサーバーの挙動は変わりません。

```yaml
mcpServers:
  internal-tools:
    transport: http
    url: https://tools.example.com/mcp
    forwardCallerToken: true
```

- トークンは `url` と同じホスト（とポート）にだけ送ります。別ホストへのリダイレクトには付けず、そのリクエストの `Authorization` も外します。
- `url` が `https` のときは、同じホストとポートでも、平文の `http` には送りません（`https` から `http` へのリダイレクトなど）。そのリクエストの `Authorization` も外します。トークンを平文で送るのは、`url` 自体が `http://` の場合だけです。`http://` は信頼できるネットワーク内でだけ使ってください。
- `oauth2` と違い、トークンが空でもゲートウェイは `401` を返しません。`Authorization` を付けず（`headers` にあればその値で）送り、バックエンドに判断させます。
- `authValue`・`oauth2`・`tokenExchange`・`googleServiceAccount` とは併用できません。呼び出し元が自前のトークンを持ち込むため、このサーバーでは上流 OAuth の自動検出も行いません。
- Manifold はこのサーバーの認可サーバーになりません。`/.well-known/oauth-protected-resource/mcp/<name>` は `authorization_servers` を返さず（`auth.jwt` があればその `issuer` を載せます）、`/.well-known/oauth-authorization-server/mcp/<name>` と `/<name>/auth/login`・`/<name>/auth/token`・`/<name>/auth/clients`・`/<name>/auth/callback` は `404` を返します。クライアントはバックエンド自身の認可サーバーからトークンを取得してください。
- `GET /mcp/list?tools=true` はこのサーバーを問い合わせず、`authRequired: true` と、理由を示す `error` / `errorDetails` を返します。呼び出し元のトークンはこのサーバー向けで他のバックエンドへ送れないためです。ツールは、`GET /mcp/list?tools=true&server=<name>` に `Authorization: Bearer <このサーバー用のトークン>` を付けて取得できます。トークンはこのサーバーにだけ使い（`auth.jwt` があれば先に検証します）、`/mcp/<name>` の `tools/list` でも取得できます。
- 既存の OAuth サーバーを同じ名前のまま `forwardCallerToken` に切り替えると、切り替え前に始めたログインは完了できません。発行済みの認可コードとリフレッシュトークンも、`/token` で `invalid_grant`（`400`）として拒否されます。`/callback` も、上流とのやり取りをせずに拒否します。上流側の旧グラントの失効が必要なら、上流で行ってください。
- `/mcp/<name>` へのリクエストに返す `401` の `WWW-Authenticate` では、`resource_metadata` の URL がサーバー別（`/.well-known/oauth-protected-resource/mcp/<name>`）になります。
- `url` がループバック以外の `http://` のときは、呼び出し元のトークンが平文で流れるため、起動時に警告をログへ出します。起動は止めません。

### Google サービスアカウント（`googleServiceAccount`）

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

## 外向きの URL を固定する（`gateway.publicURL`）

Manifold は、OAuth のコールバック URI（`<base>/<name>/auth/callback`）、認可サーバーのメタデータ（`issuer` と各エンドポイント）、protected resource metadata、`401` の `resource_metadata` に使う自分の外向きの URL を作ります。`gateway.publicURL` が未設定だと、この URL はリクエストの `Host` と `X-Forwarded-Proto` から作ります。OAuth 2.1 の自動検出を最初に完了したログインが、そのコールバック URI を上流に登録し、結果はプロセスを再起動するまでキャッシュされます。そのため、別の `Host`（クライアントは任意の値を送れます）のリクエストでコールバック URI を別ホストのものに固定でき、その後は正規のホストからのログインが、上流で `redirect_uri` の不一致として拒否されます。

リバースプロキシやロードバランサーの裏など、外向きの URL が決まっている構成では、必ず `gateway.publicURL` を設定してください。

```yaml
gateway:
  publicURL: https://mcp.example.com
```

値は `http` か `https` のオリジンで、パス・クエリ・フラグメントは付けられません。詳細は[設定リファレンス](configuration_ja.md)を参照してください。

## Web ページからの要求

`/mcp/<name>` は、既定では Bearer トークンがあることしか確かめません。そのトークンを誰も検証しないサーバーでは、利用者のブラウザが開いた任意のサイトが、適当なトークンを付けるだけで、運用者の資格情報を使うツールを呼べてしまいます。そのため、次のサーバーでは、Web ページの `Origin`（`http` / `https`、`null` など）が付いた要求を `403 forbidden_origin` で拒否します。

- MCP の `stdio` バックエンド
- MCP の `http` バックエンドと A2A エージェントで、`oauth2`（MCP の自動検出を含む）・`tokenExchange`・`forwardCallerToken` のどれも無いもの
- OpenAPI / Swagger で、`authValue`・`googleServiceAccount`・`headers` のどれかがあるもの
- `oauth2` も `tokenExchange` も無い A2A エージェントを、`agents` でぶら下げたサーバー
- static ペアリングの `reverse` サーバーと、identity が `source: header` で `hash` を付けない `reverse` サーバー（ヘッダーの値をページが推測して付けられるため）

`GET /mcp/list?tools=true` も、運用者の資格情報でバックエンドへ問い合わせるので同じく拒否します（`server` で上記以外のサーバーを指定した場合を除く）。DNS rebinding を使うページの `GET` には `Origin` が付かないので、ループバックアドレスで受けた要求は、`Host` が `localhost` かループバックアドレスでなければ `403` にします。社内網のアドレスで待ち受けるゲートウェイでは、この方法で一覧（名前と説明）を読むページを防げません。前段のリバースプロキシで `Host` を制限するか、`authz` を有効にしてください。

`auth.jwt` でトークンを検証するサーバーは対象外です。`Origin` を送らないクライアント（Claude Code などの MCP クライアントや CLI）と、ブラウザ拡張の要求も拒否しません。

OAuth 2.1 を自動検出する MCP の `http` バックエンドは、検出が済むまで（ログインを処理していない Pod と、再起動の後を含む）対象になります。トークンの無い要求には従来どおり `401` を返すので、ブラウザのクライアントからログインを始められます。ログイン後に `403` を受けるのを避けるには、ページの Origin を許可してください。

`forwardCallerToken`・`oauth2`・`tokenExchange` と一緒に `headers` へ固定の API キーを書いたサーバーも、呼び出し元のトークンを上流が確かめる前提なので拒否しません。上流が API キーだけで要求を受け付けるなら、Web ページからもツールを呼べます。`auth.jwt` でトークンを検証してください。

認証の設定が無い OpenAPI / Swagger のサーバーは、呼び出し元のトークンを上流へ渡すので拒否しません。上流が認証を求めない API（社内網からだけ届く API など）の場合、Web ページからもツールを呼べます。`auth.jwt` でトークンを検証してください。

ブラウザで動く自前のクライアントから呼ぶ場合は、`auth.jwt` を設定するか、そのページの Origin を許可します。

```yaml
gateway:
  allowedOrigins:
    - https://chat.example.com
```

`"*"` を指定すると、すべての Origin を許可します。ゲートウェイへ届くブラウザで開いたどのサイトからもツールを呼べるようになるので、通常は使わないでください。

## クライアントの JWT をゲートウェイで検証する（`auth.jwt`）

既定では、ゲートウェイは `/mcp/<name>` のリクエストに Bearer トークンがあることだけを確認し、検証はしません。判断は、トークンを受け取るバックエンドに任せます（どのバックエンドが受け取るかは、[バックエンドが受け取るもの](#バックエンドが受け取るもの)を参照）。`auth.jwt` を設定すると、転送の前にゲートウェイがトークンを検証します。検証は `identities`（`source: jwt`）と同じ実装で、JWKS による署名、`iss`、`aud`、`exp` を確認します（`exp` の無いトークンは拒否）。検証に失敗したトークンには、従来と同じ `WWW-Authenticate: Bearer resource_metadata=...` を付けて `401` を返します。`auth.jwt` の無いサーバーは従来どおり素通しです。JWKS は起動時に取得し（`jwksURL` に到達できないと起動エラー）、以降は検証器がキャッシュ・更新します。`transport: reverse` のサーバーは `identity` で認証するため `auth` は指定できません。トップレベルの [`agents`](a2a-agents_ja.md) のエージェントには `auth` フィールドが無く、そこへ送られるトークンをゲートウェイが検証することはありません。エージェントを `mcpServers.<name>.agents` にぶら下げれば、そのサーバーの `auth.jwt` で検証できます。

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
