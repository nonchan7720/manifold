import {AbsoluteFill, Easing, interpolate, random, spring, useCurrentFrame, useVideoConfig} from 'remotion';
import {Beam} from '../parts/Beam';
import {CARD, CORAL, EDGE, FLOW, glow, MAIN, MAIN_LIGHT, MINT, PANEL} from '../parts/colors';
import {FadeIn} from '../parts/FadeIn';
import {Stage} from '../parts/Stage';
import {Bubble} from './Bubble';
import {DayChip} from './DayChip';
import {ChatScreen, Office} from './Office';
import {STORY} from './timeline';

const clamp = {extrapolateLeft: 'clamp', extrapolateRight: 'clamp'} as const;

// 月曜の朝。最初のお願いが届く。
export const Morning = () => {
  const frame = useCurrentFrame();
  const t = interpolate(frame, [0, 165], [0, 1], {easing: Easing.out(Easing.quad)});

  return (
    <Office hour={8.4 + t * 0.9} screen={<ChatScreen count={frame < STORY.request - 10 ? 2 : 3} />} camera={{zoom: 1.02 + 0.1 * t, x: 40 - 90 * t, y: -20 * t}}>
      <DayChip day="月曜" time="9:12" turnAt={16} />
      <Bubble at={STORY.request - 10} who="営業の佐藤" text={'AI から在庫を\n調べられるようにできる？'} color={CORAL} style={{left: 1060, top: 190}} />
    </Office>
  );
};

const THANKS = [
  {at: 62, text: '助かる！', x: 420, y: 250, color: CORAL},
  {at: 74, text: '早い！', x: 1290, y: 210, color: MINT},
  {at: 86, text: 'すごい！', x: 1210, y: 760, color: MAIN_LIGHT},
  {at: 96, text: 'これは便利', x: 400, y: 780, color: FLOW},
];

// 1 本だけつながった線。まだ、きれいで、うれしい。
export const First = () => {
  const frame = useCurrentFrame();
  const {fps} = useVideoConfig();
  const drawn = interpolate(frame, [20, 44], [0, 1], {...clamp, easing: Easing.bezier(0.5, 0, 0.1, 1)});
  const joy = interpolate(frame, [44, 48, 76], [0, 1, 0], clamp);
  const box = {position: 'absolute', top: 540, translate: '0 -50%', width: 330, height: 190, borderRadius: 44, display: 'flex', alignItems: 'center', justifyContent: 'center', fontSize: 62, fontWeight: 900, color: CARD} as const;

  return (
    <Stage from={0} light={[960, 540]} push={0.1}>
      <svg width={1920} height={1080} style={{position: 'absolute'}}>
        {drawn > 0 && <Beam d={`M 560 540 L ${560 + 800 * drawn} 540`} width={11} />}
        <circle cx={1360} cy={540} r={120 + (1 - joy) * 420} fill="none" stroke={FLOW} strokeWidth={14 * joy} opacity={joy} />
      </svg>
      <div style={{...box, left: 230, background: MAIN, border: `3px solid ${MAIN_LIGHT}`, boxShadow: glow(MAIN, 1, 100), scale: spring({frame: frame - 4, fps, config: {damping: 13}})}}>AI</div>
      <div style={{...box, left: 1360, background: PANEL, border: `3px solid ${frame >= 44 ? FLOW : EDGE}`, boxShadow: glow(FLOW, 0.2 + 0.8 * joy, 110), scale: spring({frame: frame - 10, fps, config: {damping: 13}}) * (1 + 0.1 * joy)}}>在庫</div>
      {THANKS.map(({at, text, x, y, color}) => {
        const pop = spring({frame: frame - at, fps, config: {damping: 11, stiffness: 190}});
        return (
          <div
            key={text}
            style={{position: 'absolute', left: x, top: y - (frame - at) * 0.5, scale: pop, rotate: `${(random(text) - 0.5) * 10}deg`, padding: '12px 38px 20px', borderRadius: 999, background: color, color: '#111A42', fontSize: 52, fontWeight: 900, whiteSpace: 'nowrap', boxShadow: glow(color, 0.6)}}
          >
            {text}
          </div>
        );
      })}
    </Stage>
  );
};

const DAYS = [
  {day: '火曜', at: 0},
  {day: '水曜', at: 66},
  {day: '木曜', at: 132},
] as const;
const ASKS = [
  {at: 18, who: '経理の鈴木', text: '請求もつなげる？', color: MINT, x: 1180, y: 180},
  {at: 52, who: '人事の高橋', text: '名簿もお願い！', color: MAIN_LIGHT, x: 1250, y: 470},
  {at: 80, who: 'サポートの伊藤', text: '問い合わせ履歴も', color: CORAL, x: 1080, y: 330},
  {at: 100, who: '開発の渡辺', text: 'テスト環境も', color: FLOW, x: 1290, y: 640},
  {at: 118, who: '営業の佐藤', text: '顧客データも！', color: CORAL, x: 1010, y: 560},
  {at: 133, who: '法務の中村', text: '契約書もいける？', color: MINT, x: 1170, y: 110},
  {at: 146, who: '広報の小林', text: 'こっちもお願い', color: MAIN_LIGHT, x: 960, y: 250},
  {at: 157, who: '物流の加藤', text: '配送もつないで', color: FLOW, x: 1220, y: 420},
  {at: 167, who: '経理の鈴木', text: '急ぎで！', color: MINT, x: 1060, y: 690},
  {at: 176, who: '企画の山本', text: 'うちも！', color: CORAL, x: 1400, y: 270},
];

// 火曜から木曜。窓の外で日が巡り、お願いが積み上がる。
export const Rush = () => {
  const frame = useCurrentFrame();
  const t = frame / 225;
  const today = DAYS.filter(({at}) => frame >= at).at(-1) ?? DAYS[0];
  const press = interpolate(frame, [90, 225], [0, 1], {...clamp, easing: Easing.in(Easing.quad)});

  return (
    <Office hour={8 + (frame / 66) * 24} lamp={1} screen={<ChatScreen count={3 + t * 24} />} camera={{zoom: 1.1 + 0.16 * t + 0.1 * press, x: -30 + 90 * t, y: 20 * t}}>
      <DayChip key={today.day} day={today.day} turnAt={today.at} />
      {ASKS.map(({x, y, ...ask}) => (
        <AbsoluteFill key={ask.at} style={{transformOrigin: '1300px 540px', scale: 0.86 + Math.max(0, frame - ask.at) * 0.0022}}>
          <Bubble {...ask} style={{left: x, top: y}} />
        </AbsoluteFill>
      ))}
      <FadeIn name="Dim" at={212} style={{inset: 0, background: '#060A20'}} />
    </Office>
  );
};
