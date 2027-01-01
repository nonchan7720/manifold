import {AbsoluteFill, Easing, Interactive, interpolate, spring, useCurrentFrame, useVideoConfig} from 'remotion';
import {Headline} from '../parts/Headline';
import {Flange, Fuel, PipeBody} from '../parts/Pipe';
import {SPEC} from '../parts/timeline';
import {CARD, FLOW, MAIN, MUTED, PAPER, SHADOW} from '../parts/colors';

// README のクイックスタートの設定で起動したゲートウェイが tools/list で返した名前。
const TOOLS = [
  'addpet', 'updatepet', 'getpetbyid', 'deletepet',
  'findpetsbystatus', 'findpetsbytags', 'updatepetwithform', 'uploadfile',
  'getinventory', 'placeorder', 'getorderbyid', 'deleteorder',
  'createuser', 'createuserswithlistinput', 'getuserbyname', 'updateuser',
  'deleteuser', 'loginuser', 'logoutuser',
];

const ToolList = () => {
  const frame = useCurrentFrame();
  const {fps} = useVideoConfig();

  return (
    <div
      style={{
        position: 'absolute',
        left: 1010,
        top: 300,
        width: 800,
        display: 'flex',
        flexWrap: 'wrap',
        alignContent: 'flex-start',
        gap: 12,
      }}
    >
      {TOOLS.map((tool, i) => {
        const t = spring({
          frame: frame - SPEC.tools - i * SPEC.toolStep,
          fps,
          config: {damping: 15, stiffness: 170},
        });
        return (
          <div
            key={tool}
            style={{
              padding: '8px 16px 10px',
              borderRadius: 12,
              background: MAIN,
              color: CARD,
              fontFamily: 'IBM Plex Mono',
              fontWeight: 500,
              fontSize: 28,
              lineHeight: 1.2,
              opacity: Math.min(1, t * 2),
              translate: `0px ${(1 - t) * 240}px`,
            }}
          >
            {tool}
          </div>
        );
      })}
    </div>
  );
};

const PIPE = 'M 0 900 H 1920';

const Pipework = () => {
  const frame = useCurrentFrame();
  const drop = interpolate(frame, [SPEC.panel, SPEC.panel + 20], [0, 1], {
    easing: Easing.bezier(0.16, 1, 0.3, 1),
    extrapolateLeft: 'clamp',
    extrapolateRight: 'clamp',
  });

  return (
    <svg width={1920} height={1080} style={{position: 'absolute'}}>
      <PipeBody d={`M 515 ${900 - 180 * drop} V 900`} width={60} />
      <PipeBody d={PIPE} />
      <Fuel d={PIPE} />
      <Fuel d="M 515 700 V 872" width={18} opacity={drop >= 1 ? 1 : 0} />
      <Flange x={400} y={900} />
      <Flange x={630} y={900} />
      <Flange x={1560} y={900} />
    </svg>
  );
};

export const Spec = () => {
  const frame = useCurrentFrame();

  return (
    <AbsoluteFill style={{backgroundColor: PAPER}}>
      <Headline name="Spec headline" enter="wipe">
        OpenAPI が、MCP ツールになる。
      </Headline>
      <Pipework />
      <ToolList />
      <Interactive.Div
        name="Config"
        style={{
          position: 'absolute',
          left: 120,
          top: 300,
          width: 790,
          height: 430,
          boxSizing: 'border-box',
          padding: '34px 42px',
          borderRadius: 24,
          background: CARD,
          boxShadow: SHADOW,
          fontFamily: 'IBM Plex Mono',
          fontWeight: 500,
          fontSize: 32,
          lineHeight: 1.62,
          whiteSpace: 'pre',
          opacity: interpolate(frame, [SPEC.panel - 6, SPEC.panel + 2], [0, 1], {
            extrapolateLeft: 'clamp',
            extrapolateRight: 'clamp',
          }),
          translate: interpolate(frame, [SPEC.panel - 6, SPEC.panel + 18], ['0px -70px', '0px 0px'], {
            easing: Easing.bezier(0.16, 1, 0.3, 1),
            extrapolateLeft: 'clamp',
            extrapolateRight: 'clamp',
          }),
        }}
      >
        <span style={{color: MUTED}}># config.yaml</span>
        {'\nmcpServers:\n  petstore:\n    description: Petstore API\n    spec: '}
        <span style={{background: FLOW}}>…/openapi.json</span>
        {'\n    baseURL: …/api/v3'}
      </Interactive.Div>
    </AbsoluteFill>
  );
};
