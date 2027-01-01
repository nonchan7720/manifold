import {useCurrentFrame} from 'remotion';
import {CARD, FLOW} from './colors';

type Props = {
  readonly d: string;
  readonly color?: string;
  readonly width?: number;
  readonly opacity?: number;
  // 光の粒が流れる速さ（px / フレーム）。0 なら流さない。
  readonly speed?: number;
};

const PERIOD = 220;

// 光の線。にじみは、太さの違う半透明の線を重ねて作る（ぼかしのフィルターより描画が速い）。
export const Beam = ({d, color = FLOW, width = 6, opacity = 1, speed = 16}: Props) => {
  const frame = useCurrentFrame();

  return (
    <g fill="none" stroke={color} strokeLinecap="round" opacity={opacity}>
      <path d={d} strokeWidth={width * 7} opacity={0.08} />
      <path d={d} strokeWidth={width * 3.4} opacity={0.18} />
      <path d={d} strokeWidth={width} opacity={0.75} />
      {speed > 0 && (
        <path d={d} stroke={CARD} strokeWidth={width * 0.9} strokeDasharray={`46 ${PERIOD - 46}`} strokeDashoffset={-((frame * speed) % PERIOD)} />
      )}
    </g>
  );
};
