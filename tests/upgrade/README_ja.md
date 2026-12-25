[English](README.md)

# アップグレードのテスト

直前のリリースと、手元のコードからビルドしたゲートウェイを並べて動かし、アップグレードした利用者が気付く違いがあれば失敗するテストです。CI では、リリース PR のたびと、このテスト自体を変えたときに実行します（`.github/workflows/upgrade.yaml`）。

| コマンド | 確認内容 |
| -------- | -------- |
| `make upgrade`（`tests/upgrade/run.sh`） | 応答、ログイン、生成したカタログ、ガードレールによるファイルの検査、保存データ |
| `make upgrade-webmcp`（`tests/upgrade/webmcp.sh`） | 版の違うブラウザ拡張とゲートウェイの組み合わせ（本物のブラウザを使う） |

直前のリリースは、`release-please/manifest.json` のバージョン以下で、最も新しい `vX.Y.Z` のタグです（保守用のブランチは、同じ系列のリリースと比べます）。別の版と比べるときは `BASELINE` を指定します。

```bash
BASELINE=v1.31.0 tests/upgrade/run.sh -run TestStoredData -v
```

`run.sh` には `go` と `git`（タグを取得済みのもの）が必要です。`webmcp.sh` には、さらに `node`・`pnpm`・`curl`、画面が無ければ `xvfb-run`、Playwright の Chromium（`.claude/skills/webmcp-e2e/scripts` で `pnpm install --frozen-lockfile && pnpm exec playwright install chromium`）が必要です。別の Chromium を使うなら `E2E_BROWSER` にパスを指定します。Google Chrome は `--load-extension` を無視するので使えません。ログとスクリーンショットは `tests/upgrade/tmp/` に書き出されます。

## 確認していること

| テスト | 確認のしかた |
| ------ | ------------ |
| `TestResponses` | 両方に同じ要求を送り、ステータス・ヘッダー・本文を比べる。OpenAPI・`http`・`stdio` のバックエンド、資格情報の渡し方、応答の種類、拒否される要求を一通り含む |
| `TestLogin` | OAuth のメタデータと、上流の認可サーバーへ送る内容を比べる。クライアントを設定した場合と、自動検出の場合 |
| `TestCheckedFiles` | リリース済みの最新の `manifold-guardrail` を使い、通るファイルと拒否されるファイルを比べる。`storage` の有無の両方 |
| `TestGeneratedCatalog` | 片方が生成した `tools.file` を、もう片方で読む |
| `TestStoredData` | クライアントの登録、途中のログイン、認可コード、トークン、ペアリングを片方で作り、もう片方で使う。再起動・アップグレード・ロールバック・ローリングアップデートを、SQLite と Redis で確かめる |
| `webmcp.sh` | 拡張をペアリングしてページのツールを呼ぶ。両方が新しい場合、ゲートウェイだけ新しい場合、拡張だけ新しい場合 |

上流（MCP と OpenAPI のバックエンド、認可サーバー、S3）は、`upstream_test.go` の偽物です。ゲートウェイは、公式の Docker イメージと同じ条件で動かします。

## 失敗したとき

まずデグレを疑います。意図した変更なら、`docs/upgrading.md` と `docs/upgrading_ja.md` に書いたうえで、`known_changes_test.go` の `knownChanges` に、理由と期待する結果を足します。実際の結果と合わなくなった項目も失敗になるので、一覧が後のデグレを隠すことはありません。項目は直前のリリースの版ごとに持ち、次のリリースが出ると使われなくなります。
