import {AbsoluteFill, Easing, interpolate, useCurrentFrame} from 'remotion';
import {CARD, EDGE, glow, MAIN_LIGHT, NIGHT, PANEL, SOFT, STOP} from '../parts/colors';
import {FadeIn} from '../parts/FadeIn';
import {Stage} from '../parts/Stage';
import {DayChip} from './DayChip';
import {ChatScreen, Office} from './Office';
import {STORY} from './timeline';

const clamp = {extrapolateLeft: 'clamp', extrapolateRight: 'clamp'} as const;

const AlertScreen = () => (
  <>
    <rect width={660} height={384} fill="#3A0A22" />
    <path d="M 330 62 L 424 222 H 236 Z" fill="none" stroke={STOP} strokeWidth={18} strokeLinejoin="round" />
    <path d="M 330 116 V 166 M 330 190 V 194" stroke={STOP} strokeWidth={18} strokeLinecap="round" />
    <text x={330} y={312} textAnchor="middle" fill={CARD} fontSize={44} fontWeight={900}>
      顧客データ 0 件
    </text>
  </>
);

// 金曜の深夜。電話が鳴り、画面が赤く染まる。
export const Night = () => {
  const frame = useCurrentFrame();
  const since = frame - STORY.alert;
  const on = since >= 0;
  // 2 回ずつ震える着信。
  const ringing = on && since % 44 < 30 ? 1 : 0;
  const red = on ? 0.55 + 0.45 * Math.cos((since / 22) * Math.PI) : 0;
  const t = interpolate(frame, [0, 215], [0, 1]);
  const jolt = on ? interpolate(since, [0, 12], [1, 0], clamp) : 0;

  return (
    <AbsoluteFill style={{translate: `${Math.sin(frame * 2.4) * 16 * jolt}px ${Math.cos(frame * 3.1) * 10 * jolt}px`}}>
      <Office hour={23.78} light={on ? STOP : MAIN_LIGHT} screen={on ? <AlertScreen /> : <ChatScreen count={4} />} ringing={ringing} camera={{zoom: 1.04 + 0.1 * t + (on ? 0.1 : 0), x: 20 + 60 * t, y: 10}}>
        <AbsoluteFill style={{background: `radial-gradient(1300px 900px at 60% 60%, ${STOP}, transparent)`, opacity: 0.26 * red}} />
        <DayChip day="金曜" time="23:47" turnAt={8} color={on ? STOP : MAIN_LIGHT} />
      </Office>
    </AbsoluteFill>
  );
};

const ROWS = [
  {at: 10, text: '23:41:07  deletecustomer  id=10231   OK'},
  {at: 14, text: '23:41:07  deletecustomer  id=10232   OK'},
  {at: 18, text: '23:41:08  deletecustomer  id=10233   OK'},
  {at: 22, text: '23:41:08  deletecustomer  id=10234   OK'},
  {at: 26, text: '23:41:09  deletecustomer  id=10235   OK'},
  {at: 30, text: '23:41:09  deletecustomer  id=10236   OK'},
  {at: 34, text: '23:41:10  deletecustomer  id=10237   OK'},
];

// 記録を調べる。何が起きたかは残っているのに、誰が頼んだのかが、どこにもない。
export const Log = () => {
  const frame = useCurrentFrame();
  const t = interpolate(frame, [0, 235], [0, 1]);
  const ask = interpolate(frame, [86, 104], [0, 1], {...clamp, easing: Easing.bezier(0.16, 1, 0.3, 1)});
  const blank = frame >= 142;

  return (
    <Stage from={0} light={[960, 500]} tint="#5A1E5E" push={0.06} speed={0}>
      <AbsoluteFill style={{transform: `perspective(1700px) rotateY(${14 - 10 * t}deg) rotateX(4deg) translateZ(${-60 + 90 * t}px)`, opacity: 1 - 0.72 * ask, filter: `blur(${ask * 5}px)`}}>
        <div style={{position: 'absolute', left: 240, top: 140, width: 1440, height: 760, boxSizing: 'border-box', padding: '34px 56px', borderRadius: 34, background: PANEL, border: `2px solid ${EDGE}`, boxShadow: glow(STOP, 0.5, 160), fontFamily: 'IBM Plex Mono', fontWeight: 500, fontSize: 44, lineHeight: 1.98, whiteSpace: 'pre', color: SOFT}}>
          {ROWS.map(({at, text}) => (
            <div key={text} style={{opacity: frame >= at ? 1 : 0}}>
              {text.split('deletecustomer').flatMap((part, i) => (i === 0 ? [part] : [<span key="tool" style={{color: STOP, textShadow: glow(STOP, 0.7)}}>deletecustomer</span>, part]))}
            </div>
          ))}
        </div>
      </AbsoluteFill>
      <div style={{position: 'absolute', left: 0, right: 0, top: 270, textAlign: 'center', color: SOFT, fontSize: 72, fontWeight: 900, opacity: ask, translate: `0 ${(1 - ask) * 60}px`}}>呼び出した人</div>
      <div
        style={{
          position: 'absolute',
          left: 0,
          right: 0,
          top: 390,
          textAlign: 'center',
          color: blank ? STOP : CARD,
          textShadow: `${glow(STOP, blank ? 1 : 0, 140)}, 0 0 60px ${NIGHT}`,
          fontSize: 290,
          fontWeight: 900,
          lineHeight: 1.2,
          opacity: ask,
          scale: interpolate(frame, [142, 146, 156], [1, 1.14, 1], clamp),
        }}
      >
        {blank ? '不明' : '…'.slice(0, 1).repeat(1 + (Math.floor(frame / 8) % 3))}
      </div>
      <FadeIn name="To dark" at={222} style={{inset: 0, background: NIGHT}} />
    </Stage>
  );
};
