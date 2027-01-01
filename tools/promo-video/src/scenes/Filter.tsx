import {AbsoluteFill, Easing, Interactive, interpolate, spring, useCurrentFrame, useVideoConfig} from 'remotion';
import {FadeIn} from '../parts/FadeIn';
import {Headline} from '../parts/Headline';
import {Flange, Fuel, PipeBody} from '../parts/Pipe';
import {FILTER} from '../parts/timeline';
import {CARD, FLOW, INK, MAIN, PAPER, SHADOW, SOFT} from '../parts/colors';

// 公開の Petstore API を Manifold 経由で呼んだ結果（抜粋）。
const FULL = `{"items":[
 {"id":939988939,
  "category":{"id":1,"name":"Dogs"},
  "name":"bella",
  "photoUrls":["https://example…"],
  "tags":[{"id":1,"name":"con…"}],
  "status":"available"},
 {"id":448206731,
  "category":{"id":1,"name":"Dogs"},
  "name":"rex", …`;

const SLIM = `[{"id":939988939,
  "name":"bella"},
 {"id":448206731,
  "name":"rex"}, …`;

// 結果はバックエンド（右）から呼び出し元（左）へ流れる。
const PIPE = 'M 1920 560 H 0';

// 絞り込みで減っていくサイズ。
const Bytes = () => {
  const frame = useCurrentFrame();
  const value = interpolate(frame, [FILTER.slim + 10, FILTER.slim + 44], [1241, 173], {
    easing: Easing.bezier(0.3, 0, 0.1, 1),
    extrapolateLeft: 'clamp',
    extrapolateRight: 'clamp',
  });
  return <span style={{fontVariantNumeric: 'tabular-nums'}}>{Math.round(value).toLocaleString('en-US')}</span>;
};

export const Filter = () => {
  const frame = useCurrentFrame();
  const {fps} = useVideoConfig();

  return (
    <AbsoluteFill style={{backgroundColor: PAPER}}>
      <Headline name="Filter headline" enter="wipe">
        返すのは、必要なフィールドだけ。
      </Headline>
      <svg width={1920} height={1080} style={{position: 'absolute'}}>
        <PipeBody d={PIPE} />
        <Fuel d={PIPE} />
        <Flange x={720} y={560} />
        <Flange x={1080} y={560} />
      </svg>
      <Interactive.Div
        name="Full result"
        style={{
          position: 'absolute',
          left: 1130,
          top: 290,
          width: 670,
          height: 540,
          boxSizing: 'border-box',
          padding: '26px 32px',
          background: INK,
          color: SOFT,
          borderRadius: 24,
          fontFamily: 'IBM Plex Mono',
          fontWeight: 500,
          fontSize: 28,
          lineHeight: 1.7,
          whiteSpace: 'pre',
          overflow: 'hidden',
          translate: interpolate(frame, [FILTER.full, FILTER.full + 24], ['900px 0px', '0px 0px'], {
            easing: Easing.bezier(0.16, 1, 0.3, 1),
            extrapolateLeft: 'clamp',
            extrapolateRight: 'clamp',
          }),
        }}
      >
        {FULL}
      </Interactive.Div>
      <div
        style={{
          position: 'absolute',
          left: 655,
          top: 478,
          width: 440,
          height: 164,
          boxSizing: 'border-box',
          background: MAIN,
          color: CARD,
          boxShadow: SHADOW,
          borderRadius: 24,
          display: 'flex',
          flexDirection: 'column',
          alignItems: 'center',
          justifyContent: 'center',
          fontFamily: 'IBM Plex Mono',
          fontWeight: 500,
          scale: spring({frame: frame - FILTER.valve, fps, config: {damping: 14, stiffness: 180}}),
        }}
      >
        <div style={{fontSize: 30, lineHeight: 1.5}}>_jmespath: items[]</div>
        <div style={{fontSize: 30, lineHeight: 1.5}}>{'.{id: id, name: name}'}</div>
      </div>
      <Interactive.Div
        name="Filtered result"
        style={{
          position: 'absolute',
          left: 120,
          top: 440,
          width: 500,
          height: 240,
          boxSizing: 'border-box',
          padding: '24px 32px',
          background: INK,
          color: FLOW,
          borderRadius: 24,
          fontFamily: 'IBM Plex Mono',
          fontWeight: 500,
          fontSize: 28,
          lineHeight: 1.7,
          whiteSpace: 'pre',
          scale: spring({frame: frame - FILTER.slim, fps, config: {damping: 22, stiffness: 160}}),
          transformOrigin: 'right center',
        }}
      >
        {SLIM}
      </Interactive.Div>
      <FadeIn
        name="Full size"
        at={FILTER.full + 16}
        style={{
          left: 1130,
          top: 856,
          fontFamily: 'Barlow',
          fontWeight: 700,
          fontSize: 76,
        }}
      >
        1,241 bytes
      </FadeIn>
      <FadeIn
        name="Filtered size"
        at={FILTER.slim + 8}
        style={{
          left: 120,
          top: 712,
          fontFamily: 'Barlow',
          fontWeight: 800,
          fontSize: 150,
          lineHeight: 1,
        }}
      >
        <Bytes /> bytes
      </FadeIn>
      <FadeIn
        name="Measurement note"
        at={FILTER.slim + 44}
        style={{
          left: 126,
          top: 890,
          fontWeight: 700,
          fontSize: 34,
        }}
      >
        Petstore API の findpetsbystatus で実測
      </FadeIn>
    </AbsoluteFill>
  );
};
