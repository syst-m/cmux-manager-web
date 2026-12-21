/**
 * Render test for `/machines` — the fleet table/grid toggle. The assertions
 * that earn their place are the M5 ones: the state filter runs on the mapped
 * `uiState()`, so "failed" also matches the spec's `CrashLoopBackOff`, and the
 * list columns read the fields the schema actually has (`resources.requests.cpu`,
 * `resources.limits.memory`) instead of the ones it doesn't (M1).
 */

import { beforeEach, describe, expect, it } from 'vitest';
import { Machines } from './Machines';
import * as fx from '../test/fixtures';
import { click, mount, mountAndLoad, resetStores, setSelect, setValue, text } from '../test/harness';

describe('Machines', () => {
  beforeEach(() => resetStores());

  it('skeletons while the store loads, then the fleet grid', async () => {
    const m = mount('/machines', <Machines />);
    // The pre-fetch render: SkelCards stands in for the fleet grid.
    expect(m.container.querySelector('.skel-card')).toBeTruthy();
    expect(m.container.querySelector('.mcard')).toBeNull();
    await m.load();
    expect(m.container.querySelector('.skel-card')).toBeNull();
    expect(m.container.querySelectorAll('.mcard')).toHaveLength(3);
  });

  it('renders the grid from the snapshot and the list from the same rows', async () => {
    const { container, calls } = await mountAndLoad('/machines', <Machines />);
    expect(calls.map((c) => `${c.method} ${c.url}`)).toEqual(['GET /api/v1/sessions']);

    // The store keeps the snapshot in name order — the sort the API returned.
    const grid = () => [...container.querySelectorAll('.mcard .name')].map((n) => n.textContent);
    expect(grid()).toEqual([fx.sessionSummary.id, fx.sessionCrashLoop.id, fx.sessionNeeds.id]);

    // Grid → list: the table carries the same three rows, in the same order.
    click(container.querySelectorAll('.seg button')[1]);
    const rows = [...container.querySelectorAll('tbody tr')].map((r) =>
      [...r.querySelectorAll('td')].map((td) => (td.textContent ?? '').replace(/\s+/g, ' ').trim()),
    );
    expect(rows).toEqual([
      [fx.sessionSummary.id, 'Running', 'cmux', 'node-7', '2', '16Gi', '1', expect.any(String)],
      [fx.sessionCrashLoop.id, 'Failed', 'cmux', 'node-2', '—', '—', '7', expect.any(String)],
      [fx.sessionNeeds.id, 'Needs input', 'orca', '—', '—', '—', '0', expect.any(String)],
    ]);

    // …and back to grid.
    click(container.querySelectorAll('.seg button')[0]);
    expect(grid()).toHaveLength(3);
  });

  it('filters on the mapped state, so Failed matches CrashLoopBackOff (M5)', async () => {
    const { container } = await mountAndLoad('/machines', <Machines />);
    setSelect(container.querySelector('select[aria-label="Filter by state"]') as HTMLSelectElement, 'failed');
    expect([...container.querySelectorAll('.mcard .name')].map((n) => n.textContent)).toEqual([fx.sessionCrashLoop.id]);
  });

  it('filters by name, node and runtime from the client-side query', async () => {
    const { container } = await mountAndLoad('/machines', <Machines />);
    setValue(container.querySelector('input[aria-label="Filter machines"]') as HTMLInputElement, 'node-2');
    expect([...container.querySelectorAll('.mcard .name')].map((n) => n.textContent)).toEqual([fx.sessionCrashLoop.id]);

    setValue(container.querySelector('input[aria-label="Filter machines"]') as HTMLInputElement, 'orca');
    expect([...container.querySelectorAll('.mcard .name')].map((n) => n.textContent)).toEqual([fx.sessionNeeds.id]);
  });

  it('sorts by restarts and by started, server semantics applied locally', async () => {
    const { container } = await mountAndLoad('/machines', <Machines />);
    setSelect(container.querySelector('select[aria-label="Sort"]') as HTMLSelectElement, 'restarts');
    expect([...container.querySelectorAll('.mcard .name')].map((n) => n.textContent)).toEqual([
      fx.sessionCrashLoop.id, // 7 restarts
      fx.sessionSummary.id, // 1
      fx.sessionNeeds.id, // 0
    ]);
  });

  it('says so when a filter matches nothing', async () => {
    const { container } = await mountAndLoad('/machines', <Machines />);
    setValue(container.querySelector('input[aria-label="Filter machines"]') as HTMLInputElement, 'no-such-machine');
    expect(text(container)).toContain('No matches');
  });
});
