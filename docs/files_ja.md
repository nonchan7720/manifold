# ファイル入力とバイナリレスポンス

[← ドキュメント一覧](../README_ja.md#ドキュメント) · [English](files.md)

ファイルを受け取るツールと、ファイルを返すツールの扱いをまとめます。ファイルの引数は、base64 の内容か、Manifold が呼び出し元に代わって取得する URL で渡します。バイナリのレスポンスは、外部ストレージへ保存してダウンロード URL（リソースリンク）として返せます。OpenAPI / Swagger のツールと、[A2A エージェント](a2a-agents_ja.md)の `files` 引数で共通の規則です。

## バイナリのフィールドとレスポンス

### ファイルの入力

リクエストボディの中の `format: binary` のプロパティは、単なる文字列ではなく、ファイル入力として公開します。

- **対象**: `multipart/form-data`・`application/x-www-form-urlencoded`・`application/json` のリクエストボディの中の、`format: binary` のプロパティです。Swagger 2 では、`type: file` の form パラメータと、`in: body` スキーマの中の `format: binary` のフィールドが対象です。ネストした object・配列・`$ref`・`allOf` の中も対象になります。
- **受け付ける値**: プロパティは、次のどちらかを受け付ける `oneOf` になります。
  - 文字列: base64 の内容、またはファイルを取得する URL
  - 入力元を明示するオブジェクト: `url` / `base64` / `text` / `content` のいずれか 1 つと、任意の `filename` / `contentType`
- **目印**: クライアントがファイル入力と判別できるよう、`_meta.manifold.file: true` が付きます。
- **JSON のリクエストボディ**: バイナリのフィールドの値を同じ方法（base64・URL・明示オブジェクト）で解決し、base64 にして上流 API へ送ります。

URL として指定できる範囲は、[`fileFetch`](#url-からのファイルの取得filefetch) で制御します。

### バイナリのレスポンス

成功レスポンスがバイナリ（`image/png` や `application/octet-stream` など）の operation は、`binaryResponse: true` になります。実行時のレスポンスはバイナリとして扱い、[`storage`](#バイナリの保存とリソースリンクstorage) を設定していれば、リソースリンクとして返します。

バイナリとして扱うのは、成功（2xx）で、かつ実際の `Content-Type` がテキスト系でないレスポンスだけです。`binaryResponse: true` のツールでも、エラーレスポンス・3xx・テキスト / JSON / XML / YAML（`+json` / `+xml` を含む）のボディは、そのまま返します。

`storage` を設定していないときは、画像と音声を MCP の `image` / `audio` の content で返します。それ以外のバイナリは、base64（URL セーフ）にして `text` で返します。A2A エージェントが返すファイルも、画像（SVG を含む）と音声は `image` / `audio` で返し、それ以外は、UTF-8 として読めればそのまま `text` で返します。

### JSON レスポンスの中のバイナリのフィールド

2xx の JSON レスポンスの中の `format: binary` のフィールドは、[`storage`](#バイナリの保存とリソースリンクstorage) を設定していればアップロードします。JSON の中の base64 の値をダウンロード URL に置き換え、アップロードしたフィールドごとにリソースリンクを結果に追加します。

- Swagger 2 では、`format: binary` または `type: file` のフィールドが対象です。
- ネストした object・配列の中も対象です。
- OpenAPI 3.1 の `contentMediaType` があれば、それを Content-Type に使います。
- とても大きなレスポンスのスキーマでは、探索の上限より先のフィールドは base64 のまま返ります（[とても大きな spec](openapi_ja.md#とても大きな-spec) を参照）。
- `storage` が未設定の場合や、値が `null`・base64 としてデコードできない場合は、JSON をそのまま返します。

### 生成されるツールの例

アップロード 1 つとダウンロード 1 つを持つ spec から生成した例です。

```yaml
tools:
  - name: uploadfile
    operation: POST /files
    description: Upload a file
    binaryResponse: false
    inputSchema:
      properties:
        file:
          _meta:
            manifold:
              file: true
              fileInputHint: 'Provide the file content as a base64-encoded string, or as a URL (e.g. a presigned URL) to download the file from. For explicit control, an object may be passed instead with one of these keys: {url:"..."} ...'
          description: File to upload
          oneOf:
            - description: Base64-encoded file content, or a URL (e.g. a presigned URL) to download the file from.
              type: string
            - description: Explicit file source; provide exactly one of url/base64/text/content.
              properties:
                base64: { type: string, description: Base64-encoded file content. }
                url: { type: string, description: URL to download the file content from. }
                text: { type: string, description: Raw (non-base64-encoded) text file content. }
                content: { type: string, description: Legacy auto-detected base64 or URL content. }
                filename: { type: string, description: Filename to use for the upload. }
                contentType: { type: string, description: MIME content type to use for the upload. }
              type: object
        label:
          _meta: {}
          description: ""
          type: string
      required:
        - file
      type: object
  - name: downloadfile
    operation: GET /files/{fileId}/content
    description: Download a file
    binaryResponse: true
    inputSchema:
      properties:
        fileId:
          description: ""
          type: string
      required:
        - fileId
      type: object
```

## URL からのファイルの取得（`fileFetch`）

OpenAPI/Swagger ツールのファイル入力フィールド（または A2A の `files[]`）に URL が渡された場合、Manifold が呼び出し元に代わってその URL からファイルをダウンロードします。SSRF 対策として、ダウンロードは 3 つの層で検査されます。

- **スキーム**: `allowLocal` を設定しない限り、`https://` だけを許可します。
- **接続先 IP**: 接続ごとに、DNS 解決後のアドレスで検査します。そのため、内部アドレスに解決されるホスト名も対象になります。
  - ループバック、リンクローカル（`169.254.169.254` などクラウドのメタデータエンドポイントを含む）、未指定アドレス、`0.0.0.0/8`、マルチキャスト、ブロードキャストは、**常に**拒否します。
  - プライベートレンジ（RFC 1918、`100.64.0.0/10`、`fc00::/7`）は、既定で拒否します。ただし、環境変数 `SKIP_SECURE_CLIENT=true` が設定されていれば許可します。Kubernetes 内では、署名付き URL がクラスタ内サービス（ClusterIP）を指すのが普通で、レンジを列挙するのは現実的でないため、公式 Docker イメージはこれを設定しています。
  - `deniedCIDRs` は、`SKIP_SECURE_CLIENT` に関係なく常に拒否します。
  - `HTTP_PROXY` / `HTTPS_PROXY` が適用される場合は、URL のホストをプロキシへ渡す前に同じ規則で検査します。ゲートウェイの DNS で解決できない名前（2 秒以内に応答が無い場合を含む）は通し、実際の接続先はプロキシが解決するので、内部のアドレスへの接続はプロキシ側でも拒否してください。
- **ホスト**: `allowedHosts`（許可リスト）と `deniedHosts`（拒否リスト）で検査します。検査は、リクエストの前と、リダイレクトの各ホップで行います。

`SKIP_SECURE_CLIENT` は、運用者が設定した上流 URL（OAuth の token/discovery エンドポイント）に対しては IP 検査をすべて外します。CIMD の `client_id` URL には影響せず、こちらはプライベートレンジの遮断を常に維持します。

| フィールド     | 型       | 説明                                                                                                                      |
| -------------- | -------- | ------------------------------------------------------------------------------------------------------------------------- |
| `allowLocal`   | bool     | ループバックを含む任意の IP への接続と `http://` を許可（ローカルスタック等でのテスト用。デフォルト: `false`）            |
| `allowedHosts` | []string | 許可するホストの許可リスト（ホスト名、または `host:port`）。空なら全ホスト許可（IP の検査は別途有効）                      |
| `deniedHosts`  | []string | 拒否するホストのリスト（ホスト名、または `host:port`）。`allowedHosts` の後、リダイレクトの各ホップでも検査                |
| `deniedCIDRs`  | []string | `SKIP_SECURE_CLIENT=true` でも接続してはならない CIDR（内部の管理用ネットワークなど）                                     |
| `maxSize`      | int64    | ダウンロード/base64/text コンテンツの最大バイト数。0 または未指定でデフォルト 524288000（500MiB）                         |

各フィールドは環境変数でも上書きできます（`FILEFETCH_MAXSIZE`, `FILEFETCH_ALLOWLOCAL`, `FILEFETCH_ALLOWEDHOSTS`, `FILEFETCH_DENIEDHOSTS`, `FILEFETCH_DENIEDCIDRS`）。

```yaml
fileFetch:
  allowLocal: false
  maxSize: 524288000 # 500MiB
  # allowedHosts:
  #   - example.com
  #   - files.example.com:8443
  # deniedHosts:
  #   - vault.internal
  # deniedCIDRs:
  #   - 10.100.0.0/16
```

## バイナリの保存とリソースリンク（`storage`）

OpenAPI/Swagger ツールのレスポンスに含まれるコンテンツ（画像・バイナリ等）を外部ストレージへ保存し、リソースリンク（ダウンロード URL）として返します。JSON レスポンス内の `format: binary` のフィールドもアップロードし、ダウンロード URL に置き換えます（[バイナリのフィールドとレスポンス](#バイナリのフィールドとレスポンス) 参照）。未設定の場合はストレージ保存を行いません。

| フィールド     | 型     | 説明                                                                         |
| -------------- | ------ | ---------------------------------------------------------------------------- |
| `type`         | string | ストレージ種別。現在は `s3` のみ対応                                          |
| `hostURL`      | string | ダウンロード URL のホスト。設定すると、リソースリンクはこのホストの Manifold の `/media/download/{id}` を指す。未設定のときは S3 の署名付き URL になる |
| `s3.bucket`    | string | S3 バケット名（`type: s3` の場合必須）                                        |
| `s3.keyPrefix` | string | S3 オブジェクトキーのプレフィックス（`type: s3` の場合必須）                  |

保存するオブジェクトには、コンテンツの型に応じた拡張子を付けます（例: `<uuid>.pdf`）。上流の API が `application/octet-stream` しか返さない場合は、実体のバイト列から型を判定します。拡張子はオブジェクトキー、ダウンロード URL、リソースリンクの name に現れるため、AI エージェントがダウンロードしたファイルを読むツールを正しく選べます。型を判定できないコンテンツには拡張子を付けません。以前のバージョンが保存したオブジェクト（拡張子なし）も、そのままダウンロードできます。

`/media/download/{id}` をブラウザで開くと、画像（PNG・JPEG・GIF・WebP・AVIF・BMP）・音声・動画・PDF・プレーンテキストはそのまま表示し、それ以外（HTML や SVG など）はダウンロードになります。上流の API が返したページのスクリプトを、ゲートウェイのオリジンで動かさないためです。

保存したファイルの中身をガードレールで検査するには、[`guardrail.files.enabled`](guardrails_ja.md) を `true` にしてください。

```yaml
storage:
  type: s3
  hostURL: https://manifold.example.com
  s3:
    bucket: my-bucket
    keyPrefix: manifold/media
```
