/**
 * SegmentedBar — the stacked categorical bar (disk by volume class, memory by
 * container). Each segment's width is the flex-basis of its share of the
 * total, so the substantive assertion is arithmetic: a segment holding half
 * the data must get flex 0.5, not whatever `nth-child` decorations suggest.
 * The bar also truncates to four segments and must survive the zero-sum
 * (empty volumes) case without dividing by zero.
 */

import { describe, expect, it } from 'vitest';
import { SegmentedBar } from './SegmentedBar';
import { render } from '../test/harness';

const segs = (container: HTMLElement) => [...container.querySelectorAll('i')];
const flexOf = (el: Element): number => parseFloat((el as HTMLElement).style.flex);

describe('SegmentedBar', () => {
  it('each segment’s flex-basis is its share of the total', () => {
    const { container } = render(<SegmentedBar segs={[{ label: 'a', value: 50 }, { label: 'b', value: 30 }, { label: 'c', value: 20 }]} />);
    expect(segs(container).map(flexOf)).toEqual([0.5, 0.3, 0.2]);
  });

  it('scales proportionally, not by index', () => {
    const { container } = render(<SegmentedBar segs={[{ label: 'a', value: 1 }, { label: 'b', value: 1 }, { label: 'c', value: 2 }]} />);
    expect(segs(container).map(flexOf)).toEqual([0.25, 0.25, 0.5]);
  });

  it('a zero total does not produce NaN widths', () => {
    // Empty volumes: total falls back to 1, so every flex is 0 — degenerate
    // but finite. `parseFloat('NaN 0 0')` is NaN; this pins the guard.
    const { container } = render(<SegmentedBar segs={[{ label: 'a', value: 0 }, { label: 'b', value: 0 }]} />);
    const fills = segs(container);
    expect(fills).toHaveLength(2);
    expect(fills.map(flexOf).every((f) => Number.isFinite(f))).toBe(true);
    expect(fills.map(flexOf)).toEqual([0, 0]);
  });

  it('truncates to four segments and titles each one with its value', () => {
    const { container } = render(
      <SegmentedBar
        segs={[
          { label: 'a', value: 10 },
          { label: 'b', value: 10 },
          { label: 'c', value: 10 },
          { label: 'd', value: 10 },
          { label: 'e', value: 10 },
        ]}
      />,
    );
    expect(segs(container)).toHaveLength(4);
    expect(segs(container).map((s) => s.getAttribute('title'))).toEqual(['a: 10', 'b: 10', 'c: 10', 'd: 10']);
  });

  it('carries the accessible label of the whole distribution', () => {
    const { container } = render(
      <SegmentedBar segs={[{ label: 'overlay', value: 3 }, { label: 'scratch', value: 12 }]} />,
    );
    const bar = container.querySelector('[role="img"]')!;
    expect(bar.getAttribute('aria-label')).toBe('overlay: 3, scratch: 12');
  });

  it('renders as the dense segbar by default and segbar-tall when tall', () => {
    expect(render(<SegmentedBar segs={[{ label: 'a', value: 1 }]} />).container.querySelector('div')?.className).toBe(
      'segbar dense',
    );
    expect(
      render(<SegmentedBar segs={[{ label: 'a', value: 1 }]} tall />).container.querySelector('div')?.className,
    ).toBe('segbar-tall');
  });

  it('an empty distribution renders an empty bar, not a crash', () => {
    const { container } = render(<SegmentedBar segs={[]} tall />);
    const bar = container.querySelector('div')!;
    expect(bar.className).toBe('segbar-tall');
    expect(bar.getAttribute('aria-label')).toBe('');
    expect(segs(container)).toHaveLength(0);
  });
});