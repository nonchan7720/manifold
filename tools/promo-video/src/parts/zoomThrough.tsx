import type {TransitionPresentation, TransitionPresentationComponentProps} from '@remotion/transitions';
import {AbsoluteFill, interpolate} from 'remotion';

// 前の画面へ突っ込んで、その奥から次の画面が現れる転換。
const ZoomThrough = ({children, presentationDirection, presentationProgress: t}: TransitionPresentationComponentProps<Record<string, never>>) => {
  const exiting = presentationDirection === 'exiting';
  // 次の画面は、縁をぼかした丸い穴が広がるように現す（縮めた画面の四角い縁を見せない）。
  const hole = `radial-gradient(circle, black ${t * 110 - 35}%, transparent ${t * 110}%)`;

  return (
    <AbsoluteFill
      style={{
        scale: exiting ? 1 + 2.2 * t * t : interpolate(t, [0, 0.55], [0.8, 1], {extrapolateRight: 'clamp'}),
        opacity: exiting ? interpolate(t, [0.6, 1], [1, 0], {extrapolateLeft: 'clamp', extrapolateRight: 'clamp'}) : 1,
        maskImage: exiting || t >= 1 ? undefined : hole,
        zIndex: exiting ? 0 : 1,
      }}
    >
      {children}
    </AbsoluteFill>
  );
};

export const zoomThrough = (): TransitionPresentation<Record<string, never>> => ({component: ZoomThrough, props: {}});
