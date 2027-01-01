# 監査ログ（`audit`）

[← ドキュメント一覧](../README_ja.md#ドキュメント) · [English](audit-log.md)

`tools/call` と `resources/read`、[デバイスのイベント](device-tools_ja.md#イベント)ごとに、アプリケーションログとは別に JSON を 1 行書きます。複数の `identity` プロファイルでペアリングしたデバイスのイベントは、プロファイルごとに 1 行になります。ただし、デバイスのイベントには、[形の違うもの、上限を超えた分、書き込みが追いつかない分など、記録に残らないものがあります](device-tools_ja.md#イベント)。行が無くても、イベントが無かったとは限りません。

```yaml
audit:
  enabled: true
  output: /var/log/manifold/audit.jsonl   # stdout・stderr（デフォルト）・ファイルパス
  includeArguments: false                 # 引数には個人情報や秘密情報が含まれうる
```

記録は次のような形です。

```json
{"time":"2026-10-03T05:00:00Z","level":"INFO","msg":"audit","event":"tool_call","server":"petstore","service":"petstore","tool":"get_pet","outcome":"success","duration_ms":42,"user":"alice","groups":"dev","token":"9f86d081884c"}
```

- `event` は、`tools/call` なら `tool_call`、`resources/read` なら `resource_read` です。`resource_read` の記録には、`tool` の代わりに、読んだリソースの URI が `resource` として入ります（クエリとフラグメントの全体、userinfo、パスの中の別の URL は `REDACTED` に置き換えます）。パスのほかの部分はそのまま記録するので、バックエンドがパスに鍵を入れる場合は `redact.patterns` で伏せてください。
- `outcome` は `success`・`tool_error`（ツールがエラーの結果を返した）・`denied`（authz が拒否した）・`error`（存在しないツール、バックエンドの障害など）のいずれかです。後ろの 2 つでは `error` にメッセージが入ります。
- `user` / `groups` は `authz.headers.userID` / `userGroups` のヘッダーがあればその値です（authz が無効でも記録します）。`token` は呼び出し元の bearer トークンの SHA-256 の先頭 12 桁（16 進）で、トークン自体を残さずに呼び出しを突き合わせられます。
- `identity` は reverse（WebMCP）サーバーが呼び出しの振り分けに使った identityKey です（static ペアリングなら `static`、remote ペアリングなら解決したユーザー）。これらのエンドポイントは JWT を検証しないため `user` / `groups` / `token` は空になり、呼び出し元を示すのはこの項目だけです。
- [デバイスのイベント](device-tools_ja.md#イベント)は `event` が `device_event` で、`type`（イベントの種類）・`device`（deviceId）・`identity` が入ります。`at` は、アプリが送ったときだけ入ります。`outcome` などの呼び出しの項目はありません。イベントの `data` は、`includeArguments` が `true` のときだけ、引数と同じように伏せて記録します。そのときも、16 KiB を超える `data` は記録せず、代わりに `data_omitted_bytes` に大きさを残します。

## 秘密情報を伏せる（`audit.redact`）

記録を書く前に、記録する `arguments`・`resource`・`error` と、デバイスのイベントの `type`・`at`・`data` から秘密情報を `[REDACTED]` に置き換えます。外部は呼ばず、プロセス内で処理します。

- **キー名**: キー名が `password`・`passwd`・`secret`・`token`・`apikey`・`authorization`・`cookie`・`privatekey`・`credential`・`credentials` のいずれかで終わる引数（イベントの `data` も同じ）の値を、階層を問わず伏せます。大文字小文字と `-`・`_`・`.` は無視します（`githubToken`・`client_secret`・`X-Api-Key` は一致し、`max_tokens` は一致しません）。`redact.keys` でこの一覧に名前を足せます。
- **パターン**: `redact.patterns` は正規表現（Go の RE2）で、文字列の引数の値・リソースの URI・エラーメッセージ・イベントの `type`・`at`・`data` の中の一致した部分を伏せます。
- **保存したファイルの URL**: [`storage`](files_ja.md#バイナリの保存とリソースリンクstorage) に保存したファイルのダウンロード URL と署名付き URL は、引数の値だけでなくキー名の中でも、ファイルの ID を `REDACTED` に置き換えます。ID を知っていれば、認証なしでファイルを取得できるためです。設定では無効にできません。`redact.patterns` は、ID を置き換える前の値に当てます。署名付き URL の見分け方と、置き換えない ID については、[トレースとログに記録する URL](observability_ja.md#トレースとログに記録する-url)を参照してください。

```yaml
audit:
  enabled: true
  includeArguments: true
  redact:
    keys: [ssn, cardNumber]
    patterns:
      - '[\w.+-]+@[\w-]+\.[\w.]+'  # メールアドレス
      - 'AKIA[0-9A-Z]{16}'            # AWS のアクセスキー ID
```

## 設定リファレンス

| フィールド         | 型     | 説明 |
| ------------------ | ------ | ---- |
| `enabled`          | bool   | `tools/call` と `resources/read`、デバイスのイベントごとに JSON を書く（[監査ログ](#監査ログaudit) 参照） |
| `output`           | string | `stdout`・`stderr`（デフォルト）・ファイルパス（追記） |
| `includeArguments` | bool   | 呼び出しの引数と、デバイスのイベントの `data` も記録する（デフォルト: `false`）。`data` には通知の本文などの個人情報が入りうる |
| `redact.keys`      | []string | 既定に加えて値を伏せる、引数とイベントの `data` のキー名（[秘密情報を伏せる](#秘密情報を伏せるauditredact) 参照） |
| `redact.patterns`  | []string | 文字列の引数の値、リソースの URI、エラーメッセージ、イベントの `type`・`at`・`data` から伏せる正規表現 |
