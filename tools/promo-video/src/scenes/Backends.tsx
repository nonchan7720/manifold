import {AbsoluteFill, interpolate, spring, useCurrentFrame, useVideoConfig} from 'remotion';
import {Beam} from '../parts/Beam';
import {CARD, CORAL, FLOW, glow, INK, MAIN, MAIN_LIGHT, MINT} from '../parts/colors';
import {Headline} from '../parts/Headline';
import {Emblem} from '../parts/Logo';
import {Stage} from '../parts/Stage';
import {BACKENDS} from '../parts/timeline';

const HUB = {x: 800, y: 620};
const AGENT = {x: 270, y: 620};
const BACKEND_LIST = [
  {y: 372, x: 1370, color: MAIN, flow: MAIN_LIGHT, ink: CARD, name: 'MCP サーバー', detail: 'HTTP / stdio'},
  {y: 620, x: 1450, color: CORAL, flow: CORAL, ink: INK, name: 'REST API', detail: 'OpenAPI 3.x / Swagger 2.x'},
  {y: 868, x: 1370, color: MINT, flow: MINT, ink: INK, name: 'A2A', detail: 'スキルがツールになる'},
];
const clamp = {extrapolateLeft: 'clamp', extrapolateRight: 'clamp'} as const;

export const Backends = ({from}: {readonly from: number}) => {
  const frame = useCurrentFrame();
  const {fps} = useVideoConfig();
  const joined = BACKENDS.arrive.filter((at) => frame >= at).length;
  const kick = interpolate(frame - (BACKENDS.arrive[Math.max(0, joined - 1)] ?? 0), [0, 14], [1, 0], clamp) * (joined > 0 ? 1 : 0);

  return (
    <AbsoluteFill>
      <Stage from={from} light={[HUB.x, HUB.y]}>
        <Headline name="Backends headline" lines={['ぜんぶ、MCP ツールとして使える。']} accent="ぜんぶ" style={{left: 0, right: 0, textAlign: 'center', fontSize: 104}} />
        <svg width={1920} height={1080} style={{position: 'absolute'}}>
          {BACKEND_LIST.map(({x, y, flow, name}, i) => {
            const at = BACKENDS.arrive[i] ?? 0;
            return (
              <g key={name} opacity={interpolate(frame, [at + 4, at + 12], [0, 1], clamp)}>
                <Beam d={`M ${x - 300} ${y} C ${x - 480} ${y}, ${HUB.x + 260} ${HUB.y}, ${HUB.x} ${HUB.y}`} color={flow} width={12} />
              </g>
            );
          })}
          <g opacity={interpolate(frame, [20, 32], [0, 1], clamp)}>
            <Beam d={`M ${HUB.x} ${HUB.y} H ${AGENT.x}`} width={10 + joined * 4} speed={20} />
          </g>
          <circle cx={HUB.x} cy={HUB.y} r={150 + (1 - kick) * 240} fill="none" stroke={FLOW} strokeWidth={12 * kick} opacity={kick} />
          <g style={{scale: spring({frame: frame - 10, fps, config: {damping: 13, stiffness: 150}}) * (1 + 0.12 * kick), transformOrigin: `${HUB.x}px ${HUB.y}px`}}>
            <Emblem x={HUB.x} y={HUB.y} size={270} />
          </g>
        </svg>
        <div
          style={{
            position: 'absolute',
            left: AGENT.x,
            top: AGENT.y,
            translate: '-50% -50%',
            scale: spring({frame: frame - 16, fps, config: {damping: 14, stiffness: 150}}),
            padding: '26px 38px 34px',
            borderRadius: 30,
            background: CARD,
            boxShadow: glow(FLOW, 0.9, 90),
            color: INK,
            fontSize: 46,
            fontWeight: 900,
            lineHeight: 1.25,
            textAlign: 'center',
            whiteSpace: 'pre',
          }}
        >
          {'AI\nエージェント'}
        </div>
        <AbsoluteFill style={{perspective: 1500}}>
          {BACKEND_LIST.map(({x, y, color, ink, name, detail}, i) => {
            // 奥から飛んできて、拍に合わせてはまる。
            const t = spring({frame: frame - (BACKENDS.arrive[i] ?? 0) + 6, fps, config: {damping: 15, stiffness: 130}});
            const float = Math.sin((frame + i * 24) / 20) * 7;
            return (
              <div
                key={name}
                style={{
                  position: 'absolute',
                  left: x - 310,
                  top: y - 100 + float,
                  width: 620,
                  height: 200,
                  boxSizing: 'border-box',
                  padding: '32px 42px',
                  borderRadius: 34,
                  background: color,
                  color: ink,
                  boxShadow: glow(color, 0.9, 100),
                  opacity: Math.min(1, t * 2),
                  transform: `translateX(${(1 - t) * 500}px) translateZ(${(1 - t) * -2600}px) rotateY(${-14 - (1 - t) * 70}deg)`,
                }}
              >
                <div style={{fontSize: 64, fontWeight: 900, lineHeight: 1.15, whiteSpace: 'nowrap'}}>{name}</div>
                <div style={{fontSize: 36, fontWeight: 700, marginTop: 8, whiteSpace: 'nowrap'}}>{detail}</div>
              </div>
            );
          })}
        </AbsoluteFill>
      </Stage>
    </AbsoluteFill>
  );
};
