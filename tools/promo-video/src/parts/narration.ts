import LENGTHS from './narration-lengths.json' with {type: 'json'};
import {COMPARE, SCENES, TANGLE} from './timeline.ts';

const {tangle, title, spec, scopes, gates, backends, filter, compare, outro} = SCENES;

export type Line = {
  readonly id: string;
  // 読み始めるフレーム。
  readonly at: number;
  // 声の長さ（フレーム）。
  readonly frames: number;
  // 画面に出す字幕。
  readonly caption: string;
  // 読み上げ用の文。英字の読みを仮名で書く。
  readonly text: string;
};

// 直したら `pnpm run narration` で public/narration/ を作り直す。
const LINES = [
  {id: 'tangle', at: tangle.from + 14, caption: 'AI とつなぐ先が増えるほど、線は絡まっていく。', text: 'エーアイとつなぐ先が増えるほど、線は絡まっていく。'},
  {id: 'gateway', at: tangle.from + TANGLE.snap + 6, caption: '間にひとつ置けば、12 本で済みます。', text: '間にひとつ置けば、十二本で済みます。'},
  {id: 'title', at: title.from + 14, caption: 'Manifold。MCP ゲートウェイです。', text: 'マニフォールド。エムシーピーゲートウェイです。'},
  {id: 'spec', at: spec.from + 22, caption: 'OpenAPI の仕様書を指定すれば、API が MCP ツールになります。', text: 'オープンエーピーアイの仕様書を指定すれば、エーピーアイが、エムシーピーツールになります。'},
  {id: 'scopes', at: scopes.from + 24, caption: '使えるサーバーと、使えるツールを、ユーザーごとに決められます。', text: '使えるサーバーと、使えるツールを、ユーザーごとに決められます。'},
  {id: 'gates', at: gates.from + 24, caption: '認証、認可、ガードレール。通していい呼び出しだけを通し、監査ログに残します。', text: '認証、認可、ガードレール。通していい呼び出しだけを通し、監査ログに残します。'},
  {id: 'backends', at: backends.from + 22, caption: 'MCP サーバーも、A2A も、MCP ツールとして呼べます。', text: 'エムシーピーサーバーも、エーツーエーも、エムシーピーツールとして呼べます。'},
  {id: 'filter', at: filter.from + 20, caption: '返すものは、必要なフィールドだけ。この例では、およそ 1/7 になりました。', text: '返すものは、必要なフィールドだけ。この例では、およそ七分の一になりました。'},
  // 表がそろうまでは曲に任せ、続きは、そろってから話す。
  {id: 'compare', at: compare.from + 4, caption: '比べてみると。', text: '比べてみると。'},
  {id: 'focus', at: compare.from + COMPARE.done + 24, caption: 'ユーザーごとの許可と、仕様変更の検出に、力を入れています。', text: 'ユーザーごとの許可と、仕様変更の検出に、力を入れています。'},
  {id: 'outro', at: outro.from + 16, caption: 'つなぐ先が増えても、使える範囲は順に決める。Manifold。', text: 'つなぐ先が増えても、使える範囲は、順に決める。マニフォールド。'},
] as const;

// frames は声の長さ。scripts/generate-narration.ts が測って書く。
export const NARRATION: readonly Line[] = LINES.map((line) => ({...line, frames: LENGTHS[line.id]}));
