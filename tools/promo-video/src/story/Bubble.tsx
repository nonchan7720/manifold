import type {CSSProperties} from 'react';
import {interpolate, spring, useCurrentFrame, useVideoConfig} from 'remotion';
import {CARD, INK, MAIN} from '../parts/colors';

type Props = {
  readonly at: number;
  readonly who: string;
  readonly text: string;
  readonly color: string;
  // 自分の返事は、右寄せの青い吹き出しにする。
  readonly mine?: boolean;
  readonly style?: CSSProperties;
};

// チャットの吹き出し。届いた瞬間に弾んで現れる。
export const Bubble = ({at, who, text, color, mine = false, style}: Props) => {
  const frame = useCurrentFrame();
  const {fps} = useVideoConfig();
  const pop = spring({frame: frame - at, fps, config: {damping: 13, stiffness: 190}});
  if (frame < at) return null;

  return (
    <div style={{position: 'absolute', display: 'flex', flexDirection: mine ? 'row-reverse' : 'row', alignItems: 'flex-end', gap: 20, whiteSpace: 'nowrap', ...style}}>
      <div
        style={{
          width: 92,
          height: 92,
          borderRadius: 999,
          background: color,
          color: INK,
          fontSize: 42,
          fontWeight: 900,
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'center',
          scale: pop,
        }}
      >
        {who.slice(0, 1)}
      </div>
      <div
        style={{
          padding: '18px 38px 26px',
          borderRadius: mine ? '40px 40px 8px 40px' : '40px 40px 40px 8px',
          background: mine ? MAIN : CARD,
          color: mine ? CARD : INK,
          boxShadow: '0 24px 60px rgba(6, 10, 32, 0.45)',
          transformOrigin: mine ? 'right bottom' : 'left bottom',
          scale: pop,
          opacity: interpolate(frame, [at, at + 3], [0, 1], {extrapolateRight: 'clamp'}),
        }}
      >
        <div style={{fontSize: 27, fontWeight: 700, opacity: 0.66}}>{who}</div>
        <div style={{fontSize: 46, fontWeight: 900, lineHeight: 1.3, whiteSpace: 'pre'}}>{text}</div>
      </div>
    </div>
  );
};
