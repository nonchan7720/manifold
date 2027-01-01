import type {Line} from '../parts/narration.ts';
import LENGTHS from './narration-lengths.json' with {type: 'json'};
import {ALICE, CHAOS} from './timeline.ts';
import {GATES} from '../parts/timeline.ts';

// 直したら `pnpm run narration` で public/alice/ を作り直す。
const LINES = [
  {id: 'chaos', at: ALICE.chaos.from + 12, caption: '社内で AI を使うほど、つなぐ線は絡まっていく。', text: '社内で、エーアイを使うほど、つなぐ線は絡まっていく。'},
  {id: 'peek', at: ALICE.chaos.from + CHAOS.hr, caption: 'もし AI が、見てはいけない人事データを見たら？', text: 'もしエーアイが、見てはいけない人事データを見たら？'},
  {id: 'remove', at: ALICE.chaos.from + CHAOS.remove, caption: '間違えて、データを消してしまったら？', text: '間違えて、データを消してしまったら？'},
  {id: 'answer', at: ALICE.chaos.from + CHAOS.snap + 8, caption: 'その悩みを、まとめて引き受ける。', text: 'その悩みを、まとめて引き受ける。'},
  {id: 'name', at: ALICE.title.from + 14, caption: 'それが、Manifold です。', text: 'それが、マニフォールドです。'},
  {id: 'spec', at: ALICE.spec.from + 18, caption: 'REST API は、OpenAPI の仕様書を指定するだけで MCP ツールに。', text: 'レストエーピーアイは、オープンエーピーアイの仕様書を指定するだけで、エムシーピーツールに。'},
  {id: 'backends', at: ALICE.backends.from + 18, caption: 'MCP サーバーも、A2A も、同じように MCP ツールとして呼べます。', text: 'エムシーピーサーバーも、エーツーエーも、同じようにエムシーピーツールとして呼べます。'},
  {id: 'intro', at: ALICE.intro.from + 20, caption: 'たとえば、運用担当のアリス。', text: 'たとえば、運用担当のアリス。'},
  {id: 'scopes', at: ALICE.scopes.from + 18, caption: '使えるサーバーとツールを、1 人単位で許可できます。', text: '使えるサーバーとツールを、ひとり単位で許可できます。'},
  {id: 'gates', at: ALICE.gates.from + 16, caption: '呼び出しは、認証、認可、ガードレールを順に通ります。', text: '呼び出しは、認証、認可、ガードレールを、順に通ります。'},
  {id: 'blocked', at: ALICE.gates.from + GATES.blocked - 8, caption: '許していない操作は、その場で止めて、監査ログに残します。', text: '許していない操作は、その場で止めて、監査ログに残します。'},
  {id: 'filter', at: ALICE.filter.from + 16, caption: 'AI に返すのは、必要なフィールドだけ。この例では、およそ 1/7 に。', text: 'エーアイに返すのは、必要なフィールドだけ。この例では、およそ七分の一に。'},
  {id: 'ci', at: ALICE.ci.from + 16, caption: 'API の仕様が変わっても、破壊的な変更は、CI で止められます。', text: 'エーピーアイの仕様が変わっても、破壊的な変更は、シーアイで止められます。'},
  {id: 'strengths', at: ALICE.strengths.from + 14, caption: 'ユーザーごとの制御と、壊れない運用に、こだわりました。', text: 'ユーザーごとの制御と、壊れない運用に、こだわりました。'},
  {id: 'outro', at: ALICE.outro.from + 34, caption: 'つなぐ先が増えても、使える範囲は順に決める。Manifold。', text: 'つなぐ先が増えても、使える範囲は、順に決める。マニフォールド。'},
] as const;

// frames は声の長さ。scripts/generate-narration.ts が測って書く。
export const ALICE_NARRATION: readonly Line[] = LINES.map((line) => ({...line, frames: LENGTHS[line.id]}));
