import {spring, useCurrentFrame, useVideoConfig} from 'remotion';
import {CARD, EDGE, FLOW, glow, PANEL, SOFT} from '../parts/colors';
import {FadeIn} from '../parts/FadeIn';
import {Headline} from '../parts/Headline';
import {Stage} from '../parts/Stage';
import {Avatar} from './Avatar';
import {ALICE} from './timeline';

const JOBS = ['ペットの情報を調べたい', '請求書を確認したい'];

// アリスの紹介。
export const Intro = () => {
  const frame = useCurrentFrame();
  const {fps} = useVideoConfig();

  return (
    <Stage from={ALICE.intro.from} light={[560, 520]} push={0.1}>
      <div style={{position: 'absolute', left: 290, top: 250, borderRadius: '50%', border: `10px solid ${CARD}`, boxShadow: glow(FLOW, 1, 160), scale: spring({frame: frame - 6, fps, config: {damping: 13, stiffness: 140}})}}>
        <Avatar size={520} />
      </div>
      <FadeIn name="Role" at={14} style={{left: 960, top: 262, color: SOFT, fontSize: 54, fontWeight: 900}}>
        運用担当
      </FadeIn>
      <Headline name="Alice" lines={['アリス']} style={{left: 950, top: 318, fontSize: 190}} />
      {JOBS.map((job, i) => (
        <div key={job} style={{position: 'absolute', left: 960, top: 590 + i * 132, padding: '16px 40px 22px', borderRadius: '36px 36px 36px 8px', background: PANEL, border: `2px solid ${EDGE}`, color: CARD, fontSize: 46, fontWeight: 900, whiteSpace: 'nowrap', transformOrigin: 'left bottom', scale: spring({frame: frame - 34 - i * 10, fps, config: {damping: 13, stiffness: 180}})}}>
          {job}
        </div>
      ))}
    </Stage>
  );
};
