import {AbsoluteFill} from 'remotion';
import {CARD} from '../parts/colors';
import {Cover} from '../parts/Cover';
import {SCENES} from '../parts/timeline';

const LINE = {top: 670, fontFamily: 'Barlow', fontWeight: 800, fontSize: 92, lineHeight: 1.1, letterSpacing: '-0.02em'} as const;

// 直し続けなくても使えるよう、バージョンや入手方法のような変わるものは載せない。
export const Outro = () => (
  <AbsoluteFill>
    <Cover from={SCENES.outro.from} logoHeight={250} logoTop={330} drawAt={16} lineAt={46} lineStyle={LINE}>
      One interface. Many connections.
    </Cover>
    {/* 音声の利用規約で必要な表記。動画だけが出回っても残るよう、画面に入れる。 */}
    <div style={{position: 'absolute', right: 60, bottom: 44, color: CARD, fontSize: 26, fontWeight: 700}}>VOICEVOX:玄野武宏(CV:ガロ)</div>
  </AbsoluteFill>
);
