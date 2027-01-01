import {Easing, interpolate, spring, useCurrentFrame, useVideoConfig} from 'remotion';
import {Beam} from '../parts/Beam';
import {CARD, EDGE, FLOW, glow, INK, MAIN, MAIN_LIGHT, PANEL, SOFT, STOP} from '../parts/colors';
import {FadeIn} from '../parts/FadeIn';
import {Headline} from '../parts/Headline';
import {Stage} from '../parts/Stage';
import {ALICE, CI} from './timeline';

const clamp = {extrapolateLeft: 'clamp', extrapolateRight: 'clamp'} as const;
const GATE_X = 1010;
const LINES = ['paths:', '  /pet/{petId}:', '    get:', '      operationId: getPetById'];

// 接続先の API の仕様から操作が消えたとき、本番へ届く前に CI で止める。
export const Ci = () => {
  const frame = useCurrentFrame();
  const {fps} = useVideoConfig();
  const broken = interpolate(frame, [CI.change, CI.change + 12], [0, 1], clamp);
  const blocked = frame >= CI.blocked;
  const shut = spring({frame: frame - CI.blocked + 5, fps, config: {damping: 13, stiffness: 230}});
  // 仕様の変更が CI へ進み、ぶつかって少し戻る。
  const ride = interpolate(frame, [CI.change + 18, CI.blocked, CI.blocked + 12], [0, 130, 96], {...clamp, easing: Easing.inOut(Easing.quad)});
  const jolt = blocked ? interpolate(frame, [CI.blocked, CI.blocked + 12], [1, 0], clamp) : 0;

  return (
    <Stage from={ALICE.ci.from} light={[GATE_X, 560]} tint={jolt > 0.3 ? STOP : MAIN} push={0.04}>
      <Headline name="CI headline" lines={['壊れる変更は、CI で止まる。']} accent="CI で止まる" style={{top: 56, fontSize: 104}} />
      <div style={{position: 'absolute', inset: 0, translate: `${Math.sin(frame * 2.4) * 16 * jolt}px 0`}}>
        <svg width={1920} height={1080} style={{position: 'absolute'}}>
          <Beam d={`M 0 580 H ${GATE_X - 60}`} width={7} color={blocked ? STOP : FLOW} speed={blocked ? 0 : 14} opacity={0.6} />
          <Beam d="M 1100 580 H 1920" width={7} opacity={0.8} />
        </svg>
        <div style={{position: 'absolute', left: 110 + ride, top: 340, width: 650, height: 480, boxSizing: 'border-box', padding: '26px 38px', borderRadius: 30, background: PANEL, backdropFilter: 'blur(6px)', border: `3px solid color-mix(in srgb, ${STOP} ${broken * 100}%, ${EDGE})`, boxShadow: glow(STOP, broken * 0.8, 110)}}>
          <div style={{color: CARD, fontSize: 40, fontWeight: 900, marginBottom: 14}}>接続先の API の仕様</div>
          {LINES.map((line, i) => (
            <div key={line} style={{fontFamily: 'IBM Plex Mono', fontWeight: 500, fontSize: 31, lineHeight: 1.9, whiteSpace: 'pre', color: i > 0 ? `color-mix(in srgb, ${STOP} ${broken * 100}%, ${SOFT})` : SOFT, background: i > 0 ? `rgba(255, 69, 96, ${0.16 * broken})` : undefined, textDecoration: i > 0 && broken > 0.6 ? 'line-through' : undefined}}>
              {i > 0 && broken > 0.3 ? `-${line.slice(1)}` : line}
            </div>
          ))}
          <div style={{position: 'absolute', right: 30, bottom: 26, padding: '8px 30px 14px', borderRadius: 999, background: STOP, color: CARD, fontSize: 36, fontWeight: 900, scale: spring({frame: frame - CI.change - 8, fps, config: {damping: 12, stiffness: 190}})}}>操作が消えた</div>
        </div>
        {/* CI の門 */}
        <div style={{position: 'absolute', left: GATE_X - 70, top: 290, width: 140, height: 580, boxSizing: 'border-box', borderRadius: 40, border: `12px solid ${blocked ? STOP : MAIN_LIGHT}`, boxShadow: `${glow(blocked ? STOP : MAIN, 1, 110)}, inset ${glow(blocked ? STOP : MAIN, 0.8, 70)}`, overflow: 'hidden'}}>
          <div style={{position: 'absolute', inset: 0, translate: `0 ${(1 - Math.min(1, shut)) * -100}%`, background: `repeating-linear-gradient(0deg, ${STOP} 0 6px, rgba(255, 69, 96, 0.35) 6px 26px)`}} />
        </div>
        <div style={{position: 'absolute', left: GATE_X, top: 222, translate: '-50% 0', color: CARD, fontFamily: 'Barlow', fontWeight: 800, fontSize: 58, lineHeight: 1}}>CI</div>
        <div style={{position: 'absolute', left: GATE_X, top: 548, translate: '-50% 0', padding: '8px 30px 14px', borderRadius: 999, background: STOP, color: CARD, fontSize: 44, fontWeight: 900, whiteSpace: 'nowrap', boxShadow: glow(STOP, 1, 90), scale: blocked ? shut : 0}}>停止</div>
        {/* 本番 */}
        <div style={{position: 'absolute', left: 1210, top: 380, width: 600, height: 400, boxSizing: 'border-box', padding: '28px 40px', borderRadius: 30, background: PANEL, border: `3px solid ${FLOW}`, boxShadow: glow(FLOW, 0.5 + 0.4 * jolt, 110)}}>
          <div style={{color: CARD, fontSize: 40, fontWeight: 900}}>本番の MCP ツール</div>
          {['getpetbyid', 'findpetsbystatus'].map((tool) => (
            <div key={tool} style={{marginTop: 20, width: 'fit-content', padding: '8px 26px 13px', borderRadius: 16, background: MAIN, border: `2px solid ${MAIN_LIGHT}`, color: CARD, fontFamily: 'IBM Plex Mono', fontWeight: 500, fontSize: 36}}>{tool}</div>
          ))}
          <div style={{position: 'absolute', right: 30, bottom: 26, padding: '8px 30px 14px', borderRadius: 999, background: FLOW, color: INK, fontSize: 36, fontWeight: 900, scale: spring({frame: frame - CI.blocked - 14, fps, config: {damping: 12, stiffness: 190}})}}>そのまま動く</div>
        </div>
      </div>
      <FadeIn name="Files" at={CI.blocked + 30} style={{right: 110, top: 880, color: SOFT, fontSize: 34, fontWeight: 700}}>
        ファイルは、S3 のリンクで受け渡しもできます
      </FadeIn>
    </Stage>
  );
};
