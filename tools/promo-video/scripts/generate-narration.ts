// 3 本の動画のナレーションを VOICEVOX で合成して public/ に書く。先に、エンジンを手元で動かしておく:
//   docker run --rm -p 127.0.0.1:50021:50021 voicevox/voicevox_engine:cpu-0.27.0
// 話者を変えるときは、その話者の利用規約を確かめて、画面の表記（src/scenes/Outro.tsx）と README も直す。
import {execFileSync} from 'node:child_process';
import {mkdirSync, rmSync, writeFileSync} from 'node:fs';
import {fileURLToPath} from 'node:url';
import {ALICE_NARRATION} from '../src/alice/narration.ts';
import {type Line, NARRATION} from '../src/parts/narration.ts';
import {FPS} from '../src/parts/timeline.ts';
import {STORY_LINES} from '../src/story/narration.ts';

const ENGINE = 'http://127.0.0.1:50021';
const RATE = 48000;
const HEADER = 44; // WAV の先頭のヘッダー。続きは 16bit モノラルの波形
const LOUDNESS = 0.13;
const TONE = {intonationScale: 1.15, prePhonemeLength: 0.05, postPhonemeLength: 0.1, outputSamplingRate: RATE, outputStereo: false};

const post = async (path: string, body?: unknown) => {
  const response = await fetch(`${ENGINE}${path}`, {
    method: 'POST',
    headers: {'Content-Type': 'application/json'},
    body: body === undefined ? null : JSON.stringify(body),
  });
  if (!response.ok) throw new Error(`${path}: ${response.status} ${await response.text()}`);
  return response;
};
// 曲に埋もれないよう、文ごとの大きさ（実効値）をそろえる。はみ出す山は、割れないように丸める。
const level = (wav: Buffer) => {
  let sum = 0;
  for (let i = HEADER; i < wav.length; i += 2) sum += (wav.readInt16LE(i) / 32768) ** 2;
  const gain = LOUDNESS / Math.sqrt(sum / ((wav.length - HEADER) / 2));
  for (let i = HEADER; i < wav.length; i += 2) {
    wav.writeInt16LE(Math.round(Math.tanh((wav.readInt16LE(i) / 32768) * gain) * 0.9 * 32767), i);
  }
};

// 話者は玄野武宏。ストーリーは一人語りなので、少しゆっくり読み、文ごとに声の調子（style）を変える。
const NORMAL = 11;
const narrated = (lines: readonly Line[]) => lines.map((line) => ({...line, style: NORMAL}));
const FILMS = [
  {folder: 'narration', lengths: '../src/parts/narration-lengths.json', speed: 1.08, lines: narrated(NARRATION)},
  {folder: 'story', lengths: '../src/story/narration-lengths.json', speed: 1, lines: STORY_LINES},
  {folder: 'alice', lengths: '../src/alice/narration-lengths.json', speed: 1.1, lines: narrated(ALICE_NARRATION)},
];
const file = (path: string) => fileURLToPath(new URL(path, import.meta.url));

// 引数でフォルダー名を渡すと、その動画の分だけを作り直す（例: pnpm run narration story）。
const only = process.argv.slice(2);
for (const {folder, lengths, speed, lines} of FILMS) {
  if (only.length > 0 && !only.includes(folder)) continue;
  mkdirSync(file(`../public/${folder}/`), {recursive: true});
  const frames: Record<string, number> = {};
  for (const {id, text, style} of lines) {
    const query: unknown = await (await post(`/audio_query?speaker=${style}&text=${encodeURIComponent(text)}`)).json();
    const wav = Buffer.from(await (await post(`/synthesis?speaker=${style}`, {...(query as object), ...TONE, speedScale: speed})).arrayBuffer());
    level(wav);
    const temporary = file(`../public/${folder}/${id}.wav`);
    writeFileSync(temporary, wav);
    // リポジトリに入れるので、圧縮する。ffmpeg は Remotion に付いているものを使う。
    execFileSync('pnpm', ['exec', 'remotion', 'ffmpeg', '-v', 'error', '-y', '-i', temporary, '-c:a', 'libopus', '-b:a', '96k', file(`../public/${folder}/${id}.ogg`)]);
    rmSync(temporary);
    frames[id] = Math.ceil(((wav.length - HEADER) / 2 / RATE) * FPS);
  }
  writeFileSync(file(lengths), `${JSON.stringify(frames, null, 2)}\n`);
}
