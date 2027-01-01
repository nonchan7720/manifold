// ストーリー版のタイミング。単位はフレーム（30fps）。
import {sequencer} from '../parts/timeline.ts';

const {scene, total} = sequencer();

// 章の変わり目は、重ねて溶かす。金曜の夜と、記録を調べる場面へは、間を置かずに切り替える。
export const SHOTS = {
  morning: scene(165, 0),
  first: scene(150, 14),
  rush: scene(225, 14),
  tangle: scene(200, 20),
  night: scene(215, 0),
  log: scene(235, 0),
  realize: scene(210, 20),
  title: scene(150, 0),
  rules: scene(330, 20),
  evening: scene(225, 20),
  home: scene(130, 20),
  outro: scene(200, 24),
};
export const STORY_TOTAL = total();

// 以下は、そのショットの先頭からのフレーム。
export const STORY = {
  request: 52,
  alert: 84, // 電話が鳴り始める
  cause: 108,
  pull: 128, // 絡まった線が、1 点へ集まり始める
  record: 168,
  blocked: 104, // 許していない呼び出しが止まる
};
