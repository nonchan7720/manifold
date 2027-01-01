import {AbsoluteFill, Easing, interpolate, random, spring, useCurrentFrame, useVideoConfig} from 'remotion';
import {Beam} from '../parts/Beam';
import {CARD, EDGE, FLOW, glow, INK, MAIN, MAIN_LIGHT, PANEL, SOFT, STOP} from '../parts/colors';
import {FadeIn} from '../parts/FadeIn';
import {Headline} from '../parts/Headline';
import {Stage} from '../parts/Stage';
import {GATES} from '../parts/timeline';

const clamp = {extrapolateLeft: 'clamp', extrapolateRight: 'clamp'} as const;

// 手前（左）から奥（右）へ伸びる通路。z は奥行きで、0 が 1 つめのゲート。
const VANISH = {x: 1900, y: 450};
const NEAR = {x: 450, y: 568};
const project = (z: number) => {
  const s = 1 / (1 + z);
  return {x: VANISH.x + (NEAR.x - VANISH.x) * s, y: VANISH.y + (NEAR.y - VANISH.y) * s, s};
};

// 判定の順番はゲートウェイと同じ（認証 → authz → guardrail）。
const GATE_LIST = [
  {z: 0, name: '認証', detail: 'OAuth 2.1 / JWT'},
  {z: 0.46, name: 'ツール認可', detail: '外部で判定（例：OPA）'},
  {z: 1.3, name: 'ガードレール', detail: '引数と結果を検査'},
] as const;

// 呼び出しは手前（z = -0.35）から入り、奥へ抜ける。blocked は 2 つめのゲートで止まる。
const travel = (frame: number, start: number, blocked: boolean) =>
  blocked
    ? interpolate(frame, [start, GATES.blocked], [-0.35, 0.4], {...clamp, easing: Easing.bezier(0.3, 0, 0.8, 1)})
    : interpolate(frame, [start, start + 66], [-0.35, 9], {...clamp, easing: Easing.in(Easing.quad)});

// 枠を進む向きへ傾けて、通路の断面に見せる。
const TILT = 'perspective(1100px) rotateY(34deg)';

// ゲートの先へ続く通路。拍ごとに奥へ流れる。
const Tunnel = () => {
  const frame = useCurrentFrame();

  return (
    <>
      {Array.from({length: 9}, (_, i) => {
        const z = 1.9 * 1.42 ** (i + (frame % 30) / 30) - 0.1;
        const {x, y, s} = project(z);
        const size = 530 * s;
        return (
          <div
            key={i}
            style={{
              position: 'absolute',
              left: x - size / 2,
              top: y - size / 2,
              width: size,
              height: size,
              boxSizing: 'border-box',
              transform: TILT,
              borderRadius: 54 * s,
              border: `${Math.max(2, 9 * s)}px solid ${MAIN_LIGHT}`,
              boxShadow: glow(MAIN, 0.8),
              opacity: interpolate(z, [1.7, 2.8, 12, 30], [0, 0.6, 0.45, 0], clamp),
            }}
          />
        );
      })}
    </>
  );
};

const Gate = ({index}: {readonly index: 0 | 1 | 2}) => {
  const frame = useCurrentFrame();
  const {fps} = useVideoConfig();
  const gate = GATE_LIST[index];
  const {x, y, s} = project(gate.z);
  const size = 530 * s;
  const drop = spring({frame: frame - (GATES.drop[index] ?? 0) + 8, fps, config: {damping: 14, stiffness: 170}});
  // 通った瞬間に光る。
  const passes = [travel(frame, GATES.allowed, false), index === 0 ? travel(frame, GATES.denied, true) : -1].map((z) => (z > gate.z ? Math.max(0, 1 - (z - gate.z) * 1.1) : 0));
  const lit = Math.max(...passes);
  const shut = index === 1 ? interpolate(frame, [GATES.blocked - 5, GATES.blocked], [0, 1], clamp) : 0;
  const color = shut > 0 ? STOP : lit > 0 ? FLOW : EDGE;

  return (
    <div style={{position: 'absolute', left: x, top: y, translate: `-50% ${(1 - drop) * -900}px`}}>
      <div
        style={{
          position: 'absolute',
          left: -size / 2,
          top: -size / 2,
          width: size,
          height: size,
          boxSizing: 'border-box',
          transform: TILT,
          borderRadius: 54 * s,
          border: `${22 * s}px solid color-mix(in srgb, ${color} ${Math.max(lit, shut) * 100}%, ${MAIN})`,
          boxShadow: `${glow(color, Math.max(0.35, lit, shut), 110)}, inset ${glow(color, Math.max(0.35, lit, shut), 110)}`,
          background: shut > 0 ? `repeating-linear-gradient(0deg, ${STOP} 0 5px, rgba(255, 69, 96, ${0.34 * shut}) 5px 24px)` : 'rgba(52, 87, 255, 0.08)',
          opacity: shut > 0 ? 0.6 + 0.4 * shut : 1,
        }}
      />
      <div style={{position: 'absolute', top: -size / 2 - 128, left: 0, translate: '-50% 0', textAlign: 'center', whiteSpace: 'nowrap', color: CARD}}>
        <div style={{fontSize: 50, fontWeight: 900, lineHeight: 1.2}}>{gate.name}</div>
        <div style={{fontSize: 31, fontWeight: 700, color: FLOW, marginTop: 4}}>{gate.detail}</div>
      </div>
    </div>
  );
};

