import {AbsoluteFill, Easing, interpolate, spring, useCurrentFrame, useVideoConfig} from 'remotion';
import {CARD, EDGE, FLOW, glow, INK, MAIN, MAIN_LIGHT, PANEL, SOFT} from '../parts/colors';
import {Headline} from '../parts/Headline';
import {Stage} from '../parts/Stage';
import {SPEC} from '../parts/timeline';

// README のクイックスタートの設定で起動したゲートウェイが tools/list で返した名前。
const TOOLS = [
  'addpet', 'updatepet', 'getpetbyid', 'deletepet', 'findpetsbystatus', 'findpetsbytags', 'updatepetwithform', 'uploadfile', 'getinventory', 'placeorder',
  'getorderbyid', 'deleteorder', 'createuser', 'createuserswithlistinput', 'getuserbyname', 'updateuser', 'deleteuser', 'loginuser', 'logoutuser',
];
const CODE = ['# config.yaml', 'mcpServers:', '  petstore:', '    description: Petstore API', '    spec: …/openapi.json', '    baseURL: …/api/v3'];
const SPEC_LINE = 4;
const clamp = {extrapolateLeft: 'clamp', extrapolateRight: 'clamp'} as const;

const Editor = () => {
  const frame = useCurrentFrame();
  const {fps} = useVideoConfig();
  const enter = spring({frame: frame - SPEC.panel + 8, fps, config: {damping: 20, stiffness: 90}});
  // 1 フレームに 3 文字ずつ打つ。
  const typed = Math.max(0, (frame - SPEC.panel) * 3);
  // はじめは中央で見せ、ツールが飛び出すときに左へ寄る。
  const aside = interpolate(frame, [SPEC.tools - 16, SPEC.tools + 6], [0, 1], {...clamp, easing: Easing.bezier(0.5, 0, 0.1, 1)});
  const fired = interpolate(frame, [SPEC.tools - 8, SPEC.tools], [0, 1], clamp);
  let before = 0;

  return (
    <div style={{position: 'absolute', left: 110, top: 430, perspective: 1500, translate: `${470 * (1 - aside)}px 0`, scale: 1.14 - 0.14 * aside}}>
      <div
        style={{
          width: 800,
          height: 500,
          boxSizing: 'border-box',
          transform: `translateX(${(1 - enter) * -700}px) rotateY(${mix(70, 20 - frame * 0.03, enter)}deg) rotateX(4deg)`,
          transformOrigin: 'left center',
          borderRadius: 26,
          background: PANEL,
          border: `2px solid ${EDGE}`,
          boxShadow: glow(MAIN, 1, 110),
          padding: '78px 44px 0',
          fontFamily: 'IBM Plex Mono',
          fontWeight: 500,
          fontSize: 36,
          lineHeight: 1.8,
          color: CARD,
          whiteSpace: 'pre',
        }}
      >
        <div style={{position: 'absolute', left: 34, top: 30, display: 'flex', gap: 14}}>
          {[0, 1, 2].map((i) => (
            <div key={i} style={{width: 18, height: 18, borderRadius: 9, background: MAIN_LIGHT, opacity: 0.55}} />
          ))}
        </div>
        {CODE.map((line, i) => {
          const visible = Math.floor(typed - before);
          before += line.length;
          const text = line.slice(0, Math.max(0, visible));
          const [key = '', value] = text.split(/(?<=: )/);
          const hot = i === SPEC_LINE ? fired : 0;
          return (
            <div key={line} style={{height: 65, color: i === 0 ? MAIN_LIGHT : CARD}}>
              {i === 0 ? text : <span style={{color: SOFT}}>{key}</span>}
              {i > 0 && value && (
                <span style={{background: `color-mix(in srgb, ${FLOW} ${hot * 100}%, transparent)`, color: hot > 0.5 ? INK : CARD, boxShadow: glow(FLOW, hot), borderRadius: 10, padding: '4px 12px', margin: '0 -12px'}}>{value}</span>
              )}
            </div>
          );
        })}
      </div>
    </div>
  );
};
const mix = (a: number, b: number, t: number) => a + (b - a) * t;

// ツールを並べる位置。幅は文字数で決まるので、行ごとに左から詰める。
const place = () => {
  const size = (tool: string) => tool.length * 17.4 + 44;
  const spots: {readonly tool: string; readonly x: number; readonly y: number; readonly width: number}[] = [];
  let x = 0;
  let y = 0;
  for (const tool of TOOLS) {
    const width = size(tool);
    if (x + width > 850) {
      x = 0;
      y += 74;
    }
    spots.push({tool, x, y, width});
    x += width + 16;
  }
  return spots;
};
const SPOTS = place();

// 仕様書の行から、ツールが 1 つずつ飛び出す。
const Tools = () => {
  const frame = useCurrentFrame();

  return (
    <>
      {SPOTS.map(({tool, x, y, width}, i) => {
        const at = SPEC.tools + i * SPEC.toolStep;
        const t = interpolate(frame, [at, at + 20], [0, 1], {...clamp, easing: Easing.bezier(0.2, 0.9, 0.25, 1)});
        const landed = interpolate(frame, [at + 12, at + 30], [1, 0], clamp);
        if (t === 0) return null;
        const arc = Math.sin(t * Math.PI) * (i % 2 === 0 ? -190 : 150);
        return (
          <div
            key={tool}
            style={{
              position: 'absolute',
              left: mix(560, 980 + x, t),
              top: mix(740, 430 + y, t) + arc,
              width,
              height: 58,
              boxSizing: 'border-box',
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center',
              borderRadius: 14,
              border: `2px solid color-mix(in srgb, ${FLOW} ${landed * 100}%, ${MAIN_LIGHT})`,
              background: `color-mix(in srgb, ${FLOW} ${landed * 80}%, ${MAIN})`,
              boxShadow: glow(FLOW, landed),
              color: landed > 0.6 ? INK : CARD,
              fontFamily: 'IBM Plex Mono',
              fontWeight: 500,
              fontSize: 29,
              scale: mix(0.3, 1, t) + Math.sin(t * Math.PI) * 0.5,
              rotate: `${(1 - t) * (i % 2 === 0 ? -24 : 24)}deg`,
            }}
          >
            {tool}
          </div>
        );
      })}
    </>
  );
};

const Total = () => {
  const frame = useCurrentFrame();
  const count = Math.min(TOOLS.length, Math.max(0, Math.floor((frame - SPEC.tools - 8) / SPEC.toolStep) + 1));

  return (
    <div style={{position: 'absolute', right: 110, top: 96, display: 'flex', alignItems: 'baseline', gap: 18, color: CARD, fontSize: 46, fontWeight: 900, opacity: interpolate(frame, [SPEC.tools, SPEC.tools + 8], [0, 1], clamp)}}>
      <span style={{fontFamily: 'Barlow', fontWeight: 800, fontSize: 260, lineHeight: 0.9, color: FLOW, textShadow: glow(FLOW, 0.8), fontVariantNumeric: 'tabular-nums'}}>{count}</span>
      ツール
    </div>
  );
};

export const Spec = ({from}: {readonly from: number}) => (
  <AbsoluteFill>
    <Stage from={from} light={[560, 700]}>
      <Headline name="Spec headline" lines={['OpenAPI が、', 'MCP ツールになる。']} accent="MCP ツール" />
      <Editor />
      <Tools />
      <Total />
    </Stage>
  </AbsoluteFill>
);
