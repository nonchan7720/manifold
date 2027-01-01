import type {ReactNode} from 'react';
import {AbsoluteFill, Easing, interpolate, Interactive, Sequence, spring, useCurrentFrame, useVideoConfig} from 'remotion';
import {Headline, Mark} from '../parts/Headline';
import {Flange, Fuel} from '../parts/Pipe';
import {TANGLE} from '../parts/timeline';

type Point = readonly [number, number];

const AGENT: Point = [452, 640];
const HUB: Point = [900, 640];
const PORT_X = 1420;

// tangle は 3 次ベジェ 3 本ぶんの制御点。snap のあと、同じ数の点を持つ「幹 → 枝」の形へ動かす。
const LINES: readonly {
  readonly label: string;
  readonly auth: string;
  readonly y: number;
  readonly tangle: readonly Point[];
}[] = [
  {label: 'MCP サーバー', auth: 'OAuth', y: 340, tangle: [[620, 300], [760, 980], [840, 760], [920, 540], [700, 330], [960, 360], [1160, 390], [1180, 340]]},
  {label: '社内の REST API', auth: 'API キー', y: 460, tangle: [[560, 900], [860, 940], [940, 800], [1020, 660], [820, 380], [1080, 520], [1240, 600], [1240, 460]]},
  {label: 'SaaS の API', auth: 'トークン', y: 580, tangle: [[700, 560], [640, 340], [820, 400], [1000, 460], [1180, 960], [1220, 760], [1260, 620], [1300, 580]]},
  {label: 'A2A エージェント', auth: 'OAuth', y: 700, tangle: [[620, 760], [900, 320], [1000, 480], [1100, 640], [760, 700], [1020, 860], [1180, 960], [1240, 700]]},
  {label: 'MCP サーバー', auth: 'ヘッダー', y: 820, tangle: [[580, 420], [980, 560], [880, 680], [780, 800], [1160, 420], [1200, 620], [1240, 800], [1280, 820]]},
  {label: '社内の REST API', auth: 'API キー', y: 940, tangle: [[640, 660], [700, 860], [780, 620], [860, 380], [1120, 340], [1120, 620], [1120, 880], [1220, 940]]},
];

const neat = (y: number): readonly Point[] => [
  [520, 640], [600, 640], [680, 640],
  [750, 640], [830, 640], HUB,
  [1120, 640], [1080, y],
];

const mix = (a: Point, b: Point, t: number) =>
  `${(a[0] + (b[0] - a[0]) * t).toFixed(1)} ${(a[1] + (b[1] - a[1]) * t).toFixed(1)}`;

const linePath = (line: (typeof LINES)[number], t: number) => {
  const target = neat(line.y);
  const p = line.tangle.map((point, i) => mix(point, target[i] ?? point, t));
  return `M ${AGENT[0]} ${AGENT[1]} C ${p[0]}, ${p[1]}, ${p[2]} C ${p[3]}, ${p[4]}, ${p[5]} C ${p[6]}, ${p[7]}, ${PORT_X} ${line.y}`;
};

const Wires = () => {
  const frame = useCurrentFrame();
  const {fps} = useVideoConfig();
  const snap = spring({frame: frame - TANGLE.snap, fps, config: {damping: 15, stiffness: 130}});
  const thick = interpolate(frame, [TANGLE.snap + 6, TANGLE.snap + 24], [0, 1], {
    easing: Easing.bezier(0.16, 1, 0.3, 1),
    extrapolateLeft: 'clamp',
    extrapolateRight: 'clamp',
  });

  return (
    <svg width={1920} height={1080} style={{position: 'absolute'}}>
      {LINES.map((line, i) => {
        const start = TANGLE.lineStart + i * TANGLE.lineStep;
        const drawn = interpolate(frame, [start, start + 26], [0, 1], {
          easing: Easing.bezier(0.45, 0, 0.2, 1),
          extrapolateLeft: 'clamp',
          extrapolateRight: 'clamp',
        });
        return (
          <path
            key={line.y}
            d={linePath(line, snap)}
            pathLength={1}
            fill="none"
            stroke="#132022"
            strokeWidth={7 + thick * 45}
            strokeDasharray={drawn >= 1 ? undefined : '1 1'}
            strokeDashoffset={1 - drawn}
            opacity={drawn > 0 ? 1 : 0}
          />
        );
      })}
      {LINES.map((line) => (
        <Fuel key={line.y} d={linePath(line, 1)} width={18} opacity={thick >= 1 ? 1 : 0} />
      ))}
      {thick > 0 && (
        <g style={{scale: interpolate(thick, [0, 1], [1.5, 1]), transformOrigin: `${HUB[0]}px ${HUB[1]}px`, opacity: thick}}>
          <Flange x={HUB[0]} y={HUB[1]} size={190} />
          <Flange x={HUB[0] - 52} y={HUB[1]} size={190} />
        </g>
      )}
    </svg>
  );
};