const Call = ({tool, start, blocked = false}: {readonly tool: string; readonly start: number; readonly blocked?: boolean}) => {
  const frame = useCurrentFrame();
  const z = travel(frame, start, blocked);
  const {x, y, s} = project(z);
  const hit = blocked && frame >= GATES.blocked;
  const color = hit ? STOP : FLOW;
  if (frame < start || z >= 9) return null;
  const tail = project(Math.max(-0.45, z - 0.35));

  return (
    <>
      <svg width={1920} height={1080} style={{position: 'absolute'}}>
        {!hit && <path d={`M ${tail.x} ${tail.y} L ${x} ${y}`} stroke={color} strokeWidth={46 * s} strokeLinecap="round" opacity={0.3} />}
      </svg>
      <div
        style={{
          position: 'absolute',
          left: x,
          top: y,
          translate: '-50% -50%',
          scale: Math.min(1.25, s * 1.15) * (hit ? 1.12 : 1),
          padding: '12px 30px 17px',
          borderRadius: 999,
          background: color,
          color: hit ? CARD : INK,
          boxShadow: glow(color, 1, 90),
          fontFamily: 'IBM Plex Mono',
          fontWeight: 500,
          fontSize: 42,
          whiteSpace: 'nowrap',
          opacity: interpolate(frame, [start, start + 5], [0, 1], clamp),
        }}
      >
        {tool}
      </div>
    </>
  );
};

// 止めた瞬間に飛び散る火花と、広がる輪。
const Impact = () => {
  const frame = useCurrentFrame();
  const t = interpolate(frame, [GATES.blocked, GATES.blocked + 26], [0, 1], {...clamp, easing: Easing.out(Easing.cubic)});
  const {x, y} = project(0.4);
  if (t === 0 || t === 1) return null;

  return (
    <svg width={1920} height={1080} style={{position: 'absolute'}}>
      <circle cx={x} cy={y} r={60 + t * 560} fill="none" stroke={STOP} strokeWidth={16 * (1 - t)} opacity={1 - t} />
      {Array.from({length: 26}, (_, i) => {
        const angle = random(`angle${i}`) * Math.PI * 2;
        const reach = 130 + random(`reach${i}`) * 420;
        const at = (k: number) => `${x + Math.cos(angle) * reach * k} ${y + Math.sin(angle) * reach * k}`;
        return <path key={i} d={`M ${at(Math.max(0, t - 0.14))} L ${at(t)}`} stroke={i % 3 === 0 ? CARD : STOP} strokeWidth={7 * (1 - t) + 1} strokeLinecap="round" />;
      })}
    </svg>
  );
};

const LogLine = ({at, tool, outcome, color}: {readonly at: number; readonly tool: string; readonly outcome: string; readonly color: string}) => {
  const frame = useCurrentFrame();

  return (
    <div style={{opacity: interpolate(frame, [at, at + 5], [0, 1], clamp), translate: `${interpolate(frame, [at, at + 12], [-60, 0], {...clamp, easing: Easing.out(Easing.cubic)})}px 0`}}>
      {`{"event":"tool_call","tool":"${tool}",`}
      <span style={{color, textShadow: glow(color, 0.7)}}>{`"outcome":"${outcome}"`}</span>
      {'}'}
    </div>
  );
};

export const Gates = ({from}: {readonly from: number}) => {
  const frame = useCurrentFrame();
  const shake = interpolate(frame, [GATES.blocked, GATES.blocked + 14], [1, 0], clamp) * (frame >= GATES.blocked ? 1 : 0);
  const near = project(-0.45);
  const far = project(9);

  return (
    <AbsoluteFill>
      <Stage from={from} light={[1500, 480]} tint={shake > 0.3 ? STOP : MAIN} speed={9} push={0.05}>
        <AbsoluteFill style={{translate: `${Math.sin(frame * 2.3) * 22 * shake}px ${Math.cos(frame * 3.1) * 14 * shake}px`}}>
          <svg width={1920} height={1080} style={{position: 'absolute'}}>
            <Beam d={`M ${near.x} ${near.y} L ${far.x} ${far.y}`} width={7} speed={22} opacity={0.8} />
          </svg>
          <Tunnel />
          <Gate index={2} />
          <Gate index={1} />
          <Call tool="findpetsbystatus" start={GATES.allowed} />
          <Call tool="deletepet" start={GATES.denied} blocked />
          <Gate index={0} />
          <Impact />
        </AbsoluteFill>
        <Headline name="Gates headline" lines={['通していい呼び出しだけを、通す。']} accent="だけ" style={{top: 36, fontSize: 98}} />
        <FadeIn
          name="Audit log"
          at={64}
          style={{
            right: 90,
            bottom: 104,
            width: 1260,
            height: 184,
            boxSizing: 'border-box',
            padding: '12px 34px',
            borderRadius: 26,
            background: PANEL,
            border: `2px solid ${EDGE}`,
            color: SOFT,
            fontFamily: 'IBM Plex Mono',
            fontWeight: 500,
            fontSize: 29,
            lineHeight: 1.7,
          }}
        >
          <div style={{fontFamily: 'Zen Kaku Gothic New', fontWeight: 900, fontSize: 36, lineHeight: 1.5, color: CARD}}>監査ログ</div>
          <LogLine at={GATES.allowed + 64} tool="findpetsbystatus" outcome="success" color={FLOW} />
          <LogLine at={GATES.blocked + 6} tool="deletepet" outcome="denied" color={STOP} />
        </FadeIn>
      </Stage>
    </AbsoluteFill>
  );
};
