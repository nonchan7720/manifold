import {createContext, useContext, type ReactNode} from 'react';
import {AbsoluteFill, Easing, interpolate, interpolateColors, Sequence, spring, useCurrentFrame, useVideoConfig} from 'remotion';
import {Beam} from '../parts/Beam';
import {CARD, EDGE, FLOW, glow, MAIN, MAIN_LIGHT, NIGHT_UP, SOFT, STOP} from '../parts/colors';
import {Headline} from '../parts/Headline';
import {Emblem} from '../parts/Logo';
import {Stage} from '../parts/Stage';
import {TANGLE} from '../parts/timeline';

const HUB = {x: 960, y: 590};
const CLIENT_X = 300;
const TARGET_X = 1610;
const WIDTH = {client: 250, target: 320};
const clamp = {extrapolateLeft: 'clamp', extrapolateRight: 'clamp'} as const;

// 使う側とつなぐ先。製品名は例で、画面にもそう書く。
// beat は現れる順番（1 拍に 2 つずつ）、at は球の上の位置（緯度の高さと、経度）、neat は整列したときの y。
type Node = {readonly label: string; readonly beat: number; readonly at: readonly [height: number, angle: number]; readonly neat: number};
const CLIENTS: readonly Node[] = [
  {label: 'Claude', beat: 0, at: [-0.88, 5.69], neat: 365},
  {label: 'ChatGPT', beat: 1, at: [0.22, 2.72], neat: 515},
  {label: 'Cursor', beat: 3, at: [0.37, 5.25], neat: 665},
  {label: 'VS Code', beat: 4, at: [-0.43, 2.12], neat: 815},
];
const TARGETS: readonly Node[] = [
  {label: 'GitHub', beat: 0, at: [-0.15, 4.84], neat: 282},
  {label: 'Slack', beat: 1, at: [0.31, 3.55], neat: 370},
  {label: 'Notion', beat: 2, at: [-0.75, 1.41], neat: 458},
  {label: 'Jira', beat: 2, at: [-0.36, 3.87], neat: 546},
  {label: 'Google Drive', beat: 3, at: [-0.33, 5.85], neat: 634},
  {label: 'Salesforce', beat: 4, at: [0.7, 2.66], neat: 722},
  {label: '社内の API', beat: 5, at: [-0.38, 3.2], neat: 810},
  {label: '別のエージェント', beat: 5, at: [0.79, 4.46], neat: 898},
];

// まとまる時点（snap）と、マークへ飛び込む時点（flood）は、動画によって違う。
type Timing = {readonly snap: number; readonly flood: number};
const Moments = createContext<Timing>(TANGLE);

const appearAt = (beat: number) => TANGLE.lineStart + beat * TANGLE.lineStep;
const mix = (a: number, b: number, t: number) => a + (b - a) * t;

// 回る球の上の点を、画面の位置と遠近の倍率にする。
const project = ({at: [height, angle]}: Node, frame: number) => {
  const turn = angle + frame * 0.0115;
  const ring = Math.sqrt(1 - height * height);
  const depth = Math.sin(turn) * ring * 640;
  const near = 1900 / (1900 - depth);
  return {x: 960 + Math.cos(turn) * ring * 700 * near, y: 585 + height * 265 * near - depth * 0.07, near};
};

// t が 0 なら 2 点を結ぶ直線、1 なら中心を通る曲線。直線も 2 つのベジェで書くので、そのまま変形できる。
const wirePath = (client: Node, target: Node, frame: number, t: number) => {
  const a = project(client, frame);
  const b = project(target, frame);
  const point = (along: number, x: number, y: number) => `${mix(mix(a.x, b.x, along), x, t).toFixed(1)} ${mix(mix(a.y, b.y, along), y, t).toFixed(1)}`;
  const left = CLIENT_X + WIDTH.client / 2;
  const right = TARGET_X - WIDTH.target / 2;
  return [
    `M ${point(0, left, client.neat)}`,
    `C ${point(1 / 6, 660, client.neat)}, ${point(2 / 6, 680, HUB.y)}, ${point(3 / 6, HUB.x, HUB.y)}`,
    `C ${point(4 / 6, 1240, HUB.y)}, ${point(5 / 6, 1220, target.neat)}, ${point(1, right, target.neat)}`,
  ].join(' ');
};

