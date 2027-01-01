import {AbsoluteFill, Easing, Interactive, interpolate, useCurrentFrame} from 'remotion';
import {FadeIn} from '../parts/FadeIn';
import {Logo} from '../parts/Logo';

export const Title = () => {
  const frame = useCurrentFrame();

  return (
    <AbsoluteFill style={{backgroundColor: '#FFC21A'}}>
      <Interactive.Div
        name="Wordmark"
        style={{
          position: 'absolute',
          left: 120,
          top: 300,
          translate: interpolate(frame, [0, 22], ['-90px 0px', '0px 0px'], {
            easing: Easing.bezier(0.16, 1, 0.3, 1),
            extrapolateLeft: 'clamp',
            extrapolateRight: 'clamp',
          }),
          opacity: interpolate(frame, [0, 8], [0, 1], {
            extrapolateLeft: 'clamp',
            extrapolateRight: 'clamp',
          }),
        }}
      >
        <Logo fontSize={330} />
      </Interactive.Div>
      <FadeIn
        name="Description"
        at={16}
        style={{
          left: 126,
          top: 676,
          fontSize: 62,
          fontWeight: 900,
        }}
      >
        API も MCP もエージェントも束ねる、MCP ゲートウェイ
      </FadeIn>
    </AbsoluteFill>
  );
};
