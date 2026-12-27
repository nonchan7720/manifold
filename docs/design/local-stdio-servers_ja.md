# エージェントの手元で動く stdio サーバーの認可（`transport: local`）

[English](local-stdio-servers.md) | 日本語

ステータス: 提案（レビュー中）

> この文書の内容はまだ実装されていません。設定のキーと API は、実装までに変わることがあります。

## 背景

stdio の MCP サーバーの多くは状態を持ちます（ブラウザ操作、ファイル操作など）。Manifold がプロセスを起動して複数のエージェントに共有させると、状態が混ざります。エージェントごとにプロセスを分けても、Pod をまたぐ振り分け、長期離脱後の状態の保存、エージェント間の隔離が必要になり、ゲートウェイの責務を大きく超えます（PR #530 で試し、取りやめた）。

一方で、stdio のサーバーをエージェントの手元（エージェントと同じ環境）で起動すれば、セッションと状態の問題はエージェントの中で閉じます。残る問題はポリシーの管理です。どのツールを誰に使わせるかは、管理者が Manifold で一元的に決める必要があります。

そこで、プロセスはエージェントの手元で動かし、Manifold は次の 2 つだけを受け持ちます。

- **ツール一覧**: 管理者がツールを見て、誰に使わせるかを決められるようにする。
- **判定**: OPA で、ツールを見せてよいか、実行してよいかを判定する。

## 要件

| # | 要件 |
| - | ---- |
| R1 | エージェントがまだ一度も動かしていない時点で、管理者が Manifold でツール一覧を見られる（`/mcp/list?tools=true`）。一覧が無ければ、ポリシーを書けない |
| R2 | stdio のサーバーでも、OPA でツール一覧を絞り込み、ツールを実行してよいかを判定する。判定の入力（`user`、`groups`、`server`、`service`、`tool`）とポリシーは、既存のバックエンドと同じものを使う |
| R3 | Manifold は stdio のプロセスを起動せず、エージェントのセッションも状態も持たない |
| R4 | ゲートウェイのイメージは、今の distroless のバイナリ 1 つのままにする |
| R5 | 既存の設定と動作を変えない（`transport: stdio` は今のまま） |
| R6 | 中継は Linux・macOS・Windows で動く |

## 全体の構成

```mermaid
flowchart LR
  subgraph E[エージェントの環境]
    A[エージェント] -- stdio --> G[中継<br/>manifold stdio guard]
    G -- stdio --> P[MCP サーバー]
  end
  G -- 判定 API<br/>HTTP --> F[前段のプロキシ<br/>本人を確かめてヘッダーを付ける]
  F --> M[Manifold]
  M --> O[OPA]
  M -.-> C[(ツール一覧<br/>tools.file)]
  D[管理者] -- /mcp/list?tools=true --> M
```

| 部分 | 受け持ち |
| ---- | -------- |
| Manifold | ツール一覧（管理者向け）、判定 API |
| 中継（`manifold stdio guard`） | MCP サーバーの起動、`tools/list` と `tools/call` での判定の適用 |
| エージェント | 中継を、MCP サーバーとして起動する。セッションと状態はエージェントの手元で閉じる |

## Manifold の設定

```yaml
mcpServers:
  files:
    description: エージェントの手元のファイル操作
    transport: local            # エージェントの手元で動く。Manifold は起動も接続もしない
    service:                    # 任意。既存のサーバーと同じ
      code: files
    tools:
      file: ./files-tools.json  # manifold stdio generate で作ったツール一覧（必須）
      exclude: ["delete_*"]     # 任意。既存のサーバーと同じ
```

- `transport: local` は、エージェントの手元で動くサーバーを表す新しい値です。Manifold はこのサーバーに接続せず、`/mcp/<name>` にも出しません。ツール一覧と判定 API でだけ使います。
- サーバー名（`files`）は、判定の入力の `server` になります。エージェント側の中継には、この名前を指定します。
- `tools.file` は必須です。中身は `manifold stdio generate` が書き出した一覧です。
- `tools.include` / `exclude` は、既存のサーバーと同じく使えます。除外したツールは、一覧にも判定にも出てきません（判定では常に拒否）。
- `tools.overrides`（名前と説明の書き換え）と `tools.resultFilter` は、`local` では使えません（設定の検証でエラーにする）。名前を書き換えると、中継がエージェントとプロセスの間で名前を双方向に書き換える必要があり、結果の加工も中継の仕事になるためです。
- `command`、`args`、`env` は書きません。起動するコマンドは、エージェント側の設定に書きます。

## ツール一覧の生成（`manifold stdio generate`）

ランタイムがある場所（開発者の手元や CI）で、サーバーを一度起動し、ツール一覧をファイルに書き出します。

