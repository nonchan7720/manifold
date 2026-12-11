# ツール認可（OPA サイドカー）

[← ドキュメント一覧](../README_ja.md#ドキュメント) · [English](authorization.md)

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

## 前提条件

Manifold は `headers.userID` / `headers.userGroups`（設定していれば `headers.bypass` および `input.fromHeaders` に列挙した全ヘッダーも含む）を検証せずそのまま信頼します — WebMCP reverse gateway の `forwardAuth` モードと同じ注意点です（`docs/design/webmcp-reverse-gateway.md` の Trust boundary 節を参照）。`authz.enabled` を有効にする前に以下を満たしてください。

- 前段のプロキシが、クライアント由来の同名ヘッダーを必ず strip または上書きし、呼び出し元が自分のアイデンティティを偽装できないようにする
- そのプロキシを経由しない Manifold への直接アクセスを、ネットワーク層（Kubernetes の `NetworkPolicy` 等）で遮断する
- **`headers.bypass` は識別用ヘッダーよりもさらに機微です**: 呼び出し元がこれを `true` に設定できると、アイデンティティやグループ所属に関係なく自分のリクエストの認可を完全に無効化できます。前段のプロキシは同じ厳格さで strip または上書きし、そのプロキシを経由せず Manifold に到達しうるネットワーク経路はすべて（別レイヤーでの認証で済ませるのではなく）ネットワーク層で完全に遮断してください

## input / data の契約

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

`service` はサーバーの `service.code` です（未設定ならサーバー名なので、`service` を書かない設定では `server` と同じ値になります）。`server` の代わりに `service` で照合するポリシーは、サービスに属するサーバーとエージェントをまとめて許可できます（[サーバーをサービスでまとめる](configuration.ja.md#サーバーをサービスでまとめるservice) 参照）。`tools/list` の結果は `server` と `name` だけでリクエストと照合するため、ポリシーは input の要素をそのまま返しても、`{server, name}` だけを返しても構いません。

> **注意: 既存のポリシーと prompts**
> ツールの判定は変わりませんが、prompts も同じ2つの判定に掛かるため、既存のポリシーが prompts も判定します。
>
> - サーバー全体を許可するルール（`*` は `prompt:summarize_pet` にも一致するので、例えば `petstore/*`）や名前を見ないルール（「このグループは全部許可」など）は、そのサーバーの prompts も許可します。ツール名を列挙したルール（`petstore/getpetbyid`、`*/getpetbyid` など）はどの prompt も許可しないため、`<server>/prompt:<name>` のルールで許可するまで prompts は見えません。
> - MCP バックエンドが prompts を広告するようになり、クライアントが `prompts/list` / `prompts/get` を呼ぶため、OPA への問い合わせが増えます（prompt を持たないバックエンドでは増えません）。
> - prompt 名は `prompt:<name>` として `tool` / `tools[].name` に現れます。OPA の decision log にも同じ名前で記録されます。

OPA 側の `data` の形は Manifold が規定しません。ポリシー側で自由に構成できます。[`examples/opa/`](../examples/opa/) に動作する `policy.rego` と `data.json`（`data.policies[<group id>].tools` を `<server>/<tool>` の glob パターン一覧、`data.policies[<group id>].catalog` を真偽値とする例）があります。

## マルチテナントのポリシーデータ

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

### テナントごとのデータ配布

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

## ポリシー作成用のツール一覧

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

## テナントごとに認可を無効化する

1 台の Manifold の手前で複数テナントを振り分ける前段プロキシは、`authz.enabled` をグローバルに切り替えなくても、`headers.bypass`（既定 `x-authz-bypass`）を完全一致で文字列 `true` に設定することで、リクエスト 1 件単位で authz を無効化できます。それ以外の値（`True`、`1`、空、ヘッダー自体が無い場合を含む）は通常の authz 判定（fail-closed）に従います。

無効化された場合、そのリクエストでは:

- `tools/call` は OPA に問い合わせず、ツールに直接到達する
- `tools/list` は絞り込みなしでバックエンドの全ツール一覧を返す
- `GET /mcp/list?tools=true` は `decisionPath.catalog` に問い合わせず `200` で全カタログを返す

これはそのリクエスト 1 件に限り `authz.enabled: false` と同じ挙動になります。Manifold は `decision: bypass` をログに出します（`server` / `method` は出ますが、アイデンティティは解決していないため出ません）。これにより監査ログ上で `allow` / `deny` と区別できます。

## fail-closed の挙動

判定が曖昧・失敗するケースはすべて許可ではなく拒否になります。

- `headers.userID` / `headers.userGroups` が欠落・空の場合、OPA に問い合わせず拒否
- `input.fromHeaders` に設定した**必須**フィールドのヘッダーが欠落・空の場合も同様に、OPA に問い合わせず拒否。`required` の既定は `true` で、`required: false` のフィールドは拒否ではなく input からの省略になる
- `input.fromHeaders` の値が設定した `type` として解釈できない場合（`type: number` に数値でないヘッダーが来た等）も、`required` の真偽にかかわらず OPA に問い合わせず拒否
- OPA からの非 200 応答、期待する `result` フィールドが無い応答、タイムアウト、接続失敗はすべて拒否
- `tools/list` での絞り込みは補助的なもの — 呼び出し元が使えないツールをクライアントのツール一覧から隠すためのものであり、強制の本体ではありません。強制は `tools/call` で行われるため、（古い一覧などから）ツール名を知っているクライアントでもそこで拒否されます
- reverse（WebMCP）の `mcpServers` エントリは常に `create_pairing_code` というツールを登録します（`docs/design/webmcp-reverse-gateway.md` を参照）。`authz.enabled` は他のツールと同様にこれも対象にするため、そのサーバーとペアリングできるべきグループには `<server>/create_pairing_code` をポリシーに含める必要があります。含めなければペアリング自体が拒否されます
- これは OPA 自身の内部でも一段成り立ちます: bundle の取得に失敗しても、OPA は最後に activate 済みの bundle で判定を継続します — bundle サーバーの障害が止めるのはポリシーの更新であって、判定そのものではありません。ただし起動後に一度も bundle を activate できていない場合（起動時に bundle サーバーへ到達できなかった等）は `data` が空のままなので、すべての判定が `false` / `[]` になり、同じく fail-closed になります。bundle の取得失敗はそれでも監視・アラートの対象にする価値があります — 後述の「運用上の推奨事項」参照

## 運用上の推奨事項

- すべての `allow` / `allowed_tools` / `allow_catalog` 問い合わせを追跡できるよう、OPA の [decision log](https://www.openpolicyagent.org/docs/management-decision-logs) を有効にする。各イベントには判定結果と、その判定の input と同じフィールド、判定に使ったポリシーデータのリビジョンを含めること — リビジョンが無いと、ある判定がどのポリシー版で下されたのか追跡できない。input のフィールドは判定種別ごとに異なる（前述の「input / data の契約」参照）。以下は `authz.input` の既定名で、それぞれ変更可能:

  | 判定 | 問い合わせ | input のフィールド |
  | ---- | ---------- | ------------------- |
  | `allow` | `tools/call` | `user`, `groups`, `server`, `service`, `tool` |
  | `allowed_tools` | `tools/list` | `user`, `groups`、および `{server, service, name}` の配列 `tools` |
  | `allow_catalog` | `GET /mcp/list?tools=true` | `user`, `groups` |

  解決できた `input.fromHeaders` のフィールドは、上記 3 種すべてにトップレベルで入る。`required: false` のフィールドはヘッダーが無かったリクエストの input には現れないので、decision log に出ていないのは想定どおりであってフィールドの取りこぼしではない。

- ローカルファイルのマウントではなく、ポリシーとデータを OPA の [bundle](https://www.openpolicyagent.org/docs/management-bundles) として HTTP 配布し、ポリシー更新のたびにサイドカーを再起動しなくて済むようにする。bundle 運用にすると decision log の各イベントに `bundles.<name>.revision` が入るようになり、そのリビジョンはここから得られる
- OPA の bundle 取得状況を監視する（取得失敗時の判定への影響は前述の「fail-closed の挙動」参照）: OPA の Health API（`GET /health?bundles=true`）は、設定した全 bundle が少なくとも一度 activate されるまで unhealthy を返すため、readiness probe としても使える。status API や decision log からも取得失敗を検知できる

動作する OPA サイドカーとサンプルのポリシー・データは [`examples/opa/`](../examples/opa/) を参照してください。
