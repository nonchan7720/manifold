import {Easing, interpolate, spring, useCurrentFrame, useVideoConfig} from 'remotion';
import {Beam} from '../parts/Beam';
import {CARD, CORAL, EDGE, FLOW, glow, INK, MAIN_LIGHT, MINT, NIGHT_UP, PANEL, SOFT, STOP} from '../parts/colors';
import {Emblem} from '../parts/Logo';
import {Stage} from '../parts/Stage';
import {SHOTS, STORY} from './timeline';

const clamp = {extrapolateLeft: 'clamp', extrapolateRight: 'clamp'} as const;
const HUB = {x: 830, y: 390};
const PEOPLE = [
  {id: 'sato', name: '営業の佐藤', color: CORAL, y: 200},
  {id: 'suzuki', name: '経理の鈴木', color: MINT, y: 390},
  {id: 'ito', name: 'サポートの伊藤', color: MAIN_LIGHT, y: 580},
] as const;
// ツールごとの許可。allowed は、いま見ている人（営業の佐藤）が使えるかどうか。
const TOOLS = [
  {name: 'searchstock', about: '在庫を調べる', allowed: true, y: 200},
  {name: 'getcustomer', about: '顧客を見る', allowed: true, y: 390},
  {name: 'deletecustomer', about: '顧客を消す', allowed: false, y: 580},
] as const;
const DECIDE = 58;
const CALLS = [
  {tool: TOOLS[0], at: 86, end: 106},
  {tool: TOOLS[2], at: STORY.record - 36, end: STORY.record - 6},
] as const;

const toolPath = (y: number) => `M ${HUB.x + 100} ${HUB.y} C 1040 ${HUB.y}, 1040 ${y}, 1170 ${y}`;

