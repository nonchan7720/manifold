// 効果音を合成する道具。1 本の動画につき 1 つ作り、音を置いてから save で WAV に書く。
import {writeFileSync} from 'node:fs';
import {FPS} from '../src/parts/timeline.ts';

const RATE = 44100;

// total は動画の長さ（フレーム）。
export const createTrack = (total: number) => {
  const LENGTH = Math.ceil((total / FPS) * RATE);
  const effects = [new Float32Array(LENGTH), new Float32Array(LENGTH)] as const;

  // 毎回同じ波形になるよう、乱数は固定の種から作る。
  let seed = 7;
  const noise = () => {
    seed = (seed * 16807) % 2147483647;
    return (seed / 2147483647) * 2 - 1;
  };
  const hz = (midi: number) => 440 * 2 ** ((midi - 69) / 12);

  // at はフレーム、seconds は秒。voice は経過秒から波形を返す。
  const play = (at: number, seconds: number, gain: number, pan: number, voice: (t: number) => number) => {
    const start = Math.round((at / FPS) * RATE);
    const count = Math.round(seconds * RATE);
    const left = gain * Math.cos(((pan + 1) * Math.PI) / 4);
    const right = gain * Math.sin(((pan + 1) * Math.PI) / 4);
    for (let i = 0; i < count && start + i < LENGTH; i++) {
      const t = i / RATE;
      // 端のクリック音を防ぐ。
      const edge = Math.min(1, t / 0.002, (seconds - t) / 0.01);
      const value = voice(t) * edge;
      effects[0][start + i]! += value * left;
      effects[1][start + i]! += value * right;
    }
  };

  // 倍音を重ねた減衰音。partials は [基音との比, 大きさ, 余分な減衰の速さ]。
  type Partial = readonly [ratio: number, level: number, decay: number];
  const struck = (at: number, midi: number, seconds: number, gain: number, pan: number, decay: number, partials: readonly Partial[]) => {
    const f = hz(midi);
    play(at, seconds, gain, pan, (t) =>
      partials.reduce((sum, [ratio, level, extra]) => sum + level * Math.sin(2 * Math.PI * ratio * f * t) * Math.exp(-t * extra), 0) * Math.exp(-t * decay));
  };

  const pluck = (at: number, midi: number, gain = 0.13, pan = 0) =>
    struck(at, midi, 0.9, gain, pan, 5.5, [[1, 1, 0], [2, 0.45, 9], [3, 0.2, 16]]);

  // カメラの移動に合わせた風切り音。
  const whoosh = (at: number, seconds = 0.75, gain = 0.3) => {
    let low = 0;
    play(at, seconds, gain, 0, (t) => {
      const shape = Math.sin((Math.PI * t) / seconds) ** 2;
      low += (noise() - low) * (0.03 + 0.22 * shape);
      return low * shape * 2;
    });
  };

  // 金属の部品がはまる音。
  const clunk = (at: number, gain = 0.4, pan = 0) =>
    play(at, 0.4, gain, pan, (t) =>
      Math.sin(2 * Math.PI * 92 * t) * Math.exp(-t * 20) +
      0.35 * Math.sin(2 * Math.PI * 611 * t) * Math.exp(-t * 32) +
      0.22 * Math.sin(2 * Math.PI * 1480 * t) * Math.exp(-t * 46) +
      0.3 * noise() * Math.exp(-t * 130));

  // 見せ場に置く、低く落ちる衝撃音。
  const boom = (at: number, gain = 0.55) =>
    play(at, 1.3, gain, 0, (t) =>
      Math.sin(2 * Math.PI * (38 * t + 3.2 * (1 - Math.exp(-t * 14)))) * Math.exp(-t * 3.4) + 0.16 * noise() * Math.exp(-t * 22));

  // 拒否の音。
  const buzz = (at: number) =>
    play(at, 0.34, 0.16, 0, (t) =>
      (Math.sign(Math.sin(2 * Math.PI * 110 * t)) + Math.sign(Math.sin(2 * Math.PI * 116.5 * t))) * 0.5 * Math.exp(-t * 7));

  // 画面の中で何かが起きたことだけを伝える、高さを感じさせない小さな音。
  const tick = (at: number, gain = 0.12, pan = 0) =>
    play(at, 0.06, gain, pan, (t) => (noise() * 0.6 + Math.sin(2 * Math.PI * 1900 * t) * 0.4) * Math.exp(-t * 95));

  // 吹き出しが届く音。
  const pop = (at: number, gain = 0.2, pan = 0) =>
    play(at, 0.16, gain, pan, (t) => Math.sin(2 * Math.PI * (430 * t + 1300 * t * t)) * Math.exp(-t * 26));

  // 机の上で震える電話。
  const vibrate = (at: number, seconds = 1, gain = 0.3) =>
    play(at, seconds, gain, 0.4, (t) => {
      const shake = Math.max(0, Math.sin(2 * Math.PI * 12 * t)) ** 0.5;
      return (Math.sin(2 * Math.PI * 148 * t) + 0.5 * Math.sin(2 * Math.PI * 296 * t) + 0.3 * Math.sin(2 * Math.PI * 740 * t)) * shake * Math.min(1, t * 30, (seconds - t) * 20);
    });

  // 場面が変わる瞬間へ向けて、せり上がる音。
  const rise = (at: number, seconds: number, gain = 0.4) => {
    let low = 0;
    play(at, seconds, gain, 0, (t) => {
      const k = (t / seconds) ** 2;
      low += (noise() - low) * (0.01 + 0.35 * k);
      return (low * 1.6 + 0.25 * Math.sin(2 * Math.PI * (60 * t + (70 * t * t) / seconds))) * k;
    });
  };

  // 低くうなる、不穏な音。
  const rumble = (at: number, seconds: number, gain = 0.3) =>
    play(at, seconds, gain, 0, (t) => (Math.sin(2 * Math.PI * 43 * t) + 0.6 * Math.sin(2 * Math.PI * 45.5 * t)) * Math.sin((Math.PI * t) / seconds) ** 1.5);

  // 16bit ステレオの WAV にして、public/ に書く。
  const save = (name: string) => {
    const peak = effects.reduce((max, channel) => channel.reduce((m, v) => Math.max(m, Math.abs(v)), max), 0);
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
      for (const [c, channel] of effects.entries()) {
        wav.writeInt16LE(Math.round((channel[i]! / peak) * 0.84 * 32767), 44 + i * 4 + c * 2);
      }
    }
    writeFileSync(new URL(`../public/${name}`, import.meta.url), wav);
  };

  return {pluck, whoosh, clunk, boom, buzz, tick, pop, vibrate, rise, rumble, save};
};

export type Track = ReturnType<typeof createTrack>;
