/**
 * StatTile — label · value · delta · sparkline (design.md §6). Delta tones:
 * green when the direction is good for the metric, warn/crit by magnitude.
 * `tone-drift` marks the tile whose underlying resource drifted.
 */

import { compactDelta } from '../lib/format';
import { Sparkline, type SparkPoint } from './Sparkline';

export type StatTone = 'up-good' | 'warn' | 'crit' | 'flat';

interface Props {
  label: string;
  value: string;
  /** Numeric delta for the 24h comparison; render + tone from the metric's polarity. */
  delta?: number;
  deltaGoodDirection?: 'up' | 'down';
  spark?: SparkPoint[];
  /** Static tone overrides the tile (e.g. the drifted-count tile). */
  tone?: 'warning' | 'drift';
}

function deltaClass(delta: number, good: 'up' | 'down'): StatTone {
  if (delta === 0) return 'flat';
  const improving = good === 'up' ? delta > 0 : delta < 0;
  const big = Math.abs(delta) > 25;
  if (improving) return 'up-good';
  return big ? 'crit' : 'warn';
}

export function StatTile({ label, value, delta, deltaGoodDirection = 'up', spark, tone }: Props) {
  return (
    <div className={tone ? `stat tone-${tone}` : 'stat'}>
      <span className="label">{label}</span>
      <span className="value">{value}</span>
      {delta !== undefined && (
        <span className={`delta delta-${deltaClass(delta, deltaGoodDirection)}`}>{compactDelta(delta)}</span>
      )}
      {spark && <Sparkline points={spark} />}
    </div>
  );
}