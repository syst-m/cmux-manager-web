/**
 * Render test for `/attention` — M8's finding was that the route existed in no
 * route table even though `attentionItems()` was implemented, so the derived
 * inbox had no consumer and the phone had no screen for the one question it is
 * opened for. This mounts the page and checks the header count and the rows
 * come from the same store the sidebar badge counts, so they cannot disagree.
 */

import { beforeEach, describe, expect, it } from 'vitest';
import { Attention } from './Attention';
import * as fx from '../test/fixtures';
import { mount, mountAndLoad, res, resetStores, text } from '../test/harness';

describe('Attention', () => {
  beforeEach(() => resetStores());

  it('skeletons while the store loads, then the inbox rows', async () => {
    const m = mount('/attention', <Attention />);
    // The pre-fetch render: the store is `loading`, so the page is skeleton —
    // no rows and no error panel until the read settles.
    expect(m.container.querySelector('.skel-rows[aria-busy="true"]')).toBeTruthy();
    expect(m.container.querySelector('tbody tr')).toBeNull();
    expect(m.container.querySelector('.error-panel')).toBeNull();
    await m.load();
    expect(m.container.querySelector('.skel-rows[aria-busy="true"]')).toBeNull();
    expect(m.container.querySelector('tbody tr')).toBeTruthy();
  });

  it('lists the machines that wait on a human, and the count matches the badge', async () => {
    const { container, calls } = await mountAndLoad('/attention', <Attention />);
    expect(calls.map((c) => `${c.method} ${c.url}`)).toEqual(['GET /api/v1/sessions']);

    // The header count is `attentionItems()` — the same function the sidebar badges.
    expect(container.querySelector('.page-head .hint')?.textContent).toBe('1 waiting on you');

    const row = container.querySelector('tbody tr');
    const cells = [...(row?.querySelectorAll('td') ?? [])].map((td) => (td.textContent ?? '').replace(/\s+/g, ' ').trim());
    expect(cells[0]).toBe(fx.sessionNeeds.id); // Machine
    expect(cells[1]).toBe('Needs input'); // State
    expect(cells[2]).toBe('agent needs input — waiting on you'); // What
    expect(cells[4]).toContain('Open'); // and the row links to the machine
    expect(row?.querySelector('a')?.getAttribute('href')).toBe(`/machines/${fx.sessionNeeds.id}`);
  });

  it('shows the empty state when nothing is waiting', async () => {
    const { container } = await mountAndLoad('/attention', <Attention />, {
      'GET /api/v1/sessions': res({ items: [fx.sessionSummary], nextCursor: null, totalCount: 1 }),
    });
    expect(text(container)).toContain('Nothing needs you');
    expect(container.querySelector('.page-head .hint')?.textContent).toBe('0 waiting on you');
  });

  it('reports a failed read instead of rendering an empty inbox', async () => {
    const { container } = await mountAndLoad('/attention', <Attention />, {
      'GET /api/v1/sessions': res({ error: { code: 'unavailable', message: 'no peers', requestId: 'req_1' } }, { status: 503 }),
    });
    // The page names the failing read rather than rendering an empty inbox —
    // an empty inbox would claim "nothing needs you" while the API is down.
    expect(container.querySelector('.error-panel')?.textContent).toContain('Could not reach the sessions endpoint.');
  });
});
