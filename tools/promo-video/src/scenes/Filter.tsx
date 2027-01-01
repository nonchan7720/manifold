import {AbsoluteFill, Easing, interpolate, spring, useCurrentFrame, useVideoConfig} from 'remotion';
import {CARD, FLOW, glow, MAIN, MAIN_LIGHT, SOFT} from '../parts/colors';
import {FadeIn} from '../parts/FadeIn';
import {Headline} from '../parts/Headline';
import {Stage} from '../parts/Stage';
import {FILTER} from '../parts/timeline';

// 公開の Petstore API を Manifold 経由で呼んだ結果（抜粋）。« » で囲んだところが、絞り込みで残る。
const RESULT = `{"items":[
  {«"id":939988939»,
   "category":{"id":1,"name":"Dogs"},
   «"name":"bella"»,
   "photoUrls":["https://example…"],
   "tags":[{"id":1,"name":"con…"}],
   "status":"available"},
  {«"id":448206731»,
   "category":{"id":1,"name":"Dogs"},
   «"name":"rex"», …`;
const PARTS = RESULT.split(/[«»]/).map((text, i) => ({text, keep: i % 2 === 1}));
const clamp = {extrapolateLeft: 'clamp', extrapolateRight: 'clamp'} as const;

const Json = ({filtered}: {readonly filtered: boolean}) => (
  <div style={{position: 'absolute', left: 130, top: 222, fontFamily: 'IBM Plex Mono', fontWeight: 500, fontSize: 48, lineHeight: 1.5, whiteSpace: 'pre', color: SOFT}}>
    {PARTS.map(({text, keep}, i) => (
      <span key={i} style={filtered ? (keep ? {color: FLOW, textShadow: glow(FLOW, 0.9)} : {opacity: 0.13}) : undefined}>
        {text}
      </span>
    ))}
  </div>
);

export const Filter = ({from}: {readonly from: number}) => {
  const frame = useCurrentFrame();
  const {fps} = useVideoConfig();
  // 光の帯が左から右へ通ると、要らない項目が消える。
  const scan = interpolate(frame, [FILTER.valve, FILTER.slim - 4], [-4, 104], {...clamp, easing: Easing.bezier(0.5, 0, 0.5, 1)});
  const away = interpolate(frame, [FILTER.slim, FILTER.slim + 16], [0, 1], {...clamp, easing: Easing.bezier(0.5, 0, 0.1, 1)});
  const bytes = Math.round(interpolate(frame, [FILTER.slim + 10, FILTER.slim + 44], [1241, 173], {...clamp, easing: Easing.bezier(0.3, 0, 0.1, 1)}));
  const big = spring({frame: frame - FILTER.slim - 2, fps, config: {damping: 16, stiffness: 120}});
  const landed = interpolate(frame, [FILTER.slim + 42, FILTER.slim + 46, FILTER.slim + 64], [0, 1, 0], clamp);

  return (
    <AbsoluteFill>
      <Stage from={from} light={[960, 620]} push={0.07}>
        <AbsoluteFill
          style={{
            transform: `perspective(1600px) translateZ(${-900 * away}px) rotateX(${14 * away}deg) rotateY(${-6 + frame * 0.05}deg)`,
            opacity: interpolate(frame, [FILTER.full - 10, FILTER.full], [0, 1], clamp) * (1 - away * 0.78),
            filter: away > 0 ? `blur(${away * 7}px)` : undefined,
            translate: `0 ${interpolate(frame, [FILTER.full - 10, FILTER.full + 20], [260, 0], {...clamp, easing: Easing.bezier(0.16, 1, 0.3, 1)})}px`,
          }}
        >
          <AbsoluteFill style={{clipPath: `inset(0 0 0 ${Math.max(0, scan)}%)`}}>
            <Json filtered={false} />
          </AbsoluteFill>
          <AbsoluteFill style={{clipPath: `inset(0 ${Math.max(0, 100 - scan)}% 0 0)`}}>
            <Json filtered />
          </AbsoluteFill>
          {scan > -4 && scan < 104 && (
            <div style={{position: 'absolute', left: `${scan}%`, top: 210, bottom: 30, width: 8, background: CARD, boxShadow: `0 0 50px 14px ${FLOW}, 0 0 140px 50px ${MAIN}`}} />
          )}
        </AbsoluteFill>
        <Headline name="Filter headline" lines={['返すのは、必要なフィールドだけ。']} accent="必要なフィールドだけ" style={{fontSize: 104, top: 60}} />
        <div
          style={{
            position: 'absolute',
            right: 110,
            top: 236,
            padding: '20px 34px 24px',
            borderRadius: 24,
            background: MAIN,
            border: `2px solid ${MAIN_LIGHT}`,
            boxShadow: glow(MAIN, 1, 90),
            color: CARD,
            fontFamily: 'IBM Plex Mono',
            fontWeight: 500,
            fontSize: 42,
            lineHeight: 1.5,
            whiteSpace: 'pre',
            transformOrigin: 'right top',
            scale: spring({frame: frame - FILTER.valve + 8, fps, config: {damping: 13, stiffness: 180}}),
          }}
        >
          {'_jmespath: items[]\n  .{id: id, name: name}'}
        </div>
        <div
          style={{
            position: 'absolute',
            left: 0,
            right: 0,
            top: 396,
            display: 'flex',
            justifyContent: 'center',
            alignItems: 'baseline',
            gap: 34,
            fontFamily: 'Barlow',
            fontWeight: 800,
            color: CARD,
            fontSize: 120,
            opacity: Math.min(1, big * 1.4),
            scale: 0.5 + 0.5 * big + 0.06 * landed,
          }}
        >
          <span style={{fontSize: 430, lineHeight: 0.9, letterSpacing: '-0.03em', fontVariantNumeric: 'tabular-nums', color: bytes === 173 ? FLOW : CARD, textShadow: glow(FLOW, 0.5 + 0.5 * landed, 120)}}>
            {bytes.toLocaleString('en-US')}
          </span>
          bytes
        </div>
        <FadeIn name="Ratio" at={FILTER.slim + 46} style={{left: 0, right: 0, top: 800, textAlign: 'center', color: CARD, fontSize: 60, fontWeight: 900}}>
          1,241 bytes から、およそ 1/7 に。
        </FadeIn>
        <FadeIn name="Measurement note" at={FILTER.slim + 46} style={{left: 0, right: 0, top: 892, textAlign: 'center', color: SOFT, fontSize: 30, fontWeight: 700}}>
          Petstore API の findpetsbystatus で実測
        </FadeIn>
      </Stage>
    </AbsoluteFill>
  );
};
