# Promotional video

English | [日本語](README_ja.md)

This project builds the promotional videos for Manifold (1920×1080, 30 fps, with Japanese narration and captions) with [Remotion](https://www.remotion.dev/). There are three.

| Video | Length | What it shows | Command |
| --- | --- | --- | --- |
| `Promo` | 62 seconds | The features, and a comparison with other products | `pnpm run render` |
| `Story` | 76 seconds | An engineer tells how connections piled up, an accident happened, and Manifold went in | `pnpm run render:story` |
| `Alice` | 71 seconds | The features as one story, about an employee named Alice and her AI | `pnpm run render:alice` |

You need Node.js 22.18 or later and pnpm (Node.js runs the TypeScript sound-effect script directly).

```bash
cd tools/promo-video
pnpm install
pnpm run render   # writes out/manifold-promo.mp4 (the table above has the commands for the other two)
pnpm run studio   # preview and edit in the browser
```

Remotion downloads its own Chrome the first time you render.

- **Scenes**: the feature scenes are in `src/scenes/`, and both `Promo` (`src/Promo.tsx`) and `Alice` (`src/alice/Alice.tsx`) use them. The scenes of `Story` are in `src/story/`, and the scenes only `Alice` uses are in `src/alice/`.
- **Timing**: scene lengths, and the moments that sound has to match, are in `src/parts/timeline.ts` (for `Promo`, and for the movement inside the feature scenes), `src/story/timeline.ts` and `src/alice/timeline.ts`. Both the picture and the sound read them. Other small timings are written in each scene.
- **Sound**: `src/parts/Sound.tsx` layers the music, the narration and the sound effects. The music gets quieter while the narrator speaks.
  - **Music** (`public/music.ogg`, `story-music.ogg`, `alice-music.ogg`): made with the music generation model [ACE-Step 1.5 XL Turbo](https://huggingface.co/ACE-Step/acestep-v15-xl-turbo-diffusers) (MIT license), then joined to fit each video. The bright parts are at 120 bpm in C major, and the music changes where the scenes do: at 8 seconds (the title) and 52 seconds (the comparison table) in `Promo`, and at the title in the other two. If you change the length of the video, remake the music too.
  - **Narration** (`public/narration/`, `public/story/`, `public/alice/`): the script and the start of each line are in `narration.ts` under `src/parts/`, `src/story/` and `src/alice/`. After you edit one, start the [VOICEVOX](https://voicevox.hiroshiba.jp/) engine and run `pnpm run narration` (add a folder name, as in `pnpm run narration story`, to remake only that video; the top of `scripts/generate-narration.ts` shows how to start the engine). The speaker is Kurono Takehiro, and **the credit "VOICEVOX:玄野武宏(CV:ガロ)" is required**. It is shown at the end of every video. If you use the audio files anywhere else, they need the same credit ([terms of use, in Japanese](https://virvoxproject.wixsite.com/official/voicevox%E3%81%AE%E5%88%A9%E7%94%A8%E8%A6%8F%E7%B4%84)).
  - **Sound effects**: `scripts/generate-effects.ts` synthesizes them. `render` and `studio` regenerate them every time.
- **Captions**: the narration is also shown at the bottom of the screen. The text is `caption` in the same `narration.ts` files as the script. Scenes keep the bottom edge (y > 1000) empty for it.
- **Values on screen**: the tool names and the result sizes (1,241 → 173 bytes) come from running Manifold v1.33.1 against the public Petstore API. The data behind that API changes, so you may not get the same numbers.
- **Fiction**: the events, the people and the in-house tool names in `Story` (such as `searchstock`) are made up. `/mcp/billing` and `/mcp/hr` in `Alice` are examples too.
- **Wording**: Manifold gives each server its own URL by design, so the videos avoid phrases such as "a single entrance" that suggest everything shares one URL.
- **Product comparison**: the table in `src/scenes/Compare.tsx` was checked against each product's official documentation on January 1, 2027. The products were not run, and "—" means no mention was found, not that the feature is missing. The screen says "as of January 2027", so the video can be used without updating it. If you do refresh the table, check every product again and change the month on screen.
- **Information that changes**: the video shows no Manifold version, install command or repository URL, so it can be used without upkeep.
- **Logo**: `src/parts/Logo.tsx` holds the mark and the lettering as shapes, without a font. They were made for this video, and no trademark search has been done.

The Remotion guidance for Claude Code (a skill) is in `.claude/skills/remotion-best-practices/`. It was copied from [remotion-dev/skills](https://github.com/remotion-dev/skills); `skills-lock.json` at the repository root records the version.

Motion and look follow the guidance in [HyperFrames](https://github.com/heygen-com/hyperframes) and [agent-video-toolkit](https://github.com/digitalsamba/agent-video-toolkit), such as easing by role and giving each transition a cause on screen. No code was copied from either.

Remotion is not MIT-licensed. Individuals, for-profit organizations with up to 3 employees and non-profits can use it for free, and so can anyone evaluating it before commercial use; other for-profit organizations need a paid license (see the [Remotion license](https://www.remotion.dev/docs/license)).
