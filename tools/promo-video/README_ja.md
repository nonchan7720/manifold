# 紹介動画

[English](README.md) | 日本語

Manifold の紹介動画（1920×1080、30fps、約 43 秒、日本語）を [Remotion](https://www.remotion.dev/) で作るプロジェクトです。

```bash
cd tools/promo-video
pnpm install
pnpm run render   # out/manifold-promo.mp4 に書き出す
pnpm run studio   # ブラウザで確認・編集する
```

初回のレンダリングでは、Remotion が専用の Chrome をダウンロードします。

- **シーン**: `src/scenes/` に 1 シーン 1 ファイルで置いています。並べているのは `src/Promo.tsx` です。
- **タイミング**: `src/parts/timeline.ts` にまとめています。映像と音の両方がここを参照します。
- **音**: 曲も効果音も `scripts/generate-audio.ts` が合成します。外部の素材は使っていません。`render` と `studio` が毎回作り直します。
- **画面に出る値**: ツール名と、結果のサイズ（1,241 → 173 バイト）は、公開の Petstore API に Manifold v1.33.1 をつないで得たものです。公開 API のデータは変わるので、同じ数値が再現するとは限りません。

Remotion を使うときの手引き（Claude Code のスキル）は `.claude/skills/remotion-best-practices/` にあります。[remotion-dev/skills](https://github.com/remotion-dev/skills) から取り込んだもので、取り込んだ版はリポジトリ直下の `skills-lock.json` にあります。

動きと見た目は、[HyperFrames](https://github.com/heygen-com/hyperframes) と [agent-video-toolkit](https://github.com/digitalsamba/agent-video-toolkit) の指針（移動の緩急、見出しの入り方を変える、画面内に理由のある転換など）に沿っています。コードは取り込んでいません。

Remotion は MIT ライセンスではありません。個人と従業員 3 人までの営利組織、非営利組織は無料で使えますが、それより大きい営利組織には有償のライセンスが必要です（[Remotion のライセンス](https://www.remotion.dev/docs/license)）。
