import type {Line} from '../parts/narration.ts';
import LENGTHS from './narration-lengths.json' with {type: 'json'};
import {SHOTS, STORY} from './timeline.ts';

// VOICEVOX の玄野武宏の声の調子（スタイルの ID）。
const NORMAL = 11;
const GLAD = 39;
const SAD = 41;

// 担当のエンジニアの一人語り。直したら `pnpm run narration` で public/story/ を作り直す。
export const STORY_LINES = [
  {id: 'request', at: SHOTS.morning.from + STORY.request, style: NORMAL, caption: 'はじまりは、ひとつのお願いだった。', text: 'はじまりは、ひとつのお願いだった。'},
  {id: 'first', at: SHOTS.first.from + 12, style: GLAD, caption: '一本つないだら、すごく喜ばれた。', text: 'いっぽんつないだら、すごく喜ばれた。'},
  {id: 'rush', at: SHOTS.rush.from + 16, style: NORMAL, caption: 'そのうち、みんなが頼みに来た。', text: 'そのうち、みんなが頼みに来た。'},
  {id: 'tangle', at: SHOTS.tangle.from + 20, style: SAD, caption: '気づけば、何がどこにつながっているのか、誰にもわからない。', text: '気づけば、何がどこに繋がっているのか、誰にもわからない。'},
  {id: 'night', at: SHOTS.night.from + 18, style: NORMAL, caption: 'そして、金曜の夜。', text: 'そして、金曜の夜。'},
  {id: 'missing', at: SHOTS.night.from + STORY.alert + 14, style: SAD, caption: '顧客データが、消えた。', text: '顧客データが、消えた。'},
  {id: 'unknown', at: SHOTS.log.from + 14, style: SAD, caption: '消したのは、AI。でも、誰が頼んだのか、記録がない。', text: '消したのは、エーアイ。でも、誰が頼んだのか、記録がない。'},
  {id: 'realize', at: SHOTS.realize.from + 24, style: NORMAL, caption: '悪いのは、AI じゃない。', text: '悪いのは、エーアイじゃない。'},
  {id: 'cause', at: SHOTS.realize.from + STORY.cause, style: NORMAL, caption: 'つなぎ方だ。', text: 'つなぎ方だ。'},
  {id: 'single', at: SHOTS.title.from + 34, style: NORMAL, caption: 'だから、間にひとつ、置くことにした。', text: 'だから、間にひとつ、置くことにした。'},
  {id: 'rules', at: SHOTS.rules.from + 20, style: NORMAL, caption: '誰が、どのツールを使えるのか。ここで決める。', text: '誰が、どのツールを使えるのか。ここで決める。'},
  {id: 'record', at: SHOTS.rules.from + STORY.record, style: NORMAL, caption: '通しても、止めても、誰の呼び出しかが残る。', text: '通しても、止めても、誰の呼び出しかが残る。'},
  {id: 'again', at: SHOTS.evening.from + 26, style: GLAD, caption: '新しいお願いも、もう怖くない。', text: '新しいお願いも、もう怖くない。'},
  {id: 'home', at: SHOTS.home.from + 12, style: GLAD, caption: 'さあ、帰ろう。', text: 'さあ、帰ろう。'},
  {id: 'outro', at: SHOTS.outro.from + 34, style: NORMAL, caption: 'つなぐ先が増えても、使える範囲は順に決める。Manifold。', text: 'つなぐ先が増えても、使える範囲は、順に決める。マニフォールド。'},
] as const;

// frames は声の長さ。scripts/generate-narration.ts が測って書く。
export const STORY_NARRATION: readonly Line[] = STORY_LINES.map((line) => ({...line, frames: LENGTHS[line.id]}));
