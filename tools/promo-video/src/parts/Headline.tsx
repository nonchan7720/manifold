import type {CSSProperties} from 'react';
import {Easing, Interactive, interpolate, useCurrentFrame} from 'remotion';
import {CARD, FLOW, NIGHT} from './colors';

type Props = {
  // 1 文字ずつ起き上がって現れる。行は配列で分ける。
  readonly lines: readonly string[];
  // この語だけ色を変えて光らせる。
  readonly accent?: string;
  readonly style?: CSSProperties;
};

const clamp = {extrapolateLeft: 'clamp', extrapolateRight: 'clamp'} as const;
const arrive = {...clamp, easing: Easing.bezier(0.16, 1, 0.3, 1)};

const HeadlineInner = ({lines, accent, style}: Props) => {
  const frame = useCurrentFrame();
  let order = 0;

  return (
    <div
      style={{
        position: 'absolute',
        left: 110,
        top: 76,
        color: CARD,
        fontSize: 116,
        fontWeight: 900,
        lineHeight: 1.22,
        whiteSpace: 'nowrap',
        perspective: 900,
        textShadow: `0 6px 40px ${NIGHT}`,
        ...style,
      }}
    >
      {lines.map((line) => {
        const start = accent ? line.indexOf(accent) : -1;
        return (
          <div key={line}>
            {[...line].map((letter, i) => {
              const at = 4 + order++ * 0.9;
              const shown = interpolate(frame, [at, at + 16], [0, 1], arrive);
              const lit = start >= 0 && i >= start && i < start + (accent?.length ?? 0);
              return (
                <span
                  key={i}
                  style={{
                    display: 'inline-block',
                    whiteSpace: 'pre',
                    transformOrigin: 'center bottom',
                    opacity: interpolate(frame, [at, at + 5], [0, 1], clamp),
                    transform: `translateY(${(1 - shown) * 70}px) rotateX(${(1 - shown) * -80}deg)`,
                    color: lit ? FLOW : undefined,
                    textShadow: lit ? `0 0 44px ${FLOW}` : undefined,
                  }}
                >
                  {letter}
                </span>
              );
            })}
          </div>
        );
      })}
    </div>
  );
};

export const Headline = Interactive.create({
  Component: HeadlineInner,
  layout: 'none',
  schema: {...Interactive.textSchema},
});
