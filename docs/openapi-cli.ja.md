# 静的ツールカタログ（`manifold openapi`）

[← ドキュメント一覧](../README_ja.md#ドキュメント) · [English](openapi-cli.md)

OpenAPI モードのサーバー（`spec` および/または `tools.file` を設定したサーバー）について、`manifold openapi` サブコマンドでゲートウェイが登録するツールを確認でき、起動時に spec を取得しないファイルへ書き出すこともできます。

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

生成物ファイル（`tools.file`）は YAML で、diff しやすい `tools` セクションのあとに解決済みの spec が続きます。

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

`tools.file` は `manifold openapi generate` が書き出す生成物ファイルを指す（[生成される MCP ツールの確認と生成](#静的ツールカタログmanifold-openapi) 参照）。設定すると、ゲートウェイは起動時にも `specRefresh` でも `spec` を取得しない。ツールと（すでに解決済みの）spec をファイルから直接読み込み、ネットワークアクセスは発生しない。

```yaml
mcpServers:
  petstore:
    description: Swagger Petstore
    spec: https://petstore3.swagger.io/api/v3/openapi.json   # ここでは任意 — generate/--check/--from-spec を使う場合のみ必要
    baseURL: https://petstore3.swagger.io/api/v3
    tools:
      file: ./generated/petstore.yaml
```

- `baseURL` は引き続き必須。`tools.file` を設定していれば `spec` は任意 — ゲートウェイは `spec` を一切読まないが、`manifold openapi generate`（および `--check`）がファイルを再生成する際に必要になるため、それらのコマンドを使うなら config に残しておくこと
- `manifold openapi tools` は `tools.file` が設定されていれば生成物ファイルを読む。`--from-spec` は代わりに live spec を読むが、`spec` が未設定だとエラーになる
- 起動時、Manifold はファイルに埋め込まれた spec からツールカタログを再構築し、ファイルの `tools` セクションと突き合わせる。一致しない場合（ファイルが埋め込まれた spec に対して古い、あるいは手で編集された場合）、起動は失敗する。例: `server "petstore": generated tools are stale: tool "addpet" description differs (run "manifold openapi generate")`
- `tools.exclude` はファイル生成時と、ゲートウェイがファイルからカタログを再構築する時の両方で適用されるため、変更するとファイルは stale になる — リストを編集したら再生成すること
- `tools.file` と正の値の `specRefreshInterval` は排他。`tools.file` を持つサーバーは `gateway.specRefresh` の対象からも除外される — 取り直す元の spec が無いため
- `tools.file` はローカルパスのみ指定可能。URL は拒否される
- OpenAPI 3.x と Swagger 2.x の spec に対応する。Swagger 2.x の spec は OpenAPI 3.x に変換せず、そのまま埋め込む（`format: swagger2`）。ゲートウェイは `spec` を読むときと同じ方法でここからツールを作り直すので、`tools.file` を使わない場合と同じツールになる。`spec` を直接読む場合と同様、Swagger 2.x の `$ref` は文書内（`#/definitions/...`、`#/parameters/...`）だけを解決する。`format: swagger2` のファイルを読むには 1.26.0 以降が必要（[1.25.x 以前からのアップグレード](upgrading.ja.md#125x-以前からのアップグレード)を参照）
- 生成物ファイルには解決済みの spec がそのまま埋め込まれるため、内部ホスト名や spec 中の例示値も含まれる。公開リポジトリへコミットする前に内容を確認すること

## 推奨するワークフロー

推奨するワークフロー:

1. サーバーの設定に `tools.file` を追加し（[`mcpServers.<name>.tools`](#生成物ファイルtoolsfile) 参照）、`manifold openapi generate -c config` を実行する
2. 生成物ファイルをコミットする。`tools` セクションにより、上流 spec の変更が通常の PR diff としてレビューできる
3. ゲートウェイを起動する（`manifold gateway -c config`）。起動時にファイルからツールを読み込み、`spec` へのネットワークアクセスは発生しない
4. 上流の spec が変わったら `manifold openapi generate -c config` を再実行してコミットし直す。spec は変わったのにファイルを再生成し忘れると、ゲートウェイの起動が「再生成してください」というエラーで失敗する
5. CI に `manifold openapi generate -c config --check` を追加する。上流 spec を変更したのに再生成し忘れた PR をマージ前に検出できる

**CI**: `--check` は `tools.file` が設定されているサーバーのみをチェックする（未設定のサーバーは stderr にメモを出してスキップされ、`--server` で 1 台に絞り込める）。各サーバーについてライブの spec からカタログを再構築し、コミット済みファイルと比較する: `source.sha256`（上流 spec の生バイト列）、`tools` セクション、そして埋め込まれた `spec` セクション（ゲートウェイが実際に実行時に使う internalize 済みドキュメント）—— `generatedBy` と `source.fetchedAt` は比較対象から除く。差分があれば（`tools` の一覧が同じでも spec 自体が変わっていれば、それだけで）exit 1 になる。埋め込まれた spec は `tools` セクションだけでなくランタイムのリクエスト構築にも使われるため。ファイルへの書き込みは一切行わない。GitHub Actions のステップ例:

```yaml
- name: Check generated OpenAPI tools files are up to date
  run: manifold openapi generate -c config --check
```

埋め込まれた spec に差分がある場合、`--check` はそのサーバーについて [oasdiff](https://github.com/oasdiff/oasdiff) による破壊的変更のサマリーもあわせて表示する。破壊的変更は影響を受ける MCP ツールとともに 1 行ずつ出力し、非破壊的な変更は件数のみ表示する（全件の一覧は後述の `openapi diff` を参照）。終了コードの扱いは変わらず、差分があれば破壊的かどうかに関わらず失敗する:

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

`manifold openapi diff` は「この上流 spec の変更は MCP クライアントにとって安全か」を確認するためのコマンドです。`tools.file` が設定されている各サーバーについて（未設定のサーバーは stderr にメモを出してスキップ）、コミット済みの生成物ファイルに埋め込まれた spec（base）と、ライブの spec から今生成される spec（revision）を [oasdiff](https://github.com/oasdiff/oasdiff) の後方互換性チェックで比較し、変更ごとにレベル（`error` と `warning` は破壊的、`info` は非破壊的）と、その operation に対応する MCP ツール名を出力する。ファイルへの書き込みは一切行わない。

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

spec に変更がないサーバーは `petstore: no API changes` と表示される。`json` はサーバー名をキーとするオブジェクトで、各サーバーに `breaking` / `errors` / `warnings` / `infos` の件数と、`{level, id, operation, message, tool}` からなる `changes` 配列を持つ（`api-version-not-bumped` のような `paths` 以外の変更では `operation` と `tool` は省略される）。`markdown` はサーバーごとに `### <server>` 見出しと表を出力するので、PR コメントやジョブサマリーにそのまま使える。

`--by-tool` を指定すると、同じ結果を MCP ツールごとにまとめて出力し、「どのツール呼び出しが壊れるか」がわかる。影響を受けるツールごとにステータスと最も高いレベルを表示し（深刻なものから順）、その下に変更をインデントして並べる。影響のないツールは出力せず、サマリー行の件数にのみ反映される。どのツールにも紐づかない変更（components、security、`api-version-not-bumped` など）は最後に `(spec-wide)` としてまとめる:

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

ツールのステータスには、生成されるツール自体の差分（`generate --check` が表示するものと同じ比較）も反映される。`removed` はツールが生成されなくなったことを表し、呼び出しているクライアントはすべて壊れるため、oasdiff が何も報告していなくても（`operationId` の変更によるリネームなど）常に `error` として扱う。`added` は新しく追加されたツール、`changed` は oasdiff がその operation の変更を報告したか、生成された `inputSchema` が変わったツールを表す。oasdiff の報告がなく `inputSchema` だけが変わった場合（パラメータの description の変更など）は、レベル `none` とメモ付きで表示される。`json` はサーバーごとに `{affected, total, tools: [{name, operation, status, level, note?, changes: [{level, id, message}]}], specWide: [...]}` の形になり、`markdown` はサーバーごとに `Tool | Operation | Status | Level | Rule | Message` 列の表を 1 つ出力する（1 行 1 変更）。`--fail-on` は引き続き最も高いレベルと比較し、`removed` のツールは `error` として数える。

CI では再生成の前に実行しておくと、破壊的な上流変更を取り込む PR を、どのツールが壊れるかとあわせて検出できる:

```yaml
- name: Check upstream OpenAPI changes for breaking changes
  run: manifold openapi diff -c config --format markdown >> "$GITHUB_STEP_SUMMARY"
```

`>>` でリダイレクトしてもステップの終了コードは `manifold` のものなので、`ERR` レベルの変更があればジョブは失敗し、レポートはジョブサマリーに残る。Swagger 2.x の spec も比較できる。oasdiff は OpenAPI 3.x しか読めないため、比較のときだけ両側を OpenAPI 3.x に変換する。変換を使うのはここ（と `generate --check` の互換性サマリー）だけで、ツールは Swagger 2.x の文書から作る。
