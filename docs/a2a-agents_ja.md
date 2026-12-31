# A2A エージェント

[← ドキュメント一覧](../README_ja.md#ドキュメント) · [English](a2a-agents.md)

## A2A エージェントへの接続

[A2A（Agent2Agent）](https://a2a-protocol.org/)エージェントを Manifold 経由で公開します。`agents` の各エントリは `mcpServers` と同じく `/mcp/<name>` で提供されます（[`agents.<name>`](#agentsname) 参照）。

```yaml
agents:
  translator:
    url: https://translator.example.com   # Agent Card は <url>/.well-known/agent-card.json から取得
    description: |
      翻訳エージェント。呼び出し元のセッション ID を必ず sessionId に渡すこと。
      _meta.a2a.state が input-required のときは、同じ sessionId と返ってきた taskId で続きを送ること。
    skills: [translate, summarize]        # 任意: このスキルだけをこの順で公開
    timeout: 30s                          # 任意: message/send 1 回のタイムアウト（既定 60s）
    oauth2:
      clientID: ${TRANSLATOR_CLIENT_ID}
      clientSecret: ${TRANSLATOR_CLIENT_SECRET}
      authURL: https://auth.example.com/authorize
      tokenURL: https://auth.example.com/token
```

### Agent Card とスキル

- Manifold は `url`（と `agentCardPath`。既定 `/.well-known/agent-card.json`）から **Agent Card**（v0.3・v1.0 の両形式）を取得し、メッセージは Card に書かれたエンドポイントへ送ります。`url` 自体をメッセージの送信先には使いません。`url` に `/` 以外のパスがあり（`https://example.com/agents/translator` など）、`agentCardPath` を設定していないときは、`url` を Card そのものの URL とみなし、`/.well-known/agent-card.json` を付けずに取得します。そのパスの下の Card を取得するには、`agentCardPath: /.well-known/agent-card.json` を明示してください。Card は起動時に取得を試み（失敗しても警告ログのみ）、必要なら最初のリクエストで取り直し、以降はプロセスが終了するまでキャッシュします。
- `url` が `https://` で、Card に使える `https://` のエンドポイントが無い（`http://` だけか、`https://` のものが対応していない種類やバージョン）場合、メッセージは送りますが、`headers`・`authValue`・呼び出し元のトークンは付けず、警告ログを出します（資格情報を平文で流さないため）。使える `https://` のエンドポイントもあれば、そちらを使います。TLS を終端するプロキシの後ろのエージェントは、Card に外向きの `https://` の URL を書いてください。平文でよい場合は、`url` を `http://` にします。
- 公開対象の **スキル**（`skills` を設定しない限り Card の全スキル）が 1 つずつ MCP ツールになり、ツール名はスキル ID です。ツールの description は `description`（呼び出し元エージェントへの指示文）の後に、Card のスキル名・説明・タグ・例が続きます。スキル名はツールの `title` にもなります。`/mcp/list?tools=true` はスキルの一覧を返し、各スキルの `summary` はスキルの `name`、`description` はスキルの `description` です（[カタログのツールの summary](mcp-backends_ja.md#カタログのツールの-summary) 参照）。
- `skills` は、Agent Card のスキルのうちツールにするものを絞ります。列挙したスキル ID だけを列挙した順に公開し、Card にない ID は警告ログを出して読み飛ばします（起動には影響しません）。`skills` を省略すると Card の全スキルを公開します。公開していないスキルは呼び出せません。`tools/call` は、Card にないスキルと同じ `unknown skill` エラーを返します。

### スキルの呼び出し

- `tools/call` の引数: `sessionId`（**必須**。呼び出し元エージェントのセッション ID で、A2A の `contextId` として転送）、`taskId`（任意。`input-required` の続きなどタスクを継続するとき）、および `message`（テキスト）・`data`（JSON オブジェクト。data パートとして送信）・`files`（各要素は OpenAPI のファイル入力と同じ書き方 — base64 文字列 / URL、または `{url|base64|text, filename, contentType}`。[バイナリのフィールドとレスポンス](files_ja.md#バイナリのフィールドとレスポンス) 参照）のうち 1 つ以上。message のテキストはそのまま送られ、選ばれたスキル ID はメッセージの `metadata.skillId` に入れます（A2A にはリクエスト単位でスキルを指定するフィールドがないため）。
- 結果: text・data パートはテキスト content になり（data パートは `structuredContent` にも入ります。常に JSON オブジェクトで、オブジェクト 1 つならそのまま、配列または複数なら `{"items": [...]}`、スカラー 1 つならテキストのみ）、ファイル URL はリソースリンク、ファイルのバイト列は OpenAPI のバイナリレスポンスと同じ扱い（[`storage`](files_ja.md#バイナリの保存とリソースリンクstorage) 設定時はアップロードしてリソースリンク、未設定ならインライン）になります。`_meta.a2a` には `protocolVersion`・`contextId`・`taskId`・`state`（`completed`、`input-required` など）・`messageId`・`artifacts` の一覧が入ります。タスクが `failed` / `rejected` のときは `isError` の結果になります。

### 認証・認可と制限

- 認証（`authValue` / `oauth2` / `tokenExchange`）、`headers`、[ツール認可](authorization_ja.md)は `mcpServers` と同様に動作します。ポリシーへの入力は `server=<name>`、`service=<service.code、既定は name>`、`tool=<スキル ID>` です。
- ストリーミング（`message/stream`）、タスクのポーリング、push 通知は使いません。すべての呼び出しはブロッキングの `message/send` です。

## サービスにエージェントをぶら下げる

サービスに属するエージェントをそのサービスの利用者へ渡したいときは、その `mcpServers` エントリの `agents` に書きます（`reverse` 以外のどのトランスポートでも、OpenAPI モードでも可）。サービスはこれまでどおり `/mcp/<name>` で提供され、設定も変わりません。`tools/list` は、サービス自身のツールに**各エージェントの公開スキルごとに 1 つのツール**を加えたものを返します。

```yaml
mcpServers:
  billing:                       # これまでどおり設定するサービス
    transport: http
    url: https://billing.example.com/mcp
    description: 請求サービス
    agents:                      # このサービスにぶら下げる A2A エージェント
      translator:
        url: https://translator.example.com
        description: 翻訳に使う。
        skills: [translate]      # 任意
        timeout: 30s
      reviewer:
        url: https://reviewer.example.com
        description: レビューに使う。
```

- ツール名は `<agent>__<skill>`（アンダースコア 2 つ）で、例は `translator__translate` です。この名前への `tools/call` は、トップレベルの `agents` のスキルツールと同じく、そのエージェントのスキルへの `message/send` になります。`sessionId`・`taskId`・`message` / `data` / `files` や結果の形式も上記と同じです。
- 並び順は、サービス自身のツールが先、続いてエージェントが名前順、各エージェントのスキルは Card の順（`skills` を設定した場合はその順）です。`/mcp/list?tools=true` も同じ一覧を返します。ぶら下げたエージェントの `<agent>__` で始まらない名前の `tools/call` は、これまでどおりサービスへ渡ります。
- 名前の衝突: ぶら下げたエージェントのツール名がサービス自身のツールと同じ場合（例: サービスに `translator__translate` というツールがあり、エージェント `translator` に `translate` スキルがある）、サービスのツールが優先されます。一覧には 1 つだけ載り、`tools/call` はサービスへ届き、エージェントの衝突したスキルは警告ログを出して一覧から外れます。解消するにはエージェントの名前を変えてください。
- Agent Card を取得できないエージェントは、エラーログを出して `tools/list`（と `/mcp/list?tools=true`）から除外されます。サービス自身のツールと他のエージェントのツールは返り、Card は次のリクエストで取り直します。
- これらのエージェントでは `oauth2` は使えません。OAuth のフローはサーバー単位で、RoundTripper が転送するのは呼び出し元のサーバー単位の上流トークンなので、エージェント個別の `oauth2` クライアント設定は黙って無視されてしまうためです。`authValue`・`tokenExchange`・`headers` を使うか、トップレベルの `agents` に書いてください。理由の詳細は[設計ドキュメント](design/service-agents_ja.md)を参照してください。
- `transport: reverse` では使えません（reverse のサーバーはユーザーごとに reverse ゲートウェイが解決します）。
- [ツール認可](authorization_ja.md)には、サーバー名・そのサービスコード・組み立てたツール名（`server=<サーバー>`、`service=<サーバーの service.code>`、`tool=<agent>__<skill>`）が渡ります。そのため同じポリシーがサービス自身のツールとエージェントのスキルの両方に適用され、`tools/list` もそれに従って絞り込まれます。

## 設定リファレンス

### `agents.<name>`

A2A エージェント（[A2A エージェントへの接続](#a2a-エージェントへの接続) 参照）。名前は `mcpServers` と同じ名前空間で、文字種の制限も同じです。両方で同じ名前を使うと設定エラーになります。

| フィールド      | 型                | 説明                                                       |
| --------------- | ----------------- | ---------------------------------------------------------- |
| `description`   | string            | 呼び出し元エージェントへの指示文（**必須**）。各スキルのツール description の先頭に付き、`/mcp/list` でも返される |
| `service.code`  | string            | サービスコード。[`mcpServers.<name>`](configuration_ja.md#mcpserversname) と同じ（既定: エージェント名） |
| `service.name`  | string            | サービスの表示名。[`mcpServers.<name>`](configuration_ja.md#mcpserversname) と同じ（既定: サービスコード） |
| `url`           | string            | Agent Card を取得するベース URL（**必須**）。メッセージは Card に書かれたエンドポイントへ送られる |
| `agentCardPath` | string            | `url` からの Agent Card のパス（既定 `/.well-known/agent-card.json`。`url` に `/` 以外のパスがあるときは、既定では何も付けず、`url` をそのまま取得する） |
| `headers`       | map[string]string | Agent Card 取得とメッセージ送信に追加するヘッダー          |
| `authValue`     | object            | 静的認証設定（`header`, `prefix`, `value`）                |
| `oauth2`        | object            | OAuth 2.0 設定（[`mcpServers.<name>.oauth2`](authentication_ja.md#oauth-20oauth2) と同じ）。呼び出し元のトークンを付けるのはメッセージ送信のみで、Agent Card は `headers` / `authValue` だけで取得する |
| `tokenExchange` | object            | Token Exchange 設定（[`mcpServers.<name>.tokenExchange`](authentication_ja.md#api-キーの-token-exchangetokenexchange) と同じ） |
| `skills`        | []string          | ツールとして公開する Agent Card のスキル ID。この順で公開し、Card にない ID は警告ログを出して読み飛ばす。省略すると全スキルを公開 |
| `timeout`       | duration          | `message/send` 1 回のタイムアウト（既定 `60s`）            |

`authValue` / `oauth2` / `tokenExchange` は排他で、同時に 1 つだけ設定できます。

### `mcpServers.<name>.agents.<agent>`

サービスにぶら下げる A2A エージェント（[サービスにエージェントをぶら下げる](#サービスにエージェントをぶら下げる) 参照）。`<agent>` はサーバー名と同じ文字種（英数字・`_`・`-`）で、ツール名（`<agent>__<skill>`）でエージェントとスキルを区切る `__` を含められません。エージェント名はサービスごとに独立しているため、別のサービスと重複しても、トップレベルの名前と同じでも構いません。

| フィールド      | 型                | 説明                                                       |
| --------------- | ----------------- | ---------------------------------------------------------- |
| `description`   | string            | 呼び出し元エージェントへの指示文（**必須**）。`tools/list` で各スキルのツール description の先頭に付く。`/mcp/list` では返されない（そこに載るのはサービスで、説明はサービス自身の `description`） |
| `url`           | string            | Agent Card を取得するベース URL（**必須**）。メッセージは Card に書かれたエンドポイントへ送られる |
| `agentCardPath` | string            | `url` からの Agent Card のパス（既定 `/.well-known/agent-card.json`。`url` に `/` 以外のパスがあるときは、既定では何も付けず、`url` をそのまま取得する） |
| `headers`       | map[string]string | Agent Card 取得とメッセージ送信に追加するヘッダー          |
| `authValue`     | object            | 静的認証設定（`header`, `prefix`, `value`）                |
| `tokenExchange` | object            | Token Exchange 設定（[`mcpServers.<name>.tokenExchange`](authentication_ja.md#api-キーの-token-exchangetokenexchange) と同じ） |
| `skills`        | []string          | ツールとして公開する Agent Card のスキル ID。この順で公開し、Card にない ID は警告ログを出して読み飛ばす。省略すると全スキルを公開 |
| `timeout`       | duration          | `message/send` 1 回のタイムアウト（既定 `60s`）            |

[`agents.<name>`](#agentsname) から **`oauth2` を除いたもの**と同じです。`oauth2` はここでは拒否されます。OAuth のフローはサーバー単位のため、`authValue`・`tokenExchange`・`headers` を使うか、トップレベルの `agents` に書いてください。`service` はここでは無視されます（エージェントのスキルはサーバーのサービスに属するため）。`authValue` / `tokenExchange` は排他です。
