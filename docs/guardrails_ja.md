# ガードレール（`guardrail`）

[← ドキュメント一覧](../README_ja.md#ドキュメント) · [English](guardrails.md)

ガードレールは、authz と同じくゲートウェイを通る `tools/call` を検査します。引数はバックエンドへ送る前（`pre_call`）、結果のテキストは呼び出し元へ返す前（`post_call`）に検査します。`mode` に `resource_read` を指定すると、`resources/read` の結果も検査します。ガードレールの API には標準化された仕様が無いため、Manifold は [LiteLLM の Generic Guardrail API](https://docs.litellm.ai/docs/adding_provider/generic_guardrail_api) の形で呼び出します。LiteLLM 向けに作られたガードレールのサービスはそのまま使え、AWS Bedrock Guardrails は、[同梱のサイドカー](#aws-bedrock-guardrails-のサイドカーmanifold-guardrail-bedrock)を挟んで使います。

## 設定

```yaml
guardrail:
  enabled: true
  url: http://localhost:8090/beta/litellm_basic_guardrail_api
  headers:                    # 省略可。ガードレールの API キー等
    X-Api-Key: ${GUARDRAIL_API_KEY}
  timeout: 5s                 # 1回の呼び出しのタイムアウト（デフォルト 5s）
  mode: [pre_call, post_call] # デフォルトはこの2つ。resource_read は明示したときだけ
  files:                      # 省略可。結果に含まれるファイルも検査する
    enabled: true             # デフォルト false（ファイルは検査せずに通す）
    maxBytes: 104857600       # 1回の呼び出しで送るファイルの合計の上限（デフォルト 100MiB）
```

## 検査の流れ

Manifold は `{"texts": [...], "input_type": "request" | "response", ...}` を POST し、`additional_provider_specific_params` に `server`・`service`・`method`（`tools/call` または `resources/read`）と、`tools/call` では `tool`、`resources/read` では `uri` を渡します。

- **`pre_call`** は引数を1つの JSON テキストとして送ります。`GUARDRAIL_INTERVENED` なら、書き換えた引数（JSON のオブジェクトである必要があります）でバックエンドを呼びます。
- **`post_call`** は結果の `text` の Content、埋め込みリソース（`resource`）のテキスト、リソースリンク（`resource_link`）の `name`・`title`・`description` をすべて、続けて `structuredContent` があれば JSON として送ります。`GUARDRAIL_INTERVENED` なら書き換えたものを返します。画像・音声・埋め込みリソースの blob は、`files.enabled` が `true` のときだけ送ります（下記）。[`storage`](files_ja.md#バイナリの保存とリソースリンクstorage) に保存してリソースリンクで返すファイルも同じです。それ以外のリソースリンクの先は取得しません。呼び出し元がそれを `resources/read` で読むときに `resource_read` で検査します。リソースリンクの `uri`（署名付き URL などの秘匿値を含みうるため。`name` などに同じ値が入っている場合も含みます）と `_meta` は検査しません。`uri` と同じ `https://...` などの URL が説明の途中にあれば、スキームとホストだけを送ります。
- **`resource_read`** は `resources/read` の結果の各 content のテキストを送ります（`input_type` は `response`）。`GUARDRAIL_INTERVENED` なら書き換えたものを返します。blob の扱いは `post_call` と同じです。`mode` に明示したときだけ有効で、`mode` を省略したときの既定には含まれません。
- **`files`**: `files.enabled` が `true` なら、検査する結果に含まれるファイルもガードレールへ送ります。中身の無いファイル（`204` の応答を `storage` に保存したものなど）は送りません。画像（種類が `image/*` のもの、または中身から画像と判定できるもの）は Generic Guardrail API の `images`（base64）で、それ以外は `files`（`[{"uri": ..., "mime_type": ..., "data": <base64>}]`）で送ります。`files` は LiteLLM の仕様に無い Manifold の拡張フィールドなので、これを読まないガードレールはそのファイルを検査しません（未知のフィールドを拒否するガードレールでは呼び出しが失敗し、fail closed になります）。ガードレールはファイルを書き換えられないので、判定は通すか `BLOCKED` かだけです。ファイルを止めたいときは `BLOCKED` を返してください。テキストも送った検査では、テキストを書き換えたうえで `files` も理由に含めて `GUARDRAIL_INTERVENED` を返しても、ファイルは止まりません。ガードレールが画像の書き換え（`GUARDRAIL_INTERVENED` で元と異なる `images`。空の配列を含む）を返した場合と、ファイルを送った検査にテキストを変えずに `GUARDRAIL_INTERVENED` を返した場合（ファイルが画像だけで、それをそのまま返したときを除く）は、元のファイルを通さずに `blocked by guardrail: the guardrail would rewrite a file, which cannot be rewritten` で拒否します。ファイルの合計が `files.maxBytes` を超える結果は検査できないため、ガードレールを呼ばずに `blocked by guardrail: files exceed the size limit of the guardrail check` で拒否します。 `storage` を設定していないとき、spec がバイナリと宣言した OpenAPI / Swagger の応答（PDF など）は base64 のテキストで返します。これは `files` だけで送り、同じ中身の base64 は `texts` に入れません。A2A エージェントのファイルと、spec に宣言の無いバイナリのうち base64 で返すものは、`files` に加えて、読める部分を `texts` でも送ります（`files.enabled` が `false` でも `texts` では送ります）。ガードレールがそのテキストを書き換えたときは、base64 の代わりに、書き換えたテキストを返します。UTF-8 として読めても種類がテキストでないもの（ASCII だけの PDF や RTF など）は、`texts` と `files` の両方で送ります。`storage` に保存したファイルは、保存した後に検査します。`uri` にはダウンロード URL ではなく保存した ID を送ります。拒否した場合、ダウンロード URL は呼び出し元に返しませんが、保存したオブジェクトは残ります。バケットのライフサイクルルールで消してください。
- **`BLOCKED`** は `blocked by guardrail: <blocked_reason>` で呼び出しを拒否します。`pre_call` ではバックエンドを呼びません。
- **fail closed**: ガードレールの呼び出しの失敗・200 以外・不正な応答は、`guardrail check failed` で呼び出しを拒否します。理由は呼び出し元に返さず、ログに出します。別のホスト（別のポート、`https` から `http` を含む）へのリダイレクトもたどらず、同じ扱いにします。`url` には最終的な宛先を書いてください。

ガードレールは同期的に呼ぶため、その応答時間がそのまま `tools/call`（と `resources/read`）の遅延に加わります。必要な側だけに `mode` で絞ってください。ガードレールは authz の内側で動き（拒否された呼び出しは送りません）、reverse（WebMCP）を含む全サーバーに掛かります。監査ログには、呼び出し元が送ったままの引数が（[`audit.redact`](audit-log_ja.md#秘密情報を伏せるauditredact) で伏せた上で）記録されます。

## AWS Bedrock Guardrails のサイドカー（`manifold guardrail bedrock`）

`manifold guardrail bedrock` は Generic Guardrail API を受け、Bedrock の `ApplyGuardrail` に変換します。ゲートウェイの隣で（同じイメージで）動かし、`guardrail.url` をこれに向けます。Manifold の設定ファイルは不要です。AWS の認証情報とリージョンは AWS SDK の既定の解決順（環境変数・共有設定・IRSA 等）で取得し、ロールにはそのガードレールへの `bedrock:ApplyGuardrail` が必要です。

```yaml
# Kubernetes: ゲートウェイの Pod にサイドカーとして追加する
- name: guardrail
  image: ghcr.io/nonchan7720/manifold:latest
  command: ["manifold", "guardrail", "bedrock", "--port", "8090"]
  env:
    - {name: BEDROCK_GUARDRAIL_ID, value: abc123xyz}   # または --guardrail-id
    - {name: BEDROCK_GUARDRAIL_VERSION, value: "1"}    # または --guardrail-version（DRAFT 等）
    - {name: AWS_REGION, value: ap-northeast-1}        # または --region
```

テキストは1件ずつ `ApplyGuardrail` に送るので（`input_type: request` は source `INPUT`、`response` は `OUTPUT`）、応答の `texts` はリクエストと 1 対 1 で対応します。機密情報フィルタが `ANONYMIZE` したテキストはマスキングして返し（`GUARDRAIL_INTERVENED`）、いずれかのポリシーが `BLOCKED` した場合（または Bedrock が書き換え後のテキストを返さずに介入した場合）は、リクエスト全体を Bedrock の `actionReason` 付きで `BLOCKED` にします。Bedrock のエラーは `502` を返し、ゲートウェイは `guardrail check failed` として扱います。`GET /healthz` はプローブ用に `200` を返します。

受け付けるリクエストは 1 件 160MiB までです（`--max-request-bytes`。超えると `413`）。ファイルは検査しなくても本文に含まれるので、`files.maxBytes` を上げるときは、その 4/3 倍に、一緒に送るテキストなどの分を足した大きさより大きくしてください。

このサイドカーが検査するのは `texts` だけです。`images` と `files` はまだ見ないので、`files.enabled` を `true` にしても、サイドカー経由ではファイルは検査されずに通ります。ファイルを検査するには、手前に[ファイル用ガードレール](#ファイル用ガードレールmanifold-guardrail-file)を置いてください。

## ファイル用ガードレール（`manifold-guardrail file`）

結果に含まれるファイル（`guardrail.files.enabled` で送られる `images` / `files`）の中身を検査するには、[`manifold-guardrail file`](../guardrails/README_ja.md) をゲートウェイとテキスト用ガードレールの間に置きます。ファイルをテキストに起こし（LLM、または OpenAPI で記述された OCR サービス）、そのテキストを下流のテキスト用ガードレールで検査するので、ファイルに埋め込まれた指示（プロンプトインジェクション）を既存のテキスト用のポリシーで検出できます。

```
Manifold ──▶ manifold-guardrail file ──▶ テキスト用ガードレール（guardrail bedrock など）
                      └──▶ 書き起こし（LLM または OCR サービス）
```

```yaml
guardrail:
  enabled: true
  url: http://localhost:8091/beta/litellm_basic_guardrail_api
  timeout: 180s          # ファイルの取得（30s）と書き起こし（120s）、下流の判定を待てる長さにする
  files:
    enabled: true
```

50MB を超えるようなファイルを検査するときは、書き起こしのサービスの上限（Bedrock は 1 件 4.5MB など）やタイムアウトも合わせて見直してください。[大きいファイルを検査する](../guardrails/README_ja.md#大きいファイルを検査する)にまとめています。

`manifold-guardrail` は Manifold 本体とは別の Go モジュール（[`guardrails/`](../guardrails)）で、別のバイナリ・別のイメージです。LLM や OCR の SDK の依存を本体に持ち込まないために分けており、バージョンも本体とは独立しています（現在は実験的。バージョンは 1.x ですが、安定版ではありません）。LiteLLM のガードレールとしても単体で使えます。書き起こしの方法、フラグ、注意点は [`guardrails/README_ja.md`](../guardrails/README_ja.md) を参照してください。

## 設定リファレンス

| フィールド | 型                | 説明 |
| --------- | ----------------- | ---- |
| `enabled` | bool              | すべての `tools/call` をガードレールで検査する（[ガードレール](#ガードレールguardrail) 参照） |
| `url`     | string            | Generic Guardrail API のエンドポイント（有効時は**必須**。絶対 http(s) URL） |
| `headers` | map[string]string | ガードレールへのリクエストに付けるヘッダー |
| `timeout` | duration          | ガードレールの1回の呼び出しのタイムアウト（デフォルト `5s`） |
| `mode`    | []string          | `pre_call`・`post_call`・`resource_read` の組み合わせ（デフォルト: `pre_call` と `post_call`） |
| `files.enabled`  | bool       | 検査する結果に含まれるファイル（画像・音声・リソースの blob・`storage` に保存したファイル）もガードレールへ送る（デフォルト: `false`） |
| `files.maxBytes` | int        | 1回の呼び出しで送るファイルの合計バイト数の上限。超えた呼び出しは拒否する（デフォルト: `104857600`（100MiB）） |
