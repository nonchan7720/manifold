import type {ReactNode} from 'react';
import {AbsoluteFill, interpolate, spring, useCurrentFrame, useVideoConfig} from 'remotion';
import {Beam} from '../parts/Beam';
import {CARD, EDGE, FLOW, glow, INK, MAIN, PANEL, SOFT, STOP} from '../parts/colors';
import {FadeIn} from '../parts/FadeIn';
import {Headline} from '../parts/Headline';
import {Stage} from '../parts/Stage';
import {SCOPES} from '../parts/timeline';

// 説明用の例。URL の形（/mcp/<サーバー名>）は実物と同じ。
const SERVERS = [
  {x: 380, turn: 24, url: '/mcp/petstore', allowed: true, tools: [['findpetsbystatus', true], ['getpetbyid', true], ['deletepet', false]]},
  {x: 960, turn: 0, url: '/mcp/billing', allowed: true, tools: [['list_invoices', true], ['get_invoice', true], ['refund', false]]},
  {x: 1540, turn: -24, url: '/mcp/hr', allowed: false, tools: [['list_employees', false], ['get_salary', false], ['update_grade', false]]},
] as const;
const USER = {x: 960, y: 916};
const clamp = {extrapolateLeft: 'clamp', extrapolateRight: 'clamp'} as const;

const Server = ({index}: {readonly index: 0 | 1 | 2}) => {
  const frame = useCurrentFrame();
  const {fps} = useVideoConfig();
  const server = SERVERS[index];
  const enter = spring({frame: frame - SCOPES.cards - index * 5, fps, config: {damping: 17, stiffness: 110}});
  const judged = spring({frame: frame - SCOPES.servers - index * SCOPES.serverStep, fps, config: {damping: 13, stiffness: 170}});
  const sway = Math.sin((frame + index * 30) / 32) * 1.6;
  // 許可したサーバーは手前へ浮き、拒否したサーバーは奥へ沈む。
  const depth = (1 - enter) * -1600 + judged * (server.allowed ? 60 : -260);

  return (
    <div
      style={{
        position: 'absolute',
        left: server.x - 260,
        top: 262,
        width: 520,
        height: 440,
        boxSizing: 'border-box',
        borderRadius: 28,
        overflow: 'hidden',
        background: PANEL,
        border: `3px solid ${judged < 0.1 ? EDGE : server.allowed ? FLOW : STOP}`,
        boxShadow: glow(server.allowed ? FLOW : STOP, Math.min(1, judged) * (server.allowed ? 0.9 : 0.5), 90),
        opacity: Math.min(1, enter * 1.5) * (server.allowed ? 1 : 1 - 0.3 * Math.min(1, judged)),
        transform: `translateZ(${depth}px) rotateY(${server.turn + sway + (1 - enter) * 50}deg)`,
      }}
    >
      <div style={{height: 104, display: 'flex', alignItems: 'center', justifyContent: 'space-between', padding: '0 22px 0 28px', borderBottom: `2px solid ${EDGE}`, color: CARD, fontFamily: 'IBM Plex Mono', fontWeight: 500, fontSize: 38}}>
        {server.url}
        <span
          style={{
            scale: judged,
            padding: '4px 20px 8px',
            borderRadius: 999,
            background: server.allowed ? FLOW : STOP,
            color: server.allowed ? INK : CARD,
            fontFamily: 'Zen Kaku Gothic New',
            fontWeight: 900,
            fontSize: 36,
          }}
        >
          {server.allowed ? '許可' : '拒否'}
        </span>
      </div>
      <div style={{display: 'grid', gap: 18, padding: 28}}>
        {server.tools.map(([tool, allowed], i) => {
          // 許可したサーバーの中だけ、ツールを 1 つずつ判定する。
          const at = SCOPES.tools + index * 15 + i * 5;
          const lit = interpolate(frame, [at, at + 6], [0, 1], clamp);
          const flash = interpolate(frame, [at, at + 4, at + 20], [0, 1, 0], clamp);
          const open = server.allowed && allowed;
          const dim = server.allowed ? (allowed ? 0 : lit) : Math.min(1, judged);
          return (
            <div
              key={tool}
              style={{
                padding: '12px 22px 15px',
                borderRadius: 14,
                border: `2px solid ${EDGE}`,
                fontFamily: 'IBM Plex Mono',
                fontWeight: 500,
                fontSize: 34,
                lineHeight: 1.2,
                background: open ? `color-mix(in srgb, ${FLOW} ${lit * 100}%, transparent)` : 'transparent',
                boxShadow: open ? glow(FLOW, flash) : undefined,
                color: open && lit > 0.5 ? INK : CARD,
                scale: open ? 1 + 0.06 * flash : 1,
                opacity: 1 - dim * 0.6,
                textDecoration: dim > 0.5 ? 'line-through' : undefined,
                textDecorationThickness: 4,
              }}
            >
              {tool}
            </div>
          );
        })}
      </div>
    </div>
  );
};

// 利用者から各サーバーへ伸びる光。拒否したサーバーの手前で止まる。
const Reach = () => {
  const frame = useCurrentFrame();

  return (
    <svg width={1920} height={1080} style={{position: 'absolute'}}>
      {SERVERS.map((server, i) => {
        const at = SCOPES.servers + i * SCOPES.serverStep;
        const reach = interpolate(frame, [at - 10, at], [0, 1], clamp);
        const end = server.allowed ? 712 : 770;
        const d = `M ${USER.x} ${USER.y} C ${USER.x} 800, ${server.x} 860, ${server.x} ${end}`;
        return (
          <g key={server.url} style={{clipPath: `inset(${(1 - reach) * 100}% 0 0 0)`}}>
            <Beam d={d} width={9} color={server.allowed || frame < at ? FLOW : STOP} speed={server.allowed ? 16 : 0} />
            {!server.allowed && frame >= at && (
              <path d={`M ${server.x - 24} 732 l 48 48 m 0 -48 l -48 48`} stroke={STOP} strokeWidth={12} strokeLinecap="round" />
            )}
          </g>
        );
      })}
    </svg>
  );
};

// user は、許可を受ける人の札に書くもの。
export const Scopes = ({from, user = 'alice'}: {readonly from: number; readonly user?: ReactNode}) => (
  <AbsoluteFill>
    <Stage from={from} light={[960, 860]}>
      <Headline name="Scopes headline" lines={['まずサーバー、次にツールを許可。']} style={{left: 0, right: 0, textAlign: 'center', fontSize: 104}} />
      <Reach />
      <AbsoluteFill style={{perspective: 1700, perspectiveOrigin: '50% 45%'}}>
        <Server index={0} />
        <Server index={1} />
        <Server index={2} />
      </AbsoluteFill>
      <FadeIn
        name="User"
        at={SCOPES.cards + 10}
        style={{
          left: USER.x,
          top: USER.y,
          translate: '-50% -50%',
          padding: '12px 44px 18px',
          borderRadius: 999,
          background: MAIN,
          border: `3px solid ${FLOW}`,
          boxShadow: glow(FLOW, 0.9),
          color: CARD,
          fontFamily: 'IBM Plex Mono',
          fontWeight: 500,
          fontSize: 44,
          lineHeight: 1.2,
        }}
      >
        {user}
      </FadeIn>
      <FadeIn name="Decision service" at={SCOPES.servers + 24} style={{left: 110, top: 888, fontSize: 32, fontWeight: 700, lineHeight: 1.4, color: SOFT, whiteSpace: 'pre'}}>
        {'判定は外部のサービスに\nHTTP で任せる（例：OPA）'}
      </FadeIn>
    </Stage>
  </AbsoluteFill>
);
