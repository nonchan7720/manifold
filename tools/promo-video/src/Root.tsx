import {Composition} from 'remotion';
import {Alice} from './alice/Alice';
import {ALICE_TOTAL} from './alice/timeline';
import './fonts';
import {Promo} from './Promo';
import {FPS, TOTAL} from './parts/timeline';
import {Story} from './story/Story';
import {STORY_TOTAL} from './story/timeline';

export const RemotionRoot = () => (
  <>
    <Composition id="Promo" component={Promo} width={1920} height={1080} fps={FPS} durationInFrames={TOTAL} />
    <Composition id="Story" component={Story} width={1920} height={1080} fps={FPS} durationInFrames={STORY_TOTAL} />
    <Composition id="Alice" component={Alice} width={1920} height={1080} fps={FPS} durationInFrames={ALICE_TOTAL} />
  </>
);
