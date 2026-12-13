# MCP バックエンド

[← ドキュメント一覧](../README_ja.md#ドキュメント) · [English](mcp-backends.md)

外部の MCP サーバーを Manifold 経由で公開します。バックエンドのツールと prompts をそのまま中継し、その手前で認証・ツール認可・ガードレール・監査ログを掛けられます。

## MCP バックエンドへの接続

```yaml
gateway:
  port: 9999
  # openssl rand -base64 32
  encryptKey: ${ENCRYPT_KEY}

mcpServers:
  my-mcp-server:
    description: 外部 MCP サーバー
    transport: http
    url: http://localhost:8080/mcp

sqlite:
  path: ./tmp/manifold.db
```

バックエンドのツール（`tools/list` / `tools/call`）と prompts（`prompts/list` / `prompts/get`）をそのまま中継します。prompts capability を広告しないバックエンドでは、`prompts/list` は空の一覧を、`prompts/get` は unknown prompt エラーを返します。prompts にはツールの使い方の指示が含まれうるため、`authz` はツールと同じ判定で prompts にも掛かります（[input / data の契約](authorization_ja.md#input--data-の契約) 参照）。`tools.include` / `exclude` / `overrides` は適用されません。また、バックエンドからの `notifications/prompts/list_changed` は中継しません。

## トランスポート

| `transport` | 接続先 | 接続のしかた |
| ----------- | ------ | ------------ |
| `http` | `url` の MCP エンドポイント | リクエストごとに接続を確立し、呼び出し元をまたいでセッションを共有しません |
| `stdio` | `command` / `args` / `env` で起動するプロセス | 初回リクエスト時に接続を確立します（ゲートウェイの起動はバックエンドに依存しません）。デフォルトでは全呼び出し元で 1 つのセッション（プロセス）を共有します。`session.scope: agent` ではエージェントごとにプロセスを起動します（[エージェント単位のセッション](#エージェント単位のセッションsession) 参照） |
| `reverse` | ブラウザのタブが公開する WebMCP ツール | [WebMCP reverse gateway の設計ドキュメント](design/webmcp-reverse-gateway_ja.md)と[ブラウザ拡張](../tools/extension/README_ja.md)を参照してください |

バックエンドへの 1 回のリクエスト（`tools/call` や `tools/list` など）には、`callTimeout`（既定 `60s`）の上限が掛かります。フィールドの一覧は [`mcpServers.<name>`](configuration_ja.md#mcpserversname) を参照してください。

## エージェント単位のセッション（`session`）

stdio の MCP サーバーの多く（ブラウザ操作、REPL、開いたファイルを覚えているエディタなど）は、プロセスの中に状態を持ちます。デフォルト（`session.scope: shared`）では 1 つのプロセスを全呼び出し元で共有するため、あるエージェントの操作の結果が別のエージェントから見えてしまいます。`session.scope: agent` にすると、エージェントごとにプロセスを起動し、同じエージェントの呼び出しは同じプロセスへ送ります。

```yaml
identities:
  agents:
    source: jwt
    claim: sub
    issuer: https://idp.example.com
    jwksURL: https://idp.example.com/.well-known/jwks.json

gateway:
  stdio:
    maxProcesses: 50 # この Pod で動かす stdio プロセスの合計の上限

mcpServers:
  browser:
    description: エージェントごとのブラウザ
    transport: stdio
    command: npx
    # --isolated: ブラウザのプロファイルをプロセスごとにメモリ上に持つ。付けないと
    # 全プロセスが同じプロファイルのディレクトリを使い、互いに衝突する。
    args: ["@playwright/mcp@latest", "--isolated"]
    session:
      scope: agent
      identity: agents   # エージェントを識別する identities プロファイル
      maxProcesses: 40   # このサーバーのエージェント用プロセスの上限
      idleTimeout: 10m   # 最後の呼び出しからこの時間使われなければ終了
```

### エージェントの識別

`session.identity` が参照する identity プロファイル（`jwt` / `header` / `introspection`）で、リクエストからエージェントの識別キーを導出します。プロファイルの書き方は WebMCP reverse gateway と共通です（[ユーザー識別（identity プロファイル）](design/webmcp-reverse-gateway_ja.md#ユーザー識別identity-プロファイル) 参照）。

- 識別キーを導出できなければ `401`、識別元（JWKS や introspection の endpoint）に到達できなければ `503` を返します。
- 下流の認証（Bearer の確認や `auth.jwt`）は、これまでどおり識別の前に掛かります。
- Manifold は MCP を Stateless な HTTP で配信するので、`Mcp-Session-Id` ではなく identity でエージェントを識別します。クライアントが再接続しても、同じ識別キーなら同じプロセスを使います。
- トークンを更新しても同じプロセスを使い続けるには、更新で変わらない値（JWT の `sub` など）を識別キーにしてください。

### プロセスの起動と終了

- プロセスは、そのエージェントの最初のバックエンド呼び出し（`tools/list` や `tools/call` など）で起動します。`initialize` だけでは起動しません。
- 最後の呼び出しの完了から `idleTimeout`（デフォルト `10m`）の間使われないと、プロセスを終了します。処理中の呼び出しがあるプロセスは終了しません。
- プロセスが自分で終了した場合は、次の呼び出しで起動し直します。
- どの場合も、プロセスの中の状態は失われます。ゲートウェイの終了時には全プロセスを終了します。
- プロセスの終了では、子孫のプロセスもまとめて止めます（Linux・macOS）。各プロセスを専用のプロセスグループで起動し、プロセスの終了後にグループに残ったもの（`npx` が起動した `node` やブラウザなど）へ `SIGTERM` を送り、3 秒後に `SIGKILL` します。Windows ではプロセス自身だけを止めます。

### エージェントが戻ってきたとき

Pod は入れ替わり、使われないプロセスは止まります。しばらくして（長い休憩や週末の後に）戻ってきたエージェントは、たいてい新しいプロセスを、多くは別の Pod で持つことになります。前の状態は失われていますが、それを知らないエージェントは、ページや変数が残っている前提で操作を続けてしまいます。

`session.notifyRestart`（デフォルト `true`）では、これを知らせます。前にプロセスを持っていたエージェントに新しいプロセスを起動したら、そのエージェントの次の `tools/call` を実行せず、次のツールエラーを返します。

> The backend process for this agent was restarted (after being idle, after the process exited, or after the gateway was replaced), so its previous state (open pages, logins, variables and so on) is lost. This call was not executed. Set up the state again if needed, then retry.

- 知らせるのは作り直しの後の最初の `tools/call` だけです。`tools/list` と、その後の呼び出しは普段どおり実行します。
- プロセスを持っていたかどうかは、ストアに（`stdio:agent:<ハッシュ>`。identity そのものは持たない）、最後にプロセスを起動または終了してから 7 日間残すので、Pod をまたいでも働きます。インメモリストアでは Pod の再起動で消えます。
- ストアに届かない場合は、知らせずに呼び出しを実行します。
- エージェントがプロセスの状態に頼らないサーバーでは `notifyRestart: false` にしてください。
- `idleTimeout` を延ばすと長い不在でも状態が残りますが、不在のエージェントのプロセスがメモリを持ち続け、上限（とプロセス数によるオートスケール）に数えられます。`idleTimeout` は短めにして、通知で知らせる運用を勧めます。

### プロセス数の上限

プロセスはそれぞれコンテナのメモリと CPU を使うので、上限を Pod の `resources.limits` から逆算して決めてください。

| 設定 | 数える対象 |
| ---- | ---------- |
| `session.maxProcesses` | そのサーバーのエージェント用のプロセス |
| `gateway.stdio.maxProcesses` | Pod 内のすべての stdio プロセス（`shared` のプロセスも含む） |

- 上限に達すると、まだプロセスを持たないエージェントの呼び出しは、プロセスを起動せずにエラー（`stdio process limit reached`）になります。既にプロセスを持つエージェントはそのまま使えます。
- 枠を空けるために、他のエージェントのプロセスを止めることはしません。まだ作業中かもしれないエージェントの状態を失わせないためです。枠は、アイドルによる終了かプロセスの終了で空きます。
- 複数レプリカでは、エージェントのプロセスを起動できなかった Pod はその持ち主を降ります。エージェントの再試行は、空きのある Pod が引き受けられます。
- 上限に近づいたら Pod を増やします。プロセス数でのオートスケールは [オブザーバビリティ](observability_ja.md#stdio-のプロセス数でスケールする) を参照してください。

### 分離とリソース

エージェントのプロセスは別々の OS プロセスで、サンドボックスではありません。別々のユーザーのエージェントにプロセスを分けて渡す前に、次の点を確認してください。

- **ファイル**: 一時ディレクトリ（`TMPDIR`・`TMP`・`TEMP`）だけはプロセスごとに分け、プロセスの終了時に消します。`env` で `TMPDIR` を指定すればそちらを使います。それ以外（作業ディレクトリ、`HOME`、キャッシュ）は全プロセスで共有です。固定のパスに状態を持つサーバー（ブラウザのプロファイル、履歴ファイルなど）では、プロセス同士が衝突したり、互いのデータが見えたりします。上の例の `--isolated` のように、分離するモードで起動してください。
- **権限**: プロセスはゲートウェイと同じユーザーで、ゲートウェイの環境変数（環境変数で渡した秘匿値を含む）とネットワークを引き継いで動きます。同じユーザーのプロセスは、`/proc` から互いのコマンドラインや環境変数も読めます（カーネルの ptrace の設定によってはメモリも）。それを任せてよいサーバーだけを動かしてください。
- **メモリ**: Manifold は 1 プロセスのメモリを制限しません。際限なく膨らむプロセスが 1 つあると Pod ごと OOM Kill され、全エージェントのプロセスが止まります。サーバー自身の設定で上限を掛け（Node.js なら `env` に `NODE_OPTIONS: --max-old-space-size=512`）、`maxProcesses` は Pod のメモリ上限から決めてください。
- **ゾンビプロセス**: プロセスの終了後に止めた子プロセスは、PID 1 の子になります。PID 1 がゲートウェイ自身の場合（コンテナで `manifold` だけを動かす既定の構成）、誰も回収せず、ゾンビとしてプロセステーブルに残ります。Kubernetes では Pod に `shareProcessNamespace: true` を設定して pause コンテナに回収させ、Docker 単体では `--init` を付けて起動してください。

### その他の注意

- `/mcp/list?tools=true` はエージェントに紐づかないので、ツールカタログ専用のプロセスを 1 つ起動して問い合わせます。このプロセスも上限に数え、`idleTimeout` で終了します。
- プロセスは 1 つの Pod（そのエージェントの持ち主）のメモリ上にあります。複数レプリカでは `gateway.stdio.advertiseURL` を設定し、他の Pod に届いたリクエストを持ち主に転送させてください（[stdio のエージェントを持ち主の Pod に届ける](kubernetes_ja.md#stdio-のエージェントを持ち主の-pod-に届ける) 参照）。

## MCP Apps（`apps`）

MCP バックエンド（`http` / `stdio`）は [MCP Apps](https://modelcontextprotocol.io/docs/extensions/apps) を提供できます。ツールの `_meta.ui.resourceUri` に `ui://` リソース（`text/html;profile=mcp-app`）を指定し、ホストがそれを描画する仕組みです。Manifold は `resources/list`・`resources/templates/list`・`resources/read` をバックエンドへ転送し、これらのエンドポイントで `resources` capability を広告します。

呼び出し元が MCP Apps に対応しているかで返す内容が変わります。

- **対応ホスト**: バックエンドの `tools/list` を `_meta.ui` を含めてそのまま返します。
- **それ以外のホスト**: `tools/list` から `_meta.ui` を取り除き、UI からしか呼ばないツール（`_meta.ui.visibility` に `"model"` を含まないもの）を外します。

ホストは `capabilities.extensions["io.modelcontextprotocol/ui"]` で対応を申告します。Manifold は MCP を Stateless な HTTP で配信するため、申告が分かるのはホストがリクエストごとに送ってくる場合（プロトコル `2026-07-28` 以降）だけです。それより前のホストが `initialize` で申告した内容は、次のリクエストでは分かりません。`apps: true` にすると、リクエストに申告が無いホストも MCP Apps 対応とみなします。

```yaml
mcpServers:
  browser:
    description: 画面表示付きの Chrome DevTools
    transport: stdio
    command: browser-mcp
    apps: true
```

バックエンドに対しては、`http` バックエンドには呼び出し元を対応とみなしたときだけ（`initialize` で）MCP Apps 対応を伝えます。`stdio` バックエンドはセッションを複数の呼び出し元で共有しうるため（`session.scope: agent` でも、同じエージェントが UI 対応・非対応のホストから呼ぶことがある）常に伝え、非対応の呼び出し元には Manifold が UI を取り除きます。そうした呼び出し元のために、UI 付きのツールもテキストの内容を返すようにしてください。

リソースはツールの認可・`tools.include` / `exclude` の対象外で、エンドポイントの認証のみが掛かります。

## 関連ドキュメント

- [認証](authentication_ja.md) — バックエンドへの認証。`oauth2` を書かない `http` バックエンドでは、OAuth 2.1 を自動検出します（[下流クライアントの登録](oauth-clients_ja.md#下流クライアントと上流クライアントのマッピング)と[上流向け CIMD](cimd/upstream-cimd_ja.md) を参照）
- [公開するツールの選択](tool-selection_ja.md)、[ツールの結果を絞り込む](result-filter_ja.md)
- [ツール認可](authorization_ja.md)、[ガードレール](guardrails_ja.md)、[監査ログ](audit-log_ja.md)
