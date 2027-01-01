// ナレーションを VOICEVOX で合成して public/narration/ に書く。先に、エンジンを手元で動かしておく:
//   docker run --rm -p 127.0.0.1:50021:50021 voicevox/voicevox_engine:cpu-0.27.0
// 話者を変えるときは、その話者の利用規約を確かめて、画面の表記（src/scenes/Outro.tsx）と README も直す。
import {execFileSync} from 'node:child_process';
import {mkdirSync, rmSync, writeFileSync} from 'node:fs';
import {fileURLToPath} from 'node:url';
import {NARRATION} from '../src/parts/narration.ts';
import {FPS} from '../src/parts/timeline.ts';

const ENGINE = 'http://127.0.0.1:50021';
const SPEAKER = 11; // 玄野武宏（ノーマル）
const RATE = 48000;
const HEADER = 44; // WAV の先頭のヘッダー。続きは 16bit モノラルの波形
const LOUDNESS = 0.13;
const TONE = {speedScale: 1.08, intonationScale: 1.15, prePhonemeLength: 0.05, postPhonemeLength: 0.1, outputSamplingRate: RATE, outputStereo: false};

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
const file = (path: string) => fileURLToPath(new URL(path, import.meta.url));

mkdirSync(file('../public/narration/'), {recursive: true});
const lengths: Record<string, number> = {};
for (const {id, text} of NARRATION) {
  const query: unknown = await (await post(`/audio_query?speaker=${SPEAKER}&text=${encodeURIComponent(text)}`)).json();
  const wav = Buffer.from(await (await post(`/synthesis?speaker=${SPEAKER}`, {...(query as object), ...TONE})).arrayBuffer());
  level(wav);
  const temporary = file(`../public/narration/${id}.wav`);
  writeFileSync(temporary, wav);
  // リポジトリに入れるので、圧縮する。ffmpeg は Remotion に付いているものを使う。
  execFileSync('pnpm', ['exec', 'remotion', 'ffmpeg', '-v', 'error', '-y', '-i', temporary, '-c:a', 'libopus', '-b:a', '96k', file(`../public/narration/${id}.ogg`)]);
  rmSync(temporary);
  lengths[id] = Math.ceil(((wav.length - HEADER) / 2 / RATE) * FPS);
}
writeFileSync(file('../src/parts/narration-lengths.json'), `${JSON.stringify(lengths, null, 2)}\n`);
