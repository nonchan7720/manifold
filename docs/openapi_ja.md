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

`spec` には、ファイルパス、URL、または [`configmap://` 形式の参照](#configmap-から-spec-を読む)を指定します。`baseURL` の既定は、spec の最初の `servers` です。Swagger 2.x では `host` と `basePath` から決め、`host` が無ければ spec を置いたディレクトリの URL を使います（`https://example.com/docs/swagger.json` なら `https://example.com/docs`）。このとき `basePath` は使わず、結果が変わる場合は警告を出します。spec の URL が `.json`・`.yaml`・`.yml` で終わらないときは、spec を取得したホストに `basePath` を付けます（`schemes` が `https` だけなら、`http://` で取得した spec でも `https://` にします）。次の場合は URL を決められないので、`baseURL` を設定してください: `host` も `basePath` も無く、spec の URL も `.json` などで終わらない場合、`host` の無い spec をファイルや `configmap://` から読む場合、`schemes` が `https` だけの spec を、ポートを指定した `http://` の URL（`.json` などで終わらないもの）で取得する場合。フィールドの一覧は [`mcpServers.<name>`](configuration_ja.md#mcpserversname) を参照してください。

OpenAPI 3 の spec が別の文書を `$ref` で参照している場合、Manifold はその文書も取得します。何を取得できるかは、`spec` の取得元で決まります。

| `spec` の取得元 | 参照できる `$ref` |
| ---- | ---- |
| ファイルパス、`configmap://` | ローカルファイルと `http(s)` の URL。ただし、`http(s)` で取得した文書からは、ローカルファイルを参照できません |
| `http(s)` の URL | `http(s)` の URL だけ。ローカルファイル（`file://`、絶対パス）を参照する spec は読み込みに失敗します |

`http(s)` で取得した spec が別のオリジン（スキーム・ホスト・ポートのいずれかが違う URL）を参照する場合、ループバックやリンクローカル（クラウドのメタデータエンドポイントを含む）のアドレスは取得しません。プライベートアドレスは、`SKIP_SECURE_CLIENT` が真のときだけ取得します。同じオリジンの `$ref` が別のオリジンへリダイレクトした場合も同じです。`spec` がファイルや `configmap://` の場合は、そこから参照した `http(s)` の文書に、同じ制限が掛かります。`spec` やローカルの文書が直接参照しているオリジンは対象外です。

生成されるツールを起動前に確認したい場合や、spec を取得せずにコミット済みのファイルから起動したい場合は、[静的ツールカタログ](openapi-cli_ja.md)を参照してください。API への認証は[認証](authentication_ja.md)を参照してください。

## operation からツールへの変換

operation 1 つが MCP ツール 1 つになります。ツール名は `operationId` を小文字にしたものです（`getPetById` → `getpetbyid`）。`operationId` が無い operation は、`<method>_<path>` 形式の名前（例: `get__pets_{id}`）になります。

2 つの operation のツール名が同じになる場合（`operationId` が大文字小文字だけ違うなど）は、パスの順、メソッドの順で先のものだけをツールにし、両方の名前を挙げた警告をログに出します。両方またはもう一方を公開するには、spec で別々の `operationId` を付けてください。要らないほうの `operationId` を `tools.exclude` に書いても、もう一方を公開できますが、それがツール名と違うとき（大文字を含むなど）だけです。ツール名と同じものを書くと、両方が除外されます。

ファイルの引数とバイナリのレスポンスの扱いは、[ファイル入力とバイナリレスポンス](files_ja.md)を参照してください。

### パラメータ名とリクエストボディ

- **`[` `]` を含む名前**: MCP の input schema のプロパティ名には `[` と `]` を使えないため（`^[a-zA-Z0-9_.-]{1,64}$` に合わない名前があると、クライアントがツール一覧ごと拒否することがある）、パラメータ名とリクエストボディのプロパティ名は `[` を `_` に置き換え、`]` を取り除いて公開します（`ids[]` → `ids_`、`filter[status]` → `filter_status`）。上流 API へ送るときは元の名前に戻します。同じ operation の 2 つの名前が変換後に同じ名前になる場合（`filter[status]` と `filter_status`）は 1 つのプロパティにまとまり、上流へは元の名前のどちらか一方しか送られません。OpenAPI 3.x・Swagger 2.x のどちらでも、path / query / form のパラメータと、JSON ボディのプロパティ（ネストした object を含む）が対象です。
- **パスに書かれたパラメータ**: パスに書いた `parameters` は、そのパスのすべての operation に効きます。`name` と `in` が同じパラメータを operation でも定義していれば、operation の定義を使います。
- **ヘッダーと Cookie のパラメータ**（`in: header` / `in: cookie`）: リクエストのヘッダーと Cookie として送ります。`headers` に設定したヘッダーと Cookie、ゲートウェイが付ける資格情報は上書きしません。`Accept`・`Accept-Encoding`・`Content-Type`・`Authorization` と、`Host` のように接続を制御するヘッダーは、spec にパラメータとして書かれていても送らず、ツールの引数にも載せません。Cookie に使えない文字（`;` など）を含む値はエラーになります。別のホストへのリダイレクトには付けません。
- **GET / DELETE のリクエストボディ**: spec がリクエストボディ（OpenAPI 3.x の `requestBody`、Swagger 2.x の `in: body` / `in: formData`）を定義していれば、メソッドに関係なく input schema に載り、呼び出し側が値を渡したときに送信します。GET / DELETE で値が渡されなければ、ボディも `Content-Type` も送りません。
- **リクエストボディの Content-Type（OpenAPI 3.x）**: `application/json`、`application/x-www-form-urlencoded`、`multipart/form-data` の順に、spec にあるものを使います。スキーマの無いものは、ほかにスキーマのあるものがあれば使いません。3 つのどれも無ければ、パラメータ付きのもの（`application/json; charset=utf-8`）と `+json` のもの（`application/vnd.api+json`）を使います。JSON は spec に書かれた `Content-Type` で送ります。フォームは `charset` などを付けずに送ります（`multipart/form-data` には境界を付けます）。`*/*` や `application/*` だけのときは JSON で送ります。当てはまるものが複数あれば、名前の順で先のものを使います。次のボディには対応していません（ツールの引数に載りません）: XML やプレーンテキストだけのもの、`+json` で最上位が配列のもの（`application/json-patch+json` など）、上の 3 つに完全に一致しないボディのうち、スキーマが無いものと、引数の名前（JSON なら `body`、フォームなら各フィールド）が同じ operation のパラメータとぶつかるもの。Swagger 2.x の `in: body` は、`consumes` に `application/json` が無く `+json` のものがあれば、それを `Content-Type` にします（複数あれば名前の順で先のもの。配列を送る `application/json-patch+json` は除きます）。
- **query パラメータの object / 配列**: OpenAPI 3.x では `style` / `explode`、Swagger 2.x では `collectionFormat` に従って送ります。たとえば `style: deepObject` の `filter: {status: "open"}` は `filter[status]=open`、`style: form`（既定は `explode: true`）の配列 `[1, 2]` は `ids=1&ids=2`、`explode: false` なら `ids=1,2` です。`style: form` で `explode: true` の object は、プロパティ名がそのままクエリ名になります（`status=open`）。object のプロパティから作るクエリ名（`form` なら `status`、`deepObject` なら `filter[status]`）が、spec のパスに書かれたクエリや同じ operation の別の query パラメータと衝突するときは、リクエストを送らずエラーにします（エラー文には名前だけを含め、値は含めません）。
- **Swagger 2.x の `in: formData` の配列**: `collectionFormat` に従って送ります。既定の `csv` は `a,b`、`ssv` は空白、`tsv` はタブ、`pipes` は `|` で連結し、`multi` は同じ名前のフィールドを要素ごとに繰り返します。

### 上流のエラー（4xx / 5xx）

上流 API が HTTP 400 以上を返したとき、`tools/call` の結果は `isError: true` になります。クライアント、監査ログ（`outcome: tool_error`）、ツールのメトリクスは、その呼び出しを失敗として扱います。

- **content**: 先頭の text は `HTTP 404 Not Found` のようにステータスを書いた 1 行です（標準の文言が無いステータスは数字のみ）。その後ろに、理由を読めるよう、上流のボディを text で続けます。ボディが空のときは、ステータスの文言で置き換えます。次のボディは、`(response body omitted: 512 bytes, image/png)` のように、上流が宣言した型とサイズを書いた 1 行に置き換えます。
  - `image/*`・`audio/*`・`video/*` のボディ。UTF-8 として読める場合（SVG など）も置き換えます。text にすると、ガードレールのファイルの上限や検査を通らずに済んでしまうためです。
  - UTF-8 として読めないボディ。

  型が `application/octet-stream` か未指定のときは、通常の応答と同じく、ボディの中身から型を判定します。
- **`_meta`**: ステータスコードを数値で `_meta["manifold.httpStatus"]`（`404` など）にも入れます。テキストを解析せずに使いたいクライアント向けです。
- **`structuredContent` は付きません**: ボディが JSON のオブジェクトでも、エラーには設定しません。エラーのボディは、ツールの出力スキーマに従わないためです。
- **`tools.resultFilter` は適用されません**: [結果の絞り込み](result-filter_ja.md)はエラーの結果には掛からず、ボディの全体を返します。
- エラーのボディは、image / audio の content に変換せず、メディアストレージにもアップロードしません。ボディ内のバイナリのフィールドもメディアの URL に置き換えず、base64 化もしません。
- トレースのスパンとツール呼び出しのイベント（メトリクスの記録）に載るのはステータスだけで、上流のボディは載りません。イベントでは `_meta["manifold.httpStatus"]` で上流のエラーを判別するので、別の Manifold を MCP バックエンドとして中継するゲートウェイでも同じです。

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

### operation の summary と description の上書き（`tools.operationOverrides`）

spec の文言ではエージェントが適切なツールを選べず、spec 自体も直せない場合は、`tools.operationOverrides` で operation ごとに `summary` と `description` を差し替えられます。対象は `operationId` で指定します。`spec` を直接読む構成のまま使え、`tools.file` は要りません。

```yaml
mcpServers:
  petstore:
    description: Swagger Petstore
    spec: https://petstore3.swagger.io/api/v3/openapi.json
    tools:
      operationOverrides:
        - operationId: getPetById
          summary: Look up a single pet by its numeric ID.
        - operationId: findPetsByStatus
          summary: ""               # spec の summary を消して、下の description を使わせる
          description: |
            Search pets by adoption status.
            Use status=available to list pets that can be adopted.
```

- **照合**: `operationId` は spec の表記と大文字小文字まで完全一致で照合します（ツール名の `getpetbyid` ではなく `getPetById` と書きます）。`operationId` の無い operation は、ツール名の元になる `<method>_<path>` の ID（例: `get__pets_{id}`）で指定します。spec のどの operation にも当たらないエントリは、その ID 入りの警告ログを出して無視します。書き間違いや、上流で消えた operation はログで分かります。CI で失敗させたい場合は [`manifold openapi validate`](openapi-cli_ja.md#ci-での設定の検査openapi-validate) を使ってください。正しい大文字小文字の候補も表示します。ゲートウェイの起動後は、ゲージ `manifold.openapi.operation_overrides.unmatched`（属性 `server`。Prometheus では `manifold_openapi_operation_overrides_unmatched`）が、各サーバーが提供中のカタログでの、そうしたエントリの件数を示します。値は起動時と、[`specRefresh`](#spec-の定期的な再取得gatewayspecrefresh) で新しい spec を採用したときに更新されます。`0` より大きい値でアラートを出せば、デプロイ後に上流で operation が消えたことに気づけます。`operationOverrides` を設定していないサーバーは、このメトリクスを出しません。
- **値**: 書かなかったフィールドは spec の値のままです。空文字列（`""`）を書くと spec の値を消します。各エントリには `summary` と `description` の少なくとも一方が要り、同じ `operationId` は 1 回しか書けません。
- **ツールの説明**: MCP のツールの説明は、上書きを当てた後の `summary` があればそれ、無ければ `description`、どちらも無ければ `METHOD /path` です。そのため `summary` のある operation で `description` だけを上書きしても、ツールの説明は変わりません。description を使わせたいときは、上の例のように `summary: ""` も書きます。
- **反映される場所**: 上書きはカタログを構築するときに当てるので、spec にそう書いてあったのと同じ扱いになります。`tools/list`、[`/mcp/list?tools=true`](authorization_ja.md#ポリシー作成用のツール一覧) の `summary` / `description`、`manifold openapi tools`、生成した `tools.file` のすべてに反映されます。[`specRefresh`](#spec-の定期的な再取得gatewayspecrefresh) で spec を取り直した後も当て直します。破壊的変更の検出（`openapi diff`、`specRefresh`）は spec そのものを比べるので、影響を受けません。
- **`tools.file` と併用する場合**: 上書きは `manifold openapi generate` がファイルの `tools` 節に書き込み、ゲートウェイがファイルからカタログを作り直すときにも当て直します。そのため、上書きを変えるとファイルは stale になります。変えたら再生成してください（[生成物ファイル](openapi-cli_ja.md#生成物ファイルtoolsfile)を参照）。
- **`tools.overrides` との関係**: [`tools.overrides`](tool-selection_ja.md) は operation ではなくツールに対する設定で、ツール名をキーにし、ツール一覧を返すときに当てます。`operationOverrides` の後に当たるので、同じツールに両方で説明を設定した場合は `tools.overrides` が優先されます。
- `operationOverrides` と `operationOverridesFile` を書けるのは OpenAPI モードのサーバー（`spec` または `tools.file` あり）だけです。それ以外のサーバーに書くと設定エラーになります。

#### 上書きを別ファイルに分ける（`tools.operationOverridesFile`）

上書きが多いと、設定が Kubernetes の ConfigMap 1 つに収まらなくなります。ConfigMap の上限は 1 MiB です。さらにクライアント側の `kubectl apply` は、オブジェクト全体を `kubectl.kubernetes.io/last-applied-configuration` アノテーションに写すため、256 KiB を超えた時点で失敗します。`tools.operationOverridesFile` には、同じ形のエントリを書いた別の YAML（または JSON）ファイルを指定できます。これで、上書きを専用の ConfigMap に置けます。

```yaml
# config.yaml
mcpServers:
  petstore:
    description: Swagger Petstore
    spec: https://petstore3.swagger.io/api/v3/openapi.json
    tools:
      operationOverridesFile: /etc/manifold/overrides/petstore.yaml
```

```yaml
# /etc/manifold/overrides/petstore.yaml
operationOverrides:
  - operationId: getPetById
    summary: Look up a single pet by its numeric ID.
  - operationId: findPetsByStatus
    summary: ""
    description: Search pets by adoption status.
```

```yaml
# ConfigMap を設定ファイルとは別にマウントする
volumes:
  - name: overrides
    configMap:
      name: manifold-operation-overrides   # data: { petstore.yaml: ... }
containers:
  - name: manifold
    volumeMounts:
      - name: overrides
        mountPath: /etc/manifold/overrides
        readOnly: true
```

- ファイルは設定のロード時に 1 回だけ読みます。変更は、他の設定と同じく次の再起動で反映されます。ファイルが無い、壊れている、未知のキーがある、2 つ目の YAML 文書（`---` 以降）がある場合は、サーバー名とファイル名入りのエラーで起動に失敗します。パスは書いたとおりに使います（相対パスは `tools.file` と同じく作業ディレクトリ基準）。ファイルの中の `${VAR}` は展開しません。
- 各エントリの決まりは上と同じです。ファイルのエントリは、設定ファイルに直接書いた `operationOverrides` の後ろに足されます。同じ `operationId` は両方を通して 1 回しか書けません。どちらか一方だけでも、両方を併用しても構いません。
- 直接書いた場合と同じく、ツールの説明が変わる変更をすると `tools.file` は stale になります。`manifold openapi generate` もこのファイルを読みます。

## Skills over MCP（`x-mcp.skills`）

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
- **`$ref`** は spec の場所を基準に解決します。ファイルの spec なら相対パス、http(s) の spec なら spec の URL を基準にした URL、または絶対の http(s) URL です。`configmap://` の spec には相対 `$ref` の基準になる場所が無いので、使えるのは絶対の http(s) URL だけです（または `instructions` を直接書いてください）。各 `$ref` は、そのスキルに残っている 16 MiB の予算までしか読みません（全体を読んでから判定はしません）。解決後の URL が spec と同じオリジン（スキーム・ホスト・ポート）になる `$ref` は、相対・絶対のどちらで書いても spec 自体と同じ方法で取得します（リダイレクトも同じオリジンの中だけ）。それ以外の http(s) の `$ref`（別オリジンや、ファイルの spec に書いた http(s) URL）は、運用者ではなく spec の作者が選んだ URL なので、`SKIP_SECURE_CLIENT=true` でもプライベート・ループバック・リンクローカルのアドレスへ接続しない厳格なクライアントで取得します。
- **検証**（generate と起動時）: Agent Skills 仕様の `name` の規約、1024 文字以内で空でない `description`、相対パスとして正規なファイルのパス（`SKILL.md` は予約）、`name` と `description` を `frontmatter` に重ねて書かないこと、SEP-2640 の上限（1 スキルあたり 512 ファイル・合計 16 MiB、`SKILL.md` を含む）。宣言が不正なら、`tools.file` が無くても起動を止めます。
- **配信するもの**: `SKILL.md` は `name`・`description`・`frontmatter` と、描画した `instructions` から組み立てます。各ファイルは `skill://<サーバー名>/<スキル名>/<パス>`（スキル自体は `.../SKILL.md`）のリソースで、`resources/read` で読めます。`skills/list` と `skills/get` は、スキルの frontmatter と、全ファイルの `sha256` の digest と size を配列で返します（ホストが検証・キャッシュできます）。`capabilities.extensions["io.modelcontextprotocol/skills"]` と `resources` は、サーバーが 1 つ以上のスキルを配信している間だけ宣言します。`x-mcp.skills` の無い spec のサーバーは変わりません。`resources/directory/read` は実装していません。
- **生成物**: `manifold openapi generate` は `$ref` を解決し、`tools.file` に `skills` 節（instructions のテンプレート、ファイルの内容、描画後の各ファイルの digest と size）を書きます。ゲートウェイは起動時に spec も `$ref` 先も必要としません。digest は起動時に照合します。`tools.overrides`・`tools.include`・`tools.exclude` を変えて描画後のツール名が変わった場合や、ファイルを手で編集した場合は、`generated skills are stale ... (run "manifold openapi generate")` で起動に失敗します。`manifold openapi generate --check` はスキルの追加・削除・変更（`$ref` 先のファイルだけの変更も）を差分として報告し、`manifold openapi diff` は参考情報の行として並べます（スキルは API ではないので `--fail-on` には影響しません）。
- **`tools.file` が無いとき**は、稼働中の spec からスキルを読み、`specRefresh` が spec や `$ref` 先のファイルの変更を取り込みます。リモートの `$ref` の取得に失敗した場合（一時的なエラー）は起動を止めません。そのサーバーのツールは通常どおり登録し、スキルは配信せず、警告をログに出します（`$ref` のクエリ文字列は出しません）。再試行するのは `specRefresh` だけです（既定では無効）。無効のままなら再起動するまでスキルは配信されず、警告にもそう書きます。有効なら次回のリフレッシュで再試行します。スキルの `$ref` の取得に失敗したリフレッシュは、spec の取得失敗と同じく丸ごと不成立にします。ツールもスキルも入れ替えないので（改名・削除されたツールを参照するスキルを配信しません）、次回のリフレッシュで再試行します。宣言・名前・`operationId`・上限・レンダリングの誤りと、ローカルの `$ref` ファイルが無い場合は、これまでどおり起動を止めます。
- **MCP バックエンド**: 上流の MCP サーバーのスキルのパススルーは [MCP バックエンド](mcp-backends_ja.md#skills-over-mcpskill) を参照してください。
- [`authz`](authorization_ja.md) が有効なら、`skills/list`・`skills/get`・`resources/*` は、スキルを `resource:skill://<サーバー名>/...` の名前で判定します。許可するには `<サーバー名>/resource:skill://**` のようなルールを書きます（`/` を区切りにした glob の `*` は URI の `/` をまたげないので `**` を使います。[認可](authorization_ja.md) を参照）。`authz` が無効なら、エンドポイントの認証だけが掛かります。

## OpenAPI バックエンドの prompts（`prompts`）

OpenAPI の spec には MCP の prompts を表す仕組みが無いため、OpenAPI モードのサーバーは `spec` とは別の prompts 定義ドキュメントから prompts を返せます。`mcpServers.<name>.prompts` に取得元をどちらか1つ指定します。

- **`url`**: `prompts/list`・`prompts/get` のたびに、この絶対 http(s) URL からドキュメントを取得します。バックエンドはゲートウェイのリリースと合わせずに prompts を変更できます。リクエストにはツール呼び出しと同じ認証（`authValue` / `oauth2` / `tokenExchange`）と `headers` が付きます。取得に失敗した場合と、`callTimeout`（既定 `10s`）以内に取得できない場合は、呼び出し元にエラーを返します。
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

`content` は Go の [`text/template`](https://pkg.go.dev/text/template) で、引数を名前で参照します（`-` を含む名前は `{{index . "pet-id"}}`）。必須引数が無い場合は invalid params エラーになり、省略された任意引数は空文字列に展開されます。展開したメッセージの合計が 4 MiB を超えるとエラーになります。`url` のドキュメントでは、`range`・`template`・`block` と、`print`・`printf`・`println`・`html`・`js`・`urlquery`・`call` 関数は使えません（`prompts/get` 1 回で CPU やメモリを使い切れるため）。`authz` はツールと同じ判定でこれらの prompts にも掛かります（[input / data の契約](authorization_ja.md#input--data-の契約) 参照）。`tools.include` / `exclude` / `overrides` は適用されません。

## spec の定期的な再取得（`gateway.specRefresh`）

OpenAPI モードのサーバー（`mcpServers.<name>.spec`）の spec を定期的に取り直し、Manifold を再起動せずに MCP ツール定義を更新します。増えたツールは登録され、消えたツールは登録解除されます。クライアントには、次に `tools/list` を呼んだときに新しい一覧が返ります。Manifold は MCP を Stateless な HTTP で配信するため、クライアントへ `notifications/tools/list_changed` を送ることはできません。この通知を受けるまでツールの一覧を持ち続けるクライアントでは、再接続するまで変更が反映されません。

```yaml
gateway:
  specRefresh:
    interval: 5m
```

変更検知は取得した spec 本体のハッシュで行うため、外部 `$ref` 先だけが更新された場合はハッシュが変わらず検知できません。取得やパースに失敗した場合は既存のツール定義を維持し、次の間隔で再試行します。

`baseURL` を設定していないサーバーでは、API の呼び先を spec の `servers`（Swagger 2.0 では `host`）が決めます。運用者の API キーや呼び出し元のトークンもそこへ送るので、再取得した spec で呼び先が別のホスト（別のポート、`https` から `http` を含む）に変わった場合は採用しません。以前の spec とツールを提供し続け、`ERROR` ログを出力し、`manifold.openapi.spec_refresh.rejected`（属性 `server`、`reason` = `base_url_changed`）を加算します。正当な移転なら、`baseURL` を設定するか、ゲートウェイを再起動してください。起動時に取得する spec はこの検査の対象外なので、spec を API とは別の場所から取得する場合は `baseURL` を設定しておくことを勧めます（固定の資格情報があるのに設定していないと、起動時に警告を出します）。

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
