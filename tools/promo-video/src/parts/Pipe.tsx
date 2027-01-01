import {useCurrentFrame} from 'remotion';

// 燃料の模様の 1 周期（px）と、1 フレームに進む量。160 / 8 = 20 フレームで 1 周期。
const PERIOD = 160;
const SPEED = 8;

type FuelProps = {
  readonly d: string;
  readonly color?: string;
  readonly width?: number;
  readonly pathLength?: number;
  readonly opacity?: number;
};

// 配管の中を流れる燃料。パスの始点から終点へ流れる。
export const Fuel = ({d, color = '#FFC21A', width = 22, pathLength, opacity = 1}: FuelProps) => {
  const frame = useCurrentFrame();

  return (
    <path
      d={d}
      pathLength={pathLength}
      fill="none"
      stroke={color}
      strokeWidth={width}
      strokeLinecap="round"
      strokeDasharray={`72 ${PERIOD - 72}`}
      strokeDashoffset={-((frame * SPEED) % PERIOD)}
      opacity={opacity}
    />
  );
};

// 外側から、縁・管の内側・中央の明るい面の順に重ねて、筒に見せる。
export const PipeBody = ({d, width = 76}: {readonly d: string; readonly width?: number}) => (
  <>
    <path d={d} fill="none" stroke="#132022" strokeWidth={width} />
    <path d={d} fill="none" stroke="#24363A" strokeWidth={width * 0.58} />
    <path d={d} fill="none" stroke="#33494D" strokeWidth={width * 0.34} />
  </>
);

// 配管の継ぎ目。x, y は中心。
export const Flange = ({x, y, size = 124}: {readonly x: number; readonly y: number; readonly size?: number}) => (
  <g>
    <rect x={x - 17} y={y - size / 2} width={34} height={size} rx={5} fill="#132022" />
    <circle cx={x} cy={y - size / 2 + 14} r={5.5} fill="#DDE3E1" />
    <circle cx={x} cy={y + size / 2 - 14} r={5.5} fill="#DDE3E1" />
  </g>
);
