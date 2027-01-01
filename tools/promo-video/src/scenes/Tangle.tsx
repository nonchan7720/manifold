import type {ReactNode} from 'react';
import {AbsoluteFill, Easing, interpolate, Sequence, spring, useCurrentFrame, useVideoConfig} from 'remotion';
import {Headline, Mark} from '../parts/Headline';
import {Flange, Fuel} from '../parts/Pipe';
import {TANGLE} from '../parts/timeline';
import {CARD, INK, MAIN, MUTED, PAPER, SHADOW, STOP} from '../parts/colors';

const HUB_X = 900;
const HUB_Y = 600;
const NODE_HEIGHT = 76;

// 使う側とつなぐ先。製品名は例で、画面にもそう書く。
// scatter は散らばった位置、neat は整列した位置（どちらも中心）。beat は現れる順番で、1 拍に 2 つずつ増える。
type Node = {
  readonly label: string;
  readonly beat: number;
  readonly scatter: readonly [number, number];
  readonly neat: number;
};
const CLIENTS: readonly Node[] = [
  {label: 'Claude', beat: 0, scatter: [300, 400], neat: 360},
  {label: 'ChatGPT', beat: 1, scatter: [1190, 320], neat: 520},
  {label: 'Cursor', beat: 3, scatter: [640, 870], neat: 680},
  {label: 'VS Code', beat: 4, scatter: [1440, 730], neat: 840},
];
const TARGETS: readonly Node[] = [
  {label: 'GitHub', beat: 0, scatter: [770, 340], neat: 285},
  {label: 'Slack', beat: 1, scatter: [1620, 390], neat: 375},
  {label: 'Notion', beat: 2, scatter: [270, 690], neat: 465},
  {label: 'Jira', beat: 2, scatter: [960, 620], neat: 555},
  {label: 'Google Drive', beat: 3, scatter: [1310, 520], neat: 645},
  {label: 'Salesforce', beat: 4, scatter: [1070, 880], neat: 735},
  {label: '社内の API', beat: 5, scatter: [1640, 880], neat: 825},
  {label: '別のエージェント', beat: 5, scatter: [590, 590], neat: 915},
];
const CLIENT = {x: 240, width: 240};
const TARGET = {x: 1640, width: 320};
const CLIENT_EDGE = CLIENT.x + CLIENT.width / 2;
const TARGET_EDGE = TARGET.x - TARGET.width / 2;

const appearAt = (beat: number) => TANGLE.lineStart + beat * TANGLE.lineStep;
const between = (a: number, b: number, t: number) => a + (b - a) * t;

// 散らばった点がばらけて見えるよう、少しだけ漂わせる。整列するにつれて止まる。
const scattered = (node: Node, frame: number): readonly [number, number] => [
  node.scatter[0] + Math.sin(frame / 26 + node.neat) * 7,
  node.scatter[1] + Math.cos(frame / 31 + node.neat) * 7,
];

// t が 0 なら 2 点を結ぶ直線、1 なら合流点を通る配管。直線も 2 つのベジェで書いてあるので、そのまま変形できる。
const wirePath = (client: Node, target: Node, frame: number, t: number) => {
  const [ax, ay] = scattered(client, frame);
  const [bx, by] = scattered(target, frame);
  const point = (along: number, x: number, y: number) =>
    `${between(between(ax, bx, along), x, t).toFixed(1)} ${between(between(ay, by, along), y, t).toFixed(1)}`;
  return [
    `M ${point(0, CLIENT_EDGE, client.neat)}`,
    `C ${point(1 / 6, 620, client.neat)}, ${point(2 / 6, 640, HUB_Y)}, ${point(3 / 6, HUB_X, HUB_Y)}`,
    `C ${point(4 / 6, 1160, HUB_Y)}, ${point(5 / 6, 1120, target.neat)}, ${point(1, TARGET_EDGE, target.neat)}`,
  ].join(' ');
};

const useSnap = () => {
  const frame = useCurrentFrame();
  const {fps} = useVideoConfig();
  return spring({frame: frame - TANGLE.snap, fps, config: {damping: 16, stiffness: 120}});
};

