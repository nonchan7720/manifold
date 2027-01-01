import {AbsoluteFill, Easing, interpolate, spring, useCurrentFrame, useVideoConfig} from 'remotion';
import {CARD, FLOW, MAIN, MINT, NIGHT, STOP} from '../parts/colors';
import {Emblem} from '../parts/Logo';
import {Bubble} from './Bubble';
import {DayChip} from './DayChip';
import {Office} from './Office';
import {STORY} from './timeline';

const clamp = {extrapolateLeft: 'clamp', extrapolateRight: 'clamp'} as const;

// 仕事場の画面に映る Manifold。左右の線がマークを通る。
const HubScreen = ({added}: {readonly added: number}) => {
  const frame = useCurrentFrame();
  const wire = (d: string, grow = 1) => (
    <g key={d} fill="none" strokeLinecap="round">
      <path d={d} stroke={FLOW} strokeWidth={5} opacity={0.7} pathLength={1} strokeDasharray="1 1" strokeDashoffset={1 - grow} />
      {grow >= 1 && <path d={d} stroke={CARD} strokeWidth={5} strokeDasharray="20 80" strokeDashoffset={-((frame * 5) % 100)} />}
    </g>
  );

  return (
    <>
      <rect width={660} height={384} fill="#0C1440" />
      {[90, 192, 294].map((y) => wire(`M 60 ${y} C 190 ${y}, 200 192, 330 192`))}
      {[60, 126, 192, 258].map((y) => wire(`M 330 192 C 460 192, 470 ${y}, 590 ${y}`))}
      {added > 0 && wire('M 330 192 C 460 192, 470 324, 590 324', added)}
      {[90, 192, 294].map((y) => <circle key={y} cx={60} cy={y} r={15} fill={MAIN} stroke={CARD} strokeWidth={4} />)}
      {[60, 126, 192, 258].map((y) => <circle key={y} cx={600} cy={y} r={13} fill={FLOW} />)}
      <circle cx={600} cy={324} r={13 * added} fill={MINT} />
      <Emblem x={330} y={192} size={120} />
    </>
  );
};

// 別の金曜の夕方。お願いは 1 本足すだけで済み、許していない呼び出しは止まる。
export const Evening = () => {
  const frame = useCurrentFrame();
  const {fps} = useVideoConfig();
  const t = interpolate(frame, [0, 225], [0, 1]);
  const added = interpolate(frame, [84, 108], [0, 1], {...clamp, easing: Easing.bezier(0.5, 0, 0.1, 1)});
  const toast = spring({frame: frame - STORY.blocked - 22, fps, config: {damping: 15, stiffness: 150}});

  return (
    <Office hour={17.1 + t * 0.5} lamp={1} screen={<HubScreen added={added} />} camera={{zoom: 1.04 + 0.1 * t, x: 60 - 60 * t, y: -10}}>
      <DayChip day="金曜" time="17:58" turnAt={14} />
      <Bubble at={28} who="経理の鈴木" text="会計システムもつなげる？" color={MINT} style={{left: 1010, top: 130}} />
      <Bubble at={74} who="自分" text="いいですよ！" color={FLOW} mine style={{right: 90, top: 300}} />
      <div
        style={{
          position: 'absolute',
          right: 90,
          top: 840,
          display: 'flex',
          alignItems: 'center',
          gap: 24,
          padding: '20px 40px 24px',
          borderRadius: 30,
          background: `color-mix(in srgb, ${NIGHT} 88%, transparent)`,
          border: `3px solid ${STOP}`,
          color: CARD,
          fontSize: 40,
          fontWeight: 900,
          whiteSpace: 'nowrap',
          translate: `${(1 - toast) * 1200}px 0`,
        }}
      >
        <svg width={52} height={52} viewBox="0 0 52 52" fill="none" stroke={STOP} strokeWidth={7} strokeLinecap="round">
          <circle cx={26} cy={26} r={21} />
          <path d="M 12 12 L 40 40" />
        </svg>
        <span>
          <span style={{fontFamily: 'IBM Plex Mono', fontWeight: 500}}>deletecustomer</span> を拒否、記録しました
        </span>
      </div>
    </Office>
  );
};

// 誰もいない仕事場。椅子がまだ少し揺れていて、画面の中では Manifold が動き続けている。
export const Home = () => {
  const frame = useCurrentFrame();
  const t = interpolate(frame, [0, 130], [0, 1]);
  const lamp = interpolate(frame, [48, 51], [1, 0], clamp);

  return (
    <AbsoluteFill>
      <Office hour={17.9 + t * 1.1} seated={false} lamp={lamp} screen={<HubScreen added={1} />} camera={{zoom: 1.14 - 0.1 * t, x: 0, y: -10}}>
        <DayChip day="金曜" time="18:04" turnAt={10} />
      </Office>
    </AbsoluteFill>
  );
};
