import {Audio} from '@remotion/media';
import {interpolate, Sequence, staticFile} from 'remotion';
import type {Line} from './narration';

// 曲の音量。声の間は下げて、声を聞こえやすくする。
const FULL = 0.52;
const UNDER_VOICE = 0.17;
const FADE = 8;

type Props = {
  readonly lines: readonly Line[];
  // public/ の中の、声を置いたフォルダーと、曲・効果音のファイル。
  readonly voices: string;
  readonly music: string;
  readonly effects: string;
};

export const Sound = ({lines, voices, music, effects}: Props) => {
  const musicVolume = (frame: number) =>
    Math.min(
      ...lines.map(({at, frames}) =>
        interpolate(frame, [at - FADE, at, at + frames, at + frames + FADE], [FULL, UNDER_VOICE, UNDER_VOICE, FULL], {extrapolateLeft: 'clamp', extrapolateRight: 'clamp'}),
      ),
    );

  return (
    <>
      <Audio name="Music" src={staticFile(music)} volume={musicVolume} />
      <Audio name="Effects" src={staticFile(effects)} volume={0.4} />
      {lines.map(({id, at, frames}) => (
        <Sequence key={id} name={`Narration: ${id}`} from={at} durationInFrames={frames} layout="none">
          <Audio src={staticFile(`${voices}/${id}.ogg`)} />
        </Sequence>
      ))}
    </>
  );
};