```bash
manifold stdio generate -o files-tools.json -- \
  npx -y @modelcontextprotocol/server-filesystem@2.4.3 .

# CI で、一覧が古くなっていないかを確かめる（差分があれば終了コード 1）
manifold stdio generate --check files-tools.json -- \
  npx -y @modelcontextprotocol/server-filesystem@2.4.3 .
```

- サーバーを起動して `initialize` と `tools/list`（ページングを含む）を行い、結果を `tools/list` の結果と同じ形（`{"tools": [...]}`）で書き出します。各ツールの `name`、`description`、`inputSchema`、`outputSchema`、`annotations` をそのまま残します。
- ツールは名前順に並べ、毎回同じ出力になるようにします。git の差分で、ツールの増減やスキーマの変更をレビューできるようにするためです。
- `--check` は、OpenAPI の `manifold openapi generate --check` と同じ使い方です。
- Manifold は起動時にファイルを読み、ツール名を検証します（既存のツール名の規則）。ファイルが無い、または読めない場合は起動を失敗させます。

`/mcp/list?tools=true` では、ファイルのツールを既存のサーバーと同じ形で返します（`summary` は空、`description` はファイルのもの）。

## 判定 API

中継が呼ぶ API です。中身は、既存の `Decider`（`AllowedTools` と `Allow`）をそのまま使います。

### 一覧の絞り込み

```http
POST /authz/v1/tools/list
Content-Type: application/json

{"server": "files", "tools": ["read_file", "write_file", "format_disk"]}
```

```json
{"tools": ["read_file"], "unknown": ["format_disk"]}
```

- `tools` には、プロセスが実際に返したツール名を渡します。
- 応答の `tools` は、ツール一覧（`tools.file` に `include` / `exclude` を適用したもの）にあり、かつポリシーで許可されたものです。並びは渡した順を保ちます。
- `unknown` は、ツール一覧に無いツールです。管理者が見ていないツールにはポリシーを決めようがないので、見せません。中継はこれを警告としてログに残し、管理者が一覧を作り直すきっかけにします。

### 実行の判定

```http
POST /authz/v1/tools/call
Content-Type: application/json

{"server": "files", "tool": "write_file"}
```

```json
{"allowed": false}
```

- ツール一覧に無いツールは、常に `false` です。

### 共通

