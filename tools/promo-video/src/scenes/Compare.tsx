import {Easing, interpolate, spring, useCurrentFrame, useVideoConfig} from 'remotion';
import {FadeIn} from '../parts/FadeIn';
import {Headline} from '../parts/Headline';
import {CARD, EDGE, FLOW, MAIN, SOFT} from '../parts/colors';
import {Stage} from '../parts/Stage';
import {COMPARE, SCENES} from '../parts/timeline';

type Level = 'yes' | 'partial' | 'none';
type Cell = {readonly level?: Level; readonly note?: string};

const PRODUCTS = ['Manifold', 'LiteLLM', 'agentgateway', 'ContextForge', 'Docker MCP\nGateway', 'Unla'];

// 2027-01-01 に各製品の公式文書で確認した内容。製品を動かして比べたものではない。
// none は「文書に記載が見つからなかった」で、「機能がない」ではない（画面の注記にも書く）。
// LiteLLM は安定版 v1.116.0 の文書。画面には「2027年1月時点」と書いてあるので、製品の側が変わっても記述は誤りにならない。
// 内容を新しくするときは、確認し直して注記の時期と一緒に直す。
const ROWS: readonly {readonly label: string; readonly cells: readonly Cell[]}[] = [
  {
    label: '接続先の URL',
    cells: [
      {note: 'サーバーごと'},
      {note: '全体で1つ、\nサーバーごと'},
      {note: '全体で1つ、\nサーバーごと'},
      {note: '全体で1つ、\n仮想サーバーごと'},
      {note: 'プロファイルで\n1つ'},
      {note: 'サーバーごと'},
    ],
  },
  {
    label: '1人だけに\n許可を足す',
    cells: [
      {level: 'yes'},
      {level: 'partial', note: '絞り込みだけ'},
      {level: 'yes'},
      {level: 'partial', note: 'チームが基本'},
      {level: 'none'},
      {level: 'none'},
    ],
  },
  {
    label: 'API 仕様の\n破壊的変更を検出',
    cells: [{level: 'yes', note: 'CI で止める'}, {level: 'none'}, {level: 'none'}, {level: 'none'}, {level: 'none'}, {level: 'none'}],
  },
  {
    label: '応答の項目を選ぶ',
    cells: [
      {level: 'yes', note: 'AI が毎回選ぶ'},
      {level: 'none'},
      {level: 'partial', note: '運用者が設定'},
      {level: 'partial', note: '登録者が設定'},
      {level: 'partial', note: '自作の処理'},
      {level: 'partial', note: '運用者が設定'},
    ],
  },
  {
    label: 'REST API との\nファイル受け渡し',
    cells: [
      {level: 'yes', note: '入力と S3 リンク'},
      {level: 'none'},
      {level: 'partial', note: '応答のみ'},
      {level: 'none'},
      {level: 'none'},
      {level: 'partial', note: '画像と音声'},
    ],
  },
];

const COLUMNS = '366px 254px repeat(5, 212px)';

// own は Manifold の列（地が青）。記号の意味は全製品で同じ。
const LevelIcon = ({level, own, pop}: {readonly level: Level; readonly own: boolean; readonly pop: number}) => {
  return (
    <svg width={48} height={48} viewBox="0 0 48 48" fill="none" stroke={CARD} strokeWidth={5} style={{scale: pop, overflow: 'visible'}}>
      {level === 'yes' && (
        <>
          <circle cx={24} cy={24} r={20} fill={own ? CARD : 'none'} />
          <path d="M 14.5 24.5 L 21.5 31.5 L 34 17.5" stroke={own ? MAIN : CARD} strokeWidth={5.5} strokeLinecap="round" strokeLinejoin="round" />
        </>
      )}
      {level === 'partial' && <path d="M 24 9 L 41 39 H 7 Z" strokeWidth={4.5} strokeLinejoin="round" />}
      {level === 'none' && <path d="M 14 24 H 34" strokeWidth={4.5} strokeLinecap="round" opacity={0.4} />}
    </svg>
  );
};

