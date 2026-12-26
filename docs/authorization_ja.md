# ツール認可（OPA サイドカー）

[← ドキュメント一覧](../README_ja.md#ドキュメント) · [English](authorization.md)

Manifold は `tools/call` / `tools/list` に対して、呼び出し元がどの `server/tool` を使えるかを外部の [OPA](https://www.openpolicyagent.org/) サイドカーへの問い合わせで判定・強制できます。既定は無効（`authz.enabled: false`、既存動作を維持）です。認証・グループ解決・ポリシー保存は Manifold の責務外で、前段が注入するアイデンティティヘッダーをそのまま信頼し、判定だけを OPA に問い合わせます。

## 設定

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
| `decisionPath.catalog` | string | `/v1/data/mcp/authz/allow_catalog` | `GET /mcp/list?tools=true` ごとに問い合わせる OPA のデータパス（[ポリシー作成用のツール一覧](#ポリシー作成用のツール一覧)参照） |
| `headers.userID` | string | `x-user-id` | 呼び出し元のユーザー ID を運ぶ受信ヘッダー名 |
| `headers.userGroups` | string | `x-user-groups` | 呼び出し元のグループをカンマ区切りで運ぶ受信ヘッダー名 |
| `headers.bypass` | string | `x-authz-bypass` | 完全一致で文字列 `true` を設定すると、そのリクエスト 1 件の authz 強制を無効化する受信ヘッダー名（[テナントごとに認可を無効化する](#テナントごとに認可を無効化する)参照） |
| `input.user` | string | `user` | 全ての判定 input で呼び出し元のユーザー ID に使う JSON キー |
| `input.groups` | string | `groups` | 全ての判定 input で呼び出し元のグループに使う JSON キー |
| `input.server` | string | `server` | `tools/call` の input、および `tools/list` の各配列要素でサーバー名に使う JSON キー |
| `input.service` | string | `service` | `tools/call` の input、および `tools/list` の各配列要素でサービスコード（`service.code`、未設定ならサーバー名）に使う JSON キー |
| `input.tool` | string | `tool` | `tools/call` の input でツール名に使う JSON キー |
| `input.tools` | string | `tools` | `tools/list` の input でツール配列に使う JSON キー |
| `input.toolName` | string | `name` | `tools/list` の各配列要素でツール名に使う JSON キー |
| `input.fromHeaders` | map[string]object | `{}` | 判定 input のフィールド名 → その値を読み取る受信ヘッダーの定義のマップ。既定は空で、何も追加しません。[マルチテナントのポリシーデータ](#マルチテナントのポリシーデータ)参照 |
| `input.fromHeaders.<field>.header` | string | — | そのフィールドの値を運ぶ受信ヘッダー名。必須で、有効な HTTP ヘッダー名であること |
| `input.fromHeaders.<field>.required` | bool | `true` | `true`（既定。キーを省略した場合も同じ）なら、ヘッダーの欠落・空で拒否します。`false` なら拒否せず、そのフィールドを判定 input に入れません |
| `input.fromHeaders.<field>.type` | string | `string` | ヘッダーの生値を JSON のどの型にするか: `string` / `list` / `number`。空文字は `string` と同義で、それ以外の値は起動時に拒否されます |

Manifold は `headers.userID` の値を不透明な文字列として扱います。中身を解釈せず、そのまま判定 input のうち `authz.input.user` が指すキー（既定 `user`）に渡すだけです。マルチテナント環境ではテナントを含む形式（例: `{tenant}:{user}`）にして、ポリシー側がテナントを区別できるようにすることを推奨します。または、`input.fromHeaders` を使う方法もあります（[マルチテナントのポリシーデータ](#マルチテナントのポリシーデータ)参照）。この場合 `headers.userID` にテナントを埋め込む必要はありません。`headers.userGroups` の値も同様に、表示名ではなく不変の不透明 ID（[ULID](https://github.com/ulid/spec) など）を推奨します。表示名は変わりうるためです。

`input` を使うと、ポリシー側の既存の input 契約に Manifold を合わせられます（ポリシー側を Manifold の既定名に書き換える必要がありません）。キー名には次の制約があり、違反すると起動時のバリデーションで拒否されます。

- 同じ input オブジェクトに同居するキーは、互いに異なる名前でなければなりません。対象は次の 3 組です。
  - `user` / `groups` / `server` / `service` / `tool`（`tools/call` の input）
  - `user` / `groups` / `tools`（`tools/list` の input）
  - `server` / `service` / `toolName`（`tools/list` の各配列要素）
- 各キーに空文字は指定できません。
- `input.fromHeaders` のフィールド名も空文字にはできず、上記のトップレベルのキー（改名していれば改名後の `user` / `groups` / `server` / `service` / `tool` / `tools`）と衝突してはなりません。
- OPA に渡る JSON のキーは大文字小文字を区別するので、比較も大文字小文字を区別します。既定のままなら、`User` という名前のフィールドは `input.user` とは別のキーなので通ります。
- `toolName` は予約されません。`tools` 配列の要素の中のキーで、トップレベルには出ないためです。
- 同じヘッダーを複数のフィールドに割り当てることはできます。

## 前提条件

Manifold は `headers.userID` / `headers.userGroups`（設定していれば `headers.bypass` および `input.fromHeaders` に列挙した全ヘッダーも含む）を検証せずそのまま信頼します — WebMCP reverse gateway の `forwardAuth` モードと同じ注意点です（[設計ドキュメントの「信頼境界」](design/webmcp-reverse-gateway_ja.md#信頼境界)を参照）。`authz.enabled` を有効にする前に以下を満たしてください。

- 前段のプロキシが、クライアント由来の同名ヘッダーを必ず strip または上書きし、呼び出し元が自分のアイデンティティを偽装できないようにする
- そのプロキシを経由しない Manifold への直接アクセスを、ネットワーク層（Kubernetes の `NetworkPolicy` 等）で遮断する
- **`headers.bypass` は識別用ヘッダーよりもさらに機微です**: 呼び出し元がこれを `true` に設定できると、アイデンティティやグループ所属に関係なく自分のリクエストの認可を完全に無効化できます。前段のプロキシは同じ厳格さで strip または上書きし、そのプロキシを経由せず Manifold に到達しうるネットワーク経路はすべて（別レイヤーでの認証で済ませるのではなく）ネットワーク層で完全に遮断してください

## input / data の契約

Manifold は、次のリクエストのたびに OPA へ `{"input": ...}` を POST します。

| リクエスト | 問い合わせ先 | 頻度 |
| ---------- | ------------ | ---- |
| `tools/call` | `opaURL + decisionPath.call` | 呼び出しごと |
| `tools/list` | `opaURL + decisionPath.list` | 一覧ごとに 1 回（ツールごとではなく一括） |
| `GET /mcp/list?tools=true` | `opaURL + decisionPath.catalog` | リクエストごと |

prompts にはツールの使い方の指示が含まれうるため、ツールと同じ 2 つの判定に、同じ形の入力で掛けます。

- `prompts/get` は、prompt 名を `tool` として `decisionPath.call` へ問い合わせます。
- `prompts/list` は、各 prompt を `tools` の要素として `decisionPath.list` へ問い合わせます。
- 同じ名前のツールと区別できるよう、prompt 名には `prompt:` を付けて渡します（prompt `summarize_pet` は `prompt:summarize_pet` として判定されます）。`:` は MCP がツール名に推奨する文字に含まれないため、ツール名と衝突しにくくなっています。
- ポリシーでは、`<server>/prompt:<name>` のルールで prompt を許可します（例: `petstore` の全 prompt なら `petstore/prompt:*`）。

MCP バックエンドのリソースも、同じ 2 つの判定に掛けます。Manifold は `resources/*` を URI を問わずバックエンドへ転送するため、判定しないと、ツールを 1 つも許可されていない利用者がバックエンドのリソース（ファイルやデータベースの行など）を読めてしまいます。

- `resources/read` は、URI を `tool` として `decisionPath.call` へ問い合わせます。
- `resources/list` は各リソースの URI を、`resources/templates/list` は各テンプレートの URI テンプレートを、`tools` の要素として `decisionPath.list` へ問い合わせます。
- 名前には `resource:` を付けて渡します（`file:///reports/q1.csv` は `resource:file:///reports/q1.csv` として判定されます）。
- ポリシーでは、`<server>/resource:<uri>` のルールで許可します。URI は `/` を含むので、[`examples/opa/`](../examples/opa/) のように `/` を区切りにした glob では、`*` ではなく `**` を使います（例: `petstore` の [MCP Apps](mcp-backends_ja.md#mcp-appsapps) の UI だけなら `petstore/resource:ui://**`、全リソースなら `petstore/resource:**`）。
- `.` か `..` だけのセグメントを含む URI（`file:///public/../secrets/x` など。パーセントエンコードを含む）の `resources/read` は、ポリシーに問い合わせずに拒否します。`file:///public/**` のようなルールに一致したまま、許可の外を指せるためです。制御文字（パーセントエンコードを含む）や前後の空白を含む URI と、エンコードを重ねすぎて戻し切れない URI も同じです。
- `/`・`\`・`;` か、エンコードの要らない文字（英数字と `-._~`）をパーセントエンコードした URI の `resources/read` は、それらを戻した URI でも問い合わせ、両方が許可された場合だけ通します。`file:///reports/private%2Fq1.csv` は、`resource:file:///reports/private/q1.csv` としても判定されます。`*` が `%2F` に一致したまま、許可していない階層のファイルを読めるためです。`\` はエンコードの有無によらず `/` に直すので、Windows のパスを含む URI（`file:///C:\reports\q1.csv`）を許可するルールは、`/` で書いた形（`file:///C:/reports/q1.csv`）にも一致させてください。`%20` など、ほかの文字のエンコードは戻さないので、拒否のルールを書くときは両方の表記を考慮してください。
- `file:` の URI は、クエリとフラグメントを除いた形でも判定します。`file:///reports/*.csv` の許可で `file:///reports/salary.xlsx?.csv` を読めないようにするためです。`https:` など、ほかのスキームではクエリも含めて判定するので、**`*.csv` のような末尾のパターンでは絞り込めません**（`?.csv` を付ければ一致します）。`file:` でも、`%3F` と `%23` はファイル名の文字として扱うので、エンコードを戻してから URL を解析するバックエンドには同じ注意が要ります。階層で許可するか、URI をそのまま書いてください。
- URI は、クエリも含めてそのままポリシーに渡します。署名付き URL など、秘匿値を含む URI を公開するバックエンドでは、OPA の decision log に残らないよう、`input` の名前を [decision log のマスク](https://www.openpolicyagent.org/docs/management-decision-logs#masking-sensitive-data)で伏せてください。Manifold のログでは、クエリとフラグメントを伏せます。
- `resources/list` と `resources/templates/list` も同じ基準で絞ります。`resources/read` が拒否する URI は一覧に載せません。
- [Skills over MCP](openapi_ja.md#skills-over-mcpx-mcpskills)（OpenAPI のサーバーと MCP バックエンド）も、同じ `resource:<uri>` の名前で判定します。URI はクライアントから見えるもの（`resource:skill://<サーバー名>/...`）です。`skills/list` は `decisionPath.list` へ問い合わせ、`SKILL.md` の URI が拒否されたスキルは一覧に載せず、載せたスキルの `resources` からも拒否された URI を除きます。`skills/get` は、要求された `SKILL.md` の URI を `decisionPath.call` へ問い合わせ、`resources` は `skills/list` と同じ基準で絞ります。`<サーバー名>/resource:skill://**` のようなルールで許可します。

以下の例は、既定の `authz.input` のキー名を使っています。各キーは変更できます（[設定](#設定)の表を参照）。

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

`service` はサーバーの `service.code` です（未設定ならサーバー名なので、`service` を書かない設定では `server` と同じ値になります）。`server` の代わりに `service` で照合するポリシーは、サービスに属するサーバーとエージェントをまとめて許可できます（[サーバーをサービスでまとめる](configuration_ja.md#サーバーをサービスでまとめるservice) 参照）。`tools/list` の結果は `server` と `name` だけでリクエストと照合するため、ポリシーは input の要素をそのまま返しても、`{server, name}` だけを返しても構いません。

> **注意: 既存のポリシーと prompts**
> ツールの判定は変わりませんが、prompts も同じ2つの判定に掛かるため、既存のポリシーが prompts も判定します。
>
> - サーバー全体を許可するルール（`*` は `prompt:summarize_pet` にも一致するので、例えば `petstore/*`）や名前を見ないルール（「このグループは全部許可」など）は、そのサーバーの prompts も許可します。ツール名を列挙したルール（`petstore/getpetbyid`、`*/getpetbyid` など）はどの prompt も許可しないため、`<server>/prompt:<name>` のルールで許可するまで prompts は見えません。
> - MCP バックエンドが prompts を広告するようになり、クライアントが `prompts/list` / `prompts/get` を呼ぶため、OPA への問い合わせが増えます（prompt を持たないバックエンドでは増えません）。
> - prompt 名は `prompt:<name>` として `tool` / `tools[].name` に現れます。OPA の decision log にも同じ名前で記録されます。

> **注意: 既存のポリシーとリソース**
> 1.32.x 以前は、`resources/*` を判定せずに転送していました。今後は既存のポリシーがリソースも判定します。
>
> - 名前を見ないルール（「このグループは全部許可」など）は、リソースも許可します。`/` を区切りにした glob の `petstore/*` は、URI の `/` をまたげないので `file:///...` や `ui://...` を許可しませんが、**`/` を含まない URI（`memo:today`、`urn:isbn:...` など）は許可します**。リソースを見せたくない場合は、`resource:` で始まる名前を除くルールにしてください。ツール名を列挙したルールは、どのリソースも許可しません。許可されていないリソースは一覧に出ず、読めません。`<server>/resource:<uri>` のルールで許可します。
> - [MCP Apps](mcp-backends_ja.md#mcp-appsapps) を使うバックエンドでは、ホストが `ui://` リソースを読めないと UI を描画できません。`<server>/resource:ui://**` を許可してください。
> - 識別ヘッダーの無いリクエストは、ツールと同じく拒否します。

OPA 側の `data` の形は Manifold が規定しません。ポリシー側で自由に構成できます。[`examples/opa/`](../examples/opa/) に動作する `policy.rego` と `data.json`（`data.policies[<group id>].tools` を `<server>/<tool>` の glob パターン一覧、`data.policies[<group id>].catalog` を真偽値とする例）があります。

## マルチテナントのポリシーデータ

`input.fromHeaders` は、判定 input のフィールド名を受信ヘッダーにマッピングします。前段のアイデンティティ層がすでに知っている値（テナント ID・リージョンなど）を、`headers.userID` にエンコードすることなくポリシーへ渡せます。設定した各フィールドは、すべての判定種別（`tools/call`、`tools/list`、`GET /mcp/list?tools=true`）で解決され、`user` / `groups` などと並ぶトップレベルのフィールドとして追加されます。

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

`type` は、ヘッダーの生値を JSON のどの型にするかを決めます。

| `type` | 判定 input の値 | 備考 |
| ------ | --------------- | ---- |
| `string`（既定） | ヘッダーの生値そのまま | |
| `list` | 文字列の配列 | `,` で分割して各要素を trim し、空要素は除去します（`headers.userGroups` と同じ規則） |
| `number` | JSON の数値 | 生値の桁をそのまま送り、丸めません。数値として解釈できない値は、`required` の真偽にかかわらず拒否します |

`required` の既定は `true` です。キーを省略すれば、アイデンティティヘッダーと同じ fail-closed のままになります。`required: false` を指定した場合、ヘッダーの欠落・空（`list` で非空要素が 1 つも無い場合を含む）では、空の値を送るのではなく、そのフィールドを**判定 input から丸ごと省きます**。ポリシー側では存在チェックを入れてください。

```rego
# x-roles ヘッダーが無かったリクエストでは input.roles 自体が存在しないため、
# 直接参照せず既定値付きで読む。
roles := object.get(input, "roles", [])
```

この `tenant` フィールドがあれば、`data` をフラットではなくテナント単位で構成できます。`user` に規約を埋め込まなくても、1 つの bundle で全テナントに対応できます。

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

これは、[設定](#設定)で述べた `headers.userID` の `{tenant}:{user}` 形式の規約の代替になります。`input.fromHeaders` がテナントを明示的に解決するため、`headers.userID` は、そのテナント内でユーザーを識別できれば十分です。

### テナントごとのデータ配布

Manifold が知っているのは `opaURL` と `decisionPath.*` だけで、policy と `data` をサイドカーへ届ける経路は OPA 側の責務です（bundle を HTTP で配る方法は[運用上の推奨事項](#運用上の推奨事項)を参照）。`data` をテナントで引く構成にしたら、どこまで細かく分割するかを選べます。

```mermaid
flowchart LR
    M[Manifold] -->|"POST /v1/data/mcp/authz/allow<br/>input.tenant = acme"| O[OPA sidecar]
    O -.->|poll| B[(bundle サービス)]
    B -.->|"mcp-authz/policy.tar.gz<br/>roots: mcp/authz"| O
    B -.->|"tenants/acme/bundle.tar.gz<br/>roots: tenants/acme"| O
    B -.->|"tenants/globex/bundle.tar.gz<br/>roots: tenants/globex"| O
```

1 つの OPA に複数の bundle を読み込ませ、それぞれが `data` の重ならない部分木を所有する形にできます。こうすると、あるテナントのポリシーデータを、他のテナントと独立に配布・ロールバックできます。OPA 側の設定は次のようになります。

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

各 bundle の `.manifest` で、所有する部分木を宣言します。前述の Rego は `data.tenants[input.tenant]` のままで、変更は不要です。

```jsonc
// mcp-authz/policy.tar.gz
{"revision": "2026-08-29-01", "roots": ["mcp/authz"]}
// tenants/acme/bundle.tar.gz
{"revision": "2026-08-29-01", "roots": ["tenants/acme"]}
```

OPA が bundle をマージする仕組み上、制約が 3 つあります。

- **roots は重複できません。** 別の bundle の root と衝突する bundle（`["tenants"]` と `["tenants/acme"]` の同居など）は、OPA が activate を拒否します。分割するなら全テナントを分割する必要があり、共通のデータをテナント固有のデータと同じ部分木に置くこともできません。
- **分割は分離ではありません。** どの bundle も、最終的には 1 つの OPA プロセスの 1 つの `data` ツリーに載ります。そのため、`data.tenants.globex` を読むポリシーを書けば、読めてしまいます。テナント境界を担保するのは `input.tenant` で引くポリシーの書き方であり、bundle の境界は、更新の粒度と障害の影響範囲を区切るだけです。
- **テナントの追加は OPA の設定変更になります。** `bundles:` は静的な設定なので、テナントが増えるたびにサイドカーの再設定が必要です。OPA の [discovery](https://www.openpolicyagent.org/docs/management-discovery) で bundle の一覧そのものを配ることもできますが、可動部品が 1 つ増えます。また、bundle ごとに独立して poll するため、テナント数が非常に多い場合、この方法は素直にはスケールしません。

もう 1 つの選択肢は、サイドカーを共有しないことです。テナントごとに Manifold + OPA のペアを立てれば、サイドカー自体がテナントを表すので、`data` にテナント階層は不要になり、`input.fromHeaders` で解決すべきものも無くなります。

| 構成 | `input.fromHeaders` での `tenant` |
| ---- | --------------------------------- |
| 1 つの Manifold + OPA が複数テナントを捌く | 必要 — テナントを区別できるのは判定 input だけ |
| テナントごとに Manifold + OPA のペアを立てる | 不要 — サイドカーが暗黙にテナントを識別する |

## ポリシー作成用のツール一覧

ポリシーを書くには、存在するすべての `<server>/<tool>` の組を把握する必要がありますが、`tools/list` は呼び出し元がすでに使える範囲しか返しません。`GET /mcp/list?tools=true` は、絞り込みのない一覧を返します。

- `authz.enabled` が `false` なら、誰でも取得できます。
- `true` なら、`tools/call` が `decisionPath.call` に問い合わせるのと同様に、`decisionPath.catalog` に問い合わせます。呼び出し元は `headers.userID` / `headers.userGroups` で識別します。アイデンティティの欠落・ポリシーでの拒否・Decider のエラーのいずれでも、（静的な許可リストにフォールバックすることなく）`403 {"error": "forbidden"}` を返します。

呼び出し元の認証が要るサーバー（`forwardCallerToken: true`、`tokenExchange`、または設定済み・自動検出された `oauth2`）は問い合わせません。エントリは `"authRequired": true` になり、`tools` は付きません。`error` を取得失敗として扱う既存のクライアントが動き続けるよう `"error": "authentication required"` は付けたままにし、問い合わせなかった理由とツールの取得方法を `errorDetails` で返します。呼び出し元のトークンは 1 つのサーバー向けで、`/mcp/list` は複数サーバーを横断するため、バックエンドへは転送しません。これらのツールは、そのサーバー用のトークンを付けた `GET /mcp/list?tools=true&server=<name>`（下記）か、`/mcp/<name>` の `tools/list` から取得してください。

各ツールには `name`・`summary`・`description` があります。`summary` は UI に出すための短い説明で、OpenAPI では operation の `summary`、MCP バックエンドではツールの `title`・`annotations.title`・`_meta["manifold.summary"]` のいずれか、A2A エージェントではスキルの `name` です（[カタログのツールの summary](mcp-backends_ja.md#カタログのツールの-summary) 参照）。無ければ `""` です。

1 つのサーバーに絞るには `server=<name>` を付けます。レスポンスの形は同じ `{"mcp": [entry]}` で、そのサーバーの項目だけを返します。存在しない名前は `404 {"error": "not found"}` です。前述の `authz` の判定は、全件一覧と同じく先に効きます。`tools=true` なしでも `server` は効き、`tools` の無い 1 件を返します。

`server=<name>` のときは、`decisionPath.catalog` の input に `server`（要求された名前）と `service`（そのサーバーのサービスコード。未設定ならサーバー名）も入ります。キーと値は `tools/call` の判定と同じです。これにより、サーバーごとにカタログの閲覧を許可するポリシーが書けます。`server` の無い全件一覧は、従来どおり `user` と `groups` だけを送るので、既存のポリシーの判定は変わりません。判定はサーバーの存在を調べる前に行うため、存在しない名前も OPA に問い合わせます（要求された名前を `server` と `service` の両方に入れます）。拒否された利用者は `403` になり、サーバーが存在するかどうかを知ることはできません。許可された利用者には `404` を返します。

```rego
package mcp.authz

# petstore のカタログは ops チームだけが読める。
allow_catalog if {
    input.server == "petstore"
    "team-ops" in input.groups
}
```

`fromHeaders` のフィールド名が、`server` / `service` の input キー（`authz.input.server` / `authz.input.service`）と同じだと衝突します。`server=<name>` を付けたリクエストでは、`tools/call` と同じくエラーになり、拒否されます。全件一覧にはこれらのキーが無いので影響しません。

`server=<name>&tools=true` のときに限り、呼び出し元の `Authorization: Bearer` のトークンを、そのサーバーのカタログ取得にだけ使います。そのため、呼び出し元の認証が要るサーバーも `authRequired` にせず、実際に問い合わせます。`server` の無い全件一覧は、トークンを転送しません。

以下の `auth.jwt` の検証と呼び出し元トークンの使用が行われるのは、`tools=true` のときだけです。`tools=true` なしの `server=<name>` は検証をせず、サーバーの名前・説明・サービスだけを返します（全件一覧と同じ公開情報です）。

- サーバーに `auth.jwt` がある場合、トークンは `/mcp/<name>` と同じ方法で検証します。トークンが無い・不正なときは `401 {"error": "unauthorized"}` を返し、そのサーバーのプロテクテッドリソースメタデータを指す `WWW-Authenticate` を付けます。バックエンドは問い合わせません。理由はログにだけ出します。
- 呼び出し元のトークンは、そのサーバーのカタログ取得の ctx に入れるだけです。上流にどう使われるかは、`/mcp/<name>` と同じくサーバーの認証方式で決まります（[バックエンドが受け取るもの](authentication_ja.md#バックエンドが受け取るもの)参照）。
  - `forwardCallerToken` / `oauth2`: そのまま転送します。
  - `tokenExchange`: 交換の元にします。
  - `authValue` / `googleServiceAccount` / 認証無し: 呼び出し元のトークンは送りません。

  トークンが無ければ何も送らず、上流が `401` を返せば項目の `error` に入ります。

```sh
curl -H "Authorization: Bearer $TOKEN_FOR_INTERNAL_TOOLS" \
  "http://localhost:8080/mcp/list?tools=true&server=internal-tools"
```

### 呼び出し元の認証が要るサーバーと要らないサーバーの混在

全件一覧では、項目ごとに独立して解決します。呼び出し元のトークンが要るサーバーや、失敗したバックエンドがあっても、一覧全体は失敗しません。レスポンスは `200` で、全サーバーの項目を返します。

- 呼び出し元のトークンが要らないサーバーは、従来どおり `tools` を返します。
- 呼び出し元のトークンが要るサーバーは、`tools` を付けず、`authRequired: true` と `error`・`errorDetails` を返します。
- WebMCP reverse のサーバーは `dynamic: true` です。
- それ以外の理由で失敗したバックエンドは、`error` だけを返します（`authRequired` は付きません）。

全件一覧はバックエンドへ `Authorization` を転送しません。ただし `authz.enabled` で `authz.input.fromHeaders` などに `Authorization` を使っている場合は、前述の authz の判定で、ヘッダーの有無により `403` になり得ます。UI にツール一覧を出すサーバーなどのクライアントは、次の手順で全サーバーを埋められます。

1. `GET /mcp/list?tools=true` を呼び、項目を表示する。
2. `authRequired: true` の項目ごとに、そのサーバー用のトークンを付けて `GET /mcp/list?tools=true&server=<name>` を呼び、返った項目で置き換える。そのサーバーの有効なトークンを持っていなければ、その項目は要ログインとして表示する。ほかの項目には影響しない。

混在したサーバーでの全件一覧（`GET /mcp/list?tools=true`）の例:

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
    // 呼び出し元の認証が要るサーバー（forwardCallerToken / oauth2 / tokenExchange）は問い合わせず、
    // ツール一覧の代わりに "authRequired" を返す
    {"name": "internal-tools", "description": "Bearer backend", "service": {"code": "internal-tools", "name": "internal-tools"}, "authRequired": true, "error": "authentication required", "errorDetails": "this server needs the caller's own token, which is valid for this server only and is not forwarded from the full /mcp/list; list its tools with GET /mcp/list?tools=true&server=internal-tools (Authorization: Bearer with a token for this server), or with tools/list on /mcp/internal-tools"},
    // 接続に失敗したバックエンドも "tools" の代わりに "error" を付けて一覧には残る
    {"name": "crm", "description": "CRM MCP backend", "service": {"code": "crm", "name": "crm"}, "error": "connect: dial tcp: connection refused"}
  ]
}
```

## テナントごとに認可を無効化する

1 台の Manifold の手前で複数テナントを振り分ける前段プロキシは、`authz.enabled` をグローバルに切り替えなくても、`headers.bypass`（既定 `x-authz-bypass`）を完全一致で文字列 `true` に設定することで、リクエスト 1 件単位で authz を無効化できます。それ以外の値（`True`、`1`、空、ヘッダー自体が無い場合を含む）は通常の authz 判定（fail-closed）に従います。

無効化されたリクエストでは、次のように動きます。

- `tools/call` は OPA に問い合わせず、ツールに直接到達します。
- `tools/list` は、絞り込みなしでバックエンドの全ツール一覧を返します。
- `GET /mcp/list?tools=true` は、`decisionPath.catalog` に問い合わせず、`200` で全カタログを返します。

これはそのリクエスト 1 件に限り `authz.enabled: false` と同じ挙動になります。Manifold は `decision: bypass` をログに出します（`server` / `method` は出ますが、アイデンティティは解決していないため出ません）。これにより監査ログ上で `allow` / `deny` と区別できます。

## fail-closed の挙動

判定が曖昧・失敗するケースはすべて許可ではなく拒否になります。

- `headers.userID` / `headers.userGroups` が欠落・空の場合は、OPA に問い合わせずに拒否します。
- `input.fromHeaders` に設定した**必須**フィールドのヘッダーが欠落・空の場合も同様に、OPA に問い合わせずに拒否します。`required` の既定は `true` です。`required: false` のフィールドは、拒否ではなく input からの省略になります。
- `input.fromHeaders` の値が、設定した `type` として解釈できない場合（`type: number` に数値でないヘッダーが来た場合など）も、`required` の真偽にかかわらず、OPA に問い合わせずに拒否します。
- OPA からの非 200 応答（別のホストへのリダイレクトを含みます。たどりません）、期待する `result` フィールドが無い応答、16 MiB を超える応答、タイムアウト、接続失敗は、すべて拒否します。
- `tools/list` での絞り込みは補助的なものです。呼び出し元が使えないツールをクライアントのツール一覧から隠すためのもので、強制の本体ではありません。強制は `tools/call` で行うため、（古い一覧などから）ツール名を知っているクライアントでも、そこで拒否されます。
- reverse（WebMCP）の `mcpServers` エントリは、常に `create_pairing_code` というツールを登録します（[WebMCP reverse gateway の設計ドキュメント](design/webmcp-reverse-gateway_ja.md)を参照）。`authz.enabled` は他のツールと同様にこれも対象にするため、そのサーバーとペアリングできるべきグループには、`<server>/create_pairing_code` をポリシーに含める必要があります。含めなければ、ペアリング自体が拒否されます。
- OPA 自身の内部でも、同じ考え方が一段成り立ちます。bundle の取得に失敗しても、OPA は最後に activate 済みの bundle で判定を続けます。bundle サーバーの障害が止めるのはポリシーの更新であって、判定そのものではありません。ただし、起動後に一度も bundle を activate できていない場合（起動時に bundle サーバーへ到達できなかった場合など）は、`data` が空のままなので、すべての判定が `false` / `[]` になり、同じく fail-closed になります。それでも、bundle の取得失敗は監視・アラートの対象にする価値があります（[運用上の推奨事項](#運用上の推奨事項)を参照）。

## 運用上の推奨事項

- すべての `allow` / `allowed_tools` / `allow_catalog` の問い合わせを追跡できるよう、OPA の [decision log](https://www.openpolicyagent.org/docs/management-decision-logs) を有効にします。各イベントには、判定結果、その判定の input と同じフィールド、判定に使ったポリシーデータのリビジョンを含めてください。リビジョンが無いと、ある判定がどのポリシー版で下されたのかを追跡できません。input のフィールドは判定種別ごとに異なります（[input / data の契約](#input--data-の契約)を参照）。以下は `authz.input` の既定名で、それぞれ変更できます。

  | 判定 | 問い合わせ | input のフィールド |
  | ---- | ---------- | ------------------- |
  | `allow` | `tools/call` | `user`, `groups`, `server`, `service`, `tool` |
  | `allowed_tools` | `tools/list` | `user`, `groups`、および `{server, service, name}` の配列 `tools` |
  | `allow_catalog` | `GET /mcp/list?tools=true` | `user`, `groups`（`&server=<name>` のときは `server`, `service` も） |

  解決できた `input.fromHeaders` のフィールドは、上記 3 種すべてにトップレベルで入ります。`required: false` のフィールドは、ヘッダーが無かったリクエストの input には現れません。decision log に出ていなくても想定どおりで、フィールドの取りこぼしではありません。

- ポリシーとデータは、ローカルファイルのマウントではなく、OPA の [bundle](https://www.openpolicyagent.org/docs/management-bundles) として HTTP で配布します。ポリシーを更新するたびにサイドカーを再起動せずに済みます。bundle で運用すると、decision log の各イベントに `bundles.<name>.revision` が入るので、上で述べたリビジョンはここから得られます。
- OPA の bundle の取得状況を監視します（取得失敗時の判定への影響は [fail-closed の挙動](#fail-closed-の挙動)を参照）。OPA の Health API（`GET /health?bundles=true`）は、設定した全 bundle が少なくとも一度 activate されるまで unhealthy を返すため、readiness probe としても使えます。status API や decision log からも、取得失敗を検知できます。

動作する OPA サイドカーとサンプルのポリシー・データは [`examples/opa/`](../examples/opa/) を参照してください。
