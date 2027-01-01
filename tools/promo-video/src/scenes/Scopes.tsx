import {AbsoluteFill, interpolate, spring, useCurrentFrame, useVideoConfig} from 'remotion';
import {FadeIn} from '../parts/FadeIn';
import {Headline} from '../parts/Headline';
import {Fuel, PipeBody} from '../parts/Pipe';
import {SCOPES} from '../parts/timeline';
import {CARD, FLOW, INK, PAPER, SHADOW, SOFT, STOP} from '../parts/colors';

// 説明用の例。URL の形（/mcp/<サーバー名>）は実物と同じ。
const SERVERS = [
  {x: 120, url: '/mcp/petstore', allowed: true, tools: [['findpetsbystatus', true], ['getpetbyid', true], ['deletepet', false]]},
  {x: 700, url: '/mcp/billing', allowed: true, tools: [['list_invoices', true], ['get_invoice', true], ['refund', false]]},
  {x: 1280, url: '/mcp/hr', allowed: false, tools: [['list_employees', false], ['get_salary', false], ['update_grade', false]]},
] as const;

const CARD_WIDTH = 520;
const PIPE = 'M 0 900 H 1920';
const clamp = {extrapolateLeft: 'clamp', extrapolateRight: 'clamp'} as const;

const Server = ({index}: {readonly index: 0 | 1 | 2}) => {
  const frame = useCurrentFrame();
  const {fps} = useVideoConfig();
  const server = SERVERS[index];
  const enter = spring({frame: frame - SCOPES.cards - index * 5, fps, config: {damping: 20, stiffness: 130}});
  const judged = spring({frame: frame - SCOPES.servers - index * SCOPES.serverStep, fps, config: {damping: 18, stiffness: 190}});

  return (
    <div
      style={{
        position: 'absolute',
        left: server.x,
        top: 270,
        width: CARD_WIDTH,
        height: 446,
        boxSizing: 'border-box',
        borderRadius: 24,
        boxShadow: SHADOW,
        background: CARD,
        overflow: 'hidden',
        opacity: Math.min(1, enter * 2),
        translate: `0px ${(1 - enter) * 120}px`,
      }}
    >
      <div
        style={{
          height: 104,
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
          padding: '0 22px 0 28px',
          background: INK,
          color: PAPER,
          fontFamily: 'IBM Plex Mono',
          fontWeight: 500,
          fontSize: 36,
        }}
      >
        {server.url}
        <span
          style={{
            scale: judged,
            padding: '4px 18px 7px',
            borderRadius: 999,
            background: server.allowed ? FLOW : STOP,
            color: server.allowed ? INK : CARD,
            fontFamily: 'Zen Kaku Gothic New',
            fontWeight: 900,
            fontSize: 34,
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
          const dim = server.allowed ? (allowed ? 0 : lit) : Math.min(1, judged);
          return (
            <div
              key={tool}
              style={{
                position: 'relative',
                padding: '12px 22px 15px',
                borderRadius: 12,
                border: `3px solid ${server.allowed && allowed ? 'transparent' : SOFT}`,
                fontFamily: 'IBM Plex Mono',
                fontWeight: 500,
                fontSize: 32,
                lineHeight: 1.2,
                background: server.allowed && allowed ? `color-mix(in srgb, ${FLOW} ${lit * 100}%, ${PAPER})` : CARD,
                opacity: 1 - dim * 0.55,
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

const Risers = () => {
  const frame = useCurrentFrame();

  return (
    <svg width={1920} height={1080} style={{position: 'absolute'}}>
      {SERVERS.map((server, i) => {
        const x = server.x + CARD_WIDTH / 2;
        const at = SCOPES.servers + i * SCOPES.serverStep;
        const open = interpolate(frame, [at, at + 8], [0, 1], clamp);
        return (
          <g key={server.url} opacity={interpolate(frame, [SCOPES.cards + 12, SCOPES.cards + 20], [0, 1], clamp)}>
            <PipeBody d={`M ${x} 900 V 710`} width={60} />
            {server.allowed ? (
              <Fuel d={`M ${x} 872 V 710`} width={18} opacity={open} />
            ) : (
              <rect x={x - 58 * open} y={780} width={116 * open} height={30} rx={5} fill={STOP} />
            )}
          </g>
        );
      })}
      <PipeBody d={PIPE} />
      <Fuel d={PIPE} />
    </svg>
  );
};

export const Scopes = () => (
  <AbsoluteFill style={{backgroundColor: PAPER}}>
    <Headline name="Scopes headline" enter="letters">
      まずサーバー、次にツールを許可。
    </Headline>
    <Risers />
    <Server index={0} />
    <Server index={1} />
    <Server index={2} />
    <FadeIn
      name="User"
      at={SCOPES.cards + 10}
      style={{
        left: 120,
        top: 868,
        padding: '8px 24px 12px',
        borderRadius: 999,
        border: `5px solid ${INK}`,
        background: FLOW,
        fontFamily: 'IBM Plex Mono',
        fontWeight: 500,
        fontSize: 32,
        lineHeight: 1.2,
      }}
    >
      alice
    </FadeIn>
    <FadeIn name="Decision service" at={SCOPES.tools + 34} style={{left: 120, top: 964, fontSize: 38, fontWeight: 700}}>
      判定は外部のサービスに HTTP で任せる（例：OPA）
    </FadeIn>
  </AbsoluteFill>
);
