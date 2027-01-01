# デバイスツール（`provider: device`）

[← ドキュメント一覧](../README_ja.md#ドキュメント) · [English](device-tools.md)

スマートフォンやデスクトップのアプリが持つツールを、Manifold 経由でエージェントから使えるようにします。アプリは MCP サーバーとして振る舞い、Manifold へ外向きの WebSocket を張ります。接続とペアリングの仕組みは [WebMCP reverse gateway](design/webmcp-reverse-gateway_ja.md) と共通で、ツールの提供者がブラウザのタブからデバイス上のアプリに変わるだけです。Android・iOS・デスクトップの違いは、アプリが宣言するツールの違いとして現れます。プロトコルは同じです。

このページの前半は Manifold の設定、後半はアプリを作る人向けのプロトコルです。Manifold はアプリ自体を提供しません。

```mermaid
sequenceDiagram
    participant Agent as AI エージェント
    participant M as Manifold
    participant App as デバイスのアプリ
    App->>M: WSS 接続 + auth（edge token）
    M-->>App: ready（deviceId、servers）
    App->>M: device.up
    M->>App: mcp: initialize / tools/list
    App-->>M: mcp: ツール一覧
    Agent->>M: tools/call
    M->>M: identityKey からデバイスを引き、状態を確かめる
    M->>App: mcp: tools/call
    App-->>M: mcp: CallToolResult
    M-->>Agent: CallToolResult
```

## 設定

```yaml
identities:
  oauth:
    source: jwt
    issuer: https://idp.example.com
    jwksURL: https://idp.example.com/.well-known/jwks.json

mcpServers:
  phone:
    description: Device tools
    transport: reverse
    provider: device
    identity: oauth
    packs: [device, browser, files]
    callTimeout: 60s
```

| フィールド | 型 | 説明 |
| ---------- | -- | ---- |
| `provider` | string | ツールの提供者。`webmcp`（既定。ブラウザのタブ）か `device`（デバイス上のアプリ）。`transport: reverse` でだけ使える |
| `packs` | []string | 公開を許可するパック（英数字と `-`）。省略するとすべて許可する。空の一覧や値なし（`packs:` だけ）はエラー。`provider: device` でだけ使える |
| `identity` | string | 呼び出し元を識別する `identities` のプロファイル。`gateway.edge.pairing.type: static` では不要（[ユーザー識別](design/webmcp-reverse-gateway_ja.md#ユーザー識別identity-プロファイル)を参照） |
| `callTimeout` | duration | `tools/call` と `tools/list` の上限（既定 `60s`）。`provider: device` のサーバーが複数あるとき、`tools/list` には最も長い値を使う |

`origin` は指定できません。[`tools`](tool-selection_ja.md) の絞り込み、[認可](authorization_ja.md)、[ガードレール](guardrails_ja.md)、[監査ログ](audit-log_ja.md)は、ほかのサーバーと同じように使えます。

- **パック**は、ツール名 `{pack}_{tool}` の最初の `_` より前の部分です（`browser_navigate` なら `browser`）。`packs` を設定すると、許可したパックに属さないツールと、この形でない名前のツールは、一覧に出ず呼べません。
- **1 人の利用者につきデバイスは 1 台**です。別のデバイスがつながると、後からつながったほうを使い、前の接続を切ります。`pairing.type: static` では全員が同じ利用者になるので、ゲートウェイ全体で 1 台です。
- 1 台のデバイスが、`provider: device` のすべてのサーバーを担当します。サーバーごとに `packs` を変えれば、同じデバイスのツールを分けて公開できます。
- 接続はプロセスのメモリにあるので、WebMCP と同じく[単一レプリカ](kubernetes_ja.md)で動かしてください。
- **1.33.x 以前へロールバックするときは、先に `provider: device` のサーバーを設定から外してください。** 1.33.x 以前は `provider` を知らず、`origin` が無い設定エラーとして起動に失敗します。

### 誰が端末を操作できるか

`/mcp/{name}` を呼べる人は、その利用者の端末のツールを呼べます。端末は別の機器からつながるので、ゲートウェイをネットワークに出す前に、次を確かめてください。

- **`pairing.type: remote`（既定）を使います。** `static` は呼び出し元を認証しないので、ゲートウェイに届く人は誰でも、ペアリング済みの端末を操作でき、自分の端末に置き換えることもできます。同じマシンのアプリだけをつなぐ場合など、信頼できる相手しか届かない構成でだけ使ってください。`static` と `provider: device` を組み合わせると、起動時に警告を出します。
- **`identity` の `source: header` は、ヘッダーの値を検証しません。** 利用者の ID を入れるヘッダーなら、ゲートウェイに直接届く人は誰でも、他人の ID を付けてその人の端末を操作できます。ヘッダーを付け直すプロキシを通る要求だけが届くようにするか、`jwt` か `introspection` を使ってください。
- **`packs` を書き、必要なパックだけに絞ります。** 省略すると、アプリが有効にしたツールをすべて公開します。

## ペアリング

1. エージェントが、そのサーバーの `create_pairing_code` を呼び、8 桁のコードを利用者に見せます。
2. 利用者がコードをアプリに入力します。
3. アプリが `POST /edge/pair` に `{"code": "12345678"}` を送り、`{"token": "<edge token>", "deviceId": "dev_..."}` を受け取ります。コードが無効なら `400`（`invalid_code`）、同じ IP アドレスからの試行が多すぎると `429`（`rate_limited`）を返します。

edge token は、コードを発行したサーバーの種類にだけ使えます。`provider: device` のサーバーのコードで受け取った token では、ブラウザのタブのツール（WebMCP）を公開できません。ブラウザ拡張の token では、端末のツールを公開できません。`provider: device` のサーバーのコードをブラウザ拡張に入力すると、`400`（`device_code`）で断ります。コードは使われないので、そのままアプリに入力できます。

別の `identity` プロファイルのサーバーを足すときは、`{"code": "...", "token": "<今の edge token>"}` を送ると、同じ token に追加されます。今の token が失効しているか期限切れなら、新しい token を発行するので、応答の `token` と `deviceId` を必ず保存し直してください。接続中のデバイスには、つなぎ直すまで反映されません。成功したら `/edge/ws` の接続を閉じて、つなぎ直してください。

デバイスを失効させるには、アプリが `POST /edge/unpair` に `{"token": "<edge token>"}` を送ります。接続中のデバイスは、その場で `4401` で切れて呼び出せなくなり、公開していたツールも一覧から消えます。同じ edge token を使う接続は、すべて切れます。edge token はペアリングごとに別なので、別にペアリングしたデバイスやブラウザ拡張には影響しません。同じ token に両方の種類のコードを追加すると、両方に使えますが、失効も両方に効きます。

### 紛失した端末を失効させる

端末が手元に無いときは、運用者が `manifold edge` で 1 台ずつ失効させます。ゲートウェイと同じ設定ファイルとストアを使うので、ゲートウェイが動いている環境で実行してください（Kubernetes なら `kubectl exec deploy/manifold -- manifold edge ...`）。

```bash
# 利用者がつないだことのある端末を、最後に見たのが新しい順に表示する
manifold edge devices -c config --profile oauth --user alice

# 1 台を失効させる
manifold edge revoke -c config dev_0123456789abcdef0123456789abcdef
```

```text
DEVICE ID                             PLATFORM  MODEL    LAST SEEN             STATUS
dev_0123456789abcdef0123456789abcdef  android   SC-54G   2027-01-01T04:10:00Z  active
```

- `--user` は、`identity` のプロファイルが解決した値です（`source: jwt` なら既定で `sub`）。代わりに、[監査ログ](audit-log_ja.md)の `identity` の値を `--identity` に渡せます。`hash: true` のプロファイルでは `--identity` を使ってください。`pairing.type: static` ではどちらも要りません。
- 失効した端末は、ペアリングし直すまでつなげません。接続中なら 2 分以内に `4401` で切れます。ほかの端末には影響しません。
- `PLATFORM` と `MODEL` は端末の申告です。表示するのは、最後に見てから 60 日以内のもので、利用者ごとに 100 台までです。
- `redis` か `sqlite` のストアが要ります。インメモリのストアはほかのプロセスから使えません。ゲートウェイを再起動すると、すべての端末が失効します。
- ゲートウェイに管理者を認証する仕組みは無いので、HTTP の API はありません。

## エラー

次の場合は、エージェントがそのまま利用者に案内できる文面を、ツールエラー（`isError: true`）で返します。

| 状況 | 文面 |
| ---- | ---- |
| 未ペアリング、または未接続 | デバイスが接続されていません。アプリを開いてペアリングしてください |
| 前景が要るパックを、背景で呼んだ | アプリが前景にありません。画面を開いてください |
| 画面の点灯が要るパックを、消灯中に呼んだ | 端末の画面が消えています。画面を点けてください |
| 呼び出しの処理中に、別のデバイスへ切り替わった | デバイスが切り替わりました。ツールの一覧を取得し直してください |

接続が切れただけのときは、再接続で戻るので、エージェントから見えるツールの一覧は残します。一覧を公開したデバイスのアプリが `device.down` を送ったときと、失効したときは、`create_pairing_code` だけになります。切断中のデバイスを、運用者が失効させた場合は、ゲートウェイが気づけないので、次のデバイスがつながるか再起動するまで一覧に残ります（呼び出しは届きません）。

`packs` で許可していないツールを呼んだときは、つながっていなくても、この案内ではなく「unknown tool」のエラーになります。

## アプリ向けのプロトコル

`GET /edge/ws` へ WebSocket でつなぎます。フレームはすべて JSON のテキストで、`"v": 1` を含めます。`Origin` ヘッダーは付けないでください。`/edge/ws`・`/edge/pair`・`/edge/unpair` は、ブラウザ拡張以外の `Origin`（`http` / `https` のほか、`null`、`file://`、`capacitor://localhost` など）が付いた要求を `403` で拒否します。WebSocket のライブラリが自動で付けることがあります。

| フレーム | 方向 | 内容 |
| -------- | ---- | ---- |
| `auth` | アプリ → Manifold | 最初のフレーム。`token` に edge token。5 秒以内に送る |
| `ready` | Manifold → アプリ | 認証成功。`heartbeatSec`、`deviceId`、`servers`（`name` と `packs`。`packs` が無ければすべて許可）。この 2 つは、端末用の edge token でつないだときだけ付く。`origins` は拡張用なので無視する |
| `device.up` | アプリ → Manifold | デバイスセッションの開始（下記） |
| `device.down` | アプリ → Manifold | デバイスセッションの終了。`appSession`。同じ edge token の前の接続が残っていれば、そちらも止め、あとから届いた `device.up` も受け付けない（どちらも `4409` で切る） |
| `device.state` | アプリ → Manifold | 状態の変化。`appSession`、`state`。変わった項目だけでよい |
| `mcp` | 双方向 | `appSession`、`payload`（加工しない MCP の JSON-RPC） |
| `ping` / `pong` | 双方向 | アプリが `heartbeatSec` ごとに `ping` を送る。Manifold は、40 秒間何も届かないと接続を切る |
| `error` | Manifold → アプリ | `message` に理由。接続は続く |

### `device.up`

```jsonc
{
  "v": 1,
  "type": "device.up",
  "deviceId": "dev_...",          // ペアリングか ready で受け取った値
  "appSession": "9f2c...",        // 接続のたびに新しく作る UUID（256 バイトまで）
  "device": {"platform": "android", "model": "SC-54G", "osVersion": "16", "appVersion": "0.1.0"},
  "packs": [
    {"name": "device", "enabled": true},
    {"name": "browser", "enabled": true, "requires": ["foreground", "screenOn"]},
    {"name": "files", "enabled": false, "reason": "permission_denied"}
  ],
  "state": {"foreground": true, "screenOn": true, "charging": false, "network": "cellular"}
}
```

- `deviceId` が edge token のものと違うと、`error` を返します。
- `packs` と `device` は表示・診断用で、公開するかどうかには使いません（ログに出ます）。例外は `packs[].requires` です。そのパックのツールを呼ぶのに要る状態を書くと、Manifold は `state` を見て、満たしていない呼び出しをアプリに送らずに断ります。使える値は `foreground` と `screenOn` で、知らない値は無視します。`packs` は 64 件、64 KiB までです。
- `state` のうち Manifold が使うのは `foreground` と `screenOn`（真偽値）だけです。送られていない項目では断りません。ほかの項目は自由に足せます。
- 1 つの接続で動かせるデバイスセッションは 1 つです。`appSession` を変えるときは、先に `device.down` を送ってください。

### 接続が閉じたとき

| コード | 理由 | アプリの動作 |
| ------ | ---- | ------------ |
| `4401` | edge token が無効か、失効した | 再接続しない。ペアリングし直すよう案内する |
| `4409` | 後から送られた `device.up`（同じ利用者の別のデバイスか、同じデバイスの新しい接続）に置き換えられた。または、同じデバイスが新しく張った接続で `device.down` を送った | **自動では再接続しない**（2 台が互いを切り合い続ける）。利用者が操作したら、つなぎ直す。自分で新しい接続を張ったあとに、古い接続がこのコードで閉じたときは、新しい接続をそのまま使う |
| それ以外 | 回線の切断、Manifold の再起動など | 指数バックオフ（1 秒 → 30 秒、ジッタ付き）で再接続し、新しい `appSession` で `device.up` を送る |

接続が切れると、実行中の呼び出しはエラーになります。

### アプリの MCP サーバー

- `initialize` に応答し、`tools`（`listChanged: true`）を宣言します。Manifold は MCP の `2025-11-25` でつなぎ、最初に `initialize` を送ります（`server/discover` と `subscriptions/listen` は使いません）。
- 対応しない要求には、無視せず JSON-RPC のエラー `-32601` を返します。
- `tools/list` は、その時点で実際に呼べるツールだけを、1 ページで返します。権限が無い、パックが無効といった理由で呼べないツールは載せません。一覧が変わったら `notifications/tools/list_changed` を送ります。
- ツール名は `{pack}_{tool}` にします。`readOnlyHint` と `destructiveHint` を正しく付けてください。Manifold はそのままエージェントに渡します。
- 失敗は、JSON-RPC のエラーではなく `isError: true` の結果で返します。利用者が確認ダイアログで却下したときや、権限が無いときも同じで、エージェントが次の行動を決められる文面にします。
- `callTimeout` より短い内部タイムアウトを持ち、自分でエラーの結果を返します。`notifications/cancelled` を受けたら、できるだけ中断します。
- 1 フレームの上限は 16 MiB です。超えると接続ごと切れるので、画像などは縮小してください。結果の中のバイナリを [`storage`](files_ja.md) へ保存して、リソースリンクに置き換える処理はありません。
- `notifications/progress` は、エージェントへ中継しません。

### イベント

端末で起きたことは、`mcp` フレームの通知で送れます。

```jsonc
{
  "jsonrpc": "2.0",
  "method": "notifications/device/event",
  "params": {
    "type": "notification.received",
    "at": "2027-01-01T00:51:00+09:00",
    "data": {}
  }
}
```

Manifold は、イベントを[監査ログ](audit-log_ja.md)に記録します。エージェントへは中継しません。`audit.enabled` が `false` なら捨てます。1 台のデバイスから受け付けるのは 1 分に 60 件までで、超えた分は捨てます。監査ログの出力先が詰まって、書き込みを待つイベントが全デバイスの合計で 256 件になったときも、詰まりが解けるまで捨てます（警告をログに出します）。16 KiB を超える `data` は記録しません。再接続をまたいだ再送はしません。

### アプリの安全性

- ペアリングのコードは、利用者が自分のエージェントから受け取ったものだけを入力するように、入力画面で注意を出します。他人のコードを入力すると、その人のエージェントが端末を操作できます。リンク、QR コード、通知からコードを自動で入力して確定しないでください。
- edge token は、OS のセキュアストレージ（Android Keystore、iOS Keychain など）で保護します。
- パックは既定ですべて無効にし、利用者が有効にしたものだけを `tools/list` に載せます。Manifold の `packs`、認可と合わせて三重の関門になります。
- 破壊的なツールと、外部へ送信するツールは、既定で確認ダイアログを出します。
- 「エージェントが操作中」であることを常に表示し、ワンタップで止められるキルスイッチを置きます。止めるときは `device.down` を送ります。
- 操作の記録を端末にも残します。
