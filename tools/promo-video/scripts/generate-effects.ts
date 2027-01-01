// 3 本の動画の効果音を合成して、public/ に書く。タイミングは、映像と同じ timeline.ts から取る。
// 曲に重ねるので、音の高さはハ長調の音階から選ぶ。
import {ALICE, ALICE_TOTAL, CHAOS, CI, MERGE, STRENGTHS} from '../src/alice/timeline.ts';
import {BACKENDS, COMPARE, FILTER, FPS, GATES, SCENES, SCOPES, SPEC, TANGLE, TOTAL, TRANSITION} from '../src/parts/timeline.ts';
import {SHOTS, STORY, STORY_TOTAL} from '../src/story/timeline.ts';
import {createTrack, type Track} from './synth.ts';

// --- 2 本以上で使う場面。from はシーンの開始フレーム ---

const tangle = ({pluck, whoosh, clunk}: Track, from: number, {snap, flood}: {snap: number; flood: number}) => {
  for (const [i, midi] of [60, 62, 65, 67, 71, 74].entries()) {
    pluck(from + TANGLE.lineStart + i * TANGLE.lineStep, midi, 0.08, (i % 2) * 0.8 - 0.4);
  }
  whoosh(from + snap - 4, 0.4, 0.35);
  clunk(from + snap + 10, 0.6);
  whoosh(from + flood - 2, 1.3, 0.4);
};
const spec = ({pluck, clunk}: Track, from: number) => {
  clunk(from + SPEC.panel + 6, 0.35, -0.4);
  for (let i = 0; i < 19; i++) pluck(from + SPEC.tools + i * SPEC.toolStep, [74, 77, 81, 84, 86][i % 5]!, 0.05, 0.5);
};
const scopes = ({pluck, clunk, buzz}: Track, from: number) => {
  for (let i = 0; i < 2; i++) clunk(from + SCOPES.servers + i * SCOPES.serverStep + 1, 0.3, i * 0.5 - 0.5);
  buzz(from + SCOPES.servers + 2 * SCOPES.serverStep + 1);
  for (let i = 0; i < 4; i++) pluck(from + SCOPES.tools + Math.floor(i / 2) * 15 + (i % 2) * 5, [74, 77, 77, 81][i]!, 0.1, i * 0.25 - 0.4);
};
const gates = ({clunk, buzz, boom}: Track, from: number) => {
  for (const [i, at] of GATES.drop.entries()) clunk(from + at, 0.42, i * 0.4 - 0.4);
  boom(from + GATES.blocked);
  buzz(from + GATES.blocked);
};
const backends = ({pluck, clunk}: Track, from: number) => {
  for (const [i, at] of BACKENDS.arrive.entries()) {
    clunk(from + at, 0.3, 0.4);
    pluck(from + at, [74, 77, 81][i]!, 0.14, 0.4);
  }
};
const filter = ({pluck, clunk, boom}: Track, from: number) => {
  clunk(from + FILTER.valve + 2, 0.4);
  pluck(from + FILTER.slim, 81, 0.16, -0.4);
  pluck(from + FILTER.slim + 4, 86, 0.16, -0.4);
  boom(from + FILTER.slim + 43);
};

// --- 機能紹介（Promo） ---
{
  const track = createTrack(TOTAL);
  const {title, compare, outro} = SCENES;
  tangle(track, SCENES.tangle.from, TANGLE);
  spec(track, SCENES.spec.from);
  scopes(track, SCENES.scopes.from);
  gates(track, SCENES.gates.from);
  backends(track, SCENES.backends.from);
  filter(track, SCENES.filter.from);
  for (const {from} of [SCENES.spec, SCENES.scopes, SCENES.gates, SCENES.backends, SCENES.filter, compare, outro]) track.whoosh(from, TRANSITION / FPS + 0.1);
  // 比較表の行は、曲の邪魔をしないよう、高さの無い小さな音だけにする。
  for (let i = 0; i < 5; i++) track.tick(compare.from + COMPARE.row + i * COMPARE.rowStep, 0.14, -0.2);
  for (const at of [title.from, compare.from + COMPARE.done, outro.from + 16]) track.boom(at);
  track.save('effects.wav');
}

