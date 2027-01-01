import LENGTHS from './narration-lengths.json' with {type: 'json'};
import {COMPARE, SCENES, TANGLE} from './timeline.ts';

const {tangle, title, spec, scopes, gates, backends, filter, compare, outro} = SCENES;

// at は読み始めるフレーム。text は読み上げ用なので、英字は読みを仮名で書く。
// 直したら `pnpm run narration` で public/narration/ を作り直す。
const LINES = [
  {id: 'tangle', at: tangle.from + 14, text: 'エーアイとつなぐ先が増えるほど、線は絡まっていく。'},
  {id: 'gateway', at: tangle.from + TANGLE.snap + 6, text: 'なら、間にひとつ、ゲートウェイを。'},
  {id: 'title', at: title.from + 14, text: 'マニフォールド。エムシーピーゲートウェイです。'},
  {id: 'spec', at: spec.from + 22, text: 'オープンエーピーアイの仕様書を指定すれば、エーピーアイが、エムシーピーツールになります。'},
  {id: 'scopes', at: scopes.from + 24, text: '使えるサーバーと、使えるツールを、ユーザーごとに決められます。'},
  {id: 'gates', at: gates.from + 24, text: '認証、認可、ガードレール。通していい呼び出しだけを通し、監査ログに残します。'},
  {id: 'backends', at: backends.from + 22, text: 'エムシーピーサーバーも、エーツーエーのエージェントも、同じ入口から。'},
  {id: 'filter', at: filter.from + 20, text: '返すものは、必要なフィールドだけ。この例では、およそ七分の一になりました。'},
  // 音階が始まる前に言い終える。続きは、高いドが鳴ってから。
  {id: 'compare', at: compare.from + 4, text: '比べてみると。'},
  {id: 'focus', at: compare.from + COMPARE.done + 24, text: 'ユーザーごとの許可と、仕様変更の検出に、力を入れています。'},
  {id: 'outro', at: outro.from + 30, text: 'つなぐ先が増えても、入口はひとつ。マニフォールド。'},
] as const;

// frames は声の長さ。scripts/generate-narration.ts が測って書く。
export const NARRATION = LINES.map((line) => ({...line, frames: LENGTHS[line.id]}));