const useSnap = () => {
  const {snap} = useContext(Moments);
  const frame = useCurrentFrame();
  const {fps} = useVideoConfig();
  return spring({frame: frame - snap, fps, config: {damping: 17, stiffness: 110}});
};

const Wires = () => {
  const moments = useContext(Moments);
  const frame = useCurrentFrame();
  const {fps} = useVideoConfig();
  const snap = useSnap();
  const calm = interpolate(frame, [moments.snap + 8, moments.snap + 22], [0, 1], clamp);
  // 線が増えるほど、赤く騒がしくなる。まとまると落ち着いた色に戻る。
  const color = interpolateColors(frame, [30, 105, moments.snap, moments.snap + 12], [MAIN_LIGHT, STOP, STOP, FLOW]);

  return (
    <svg width={1920} height={1080} style={{position: 'absolute'}}>
      <g opacity={1 - calm}>
        {CLIENTS.flatMap((client) =>
          TARGETS.map((target) => {
            // 両端の点がそろってから引く。
            const start = appearAt(Math.max(client.beat, target.beat)) + 3;
            const drawn = interpolate(frame, [start, start + 12], [0, 1], {...clamp, easing: Easing.bezier(0.45, 0, 0.2, 1)});
            if (drawn === 0) return null;
            const d = wirePath(client, target, frame, snap);
            const near = (project(client, frame).near + project(target, frame).near) / 2;
            const dash = {pathLength: 1, strokeDasharray: drawn >= 1 ? undefined : '1 1', strokeDashoffset: 1 - drawn};
            return (
              <g key={`${client.label}-${target.label}`} fill="none" stroke={color} opacity={interpolate(near, [0.8, 1.25], [0.35, 1], clamp)}>
                <path d={d} {...dash} strokeWidth={14 * near} opacity={0.13} />
                <path d={d} {...dash} strokeWidth={3.4 * near} />
              </g>
            );
          }),
        )}
      </g>
      {calm > 0 && (
        <g opacity={calm}>
          {CLIENTS.map(({label, neat}) => (
            <Beam key={label} d={`M ${CLIENT_X + WIDTH.client / 2} ${neat} C 660 ${neat}, 680 ${HUB.y}, ${HUB.x} ${HUB.y}`} width={8} />
          ))}
          {TARGETS.map(({label, neat}) => (
            <Beam key={label} d={`M ${HUB.x} ${HUB.y} C 1240 ${HUB.y}, 1220 ${neat}, ${TARGET_X - WIDTH.target / 2} ${neat}`} width={6} />
          ))}
        </g>
      )}
      {[0, 7].map((delay) => {
        const t = interpolate(frame, [moments.snap + 8 + delay, moments.snap + 34 + delay], [0, 1], {...clamp, easing: Easing.out(Easing.cubic)});
        return <circle key={delay} cx={HUB.x} cy={HUB.y} r={110 + t * 620} fill="none" stroke={FLOW} strokeWidth={10 * (1 - t)} opacity={t > 0 ? 1 - t : 0} />;
      })}
      <g style={{scale: spring({frame: frame - moments.snap - 6, fps, config: {damping: 11, stiffness: 170}}), transformOrigin: `${HUB.x}px ${HUB.y}px`}}>
        <Emblem x={HUB.x} y={HUB.y} size={230} />
      </g>
    </svg>
  );
};

const Nodes = ({nodes, client}: {readonly nodes: readonly Node[]; readonly client: boolean}) => {
  const frame = useCurrentFrame();
  const {fps} = useVideoConfig();
  const snap = useSnap();

  return (
    <>
      {nodes.map((node) => {
        const {x, y, near} = project(node, frame);
        const enter = spring({frame: frame - appearAt(node.beat) + 4, fps, config: {damping: 12, stiffness: 190}});
        const away = (1 - snap) * interpolate(near, [0.78, 1.02], [1, 0], clamp);
        return (
          <div
            key={node.label}
            style={{
              position: 'absolute',
              left: mix(x, client ? CLIENT_X : TARGET_X, snap),
              top: mix(y, node.neat, snap),
              width: client ? WIDTH.client : WIDTH.target,
              height: 72,
              translate: '-50% -50%',
              scale: enter * mix(near * 1.05, 1, snap),
              zIndex: Math.round(near * 100),
              filter: away > 0.02 ? `blur(${away * 1.8}px) brightness(${1 - away * 0.2})` : undefined,
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center',
              boxSizing: 'border-box',
              background: client ? MAIN : NIGHT_UP,
              border: `2px solid ${client ? MAIN_LIGHT : EDGE}`,
              boxShadow: client ? glow(MAIN, 0.9) : undefined,
              color: CARD,
              borderRadius: 22,
              fontSize: 37,
              fontWeight: 900,
              whiteSpace: 'nowrap',
            }}
          >
            {node.label}
          </div>
        );
      })}
    </>
  );
};