// 誰がどのツールを使えるかを決め、呼び出しを記録する場面。
export const Rules = () => {
  const frame = useCurrentFrame();
  const {fps} = useVideoConfig();
  const arrive = (at: number) => spring({frame: frame - at, fps, config: {damping: 14, stiffness: 160}});
  const halt = CALLS[1].end;
  const jolt = frame >= halt ? interpolate(frame, [halt, halt + 12], [1, 0], clamp) : 0;
  const sheet = interpolate(frame, [STORY.record - 16, STORY.record + 4], [0, 1], {...clamp, easing: Easing.bezier(0.16, 1, 0.3, 1)});

  return (
    <Stage from={SHOTS.rules.from - SHOTS.title.from} light={[HUB.x, HUB.y]} push={0.04}>
      <div style={{position: 'absolute', inset: 0, translate: `${Math.sin(frame * 2.4) * 14 * jolt}px ${120 * (1 - sheet)}px`}}>
        <svg width={1920} height={1080} style={{position: 'absolute', overflow: 'visible'}}>
          {PEOPLE.map(({id, y}, i) => (
            <Beam key={id} d={`M 480 ${y} C 620 ${y}, 620 ${HUB.y}, ${HUB.x} ${HUB.y}`} width={6} opacity={Math.min(1, arrive(10 + i * 5)) * (i === 0 ? 1 : 0.35)} color={i === 0 ? FLOW : MAIN_LIGHT} />
          ))}
          {TOOLS.map(({name, allowed, y}, i) => {
            const decided = frame >= DECIDE + i * 9;
            return <Beam key={name} d={toolPath(y)} width={6} opacity={decided ? (allowed ? 1 : 0.55) : 0.25} color={decided ? (allowed ? FLOW : STOP) : MAIN_LIGHT} speed={decided && allowed ? 16 : 0} />;
          })}
          <g style={{scale: arrive(4), transformOrigin: `${HUB.x}px ${HUB.y}px`}}>
            <Emblem x={HUB.x} y={HUB.y} size={230} />
          </g>
        </svg>
        <div style={{position: 'absolute', left: HUB.x, top: 540, translate: '-50% 0', textAlign: 'center', whiteSpace: 'pre', color: SOFT, fontSize: 30, fontWeight: 700, lineHeight: 1.4, opacity: interpolate(frame, [DECIDE, DECIDE + 10], [0, 1], clamp)}}>{'判定は外部のサービス\n（例：OPA）'}</div>
        {PEOPLE.map(({id, name, color, y}, i) => (
          <div key={id} style={{position: 'absolute', left: 110, top: y, translate: `${(1 - arrive(8 + i * 5)) * -500}px -50%`, width: 370, height: 112, boxSizing: 'border-box', display: 'flex', alignItems: 'center', gap: 18, padding: '0 20px', borderRadius: 999, background: PANEL, border: `3px solid ${i === 0 ? FLOW : EDGE}`, boxShadow: i === 0 ? glow(FLOW, 0.7) : undefined, opacity: i === 0 ? 1 : 0.6}}>
            <span style={{width: 76, height: 76, flexShrink: 0, borderRadius: 999, background: color, color: INK, display: 'flex', alignItems: 'center', justifyContent: 'center', fontSize: 36, fontWeight: 900}}>{name.slice(0, 1)}</span>
            <span style={{color: CARD, fontSize: 34, fontWeight: 900, whiteSpace: 'nowrap', letterSpacing: '-0.02em'}}>{name}</span>
          </div>
        ))}
        {TOOLS.map(({name, about, allowed, y}, i) => {
          const stamp = arrive(DECIDE + i * 9);
          const color = allowed ? FLOW : STOP;
          const decided = frame >= DECIDE + i * 9;
          return (
            <div key={name} style={{position: 'absolute', left: 1170, top: y, translate: `${(1 - arrive(16 + i * 5)) * 800}px -50%`, width: 640, height: 150, boxSizing: 'border-box', padding: '18px 36px', borderRadius: 32, background: NIGHT_UP, border: `3px solid ${decided ? color : EDGE}`, boxShadow: glow(color, decided ? 0.6 : 0)}}>
              <div style={{color: CARD, fontSize: 46, fontWeight: 900, lineHeight: 1.3}}>{about}</div>
              <div style={{color: SOFT, fontSize: 31, fontFamily: 'IBM Plex Mono', fontWeight: 500}}>{name}</div>
              <div style={{position: 'absolute', right: 30, top: 40, padding: '6px 28px 12px', borderRadius: 999, background: color, color: allowed ? INK : CARD, fontSize: 38, fontWeight: 900, scale: stamp}}>{allowed ? '許可' : '拒否'}</div>
            </div>
          );
        })}
        {/* 呼び出し。許可なら通り抜け、拒否ならマークで跳ね返される。 */}
        {CALLS.map(({tool, at, end}) => {
          const stopped = !tool.allowed;
          const t = interpolate(frame, [at, end], [0, 1], {...clamp, easing: stopped ? Easing.in(Easing.quad) : Easing.inOut(Easing.quad)});
          const gone = interpolate(frame, [end + (stopped ? 20 : 0), end + (stopped ? 32 : 8)], [1, 0], clamp);
          if (frame < at || gone === 0) return null;
          const hit = stopped && frame >= end;
          const x = stopped ? 480 + 220 * t : 480 + 690 * t;
          const y = stopped ? 200 + (HUB.y - 230) * t ** 2 : t < 0.5 ? 200 + (HUB.y - 200) * (1 - Math.abs(1 - t * 2)) : 200 + (HUB.y - 200) * (1 - Math.abs(t * 2 - 1));
          return (
            <div key={tool.name} style={{position: 'absolute', left: x, top: y, translate: '-50% -50%', scale: hit ? 1.1 : 1, opacity: gone, zIndex: 5, padding: '10px 28px 15px', borderRadius: 999, background: hit ? STOP : FLOW, color: hit ? CARD : INK, boxShadow: glow(hit ? STOP : FLOW, 1, 90), fontFamily: 'IBM Plex Mono', fontWeight: 500, fontSize: 36, whiteSpace: 'nowrap'}}>
              {tool.name}
            </div>
          );
        })}
      </div>
      <div style={{position: 'absolute', left: 110, right: 110, top: 706, height: 250, boxSizing: 'border-box', padding: '20px 44px', borderRadius: 32, background: PANEL, border: `2px solid ${EDGE}`, translate: `0 ${(1 - sheet) * 420}px`, opacity: sheet}}>
        <div style={{color: CARD, fontSize: 42, fontWeight: 900, lineHeight: 1.5}}>監査ログ</div>
        {[
          {at: STORY.record + 4, tool: 'searchstock', outcome: 'success', color: FLOW},
          {at: STORY.record + 24, tool: 'deletecustomer', outcome: 'denied', color: STOP},
        ].map(({at, tool, outcome, color}) => (
          <div key={tool} style={{fontFamily: 'IBM Plex Mono', fontWeight: 500, fontSize: 38, lineHeight: 1.75, whiteSpace: 'pre', color: SOFT, opacity: interpolate(frame, [at, at + 6], [0, 1], clamp)}}>
            {'{'}
            <span style={{color: CARD, background: `color-mix(in srgb, ${MAIN_LIGHT} ${interpolate(frame, [at + 30, at + 42], [0, 42], clamp)}%, transparent)`, borderRadius: 10, padding: '2px 10px'}}>{'"user":"sato"'}</span>
            {`,"tool":"${tool}",`}
            <span style={{color, textShadow: glow(color, 0.7)}}>{`"outcome":"${outcome}"`}</span>
            {'}'}
          </div>
        ))}
      </div>
    </Stage>
  );
};
