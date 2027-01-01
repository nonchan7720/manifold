import {linearTiming, TransitionSeries} from '@remotion/transitions';
import {slide} from '@remotion/transitions/slide';
import {AbsoluteFill, Easing} from 'remotion';
import {Captions} from '../parts/Captions';
import {CARD, NIGHT} from '../parts/colors';
import {Sound} from '../parts/Sound';
import {TRANSITION} from '../parts/timeline';
import {zoomThrough} from '../parts/zoomThrough';
import {Backends} from '../scenes/Backends';
import {Filter} from '../scenes/Filter';
import {Gates} from '../scenes/Gates';
import {Outro} from '../scenes/Outro';
import {Scopes} from '../scenes/Scopes';
import {Spec} from '../scenes/Spec';
import {Tangle} from '../scenes/Tangle';
import {Title} from '../scenes/Title';
import {Avatar} from './Avatar';
import {Ci} from './Ci';
import {Intro} from './Intro';
import {ALICE_NARRATION} from './narration';
import {Strengths} from './Strengths';
import {Threat} from './Threat';
import {ALICE, CHAOS} from './timeline';

const timing = linearTiming({durationInFrames: TRANSITION, easing: Easing.bezier(0.7, 0, 0.2, 1)});
const through = {presentation: zoomThrough(), timing};
const across = {presentation: slide({direction: 'from-right'}), timing, motionBlur: {shutterAngle: 180, samples: 16}};

// 社員のアリスと AI を通して、機能を 1 つの話にした版。機能の場面は、紹介動画（Promo）と同じものを使う。
export const Alice = () => (
  <AbsoluteFill style={{backgroundColor: NIGHT, color: CARD, fontFamily: '"Zen Kaku Gothic New"', fontFeatureSettings: '"palt"'}}>
    <TransitionSeries>
      <TransitionSeries.Sequence name="Chaos" durationInFrames={ALICE.chaos.duration}>
        <Tangle from={ALICE.chaos.from} moments={CHAOS}>
          <Threat />
        </Tangle>
      </TransitionSeries.Sequence>
      <TransitionSeries.Sequence name="Title" durationInFrames={ALICE.title.duration}>
        <Title from={ALICE.title.from} />
      </TransitionSeries.Sequence>
      <TransitionSeries.Transition {...through} />
      <TransitionSeries.Sequence name="Spec" durationInFrames={ALICE.spec.duration}>
        <Spec from={ALICE.spec.from} />
      </TransitionSeries.Sequence>
      <TransitionSeries.Transition {...across} />
      <TransitionSeries.Sequence name="Backends" durationInFrames={ALICE.backends.duration}>
        <Backends from={ALICE.backends.from} />
      </TransitionSeries.Sequence>
      <TransitionSeries.Transition {...through} />
      <TransitionSeries.Sequence name="Alice" durationInFrames={ALICE.intro.duration}>
        <Intro />
      </TransitionSeries.Sequence>
      <TransitionSeries.Transition {...across} />
      <TransitionSeries.Sequence name="Scopes" durationInFrames={ALICE.scopes.duration}>
        <Scopes
          from={ALICE.scopes.from}
          user={
            <span style={{display: 'flex', alignItems: 'center', gap: 20, margin: '-4px 0 -8px -32px'}}>
              <Avatar size={78} />
              alice
            </span>
          }
        />
      </TransitionSeries.Sequence>
      <TransitionSeries.Transition {...through} />
      <TransitionSeries.Sequence name="Gates" durationInFrames={ALICE.gates.duration}>
        <Gates from={ALICE.gates.from} />
      </TransitionSeries.Sequence>
      <TransitionSeries.Transition {...across} />
      <TransitionSeries.Sequence name="Filter" durationInFrames={ALICE.filter.duration}>
        <Filter from={ALICE.filter.from} />
      </TransitionSeries.Sequence>
      <TransitionSeries.Transition {...across} />
      <TransitionSeries.Sequence name="CI" durationInFrames={ALICE.ci.duration}>
        <Ci />
      </TransitionSeries.Sequence>
      <TransitionSeries.Transition {...through} />
      <TransitionSeries.Sequence name="Strengths" durationInFrames={ALICE.strengths.duration}>
        <Strengths />
      </TransitionSeries.Sequence>
      <TransitionSeries.Sequence name="Outro" durationInFrames={ALICE.outro.duration}>
        <Outro from={ALICE.outro.from} />
      </TransitionSeries.Sequence>
    </TransitionSeries>
    <Captions lines={ALICE_NARRATION} />
    <Sound lines={ALICE_NARRATION} voices="alice" music="alice-music.ogg" effects="alice-effects.wav" />
  </AbsoluteFill>
);
