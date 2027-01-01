import {AbsoluteFill, Easing, interpolate, interpolateColors, useCurrentFrame} from 'remotion';
import {CARD, EDGE, FLOW, glow, INK, MAIN, MAIN_LIGHT, NIGHT, NIGHT_UP, STOP} from '../parts/colors';
import {Stage} from '../parts/Stage';
import {STORY} from './timeline';

const clamp = {extrapolateLeft: 'clamp', extrapolateRight: 'clamp'} as const;
const HUB = {x: 960, y: 375};

// 絡まった線の両端。at は [横の角度, 高さ, 奥行き]。ゆっくり回して、立体に見せる。
type Spot = {readonly label: string; readonly at: readonly [angle: number, height: number, ring: number]};
const USERS: readonly Spot[] = [
  {label: '営業の AI', at: [3.5, -0.9, 0.8]},
  {label: '経理の AI', at: [5.6, -0.35, 1]},
  {label: '人事の AI', at: [2.6, 0.35, 1.05]},
  {label: 'サポートの AI', at: [0.5, 0.75, 0.9]},
  {label: '開発の AI', at: [4.5, 0.15, 0.5]},
  {label: '法務の AI', at: [1.2, -0.75, 0.9]},
];
const SYSTEMS: readonly Spot[] = [
  {label: '在庫', at: [0.1, -0.1, 1.05]},
  {label: '請求', at: [0.9, 0.3, 1]},
  {label: '名簿', at: [2.0, -0.35, 0.95]},
  {label: '問い合わせ', at: [3.0, -0.3, 1.1]},
  {label: '顧客', at: [3.9, 0.8, 0.9]},
  {label: '契約書', at: [4.6, -0.62, 0.8]},
  {label: '配送', at: [5.3, 0.55, 1.05]},
  {label: 'テスト環境', at: [5.75, -0.85, 0.95]},
  {label: 'Slack', at: [3.3, 0.35, 0.8]},
  {label: 'カレンダー', at: [1.6, 0.95, 0.6]},
];

const place = ({at: [angle, height, ring]}: Spot, turn: number, gather: number) => {
  const a = angle + turn;
  const near = 1700 / (1700 - Math.sin(a) * ring * 520);
  const x = 960 + Math.cos(a) * ring * 690 * near;
  const y = HUB.y + height * 235 * near;
  return {x: x + (HUB.x - x) * gather, y: y + (HUB.y - y) * gather, near};
};

// 立って見上げる、主人公の小さな後ろ姿。
const Standing = ({light}: {readonly light: string}) => {
  const frame = useCurrentFrame();

  return (
    <svg width={1920} height={1080} style={{position: 'absolute'}}>
      <ellipse cx={960} cy={1000} rx={210} ry={20} fill={NIGHT} opacity={0.75} />
      <g transform={`translate(960 ${700 + Math.sin(frame / 18) * 1.2})`}>
        <path d="M -40 170 L -36 300 H -8 L -2 190 H 2 L 8 300 H 36 L 40 170 Z" fill="#2A3880" />
        <path d="M -74 190 C -82 96 -66 62 -24 54 H 24 C 66 62 82 96 74 190 C 40 204 -40 204 -74 190 Z" fill="#2340C8" />
        <path d="M -40 62 C -36 34 36 34 40 62 C 28 84 -28 84 -40 62 Z" fill="#1B33A6" />
        <ellipse cx={0} cy={10} rx={32} ry={37} fill="#1B2458" />
        <path d="M -35 12 C -36 -44 36 -44 35 12" fill="none" stroke="#C2CBEF" strokeWidth={6} />
        <rect x={-42} y={2} width={12} height={27} rx={6} fill="#C2CBEF" />
        <rect x={30} y={2} width={12} height={27} rx={6} fill="#C2CBEF" />
        <g fill="none" stroke={light} strokeWidth={4} strokeLinecap="round" opacity={0.9}>
          <path d="M -24 -16 C -14 -28 14 -28 24 -16" />
          <path d="M -72 110 C -70 78 -58 64 -28 58" />
          <path d="M 72 110 C 70 78 58 64 28 58" />
        </g>
      </g>
    </svg>
  );
};

type Props = {
  // 何本目まで引いたか（0〜1）。
  readonly drawn: number;
  // 1 点へ集まった度合い（0〜1）。
  readonly gather?: number;
  readonly color: string;
  readonly turn: number;
  readonly glowing?: number;
};

