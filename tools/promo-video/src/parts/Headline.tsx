import type {CSSProperties, ReactNode} from 'react';
import {Easing, Interactive, interpolate, useCurrentFrame} from 'remotion';
import {FLOW} from './colors';

type Enter = 'rise' | 'letters' | 'wipe';

type Props = {
  // 入り方。続けて同じものを使うと単調になるので、シーンごとに変える。letters は文字列だけを渡せる。
  readonly enter: Enter;
  readonly children?: ReactNode;
  readonly style?: CSSProperties;
};

const clamp = {extrapolateLeft: 'clamp', extrapolateRight: 'clamp'} as const;
const arrive = {...clamp, easing: Easing.bezier(0.16, 1, 0.3, 1)};

const Letters = ({text, frame}: {readonly text: string; readonly frame: number}) =>
  [...text].map((letter, i) => (
    <span
      key={i}
      style={{
        opacity: interpolate(frame, [6 + i, 11 + i], [0, 1], clamp),
        filter: `blur(${interpolate(frame, [6 + i, 11 + i], [10, 0], clamp)}px)`,
      }}
    >
      {letter}
    </span>
  ));

// 見出し。着いたあとは動かさない。
const HeadlineInner = ({enter, children, style}: Props) => {
  const frame = useCurrentFrame();

  return (
    <div
      style={{
        position: 'absolute',
        left: 120,
        top: 88,
        fontSize: 104,
        fontWeight: 900,
        lineHeight: 1.3,
        whiteSpace: 'nowrap',
        overflow: enter === 'rise' ? 'hidden' : undefined,
        clipPath: enter === 'wipe' ? `inset(0 ${interpolate(frame, [6, 30], [100, 0], arrive)}% 0 0)` : undefined,
        ...style,
      }}
    >
      {enter === 'letters' && typeof children === 'string' ? (
        <Letters text={children} frame={frame} />
      ) : (
        <div style={{translate: enter === 'rise' ? interpolate(frame, [4, 24], ['0px 140px', '0px 0px'], arrive) : undefined}}>
          {children}
        </div>
      )}
    </div>
  );
};

export const Headline = Interactive.create({
  Component: HeadlineInner,
  layout: 'none',
  schema: {
    ...Interactive.textSchema,
    ...Interactive.childrenSchema,
  },
});

// 見出しの中の 1 語に引くマーカー。
export const Mark = ({at, children}: {readonly at: number; readonly children: ReactNode}) => {
  const frame = useCurrentFrame();

  return (
    <span style={{position: 'relative', display: 'inline-block'}}>
      <span
        style={{
          position: 'absolute',
          left: -8,
          right: -8,
          top: '16%',
          bottom: '8%',
          background: FLOW,
          scale: `${interpolate(frame, [at, at + 14], [0, 1], arrive)} 1`,
          transformOrigin: 'left center',
        }}
      />
      <span style={{position: 'relative'}}>{children}</span>
    </span>
  );
};
