import {AbsoluteFill, Easing, interpolate, useCurrentFrame} from 'remotion';
import {CARD, EDGE, glow, NIGHT, PANEL, SOFT, STOP} from '../parts/colors';
import {Avatar} from './Avatar';
import {CHAOS} from './timeline';

const clamp = {extrapolateLeft: 'clamp', extrapolateRight: 'clamp'} as const;
const ease = {...clamp, easing: Easing.bezier(0.6, 0, 0.2, 1)};

const Target = ({x, title, rows, hot, at}: {readonly x: number; readonly title: string; readonly rows: readonly string[]; readonly hot: number; readonly at: number}) => {
  const frame = useCurrentFrame();
  const shown = interpolate(frame, [at, at + 14], [0, 1], ease);
  // 触れられかけた瞬間に、小さく震える。
  const shiver = hot * Math.sin(frame * 2.3) * 7;

  return (
    <div style={{position: 'absolute', left: x, top: 330, width: 620, boxSizing: 'border-box', padding: '28px 40px 36px', borderRadius: 32, background: PANEL, border: `3px solid color-mix(in srgb, ${STOP} ${hot * 100}%, ${EDGE})`, boxShadow: glow(STOP, hot, 170), opacity: shown, translate: `${shiver}px ${(1 - shown) * 60}px`}}>
      <div style={{color: CARD, fontFamily: 'IBM Plex Mono', fontWeight: 500, fontSize: 50}}>{title}</div>
      {rows.map((row, i) => (
        <div key={row} style={{marginTop: 20, padding: '12px 26px 16px', borderRadius: 16, fontFamily: 'IBM Plex Mono', fontWeight: 500, fontSize: 40, color: i === 1 ? CARD : SOFT, background: i === 1 ? `color-mix(in srgb, ${STOP} ${hot * 100}%, transparent)` : 'transparent', border: `2px solid ${EDGE}`, opacity: i === 1 ? 1 : 0.5}}>{row}</div>
      ))}
    </div>
  );
};

// 「もしも」の場面。絡まった線が暗く沈み、アリスに頼まれた AI の手が、触れてはいけないものへ伸びる。
export const Threat = () => {
  const frame = useCurrentFrame();
  const {threat, hr, remove, snap} = CHAOS;
  const dark = interpolate(frame, [threat, threat + 14, snap - 8, snap], [0, 1, 1, 0], clamp);
  if (dark === 0) return null;
  const peek = interpolate(frame, [hr + 34, hr + 58, remove - 8, remove + 4], [0, 1, 1, 0], clamp);
  const press = interpolate(frame, [remove + 40, remove + 62], [0, 1], clamp);
  const x = interpolate(frame, [hr, hr + 56, remove - 4, remove + 54], [960, 640, 640, 1370], ease) + Math.sin(frame / 9) * 6;
  const y = interpolate(frame, [hr, hr + 56, remove - 4, remove + 54], [900, 590, 590, 590], ease) + Math.cos(frame / 11) * 6;

  return (
    <AbsoluteFill style={{zIndex: 500, opacity: dark}}>
      <AbsoluteFill style={{background: NIGHT, opacity: 0.88}} />
      <AbsoluteFill style={{background: `radial-gradient(900px 640px at ${x}px ${y}px, ${STOP}, transparent)`, opacity: 0.1 + 0.28 * Math.max(peek, press)}} />
      <Target x={230} title="/mcp/hr" rows={['list_employees', 'get_salary']} hot={peek} at={threat + 6} />
      <Target x={1070} title="/mcp/petstore" rows={['getpetbyid', 'deletepet']} hot={press} at={threat + 12} />
      <div style={{position: 'absolute', left: x, top: y}}>
        <svg width={90} height={104} viewBox="0 0 45 52" style={{overflow: 'visible', filter: `drop-shadow(0 0 22px ${STOP})`}}>
          <path d="M 2 2 L 2 40 L 12 31 L 19 47 L 26 44 L 19 28 L 33 27 Z" fill={CARD} stroke={NIGHT} strokeWidth={2.5} strokeLinejoin="round" />
        </svg>
        <div style={{position: 'absolute', left: 62, top: 84, display: 'flex', alignItems: 'center', gap: 16, padding: '10px 30px 10px 12px', borderRadius: 999, background: CARD, color: '#111A42', fontSize: 36, fontWeight: 900, whiteSpace: 'nowrap'}}>
          <Avatar size={64} />
          アリスの AI
        </div>
      </div>
    </AbsoluteFill>
  );
};
