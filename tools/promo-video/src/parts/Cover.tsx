import type {CSSProperties, ReactNode} from 'react';
import {AbsoluteFill} from 'remotion';
import {CARD} from './colors';
import {FadeIn} from './FadeIn';
import {Logo} from './Logo';
import {Pattern} from './Pattern';

type Props = {
  readonly logoHeight: number;
  readonly logoTop: number;
  readonly drawAt: number;
  // ロゴの下の一言。縦の位置と書体は lineStyle で渡す。
  readonly lineAt: number;
  readonly lineStyle: CSSProperties;
  readonly children: ReactNode;
};

// 青い画面の中央に、ロゴと一言だけを置く（題名と締め）。
export const Cover = ({logoHeight, logoTop, drawAt, lineAt, lineStyle, children}: Props) => (
  <AbsoluteFill style={{color: CARD}}>
    <Pattern />
    <div style={{position: 'absolute', left: 960, top: logoTop, translate: '-50% 0'}}>
      <Logo height={logoHeight} drawAt={drawAt} />
    </div>
    <FadeIn name="Line" at={lineAt} style={{left: 960, translate: '-50% 0', ...lineStyle}}>
      {children}
    </FadeIn>
  </AbsoluteFill>
);
