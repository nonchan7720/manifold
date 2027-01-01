import {Composition} from 'remotion';
import './fonts';
import {Promo} from './Promo';
import {FPS, TOTAL} from './parts/timeline';

export const RemotionRoot = () => (
  <Composition id="Promo" component={Promo} width={1920} height={1080} fps={FPS} durationInFrames={TOTAL} />
);
