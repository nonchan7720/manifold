// 動画の音を合成して public/soundtrack.wav に書く。素材を使わないので、権利の確認が要らない。
// 120bpm = 1 拍 15 フレーム。効果音のタイミングは src/parts/timeline.ts から取る。
import {mkdirSync, writeFileSync} from 'node:fs';
import {BACKENDS, COMPARE, FILTER, FPS, GATES, SCENES, SCOPES, SPEC, TANGLE, TOTAL, TRANSITION} from '../src/parts/timeline.ts';

const RATE = 44100;
const LENGTH = Math.ceil((TOTAL / FPS) * RATE);
const music = [new Float32Array(LENGTH), new Float32Array(LENGTH)] as const;
const effects = [new Float32Array(LENGTH), new Float32Array(LENGTH)] as const;
type Bus = typeof music;

// 毎回同じ波形になるよう、乱数は固定の種から作る。
let seed = 7;
const noise = () => {
  seed = (seed * 16807) % 2147483647;
  return (seed / 2147483647) * 2 - 1;
};
const hz = (midi: number) => 440 * 2 ** ((midi - 69) / 12);

// at はフレーム、seconds は秒。voice は経過秒から波形を返す。
const play = (bus: Bus, at: number, seconds: number, gain: number, pan: number, voice: (t: number) => number) => {
  const start = Math.round((at / FPS) * RATE);
  const count = Math.round(seconds * RATE);
  const left = gain * Math.cos(((pan + 1) * Math.PI) / 4);
  const right = gain * Math.sin(((pan + 1) * Math.PI) / 4);
  for (let i = 0; i < count && start + i < LENGTH; i++) {
    const t = i / RATE;
    // 端のクリック音を防ぐ。
    const edge = Math.min(1, t / 0.002, (seconds - t) / 0.01);
    const value = voice(t) * edge;
    bus[0][start + i]! += value * left;
    bus[1][start + i]! += value * right;
  }
};

const kick = (at: number, gain = 0.6) =>
  play(music, at, 0.32, gain, 0, (t) => Math.sin(2 * Math.PI * (46 * t + 5.5 * (1 - Math.exp(-t * 32)))) * Math.exp(-t * 11));

const hat = (at: number, gain = 0.07) => {
  let last = 0;
  play(music, at, 0.06, gain, 0.25, (t) => {
    const n = noise();
    const high = n - last;
    last = n;
    return high * Math.exp(-t * 70);
  });
};

const bass = (at: number, midi: number, seconds = 0.22) => {
  const f = hz(midi);
  play(music, at, seconds, 0.24, 0, (t) => {
    let v = 0;
    for (let n = 1; n <= 7; n++) v += Math.sin(2 * Math.PI * f * n * t) / n * Math.exp(-t * n * 2.6);
    return v * Math.exp(-t * 3);
  });
};

// 倍音を重ねた減衰音。partials は [基音との比, 大きさ, 余分な減衰の速さ]。
type Partial = readonly [ratio: number, level: number, decay: number];
const struck = (bus: Bus, at: number, midi: number, seconds: number, gain: number, pan: number, decay: number, partials: readonly Partial[]) => {
  const f = hz(midi);
  play(bus, at, seconds, gain, pan, (t) =>
    partials.reduce((sum, [ratio, level, extra]) => sum + level * Math.sin(2 * Math.PI * ratio * f * t) * Math.exp(-t * extra), 0) * Math.exp(-t * decay));
};

const pluck = (at: number, midi: number, gain = 0.13, pan = 0, bus: Bus = music) =>
  struck(bus, at, midi, 0.9, gain, pan, 5.5, [[1, 1, 0], [2, 0.45, 9], [3, 0.2, 16]]);

// 比較表で使う鈴のような音。倍音を整数からずらして、金属の響きにする。
const bell = (at: number, midi: number, gain = 0.16, pan = 0, seconds = 1.6) =>
  struck(effects, at, midi, seconds, gain, pan, 3.6, [[1, 1, 0], [2, 0.4, 5], [2.76, 0.25, 12], [5.4, 0.12, 26]]);

