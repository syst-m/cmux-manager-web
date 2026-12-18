/**
 * Sparkline — the mini chart of the stat tiles and machine cards. The older
 * part of the window draws as `path.hist` (ink-3), the recent window as
 * `path.cur` (accent), and the latest point gets the accent dot. Scales are
 * d3-scale per the fixed Q6 stack; the SVG itself is hand-emitted so the
 * chart chrome stays inside components.css.
 */

import { useMemo } from 'react';
import { scaleLinear } from 'd3-scale';

export interface SparkPoint {
  ts: string;
  value: number;
}

interface Props {
  points: SparkPoint[];
  /** Fraction of the window (from the right) considered "current" — drawn in accent. */
  curFrac?: number;
  width?: number;
  height?: number;
  className?: string;
}

const PAD = 2;

export function Sparkline({ points, curFrac = 0.25, width = 120, height = 28, className }: Props) {
  const { histPath, curPath, lastX, lastY } = useMemo(() => {
    if (points.length < 2) return { histPath: '', curPath: '', lastX: 0, lastY: 0 };
    const x = scaleLinear()
      .domain([0, points.length - 1])
      .range([PAD, width - PAD]);
    let min = Infinity;
    let max = -Infinity;
    for (const p of points) {
      if (p.value < min) min = p.value;
      if (p.value > max) max = p.value;
    }
    if (min === max) {
      min -= 1;
      max += 1;
    }
    const y = scaleLinear().domain([min, max]).range([height - PAD, PAD]);
    const cut = Math.max(1, Math.floor(points.length * (1 - curFrac)));
    const toPath = (from: number, to: number) =>
      points
        .slice(from, to + 1)
        .map((p, i) => `${i === 0 ? 'M' : 'L'}${x(from + i).toFixed(1)},${y(p.value).toFixed(1)}`)
        .join('');
    const last = points[points.length - 1];
    return { histPath: toPath(0, cut - 1), curPath: toPath(cut - 1, points.length - 1), lastX: x(points.length - 1), lastY: y(last.value) };
  }, [points, curFrac, width, height]);

  if (points.length < 2) {
    return <svg className={className ?? 'spark'} width={width} height={height} aria-hidden="true" />;
  }

  return (
    <svg
      className={className ?? 'spark'}
      viewBox={`0 0 ${width} ${height}`}
      preserveAspectRatio="none"
      role="img"
      aria-label="Trend"
    >
      <path className="hist" d={histPath} />
      <path className="cur" d={curPath} />
      <circle cx={lastX} cy={lastY} r={2.5} />
    </svg>
  );
}