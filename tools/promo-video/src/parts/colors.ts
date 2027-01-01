// 動画で使う色。シーンに直接 16 進で書かず、ここから使う。
export const NIGHT = '#060A20'; // 地（奥）
export const NIGHT_UP = '#101B52'; // 地（手前）
export const CARD = '#FFFFFF'; // 文字
export const INK = '#111A42'; // 明るい色の上に載せる文字
export const MAIN = '#3457FF'; // 主役の色。上に載せる文字は白
export const MAIN_DEEP = '#2D4EF6'; // MAIN の上に敷く模様
export const MAIN_LIGHT = '#8FA6FF';
export const FLOW = '#6BE4FF'; // 流れるもの・許可。上に載せる文字は INK
export const CORAL = '#FF7D61';
export const MINT = '#2BD4A4';
export const STOP = '#FF4560'; // 拒否
export const SOFT = '#C2CBEF'; // 補足の文字
export const PANEL = 'rgba(22, 34, 92, 0.82)'; // 暗い地に浮かべる板
export const EDGE = 'rgba(143, 166, 255, 0.34)'; // 板の縁と罫線

// 発光。strength は 0〜1。
export const glow = (color: string, strength: number, size = 60) =>
  `0 0 ${size * strength}px color-mix(in srgb, ${color} ${Math.round(70 * strength)}%, transparent)`;