// 線の本数。まとめたあとは、使う側とつなぐ先の数の和になる。
const Count = () => {
  const moments = useContext(Moments);
  const frame = useCurrentFrame();
  const shown = (nodes: readonly Node[]) => nodes.filter((node) => frame >= appearAt(node.beat)).length;
  const tidy = frame >= moments.snap + 6;
  const clients = shown(CLIENTS);
  const targets = shown(TARGETS);
  const changed = tidy ? moments.snap + 6 : appearAt(Math.min(5, Math.floor((frame - TANGLE.lineStart) / TANGLE.lineStep)));
  const kick = interpolate(frame - changed, [0, 12], [1, 0], {...clamp, easing: Easing.out(Easing.quad)});

  return (
    <div style={{position: 'absolute', left: 0, right: 0, top: 822, display: 'flex', justifyContent: 'center', alignItems: 'baseline', gap: 22, fontSize: 46, fontWeight: 900, color: CARD, zIndex: 300}}>
      {tidy ? '間に 1 つ置けば' : '直接つなぐと'}
      <span style={{fontFamily: 'Barlow', fontWeight: 700, fontSize: 92, color: SOFT, fontVariantNumeric: 'tabular-nums'}}>
        {clients} {tidy ? '+' : '×'} {targets} =
      </span>
      <span
        style={{
          fontFamily: 'Barlow',
          fontWeight: 800,
          fontSize: 170,
          lineHeight: 1,
          color: tidy ? FLOW : STOP,
          textShadow: glow(tidy ? FLOW : STOP, 0.8),
          scale: 1 + 0.16 * kick,
          margin: '0 14px',
          fontVariantNumeric: 'tabular-nums',
        }}
      >
        {tidy ? clients + targets : clients * targets}
      </span>
      本
    </div>
  );
};

// マークへ飛び込み、青があふれて次の画面になる。
const Dive = ({children}: {readonly children: ReactNode}) => {
  const moments = useContext(Moments);
  const frame = useCurrentFrame();

  return (
    <AbsoluteFill
      style={{
        transformOrigin: `${HUB.x}px ${HUB.y}px`,
        scale: interpolate(frame, [moments.flood - 4, moments.flood + 36], [1, 9], {...clamp, easing: Easing.in(Easing.cubic), output: 'perceptual-scale'}),
      }}
    >
      {children}
    </AbsoluteFill>
  );
};

type Props = {
  readonly from: number;
  readonly moments?: Timing;
  // 絡まった線の手前に重ねるもの。
  readonly children?: ReactNode;
};

export const Tangle = ({from, moments = TANGLE, children}: Props) => {
  const frame = useCurrentFrame();

  return (
    <Moments.Provider value={moments}>
      <Dive>
        <Stage from={from} light={[960, 590]} push={0.05}>
          <Wires />
          <Nodes nodes={TARGETS} client={false} />
          <Nodes nodes={CLIENTS} client />
          <Count />
          <div style={{position: 'absolute', right: 70, top: 964, fontSize: 27, fontWeight: 700, color: SOFT}}>製品名は例です</div>
          <Sequence name="Problem headline" durationInFrames={moments.snap + 2} layout="none">
            <Headline name="Problem" lines={['つなぐ線は、増える一方。']} style={{left: 0, right: 0, textAlign: 'center', zIndex: 300}} />
          </Sequence>
          <Sequence name="Answer headline" from={moments.snap + 2} layout="none">
            <Headline name="Answer" lines={['なら、ゲートウェイに任せよう。']} accent="ゲートウェイ" style={{left: 0, right: 0, textAlign: 'center', zIndex: 300}} />
          </Sequence>
          {children}
        </Stage>
      </Dive>
      <AbsoluteFill style={{background: MAIN, opacity: interpolate(frame, [moments.flood + 24, moments.flood + 37], [0, 1], clamp)}} />
    </Moments.Provider>
  );
};
