import '@fontsource/barlow/700.css';
import '@fontsource/barlow/800.css';
import '@fontsource/ibm-plex-mono/500.css';
import '@fontsource/zen-kaku-gothic-new/700.css';
import '@fontsource/zen-kaku-gothic-new/900.css';
import {cancelRender, continueRender, delayRender} from 'remotion';

// 日本語フォントは unicode-range で 100 以上のファイルに分かれている。描画してから読み始めると
// 最初の数フレームが代替フォントになるので、全部読み終わるまでレンダリングを待たせる。
const handle = delayRender('Loading fonts');

Promise.all([...document.fonts].map((font) => font.load()))
  .then(() => continueRender(handle))
  .catch((err) => cancelRender(err));
