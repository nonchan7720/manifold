import type {CSSProperties, ReactNode} from 'react';
import {AbsoluteFill, Easing, interpolate, useCurrentFrame} from 'remotion';
import {CARD, FLOW, MAIN, MAIN_DEEP, NIGHT_UP} from './colors';
import {FadeIn} from './FadeIn';
import {Logo} from './Logo';
import {Pattern} from './Pattern';
import {pulseAt} from './Stage';

type Props = {
  readonly from: number;
  readonly logoHeight: number;
  readonly logoTop: number;
  readonly drawAt: number;
  // ロゴの下の一言。縦の位置と書体は lineStyle で渡す。
  readonly lineAt: number;
  readonly lineStyle: CSSProperties;
  readonly children: ReactNode;
};

const clamp = {extrapolateLeft: 'clamp', extrapolateRight: 'clamp'} as const;

// 青い画面の中央に、ロゴと一言だけを置く（題名と締め）。ロゴが組み上がる瞬間に、光の輪が広がる。
export const Cover = ({from, logoHeight, logoTop, drawAt, lineAt, lineStyle, children}: Props) => {
  const frame = useCurrentFrame();
  const center = logoTop + logoHeight / 2;
  const settle = interpolate(frame, [0, 40], [1.16, 1], {...clamp, easing: Easing.bezier(0.16, 1, 0.3, 1)});
  const shine = interpolate(frame, [drawAt + 30, drawAt + 62], [-30, 130], clamp);

  return (
    <AbsoluteFill style={{color: CARD, background: MAIN}}>
      <AbsoluteFill style={{scale: settle + frame * 0.0006}}>
        <Pattern />
      </AbsoluteFill>
      <AbsoluteFill style={{background: `radial-gradient(1000px 620px at 960px ${center}px, ${FLOW}, transparent 70%)`, opacity: 0.16 + 0.12 * pulseAt(frame, from)}} />
      <AbsoluteFill style={{background: `radial-gradient(1400px 860px at 50% 50%, transparent 45%, ${NIGHT_UP})`, opacity: 0.6}} />
      <svg width={1920} height={1080} style={{position: 'absolute'}}>
        {[0, 6, 12].map((delay) => {
          const t = interpolate(frame, [drawAt + 12 + delay, drawAt + 48 + delay], [0, 1], {...clamp, easing: Easing.out(Easing.cubic)});
          return <circle key={delay} cx={960} cy={center} r={200 + t * 1000} fill="none" stroke={CARD} strokeWidth={14 * (1 - t)} opacity={t > 0 ? (1 - t) * 0.6 : 0} />;
        })}
      </svg>
      <div style={{position: 'absolute', left: 960, top: logoTop, translate: '-50% 0', scale: 1 + frame * 0.0004}}>
        <Logo height={logoHeight} drawAt={drawAt} />
        {/* ロゴの上だけを横切る光。 */}
        <div style={{position: 'absolute', inset: 0, maskImage: `linear-gradient(105deg, transparent ${shine - 14}%, black ${shine}%, transparent ${shine + 14}%)`}}>
          <Logo height={logoHeight} drawAt={drawAt} color={FLOW} />
        </div>
      </div>
      <FadeIn name="Line" at={lineAt} style={{left: 960, translate: '-50% 0', textShadow: `0 4px 30px ${MAIN_DEEP}`, ...lineStyle}}>
        {children}
      </FadeIn>
    </AbsoluteFill>
  );
};