// 線ごとに違う認証方式。線がまとまるときに消える。
const AuthTags = () => {
  const frame = useCurrentFrame();
  const {fps} = useVideoConfig();

  return (
    <>
      {LINES.map((line, i) => {
        const [x, y] = line.tangle[i % 2 === 0 ? 2 : 5] ?? HUB;
        const shown = spring({
          frame: frame - TANGLE.lineStart - i * TANGLE.lineStep - 14,
          fps,
          config: {damping: 13, stiffness: 190},
        });
        const gone = interpolate(frame, [TANGLE.snap, TANGLE.snap + 7], [1, 0], {
          extrapolateLeft: 'clamp',
          extrapolateRight: 'clamp',
        });
        return (
          <div
            key={line.y}
            style={{
              position: 'absolute',
              left: x,
              top: y,
              translate: '-50% -50%',
              scale: shown * gone,
              padding: '6px 18px 8px',
              borderRadius: 6,
              background: '#DDE3E1',
              border: '4px solid #132022',
              fontSize: 30,
              fontWeight: 700,
              whiteSpace: 'nowrap',
            }}
          >
            {line.auth}
          </div>
        );
      })}
    </>
  );
};

const Ports = () => {
  const frame = useCurrentFrame();
  const {fps} = useVideoConfig();

  return (
    <>
      {LINES.map((line, i) => (
        <div
          key={line.y}
          style={{
            position: 'absolute',
            left: PORT_X,
            top: line.y - 43,
            width: 380,
            height: 86,
            display: 'flex',
            alignItems: 'center',
            paddingLeft: 30,
            boxSizing: 'border-box',
            background: '#132022',
            color: '#F4F7F6',
            borderRadius: 8,
            fontSize: 36,
            fontWeight: 700,
            scale: spring({
              frame: frame - TANGLE.lineStart - i * TANGLE.lineStep + 6,
              fps,
              config: {damping: 16, stiffness: 170},
            }),
            transformOrigin: 'left center',
          }}
        >
          {line.label}
        </div>
      ))}
    </>
  );
};

// 合流点へ寄りながら、そこから黄色があふれて次の画面になる。
const Camera = ({children}: {readonly children: ReactNode}) => {
  const frame = useCurrentFrame();

  return (
    <AbsoluteFill
      style={{
        transformOrigin: `${HUB[0] - 26}px ${HUB[1]}px`,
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
      <circle cx={HUB[0] - 26} cy={HUB[1]} r={radius} fill="#FFC21A" />
    </svg>
  );
};

export const Tangle = () => (
  <AbsoluteFill style={{backgroundColor: '#DDE3E1'}}>
    <Camera>
      <Wires />
      <AuthTags />
      <Ports />
      <Interactive.Div
        name="Agent"
        style={{
          position: 'absolute',
          left: 120,
          top: 540,
          width: 340,
          height: 200,
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'center',
          background: '#132022',
          color: '#F4F7F6',
          borderRadius: 12,
          fontSize: 46,
          fontWeight: 900,
          lineHeight: 1.35,
          textAlign: 'center',
        }}
      >
        AI
        <br />
        エージェント
      </Interactive.Div>
    </Camera>
    <Sequence name="Problem headline" durationInFrames={TANGLE.snap + 2} layout="none">
      <Headline name="Problem" enter="letters">
        つなぐ先は、増える一方。
      </Headline>
    </Sequence>
    <Sequence name="Answer headline" from={TANGLE.snap + 2} layout="none">
      <Headline name="Answer" enter="rise">
        なら、<Mark at={20}>1本</Mark>にまとめよう。
      </Headline>
    </Sequence>
    <Flood />
  </AbsoluteFill>
);
