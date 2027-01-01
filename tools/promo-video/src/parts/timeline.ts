// 動画と音（scripts/generate-effects.ts）が共有するタイミング。単位はフレーム（30fps）。
// 配管を流れる燃料の模様は 20 フレームで 1 周期なので、シーンの開始は 20 の倍数にする
// （ずれると、カメラが次のシーンへ移るときに流れが途切れて見える）。
export const FPS = 30;
export const TRANSITION = 20;

// 前のシーンの終わりから順に並べる。転換（TRANSITION）の間は、前後のシーンが重なる。
let end = 0;
const scene = (duration: number, overlap: number = TRANSITION) => {
  const from = end - overlap;
  end = from + duration;
  return {from, duration};
};

export const SCENES = {
  tangle: scene(240, 0),
  title: scene(100, 0), // 直前の Tangle が青で埋まるので、転換を挟まずにつなぐ
  spec: scene(220),
  scopes: scene(240),
  gates: scene(260),
  backends: scene(200),
  filter: scene(200),
  compare: scene(380),
  outro: scene(160),
};
export const TOTAL = end;

// 以下は、そのシーンの先頭からのフレーム。
export const TANGLE = {lineStart: 14, lineStep: 15, snap: 130, flood: 200};
export const SPEC = {panel: 24, tools: 84, toolStep: 4};
export const SCOPES = {cards: 20, servers: 64, serverStep: 10, tools: 112};
export const GATES = {drop: [30, 42, 54], allowed: 74, denied: 128, blocked: 168};
export const BACKENDS = {arrive: [34, 46, 58]};
export const FILTER = {full: 24, valve: 60, slim: 96};
// 行は 1 拍おき（30 フレーム）にドレミファソと上がり、sweep からラ・シ、done で高いドに着く。
export const COMPARE = {row: 40, rowStep: 30, sweep: 190, done: 220};
