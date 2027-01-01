# Promotional video

English | [日本語](README_ja.md)

This project builds the promotional video for Manifold (1920×1080, 30 fps, about 43 seconds, in Japanese) with [Remotion](https://www.remotion.dev/).

```bash
cd tools/promo-video
pnpm install
pnpm run render   # writes out/manifold-promo.mp4
pnpm run studio   # preview and edit in the browser
```

Remotion downloads its own Chrome the first time you render.

- **Scenes**: one file per scene in `src/scenes/`, put in order by `src/Promo.tsx`.
- **Timing**: kept in `src/parts/timeline.ts`, which both the picture and the sound read.
- **Sound**: `scripts/generate-audio.ts` synthesizes the music and the sound effects. No external audio is used. `render` and `studio` regenerate it every time.
- **Values on screen**: the tool names and the result sizes (1,241 → 173 bytes) come from running Manifold v1.33.1 against the public Petstore API. The data behind that API changes, so you may not get the same numbers.

The Remotion guidance for Claude Code (a skill) is in `.claude/skills/remotion-best-practices/`. It was copied from [remotion-dev/skills](https://github.com/remotion-dev/skills); `skills-lock.json` at the repository root records the version.

Motion and look follow the guidance in [HyperFrames](https://github.com/heygen-com/hyperframes) and [agent-video-toolkit](https://github.com/digitalsamba/agent-video-toolkit), such as easing by role, varying how headlines enter and giving each transition a cause on screen. No code was copied from either.

Remotion is not MIT-licensed. Individuals, for-profit organizations with up to 3 employees and non-profits can use it for free; larger for-profit organizations need a paid license (see the [Remotion license](https://www.remotion.dev/docs/license)).
