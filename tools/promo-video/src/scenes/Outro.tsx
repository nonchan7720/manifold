import {AbsoluteFill} from 'remotion';
import {CARD} from '../parts/colors';
import {Cover} from '../parts/Cover';

const LINE = {top: 670, fontFamily: 'Barlow', fontWeight: 800, fontSize: 92, lineHeight: 1.1, letterSpacing: '-0.02em'} as const;

// 直し続けなくても使えるよう、バージョンや入手方法のような変わるものは載せない。
// from は、曲の拍に光を合わせるための、シーンの開始フレーム。
export const Outro = ({from}: {readonly from: number}) => (
  <AbsoluteFill>
    <Cover from={from} logoHeight={250} logoTop={330} drawAt={16} lineAt={46} lineStyle={LINE}>
      One interface. Many connections.
    </Cover>
    {/* 音声の利用規約で必要な表記。動画だけが出回っても残るよう、画面に入れる。 */}
    <div style={{position: 'absolute', right: 60, bottom: 44, color: CARD, fontSize: 26, fontWeight: 700}}>VOICEVOX:玄野武宏(CV:ガロ)</div>
  </AbsoluteFill>
);