// --- 担当者の一人語り（Story） ---
{
  const track = createTrack(STORY_TOTAL);
  const {morning, first, rush, night, log, realize, title, rules, evening, home, outro} = SHOTS;
  for (let i = 0; i < 11; i++) track.tick(morning.from + 8 + i * 4 + (i % 3), 0.05, -0.2);
  track.pop(morning.from + STORY.request - 10, 0.26, 0.3);
  track.whoosh(first.from + 20, 0.8, 0.25);
  track.clunk(first.from + 44, 0.45, 0.3);
  for (const [i, at] of [62, 74, 86, 96].entries()) track.pop(first.from + at, 0.17, (i % 2) * 0.8 - 0.4);
  for (const [i, at] of [18, 52, 80, 100, 118, 133, 146, 157, 167, 176].entries()) track.pop(rush.from + at, 0.16 + i * 0.016, (i % 3) * 0.3);
  track.rumble(SHOTS.tangle.from + 20, 6, 0.4);
  // 金曜の夜は、音を引いてから電話を鳴らす。
  track.boom(night.from + STORY.alert, 0.7);
  for (let i = 0; i < 3; i++) track.vibrate(night.from + STORY.alert + i * 44, 1, 0.34);
  for (let i = 0; i < 7; i++) track.tick(log.from + 10 + i * 4, 0.12);
  track.boom(log.from + 142, 0.7);
  track.boom(realize.from + STORY.cause, 0.35);
  track.rise(realize.from + STORY.pull, (title.from - realize.from - STORY.pull) / FPS, 0.55);
  track.boom(title.from, 0.75);
  track.whoosh(title.from, 1.2, 0.35);
  for (let i = 0; i < 3; i++) track.clunk(rules.from + 58 + i * 9, 0.25, 0.4);
  track.whoosh(rules.from + 86, 0.6, 0.2);
  track.boom(rules.from + STORY.record - 6, 0.4);
  track.buzz(rules.from + STORY.record - 6);
  track.pop(evening.from + 28, 0.24, 0.3);
  track.pop(evening.from + 74, 0.24, 0.5);
  track.clunk(evening.from + 108, 0.25, 0.1);
  track.tick(evening.from + STORY.blocked + 26, 0.16, 0.5);
  track.clunk(home.from + 48, 0.3, -0.6);
  track.boom(outro.from + 16, 0.5);
  track.save('story-effects.wav');
}

// --- アリスの話（Alice） ---
{
  const track = createTrack(ALICE_TOTAL);
  const {chaos, title, intro, ci, strengths, outro} = ALICE;
  tangle(track, chaos.from, CHAOS);
  track.rumble(chaos.from + CHAOS.threat - 10, (CHAOS.snap - CHAOS.threat) / FPS, 0.5);
  track.boom(chaos.from + CHAOS.hr + 50, 0.45);
  track.boom(chaos.from + CHAOS.remove + 58, 0.6);
  track.rise(chaos.from + CHAOS.snap - 30, 1, 0.3);
  track.boom(title.from, 0.7);
  spec(track, ALICE.spec.from);
  backends(track, ALICE.backends.from);
  track.pop(intro.from + 6, 0.26);
  track.pop(intro.from + 34, 0.18, 0.3);
  track.pop(intro.from + 44, 0.18, 0.3);
  scopes(track, ALICE.scopes.from);
  gates(track, ALICE.gates.from);
  filter(track, ALICE.filter.from);
  track.tick(ci.from + CI.change, 0.2, -0.4);
  track.boom(ci.from + CI.blocked);
  track.buzz(ci.from + CI.blocked);
  for (const [i, at] of STRENGTHS.cards.entries()) track.clunk(strengths.from + at + 6, 0.32, i * 0.5 - 0.5);
  track.rise(strengths.from + MERGE - 10, (ALICE.strengths.duration - MERGE + 10) / FPS, 0.4);
  for (const {from} of [ALICE.spec, ALICE.backends, intro, ALICE.scopes, ALICE.gates, ALICE.filter, ci, strengths]) track.whoosh(from, TRANSITION / FPS + 0.1);
  track.boom(outro.from + 16);
  track.save('alice-effects.wav');
}
