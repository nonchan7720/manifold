import type {ReactNode} from 'react';
import {AbsoluteFill, interpolate, random, useCurrentFrame, useVideoConfig} from 'remotion';
import {MAIN, MAIN_LIGHT, NIGHT, NIGHT_UP} from './colors';

const BEAT = 15; // 120bpm
const SPECKS = Array.from({length: 46}, (_, i) => ({
  x: random(`x${i}`) * 1920,
  y: random(`y${i}`) * 1080,
  depth: 0.3 + random(`d${i}`) * 0.7,
}));

// 拍の頭で 1、次の拍までに 0 へ減る。from はシーンの開始フレーム（曲は動画の先頭から数える）。
export const pulseAt = (frame: number, from: number) => Math.exp(-(((frame + from) % BEAT) / BEAT) * 3.2);

// 奥へ流れる床。速さを変えると、進んでいる感じが変わる。
const Floor = ({speed}: {readonly speed: number}) => {
  const frame = useCurrentFrame();

  return (
    <AbsoluteFill style={{perspective: 700, perspectiveOrigin: '50% 30%', overflow: 'hidden'}}>
      <div
        style={{
          position: 'absolute',
          left: -1400,
          width: 4720,
          top: 620,
          height: 1500,
          transformOrigin: 'center top',
          rotate: 'x 74deg',
          backgroundImage: `linear-gradient(${MAIN_LIGHT} 2px, transparent 2px), linear-gradient(90deg, ${MAIN_LIGHT} 2px, transparent 2px)`,
          backgroundSize: '120px 120px',
          backgroundPosition: `0px ${frame * speed}px`,
          maskImage: 'linear-gradient(transparent, black 60%)',
          opacity: 0.2,
        }}
      />
    </AbsoluteFill>
  );
};

type Props = {
  readonly from: number;
  readonly children: ReactNode;
  // 光の中心と色。
  readonly light?: readonly [x: number, y: number];
  readonly tint?: string;
  // シーンの間に、どれだけ寄るか。止まった絵にしないために、いつも少し動かす。
  readonly push?: number;
  readonly speed?: number;
};

// 各シーンの舞台。暗い空間と、拍に合わせて脈打つ光。
export const Stage = ({from, children, light = [960, 540], tint = MAIN, push = 0.06, speed = 3}: Props) => {
  const frame = useCurrentFrame();
  const {durationInFrames} = useVideoConfig();
  const pulse = pulseAt(frame, from);

  return (
    <AbsoluteFill style={{background: `linear-gradient(${NIGHT}, ${NIGHT_UP})`, overflow: 'hidden'}}>
      <AbsoluteFill
        style={{
          background: `radial-gradient(1100px 760px at ${light[0]}px ${light[1]}px, ${tint}, transparent 72%)`,
          opacity: 0.4 + 0.14 * pulse,
        }}
      />
      <Floor speed={speed} />
      <svg width={1920} height={1080} style={{position: 'absolute'}}>
        {SPECKS.map(({x, y, depth}, i) => (
          <circle
            key={i}
            cx={x}
            cy={(y - frame * depth * 1.6 + 10800) % 1080}
            r={1 + depth * 2.4}
            fill={MAIN_LIGHT}
            opacity={0.14 + depth * 0.4}
          />
        ))}
      </svg>
      <AbsoluteFill style={{background: `radial-gradient(1500px 900px at 50% 50%, transparent 60%, ${NIGHT})`, opacity: 0.7}} />
      <AbsoluteFill style={{scale: interpolate(frame, [0, durationInFrames], [1, 1 + push])}}>{children}</AbsoluteFill>
    </AbsoluteFill>
  );
};
