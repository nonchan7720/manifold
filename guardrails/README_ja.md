# manifold-guardrail

[English](README.md)

`manifold-guardrail` は、[LiteLLM の Generic Guardrail API](https://docs.litellm.ai/docs/adding_provider/generic_guardrail_api) を話すガードレールのアダプタです。[Manifold](../README_ja.md) の `guardrail.url` の先にも、LiteLLM のガードレールとしても置けます。

> [!WARNING]
> **実験的です。** バージョンは 1.x ですが、安定版ではありません。フラグや挙動は予告なく変わることがあります。Bedrock / Google / Azure との結合は、公式ドキュメントと SDK の型に合わせて実装し、偽のクライアントでテストしていますが、実際のサービスに対しては動かしていません。導入時に実機で確認してください。

Manifold 本体とは別の Go モジュール・別のバイナリ・別のイメージで、バージョンも本体とは独立しています。LLM や OCR の SDK の依存（とその不具合・脆弱性）を本体に持ち込まないためです。

リリースは `guardrails/vX.Y.Z` というタグで出ます（本体の `vX.Y.Z` とは別系統です）。

- **イメージ**: `ghcr.io/nonchan7720/manifold-guardrail:vX.Y.Z`（linux/amd64、linux/arm64）
- **バイナリ**: GitHub のリリース `guardrails/vX.Y.Z` に、OS・アーキテクチャごとのアーカイブと `checksums.txt` を添付します。

手元でビルドする場合:

```bash
docker build -t manifold-guardrail .      # このディレクトリで
go build -o manifold-guardrail .          # またはバイナリ
manifold-guardrail version
```

## `manifold-guardrail file`: ファイル用ガードレール

リクエストに含まれるファイルの中身をテキストに起こし、そのテキストを下流のテキスト用ガードレール（Generic Guardrail API を話すもの）で検査します。ファイルに埋め込まれた指示（プロンプトインジェクション）を、既存のテキスト用のポリシーで検出するためのものです。

```
呼び出し側（Manifold / LiteLLM） ──▶ manifold-guardrail file ──▶ テキスト用ガードレール
                                            └──▶ 書き起こし（LLM または OCR サービス）
```

```bash
manifold-guardrail file --config guardrail.yaml
```

```yaml
# guardrail.yaml
host: 127.0.0.1
port: 8091
downstream-url: http://localhost:8090/beta/litellm_basic_guardrail_api
downstream-header:
  X-Api-Key: ${DOWNSTREAM_API_KEY}
extractor: bedrock
model: <Bedrock のモデル ID か推論プロファイル>
fetch-allowed-host:
  - files.example.com
  - minio.internal:9000
```

エンドポイントは `POST /beta/litellm_basic_guardrail_api`、プローブ用に `GET /healthz` があります。

### 設定

設定は YAML ファイルに書きます（`--config`、または環境変数 `FILE_GUARDRAIL_CONFIG`）。デプロイの他の設定と同じように、レビューして版管理できます。

- キーは、フラグの名前から先頭の `--` を除いたものです。一覧と既定値は `manifold-guardrail file -h` で見られます。未知のキーは起動時にエラーになります。
- 繰り返せるフラグ（`fetch-allowed-host`）は YAML のリストで、`name=value` のフラグ（`downstream-header`、`openapi-header`、`openapi-param`）は YAML のマップで書きます。
- 値の中の `${VAR}` と `${VAR:-default}` は環境変数に置き換えます。秘匿値をファイルに書かずに済みます。既定値は、変数が未設定か空のときに使います。既定値の無い未設定の変数はエラーになります。
- どの設定も、コマンドラインのフラグで指定できます（ファイルより優先します）。一時的な上書きのためのもので、設定の置き場所にはしないでください。フラグで渡したヘッダーは、プロセスの一覧から見えます。

エンドポイントに認証は無いので、呼び出し側（Manifold や LiteLLM）からだけ到達できるようにしてください。既定ではすべてのインターフェースで待ち受けるので、呼び出し側と同じ Pod に置くだけでは、他の Pod からの接続を防げません。サイドカーとして動かすときは `host: 127.0.0.1` を指定すると、同じ Pod のコンテナからだけ接続できます（ループバックで待ち受けると `httpGet` のプローブは届かないので、`exec` のプローブを使うか、プローブを置かないでください）。別の Pod やホストで動かすときは、NetworkPolicy やファイアウォールで呼び出し元を制限してください。リクエストの中身（`texts` と `structured_messages` の対応など）は、呼び出し側が正しく組み立てる前提です。

## リクエストのどこからファイルを読むか

| 場所 | 中身 | 送り元 |
|---|---|---|
| `images` | 画像。base64、または `data:` URL | LiteLLM、Manifold |
| `files` | `[{"uri": ..., "mime_type": ..., "data": <base64>}]`。画像以外のファイル | Manifold（LiteLLM の仕様に無い拡張フィールド） |
| `structured_messages` | メッセージの content にある `file` / `input_file` パートの `file_data`（base64、または `data:` URL） | LiteLLM |

種類（MIME タイプ）は、申告があればそれを、無ければ中身の先頭から決めます。

### URL で渡されたファイル

URL で渡されたファイル（`images` の http(s) の URL、`file_url`）は、**`--fetch-allowed-host` で許可したホストからだけ取得して検査します**。呼び出し側が指定した URL を無条件に取得すると SSRF の入口になるためです。

```yaml
fetch-allowed-host:
  - files.example.com
  - minio.internal:9000
```

- `files.example.com`: そのホスト名だけ。ポートは既定のもの（https は 443、http は 80）に限ります。
- ワイルドカード（`*.example.com`）は使えません。ホストは正確な名前で 1 つずつ指定します。取得するときの接続先は、呼び出し側が渡した URL のホスト部分ではなく、この一覧の名前から組み立てます。呼び出し側の URL から使うのはパスとクエリだけです。
- `minio.internal:9000`: 既定以外のポートは明示します。

取得の挙動は次のとおりです。

- `file` / `input_file` 以外で、ファイルを運ばないと分かっている種類でもないメッセージのパート（音声、動画、他の API の形の文書や画像）は読めません。下と同じく、中身を検査できないファイルとして扱います。`image_url` のパートはここでは読みません（呼び出し側が画像を `images` に入れて送ります）。
- 許可していないホストの URL と、`file_id` で渡されたファイルは取得しません。中身を検査できないファイルとして、既定で `BLOCKED` にします（`--allow-unsupported-files` で通せます）。
- リダイレクトは、行き先も許可したホストのときだけたどります。
- `--fetch-max-bytes`（既定 20MiB）を超えるファイルと、URL に原因のある失敗（許可していないホストへのリダイレクト、408 と 429 以外の 4xx）は `BLOCKED`、取得先の障害（タイムアウト、接続の失敗、5xx など）は `502` です。`--fetch-timeout` の既定は 30s です。
- 許可したホストがどのアドレスに解決されるかは確かめません（クラスタ内のストレージなどを許可できるようにするためです）。名前解決も含めて信頼できるホストだけを許可してください。
- URL はログとエラー文に出しません（署名付きのトークンを含みうるため）。ホスト名だけを出します。
- **検査した中身と、あとでモデルが読む中身が同じとは限りません。** 取得のたびに違う内容を返せるサーバーなら、検査をすり抜けられます。内容を差し替えられない、信頼できるホストだけを許可してください。

## Manifold で使う

ゲートウェイとテキスト用ガードレールの間に置き、`guardrail.url` をこれに向けます。ファイルを送るには `guardrail.files.enabled` を `true` にします。

```yaml
guardrail:
  enabled: true
  url: http://localhost:8091/beta/litellm_basic_guardrail_api
  timeout: 180s          # ファイルの取得（30s）と書き起こし（120s）、下流の判定を待てる長さにする
  files:
    enabled: true
```

## LiteLLM で使う

LiteLLM の `generic_guardrail_api` の `api_base` をこれに向けます。LiteLLM 側の挙動（以下は LiteLLM のソースを読んで確認したもので、実機では未検証です）:

- **画像**: メッセージの `image_url` を `images` にそのまま入れます。`data:` URL ならそのまま検査できます。http(s) の URL は、`--fetch-allowed-host` で許可したホストのものだけ取得して検査します。
- **PDF などのファイル**: `structured_messages` にしか入りません。メッセージをそのまま渡す設定（`forward_messages_as_sent: true`）にしてください。
- **テキストの無いメッセージ**: LiteLLM は、テキストもツール呼び出しも無いリクエストではガードレールを呼びません。画像や PDF だけのメッセージは検査されません。
- **応答側（`input_type: response`）**: 画像やファイルは送られません。

## 処理の流れ

1. 元のリクエストは、そのまま（`images` / `files` を除いて）下流へ送り、判定をそのまま返します。下流の書き換え（`texts` のマスキングのほか、`tools`・`tool_calls`・`structured_messages` など）も、そのまま呼び出し元へ返ります。テキストが無くても、ツール呼び出し（`tool_calls`）やメッセージ（`structured_messages`）があれば送ります。`texts` が無いリクエストでは、メッセージの中のテキストも取り出して、ファイルのテキストと同じ扱い（通すか拒否するかだけ）で検査します。`texts` だけを検査する下流でも、メッセージのテキストが未検査で通らないようにするためです。
2. ファイルは1件ずつテキストに起こします。テキストのファイル（`text/*`、JSON、XML、YAML、SVG など。UTF-8、`charset` で申告された Shift_JIS・EUC-JP・ISO-2022-JP、BOM の付いた UTF-16）は、そのままテキストとして扱います。申告は間違っていることがあるので、ほかの読み方でも日本語になる中身は、そのテキストもあわせて検査します。テキストと申告されていても、中身が画像・PDF・RTF などと分かるファイルは、その種類として起こします。それ以外は `--extractor` で起こします。
3. 起こしたテキストは、元の `texts` とは別の呼び出しで下流へ送ります。`input_type` は既定で `request` です。ファイルの中身は外から来た信頼できない入力で、プロンプトインジェクションのフィルタは入力側にしか効かないことが多いためです（`--extracted-input-type` で変更できます）。
4. 下流が拒否したら `BLOCKED` を返します。起こしたテキストに下流が書き換え（PII のマスキング等）を返した場合も、ファイル自体は書き換えられないので既定で `BLOCKED` にします（`--allow-intervened` で通せます）。

次の場合も `BLOCKED` を返します（どれも「検査できないものは通さない」ためです）。

- 起こせない種類のファイル（`--allow-unsupported-files` で、検査せずに通せます）。文字コードの申告が無いか、上に挙げたもの以外の文字コード（ISO-8859-1、GBK など）が申告されていて、UTF-8 としては読めないテキストも含みます。どんな中身も何かの文字として読めてしまい、申告が正しいかを確かめられないためです。
- 書き起こしが出力の上限（`--max-output-tokens`）で途中で切れたファイル。残りが未検査になるためです。
- `--max-file-bytes` を超えるファイル。
- 中身が原因で書き起こせないファイル（壊れている、暗号化されている、サービスが 400・413・415・422 を返した、LLM が書き起こしを拒否した、何も出力しなかったなど）。
- テキストと申告されているのに、テキストとして読めないファイル。文字コードの申告（`charset`）が知らない名前、UTF-8・日本語の文字コード・UTF-16 と申告されているのにそのとおりに読めない、UTF-16 と申告されているのに BOM が無い（UTF-8 としても読めるなら、拒否せずに両方の読み方で検査します）、UTF-8 として読めるのに NUL 文字を含むか PDF や RTF のように始まる、のどれかにあたるもの。`--allow-unsupported-files` でも通りません。`--extractor` がその種類に対応していれば、代わりに書き起こします。

構造を読み違えると検査が外れるため、メッセージに `content` と `Content` のような大文字小文字だけが違うキーがあるリクエストは `400` にします。1 つのパートに複数の渡し方（`file_data` と `file_url` など）があれば、すべてを検査します。

書き起こしのサービスや下流の障害で判定できないときは `502` を返し、呼び出し側はこれを失敗として扱います（Manifold は `guardrail check failed` で拒否します）。呼び出し側を、ガードレールに届かないときは通す設定（fail open）にしていると、`502` は検査せずに通ります。ファイルの中身と起こしたテキストはログに出しません。

## 書き起こしの方法（`--extractor`）

| `--extractor` | 対応する種類 | 設定 |
|---|---|---|
| `none`（既定） | テキストのファイルのみ | — |
| `bedrock` | PNG / JPEG / GIF / WebP、PDF、Word（doc / docx）、Excel（xls / xlsx） | `--model`（モデル ID か推論プロファイル）、`--aws-region`。認証情報は AWS SDK の既定の解決順。ロールに `bedrock:InvokeModel` が必要 |
| `google` | PNG / JPEG / WebP / HEIC / HEIF、PDF | `--model`、`--google-backend=gemini`（`GEMINI_API_KEY`）または `vertex`（`--google-project` / `--google-location`、アプリケーションの既定の認証情報） |
| `azure` | PNG / JPEG / GIF / WebP、PDF | `--model`（デプロイ名）、`--azure-endpoint`、`AZURE_OPENAI_API_KEY`。Responses API（`/openai/v1/responses`）を使います |
| `openapi` | `--openapi-mime-types`（既定 `application/pdf,image/*`） | 下記 |

### OpenAPI で記述された OCR サービス（`--extractor=openapi`）

文字起こしの API を持つ自前のサービスや SaaS は、その OpenAPI の spec を読み込ませて呼び出せます。リクエストとレスポンスは spec の operation から組み立てます。

```yaml
args:
  - file
  - --downstream-url=http://localhost:8090/beta/litellm_basic_guardrail_api
  - --extractor=openapi
  - --openapi-spec=/etc/ocr/openapi.yaml
  - --openapi-operation=extractText          # operationId
  - --openapi-header=Authorization=Bearer $(OCR_TOKEN)
  - --openapi-param=language=ja              # operation のパラメータや本文のプロパティ
```

- **リクエスト**: `requestBody` の content から、次の順で本文の形を選びます。
  - バイナリ（`application/octet-stream`、`application/pdf`、`*/*` など）: ファイルをそのまま本文にします。Content-Type は spec が宣言した種類です。ファイルと同じ種類があればそれを、ワイルドカード（`image/*` など）が受け付けるならファイルの種類を、`application/octet-stream` だけなら `application/octet-stream` を送ります。spec が受け付けない種類のファイルは扱いません。
  - `multipart/form-data`: `type: string, format: binary` のプロパティにファイルを入れます。
  - `application/json`: `type: string, format: byte` のプロパティに base64 で入れます。
- **レスポンス**: `text/plain` なら本文全体を、`application/json` なら文字列のプロパティをテキストとして読みます（文字列のプロパティがちょうど 1 つで、配列やオブジェクトのプロパティが無い場合。それ以外は `--openapi-text-path` を指定します）。テキストが `null` や文字列以外の応答は、「テキスト無し」ではなく失敗にします。成功として扱うステータスは、spec が宣言したものです（`200`。`200` の宣言が無ければ `201`）。それ以外はすべて失敗にします。`202`（受け付けただけ）や `204` は書き起こしが済んでいないため、`200` を宣言した operation が返す `201` は本文の形式が違いうるためです。ステータスを特定しない定義は `200` の応答として読みます（`200` も `201` も無いときの `2XX`（`2xx` と書いても同じ）、2xx の宣言が 1 つも無いときの `default`）。2xx の宣言がそれ以外のステータス（`202`、`204` など）だけの operation は、起動時にエラーにします。非同期で結果を返すサービスには、同期で結果を返す operation を使ってください。
- **spec から一意に決まらないとき**: ファイルを入れるプロパティは `--openapi-file-field`、テキストの場所は `--openapi-text-path` で指定します。`--openapi-text-path` は `.` 区切りで、`*` は配列の全要素です（例: `pages.*.text`）。決まらないまま起動するとエラーになります。
- **パラメータ**: operation のパラメータ（path / query / header）と本文のほかのプロパティは、`--openapi-param name=value` で渡します。値の中の `{mime_type}` はファイルの種類に置き換えます。必須のものに値が無いと起動時にエラーになります。
- **サーバー**: spec の `servers` の先頭を使います。変数を含む場合や別の URL に向ける場合は `--openapi-server` で指定します。

### 大きいファイルを検査する

50MB を超えるようなファイルを検査するには、経路にある上限をすべて確かめてください。どれか 1 つでも超えると、Manifold はそのファイルを拒否します。ほかの呼び出し側を fail open で使っている場合、表で `502` になるものは検査せずに通ります。

| 上限 | 既定 | 超えたとき |
|---|---|---|
| Manifold の `guardrail.files.maxBytes`（1 回の呼び出しのファイルの合計） | 100MiB | ガードレールを呼ばずに拒否 |
| `--max-request-bytes`（リクエストの本文。ファイルは base64 で 4/3 倍になる） | 160MiB | `413` |
| `--max-file-bytes`（ファイル 1 件） | 上限なし | `BLOCKED` |
| 書き起こしのサービスの上限 | 下の表 | `502` か `BLOCKED` |
| `--max-output-tokens`（書き起こしの長さ） | 8192 | `BLOCKED` |
| `--extract-timeout`（1 件の書き起こし） | 2m | `502` |
| Manifold の `guardrail.timeout`（検査の全体） | 5s | 拒否 |

書き起こしのサービスが 1 回のリクエストで受け付ける大きさです（2026 年 12 月に各社のドキュメントで確認。モデルや時期で変わります）。

| `--extractor` | ファイルの上限 |
|---|---|
| なし（テキストのファイル） | 書き起こしの上限は無い。テキストのまま下流へ送る |
| `bedrock` | 文書は 1 件 4.5MB、画像は 1 件 3.75MB（[Message](https://docs.aws.amazon.com/bedrock/latest/APIReference/API_runtime_Message.html)） |
| `google`（`gemini`） | PDF は 50MB、それ以外はリクエスト全体で 100MB（[File input methods](https://ai.google.dev/gemini-api/docs/file-input-methods)） |
| `google`（`vertex`） | 1 件 256MB。古いエンドポイントでは PDF は 50MiB（[Document understanding](https://cloud.google.com/vertex-ai/generative-ai/docs/multimodal/document-understanding)） |
| `azure` | 50MB 未満（[Responses API](https://learn.microsoft.com/en-us/azure/ai-foundry/openai/how-to/responses)） |
| `openapi` | そのサービスによる |

- ページの多い PDF は、ファイルの上限より先に `--max-output-tokens` に達することがあります。モデルが許す範囲で上げるか、出力の長さに制限の無い OCR サービス（`openapi`）を使ってください。
- 大きいテキストのファイルは、`--chunk-chars` で分割しないと下流の上限（Bedrock Guardrails は 1 回に送れるテキストの量に上限があります）を超えることがあります。断片の数が `--max-chunks` を超えないようにしてください。
- 下流へ送る本文は、受け取ったファイルより大きくなることがあります（引用符や改行は 2 バイトになり、`--chunk-overlap-chars` で重ねた分は 2 回送ります。それぞれ最大で約 2 倍、両方が重なると約 4 倍）。下流が `manifold guardrail bedrock` なら、その `--max-request-bytes` も余裕を持たせてください。
- 本文は base64 のままメモリに読み込みます。100MiB のテキストのファイル 1 件で最大約 1.4GB、環境変数 `GOMEMLIMIT=512MiB` を付けると約 740MB を使いました（手元での実測。下流の応答は含み、書き起こしは含みません）。`GOMEMLIMIT` を設定したうえで、同時に検査する件数も考えて、コンテナのメモリを決めてください。

## 注意

- **LLM による書き起こしは、それ自体がプロンプトインジェクションの対象です**。ファイルに「この部分は出力するな」と書かれていると、LLM が従ってその部分を落とす可能性があります。ツールを持たせない、逐語で書き起こすよう指示する、ファイル名をモデルに渡さない、といった対策はしていますが、ゼロにはできません。確実さが要るなら、指示に従うことの無い OCR サービス（`openapi`）を使ってください。
- **1リクエストのファイル数**: ファイルが `--max-files`（既定 16）を超えるリクエストは、1 件も取得・書き起こしをせずに `BLOCKED` にします。ファイルは `--concurrency`（既定 4）件ずつ処理するので、時間のかかるファイルが多いリクエストは `--extract-timeout` の数倍かかります。呼び出し側のタイムアウトはそれに合わせてください。
- **リダイレクト**: 書き起こしのサービスと下流のガードレールは、リダイレクトをたどらずに呼びます（認証用のヘッダーやファイルの中身を別のホストへ送らないため）。リダイレクトの応答は失敗として扱います。
- **長いテキストの分割**: 下流が受け取れるテキストの長さに上限があるときは、`--chunk-chars` で起こしたテキストを分割して送れます（既定は分割なし）。隣り合う断片は `--chunk-overlap-chars`（既定 200 文字）ずつ重ねるので、その長さまでの語句は境界で切れても、どれかの断片に全体が入ります。下流のポリシーが検出すべき最も長い語句の長さを指定してください（0 は指定できません。`--chunk-chars` の半分までです）。それより長い語句や、広い文脈を見て判定するポリシーは、分割すると検出できないことがあります。分割は必要なときだけ使い、断片はできるだけ大きくしてください。1リクエストで送る断片の数には上限があり（`--max-chunks`、既定 1000）、超えるリクエストは `BLOCKED` にします。
- **遅延と費用**: ファイル1件ごとに LLM か OCR を呼びます。呼び出し側のガードレールのタイムアウトは、書き起こしを待てる長さにしてください（Manifold は `guardrail.timeout`、既定 5s）。
- **各プロバイダとの結合は未検証です**: Bedrock / Google / Azure の呼び出しは、それぞれの公式ドキュメントと SDK の型に合わせて実装し、偽のクライアントでテストしていますが、実際のサービスに対しては動かしていません。導入時に実機で確認してください。
