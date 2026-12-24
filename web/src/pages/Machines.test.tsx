/**
 * Render test for `/machines` — the fleet table/grid toggle. The assertions
 * that earn their place are the M5 ones: the state filter runs on the mapped
 * `uiState()`, so "failed" also matches the spec's `CrashLoopBackOff`, and the
 * list columns read the fields the schema actually has (`resources.requests.cpu`,
 * `resources.limits.memory`) instead of the ones it doesn't (M1).
 *
 * M9 (WP107) adds two more: the "New machine" entry into the wizard, and the
 * delete leg — TypeToConfirm on the machine's name, then the §4.7 teardown:
 * bare DELETE → the 428 plan → the confirmed replay, one idempotency key —
 * and F100's honesty rule: the row leaves the store only when the final leg's
 * result says the action executed; a plan arm that comes back twice keeps the
 * machine and toasts "(dry run)".
 */

import { beforeEach, describe, expect, it } from 'vitest';
import { Machines } from './Machines';
import { toastStore } from '../state/app';
import * as fx from '../test/fixtures';
import { click, mount, mountAndLoad, res, resetStores, setSelect, setValue, tableWith, text } from '../test/harness';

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
      [fx.sessionSummary.id, 'Running', 'cmux', 'node-7', '2', '16Gi', '1', expect.any(String), 'Tear down'],
      [fx.sessionCrashLoop.id, 'Failed', 'cmux', 'node-2', '—', '—', '7', expect.any(String), 'Tear down'],
      [fx.sessionNeeds.id, 'Needs input', 'orca', '—', '—', '—', '0', expect.any(String), 'Tear down'],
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

  it('the "New machine" entry links to the wizard route (M9)', async () => {
    const { container } = await mountAndLoad('/machines', <Machines />);
    const entry = container.querySelector('.page-head a.btn-primary') as HTMLAnchorElement;
    expect(entry.textContent).toBe('New machine');
    expect(entry.getAttribute('href')).toBe('/machines/new');
  });

  it('the delete leg: the phrase gates the DELETE and the executed teardown leaves the fleet', async () => {
    const m = await mountAndLoad(
      '/machines',
      <Machines />,
      // The stub answers the DELETE with the executed arm — the machine is
      // gone when the leg is done, so no replay is needed and the row leaves.
      tableWith({ [`DELETE /api/v1/sessions/${fx.SESSION}`]: res(fx.sessionActionResult) }),
    );

    // Raise the teardown from the grid.
    const trigger = m.container.querySelector('.grid .teardown-trigger') as HTMLButtonElement;
    click(trigger);
    const panel = m.container.querySelector('.teardown-panel') as HTMLElement;
    expect(panel).toBeTruthy();
    expect(text(panel)).toContain('Type');

    // The wrong phrase does not arm the button.
    const del = panel.querySelector('.btn-danger') as HTMLButtonElement;
    expect(del.textContent).toBe(`Delete ${fx.SESSION}`);
    expect(del.hasAttribute('disabled')).toBe(true);
    setValue(panel.querySelector('input') as HTMLInputElement, fx.SESSION.slice(0, -1));
    expect(del.hasAttribute('disabled')).toBe(true);

    // The machine's own name does.
    setValue(panel.querySelector('input') as HTMLInputElement, fx.SESSION);
    expect(del.hasAttribute('disabled')).toBe(false);
    click(del);
    await m.load();

    // One leg, one write: the action executed, so there is nothing to replay.
    const deletes = m.calls.filter((c) => c.method === 'DELETE');
    expect(deletes.length).toBe(1);
    expect(deletes[0]!.url).toBe(`/api/v1/sessions/${fx.SESSION}`);
    expect(deletes[0]!.headers['x-cmxweb']).toBe('1');

    // The torn-down machine left the fleet, and the toast says so.
    expect([...m.container.querySelectorAll('.mcard .name')].map((n) => n.textContent)).toEqual([
      fx.sessionCrashLoop.id,
      fx.sessionNeeds.id,
    ]);
    expect(toastStore.get().at(-1)?.msg).toBe(`Tore down ${fx.SESSION}`);
  });

  it('a teardown whose replay still answers the plan arm keeps the machine — F100', async () => {
    const m = await mountAndLoad(
      '/machines',
      <Machines />,
      // The stub answers every DELETE with the plan arm — the shape a proxy
      // stripping ?confirm, or a server ignoring it, produces. Nothing ever
      // executed: the machine is still running.
      tableWith({ [`DELETE /api/v1/sessions/${fx.SESSION}`]: res(fx.dryRunResponse) }),
    );
    click(m.container.querySelector('.grid .teardown-trigger') as HTMLButtonElement);
    const panel = m.container.querySelector('.teardown-panel') as HTMLElement;
    setValue(panel.querySelector('input') as HTMLInputElement, fx.SESSION);
    click(panel.querySelector('.btn-danger') as HTMLButtonElement);
    await m.load();

    // The §4.7/§1.7 pair still ran: the bare DELETE, then the confirmed
    // replay — same key.
    const deletes = m.calls.filter((c) => c.method === 'DELETE');
    expect(deletes.length).toBe(2);
    expect(deletes[1]!.url).toBe(`/api/v1/sessions/${fx.SESSION}?confirm=true`);
    expect(deletes[1]!.headers['idempotency-key']).toBe(deletes[0]!.headers['idempotency-key']);

    // But the plan arm came back twice — nothing executed. The machine stays
    // in the fleet and the toast is labelled: the pre-F100 code removed the
    // row and toasted "Tore down" for an unconfirmed plan.
    expect([...m.container.querySelectorAll('.mcard .name')].map((n) => n.textContent)).toContain(fx.SESSION);
    expect(toastStore.get().at(-1)?.msg).toBe(`Tore down ${fx.SESSION} (dry run)`);
  });

  it('the torn-down machine does not come back: the resync filters the Terminating window — F101', async () => {
    const m = await mountAndLoad(
      '/machines',
      <Machines />,
      // The DELETE executes (one leg), and the default GET /api/v1/sessions
      // stub still lists the machine — the Terminating window, where the pod
      // lingers after the StatefulSet is deleted.
      tableWith({ [`DELETE /api/v1/sessions/${fx.SESSION}`]: res(fx.sessionActionResult) }),
    );
    const trigger = m.container.querySelector('.grid .teardown-trigger') as HTMLButtonElement;
    // F108: every Tear down button names its machine — they used to share one
    // accessible name with no identity.
    expect(trigger.getAttribute('aria-label')).toBe(`Tear down ${fx.SESSION}`);
    click(trigger);
    const panel = m.container.querySelector('.teardown-panel') as HTMLElement;
    setValue(panel.querySelector('input') as HTMLInputElement, fx.SESSION);
    click(panel.querySelector('.btn-danger') as HTMLButtonElement);
    await m.load();

    // The resync ran: the fleet was re-read after the delete…
    expect(m.calls.filter((c) => c.method === 'GET' && c.url === '/api/v1/sessions')).toHaveLength(2);
    // …and the torn-down id is filtered from it — the pre-F101 code snapped
    // straight back to a fleet that still contained the machine, toast gone.
    expect([...m.container.querySelectorAll('.mcard .name')].map((n) => n.textContent)).toEqual([
      fx.sessionCrashLoop.id,
      fx.sessionNeeds.id,
    ]);
  });

  it('Cancel dismisses the teardown without writing anything', async () => {
    const m = await mountAndLoad('/machines', <Machines />);
    click(m.container.querySelector('.grid .teardown-trigger') as HTMLButtonElement);
    const panel = m.container.querySelector('.teardown-panel') as HTMLElement;
    setValue(panel.querySelector('input') as HTMLInputElement, fx.SESSION);
    click([...panel.querySelectorAll('button')].find((b) => b.textContent === 'Cancel') as Element);
    expect(m.container.querySelector('.teardown-panel')).toBeNull();
    expect(m.calls.filter((c) => c.method === 'DELETE')).toHaveLength(0);
  });
});
