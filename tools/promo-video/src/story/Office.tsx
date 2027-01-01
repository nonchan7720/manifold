import type {ReactNode} from 'react';
import {AbsoluteFill, interpolate, interpolateColors, random, useCurrentFrame} from 'remotion';
import {CARD, FLOW, glow, MAIN, NIGHT, STOP} from '../parts/colors';


// 空の色。時刻（0〜24 時）ごとに、上と下。
const HOURS = [0, 5, 6.5, 9, 15, 17.2, 18.4, 19.6, 21, 24];
const SKY_TOP = ['#050818', '#0B1440', '#3B4FB8', '#4B8BFF', '#4A86FF', '#4452C9', '#2B2F8F', '#121A55', '#070C28', '#050818'];
const SKY_LOW = ['#0B1440', '#27347F', '#FFB199', '#D5EEFF', '#BFE2FF', '#FFA184', '#FF7D61', '#3B3FA0', '#141F5E', '#0B1440'];

// 昼の明るさ（0 が夜、1 が昼）。
const daylight = (hour: number) => interpolate(hour % 24, [0, 5.5, 8, 16.2, 18.5, 20, 24], [0, 0, 1, 1, 0.42, 0.06, 0]);
// 部屋の物の色。暗くなるほど、夜の色に沈む。
const shade = (color: string, k: number) => `color-mix(in srgb, ${color} ${Math.round(k * 100)}%, ${NIGHT})`;

type Building = {readonly x: number; readonly w: number; readonly h: number; readonly lights: readonly (readonly [x: number, y: number, when: number])[]};
const city = (name: string, count: number, low: number, high: number): readonly Building[] =>
  Array.from({length: count}, (_, i) => {
    const w = 90 + random(`${name}w${i}`) * 110;
    const h = low + random(`${name}h${i}`) * (high - low);
    const columns = Math.floor((w - 24) / 24);
    const rows = Math.floor((h - 40) / 34);
    const lights = Array.from({length: columns * rows}, (__, n) => [14 + (n % columns) * 24, 22 + Math.floor(n / columns) * 34, random(`${name}l${i}-${n}`)] as const);
    return {x: -120 + (i * 2160) / count, w, h, lights: lights.filter(([, , when]) => when < 0.5)};
  });
const FAR = city('far', 20, 140, 330);
const NEAR = city('near', 15, 90, 250);

const City = ({buildings, color, lit, base}: {readonly buildings: readonly Building[]; readonly color: string; readonly lit: number; readonly base: number}) => (
  <g>
    {buildings.map(({x, w, h, lights}, i) => (
      <g key={i} transform={`translate(${x} ${base - h})`}>
        <rect width={w} height={h + 200} fill={color} />
        {lights.map(([lx, ly, when], n) => (when * 2 < lit ? <rect key={n} x={lx} y={ly} width={11} height={16} fill="#FFE3B0" opacity={0.75} /> : null))}
      </g>
    ))}
  </g>
);

// 机に向かう人の後ろ姿。青いパーカーとヘッドホンが目印。
const Worker = ({k, light}: {readonly k: number; readonly light: string}) => {
  const frame = useCurrentFrame();
  const breath = Math.sin(frame / 17) * 2.4;

  return (
    <g transform={`translate(0 ${breath})`}>
      <path d="M -232 480 C -236 260 -190 196 -76 176 L 76 176 C 190 196 236 260 232 480 Z" fill={shade(MAIN, k)} />
      <rect x={-34} y={92} width={68} height={100} fill={shade('#E9B594', k)} />
      <path d="M -112 192 C -104 118 -52 146 0 148 C 52 146 104 118 112 192 C 84 252 -84 252 -112 192 Z" fill={shade('#2744D6', k)} />
      <ellipse cx={-88} cy={18} rx={17} ry={25} fill={shade('#E9B594', k)} />
      <ellipse cx={88} cy={18} rx={17} ry={25} fill={shade('#E9B594', k)} />
      <path d="M -86 6 C -92 -78 -44 -108 4 -106 C 58 -108 94 -70 86 8 C 84 64 62 104 40 124 C 16 112 -18 112 -42 124 C -64 102 -84 62 -86 6 Z" fill={shade('#27306B', k)} />
      <path d="M -24 -100 C -14 -132 18 -136 34 -122 C 22 -120 18 -110 22 -98 Z" fill={shade('#27306B', k)} />
      <path d="M -94 12 C -98 -84 -50 -124 0 -124 C 50 -124 98 -84 94 12" fill="none" stroke={shade('#E8ECFF', k)} strokeWidth={15} />
      <rect x={-112} y={-14} width={32} height={70} rx={15} fill={shade('#E8ECFF', k)} />
      <rect x={80} y={-14} width={32} height={70} rx={15} fill={shade('#E8ECFF', k)} />
      {/* 画面の光が当たる、右側の縁 */}
      <g fill="none" stroke={light} strokeLinecap="round" strokeWidth={7} opacity={0.75 - k * 0.45}>
        <path d="M 52 -94 C 84 -72 92 -34 86 8" />
        <path d="M 108 186 C 180 204 222 256 230 400" />
      </g>
    </g>
  );
};

