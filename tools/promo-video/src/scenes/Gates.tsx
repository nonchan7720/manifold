import {AbsoluteFill, Easing, Interactive, interpolate, spring, useCurrentFrame, useVideoConfig} from 'remotion';
import {Headline} from '../parts/Headline';
import {Fuel, PipeBody} from '../parts/Pipe';
import {GATES} from '../parts/timeline';
import {CARD, FLOW, INK, PAPER, SOFT, STOP, STOP_LIGHT} from '../parts/colors';

const PIPE = 'M 0 900 H 60 C 260 900 180 560 400 560 H 1920';
const PIPE_Y = 560;

// 判定の順番はゲートウェイと同じ（認証 → authz → guardrail）。
const GATE_LIST = [
  {x: 600, name: '認証', detail: 'OAuth 2.1 / JWT'},
  {x: 1110, name: 'ツール認可', detail: '外部で判定'},
  {x: 1600, name: 'ガードレール', detail: '引数と結果を検査'},
];

const GateBlocks = () => {
  const frame = useCurrentFrame();
  const {fps} = useVideoConfig();
  // 拒否した瞬間に、ツール認可のゲートだけ閉まる。
  const shut = interpolate(frame, [GATES.blocked - 6, GATES.blocked], [0, 1], {
    extrapolateLeft: 'clamp',
    extrapolateRight: 'clamp',
  });

  return (
    <>
      {GATE_LIST.map((gate, i) => {
        const t = spring({
          frame: frame - (GATES.drop[i] ?? 0) + 8,
          fps,
          config: {damping: 17, stiffness: 190},
        });
        return (
          <div
            key={gate.name}
            style={{
              position: 'absolute',
              left: gate.x - 135,
              top: 330,
              width: 270,
              height: 340,
              translate: `0px ${(1 - t) * -760}px`,
              textAlign: 'center',
            }}
          >
            {i === 1 && <div style={{position: 'absolute', left: 28, right: 28, top: 142, height: 176 * shut, background: STOP}} />}
            <div
              style={{
                height: 142,
                boxSizing: 'border-box',
                paddingTop: 20,
                background: INK,
                color: PAPER,
                borderRadius: '24px 24px 0 0',
              }}
            >
              <div style={{fontSize: 42, fontWeight: 900, lineHeight: 1.2}}>{gate.name}</div>
              <div style={{fontSize: 30, fontWeight: 700, color: FLOW, marginTop: 6}}>{gate.detail}</div>
            </div>
            <div style={{position: 'absolute', left: 0, top: 142, width: 28, height: 176, background: INK}} />
            <div style={{position: 'absolute', right: 0, top: 142, width: 28, height: 176, background: INK}} />
            <div style={{position: 'absolute', left: 0, right: 0, top: 318, height: 34, background: INK, borderRadius: '0 0 24px 24px'}} />
          </div>
        );
      })}
    </>
  );
};

// 配管の上を進む tools/call。denied は 2 つめのゲートで止まる。
const Call = ({tool, start, stop}: {readonly tool: string; readonly start: number; readonly stop?: boolean}) => {
  const frame = useCurrentFrame();
  const end = stop ? 850 : 2160;
  const arrive = start + (stop ? GATES.blocked - GATES.denied : 74);
  const x = interpolate(frame, [start, arrive], [150, end], {
    easing: stop ? Easing.bezier(0.3, 0, 0.7, 1) : Easing.linear,
    extrapolateLeft: 'clamp',
    extrapolateRight: 'clamp',
  });
  // 配管の登り坂（x 60〜400）に沿わせる。
  const y = interpolate(x, [150, 330], [800, PIPE_Y], {
    easing: Easing.bezier(0.3, 0, 0.3, 1),
    extrapolateLeft: 'clamp',
    extrapolateRight: 'clamp',
  });
  const hit = stop && frame >= arrive;

  return (
    <div
      style={{
        position: 'absolute',
        left: x,
        top: y,
        translate: '-50% -50%',
        padding: '10px 22px 13px',
        borderRadius: 999,
        background: hit ? STOP : FLOW,
        color: hit ? CARD : INK,
        border: `5px solid ${INK}`,
        fontFamily: 'IBM Plex Mono',
        fontWeight: 500,
        fontSize: 32,
        whiteSpace: 'nowrap',
        opacity: interpolate(frame, [start, start + 6], [0, 1], {
          extrapolateLeft: 'clamp',
          extrapolateRight: 'clamp',
        }),
      }}
    >
      {tool}
    </div>
  );
};

const LogLine = ({at, tool, outcome, color}: {
  readonly at: number;
  readonly tool: string;
  readonly outcome: string;
  readonly color: string;
}) => {
  const frame = useCurrentFrame();

  return (
    <div
      style={{
        opacity: interpolate(frame, [at, at + 5], [0, 1], {
          extrapolateLeft: 'clamp',
          extrapolateRight: 'clamp',
        }),
      }}
    >
      {`{"event":"tool_call","tool":"${tool}",`}
      <span style={{color}}>{`"outcome":"${outcome}"`}</span>
      {'}'}
    </div>
  );
};

export const Gates = () => {
  const frame = useCurrentFrame();

  return (
    <AbsoluteFill style={{backgroundColor: PAPER}}>
      <Headline name="Gates headline" enter="rise">
        通していい呼び出しだけを、通す。
      </Headline>
      <svg width={1920} height={1080} style={{position: 'absolute'}}>
        <PipeBody d={PIPE} />
        <Fuel d={PIPE} pathLength={1920} />
      </svg>
      <Call tool="findpetsbystatus" start={GATES.allowed} />
      <Call tool="deletepet" start={GATES.denied} stop />
      <GateBlocks />
      <Interactive.Div
        name="Audit log"
        style={{
          position: 'absolute',
          left: 400,
          top: 770,
          width: 1400,
          height: 226,
          boxSizing: 'border-box',
          padding: '22px 34px',
          borderRadius: 24,
          background: INK,
          color: SOFT,
          fontFamily: 'IBM Plex Mono',
          fontWeight: 500,
          fontSize: 31,
          lineHeight: 1.75,
          whiteSpace: 'nowrap',
          opacity: interpolate(frame, [64, 76], [0, 1], {
            extrapolateLeft: 'clamp',
            extrapolateRight: 'clamp',
          }),
        }}
      >
        <div style={{fontFamily: 'Zen Kaku Gothic New', fontWeight: 900, fontSize: 36, lineHeight: 1.5, color: PAPER}}>
          監査ログ
        </div>
        <LogLine at={GATES.allowed + 64} tool="findpetsbystatus" outcome="success" color={FLOW} />
        <LogLine at={GATES.blocked + 6} tool="deletepet" outcome="denied" color={STOP_LIGHT} />
      </Interactive.Div>
    </AbsoluteFill>
  );
};
