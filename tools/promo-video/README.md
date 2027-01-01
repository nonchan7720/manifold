# Promotional video

English | [日本語](README_ja.md)

This project builds the promotional video for Manifold (1920×1080, 30 fps, 62 seconds, with Japanese narration) with [Remotion](https://www.remotion.dev/).

You need Node.js 22.18 or later and pnpm (Node.js runs the TypeScript sound-effect script directly).

```bash
cd tools/promo-video
pnpm install
pnpm run render   # writes out/manifold-promo.mp4
pnpm run studio   # preview and edit in the browser
```

Remotion downloads its own Chrome the first time you render.

- **Scenes**: one file per scene in `src/scenes/`, put in order by `src/Promo.tsx`.
- **Timing**: scene lengths, and the moments that sound has to match, are in `src/parts/timeline.ts`, which both the picture and the sound read. Other small timings are written in each scene.
- **Sound**: `src/parts/Sound.tsx` layers the music, the narration and the sound effects. The music gets quieter while the narrator speaks.
  - **Music** (`public/music.ogg`): made with the music generation model [ACE-Step 1.5 XL Turbo](https://huggingface.co/ACE-Step/acestep-v15-xl-turbo-diffusers) (MIT license), then joined bar by bar to fit 62 seconds. It is at 120 bpm in C major, and lifts at 8 seconds (the title) and 52 seconds (when the comparison table is complete). If you change the length of the video, remake the music too.
  - **Narration** (`public/narration/`): the script and the start of each line are in `src/parts/narration.ts`. After you edit it, start the [VOICEVOX](https://voicevox.hiroshiba.jp/) engine and run `pnpm run narration` (the top of `scripts/generate-narration.ts` shows how to start the engine). The speaker is Kurono Takehiro, and **the credit "VOICEVOX:玄野武宏(CV:ガロ)" is required**. It is shown at the end of the video. If you use the audio files anywhere else, they need the same credit ([terms of use, in Japanese](https://virvoxproject.wixsite.com/official/voicevox%E3%81%AE%E5%88%A9%E7%94%A8%E8%A6%8F%E7%B4%84)).
  - **Sound effects**: `scripts/generate-effects.ts` synthesizes them. `render` and `studio` regenerate them every time.
- **Captions**: the narration is also shown at the bottom of the screen. The text is `caption` in `src/parts/narration.ts`. Scenes keep the bottom edge (y > 1000) empty for it.
- **Values on screen**: the tool names and the result sizes (1,241 → 173 bytes) come from running Manifold v1.33.1 against the public Petstore API. The data behind that API changes, so you may not get the same numbers.
- **Product comparison**: the table in `src/scenes/Compare.tsx` was checked against each product's official documentation on January 1, 2027. The products were not run, and "—" means no mention was found, not that the feature is missing. The screen says "as of January 2027", so the video can be used without updating it. If you do refresh the table, check every product again and change the month on screen.
- **Information that changes**: the video shows no Manifold version, install command or repository URL, so it can be used without upkeep.
- **Logo**: `src/parts/Logo.tsx` holds the mark and the lettering as shapes, without a font. They were made for this video, and no trademark search has been done.

The Remotion guidance for Claude Code (a skill) is in `.claude/skills/remotion-best-practices/`. It was copied from [remotion-dev/skills](https://github.com/remotion-dev/skills); `skills-lock.json` at the repository root records the version.

Motion and look follow the guidance in [HyperFrames](https://github.com/heygen-com/hyperframes) and [agent-video-toolkit](https://github.com/digitalsamba/agent-video-toolkit), such as easing by role and giving each transition a cause on screen. No code was copied from either.

Remotion is not MIT-licensed. Individuals, for-profit organizations with up to 3 employees and non-profits can use it for free, and so can anyone evaluating it before commercial use; other for-profit organizations need a paid license (see the [Remotion license](https://www.remotion.dev/docs/license)).