const Wires = () => {
  const frame = useCurrentFrame();
  const snap = useSnap();
  const thick = interpolate(frame, [TANGLE.snap + 6, TANGLE.snap + 24], [0, 1], {
    easing: Easing.bezier(0.16, 1, 0.3, 1),
    extrapolateLeft: 'clamp',
    extrapolateRight: 'clamp',
  });

  return (
    <svg width={1920} height={1080} style={{position: 'absolute'}}>
      {CLIENTS.flatMap((client) =>
        TARGETS.map((target) => {
          // 両端の点がそろってから引く。
          const start = appearAt(Math.max(client.beat, target.beat)) + 3;
          const drawn = interpolate(frame, [start, start + 14], [0, 1], {
            easing: Easing.bezier(0.45, 0, 0.2, 1),
            extrapolateLeft: 'clamp',
            extrapolateRight: 'clamp',
          });
          return (
            <path
              key={`${client.label}-${target.label}`}
              d={wirePath(client, target, frame, snap)}
              pathLength={1}
              fill="none"
              stroke={INK}
              strokeWidth={4 + thick * 40}
              strokeDasharray={drawn >= 1 ? undefined : '1 1'}
              strokeDashoffset={1 - drawn}
              opacity={drawn > 0 ? 1 : 0}
            />
          );
        }),
      )}
      {/* 合流点の近くでは管が重なって模様がつぶれるので、そこだけ 1 本の流れで描く。 */}
      <clipPath id="apart">
        <rect x={0} y={0} width={HUB_X - 190} height={1080} />
        <rect x={HUB_X + 250} y={0} width={1920} height={1080} />
      </clipPath>
      <g opacity={thick >= 1 ? 1 : 0}>
        <g clipPath="url(#apart)">
          {CLIENTS.map(({neat}) => (
            <Fuel key={neat} d={`M ${CLIENT_EDGE} ${neat} C 620 ${neat}, 640 ${HUB_Y}, ${HUB_X} ${HUB_Y}`} width={15} />
          ))}
          {TARGETS.map(({neat}) => (
            <Fuel key={neat} d={`M ${HUB_X} ${HUB_Y} C 1160 ${HUB_Y}, 1120 ${neat}, ${TARGET_EDGE} ${neat}`} width={15} />
          ))}
        </g>
        <Fuel d={`M ${HUB_X - 150} ${HUB_Y} H ${HUB_X + 130}`} width={15} />
      </g>
      {thick > 0 && (
        <g style={{scale: interpolate(thick, [0, 1], [1.5, 1]), transformOrigin: `${HUB_X}px ${HUB_Y}px`, opacity: thick}}>
          <Flange x={HUB_X} y={HUB_Y} size={190} />
          <Flange x={HUB_X - 52} y={HUB_Y} size={190} />
        </g>
      )}
    </svg>
  );
};

const Nodes = ({nodes, column, color}: {
  readonly nodes: readonly Node[];
  readonly column: {readonly x: number; readonly width: number};
  readonly color: string;
}) => {
  const frame = useCurrentFrame();
  const {fps} = useVideoConfig();
  const snap = useSnap();

  return (
    <>
      {nodes.map((node) => {
        const [x, y] = scattered(node, frame);
        return (
          <div
            key={node.label}
            style={{
              position: 'absolute',
              left: between(x, column.x, snap),
              top: between(y, node.neat, snap),
              width: column.width,
              height: NODE_HEIGHT,
              translate: '-50% -50%',
              scale: spring({frame: frame - appearAt(node.beat) + 4, fps, config: {damping: 13, stiffness: 190}}),
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center',
              background: color,
              color: CARD,
              borderRadius: 20,
              boxShadow: SHADOW,
              fontSize: 36,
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

// 画面に出ている線の本数。まとめたあとは、使う側とつなぐ先の数の和になる。
const Count = () => {
  const frame = useCurrentFrame();
  const shown = (nodes: readonly Node[]) => nodes.filter((node) => frame >= appearAt(node.beat)).length;
  const tidy = frame >= TANGLE.snap + 6;
  const count = tidy ? CLIENTS.length + TARGETS.length : shown(CLIENTS) * shown(TARGETS);

  return (
    <div style={{position: 'absolute', left: 120, top: 966, display: 'flex', alignItems: 'baseline', gap: 16, fontSize: 40, fontWeight: 900}}>
      {tidy ? '間に 1 つ置けば' : '1 つずつ直接つなぐと'}
      <span style={{fontFamily: 'Barlow', fontWeight: 800, fontSize: 84, lineHeight: 1, color: tidy ? MAIN : STOP, fontVariantNumeric: 'tabular-nums'}}>
        {count}
      </span>
      本
    </div>
  );
};

// 合流点へ寄りながら、そこから青があふれて次の画面になる。
const Camera = ({children}: {readonly children: ReactNode}) => {
  const frame = useCurrentFrame();

  return (
    <AbsoluteFill
      style={{
        transformOrigin: `${HUB_X - 26}px ${HUB_Y}px`,
        scale: interpolate(frame, [TANGLE.flood - 6, TANGLE.flood + 30], [1, 2.4], {
          easing: Easing.in(Easing.cubic),
          extrapolateLeft: 'clamp',
          extrapolateRight: 'clamp',
          output: 'perceptual-scale',
        }),
      }}
    >
      {children}
    </AbsoluteFill>
  );
};

const Flood = () => {
  const frame = useCurrentFrame();
  const radius = interpolate(frame, [TANGLE.flood, TANGLE.flood + 34], [0, 1300], {
    easing: Easing.bezier(0.7, 0, 0.3, 1),
    extrapolateLeft: 'clamp',
    extrapolateRight: 'clamp',
  });

  return (
    <svg width={1920} height={1080} style={{position: 'absolute'}}>
      <circle cx={HUB_X - 26} cy={HUB_Y} r={radius} fill={MAIN} />
    </svg>
  );
};

export const Tangle = () => (
  <AbsoluteFill style={{backgroundColor: PAPER}}>
    <Camera>
      <Wires />
      <Nodes nodes={TARGETS} column={TARGET} color={INK} />
      <Nodes nodes={CLIENTS} column={CLIENT} color={MAIN} />
      <Count />
      <div style={{position: 'absolute', right: 120, top: 1000, fontSize: 28, fontWeight: 700, color: MUTED}}>製品名は例です</div>
    </Camera>
    <Sequence name="Problem headline" durationInFrames={TANGLE.snap + 2} layout="none">
      <Headline name="Problem" enter="letters">
        つなぐ線は、増える一方。
      </Headline>
    </Sequence>
    <Sequence name="Answer headline" from={TANGLE.snap + 2} layout="none">
      <Headline name="Answer" enter="rise">
        なら、<Mark at={20}>ゲートウェイ</Mark>に任せよう。
      </Headline>
    </Sequence>
    <Flood />
  </AbsoluteFill>
);
