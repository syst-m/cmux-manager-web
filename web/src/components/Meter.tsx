/**
 * Meter — the resource bar of the machine detail page. Tone ladder from the
 * status palette: ok under 70%, warn to 90%, crit above; `accent` pins the
 * bar to the violet ramp when the row is informational rather than a limit.
 */

import type { ReactNode } from 'react';

export type MeterTone = 'ok' | 'warn' | 'crit' | 'accent';

interface Props {
  /** 0..1 fraction of the limit consumed. */
  value: number;
  tone?: MeterTone;
}

export function Meter({ value, tone }: Props) {
  const pct = Math.max(0, Math.min(1, value)) * 100;
  const auto: MeterTone = pct < 70 ? 'ok' : pct < 90 ? 'warn' : 'crit';
  const t = tone ?? auto;
  return (
    <span className={`meter ${t}`} role="meter" aria-valuenow={Math.round(pct)} aria-valuemin={0} aria-valuemax={100}>
      <i style={{ width: `${pct}%` }} />
    </span>
  );
}

interface RowProps {
  label: string;
  value: string;
  children: ReactNode;
}

export function MeterRow({ label, value, children }: RowProps) {
  return (
    <div className="meter-row">
      <span className="k">{label}</span>
      {children}
      <span className="v">{value}</span>
    </div>
  );
}