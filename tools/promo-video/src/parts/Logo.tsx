import {Easing, interpolate, useCurrentFrame} from 'remotion';
import {CARD, MAIN} from './colors';

// 上の入口から入った溝が、2 つの門を回り込んで 3 本に分かれる。残った溝が m の形になる。
// 単位は 256 四方。溝の幅は 24、門の幅は 46 で、円弧の半径は 23（門と入口の角）と 47（溝の外側）、80（外形）。
const HALF = 'M16 240V96A80 80 0 0 1 96 16H116V60A23 23 0 0 1 93 83A47 47 0 0 0 46 130V240Z';
export const GATES = ['M70 240V130A23 23 0 0 1 116 130V240Z', 'M140 240V130A23 23 0 0 1 186 130V240Z'];

// 同じ線幅（32）と円で組んだ小文字。y は 0 が小文字の上端、120 がベースライン。
const LETTERS: readonly {readonly char: string; readonly x: number; readonly d: string; readonly dot?: boolean}[] = [
  {char: 'm', x: 0, d: 'M0 15H126A34 36 0 0 1 160 51V120M88 15V120M88 120V51A34 36 0 0 0 54 15M16 0V120'},
  {char: 'a', x: 196, d: 'M104 60A44 44 0 1 1 16 60A44 44 0 1 1 104 60ZM104 0V120'},
  {char: 'n', x: 344, d: 'M0 15H62A38 38 0 0 1 100 53V120M16 0V120'},
  {char: 'i', x: 488, d: 'M16 0V120', dot: true},
  {char: 'f', x: 538, d: 'M30 120V-10A34 34 0 0 1 64 -44H78M0 15H74'},
  {char: 'o', x: 622, d: 'M107 60A46 46 0 1 1 15 60A46 46 0 1 1 107 60Z'},
  {char: 'l', x: 764, d: 'M16 -60V120'},
  {char: 'd', x: 816, d: 'M104 60A44 44 0 1 1 16 60A44 44 0 1 1 104 60ZM104 -60V120'},
];

// マークだけを角丸の板に載せたもの。x, y は中心。svg の中に置く。
export const Emblem = ({x, y, size}: {readonly x: number; readonly y: number; readonly size: number}) => (
  <g transform={`translate(${x - size / 2} ${y - size / 2}) scale(${size / 360})`}>
    <rect x={-20} y={-20} width={400} height={400} rx={110} fill={MAIN} opacity={0.3} />
    <rect width={360} height={360} rx={92} fill={MAIN} />
    <g transform="translate(52 52)" fill={CARD}>
      <path d={HALF} />
      <path d={HALF} transform="translate(256 0) scale(-1 1)" />
      {GATES.map((d) => (
        <path key={d} d={d} />
      ))}
    </g>
  </g>
);

type Props = {
  readonly height: number;
  // 組み上がり始めるフレーム（シーンの先頭から）。省くと、最初から完成した形で置く。
  readonly drawAt?: number;
  readonly color?: string;
};

export const Logo = ({height, drawAt, color = CARD}: Props) => {
  const frame = useCurrentFrame();
  const progress = (from: number, to: number) =>
    drawAt === undefined
      ? 1
      : interpolate(frame, [drawAt + from, drawAt + to], [0, 1], {
          easing: Easing.bezier(0.16, 1, 0.3, 1),
          extrapolateLeft: 'clamp',
          extrapolateRight: 'clamp',
        });
  const shell = (1 - progress(0, 16)) * 140;

  return (
    <svg height={height} viewBox="16 16 1210 224" fill={color} role="img" aria-label="manifold" style={{display: 'block', overflow: 'visible'}}>
      <g opacity={progress(0, 5)}>
        <path d={HALF} transform={`translate(${-shell} 0)`} />
        <path d={HALF} transform={`translate(${256 + shell} 0) scale(-1 1)`} />
      </g>
      {GATES.map((d, i) => (
        <path key={d} d={d} style={{clipPath: `inset(${(1 - progress(6 + i * 4, 20 + i * 4)) * 100}% 0 0 0)`}} />
      ))}
      <g transform="translate(290 120)" fill="none" stroke={color} strokeWidth={32}>
        {LETTERS.map(({char, x, d, dot}, i) => {
          const shown = progress(12 + i * 1.5, 26 + i * 1.5);
          return (
            <g key={char} transform={`translate(${x} ${(1 - shown) * 40})`} opacity={shown}>
              <path d={d} />
              {dot && <circle cx={16} cy={-38} r={20} fill={color} stroke="none" />}
            </g>
          );
        })}
      </g>
    </svg>
  );
};