const pad = (at: number, frames: number, notes: readonly number[], gain = 0.035) => {
  const seconds = frames / FPS;
  for (const [i, midi] of notes.entries()) {
    const f = hz(midi);
    play(music, at, seconds, gain, i % 2 === 0 ? -0.5 : 0.5, (t) => {
      const swell = Math.min(1, t / 0.4, (seconds - t) / 0.5);
      return swell * (Math.sin(2 * Math.PI * f * t) + Math.sin(2 * Math.PI * f * 1.004 * t) + 0.3 * Math.sin(2 * Math.PI * 2 * f * t));
    });
  }
};

// カメラの移動に合わせた風切り音。
const whoosh = (at: number, seconds = 0.75, gain = 0.3) => {
  let low = 0;
  play(effects, at, seconds, gain, 0, (t) => {
    const shape = Math.sin((Math.PI * t) / seconds) ** 2;
    low += (noise() - low) * (0.03 + 0.22 * shape);
    return low * shape * 2;
  });
};

// 金属の部品がはまる音。
const clunk = (at: number, gain = 0.4, pan = 0) =>
  play(effects, at, 0.4, gain, pan, (t) =>
    Math.sin(2 * Math.PI * 92 * t) * Math.exp(-t * 20) +
    0.35 * Math.sin(2 * Math.PI * 611 * t) * Math.exp(-t * 32) +
    0.22 * Math.sin(2 * Math.PI * 1480 * t) * Math.exp(-t * 46) +
    0.3 * noise() * Math.exp(-t * 130));

const buzz = (at: number) =>
  play(effects, at, 0.34, 0.16, 0, (t) =>
    (Math.sign(Math.sin(2 * Math.PI * 110 * t)) + Math.sign(Math.sin(2 * Math.PI * 116.5 * t))) * 0.5 * Math.exp(-t * 7));

// --- 効果音 ---
const {tangle, title, spec, scopes, gates, backends, filter, compare, outro} = SCENES;

// 線が増えるたびに、わざと半音でぶつかる音を足して落ち着かなくする。
for (const [i, midi] of [62, 63, 69, 68, 74, 73].entries()) {
  pluck(tangle.from + TANGLE.lineStart + i * TANGLE.lineStep, midi, 0.15, (i % 2) * 0.8 - 0.4, effects);
}
whoosh(tangle.from + TANGLE.snap - 4, 0.4, 0.35);
clunk(tangle.from + TANGLE.snap + 10, 0.6);
whoosh(tangle.from + TANGLE.flood - 2, 1.3, 0.4);
for (const scene of [spec, scopes, gates, backends, filter, compare, outro]) {
  whoosh(scene.from, TRANSITION / FPS + 0.1);
}
clunk(spec.from + SPEC.panel + 6, 0.35, -0.4);
for (let i = 0; i < 19; i++) {
  pluck(spec.from + SPEC.tools + i * SPEC.toolStep, [74, 77, 81, 84, 86][i % 5]! , 0.05, 0.5, effects);
}
for (let i = 0; i < 2; i++) clunk(scopes.from + SCOPES.servers + i * SCOPES.serverStep + 1, 0.3, i * 0.5 - 0.5);
buzz(scopes.from + SCOPES.servers + 2 * SCOPES.serverStep + 1);
for (let i = 0; i < 4; i++) {
  pluck(scopes.from + SCOPES.tools + Math.floor(i / 2) * 15 + (i % 2) * 5, [74, 77, 77, 81][i]!, 0.1, i * 0.25 - 0.4, effects);
}
for (const [i, at] of GATES.drop.entries()) clunk(gates.from + at, 0.42, i * 0.4 - 0.4);
buzz(gates.from + GATES.blocked);
for (const [i, at] of BACKENDS.arrive.entries()) {
  clunk(backends.from + at, 0.3, 0.4);
  pluck(backends.from + at, [74, 77, 81][i]!, 0.14, 0.4, effects);
}
clunk(filter.from + FILTER.valve + 2, 0.4);
pluck(filter.from + FILTER.slim, 81, 0.16, -0.4, effects);
pluck(filter.from + FILTER.slim + 4, 86, 0.16, -0.4, effects);

