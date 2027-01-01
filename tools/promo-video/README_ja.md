# 紹介動画

[English](README.md) | 日本語

Manifold の紹介動画（1920×1080、30fps、62 秒、日本語のナレーション付き）を [Remotion](https://www.remotion.dev/) で作るプロジェクトです。

Node.js 22.18 以上と pnpm が必要です（効果音を作るスクリプトの TypeScript を、Node.js が直接実行します）。

```bash
cd tools/promo-video
pnpm install
pnpm run render   # out/manifold-promo.mp4 に書き出す
pnpm run studio   # ブラウザで確認・編集する
```

初回のレンダリングでは、Remotion が専用の Chrome をダウンロードします。

- **シーン**: `src/scenes/` に 1 シーン 1 ファイルで置いています。並べているのは `src/Promo.tsx` です。
- **タイミング**: シーンの長さと、音に合わせる動きの時点は `src/parts/timeline.ts` にあります。映像と音の両方がここを参照します。それ以外の細かい動きの時点は、各シーンに書いています。
- **音**: 曲、ナレーション、効果音を `src/parts/Sound.tsx` で重ねています。声の間は曲の音量を下げます。
  - **曲** (`public/music.ogg`): 音楽生成モデル [ACE-Step 1.5 XL Turbo](https://huggingface.co/ACE-Step/acestep-v15-xl-turbo-diffusers)（MIT ライセンス）で作り、小節単位でつないで 62 秒に合わせました。120bpm、ハ長調で、8 秒（題名）と 52 秒（比較表がそろうところ）に盛り上がりがあります。動画の長さを変えるときは、曲も作り直してください。
  - **ナレーション** (`public/narration/`): 台本と読み始める時点は `src/parts/narration.ts` にあります。直したら、[VOICEVOX](https://voicevox.hiroshiba.jp/) のエンジンを動かして `pnpm run narration` を実行します（起動のしかたは `scripts/generate-narration.ts` の先頭）。話者は玄野武宏で、**「VOICEVOX:玄野武宏(CV:ガロ)」の表記が必要**です。動画の最後に入れてあります。音声ファイルを別の用途で使うときも、同じ表記が必要です（[利用規約](https://virvoxproject.wixsite.com/official/voicevox%E3%81%AE%E5%88%A9%E7%94%A8%E8%A6%8F%E7%B4%84)）。
  - **効果音**: `scripts/generate-effects.ts` が合成します。`render` と `studio` が毎回作り直します。
- **字幕**: ナレーションと同じ内容を、画面の下に出します。文面は `src/parts/narration.ts` の `caption` です。各シーンは、下の端（y > 1000）に何も置かないようにしています。
- **画面に出る値**: ツール名と、結果のサイズ（1,241 → 173 バイト）は、公開の Petstore API に Manifold v1.33.1 をつないで得たものです。公開 API のデータは変わるので、同じ数値が再現するとは限りません。
- **製品の比較**: `src/scenes/Compare.tsx` の表は、2027年1月1日に各製品の公式文書で確認した内容です。製品を動かして比べたものではなく、「—」は記載が見つからなかったことを示します（機能がないという意味ではありません）。画面に「2027年1月時点」と書いてあるので、直さなくても使えます。表の内容を新しくするときは、確認し直して、画面の時期も直してください。
- **変わる情報**: 手を入れ続けなくても使えるよう、Manifold のバージョン、入手方法、リポジトリの URL は画面に出していません。
- **ロゴ**: `src/parts/Logo.tsx` に、マークと文字を図形として書いています。書体は使っていません。この動画のために作ったもので、商標の調査はしていません。

Remotion を使うときの手引き（Claude Code のスキル）は `.claude/skills/remotion-best-practices/` にあります。[remotion-dev/skills](https://github.com/remotion-dev/skills) から取り込んだもので、取り込んだ版はリポジトリ直下の `skills-lock.json` にあります。

動きと見た目は、[HyperFrames](https://github.com/heygen-com/hyperframes) と [agent-video-toolkit](https://github.com/digitalsamba/agent-video-toolkit) の指針（移動の緩急、画面内に理由のある転換など）に沿っています。コードは取り込んでいません。

Remotion は MIT ライセンスではありません。個人、従業員 3 人までの営利組織、非営利組織は無料で使えます。商用で使い始める前の評価も無料です。それ以外の営利組織には有償のライセンスが必要です（[Remotion のライセンス](https://www.remotion.dev/docs/license)）。
