import {AbsoluteFill, Easing, interpolate, spring, useCurrentFrame, useVideoConfig} from 'remotion';
import {Beam} from '../parts/Beam';
import {CARD, FLOW, glow, MAIN, MAIN_LIGHT} from '../parts/colors';
import {Headline} from '../parts/Headline';
import {Stage} from '../parts/Stage';
import {Avatar} from './Avatar';
import {ALICE, MERGE, STRENGTHS} from './timeline';

const clamp = {extrapolateLeft: 'clamp', extrapolateRight: 'clamp'} as const;
const HUB = {x: 960, y: 540};
const CARDS = [
  {title: ['1 人だけに', '許可を足せる'], note: 'ユーザーごとの制御', icon: 'person'},
  {title: ['破壊的変更を', 'CI で検出'], note: '壊れない運用', icon: 'shield'},
  {title: ['返す項目は', 'AI が毎回選ぶ'], note: '軽いやり取り', icon: 'filter'},
] as const;

const Icon = ({kind}: {readonly kind: 'shield' | 'filter'}) => (
  <svg width={150} height={150} viewBox="0 0 100 100" fill="none" stroke={CARD} strokeWidth={8} strokeLinecap="round" strokeLinejoin="round">
    {kind === 'shield' ? <path d="M 50 8 L 86 22 V 48 C 86 70 70 86 50 93 C 30 86 14 70 14 48 V 22 Z M 33 50 L 46 63 L 68 38" /> : <path d="M 10 16 H 90 L 60 52 V 84 L 40 92 V 52 Z" />}
  </svg>
);

// 物語の答え合わせ。強みの 3 枚が並んだあと、中央の 1 点へ集まって締めの画面になる。
export const Strengths = () => {
  const frame = useCurrentFrame();
  const {fps} = useVideoConfig();
  const merge = interpolate(frame, [MERGE, MERGE + 24], [0, 1], {...clamp, easing: Easing.in(Easing.cubic)});

  return (
    <Stage from={ALICE.strengths.from} light={[HUB.x, HUB.y]} push={0.04}>
      <svg width={1920} height={1080} style={{position: 'absolute'}}>
        {[90, 250, 410, 670, 830, 990].map((y) =>
          [0, 1920].map((x) => <Beam key={`${x}-${y}`} d={`M ${x} ${y} C ${x ? 1400 : 520} ${y}, ${x ? 1340 : 580} ${HUB.y}, ${HUB.x} ${HUB.y}`} width={6} speed={26} opacity={0.12 + 0.88 * interpolate(frame, [MERGE - 10, MERGE + 6], [0, 1], clamp)} />),
        )}
      </svg>
      <AbsoluteFill style={{opacity: 1 - merge}}>
        <Headline name="Strengths headline" lines={['安全に、ずっと使い続けられる。']} accent="ずっと" style={{left: 0, right: 0, top: 84, textAlign: 'center', fontSize: 104}} />
      </AbsoluteFill>
      {CARDS.map(({title, note, icon}, i) => {
        const enter = spring({frame: frame - (STRENGTHS.cards[i] ?? 0), fps, config: {damping: 14, stiffness: 150}});
        const x = 400 + i * 560;
        return (
          <div key={note} style={{position: 'absolute', left: x + (HUB.x - x) * merge, top: 620 + (HUB.y - 620) * merge, translate: `-50% calc(-50% + ${(1 - enter) * 700}px)`, scale: 1 - merge * 0.95, rotate: `${(1 - enter) * (i - 1) * 14}deg`, width: 510, height: 560, boxSizing: 'border-box', padding: '48px 30px', borderRadius: 48, background: `linear-gradient(160deg, ${MAIN}, #2338B8)`, border: `3px solid ${MAIN_LIGHT}`, boxShadow: glow(MAIN, 1, 110), display: 'flex', flexDirection: 'column', alignItems: 'center', color: CARD, textAlign: 'center', whiteSpace: 'nowrap'}}>
            {icon === 'person' ? <Avatar size={150} /> : <Icon kind={icon} />}
            <div style={{marginTop: 34, fontSize: 60, fontWeight: 900, lineHeight: 1.3}}>
              {title[0]}
              <br />
              {title[1]}
            </div>
            <div style={{marginTop: 28, fontSize: 36, fontWeight: 700, color: FLOW}}>{note}</div>
          </div>
        );
      })}
      <svg width={1920} height={1080} style={{position: 'absolute'}}>
        <circle cx={HUB.x} cy={HUB.y} r={1200 * interpolate(frame, [MERGE + 16, MERGE + 29], [0, 1], {...clamp, easing: Easing.in(Easing.quad)})} fill={MAIN} />
      </svg>
    </Stage>
  );
};