// 1 行ごとにドレミファソ、列が光る間にラ・シ、全部そろったら高いドと、その上の和音で決める。
for (const [i, midi] of [72, 74, 76, 77, 79].entries()) bell(compare.from + COMPARE.row + i * COMPARE.rowStep, midi, 0.17, -0.2);
bell(compare.from + COMPARE.sweep, 81, 0.17, -0.1);
bell(compare.from + (COMPARE.sweep + COMPARE.done) / 2, 83, 0.17, 0);
for (const [i, midi] of [84, 88, 91, 96].entries()) bell(compare.from + COMPARE.done + i * 2, midi, i === 0 ? 0.24 : 0.11, i * 0.2 - 0.2, 2.6);

// --- 音楽（1 小節 = 60 フレーム） ---
const BEAT = 15;
const CHORDS = [
  {root: 38, notes: [62, 65, 69, 72]},
  {root: 34, notes: [62, 65, 70, 74]},
  {root: 41, notes: [60, 65, 69, 72]},
  {root: 36, notes: [60, 64, 67, 74]},
] as const;
// ドレミファソラシドが濁らないよう、その間だけハ長調の和音（C → Am → G → C）にする。
const SCALE_CHORDS = [
  {root: 36, notes: [60, 64, 67, 72]},
  {root: 33, notes: [60, 64, 69, 72]},
  {root: 31, notes: [59, 62, 67, 71]},
  {root: 36, notes: [60, 64, 67, 72]},
] as const;
const scaleStart = compare.from + COMPARE.row;

pad(0, TANGLE.snap, [50, 57], 0.03);
for (let at = title.from; at < outro.from + 20; at += BEAT) {
  const beat = (at - title.from) / BEAT;
  const chord = SCALE_CHORDS[Math.floor((at - scaleStart) / (BEAT * 4))] ?? CHORDS[Math.floor(beat / 4) % CHORDS.length]!;
  // 音階が上がる間はキックを抜いて静かにし、高いドと同時に戻す。
  if (at < compare.from || at >= compare.from + COMPARE.done) kick(at);
  hat(at + BEAT / 2);
  bass(at, chord.root);
  bass(at + BEAT / 2, chord.root + 12, 0.14);
  if (beat % 4 === 0) pad(at, BEAT * 4, chord.notes);
  // 題名のあとから、分散和音を重ねる。
  if (at >= spec.from) {
    pluck(at, chord.notes[beat % 4]! + 12, 0.07, -0.35);
    pluck(at + BEAT / 2, chord.notes[(beat + 2) % 4]! + 12, 0.05, 0.35);
  }
}
const last = outro.from + TRANSITION;
kick(last, 0.7);
bass(last, 38, 2.4);
pad(last, TOTAL - last, [50, 57, 62, 65, 69], 0.05);
for (const [i, midi] of [74, 77, 81, 86].entries()) pluck(last + i * 4, midi, 0.13, i * 0.3 - 0.45);

// --- 書き出し（16bit ステレオの WAV） ---
const mixed = music.map((channel, c) => channel.map((v, i) => Math.tanh((v + effects[c]![i]!) * 1.1)));
const peak = mixed.reduce((max, channel) => channel.reduce((m, v) => Math.max(m, Math.abs(v)), max), 0);
const wav = Buffer.alloc(44 + LENGTH * 4);
wav.write('RIFF', 0);
wav.writeUInt32LE(36 + LENGTH * 4, 4);
wav.write('WAVEfmt ', 8);
wav.writeUInt32LE(16, 16);
wav.writeUInt16LE(1, 20);
wav.writeUInt16LE(2, 22);
wav.writeUInt32LE(RATE, 24);
wav.writeUInt32LE(RATE * 4, 28);
wav.writeUInt16LE(4, 32);
wav.writeUInt16LE(16, 34);
wav.write('data', 36);
wav.writeUInt32LE(LENGTH * 4, 40);
for (let i = 0; i < LENGTH; i++) {
  // 最後の 0.8 秒で音を消す。
  const fade = Math.min(1, (LENGTH - i) / (RATE * 0.8));
  for (const [c, channel] of mixed.entries()) {
    wav.writeInt16LE(Math.round((channel[i]! / peak) * fade * 0.84 * 32767), 44 + i * 4 + c * 2);
  }
}
// public/ にはこのファイルしか無く、clone した直後はディレクトリごと無い。
mkdirSync(new URL('../public/', import.meta.url), {recursive: true});
writeFileSync(new URL('../public/soundtrack.wav', import.meta.url), wav);
