import {CARD, FLOW, MINT} from '../parts/colors';

// アリス。短い髪と緑のカーディガンが目印。
export const Avatar = ({size}: {readonly size: number}) => (
  <svg width={size} height={size} viewBox="0 0 200 200" style={{display: 'block', borderRadius: '50%', flexShrink: 0}}>
    <rect width={200} height={200} fill={FLOW} />
    <circle cx={100} cy={88} r={92} fill={CARD} opacity={0.22} />
    <path d="M 46 84 C 44 30 74 16 102 16 C 134 16 158 36 154 88 C 153 112 156 124 160 132 C 130 142 70 142 40 132 C 46 120 47 104 46 84 Z" fill="#3A2358" />
    <path d="M 84 116 H 116 V 152 H 84 Z" fill="#F0BD9C" />
    <path d="M 22 200 C 22 162 48 148 82 144 C 92 160 108 160 118 144 C 152 148 178 162 178 200 Z" fill={MINT} />
    <path d="M 82 144 C 92 162 108 162 118 144 L 126 148 L 100 184 L 74 148 Z" fill={CARD} />
    <path d="M 62 76 C 62 112 78 132 100 132 C 122 132 138 112 138 76 C 138 54 122 44 100 44 C 78 44 62 54 62 76 Z" fill="#FFD5B8" />
    <path d="M 58 82 C 58 44 78 34 104 34 C 132 34 144 52 142 82 C 136 68 128 60 118 56 C 104 66 76 68 66 64 C 62 70 60 76 58 82 Z" fill="#3A2358" />
    <circle cx={84} cy={90} r={4.6} fill="#2A1B45" />
    <circle cx={117} cy={90} r={4.6} fill="#2A1B45" />
    <path d="M 90 108 C 95 115 106 115 111 108" fill="none" stroke="#B2544B" strokeWidth={4.4} strokeLinecap="round" />
    <circle cx={75} cy={101} r={7} fill="#FF9C8A" opacity={0.5} />
    <circle cx={126} cy={101} r={7} fill="#FF9C8A" opacity={0.5} />
  </svg>
);
