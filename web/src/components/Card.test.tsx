/**
 * Card / CardHead — the surface unit of design.md §3. The `className` prop
 * must append to `card`, never replace it (a Card that loses its surface
 * class still "renders"). The head's M4 note is the load-bearing one: the
 * link is a react-router `Link`, so it navigates client-side instead of
 * reloading the document and killing the live socket — the rendered
 * `<a href>` is the evidence, and a head with no link must render no `a` at
 * all (a bare `undefined` child is where the crash lives).
 */

import { describe, expect, it } from 'vitest';
import { Card, CardHead } from './Card';
import { render, renderAt } from '../test/harness';

describe('Card', () => {
  it('the default card is <section class="card"> around its children', () => {
    const { container } = render(<Card>body</Card>);
    const card = container.querySelector('section')!;
    expect(card.className).toBe('card');
    expect(card.textContent).toBe('body');
  });

  it('className appends to `card` — the surface class survives', () => {
    const { container } = render(<Card className="pad-lg">body</Card>);
    expect(container.querySelector('section')?.className).toBe('card pad-lg');
  });
});

describe('CardHead', () => {
  it('renders the title as the head h3', () => {
    const { container } = renderAt('/x', <CardHead title="Recent activity" />);
    expect(container.querySelector('.card-head h3')?.textContent).toBe('Recent activity');
  });

  it('the link is a real anchor with the right href — client-side navigation', () => {
    const { container } = renderAt(
      '/x',
      <CardHead title="Sessions" link={{ to: '/machines/s_1', label: 'View all' }} />,
    );
    const link = container.querySelector('.card-head a.link') as HTMLAnchorElement | null;
    expect(link?.getAttribute('href')).toBe('/machines/s_1');
    expect(link?.textContent).toBe('View all');
  });

  it('no link prop means no anchor at all', () => {
    const { container } = renderAt('/x', <CardHead title="Sessions" />);
    expect(container.querySelector('.card-head a')).toBeNull();
  });

  it('children and link coexist, children before the link', () => {
    const { container } = renderAt(
      '/x',
      <CardHead title="Drift" link={{ to: '/settings', label: 'Open' }}>
        <span className="chip chip-warn">3 fields</span>
      </CardHead>,
    );
    const head = container.querySelector('.card-head')!;
    expect([...head.children].map((c) => c.tagName)).toEqual(['H3', 'SPAN', 'A']);
  });
});