const Chair = ({k, turn}: {readonly k: number; readonly turn: number}) => (
  <g transform={`scale(${Math.cos(turn)} 1)`}>
    <rect x={-178} y={278} width={356} height={420} rx={74} fill={shade('#55659F', k)} />
    <rect x={-146} y={308} width={292} height={340} rx={54} fill={shade('#465590', k)} />
  </g>
);

type Props = {
  readonly hour: number;
  // メインの画面に映すもの（620×360 の svg の中身）と、画面の光の色。
  readonly screen: ReactNode;
  readonly light?: string;
  readonly seated?: boolean;
  readonly lamp?: number;
  // 電話が鳴っている強さ（0〜1）。
  readonly ringing?: number;
  // カメラ。zoom は寄り、x / y は中心からのずれ（px）。奥のものほど小さく動く。
  readonly camera?: {readonly zoom: number; readonly x: number; readonly y: number};
  readonly children?: ReactNode;
};

const SCREEN = {x: 690, y: 396, w: 660, h: 384};

// 主人公の仕事場。窓の外の空と街で、時刻と気分を見せる。
export const Office = ({hour, screen, light = FLOW, seated = true, lamp = 0, ringing = 0, camera = {zoom: 1, x: 0, y: 0}, children}: Props) => {
  const frame = useCurrentFrame();
  const day = daylight(hour);
  const now = hour % 24;
  const k = 0.2 + 0.72 * day + 0.12 * lamp * (1 - day);
  const layer = (depth: number) => ({
    transformOrigin: '960px 560px',
    transform: `translate(${-camera.x * depth}px, ${-camera.y * depth}px) scale(${1 + (camera.zoom - 1) * depth})`,
  });
  const sun = interpolate(now, [6, 19], [0, 1]);
  const moon = interpolate((now + 12) % 24, [6, 19], [0, 1]);
  const wall = shade('#8FA0E6', k * 0.62);

  return (
    <AbsoluteFill style={{background: NIGHT, overflow: 'hidden'}}>
      <AbsoluteFill style={layer(0.3)}>
        <svg width={1920} height={1080} style={{position: 'absolute', overflow: 'visible'}}>
          <defs>
            <linearGradient id="sky" x1="0" y1="0" x2="0" y2="1">
              <stop offset="0" stopColor={interpolateColors(now, HOURS, SKY_TOP)} />
              <stop offset="1" stopColor={interpolateColors(now, HOURS, SKY_LOW)} />
            </linearGradient>
            <radialGradient id="halo">
              <stop offset="0" stopColor="#FFF3DC" stopOpacity={0.9} />
              <stop offset="1" stopColor="#FFF3DC" stopOpacity={0} />
            </radialGradient>
          </defs>
          <rect x={-300} y={-200} width={2520} height={1000} fill="url(#sky)" />
          {Array.from({length: 60}, (_, i) => (
            <circle key={i} cx={random(`sx${i}`) * 1920} cy={random(`sy${i}`) * 420} r={1 + random(`sr${i}`) * 2} fill={CARD} opacity={(1 - day) ** 3 * (0.4 + 0.5 * Math.abs(Math.sin(frame / 20 + i)))} />
          ))}
          <g transform={`translate(${-60 + sun * 2040} ${600 - Math.sin(Math.PI * Math.min(1, Math.max(0, sun))) * 500})`}>
            <circle r={230} fill="url(#halo)" opacity={0.6} />
            <circle r={56} fill="#FFF6E4" />
          </g>
          <circle cx={-60 + moon * 2040} cy={600 - Math.sin(Math.PI * Math.min(1, Math.max(0, moon))) * 480} r={38} fill="#DCE4FF" opacity={1 - day} />
          <City buildings={FAR} color={interpolateColors(day, [0, 0.45, 1], ['#0D1748', '#5B4FA8', '#8DB6F5'])} lit={1 - day * 1.6} base={640} />
        </svg>
      </AbsoluteFill>
      <AbsoluteFill style={layer(0.45)}>
        <svg width={1920} height={1080} style={{position: 'absolute', overflow: 'visible'}}>
          <City buildings={NEAR} color={interpolateColors(day, [0, 0.45, 1], ['#081036', '#3A3486', '#5F8EE2'])} lit={1 - day * 1.6} base={690} />
        </svg>
      </AbsoluteFill>
      {/* 窓枠と壁 */}
      <AbsoluteFill style={layer(0.75)}>
        <svg width={1920} height={1080} style={{position: 'absolute', overflow: 'visible'}}>
          <path d="M -400 -300 H 2320 V 1400 H -400 Z M 70 60 V 672 H 1850 V 60 Z" fill={wall} fillRule="evenodd" />
          <g fill={shade('#C9D4FF', k * 0.7)}>
            <rect x={54} y={662} width={1812} height={26} />
            <rect x={646} y={60} width={16} height={604} />
            <rect x={1258} y={60} width={16} height={604} />
          </g>
          {/* 差し込む光 */}
          <path d="M 70 60 H 1850 V 672 H 70 Z" fill={`color-mix(in srgb, ${light} 30%, transparent)`} opacity={0.12 * (1 - day)} />
        </svg>
      </AbsoluteFill>
      <AbsoluteFill style={layer(1)}>
        <svg width={1920} height={1080} style={{position: 'absolute', overflow: 'visible'}}>
          <defs>
            <radialGradient id="screen-light">
              <stop offset="0" stopColor={light} stopOpacity={0.55} />
              <stop offset="1" stopColor={light} stopOpacity={0} />
            </radialGradient>
            <linearGradient id="lamp-light" x1="0" y1="0" x2="0" y2="1">
              <stop offset="0" stopColor="#FFE7BE" stopOpacity={0.75} />
              <stop offset="1" stopColor="#FFE7BE" stopOpacity={0.05} />
            </linearGradient>
          </defs>
          <ellipse cx={1020} cy={600} rx={860} ry={560} fill="url(#screen-light)" opacity={0.9 - 0.65 * day} />
          <rect x={-400} y={850} width={2720} height={600} fill={shade('#5D6FC4', k * 0.72)} />
          <rect x={-400} y={850} width={2720} height={12} fill={shade('#A9B8FF', k)} />
          {/* 画面 */}
          <path d="M 960 780 H 1080 L 1100 856 H 940 Z" fill={shade('#39458A', k)} />
          <rect x={900} y={848} width={240} height={14} rx={7} fill={shade('#39458A', k)} />
          <rect x={SCREEN.x - 18} y={SCREEN.y - 18} width={SCREEN.w + 36} height={SCREEN.h + 36} rx={26} fill={shade('#2A3475', Math.max(0.5, k))} />
          {/* 観葉植物とマグ */}
          <g transform="translate(1700 850)">
            {[-58, -28, 4, 34, 62].map((angle, i) => (
              <path key={angle} d="M 0 -70 C -34 -150 -22 -220 0 -262 C 22 -220 34 -150 0 -70 Z" fill={shade(i % 2 ? '#2BD4A4' : '#1FA98A', k)} transform={`rotate(${angle + Math.sin(frame / 30 + i) * 1.5} 0 -60)`} />
            ))}
            <path d="M -62 -84 H 62 L 46 4 H -46 Z" fill={shade('#E8ECFF', k)} />
          </g>
          <g transform="translate(1440 850)">
            <path d="M -32 -66 H 32 V -8 A 12 12 0 0 1 20 4 H -20 A 12 12 0 0 1 -32 -8 Z M 32 -54 H 42 A 17 17 0 0 1 42 -18 H 32" fill={shade(CARD, k)} stroke={shade(CARD, k)} strokeWidth={6} fillRule="evenodd" />
          </g>
          {/* 卓上の明かり */}
          <g transform="translate(250 850)">
            <path d="M 0 0 L -44 -190 L 70 -330" fill="none" stroke={shade('#39458A', Math.max(0.6, k))} strokeWidth={14} strokeLinejoin="round" strokeLinecap="round" />
            <rect x={-70} y={-12} width={140} height={16} rx={8} fill={shade('#39458A', Math.max(0.6, k))} />
            <path d="M 60 -300 L 20 0 H 330 L 150 -270 Z" fill="url(#lamp-light)" opacity={lamp * 0.7} />
            <path d="M 42 -330 L 118 -378 L 168 -268 L 54 -286 Z" fill={shade(MAIN, Math.max(0.7, k))} />
          </g>
        </svg>
        <svg x={0} y={0} width={SCREEN.w} height={SCREEN.h} viewBox="0 0 660 384" style={{position: 'absolute', left: SCREEN.x, top: SCREEN.y, borderRadius: 12, background: '#0C1440', boxShadow: glow(light, 0.9 - 0.5 * day, 150)}}>
          {screen}
        </svg>
        {/* 机の上の電話 */}
        <div
          style={{
            position: 'absolute',
            left: 1520,
            top: 812,
            width: 104,
            height: 44,
            borderRadius: 12,
            transform: 'perspective(300px) rotateX(48deg)',
            translate: `${ringing * Math.sin(frame * 2.6) * 7}px 0`,
            background: ringing > 0 ? STOP : shade('#1B2350', 1),
            boxShadow: glow(STOP, ringing, 130),
          }}
        />
      </AbsoluteFill>
      {/* 手前の椅子と人 */}
      <AbsoluteFill style={layer(1.35)}>
        <svg width={1920} height={1080} style={{position: 'absolute', overflow: 'visible'}}>
          <g transform="translate(560 560)">
            {seated && <Worker k={Math.max(0.3, k)} light={light} />}
            <Chair k={Math.max(0.26, k * 0.9)} turn={seated ? 0 : 0.5 + Math.sin(frame / 26) * 0.14 * Math.exp(-frame / 70)} />
          </g>
        </svg>
      </AbsoluteFill>
      {/* 夕方と夜の色を全体にかぶせる */}
      <AbsoluteFill style={{background: `radial-gradient(1500px 900px at 50% 46%, transparent 55%, ${NIGHT})`, opacity: 0.35 + 0.4 * (1 - day)}} />
      {children}
    </AbsoluteFill>
  );
};

