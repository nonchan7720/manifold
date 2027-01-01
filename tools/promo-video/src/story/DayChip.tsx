import {Easing, interpolate, useCurrentFrame} from 'remotion';
import {CARD, FLOW, NIGHT} from '../parts/colors';

// 左上の曜日と時刻。turnAt を渡すと、その時点でめくれて現れる。
export const DayChip = ({day, time, turnAt = 6, color = FLOW}: {readonly day: string; readonly time?: string; readonly turnAt?: number; readonly color?: string}) => {
  const frame = useCurrentFrame();
  const t = interpolate(frame, [turnAt, turnAt + 12], [0, 1], {extrapolateLeft: 'clamp', extrapolateRight: 'clamp', easing: Easing.bezier(0.16, 1, 0.3, 1)});

  return (
    <div
      style={{
        position: 'absolute',
        left: 110,
        top: 84,
        display: 'flex',
        alignItems: 'baseline',
        gap: 30,
        paddingLeft: 30,
        borderLeft: `10px solid ${color}`,
        color: CARD,
        fontWeight: 900,
        fontSize: 92,
        lineHeight: 1.15,
        textShadow: `0 4px 36px ${NIGHT}, 0 0 90px ${NIGHT}`,
        opacity: t,
        translate: `${(1 - t) * -50}px 0`,
      }}
    >
      {day}
      {time && <span style={{fontFamily: 'Barlow', fontWeight: 800, fontSize: 104, fontVariantNumeric: 'tabular-nums'}}>{time}</span>}
    </div>
  );
};
