# OpenAPI / Swagger バックエンド

[← ドキュメント一覧](../README_ja.md#ドキュメント) · [English](openapi.md)

OpenAPI 3.x / Swagger 2.x の spec から MCP ツールを自動生成し、ツールの呼び出しを REST API へのリクエストに変換します。

## OpenAPI / Swagger バックエンドへの接続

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

`spec` には、ファイルパス、URL、または [`configmap://` 形式の参照](#configmap-から-spec-を読む)を指定します。`baseURL` の既定は、spec の最初の `servers` です。フィールドの一覧は [`mcpServers.<name>`](configuration_ja.md#mcpserversname) を参照してください。

生成されるツールを起動前に確認したい場合や、spec を取得せずにコミット済みのファイルから起動したい場合は、[静的ツールカタログ](openapi-cli_ja.md)を参照してください。API への認証は[認証](authentication_ja.md)を参照してください。

## operation からツールへの変換

operation 1 つが MCP ツール 1 つになります。ツール名は `operationId` を小文字にしたものです（`getPetById` → `getpetbyid`）。`operationId` が無い operation は、`<method>_<path>` 形式の名前（例: `get__pets_{id}`）になります。

ファイルの引数とバイナリのレスポンスの扱いは、[ファイル入力とバイナリレスポンス](files_ja.md)を参照してください。

### パラメータ名とリクエストボディ

- **`[` `]` を含む名前**: MCP の input schema のプロパティ名には `[` と `]` を使えないため（`^[a-zA-Z0-9_.-]{1,64}$` に合わない名前があると、クライアントがツール一覧ごと拒否することがある）、パラメータ名とリクエストボディのプロパティ名は `[` を `_` に置き換え、`]` を取り除いて公開します（`ids[]` → `ids_`、`filter[status]` → `filter_status`）。上流 API へ送るときは元の名前に戻します。同じ operation の 2 つの名前が変換後に同じ名前になる場合（`filter[status]` と `filter_status`）は 1 つのプロパティにまとまり、上流へは元の名前のどちらか一方しか送られません。OpenAPI 3.x・Swagger 2.x のどちらでも、path / query / form のパラメータと、JSON ボディのプロパティ（ネストした object を含む）が対象です。
- **GET / DELETE のリクエストボディ**: spec がリクエストボディ（OpenAPI 3.x の `requestBody`、Swagger 2.x の `in: body` / `in: formData`）を定義していれば、メソッドに関係なく input schema に載り、呼び出し側が値を渡したときに送信します。GET / DELETE で値が渡されなければ、ボディも `Content-Type` も送りません。
- **Swagger 2.x の `in: formData` の配列**: `collectionFormat` に従って送ります。既定の `csv` は `a,b`、`ssv` は空白、`tsv` はタブ、`pipes` は `|` で連結し、`multi` は同じ名前のフィールドを要素ごとに繰り返します。

### とても大きな spec

ツールの input schema を組み立てるときは、参照しているスキーマをネストした object も含めてすべて展開します。同じ大きな定義を多くのプロパティから参照する spec では、展開する数が爆発的に増えることがあるため、プロパティ 1 つ（とリクエストボディのフィールドの要約 1 つ）につき 10,000 個のスキーマで展開を打ち切ります。打ち切った先のスキーマは、ネストしたプロパティを持たない浅い形で表すので、クライアントに見える情報は少なくなります。呼び出しはそのまま送り、その部分の値もそのまま渡しますが、例外が 1 つあります。省いた部分の中にネストした `format: binary` のフィールドはファイルと分からないため、普通の値として送ります（ファイルのパートではなく `field[file][text]` のようなフォームのフィールドになる）。そこでファイルを期待する上流 API は、その呼び出しを拒否します。上限を超えた位置にある binary のフィールドそのものは、引き続きファイルとして扱います。レスポンスの中の[バイナリのフィールド](files_ja.md#json-レスポンスの中のバイナリのフィールド)の探索も、operation 1 つにつき 10,000 か所で同じように打ち切ります。

打ち切ったときは、起動時にツールを登録したとき、および [spec の定期的な再取得](#spec-の定期的な再取得gatewayspecrefresh) で変わった spec に入れ替えたときに、ツールごとに `WARN` ログ（`server`・`tool`・`operation` 付き）を出します。Argo Workflows や Argo CD のような Kubernetes 系の大きな spec では、上限に達することがあります。上限はプロパティごと・operation ごとに数えるので、ほかの operation を外しても変わらず、上限を変える設定もありません。必要なツールが影響を受ける場合は、spec でそのツールが参照するスキーマを簡単にしてください。

### ツールのアノテーション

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

## OpenAPI バックエンドの prompts（`prompts`）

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

`content` は Go の [`text/template`](https://pkg.go.dev/text/template) で、引数を名前で参照します（`-` を含む名前は `{{index . "pet-id"}}`）。必須引数が無い場合は invalid params エラーになり、省略された任意引数は空文字列に展開されます。`authz` はツールと同じ判定でこれらの prompts にも掛かります（[input / data の契約](authorization_ja.md#input--data-の契約) 参照）。`tools.include` / `exclude` / `overrides` は適用されません。

## spec の定期的な再取得（`gateway.specRefresh`）

OpenAPI モードのサーバー（`mcpServers.<name>.spec`）の spec を定期的に取り直し、Manifold を再起動せずに MCP ツール定義を更新します。増えたツールは登録され、消えたツールは登録解除されます。クライアントには、次に `tools/list` を呼んだときに新しい一覧が返ります。Manifold は MCP を Stateless な HTTP で配信するため、クライアントへ `notifications/tools/list_changed` を送ることはできません。この通知を受けるまでツールの一覧を持ち続けるクライアントでは、再接続するまで変更が反映されません。

```yaml
gateway:
  specRefresh:
    interval: 5m
```

変更検知は取得した spec 本体のハッシュで行うため、外部 `$ref` 先だけが更新された場合はハッシュが変わらず検知できません。取得やパースに失敗した場合は既存のツール定義を維持し、次の間隔で再試行します。

### リフレッシュ時の破壊的変更の検出

再取得した spec が現在提供中のものと異なる場合、ツールを入れ替える前に [`openapi diff`](openapi-cli_ja.md#破壊的変更の検出openapi-diff) と同じ [oasdiff](https://github.com/oasdiff/oasdiff) のチェックで両者を比較します。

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

## ConfigMap から `spec` を読む

`spec: configmap://<namespace>/<name>/<key>` は、Kubernetes の ConfigMap の `data[<key>]` から spec を取得します（in-cluster の Kubernetes API を `client-go` で呼び出します。別途 kubeconfig の設定は不要です）。ゲートウェイの ServiceAccount には、その ConfigMap への `get` 権限（RBAC）が必要です。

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

## 起動時に spec を読み込めなかった場合

起動時に `spec` の取得・パースに失敗した場合（ファイル・URL・`configmap://` のいずれでも）、そのサーバーは、ゲートウェイ全体を起動失敗させることなく、ツール 0 件で起動します。サーバー名とエラーを含む警告ログを出します。そのサーバーの実効的な再取得間隔（`specRefreshInterval`、無ければ `gateway.specRefresh.interval`）が `0` より大きければ、以後はその間隔で再取得を試み、spec を取得できるようになった時点でツールが反映されます。ツールが 0 件の間も `tools` capability を広告するので、その間に接続したクライアントもツールを提供するサーバーだと分かり、ツールが現れた後の `tools/list` で取得できます（`notifications/tools/list_changed` は送りません。[spec の定期的な再取得](#spec-の定期的な再取得gatewayspecrefresh) を参照）。未設定または `0` の場合は再取得しないので、spec を取得できる状態にしてからゲートウェイを再起動してください。

`tools.file` には、この挙動は適用されません。生成物ファイルが古い・読めない場合は、起動が失敗します（[生成物ファイル](openapi-cli_ja.md#生成物ファイルtoolsfile)を参照）。
