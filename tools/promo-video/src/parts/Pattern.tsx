import {AbsoluteFill, interpolate, useCurrentFrame} from 'remotion';
import {MAIN, MAIN_DEEP} from './colors';
import {GATES} from './Logo';

// マークを四角いまま並べた模様。1 枚おきに上下を返すので、入口どうし・出口どうしの溝がつながる。
const HALF = 'M16 240V16H116V60A23 23 0 0 1 93 83A47 47 0 0 0 46 130V240Z';
const SIZE = 224;

const Tile = () => (
  <>
    <path d={HALF} />
    <path d={HALF} transform="translate(256 0) scale(-1 1)" />
    {GATES.map((d) => (
      <path key={d} d={d} />
    ))}
  </>
);

// 青い画面の下敷き。文字を読む邪魔にならない濃さで、ゆっくり下へ流れる。
export const Pattern = () => {
  const frame = useCurrentFrame();

  return (
    <AbsoluteFill style={{backgroundColor: MAIN}}>
      <svg width={1920} height={1080} opacity={interpolate(frame, [0, 14], [0, 1], {extrapolateRight: 'clamp'})}>
        <defs>
          <pattern id="manifold" width={SIZE} height={SIZE * 2} patternUnits="userSpaceOnUse" patternTransform={`translate(64 ${frame * 1.2})`}>
            <g fill={MAIN_DEEP}>
              <g transform="translate(-16 -16)">
                <Tile />
              </g>
              <g transform={`translate(-16 ${SIZE * 2 + 16}) scale(1 -1)`}>
                <Tile />
              </g>
            </g>
          </pattern>
        </defs>
        <rect width={1920} height={1080} fill="url(#manifold)" />
      </svg>
    </AbsoluteFill>
  );
};
