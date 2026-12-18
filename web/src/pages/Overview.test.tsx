/**
 * Render test for `/overview` — the landing page, mounted against the fixture
 * responses. It asserts the four tiles are computed from the store (3 machines,
 * 1 needing input, 0 failed, 1 drifted), that the inbox row and the fleet grid
 * both come from the same list the sidebar counts, and that the page fetched
 * `GET /api/v1/sessions` — the URL the pre-WP7 client got wrong.
 */

import { beforeEach, describe, expect, it } from 'vitest';
import { Overview } from './Overview';
import * as fx from '../test/fixtures';
import { mount, res, resetStores, text } from '../test/harness';

describe('Overview', () => {
  beforeEach(() => resetStores());

  it('skeletons, then renders the tiles, the inbox and the fleet grid from the snapshot', async () => {
    const m = mount('/overview', <Overview />);

    // Before the fetch settles the page is all skeleton: no tiles, no cards.
    expect(m.container.querySelector('.skel-stat')).toBeTruthy();
    expect(m.container.querySelector('.stat')).toBeNull();

    await m.load();
    expect(m.calls.map((c) => `${c.method} ${c.url}`)).toEqual(['GET /api/v1/sessions']);

    const tiles = [...m.container.querySelectorAll('.stat')].map((n) => ({
      label: n.querySelector('.label')?.textContent,
      value: n.querySelector('.value')?.textContent,
      tone: [...n.classList].filter((c) => c !== 'stat').join(' '),
    }));
    expect(tiles).toEqual([
      { label: 'Machines', value: '3', tone: '' },
      { label: 'Needs input', value: '1', tone: 'tone-warning' },
      { label: 'Failed', value: '0', tone: '' },
      { label: 'Drifted specs', value: '1', tone: 'tone-drift' },
    ]);

    // The inbox row for the one `needs` machine, linking to its detail page.
    const inbox = m.container.querySelector('.inbox-row');
    expect(inbox?.querySelector('a')?.getAttribute('href')).toBe(`/machines/${fx.sessionNeeds.id}`);
    expect(inbox?.textContent).toContain('agent needs input — waiting on you');

    // The fleet grid: one card per session, in name order (the store sorts).
    const cards = [...m.container.querySelectorAll('.mcard .name')].map((n) => n.textContent);
    expect(cards).toEqual([fx.sessionSummary.id, fx.sessionCrashLoop.id, fx.sessionNeeds.id]);
    expect(text(m.container)).toContain('Overview');
  });

  it('surfaces the error panel when the sessions endpoint fails', async () => {
    const m = await mount('/overview', <Overview />, {
      'GET /api/v1/sessions': res({ error: { code: 'internal', message: 'boom', requestId: 'req_1' } }, { status: 500 }),
    });
    await m.load();
    expect(m.container.querySelector('.error-panel')?.textContent).toContain('Could not reach the sessions endpoint.');
    expect(m.container.querySelector('.mcard')).toBeNull();
  });
});