const Row = ({index}: {readonly index: number}) => {
  const frame = useCurrentFrame();
  const {fps} = useVideoConfig();
  const row = ROWS[index];
  if (!row) return null;
  const at = COMPARE.row + index * COMPARE.rowStep;
  const reveal = interpolate(frame, [at, at + 16], [0, 1], {
    easing: Easing.bezier(0.16, 1, 0.3, 1),
    extrapolateLeft: 'clamp',
    extrapolateRight: 'clamp',
  });
  // 記号は音に合わせて弾んで付く。そろったあと、Manifold の列だけ上から順にもう一度跳ねる。
  const stamp = spring({frame: frame - at, fps, config: {damping: 11, stiffness: 210}});
  const wave = frame - COMPARE.done - index * 2;
  const hop = interpolate(wave, [0, 5, 14], [0, 1, 0], {extrapolateLeft: 'clamp', extrapolateRight: 'clamp'});

  return (
    <div
      style={{
        position: 'relative',
        display: 'grid',
        gridTemplateColumns: COLUMNS,
        height: 122,
        borderTop: `2px solid ${EDGE}`,
        boxSizing: 'border-box',
        clipPath: `inset(-3px ${(1 - reveal) * 100}% 0 0)`,
      }}
    >
      <div style={{alignSelf: 'center', fontSize: 34, fontWeight: 900, lineHeight: 1.25, whiteSpace: 'pre', color: CARD}}>{row.label}</div>
      {row.cells.map((cell, i) => (
        <div
          key={PRODUCTS[i]}
          style={{
            display: 'flex',
            flexDirection: 'column',
            alignItems: 'center',
            justifyContent: 'center',
            gap: 2,
            textAlign: 'center',
            whiteSpace: 'pre',
            fontSize: 27,
            lineHeight: 1.3,
            fontWeight: i === 0 ? 900 : 700,
            color: i === 0 ? CARD : SOFT,
            translate: i === 0 ? `0px ${-10 * hop}px` : undefined,
          }}
        >
          {cell.level && <LevelIcon level={cell.level} own={i === 0} pop={i === 0 ? stamp * (1 + 0.25 * hop) : 1} />}
          {cell.note}
        </div>
      ))}
    </div>
  );
};

// 全部の行がそろった瞬間に、列の縁から 2 回広がる輪郭。
const Ripple = ({delay}: {readonly delay: number}) => {
  const frame = useCurrentFrame();
  const t = interpolate(frame, [COMPARE.done + delay, COMPARE.done + delay + 22], [0, 1], {
    easing: Easing.bezier(0.16, 1, 0.3, 1),
    extrapolateLeft: 'clamp',
    extrapolateRight: 'clamp',
  });

  return (
    <div
      style={{
        position: 'absolute',
        inset: -44 * t,
        borderRadius: 24 + 44 * t,
        border: `6px solid ${FLOW}`,
        opacity: t > 0 ? 0.7 * (1 - t) : 0,
      }}
    />
  );
};

export const Compare = () => {
  const frame = useCurrentFrame();
  const {fps} = useVideoConfig();
  const lift = spring({frame: frame - COMPARE.done, fps, config: {damping: 12, stiffness: 160}});
  // ラ・シの間に、光の帯が列を下から上へ抜ける。
  const sweep = interpolate(frame, [COMPARE.sweep, COMPARE.done], [130, -40], {extrapolateLeft: 'clamp', extrapolateRight: 'clamp'});

  return (
    <Stage from={SCENES.compare.from} light={[613, 560]} push={0.02}>
      <Headline name="Compare headline" lines={['Manifold が力を入れているところ。']} accent="Manifold" style={{top: 24, fontSize: 92}} />
      {/* Manifold の列の地の色 */}
      <div
        style={{
          position: 'absolute',
          left: 486,
          top: 172,
          width: 254,
          height: 712,
          borderRadius: 24,
          background: `linear-gradient(to bottom, transparent ${sweep - 22}%, rgba(255, 255, 255, 0.45) ${sweep}%, transparent ${sweep + 22}%), ${MAIN}`,
          boxShadow: `0 0 ${60 + 110 * lift}px ${4 + 16 * lift}px rgba(52, 87, 255, ${0.5 + 0.4 * lift}), 0 0 0 ${3 * lift}px ${FLOW}`,
          transformOrigin: 'center top',
          scale: `1 ${interpolate(frame, [COMPARE.row - 16, COMPARE.row + 8], [0, 1], {
            easing: Easing.bezier(0.16, 1, 0.3, 1),
            extrapolateLeft: 'clamp',
            extrapolateRight: 'clamp',
          })}`,
        }}
      >
        <Ripple delay={0} />
        <Ripple delay={7} />
      </div>
      <FadeIn
        name="Products"
        at={COMPARE.row - 10}
        style={{
          left: 120,
          top: 172,
          display: 'grid',
          gridTemplateColumns: COLUMNS,
          height: 90,
          alignItems: 'center',
          textAlign: 'center',
          whiteSpace: 'pre',
          fontFamily: 'Barlow',
          fontWeight: 700,
          fontSize: 31,
          lineHeight: 1.1,
        }}
      >
        <span />
        {PRODUCTS.map((product, i) => (
          <span key={product} style={{fontSize: i === 0 ? 46 : 31, fontWeight: i === 0 ? 800 : 700, color: CARD}}>
            {product}
          </span>
        ))}
      </FadeIn>
      <div style={{position: 'absolute', left: 120, top: 266, width: 1680}}>
        {ROWS.map((row, i) => (
          <Row key={row.label} index={i} />
        ))}
      </div>
      <FadeIn name="Notes" at={COMPARE.row + 6} style={{left: 120, top: 902, fontSize: 28, fontWeight: 700, lineHeight: 1.5, color: SOFT}}>
        ✓ 対応　△ 条件つき、または別の方式　— 文書に記載が見つからない（機能がないという意味ではありません）
        <br />
        2027年1月時点の各製品の公式文書で確認。製品を動かした比較ではありません。
      </FadeIn>
    </Stage>
  );
};
