import {linearTiming, TransitionSeries} from '@remotion/transitions';
import {fade} from '@remotion/transitions/fade';
import {AbsoluteFill, Easing} from 'remotion';
import {Captions} from '../parts/Captions';
import {CARD, NIGHT} from '../parts/colors';
import {Cover} from '../parts/Cover';
import {Sound} from '../parts/Sound';
import {Outro} from '../scenes/Outro';
import {Evening, Home} from './Ending';
import {STORY_NARRATION} from './narration';
import {Log, Night} from './Night';
import {First, Morning, Rush} from './Opening';
import {Rules} from './Rules';
import {SHOTS} from './timeline';
import {Realize, Tangled} from './Web';

// 重ねて溶かす長さ。timeline.ts の overlap と同じにする。
const dissolve = (durationInFrames: number) => ({presentation: fade(), timing: linearTiming({durationInFrames, easing: Easing.inOut(Easing.quad)})});

export const Story = () => (
  <AbsoluteFill style={{backgroundColor: NIGHT, color: CARD, fontFamily: '"Zen Kaku Gothic New"', fontFeatureSettings: '"palt"'}}>
    <TransitionSeries>
      <TransitionSeries.Sequence name="Morning" durationInFrames={SHOTS.morning.duration}>
        <Morning />
      </TransitionSeries.Sequence>
      <TransitionSeries.Transition {...dissolve(14)} />
      <TransitionSeries.Sequence name="First" durationInFrames={SHOTS.first.duration}>
        <First />
      </TransitionSeries.Sequence>
      <TransitionSeries.Transition {...dissolve(14)} />
      <TransitionSeries.Sequence name="Rush" durationInFrames={SHOTS.rush.duration}>
        <Rush />
      </TransitionSeries.Sequence>
      <TransitionSeries.Transition {...dissolve(20)} />
      <TransitionSeries.Sequence name="Tangle" durationInFrames={SHOTS.tangle.duration}>
        <Tangled />
      </TransitionSeries.Sequence>
      <TransitionSeries.Sequence name="Night" durationInFrames={SHOTS.night.duration}>
        <Night />
      </TransitionSeries.Sequence>
      <TransitionSeries.Sequence name="Log" durationInFrames={SHOTS.log.duration}>
        <Log />
      </TransitionSeries.Sequence>
      <TransitionSeries.Transition {...dissolve(20)} />
      <TransitionSeries.Sequence name="Realize" durationInFrames={SHOTS.realize.duration}>
        <Realize />
      </TransitionSeries.Sequence>
      <TransitionSeries.Sequence name="Title" durationInFrames={SHOTS.title.duration}>
        <Cover from={0} logoHeight={300} logoTop={330} drawAt={0} lineAt={200} lineStyle={{}}>
          {null}
        </Cover>
      </TransitionSeries.Sequence>
      <TransitionSeries.Transition {...dissolve(20)} />
      <TransitionSeries.Sequence name="Rules" durationInFrames={SHOTS.rules.duration}>
        <Rules />
      </TransitionSeries.Sequence>
      <TransitionSeries.Transition {...dissolve(20)} />
      <TransitionSeries.Sequence name="Evening" durationInFrames={SHOTS.evening.duration}>
        <Evening />
      </TransitionSeries.Sequence>
      <TransitionSeries.Transition {...dissolve(20)} />
      <TransitionSeries.Sequence name="Home" durationInFrames={SHOTS.home.duration}>
        <Home />
      </TransitionSeries.Sequence>
      <TransitionSeries.Transition {...dissolve(24)} />
      <TransitionSeries.Sequence name="Outro" durationInFrames={SHOTS.outro.duration}>
        <Outro from={SHOTS.outro.from - SHOTS.title.from} />
      </TransitionSeries.Sequence>
    </TransitionSeries>
    <Captions lines={STORY_NARRATION} />
    <Sound lines={STORY_NARRATION} voices="story" music="story-music.ogg" effects="story-effects.wav" />
  </AbsoluteFill>
);