- **本人の確認**: 既存の `/mcp/<name>` と同じです。前段のプロキシが本人を確かめ、`authz.headers.userID` / `userGroups` などのヘッダーを付けます。Manifold はそれを信頼します（[前提条件](../authorization_ja.md#前提条件)）。中継は、利用者の資格情報（`Authorization` ヘッダー）を付けて呼ぶだけです。
- **`authz.enabled: false` のとき**: ポリシーの判定はせず、ツール一覧による絞り込みだけを行います。
- **安全側に倒す**: 本人を決められない場合は `403`、Decider のエラーは `503` を返します。中継は、`200` 以外をすべて拒否として扱います。
- **`transport: local` 以外のサーバー**、または存在しないサーバーを指定した場合は `404` を返します。
- **ログ**: 既存と同じ `authz decision` のログを出します（`method` は `POST /authz/v1/tools/call` など）。
- **パスに版を付ける理由**: 中継はエージェントの手元に配られるので、Manifold と中継のバージョンが揃わない期間が長くなります。互換性を破る変更は、新しい版のパスで出します。

## 中継（`manifold stdio guard`）

エージェントは、MCP サーバーを直接起動する代わりに中継を起動します。中継は、`--` より後ろのコマンドを子プロセスとして起動し、エージェントとの間で stdio のメッセージを中継します。

```json
{
  "mcpServers": {
    "files": {
      "command": "manifold",
      "args": ["stdio", "guard", "--server", "files", "--",
               "npx", "-y", "@modelcontextprotocol/server-filesystem@2.4.3", "."],
      "env": {
        "MANIFOLD_URL": "https://manifold.example.com",
        "MANIFOLD_TOKEN": "..."
      }
    }
  }
}
```

| 引数・環境変数 | 意味 |
| -------------- | ---- |
| `--server` | Manifold の設定のサーバー名（判定の入力の `server`） |
| `MANIFOLD_URL`（または `--url`） | 判定 API を呼ぶ先（前段のプロキシ） |
| `MANIFOLD_TOKEN`（または `--token-file`） | 判定 API に付ける利用者の資格情報。`Authorization: Bearer` で送る |

メッセージごとの振る舞い:

| メッセージ | 振る舞い |
| ---------- | -------- |
| `tools/list` の応答（プロセス → エージェント） | 応答に含まれるツール名で `POST /authz/v1/tools/list` を呼び、許可されたツールだけを残して返す。ページングされている場合は、ページごとに絞り込む |
| `tools/call` の要求（エージェント → プロセス） | `POST /authz/v1/tools/call` を呼ぶ。許可されなければプロセスに渡さず、既存のゲートウェイと同じエラー（JSON-RPC の `-32603`、`tool not allowed by policy`）を返す |
| `notifications/tools/list_changed` | そのまま渡す。エージェントが一覧を取り直すと、改めて絞り込まれる |
| それ以外 | そのまま渡す（`resources/*`、`prompts/*` は、既存のゲートウェイと同じく判定の対象外） |

- **判定 API に届かない、または `200` 以外の応答**: `tools/list` は空の一覧を返し、`tools/call` は拒否します（安全側に倒す）。
- **キャッシュ**: `tools/list` の判定は 30 秒だけキャッシュします。`tools/call` はキャッシュせず、毎回判定します。ポリシーを変えたとき、実行の判定にはすぐ効かせるためです。
- **プロセスの終了**: エージェントが stdin を閉じたら、子プロセスの stdin を閉じ、終わるのを待ってから止めます（Linux・macOS では子孫ごと止め、Windows ではプロセスを止める）。子プロセスが先に終了したら、中継も同じ終了コードで終了します。
- **標準エラー出力**: 子プロセスの stderr は、そのままエージェントに渡します。
- **秘匿値**: 中継は `MANIFOLD_TOKEN` をログにも子プロセスの環境変数にも出しません（子プロセスには渡さない）。
- 中継は Manifold と同じバイナリです（静的リンクなので、エージェントの環境にコピーすれば動く）。

## 信頼の前提

中継はエージェントの環境の中で動きます。利用者がその環境を自由にできるなら、中継を通さずにサーバーを直接起動して、判定を迂回できます。このため、判定が効くのは次の場合です。

- **運用者がエージェントの実行環境を管理している場合**（会社が用意したコンテナやイメージなど）。利用者は中継を外せません。
- **サーバーが使う資格情報を、判定を通った場合にだけ渡す場合**（外部 API のトークンなど）。迂回しても資格情報が無いので、実際の操作はできません。この仕組みは、この設計の範囲外です（必要になったら、判定 API が資格情報を返す形で足す）。

利用者が環境を自由にでき、資格情報も手元にある場合、中継の判定は利用者の操作ミスを防ぐ程度の効果しかありません。ドキュメントにはこの前提をはっきり書きます。

## 互換性

- **設定**: `transport: local` は新しい値で、既存の設定には影響しません。`transport: stdio` の動作も変えません。
- **永続データ**: 使いません。
- **ロールバック**: 旧バージョンは `transport: local` を知らないので、この値を含む設定では起動できません。ロールバックするときは、`local` のサーバーを設定から外してください（`docs/upgrading` に書く）。
- **中継と Manifold のバージョン差**: 判定 API はパスに版を付け、互換性を破る変更は新しい版で出します。

## 採らなかった案

| 案 | 採らなかった理由 |
| -- | ---------------- |
| Manifold がエージェントごとにプロセスを起動する（PR #530） | Pod をまたぐ振り分け、長期離脱後の状態の保存、エージェント間の隔離が必要になり、ゲートウェイの責務を超える。distroless のゲートウェイでは npx などを動かせない |
| 別コンポーネント（ランナー）でプロセスを動かし、状態をオブジェクトストレージに保存する | 実質的にサンドボックス基盤を作ることになる。同じ OS ユーザーで動かすだけでは隔離として弱く、ファイルの保存も一貫性を保証できない |
| stdio を HTTP に変換するツール（supergateway など）を Manifold の後ろに置く | Manifold がエージェントごとの接続を持ち続ける必要があり、Pod が複数あると接続をまたいで共有できない |
| ツール一覧を、エージェント側の中継に報告させる | 誰かが動かすまで一覧が無いので、管理者が前もってポリシーを決められない。偽の報告でツールを足されるおそれもある |
| ツール一覧を、一覧専用のプロセスから取る | 動くが、ゲートウェイの隣にランタイム入りのコンテナが要る。まずはファイルで始め、要望があれば `tools.url` のような形で足す |
| Manifold の設定に `command` / `args` を書き、中継が受け取る | 起動するコマンドはエージェント側の設定にあれば足りる。一覧と実際のずれは、一覧に無いツールを見せないことで防げる |
| 「誰が起動するか」を表す専用のキー（`runAt` など）を足す | `transport` に値を 1 つ足せば表せる |
| 判定を中継の中で行う（ポリシーを中継に配る） | ポリシーと本人の確認を手元で扱う仕組みが要る。判定を Manifold に集めれば、ポリシーの変更がすぐ全体に効き、判定のログも一か所に残る |

## 実装の順序

1. 設定（`transport: local`、`tools.file` の読み込みと検証）、`/mcp/list?tools=true` への反映、`manifold stdio generate`。
2. 判定 API（`/authz/v1/tools/list`、`/authz/v1/tools/call`）。
3. 中継（`manifold stdio guard`）。
4. ドキュメント（認可、MCP バックエンド、設定のリファレンス）とサンプル。

1 だけでも、管理者がツール一覧を見てポリシーを書けるようになります。
