import {linearTiming, TransitionSeries} from '@remotion/transitions';
import {slide} from '@remotion/transitions/slide';
import {AbsoluteFill, Easing} from 'remotion';
import {Backends} from './scenes/Backends';
import {Compare} from './scenes/Compare';
import {Filter} from './scenes/Filter';
import {Gates} from './scenes/Gates';
import {Outro} from './scenes/Outro';
import {Scopes} from './scenes/Scopes';
import {Spec} from './scenes/Spec';
import {Tangle} from './scenes/Tangle';
import {Title} from './scenes/Title';
import {Captions} from './parts/Captions';
import {Sound} from './parts/Sound';
import {SCENES, TRANSITION} from './parts/timeline';
import {CARD, NIGHT} from './parts/colors';
import {zoomThrough} from './parts/zoomThrough';

const timing = linearTiming({
  durationInFrames: TRANSITION,
  easing: Easing.bezier(0.65, 0, 0.35, 1),
});

export const Promo = () => (
  <AbsoluteFill
    style={{
      backgroundColor: NIGHT,
      color: CARD,
      fontFamily: '"Zen Kaku Gothic New"',
      fontFeatureSettings: '"palt"',
    }}
  >
    <TransitionSeries name="Scenes">
      <TransitionSeries.Sequence name="Tangle" durationInFrames={SCENES.tangle.duration}>
        <Tangle />
      </TransitionSeries.Sequence>
      <TransitionSeries.Sequence name="Title" durationInFrames={SCENES.title.duration}>
        <Title />
      </TransitionSeries.Sequence>
      {/* 奥へ突っ込む転換と、横・縦へ振る転換を交互に使う。 */}
      <TransitionSeries.Transition presentation={zoomThrough()} timing={timing} />
      <TransitionSeries.Sequence name="Spec" durationInFrames={SCENES.spec.duration}>
        <Spec />
      </TransitionSeries.Sequence>
      <TransitionSeries.Transition presentation={slide({direction: 'from-right'})} timing={timing} motionBlur={{shutterAngle: 180, samples: 16}} />
      <TransitionSeries.Sequence name="Scopes" durationInFrames={SCENES.scopes.duration}>
        <Scopes />
      </TransitionSeries.Sequence>
      <TransitionSeries.Transition presentation={zoomThrough()} timing={timing} />
      <TransitionSeries.Sequence name="Gates" durationInFrames={SCENES.gates.duration}>
        <Gates />
      </TransitionSeries.Sequence>
      <TransitionSeries.Transition presentation={slide({direction: 'from-right'})} timing={timing} motionBlur={{shutterAngle: 180, samples: 16}} />
      <TransitionSeries.Sequence name="Backends" durationInFrames={SCENES.backends.duration}>
        <Backends />
      </TransitionSeries.Sequence>
      <TransitionSeries.Transition presentation={zoomThrough()} timing={timing} />
      <TransitionSeries.Sequence name="Filter" durationInFrames={SCENES.filter.duration}>
        <Filter />
      </TransitionSeries.Sequence>
      <TransitionSeries.Transition presentation={slide({direction: 'from-bottom'})} timing={timing} motionBlur={{shutterAngle: 180, samples: 16}} />
      <TransitionSeries.Sequence name="Compare" durationInFrames={SCENES.compare.duration}>
        <Compare />
      </TransitionSeries.Sequence>
      <TransitionSeries.Transition presentation={zoomThrough()} timing={timing} />
      <TransitionSeries.Sequence name="Outro" durationInFrames={SCENES.outro.duration}>
        <Outro />
      </TransitionSeries.Sequence>
    </TransitionSeries>
    <Captions />
    <Sound />
  </AbsoluteFill>
);
