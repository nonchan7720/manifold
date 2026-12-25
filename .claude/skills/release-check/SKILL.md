---
name: release-check
description: リリース PR（release-please の「chore(main): release …」）の内容を確認し、直前のリリースからのデグレが無いかを調べて報告する。リリース PR で動く E2E（Upgrade E2E）の失敗を仕分けるときにも使う。「リリース PR を確認して」「デグレが無いか見て」「リリースしていい？」「Upgrade E2E が落ちた」で使用。
---

# リリース前のデグレ確認

リリース PR では、`.github/workflows/upgrade.yaml` が自動で動く。このスキルは、その結果を読み、自動の E2E では分からない部分を補って、リリースしてよいかの材料をそろえる。

リリース PR の承認とマージはオーナーが行う。頼まれていなければ、どちらもしない。

## 1. リリースの中身を確かめる

- リリース PR の変更が、`CHANGELOG.md`・`pkg/version/version.go`・`release-please/manifest.json`・`server.json` だけか。ガードレールのリリース PR なら、`guardrails/CHANGELOG.md` と `release-please/manifest.json` など。
- CHANGELOG と、直前のリリースからのコミット（`git log <タグ>..origin/main`）が合っているか。
- `docs/upgrading.md` と `docs/upgrading_ja.md` に、互換性に関わる変更が書かれているか。

## 2. 自動の E2E

リリース PR の「Upgrade E2E」の結果を見る。手元では次のように動かす（使い方と確認内容は `tests/upgrade/README_ja.md`）。

```bash
tests/upgrade/run.sh -v     # ゲートウェイ。意図した変更は "changed on purpose" と出る
tests/upgrade/kubernetes.sh -v   # k3d のクラスタでのローリングアップデートとロールバック
tests/upgrade/webmcp.sh     # ブラウザ拡張
```

`docker` が無いと、AWS のエミュレーターや Collector を使うテストは飛ばされる。結果に SKIP が無いかを見る。

クラウド環境では、`webmcp.sh` に `E2E_BROWSER=/opt/pw-browsers/chromium` を付ける。

失敗したら、次の順で仕分ける。

1. 直前のリリースと比べて何が変わったかを、差分とコミットから突き止める。
2. 利用者が困る変更なら、デグレとして直す。
3. 意図した変更なら、`docs/upgrading*.md` に書いてから、`tests/upgrade/known_changes_test.go` に足す。文書に無い変更を、一覧に足すだけで通さない。
4. どちらでもなくテストの不具合なら、テストを直す。

## 3. 直前のリリースのテストを、今のコードで動かす

今のテストは変更に合わせて書き換えられているので、約束していた動作が変わっても気付けない。元のテストを当てる。

```bash
export KUBEBUILDER_ASSETS=$(setup-envtest use 1.36.2 -p path)
.claude/skills/release-check/scripts/baseline-tests.sh
```

- 失敗した 1 件ごとに、意図した変更かを確かめる。テストが内部の構造（ストアのキー、非公開の関数）を直接見ているだけなら、利用者への影響は無い。
- `[build failed]` は、関数の引数などが変わったもの。`--keep` を付けて作業ディレクトリを残し、呼び出しだけを今のコードに合わせて実行する。期待値は変えない。

## 4. 独立したレビュー

差分を担当ごと（認証・edge・設定／ツール・ガードレール・依存の更新など）に分け、これまでの結論を渡さずに、別のエージェントに見てもらう。直前のリリースと今のバイナリを並べて動かして再現するよう頼む。

届いた指摘は、コードを読むか再現して確かめる。本物のデグレなら、**先に `tests/upgrade` に失敗するテストを足してから**直す。

E2E は AWS をエミュレーターで、Gemini・Azure・A2A エージェントを偽物で動かす。次のものは確かめられないので、毎回、差分に関係するかを見る。

- 本物の AWS・Gemini・Azure に特有の動作（認証情報の取得、上限、エラー、実際のモデルの出力）
- Vertex AI
- OPA による認可は `tests/runn` で確かめている。直前のリリースとは比べていない
- `kubernetes.sh` の構成に無いもの（Ingress、オートスケール、サイドカー）

## 5. 報告

次の順に書く。

1. デグレの有無と、リリースを止めるべきか
2. 見つけて直したもの
3. 意図した変更のうち、利用者の作業が要るもの
4. 確認できていないこと
