import type {CSSProperties, ReactNode} from 'react';
import {Interactive, interpolate, useCurrentFrame} from 'remotion';

type Props = {
  // 現れ始めるフレーム（シーンの先頭から）。
  readonly at: number;
  readonly children?: ReactNode;
  readonly style?: CSSProperties;
};

// 決まった位置に置き、ぼけた状態から 10 フレームで現れる文字。
const FadeInInner = ({at, children, style}: Props) => {
  const frame = useCurrentFrame();

  return (
    <div
      style={{
        position: 'absolute',
        whiteSpace: 'nowrap',
        filter: `blur(${interpolate(frame, [at, at + 10], [8, 0], {extrapolateLeft: 'clamp', extrapolateRight: 'clamp'})}px)`,
        opacity: interpolate(frame, [at, at + 10], [0, 1], {
          extrapolateLeft: 'clamp',
          extrapolateRight: 'clamp',
        }),
        ...style,
      }}
    >
      {children}
    </div>
  );
};

export const FadeIn = Interactive.create({
  Component: FadeInInner,
  layout: 'none',
  schema: {
    ...Interactive.textSchema,
    ...Interactive.childrenSchema,
    at: {type: 'number', default: 0, min: 0, step: 1, integer: true, hiddenFromList: false, description: 'Appears at frame'},
  },
});
