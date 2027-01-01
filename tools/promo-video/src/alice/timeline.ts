// アリスの話（Alice）のタイミング。単位はフレーム（30fps）。
import {sequencer} from '../parts/timeline.ts';

const {scene, total} = sequencer();

// 絡まった線が、まとまる時点（snap）と、マークへ飛び込む時点（flood）。
// threat の間は、線の手前に「もしも」を重ねる。hr と remove は、AI のカーソルが手を伸ばす時点。
export const CHAOS = {threat: 126, hr: 136, remove: 232, snap: 322, flood: 396};

export const ALICE = {
  chaos: scene(435, 0),
  title: scene(120, 0), // 直前が青で埋まるので、転換を挟まずにつなぐ
  spec: scene(190),
  backends: scene(185),
  intro: scene(105),
  scopes: scene(200),
  gates: scene(305),
  filter: scene(195),
  ci: scene(190),
  strengths: scene(170),
  outro: scene(200, 0),
};
export const ALICE_TOTAL = total();

export const CI = {change: 30, arrive: 78, blocked: 92};
export const STRENGTHS = {cards: [26, 41, 56]};
export const MERGE = ALICE.strengths.duration - 30; // 光の線が中央へ集まり始める