const Web = ({drawn, gather = 0, color, turn, glowing = 0}: Props) => {
  const wires = USERS.flatMap((user, i) => SYSTEMS.map((system, j) => ({user, system, order: ((i * 7 + j * 11) % 60) / 60})));

  return (
    <>
      <svg width={1920} height={1080} style={{position: 'absolute'}}>
        {wires.map(({user, system, order}) => {
          const t = interpolate(drawn, [order * 0.85, order * 0.85 + 0.15], [0, 1], clamp);
          if (t === 0) return null;
          const a = place(user, turn, gather);
          const b = place(system, turn, gather);
          const near = (a.near + b.near) / 2;
          return (
            <g key={`${user.label}-${system.label}`} stroke={color} strokeLinecap="round" opacity={interpolate(near, [0.78, 1.3], [0.3, 1], clamp)}>
              <line x1={a.x} y1={a.y} x2={a.x + (b.x - a.x) * t} y2={a.y + (b.y - a.y) * t} strokeWidth={15 * near} opacity={0.1 + 0.2 * glowing} />
              <line x1={a.x} y1={a.y} x2={a.x + (b.x - a.x) * t} y2={a.y + (b.y - a.y) * t} strokeWidth={(2.6 + 2 * glowing) * near} />
            </g>
          );
        })}
      </svg>
      {[...USERS.map((spot) => ({spot, user: true})), ...SYSTEMS.map((spot) => ({spot, user: false}))].map(({spot, user}, i) => {
        const {x, y, near} = place(spot, turn, gather);
        return (
          <div
            key={spot.label}
            style={{
              position: 'absolute',
              left: x,
              top: y,
              translate: '-50% -50%',
              scale: near * (1 - gather * 0.9) * interpolate(drawn, [i * 0.012, i * 0.012 + 0.05], [0, 1], clamp),
              opacity: 1 - gather,
              zIndex: Math.round(near * 100),
              padding: '10px 28px 15px',
              borderRadius: 20,
              background: user ? MAIN : NIGHT_UP,
              border: `2px solid ${user ? MAIN_LIGHT : EDGE}`,
              boxShadow: user ? glow(MAIN, 0.7) : undefined,
              color: CARD,
              fontSize: 33,
              fontWeight: 900,
              whiteSpace: 'nowrap',
            }}
          >
            {spot.label}
          </div>
        );
      })}
    </>
  );
};

// 見上げるほどに絡まった線。
export const Tangled = () => {
  const frame = useCurrentFrame();
  const drawn = interpolate(frame, [10, 150], [0.1, 1], {...clamp, easing: Easing.in(Easing.quad)});

  return (
    <Stage from={0} light={[HUB.x, HUB.y]} tint={interpolateColors(frame, [40, 170], [MAIN, '#7A2A78'])} push={0.12} speed={0}>
      <Web drawn={drawn} color={interpolateColors(frame, [30, 150], [MAIN_LIGHT, STOP])} turn={frame * 0.006} />
      <AbsoluteFill style={{zIndex: 200}}>
        <Standing light={interpolateColors(frame, [30, 150], [MAIN_LIGHT, STOP])} />
      </AbsoluteFill>
    </Stage>
  );
};

// 気づく場面。絡まった線が 1 点へ集まり、光になって次の画面へあふれる。
export const Realize = () => {
  const frame = useCurrentFrame();
  const gather = interpolate(frame, [STORY.pull, STORY.pull + 44], [0, 1], {...clamp, easing: Easing.bezier(0.7, 0, 0.3, 1)});
  const spark = interpolate(frame, [STORY.cause, STORY.cause + 6, STORY.pull], [0, 1, 0.5], clamp);
  const color = interpolateColors(frame, [STORY.cause, STORY.pull + 30], ['#8A3458', FLOW]);
  const flood = interpolate(frame, [STORY.pull + 50, 209], [0, 1], {...clamp, easing: Easing.in(Easing.cubic)});

  return (
    <Stage from={0} light={[HUB.x, HUB.y]} tint={interpolateColors(frame, [STORY.cause, STORY.pull + 30], ['#3A2A6A', MAIN])} push={0.16} speed={0}>
      <Web drawn={1} gather={gather} color={color} turn={1.2 + frame * 0.004} glowing={spark} />
      <AbsoluteFill style={{zIndex: 200}}>
        <Standing light={color} />
        <svg width={1920} height={1080} style={{position: 'absolute'}}>
          <circle cx={HUB.x} cy={HUB.y} r={(70 + Math.sin(frame / 3) * 5) * gather} fill={FLOW} opacity={0.3 * gather} />
          <circle cx={HUB.x} cy={HUB.y} r={30 * gather} fill={CARD} style={{filter: `drop-shadow(0 0 40px ${FLOW})`}} />
          <circle cx={HUB.x} cy={HUB.y} r={1500 * flood} fill={MAIN} />
          <circle cx={HUB.x} cy={HUB.y} r={1500 * flood} fill="none" stroke={CARD} strokeWidth={flood > 0 ? 26 * (1 - flood) : 0} />
        </svg>
      </AbsoluteFill>
      <AbsoluteFill style={{background: INK, opacity: interpolate(frame, [0, 90], [0.35, 0], clamp), zIndex: 300}} />
    </Stage>
  );
};