// 画面に映す、やりとりの並び（文字は読ませず、形だけで見せる）。
export const ChatScreen = ({count}: {readonly count: number}) => {
  const frame = useCurrentFrame();
  const rows = Math.max(1, Math.floor(count));

  return (
    <>
      <rect width={660} height={384} fill="#14205C" />
      <rect width={120} height={384} fill="#0E1747" />
      {[0, 1, 2, 3, 4].map((i) => (
        <rect key={i} x={20} y={28 + i * 46} width={i === 0 ? 80 : 62} height={18} rx={9} fill={i === 0 ? FLOW : '#3A4A9C'} />
      ))}
      <g transform={`translate(0 ${-Math.max(0, count - 5) * 70})`}>
        {Array.from({length: rows}, (_, i) => (
          <g key={i} transform={`translate(150 ${26 + i * 70})`}>
            <circle cx={22} cy={22} r={20} fill={['#FF7D61', '#2BD4A4', '#8FA6FF', '#6BE4FF'][i % 4]} />
            <rect x={56} y={4} width={230 + random(`cw${i}`) * 180} height={16} rx={8} fill="#DCE4FF" opacity={0.9} />
            <rect x={56} y={28} width={140 + random(`cv${i}`) * 200} height={14} rx={7} fill="#7C8CDD" />
          </g>
        ))}
      </g>
      <rect x={150} y={338} width={480} height={28} rx={14} fill="#22307C" />
      <rect x={166} y={345} width={3} height={14} fill={CARD} opacity={frame % 30 < 15 ? 1 : 0} />
    </>
  );
};
