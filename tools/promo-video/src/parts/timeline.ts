// 動画と音（scripts/generate-audio.ts）が共有するタイミング。単位はフレーム（30fps）。
// 配管を流れる燃料の模様は 20 フレームで 1 周期なので、シーンの開始は 20 の倍数にする
// （ずれると、カメラが次のシーンへ移るときに流れが途切れて見える）。
export const FPS = 30;
export const TRANSITION = 20;
export const TOTAL = 1280;

export const SCENES = {
  tangle: {from: 0, duration: 240},
  title: {from: 240, duration: 100},
  spec: {from: 320, duration: 220},
  gates: {from: 520, duration: 260},
  backends: {from: 760, duration: 200},
  filter: {from: 940, duration: 200},
  outro: {from: 1120, duration: 160},
} as const;

// 以下は、そのシーンの先頭からのフレーム。
export const TANGLE = {lineStart: 14, lineStep: 15, snap: 130, flood: 200};
export const SPEC = {panel: 24, tools: 84, toolStep: 4};
export const GATES = {drop: [30, 42, 54], allowed: 74, denied: 128, blocked: 168};
export const BACKENDS = {arrive: [34, 46, 58]};
export const FILTER = {full: 24, valve: 60, slim: 96};
