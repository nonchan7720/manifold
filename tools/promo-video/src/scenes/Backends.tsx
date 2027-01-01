import {AbsoluteFill, interpolate, spring, useCurrentFrame, useVideoConfig} from 'remotion';
import {Headline} from '../parts/Headline';
import {Flange, Fuel} from '../parts/Pipe';
import {BACKENDS} from '../parts/timeline';

const BACKEND_LIST = [
  {y: 370, color: '#3F7BFF', ink: '#FFFFFF', name: 'MCP サーバー', detail: 'HTTP / stdio'},
  {y: 620, color: '#FF6A2B', ink: '#132022', name: 'REST API', detail: 'OpenAPI 3.x / Swagger 2.x'},
  {y: 870, color: '#14A57C', ink: '#132022', name: 'A2A エージェント', detail: 'スキルがツールになる'},
];

// 幹（x < 480）は 3 本とも同じ形なので、燃料の模様がぴったり重なる。
const branch = (y: number) => `M 0 560 H 480 C 760 560 620 ${y} 900 ${y} H 1180`;

const Cylinders = () => {
  const frame = useCurrentFrame();
  const {fps} = useVideoConfig();

  return (
    <>
      {BACKEND_LIST.map((backend, i) => {
        const t = spring({
          frame: frame - (BACKENDS.arrive[i] ?? 0),
          fps,
          config: {damping: 15, stiffness: 150},
        });
        return (
          <div
            key={backend.name}
            style={{
              position: 'absolute',
              left: 1160,
              top: backend.y - 100,
              width: 640,
              height: 200,
              boxSizing: 'border-box',
              border: '8px solid #132022',
              borderRadius: 14,
              overflow: 'hidden',
              background: '#132022',
            }}
          >
            <div style={{position: 'absolute', inset: 0, background: backend.color, scale: `${t} 1`, transformOrigin: 'left center'}} />
            <div
              style={{
                position: 'absolute',
                left: 40,
                top: 34,
                color: backend.ink,
                opacity: interpolate(t, [0.4, 0.9], [0, 1], {extrapolateLeft: 'clamp', extrapolateRight: 'clamp'}),
              }}
            >
              <div style={{fontSize: 60, fontWeight: 900, lineHeight: 1.15}}>{backend.name}</div>
              <div style={{fontSize: 34, fontWeight: 700, marginTop: 8}}>{backend.detail}</div>
            </div>
          </div>
        );
      })}
    </>
  );
};

export const Backends = () => {
  const frame = useCurrentFrame();

  return (
    <AbsoluteFill style={{backgroundColor: '#DDE3E1'}}>
      <Headline name="Backends headline" enter="letters">
        ぜんぶ、MCP ツールとして使える。
      </Headline>
      <svg width={1920} height={1080} style={{position: 'absolute'}}>
        <clipPath id="branches">
          <rect x={452} y={0} width={1468} height={1080} />
        </clipPath>
        {BACKEND_LIST.map((backend) => (
          <path key={backend.name} d={branch(backend.y)} fill="none" stroke="#132022" strokeWidth={76} />
        ))}
        {BACKEND_LIST.map((backend) => (
          <path key={backend.name} d={branch(backend.y)} fill="none" stroke="#24363A" strokeWidth={44} />
        ))}
        {BACKEND_LIST.map((backend) => (
          <path key={backend.name} d={branch(backend.y)} fill="none" stroke="#33494D" strokeWidth={26} />
        ))}
        <Fuel d="M 0 560 H 452" />
        <g
          clipPath="url(#branches)"
          opacity={interpolate(frame, [20, 32], [0, 1], {extrapolateLeft: 'clamp', extrapolateRight: 'clamp'})}
        >
          {BACKEND_LIST.map((backend) => (
            <Fuel key={backend.name} d={branch(backend.y)} color={backend.color} />
          ))}
        </g>
        <Flange x={400} y={560} size={150} />
        <Flange x={452} y={560} size={150} />
        {BACKEND_LIST.map((backend) => (
          <Flange key={backend.name} x={1110} y={backend.y} />
        ))}
      </svg>
      <Cylinders />
    </AbsoluteFill>
  );
};
