---
name: stacked-pr
description: 複数の PR を GitHub の stacked PR（stack）としてつなげる。1 つの作業から 2 つ以上の PR を出すとき、まだマージされていない自分の PR の続きを別の PR にするとき、大きな変更を分けて出すときは、頼まれなくても必ず使う。既にある PR を stack にする、stack に足す・外す、stack の PR を更新するときにも使う。「stacked PR にして」「PR を分けて」「続きの PR を作って」「PR を積んで」で使用。
---

# stacked PR

stack は、下の PR のブランチを、上の PR の base にしてつなげたもの。PR の説明に「#123 の続き」と書いたり、base を変えたりしただけでは、stack にならない。**REST API で登録するところまで行う。**

同じ作業から出す PR は、内容が独立していても stack にする。次の場合だけ、`main` から別々に切る。

- オーナーに、別々にするよう言われた
- 下になる PR が、別のセッションや他の人のもの。積んでよいかを先に確かめる

## 1. 順番を決める

下の PR から順にマージされ、上の PR だけを先にマージすることはできない。

- 依存されるものを下に置く
- 依存が無ければ、仕上がっているものを下、判断待ちや直しが続きそうなものを上に置く

## 2. ブランチを積む

上のブランチは、必ず**下のブランチの先頭から**切る。

```bash
git fetch origin <下のブランチ>
git checkout -b <上のブランチ> origin/<下のブランチ>
```

マージには、stack のブランチの間の履歴が一直線であることが必要。`main` から別々に切ったものを後からつなげると、ここで手間が増える（5 の方法で取り込む）。2 つ目の PR が要ると分かった時点で、積んで作る。

push の前に、上の差分に下の変更が混ざっていないかを見る。

```bash
git diff --stat origin/<下のブランチ>...HEAD
```

## 3. PR を作り、stack に登録する

`gh pr` や `gh stack` が使えない環境（クラウドのセッションなど）でも、`gh api` で同じことができる。

```bash
R=repos/nonchan7720/manifold

# 上の PR は、base を下のブランチにして作る
gh api "$R/pulls" -f title='<タイトル>' -f head=<上のブランチ> -f base=<下のブランチ> \
  -F draft=true -F body=@<本文のファイル> --jq '.number'

# 下の PR が、もう stack に入っているか（入っていれば番号、無ければ null）
gh api "$R/pulls/<下の PR>" --jq '.stack.number'

# 入っていない: 下から上の順に並べて、新しく作る
gh api -X POST "$R/stacks" --input - <<<'{"pull_requests":[<下の PR>,<上の PR>]}'

# 入っている: 足す PR だけを渡して、いちばん上に積む
gh api -X POST "$R/stacks/<stack の番号>/add" --input - <<<'{"pull_requests":[<上の PR>]}'
```

- stack の番号は、PR の番号とは別のもの。`.stack.number` で調べる
- 422 は、つながっていないときに返る。各 PR の base が、1 つ下の PR の head と同じかを見る
- 既にある PR の base は、`gh api -X PATCH "$R/pulls/<番号>" -f base=<下のブランチ>` で変える

## 4. 確かめる

```bash
gh api "$R/stacks/<stack の番号>" \
  --jq '.pull_requests[] | [.number, .base.ref, .head.ref, .state, .draft] | @tsv'
gh api "$R/pulls/<上の PR>/files?per_page=100" --jq '.[].filename'
```

順番と base が意図どおりで、上の PR に下の変更が出ていないこと。必須のチェックと承認は、どの PR も stack の base（ふつうは `main`）の規則で判定される。

オーナーには、どれが下か、なぜその順番か、stack の番号を伝える。

## 5. 下の PR を直したとき

下のブランチに push すると、上のブランチは古い先頭の上に残る。次のどれかで、下の先頭を上に取り込む。上にさらに PR があれば、下から順に 1 つずつ行う。

- **下のブランチを上にマージする**（ふだんはこれ）。force-push が要らない。`main` から別々に切ったブランチを後からつなげるときも、同じ方法でよい。

  ```bash
  git checkout <上のブランチ> && git merge --no-edit origin/<下のブランチ> && git push
  ```

  #681 はこの方法でつなげ、チェックの成功後に `mergeable_state` が `clean` になった
- **積み直す（rebase する）**。マージ画面の「Rebase stack」ボタンか、手元の `gh stack rebase` と `gh stack push`。どちらも force-push になるので、オーナーに頼まれたときだけ行う。マージしても「Rebase stack」が出て進めないときは、ボタンを押してもらうよう伝える

取り込んだあとは、`gh api "$R/pulls/<上の PR>" --jq '.mergeable_state'` を見る。`blocked` は、必須のチェックの実行中や、承認が足りないときにも出る。

下の直しが続いている間は、そのたびに取り込まず、落ち着いてから 1 回で行う。

## 6. マージと、stack の解除

承認とマージはオーナーが行う。

- 下の PR がマージされると、次の PR は base が `main` に変わり、自動で積み直される。その後に上のブランチで作業するときは、先に `git fetch` して、手元を `origin` に合わせる
- 途中の PR をマージすると、その下もすべて一緒にマージされる
- 途中の PR を閉じると、上の PR はマージできなくなる。順番を変えるときや途中を抜くときは、`gh api -X POST "$R/stacks/<stack の番号>/unstack"` で解除して、作り直す。解除しても PR は残る
- API でマージするよう頼まれたときは、stack に対応した非同期のマージを使う。従来の `PUT .../pulls/<番号>/merge` は使えない

公式の説明: <https://docs.github.com/en/rest/pulls/stacks>、<https://docs.github.com/en/pull-requests/reference/stacked-pull-requests>
