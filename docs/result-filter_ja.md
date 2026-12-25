# ツールの結果を絞り込む（`tools.resultFilter`）

[← ドキュメント一覧](../README_ja.md#ドキュメント) · [English](result-filter.md)

ツールの結果は、エージェントが必要とする量よりずっと大きいことがよくあります（一覧 API が全フィールドを返す、など）。`tools.resultFilter` を有効にすると、エージェントは呼び出しごとに [JMESPath](https://jmespath.org/) の式を渡して、結果のうち必要なフィールドだけを受け取れます。JMESPath は AWS CLI や Azure CLI の `--query` と同じ言語なので、エージェント（LLM）は説明なしで書けます。

```yaml
mcpServers:
  github:
    description: GitHub
    transport: http
    url: https://api.githubcopilot.com/mcp/
    tools:
      resultFilter:
        enabled: true
```

## 動作の流れ

有効にしたサーバーでは、次のように動きます。

1. `tools/list` で、各ツールの input schema に文字列の引数 `_jmespath` が足されます。
2. エージェントが `tools/call` の引数に `_jmespath` を入れると、ゲートウェイはそれを取り除いてからバックエンドを呼びます（バックエンドには届きません）。
3. 結果に含まれる JSON に式を適用し、式の結果だけを返します。

```jsonc
// tools/call の params
{"name": "list_issues", "arguments": {"repo": "acme/app", "_jmespath": "items[].{number: number, title: title}"}}

// 結果の content[0].text
[{"number":12,"title":"Fix login"},{"number":15,"title":"Add docs"}]
```

## 式でできること

式でできるのは、返すフィールドを選ぶことです。条件で絞る構文と、位置・件数で絞る構文は、`features` でツールごとに有効にします。集計・並べ替え・変換などの関数（`length()`、`sort_by()` など）は使えません。

| できること | 式の例 | 使えるツール |
| ---------- | ------ | ------------ |
| フィールドを選ぶ | `items[].{id: id, title: title}`、`items[].labels[].name`、`user.login` | 対象の全ツール |
| 条件で絞る | ``items[?state=='open' && comments > `10`].title`` | `features.conditions` に挙げたツール |
| 位置・件数で絞る | `items[0]`、`items[:5]` | `features.indexing` に挙げたツール |

```yaml
mcpServers:
  github:
    # ...
    tools:
      resultFilter:
        enabled: true
        argument: _jmespath              # 式を渡す引数の名前（既定）
        include: ["list_*", "search_*", "get_*"]  # 対象のツール（既定は全ツール）
        exclude: ["get_file_contents"]
        features:
          conditions: ["list_*", "search_*"]  # 条件で絞る構文を使えるツール
          indexing: ["list_*"]                # 位置・件数で絞る構文を使えるツール
```

- `include` / `exclude` と `features` の値は `tools.include` / `exclude` と同じ glob で、**元のツール名**に照合します（`overrides` でリネームしていても元の名前）。
- `features.conditions` / `features.indexing` は、書かなければどのツールでも無効です。`["*"]` で対象の全ツールに有効になります。
- 足した引数の説明には、結果にどんなフィールドがあるかが分かる場合、その一覧が載ります（`Result fields: items[]{id, title, user{login}}, total.`）。エージェントは、どんなフィールドがあるかを知っていて初めて、必要なものだけを指定できます（下の[結果のフィールド一覧](#引数の説明に載る結果のフィールド一覧)を参照）。
- 説明には、そのツールで使える構文と使えない構文も載ります。エージェントは使えない構文を試さずに済みます。
- 説明は対象の全ツールの `tools/list` に載ります（フィールド一覧は 1 ツールあたり最大 1024 バイト）。結果が大きいツールだけを `include` すれば、`tools/list` を小さく保てます。

## 動きの詳細

- **適用する対象**: 結果の `structuredContent` と、JSON のオブジェクトか配列であるテキスト（`content` の `text`）。それぞれに同じ式を適用します。JSON でないテキスト・画像・リソースリンクはそのまま返ります（32 MiB を超えるテキストの扱いは、[評価の上限](#評価の上限)を参照）。式は `_jmespath` を付けずに呼んだときに見える JSON に対して書きます。OpenAPI のツールのレスポンスが `application/json` の配列の場合は `{"items": [...]}` に包まれているので、`items[...]` から始めます。`profile` パラメータが `application/json` のメディアタイプ（`application/hal+json; profile="application/json"`）も同じです。それ以外の JSON のメディアタイプ（`profile` の無い `application/hal+json` など）の配列は配列のまま返るので、`[...]` から始めます。
- **返し方**: 式の結果を、空白のない JSON のテキストで返します。バックエンドが `structuredContent` を返していた場合は `structuredContent` でも返します。オブジェクトはそのまま、配列やスカラーは `{"result": ...}` に包みます（`structuredContent` はオブジェクトでなければならないため）。キーの順序と数値の表記は元の JSON のままで、2^53 を超える整数の ID も桁を失いません。（MCP バックエンドの `structuredContent` は、`_jmespath` の有無によらず、ゲートウェイに届く時点で数値が 64 ビットの浮動小数点数に丸められています。バックエンドが同じ JSON をテキストでも返していれば、絞り込んだ結果の桁はテキストから取ります。`structuredContent` だけを返す場合は、丸められたままです。「同じ JSON」とは、テキストの全体と `structuredContent` が、数値を丸めれば同じ値になることです。丸めると同じになる整数だけが違う 2 つの文書を意図して返すバックエンドでは、`structuredContent` にテキスト側の値が入ります。）
- **式を渡さなければ**（空文字列・`null` も同じ）、今までどおり結果の全体が返ります。
- **式の誤り**: 構文エラー、そのツールで有効にしていない構文、関数の呼び出しは、バックエンドを呼ぶ前に `isError: true` の結果で返します（`invalid _jmespath: functions are not supported (length()): an expression can only select and filter at offset 0. The tool was not called.`）。呼び出しの後に失敗するのは、[評価の上限](#評価の上限)を超えたときだけです。このときバックエンドの呼び出し自体は完了しており、メッセージにもそう書かれます。
- **`null` になったとき**: 式が `null` を返すのは、たいてい最上位のキーの見当が外れているときです。結果の形を添えて返すので（`_jmespath returned null. The result is an object with keys: items, total.`）、エージェントは全体を取り直さずに式を直せます。識別子として書けないキーは、式に書く形（`"x-rate"`）で示します。結果を `structuredContent` でも返す場合は、同じ文を `hint` として添えます（`{"result": null, "hint": "..."}`）。
- **エラーの結果**（`isError: true`）は絞り込まず、そのまま返します。
- **`outputSchema`**: `include` / `exclude` で対象になったツールでは、`tools/list` から外します。式を渡した呼び出しの結果は式が選んだ形になり、ツールのスキーマには合わなくなります。TypeScript / Python の SDK は、広告された `outputSchema` に合わない `structuredContent` を拒否します。スキーマが伝えていたフィールドは、代わりに引数の説明に載せます（[結果のフィールド一覧](#引数の説明に載る結果のフィールド一覧)を参照）。`structuredContent` は今までどおり返します。あるツールの `outputSchema` を残したい場合は、そのツールを `exclude` で対象から外してください。

## 使える JMESPath の構文

- **フィールドの選択（常に使える）**: フィールド（`a.b`、`"x-rate"`）、射影（`items[*].id`、`by_id.*.name`）、平坦化（`items[].labels[]`）、複数選択（`{id: id, author: user.login}`、`[id, title]`）、パイプ（`|`）、リテラル（`'text'`、`` `1` ``）。
- **条件（`features.conditions`）**: `[?条件]` と、比較（`==` `!=` `<` `<=` `>` `>=`）・論理（`&&` `||` `!`）の演算子。AWS CLI が使う Python 版と同じく、大小比較は文字列どうしでも使えます（`items[?created_at >= '2024-01-01']`）。数値は丸めずに比べるので、2^53 を超える整数の ID も正しく比較できます。
- **位置・件数（`features.indexing`）**: 添字（`items[0]`、`items[-1]`）とスライス（`items[:5]`、`items[::2]`）。条件で絞った結果の先頭を取るには、パイプで区切ります（`items[?state=='open'] | [:5]`）。

## 評価の上限

式は呼び出し元が書く外部入力なので、評価には上限があります。

- **式の長さ**: 4096 バイトまでです。
- **作業量とメモリ**: 評価の作業量と、評価が作る値に使うメモリは、結果の大きさに比例した上限で打ち切ります。`[@,@][]` を `|` でつないで結果を倍々に増やす式や、要素ごとに新しいオブジェクトを何重にも作る式は、途中でエラーになります。
- **同時に走る絞り込み**: ゲートウェイ全体で、使うメモリの見積もりの合計が 512 MiB を超えないように、超える分は前の絞り込みが終わるまで待ちます。1 件の見積もりだけで 512 MiB を超える絞り込みは、ほかがすべて終わってから単独で実行します。そのときの見積もりは 512 MiB を超えます。待っている呼び出しが持っている結果そのものは、この合計に含みません。待つのは、大きな結果への絞り込みが重なったときです。目安として、数値だけの配列のように値の詰まった JSON なら 1 MiB ほど、ふつうの JSON なら数 MiB からです。
- **結果の大きさ**: 式の結果が元の JSON より 64 KiB を超えて大きくなる場合は、エラーにします。
- **入力の大きさ**: 32 MiB を超える JSON と、値が 2,097,152 個を超える JSON は、エラーにします。それほど大きな結果は絞り込めません。`_jmespath` を付けずに呼ぶか、リクエストを絞ってください。
- **32 MiB を超えるテキスト**: 全体を読みません。先頭 64 KiB の中に JSON の構文の誤りが見つかれば（`[INFO]` で始まるログなど）、ほかの JSON でないテキストと同じく、そのまま返します。それ以外の場合（値の途中で終わる場合も含めて、先頭 64 KiB がそこまで JSON として読める場合）は、32 MiB を超える JSON と同じくエラーにします。
- **切断**: 呼び出し元が切断したら、評価は途中でやめます。

## その他の注意点

- バックエンドのツールが `argument` と同じ名前の引数を持つ場合は、ゲートウェイの引数が優先されます（バックエンドの引数は呼び出し元から使えなくなり、警告ログが出ます）。`argument` を別の名前にするか、そのツールを `exclude` してください。`include` / `exclude` で対象から外したツールでは、同じ名前の引数もそのままバックエンドへ渡ります。
- ツールの input schema が引数の数を制限している場合（`maxProperties`）は、足した引数の分として、広告する上限を 1 増やします。バックエンドには `_jmespath` を除いた呼び出しが届き、バックエンド自身の上限が適用されます。
- 絞り込みはサーバー自身のツールだけが対象です。`mcpServers.<name>.agents` の `<agent>__<skill>` ツールと、reverse（WebMCP）サーバーの `create_pairing_code` は絞り込みません。
- MCP Apps の UI を持つツールには、`tools/list` で引数を足しません（結果を UI が描画に使うため）。それでも呼び出し元が `_jmespath` を送ってきた場合は絞り込みます（ツール自身が同じ名前の引数を持つ場合は、上と同じくゲートウェイの引数が優先されます）。`tools/call` からは、そのツールが UI を持つかがゲートウェイには分からないためです。同じ理由で、`outputSchema` も他の対象ツールと同じく外します。結果と `outputSchema` をそのまま残したい場合は、そのツールを `exclude` してください。
- 絞り込みは authz・ガードレール・監査ログより内側で行います。authz はツール名で判定するので式には左右されません。ガードレール（`post_call`）は絞り込み後の結果を検査し、監査ログ（`includeArguments`）には呼び出し元が送った式が残ります。`manifold openapi tools` と生成物（`tools.file`）に `_jmespath` は現れません（`tools/list` を返す時点で足すため）。
- 絞り込むのはゲートウェイです。バックエンドは今までどおり全体を返すので、減るのは呼び出し元へ返す量（エージェントのコンテキスト）で、バックエンドとの通信量ではありません。
- 複数レプリカで使う場合は、全レプリカを対応バージョンにしてから有効にしてください。未対応のレプリカは `_jmespath` をそのままバックエンドへ渡します。

## 引数の説明に載る結果のフィールド一覧

フィールドの一覧は、GraphQL のスキーマのように、エージェントに何を選べるかを伝えます。

```
Result fields: items[]{id, labels[]{name}, title, user{id, login}}, total.
```

- **表記**: `[]` は配列、`{}` はオブジェクトのフィールド、`...` は載せていないフィールドがあることを表します（`user{...}`）。結果そのものが配列のときは、`[]` から始まります（`[]{id, name}`）。名前は式に書く形で載せるので、識別子として書けない名前は引用符つきになります（`"x-rate"`）。並びは名前順です。上の一覧からは、たとえば `items[].{id: id, author: user.login}` と書けます。
- **何から作るか**: OpenAPI のサーバーでは、spec のレスポンス定義から作ります。JSON のボディを宣言している最も小さい `2xx` のステータスを読みます（個別のステータスが無ければ範囲指定の `2XX`。`application/json` を優先）。`application/json` の配列のボディは、ツールが返す `{"items": [...]}` に合わせて `items[]{...}` と載せます。それ以外のツール（MCP バックエンド、WebMCP のタブ）では、バックエンドが広告する `outputSchema` から作ります（ゲートウェイは、`tools/list` から外す前にこれを読みます）。どちらも無いツールには一覧を載せません。その場合も、式の結果が `null` になれば結果の形が返ります。
- **スキーマの読み方**: `$ref` をたどり、`allOf` / `anyOf` / `oneOf` の枝はまとめて載せます。自分自身へ戻る参照は、そこで止めます（`parent{...}`）。`writeOnly` のプロパティは載せません。`outputSchema` では、同じ文書の中を指す `$ref`（`#/$defs/...`）だけをたどります。
- **上限**: 一覧は 1 ツールあたり最大 1024 バイトです。浅い階層を先に載せ、収まらない階層は、収まる分だけ載せて残りを `...` と省きます（`items[]{id, title, ...}`）。64 バイトを超える名前は載せません。読む深さは 6 階層までです。
- 一覧はスキーマから作るもので、実際のレスポンスから作るものではありません。バックエンドが違う形を返した場合は、上の `null` の手がかりに実際の形が出ます。
- 一覧は `manifold openapi tools` と生成物（`tools.file`）には出ません。`tools/list` を返す時点で足し、spec の再取得ではツールと一緒に更新されます。

## 設定リファレンス

`mcpServers.<name>.tools.resultFilter` のフィールドは次のとおりです。

| フィールド                         | 型       | 説明 |
| ---------------------------------- | -------- | ---- |
| `resultFilter.enabled`             | bool     | 対象のツールの input schema に式の引数を足し、渡された式を結果に適用する（デフォルト: `false`） |
| `resultFilter.argument`            | string   | 式を渡す引数の名前（デフォルト: `_jmespath`）。英数字・`_`・`-`・`.` の 1〜64 文字 |
| `resultFilter.include`             | []string | 対象にするツールの glob。元のツール名に照合する（デフォルト: 全ツール） |
| `resultFilter.exclude`             | []string | 対象から外すツールの glob。`include` より優先する |
| `resultFilter.features.conditions` | []string | 条件で絞る構文（`[?...]`）を使えるツールの glob（デフォルト: なし。`["*"]` で対象の全ツール） |
| `resultFilter.features.indexing`   | []string | 位置・件数で絞る構文（`[0]`、`[:5]`）を使えるツールの glob（デフォルト: なし） |
