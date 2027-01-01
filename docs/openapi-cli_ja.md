# 静的ツールカタログ（`manifold openapi`）

[← ドキュメント一覧](../README_ja.md#ドキュメント) · [English](openapi-cli.md)

OpenAPI モードのサーバー（`spec` および/または `tools.file` を設定したサーバー）について、`manifold openapi` サブコマンドでゲートウェイが登録するツールを確認でき、起動時に spec を取得しないファイルへ書き出すこともできます。

## コマンド一覧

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

# CI: ゲートウェイがログに出すだけの設定の問題（どの operation にも当たらない
# tools.operationOverrides のエントリなど）で失敗させる
manifold openapi validate -c config

# OpenAPI / Swagger のファイル 1 つが読み込めるか検証する（設定ファイル不要）
manifold openapi dry-run ./specs/petstore.openapi.yaml
```

`openapi tools` の出力例:

```text
SERVER    TOOL          OPERATION          DESCRIPTION
petstore  addpet        POST /pet          Add a new pet to the store.
petstore  getpetbyid    GET /pet/{petId}   Find pet by ID.
```

## 生成物ファイル（`tools.file`）

`mcpServers.<name>.tools.file` には、`manifold openapi generate` が書き出す生成物ファイルを指定します。設定すると、ゲートウェイは起動時にも `specRefresh` でも `spec` を取得しません。ツールと（解決済みの）spec をファイルから直接読み込むので、ネットワークアクセスは発生しません。

```yaml
mcpServers:
  petstore:
    description: Swagger Petstore
    spec: https://petstore3.swagger.io/api/v3/openapi.json   # ここでは任意。generate / --check / --from-spec を使う場合だけ必要
    baseURL: https://petstore3.swagger.io/api/v3
    tools:
      file: ./generated/petstore.yaml
```

生成物ファイルは YAML で、diff しやすい `tools` セクションのあとに解決済みの spec が続きます。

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

`tools.file` を使うときの決まりごとは次のとおりです。

- **`baseURL` は必須、`spec` は任意**: ゲートウェイは `spec` を一切読みません。ただし、`manifold openapi generate`（および `--check`）がファイルを再生成するときに必要なので、これらのコマンドを使うなら設定に残してください。
- **`manifold openapi tools`**: `tools.file` が設定されていれば、生成物ファイルを読みます。`--from-spec` を付けると代わりにライブの spec を読みますが、`spec` が未設定だとエラーになります。
- **起動時の検証**: Manifold は、ファイルに埋め込まれた spec からツールカタログを再構築し、ファイルの `tools` セクションと突き合わせます。一致しない場合（ファイルが埋め込まれた spec に対して古い、または手で編集された場合）、起動は失敗します。例: `server "petstore": generated tools are stale: tool "addpet" description differs (run "manifold openapi generate")`。古いリリースで生成したファイルが、そのリリースで未対応だった点（1.25.0 より前の `tools.exclude`、1.32.x までのパスの `parameters`、`application/vnd.api+json` などのリクエストボディ、送らないヘッダーのパラメータ）だけで違う場合は、警告を出して受け入れ、現在の定義でツールを公開します。
- **`tools.exclude`**: ファイルの生成時と、ゲートウェイがファイルからカタログを再構築する時の両方で適用されます。そのため、変更するとファイルは stale になります。リストを編集したら再生成してください（[公開するツールの選択](tool-selection_ja.md)を参照）。
- **`tools.operationOverrides`**: 同じく、ファイルの生成時と、ゲートウェイがファイルからカタログを再構築する時の両方で適用されます。ツールの説明が変わる上書きを変更するとファイルは stale になるので、編集したら再生成してください（[operation の summary と description の上書き](openapi_ja.md#operation-の-summary-と-description-の上書きtoolsoperationoverrides)を参照）。
- **spec の再取得とは排他**: `tools.file` と正の値の `specRefreshInterval` は同時に設定できません。`tools.file` を持つサーバーは、取り直す元の spec が無いため、`gateway.specRefresh` の対象からも外れます。
- **ローカルパスのみ**: `tools.file` に URL は指定できません。
- **Swagger 2.x**: OpenAPI 3.x と Swagger 2.x のどちらの spec にも対応します。Swagger 2.x の spec は OpenAPI 3.x に変換せず、そのまま埋め込みます（`format: swagger2`）。ゲートウェイは `spec` を読むときと同じ方法でここからツールを作り直すので、`tools.file` を使わない場合と同じツールになります。`spec` を直接読む場合と同様、Swagger 2.x の `$ref` は文書内（`#/definitions/...`、`#/parameters/...`）だけを解決します。`format: swagger2` のファイルを読むには 1.26.0 以降が必要です（[1.25.x 以前からのアップグレード](upgrading_ja.md#125x-以前からのアップグレード)を参照）。
- **`x-mcp.skills`**: ファイルに `skills` 節が加わります（[Skills over MCP](openapi_ja.md#skills-over-mcpx-mcpskills) を参照）。`version` は `1` のままです。
- **コミット前の確認**: 生成物ファイルには解決済みの spec がそのまま埋め込まれるため、内部ホスト名や spec 中の例示値も含まれます。公開リポジトリへコミットする前に、内容を確認してください。

## 推奨するワークフロー

1. サーバーの設定に `tools.file` を追加し（[生成物ファイル](#生成物ファイルtoolsfile)を参照）、`manifold openapi generate -c config` を実行します。
2. 生成物ファイルをコミットします。`tools` セクションがあるので、上流 spec の変更を通常の PR の diff としてレビューできます。
3. ゲートウェイを起動します（`manifold gateway -c config`）。起動時にファイルからツールを読み込み、`spec` へのネットワークアクセスは発生しません。
4. 上流の spec が変わったら `manifold openapi generate -c config` を再実行してコミットし直す。`tools.file` を使うとゲートウェイはライブの spec を読まず、コミット済みのファイルの内容で動き続け、起動時にはファイルの中身どうし（`tools` 節と埋め込んだ spec）の整合性しか確認しない。そのため再生成し忘れは起動時には検出されない。手順 5 の CI の `generate --check` で検出する
5. CI に `manifold openapi generate -c config --check` を追加します。上流 spec が変わったのに再生成し忘れた PR を、マージ前に検出できます。

### CI でのチェック（`generate --check`）

`--check` は、`tools.file` が設定されているサーバーだけをチェックします（未設定のサーバーは stderr にメモを出してスキップします。`--server` で 1 台に絞り込めます）。各サーバーについてライブの spec からカタログを再構築し、コミット済みのファイルと比較します。ファイルへの書き込みは一切行いません。

比較するのは次の 3 つです。

- `source.sha256`（上流 spec の生バイト列）
- `tools` セクション
- 埋め込まれた `spec` セクション（ゲートウェイが実行時に実際に使う、internalize 済みのドキュメント）

`generatedBy` と `source.fetchedAt` は比較しません。差分があれば exit 1 になります。`tools` の一覧が同じでも、spec 自体が変わっていれば差分として扱います。埋め込まれた spec は、実行時のリクエストの組み立てにも使われるためです。

GitHub Actions のステップ例:

```yaml
- name: Check generated OpenAPI tools files are up to date
  run: manifold openapi generate -c config --check
```

埋め込まれた spec に差分がある場合、`--check` はそのサーバーについて、[oasdiff](https://github.com/oasdiff/oasdiff) による破壊的変更のサマリーもあわせて表示します。破壊的変更は、影響を受ける MCP ツールとともに 1 行ずつ出力し、非破壊的な変更は件数だけを表示します（全件の一覧は [`openapi diff`](#破壊的変更の検出openapi-diff) を参照）。終了コードの扱いは変わらず、差分があれば、破壊的かどうかに関わらず失敗します。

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

## CI での設定の検査（`openapi validate`）

`manifold openapi validate` は、ゲートウェイを起動せずに設定の全 OpenAPI モードサーバーを検査し、問題があれば 0 以外の終了コードで終わります。設定の誤りを、本番のログの 1 行ではなく、それを持ち込んだ PR の失敗として検出できます。設定を読み込む時点で、設定自体の検証が行われます（スキーマの誤り、`tools.operationOverridesFile` の壊れた内容や未知のキー、同じ `operationId` の重複）。そのうえで、各サーバーのカタログをゲートウェイの起動時と同じ手順で作り、次のものを問題として報告します。

- 読み込めない spec（または `tools.file`）や、埋め込まれた spec に対して古くなった `tools.file`。
- 解決できない base URL（`baseURL` が無く、spec にも絶対 URL の `servers` が無い）。ゲートウェイはこの場合、起動を拒否します。
- spec のどの operation にも当たらない `tools.operationOverrides` のエントリ。ゲートウェイはこれを警告ログに出すだけです。上流で operation が消えただけで、起動や [spec の再取得](openapi_ja.md#spec-の定期的な再取得gatewayspecrefresh)が止まらないようにするためです。`operationId` は大文字小文字を区別するので、spec の operationId と大文字小文字だけが違うエントリには、正しい表記の候補を添えます。

```text
$ manifold openapi validate -c config
other: ok
petstore: 2 problem(s)
  - tools.operationOverrides: operationId "getpetbyid" matches no operation in the spec (did you mean "getPetById"? operationId is case-sensitive)
  - tools.operationOverrides: operationId "deletePet" matches no operation in the spec
error: openapi validate: 1 of 2 server(s) have problems
```

`tools.file` を持つサーバーは、ゲートウェイが実際に使う、そのファイルに埋め込まれた spec で検査します。`--from-spec` を付けると代わりにライブの `spec` で検査します（`spec` の設定が必要です）。`--server` で 1 台に絞り込めます。`tools.file` とライブの spec のずれは、[`generate --check`](#ci-でのチェックgenerate---check) もあわせて使って検出してください。

```yaml
- name: Validate the manifold config
  run: manifold openapi validate -c config
```

### CI から spec に届かない場合

`validate` はゲートウェイと同じように `spec` を取得します。そのため、内部向けの URL で配信している spec は、その URL へ経路の無い CI のランナーからは検査できません。その場合は、URL に届く場所で実行してください。Kubernetes なら、ゲートウェイの Pod の init container で実行するのがいちばん手軽です。ゲートウェイと同じイメージ（`ENTRYPOINT` が無いので、`command` でそのまま CLI を実行できます）、同じ設定、同じネットワークで検査できます。失敗すると新しい Pod が起動しないので、ローリングアップデートはそこで止まり、古い Pod が提供を続けます。

```yaml
spec:
  template:
    spec:
      initContainers:
        - name: validate-config
          image: ghcr.io/nonchan7720/manifold:<version>   # ゲートウェイと同じイメージ
          # -c はゲートウェイと同じく、作業ディレクトリから探す設定名
          workingDir: /etc/manifold
          command: ["manifold", "openapi", "validate", "-c", "config"]
          envFrom:                                        # 設定の ${VAR} が参照するもの
            - secretRef:
                name: manifold-env
          volumeMounts:                                   # ゲートウェイの設定、上書きのファイルなど
            - name: config
              mountPath: /etc/manifold
              readOnly: true
      containers:
        - name: manifold
          # ...
```

この方法で検出できるのは、PR の段階ではなくデプロイの段階です。PR の段階で検出したい場合は、その経路が無くても読める spec を `validate` に与えます。

- **`spec` にローカルのファイルを指定する**: リポジトリにコミットした OpenAPI / Swagger のファイルを `spec` に指定します（API の spec が同じリポジトリにある場合や、設定と一緒にコピーして置く場合など）。`validate` もゲートウェイもそのファイルを読むので、ネットワークは要りません。
- **`tools.file` を使う**: `tools.file` に埋め込まれた spec に対して、ネットワーク無しで検査します。
- **URL に届く self-hosted の CI ランナーで実行する**。

どの方法でも、デプロイ後に上流で operation が消えたことは検出できません。それには、ゲージ [`manifold.openapi.operation_overrides.unmatched`](openapi_ja.md#operation-の-summary-と-description-の上書きtoolsoperationoverrides) でアラートを出してください。

## 単一の spec ファイルの検証（`openapi dry-run`）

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

## 破壊的変更の検出（`openapi diff`）

`manifold openapi diff` は、「この上流 spec の変更は MCP クライアントにとって安全か」を確認するためのコマンドです。`tools.file` が設定されている各サーバーについて（未設定のサーバーは stderr にメモを出してスキップします）、コミット済みの生成物ファイルに埋め込まれた spec（base）と、ライブの spec から今生成される spec（revision）を、[oasdiff](https://github.com/oasdiff/oasdiff) の後方互換性チェックで比較します。変更ごとに、レベル（`error` と `warning` は破壊的、`info` は非破壊的）と、その operation に対応する MCP ツール名を出力します。ファイルへの書き込みは一切行いません。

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

### 出力形式

spec に変更がないサーバーは、`petstore: no API changes` と表示されます。

- **`json`**: サーバー名をキーとするオブジェクトです。各サーバーは、`breaking` / `errors` / `warnings` / `infos` の件数と、`{level, id, operation, message, tool}` からなる `changes` 配列を持ちます。`api-version-not-bumped` のような `paths` 以外の変更では、`operation` と `tool` は省略されます。
- **`markdown`**: サーバーごとに `### <server>` 見出しと表を出力します。PR コメントやジョブサマリーにそのまま使えます。

### ツールごとにまとめる（`--by-tool`）

`--by-tool` を指定すると、同じ結果を MCP ツールごとにまとめて出力するので、「どのツール呼び出しが壊れるか」がわかります。影響を受けるツールごとに、ステータスと最も高いレベルを表示し（深刻なものから順）、その下に変更をインデントして並べます。影響のないツールは出力せず、サマリー行の件数にだけ反映します。どのツールにも紐づかない変更（components、security、`api-version-not-bumped` など）は、最後に `(spec-wide)` としてまとめます。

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

ツールのステータスには、生成されるツール自体の差分（`generate --check` が表示するものと同じ比較）も反映されます。

| ステータス | 意味 |
| ---------- | ---- |
| `removed` | ツールが生成されなくなりました。呼び出しているクライアントはすべて壊れるため、oasdiff が何も報告していなくても（`operationId` の変更によるリネームなど）、常に `error` として扱います |
| `added` | 新しく追加されたツールです |
| `changed` | oasdiff がその operation の変更を報告したか、生成された `inputSchema` が変わったツールです。oasdiff の報告がなく `inputSchema` だけが変わった場合（パラメータの description の変更など）は、レベル `none` とメモ付きで表示します |

`--by-tool` を指定すると、ほかの出力形式は次のように変わります。

- **`json`**: サーバーごとに `{affected, total, tools: [{name, operation, status, level, note?, changes: [{level, id, message}]}], specWide: [...]}` の形になります。
- **`markdown`**: サーバーごとに、`Tool | Operation | Status | Level | Rule | Message` 列の表を 1 つ出力します（1 行 1 変更）。

`--fail-on` は引き続き最も高いレベルと比較し、`removed` のツールは `error` として数えます。

### CI で実行する

CI では、再生成の前に実行しておくと、破壊的な上流変更を取り込む PR を、どのツールが壊れるかとあわせて検出できます。

```yaml
- name: Check upstream OpenAPI changes for breaking changes
  run: manifold openapi diff -c config --format markdown >> "$GITHUB_STEP_SUMMARY"
```

`>>` でリダイレクトしても、ステップの終了コードは `manifold` のものです。`ERR` レベルの変更があればジョブは失敗し、レポートはジョブサマリーに残ります。

Swagger 2.x の spec も比較できます。oasdiff は OpenAPI 3.x しか読めないため、比較のときだけ両側を OpenAPI 3.x に変換します。変換を使うのはここ（と `generate --check` の互換性サマリー）だけで、ツールは Swagger 2.x の文書から作ります。
