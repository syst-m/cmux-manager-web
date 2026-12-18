/**
 * SegmentedBar — the stacked categorical bar (disk by volume class, memory
 * by container). Segment fills come from the categorical ramp s1–s4 via
 * nth-child in components.css; widths are the flex-basis of the values.
 */

interface Seg {
  label: string;
  value: number;
}

interface Props {
  segs: Seg[];
  tall?: boolean;
}

export function SegmentedBar({ segs, tall = false }: Props) {
  const total = segs.reduce((s, x) => s + x.value, 0) || 1;
  const cls = tall ? 'segbar-tall' : 'segbar';
  return (
    <div className={tall ? cls : `${cls} dense`} role="img" aria-label={segs.map((s) => `${s.label}: ${s.value}`).join(', ')}>
      {segs.slice(0, 4).map((s) => (
        <i key={s.label} style={{ flex: `${s.value / total} 0 0` }} title={`${s.label}: ${s.value}`} />
      ))}
    </div>
  );
}