import {AbsoluteFill, interpolate, Sequence, useCurrentFrame} from 'remotion';
import {CARD, NIGHT} from './colors';
import type {Line} from './narration';

const Caption = ({children, frames}: {readonly children: string; readonly frames: number}) => {
  const frame = useCurrentFrame();

  // 転換の途中と直後は、入ってくるシーンに zIndex が付くので、それより手前に置く。
  return (
    <AbsoluteFill style={{justifyContent: 'flex-end', alignItems: 'center', paddingBottom: 16, zIndex: 10}}>
      <div
        style={{
          padding: '5px 30px 10px',
          borderRadius: 14,
          background: `color-mix(in srgb, ${NIGHT} 74%, transparent)`,
          color: CARD,
          fontSize: 35,
          fontWeight: 700,
          lineHeight: 1.35,
          whiteSpace: 'nowrap',
          opacity: interpolate(frame, [0, 4, frames + 4, frames + 9], [0, 1, 1, 0]),
        }}
      >
        {children}
      </div>
    </AbsoluteFill>
  );
};

// 音を出さずに見る人にも伝わるよう、ナレーションを字幕にする。各シーンは、下の端（y > 1000）を空けておく。
export const Captions = ({lines}: {readonly lines: readonly Line[]}) => (
  <>
    {lines.map(({id, at, frames, caption}) => (
      <Sequence key={id} name={`Caption: ${id}`} from={at} durationInFrames={frames + 9} layout="none">
        <Caption frames={frames}>{caption}</Caption>
      </Sequence>
    ))}
  </>
);
