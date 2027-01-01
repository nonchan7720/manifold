import {Audio} from '@remotion/media';
import {interpolate, Sequence, staticFile} from 'remotion';
import {NARRATION} from './narration';
import {COMPARE, SCENES} from './timeline';

// 曲の音量。声の間と、比較表で音階が上がる間は下げて、それぞれを聞こえやすくする。
const FULL = 0.52;
const UNDER_VOICE = 0.17;
const UNDER_SCALE = 0.26;
const FADE = 8;

const dips = [
  ...NARRATION.map(({at, frames}) => ({from: at, to: at + frames, level: UNDER_VOICE})),
  {from: SCENES.compare.from + COMPARE.row, to: SCENES.compare.from + COMPARE.done - FADE, level: UNDER_SCALE},
];
const musicVolume = (frame: number) =>
  Math.min(
    ...dips.map(({from, to, level}) =>
      interpolate(frame, [from - FADE, from, to, to + FADE], [FULL, level, level, FULL], {extrapolateLeft: 'clamp', extrapolateRight: 'clamp'}),
    ),
  );

export const Sound = () => (
  <>
    <Audio name="Music" src={staticFile('music.ogg')} volume={musicVolume} />
    <Audio name="Effects" src={staticFile('effects.wav')} volume={0.4} />
    {NARRATION.map(({id, at, frames}) => (
      <Sequence key={id} name={`Narration: ${id}`} from={at} durationInFrames={frames} layout="none">
        <Audio src={staticFile(`narration/${id}.ogg`)} />
      </Sequence>
    ))}
  </>
);
