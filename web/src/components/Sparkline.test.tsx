/**
 * Sparkline — the mini chart of stat tiles and machine cards. Hand-emitted
 * SVG over d3-scale, which means every coordinate is arithmetic this file can
 * recompute independently: the path strings are built from the points it was
 * given, and the accent dot must land on the *last* point. The flat-series
 * degenerate case (min === max) and the <2-point case (no trend to draw) are
 * the states that can crash or divide by zero.
 */

import { describe, expect, it } from 'vitest';
import { Sparkline, type SparkPoint } from './Sparkline';
import { render } from '../test/harness';

// Independent recomputation of the scale the component uses: x spans
// [PAD, width-PAD] over the index, y spans [height-PAD, PAD] over the value.
const PAD = 2;
const xAt = (i: number, n: number, width: number): string => (PAD + ((width - 2 * PAD) * i) / (n - 1)).toFixed(1);
const yAt = (v: number, min: number, max: number, height: number): string =>
  (PAD + ((height - 2 * PAD) * (max - v)) / (max - min)).toFixed(1);

const path = (values: number[], from: number, to: number, min: number, max: number, width: number, height: number): string =>
  values
    .slice(from, to + 1)
    .map((v, i) => `${i === 0 ? 'M' : 'L'}${xAt(from + i, values.length, width)},${yAt(v, min, max, height)}`)
    .join('');

const pts = (...values: number[]): SparkPoint[] => values.map((value, i) => ({ ts: `t${i}`, value }));

describe('Sparkline', () => {
  it('less than two points: an empty svg, no paths and no lying dot', () => {
    for (const points of [[], pts(5)] as SparkPoint[][]) {
      const { container } = render(<Sparkline points={points} />);
      const svg = container.querySelector('svg')!;
      expect(svg.querySelectorAll('path')).toHaveLength(0);
      expect(svg.querySelectorAll('circle')).toHaveLength(0);
      expect(svg.getAttribute('viewBox')).toBeNull();
      expect(svg.getAttribute('class')).toBe('spark');
    }
  });

  it('the hist and cur paths plot exactly the values they were given', () => {
    // [0, 10, 20, 30]: hist covers 0..2, cur covers 2..3 (cut = 4·0.75).
    const values = [0, 10, 20, 30];
    const { container } = render(<Sparkline points={pts(...values)} />);
    const hist = container.querySelector('path.hist')!;
    const cur = container.querySelector('path.cur')!;
    expect(hist.getAttribute('d')).toBe(path(values, 0, 2, 0, 30, 120, 28));
    expect(cur.getAttribute('d')).toBe(path(values, 2, 3, 0, 30, 120, 28));
    // The literal strings, so the computation above cannot be a tautology:
    expect(hist.getAttribute('d')).toBe('M2.0,26.0L40.7,18.0L79.3,10.0');
    expect(cur.getAttribute('d')).toBe('M79.3,10.0L118.0,2.0');
  });

  it('the accent dot lands on the last point — top of the chart for a rising series', () => {
    const rising = render(<Sparkline points={pts(0, 10, 20, 30)} />);
    const dot = rising.container.querySelector('circle')!;
    expect(dot.getAttribute('cx')).toBe('118'); // x(3): the right edge
    expect(dot.getAttribute('cy')).toBe('2'); // y(30 = max): the top

    const falling = render(<Sparkline points={pts(30, 20, 10, 0)} />);
    const dot2 = falling.container.querySelector('circle')!;
    expect(dot2.getAttribute('cx')).toBe('118');
    expect(dot2.getAttribute('cy')).toBe('26'); // y(0 = min): the bottom
  });

  it('curFrac moves the hist/cur cut', () => {
    const values = [0, 10, 20, 30];
    const { container } = render(<Sparkline points={pts(...values)} curFrac={0.5} />);
    // cut = floor(4·0.5) = 2: hist 0..1, cur 1..3.
    expect(container.querySelector('path.hist')?.getAttribute('d')).toBe(path(values, 0, 1, 0, 30, 120, 28));
    expect(container.querySelector('path.cur')?.getAttribute('d')).toBe(path(values, 1, 3, 0, 30, 120, 28));
  });

  it('a flat series pads min/max instead of dividing by zero', () => {
    const values = [5, 5, 5, 5];
    const { container } = render(<Sparkline points={pts(...values)} />);
    // min/max padded to 4/6, so every plotted y is the midpoint: 14.
    const expected = 'M2.0,14.0L40.7,14.0L79.3,14.0';
    expect(container.querySelector('path.hist')?.getAttribute('d')).toBe(expected);
    expect(container.querySelector('circle')?.getAttribute('cy')).toBe('14');
  });

  it('width/height/className are the props they claim to be', () => {
    const { container } = render(<Sparkline points={pts(0, 5)} width={200} height={60} className="spark-wide" />);
    const svg = container.querySelector('svg')!;
    expect(svg.getAttribute('viewBox')).toBe('0 0 200 60');
    expect(svg.getAttribute('class')).toBe('spark-wide');
    // x(1) with width 200: the dot sits on the right edge.
    expect(svg.querySelector('circle')?.getAttribute('cx')).toBe('198');
  });

  it('a two-point series draws both paths as a single stroke each', () => {
    const { container } = render(<Sparkline points={pts(1, 4)} />);
    // cut = max(1, floor(2·0.75)) = 1 → hist is just point 0; y(1) is the
    // bottom and y(4) the top of the [1,4] domain.
    expect(container.querySelector('path.hist')?.getAttribute('d')).toBe('M2.0,26.0');
    expect(container.querySelector('path.cur')?.getAttribute('d')).toBe('M2.0,26.0L118.0,2.0');
  });
});