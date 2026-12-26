# 下流クライアントの登録

[← ドキュメント一覧](../README_ja.md#ドキュメント) · [English](oauth-clients.md)

Manifold は、前段の MCP クライアントに対しては OAuth 2.1 認可サーバーとして、プロキシ先のバックエンドに対しては OAuth クライアントとして振る舞います。下流クライアントを Manifold に認識させる方法は 2 つあります。

- **動的クライアント登録（DCR、RFC 7591）**: クライアントが `/{server_name}/auth/clients` にメタデータを POST し、生成された `client_id` を受け取ります。常に利用できます。
- **Client ID Metadata Document（CIMD）**: クライアントが HTTPS の URL を `client_id` として提示し、Manifold がその URL からメタデータドキュメントを取得します。`oauth.cimd.enabled` で有効にします。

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

## 公開 URL（`gateway.publicURL`）

```yaml
gateway:
  publicURL: https://gateway.example.com
```

OAuth のメタデータと、上流の認可サーバーに渡すコールバック URL（`<publicURL>/{server_name}/auth/callback`）に使う URL です。未設定なら、要求の `Host` と `X-Forwarded-Proto` から組み立てます。ホスト名は ASCII で書いてください（日本語ドメインは Punycode）。

信頼できない相手がゲートウェイに届く環境で OAuth を使うなら、設定してください。`Host` は呼び出し側が自由に付けられます。上流の OAuth を自動検出するサーバーは、最初のログインで受け取った `Host` からコールバック URL を決めて上流にクライアントを登録し、プロセスが終わるまで全員のログインに使います。最初の要求が偽の `Host` を付けていると、他の利用者はログインできず、認可コードが偽のホストへ届くおそれもあります。未設定のままループバック以外の `Host` で登録するときは、警告ログを出します。

設定すると、メタデータの `resource` も常にこの URL になります。クライアントの多くは、`resource` が接続先と一致することを確かめます。内部 URL や別名で接続しているクライアントは、`<publicURL>/mcp/{server_name}` に接続先を変えてください。

## リダイレクト先（`redirect_uri`）

`redirect_uri` は、登録した値と完全に一致しなければなりません。例外は `http` の loopback（`localhost` / `127.0.0.1` / `[::1]`）で、ポートだけは違っても受け付けます（RFC 8252）。ログインのたびに空いているポートで待ち受けるネイティブアプリのためです。ホスト・パス・クエリは一致が必要です。

上流の認可サーバーがエラーを返したとき（利用者が同意を断ったときなど）は、`redirect_uri` に `error` と `state` を付けて返します。上流のエラーの説明文は渡しません。

## 動的クライアント登録（DCR）

`POST /{server_name}/auth/clients` と `POST /register` は、認証なしで登録を受け付け、最長 90 日保存します。インメモリのストア（既定）では、再起動すると登録も消えます。残すには SQLite か Redis を使ってください（[セッションとトークンのストア](configuration_ja.md#セッションとトークンのストア)参照）。本文の上限は 64 KiB です。回数は制限しないので、信頼できない相手が届く環境では、前段のプロキシでこの 2 つのパスの回数を制限してください。

## Client ID Metadata Document

```yaml
oauth:
  cimd:
    enabled: true
    allowedOrigins:
      - https://client-a.example.com
      - https://client-b.example.com
    cacheTTL: 1h
    maxDocumentSize: 65536
```

有効にすると `/.well-known/oauth-authorization-server/mcp/{server_name}` が `client_id_metadata_document_supported: true` を広告し、DCR 登録済みでない `client_id` はドキュメント URL として扱われます。受け入れるのは以下をすべて満たす場合だけです。

- `https` スキームで、ホストが IP リテラルでも `localhost` でもないホスト名、パスが `/` 以外、fragment と userinfo が無い
- `allowedOrigins` が指定されている場合、その origin に含まれる
- ドキュメントを取得するための接続が、アドレスフィルタ（下記）で拒否されない
- レスポンスが `200` かつ `Content-Type: application/json` で、`maxDocumentSize` 以下、リダイレクトを追従せずに取得できる
- ドキュメントの `client_id` が要求された `client_id` と文字列として完全一致する（正規化しない）
- `redirect_uris` が非空で、各要素が `https` を使うか、`http` の場合はホストが loopback（`localhost` / `127.0.0.1` / `[::1]`。ポートは任意）であること
- `token_endpoint_auth_method` が未指定または `none`（CIMD クライアントはパブリッククライアント）
- `grant_types` が指定されている場合、`authorization_code` を含む

アドレスフィルタが接続を拒否するのは、ループバック、リンクローカル（メタデータの `169.254.169.254` を含む）、未指定アドレス、`0.0.0.0/8`、マルチキャスト、限定ブロードキャスト（`255.255.255.255`）と、プライベートレンジ（RFC 1918、`100.64.0.0/10`、`fc00::/7`）です。`SKIP_SECURE_CLIENT` でも解除できません。このフィルタには次の限界があります。

- 拒否リストであり、接続先が公開アドレスであることまでは保証しません。`198.18.0.0/15` のような他の特殊用途レンジは拒否しません。ディレクテッドブロードキャストのアドレスも、それだけを理由には拒否しません（上記のレンジに含まれる場合だけ拒否します）。
- アドレスを検査するのは、ゲートウェイがそのアドレスへの接続を新しく開くときです。キャッシュ済みのクライアントは、その後ホストの DNS が変わっても、キャッシュが切れるまで再検査しません。以前の取得で開いたままの接続を再利用する取得は（アイドル状態の接続は最長 45 秒保持します）、DNS の再解決も再検査もせず、そのとき検査したアドレスへ送ります。
- ホストに `HTTPS_PROXY` が適用される場合、ゲートウェイはホストを検査してからプロキシへ渡します。ホスト名はゲートウェイの DNS で解決して検査し、解決できない名前（2 秒以内に応答が無い場合を含む）は通します。実際の接続先はプロキシが解決するので、内部のアドレスへの接続はプロキシ側でも拒否してください。プロキシ自体のアドレスは検査しません。

解決したクライアントは `cacheTTL` とレスポンスの `Cache-Control: max-age` の短い方の期間キャッシュされます。ヘッダーのどこかに `no-store` / `no-cache` があればキャッシュしません。それ以外はすべて `invalid_client` として拒否し、理由はログにのみ記録します。CIMD クライアントは特定の MCP サーバーに紐づかないため、`/authorize` エイリアスではなくサーバー名を含む認可エンドポイント（`/{server_name}/auth/login`）へアクセスする必要があります。

`private_key_jwt` と `jwks_uri` には対応していません。

### `oauth.cimd` のリファレンス

DCR で登録する代わりに、Client ID Metadata Document を指す HTTPS の `client_id` を提示した下流クライアントを受け入れます（[下流クライアントの登録](#下流クライアントの登録)を参照）。既定は無効です。

| フィールド        | 型       | 説明                                                                                     |
| ----------------- | -------- | ---------------------------------------------------------------------------------------- |
| `enabled`         | bool     | CIMD によるクライアント登録を有効にする（既定: `false`）                                 |
| `allowedOrigins`  | []string | 指定時は、この origin の `client_id` URL のみ受け入れる。ドキュメント取得前に適用される  |
| `cacheTTL`        | duration | 解決済みクライアントをキャッシュする上限（既定: `1h`）。より短い `Cache-Control: max-age` があればそちらを優先 |
| `maxDocumentSize` | int      | ドキュメントから読み取る最大バイト数（既定: `65536`）                                    |

## 下流クライアントと上流クライアントのマッピング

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

このマッピングは whitelist も兼ねます。`unknownClient: reject`（`clients` に 1 件以上あるときの既定値。`clients` が空のときの既定値は `default` なので、すべてのクライアントを拒否するには `unknownClient: reject` を明示します）では、マッピングの無い下流クライアントは `invalid_client` で拒否され、拒否した `client_id` ・クライアント名・サーバー名が監査用にログへ出力されます。Manifold が上流へのリダイレクトを省略する経路は無く、同意の判断は常に上流で行われます。

`clients` / `unknownClient` とは独立に、DCR で登録したクライアントは登録元の MCP サーバーでしか使えません（CIMD クライアントは横断して使えます）。詳細は[設計ドキュメント](design/dcr-client-server-binding_ja.md)を参照してください。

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
