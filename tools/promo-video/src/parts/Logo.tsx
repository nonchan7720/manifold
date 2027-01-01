// 名前の前に、1 本の入口が 3 本に分かれる吸気マニフォールドの形を置く。
export const Logo = ({fontSize}: {readonly fontSize: number}) => (
  <div
    style={{
      display: 'flex',
      alignItems: 'center',
      gap: '0.17em',
      fontFamily: 'Barlow',
      fontWeight: 800,
      fontSize,
      lineHeight: 1,
      letterSpacing: '-0.035em',
    }}
  >
    <svg width="0.76em" height="0.76em" viewBox="0 0 120 120" fill="none" stroke="#132022" strokeWidth={17}>
      <path d="M 0 60 H 120" />
      <path d="M 34 60 C 66 60 58 18 92 18 H 120" />
      <path d="M 34 60 C 66 60 58 102 92 102 H 120" />
      <path d="M 24 36 V 84" strokeWidth={13} />
    </svg>
    Manifold
  </div>
);
