import {Cover} from '../parts/Cover';

const LINE = {top: 670, fontFamily: 'Barlow', fontWeight: 800, fontSize: 92, lineHeight: 1.1, letterSpacing: '-0.02em'} as const;

// 直し続けなくても使えるよう、バージョンや入手方法のような変わるものは載せない。
export const Outro = () => (
  <Cover logoHeight={250} logoTop={330} drawAt={16} lineAt={46} lineStyle={LINE}>
    One interface. Many connections.
  </Cover>
);
