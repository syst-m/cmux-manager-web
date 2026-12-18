/**
 * Skeleton — the loading shapes (ux.md §5: skeletons, not spinners). Each
 * block is aria-busy and labelled, and the `n` prop is the count the page
 * asks for; the defaults (6/6/4) are what the pages show when they pass
 * nothing. A skeleton that renders the wrong count, or one missing
 * aria-busy, is a layout that reflows under the reader.
 */

import { describe, expect, it } from 'vitest';
import { SkelCards, SkelRows, SkelStats } from './Skeleton';
import { render } from '../test/harness';

describe('SkelRows', () => {
  it('six rows by default, in the rows container, marked busy', () => {
    const { container } = render(<SkelRows />);
    const wrap = container.querySelector('.skel-rows')!;
    expect(wrap.getAttribute('aria-busy')).toBe('true');
    expect(wrap.getAttribute('aria-label')).toBe('Loading');
    expect(wrap.querySelectorAll('.skel.skel-row')).toHaveLength(6);
  });

  it('n is the row count — the count the page asked for', () => {
    const { container } = render(<SkelRows n={2} />);
    expect(container.querySelectorAll('.skel.skel-row')).toHaveLength(2);
  });

  it('className rides on every row', () => {
    const { container } = render(<SkelRows n={3} className="tall" />);
    const rows = [...container.querySelectorAll('.skel-row')];
    expect(rows).toHaveLength(3);
    expect(rows.map((r) => r.className)).toEqual(['skel skel-row tall', 'skel skel-row tall', 'skel skel-row tall']);
  });
});

describe('SkelCards', () => {
  it('six cards by default in the grid container', () => {
    const { container } = render(<SkelCards />);
    const wrap = container.querySelector('.grid')!;
    expect(wrap.getAttribute('aria-busy')).toBe('true');
    expect(wrap.querySelectorAll('.skel.skel-card')).toHaveLength(6);
  });

  it('n is the card count', () => {
    const { container } = render(<SkelCards n={1} />);
    expect(container.querySelectorAll('.skel-card')).toHaveLength(1);
  });
});

describe('SkelStats', () => {
  it('four tiles by default in the stat grid', () => {
    const { container } = render(<SkelStats />);
    const wrap = container.querySelector('.statgrid')!;
    expect(wrap.getAttribute('aria-busy')).toBe('true');
    expect(wrap.querySelectorAll('.skel.skel-stat')).toHaveLength(4);
  });

  it('n is the tile count', () => {
    const { container } = render(<SkelStats n={8} />);
    expect(container.querySelectorAll('.skel-stat')).toHaveLength(8);
  });
});