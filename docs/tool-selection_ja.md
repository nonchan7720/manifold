# 公開するツールの選択（`tools.include` / `exclude` / `overrides`）

[← ドキュメント一覧](../README_ja.md#ドキュメント) · [English](tool-selection.md)

OpenAPI から生成した API は、エージェントが必要とするより遥かに多くのツールを持ちがちです。`tools.include` / `tools.exclude` には元のツール名に照合する [`path.Match`](https://pkg.go.dev/path#Match) の glob パターンを書きます。`include` のいずれかに一致し（`include` が空なら常に一致）、`exclude` のどれにも一致しないツールが公開されます。`tools.overrides` は元のツール名をキーに、ツールの名前・説明・`summary` を置き換えます。`mcpServers` のサーバー（OpenAPI・MCP バックエンド・WebMCP）で使えます。ただし、`summary` の上書きは WebMCP には効きません（下記参照）。A2A エージェントには `tools` の設定がありません。公開するスキルは [`skills`](a2a-agents_ja.md#agent-card-とスキル) で選びます。

```yaml
mcpServers:
  petstore:
    description: Swagger Petstore
    spec: https://petstore3.swagger.io/api/v3/openapi.json
    tools:
      include: ["get*", "find*", "addpet"]
      exclude: ["*inventory*"]
      overrides:
        getpetbyid:
          name: get_pet
          description: Look up a single pet by its numeric ID.
          summary: Get a pet    # /mcp/list にだけ出る
        pets_by_status:     # tool で元のツール名を明示すれば、キーは任意の名前でよい
          tool: findpetsbystatus
          name: find_pets_by_status
```

名前の照合は大文字と小文字を区別します。OpenAPI / Swagger サーバーでは、元のツール名は `operationId` を小文字にして空白を `_` に置き換えたものです（`findPetsByStatus` は `findpetsbystatus`）。そのため `include` と `overrides` は小文字で書きます。それ以外の種類のサーバーでは、バックエンドが返す名前がそのまま元のツール名になります。

`summary` は、[`/mcp/list?tools=true`](mcp-backends_ja.md#カタログのツールの-summary) が UI での表示用に返す短い説明を置き換えます。元の値が何から来ているか（OpenAPI の `summary`、MCP ツールの `title` など）は問いません。`tools/list` の内容は変わりません。WebMCP（`reverse`）のサーバーには効きません。`/mcp/list` がツールを一覧にせず、`dynamic` を返すためです。`name` や `description` と同じく、省略するか空にすると元の値を使います。

ツール名ではなく `operationId`（spec の表記のまま、大文字小文字を区別）で、OpenAPI の operation の `summary` / `description` を差し替えたい場合は、[`tools.operationOverrides`](openapi_ja.md#operation-の-summary-と-description-の上書きtoolsoperationoverrides) を参照してください。

フィールドの一覧は [`mcpServers.<name>`](configuration_ja.md#mcpserversname) を参照してください。公開するツールではなく、ツールが返す結果を絞りたい場合は、[ツールの結果を絞り込む](result-filter_ja.md)を参照してください。

## 絞り込みの動作

- リネームしたツールは新しい名前でしか呼べません。新しい名前が別のツールの元の名前と同じ場合は、リネームした側が優先され、もう一方は隠れます。
- 絞り込みは authz より前に行われるため、authz と `/mcp/list?tools=true` はすべて公開名だけを見ます。OPA のポリシーも公開名で書いてください。
- 絞り込みで外したツールは、存在しないツールとまったく同じに振る舞います（`unknown tool`）。
- reverse（WebMCP）サーバーでは絞り込みはタブ由来のツールだけに適用されます。`create_pairing_code` はゲートウェイ自身が登録するツールなので、`include` に一致しなくても常にその名前で公開され、ペアリングは引き続き行えます。同様に `mcpServers.<name>.agents` の `<agent>__<skill>` ツールも絞り込み・リネームの対象になりません。絞り込みはサービス自身のツールだけに適用され、名前がたまたま `<agent>__` で始まるサービスのツールも対象になります。

## OpenAPI / Swagger のサーバーでの `exclude`

OpenAPI / Swagger のサーバーでは `tools.exclude` はもう一歩踏み込んで、カタログ構築の時点で適用されます。各 operation の `operationId` と、そこから導出した（小文字の）ツール名の両方に照合するので、`"deletePet"` でも `"deletepet"` でも書けます。`operationId` が無い operation は、ツール名の元になる `<method>_<path>` 形式の導出 ID（例: `get__pets_{id}`、これがそのままツール名になります）に照合します。一致した operation はツール化されません。`tools/list` にも `manifold openapi tools` にも生成物 `tools.file` にも現れず、`openapi diff` / `specRefresh` にはその変更を対応付けるツールが無くなります。spec 自体は変更しないため、除外した operation の変更も検出自体は引き続き行われます（下記参照）。`include` と `overrides` は従来どおりツール一覧を返す時点で適用されます。

- `tools.file` と併用する場合、`exclude` は `manifold openapi generate` の時点で適用され、ゲートウェイが起動時にファイルからカタログを再構築する際にも同じリストが適用されます。そのため `exclude` を変えるとコミット済みのファイルは stale になります（`generated tools are stale … (run "manifold openapi generate")`）。再生成してください。ただし、除外対象のツールがまだ載っているファイルは例外として扱います。たとえば 1.25.0 より前の `generate`（まだ `exclude` を適用していなかった）で生成したファイルや、パターンを追加した後に再生成していないファイルです。`exclude` を外して構築したカタログと一致すれば、ゲートウェイは起動し、除外対象のツールを外したうえで再生成を促す警告ログを出します。`manifold openapi generate --check` は従来どおり厳密に判定し、stale として報告します。
- 除外した operation に対して `openapi diff` や `specRefresh` が検出した破壊的変更は、引き続き報告され `--fail-on` / `rejectOn` の判定にも含まれます。対応するツールは無いため、`--by-tool` では `(spec-wide)` に入ります。
