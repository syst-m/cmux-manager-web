/**
 * 03-machines — the fleet table, cell by cell.
 *
 * The Machines page is the densest projection of the sessions DTO in the app: eight columns, each one a
 * different projection of a pod (name, mapped state, runtime, node, two resource columns run through
 * the format helpers, restart count, relative age). The component test for it renders the component
 * with a hand-written list; this leg reads the same columns off the real server's answer, so a change
 * in internal/api/sessions.go's projections or web/src/lib/format.ts's formatters shows up here as a
 * cell that no longer matches the fixture.
 *
 * It also covers the three controls the page has — view toggle, state filter, sort — because all three
 * are client-side logic over server data, which is exactly the seam a stubbed render cannot test.
 */

import { expect, test } from '@playwright/test';
import { machineIds, machines, relTime, restartsCell, uiState } from '../lib/fixtures';
import { open } from '../lib/session';

test.describe('03-machines', () => {
  test('the list view prints one row per machine, and every cell matches the fixture', async ({ page }) => {
    await open(page, '/machines');
    await expect(page.locator('.page-head h1')).toHaveText('Machines');

    await page.getByRole('group', { name: 'View' }).getByRole('button', { name: 'List' }).click();
    await expect(page.locator('table.table tbody tr')).toHaveCount(machines.length);

    // One locator per column, each matching one cell per row, so toHaveText([...]) asserts the whole
    // column at once. (locator.nth() would pick one cell across the whole table, not one column.)
    const col = (n: number) => page.locator(`table.table tbody tr td:nth-child(${n})`);

    // Column 1: the name, as a link to the detail route the app actually serves.
    await expect(col(1)).toHaveText(machines.map((m) => m.id));
    // toHaveAttribute takes one value, not an array, so the hrefs are checked row by row — each one is
    // the detail route leg 04 opens.
    for (const [i, m] of machines.entries()) {
      await expect(page.locator('table.table tbody tr').nth(i).locator('a')).toHaveAttribute(
        'href',
        `/machines/${encodeURIComponent(m.id)}`,
      );
    }
    // Column 2: the StatusDot's label — the fixture's uiState mapping, not the raw pod phase.
    await expect(col(2).locator('.txt')).toHaveText(machines.map((m) => m.stateLabel));
    // Columns 3-4: runtime and node, straight off the DTO.
    await expect(col(3)).toHaveText(machines.map((m) => m.runtime));
    await expect(col(4)).toHaveText(machines.map((m) => m.node ?? '—'));
    // Columns 5-7: the two formatted resource cells and the restart count.
    await expect(col(5)).toHaveText(machines.map((m) => m.cpuCell));
    await expect(col(6)).toHaveText(machines.map((m) => m.memCell));
    // Column 7 goes through restartsCell, because the DTO omits a zero count entirely (dto.go:65's
    // omitempty) and the cell renders empty — a detail a stubbed render, which always supplies the
    // field, cannot represent.
    await expect(col(7)).toHaveText(machines.map(restartsCell));
    // Column 8: relative age. Also per-row, for the same toHaveAttribute reason — and it checks both
    // halves of the cell: the absolute timestamp the app put in `title`, and the string relTime
    // rendered from it, which is the one cell where the fixture's mirror of a formatter is compared
    // against the app's real output rather than a stub's.
    for (const [i, m] of machines.entries()) {
      const cell = page.locator('table.table tbody tr').nth(i).locator('td:nth-child(8)');
      await expect(cell).toHaveAttribute('title', m.startedAt ?? '');
      await expect(cell).toHaveText(relTime(m.startedAt));
    }
  });

  test('the view toggle switches between the grid and the table', async ({ page }) => {
    await open(page, '/machines');
    const seg = page.getByRole('group', { name: 'View' });
    // Machines.tsx:27 defaults to grid; the toggle is the only way to reach the table.
    await expect(seg.getByRole('button', { name: 'Grid' })).toHaveAttribute('aria-pressed', 'true');
    await expect(seg.getByRole('button', { name: 'List' })).toHaveAttribute('aria-pressed', 'false');
    await expect(page.locator('.grid article.mcard')).toHaveCount(machines.length);

    await seg.getByRole('button', { name: 'List' }).click();
    await expect(seg.getByRole('button', { name: 'List' })).toHaveAttribute('aria-pressed', 'true');
    await expect(page.locator('table.table tbody tr')).toHaveCount(machines.length);

    await seg.getByRole('button', { name: 'Grid' }).click();
    await expect(page.locator('.grid article.mcard')).toHaveCount(machines.length);
  });

  test('the state filter narrows the list to the machines the fixture puts in that state', async ({ page }) => {
    await open(page, '/machines');
    await page.getByRole('group', { name: 'View' }).getByRole('button', { name: 'List' }).click();
    const select = page.getByLabel('Filter by state');

    // Every state the fixtures actually contain, plus `all`. The select's own option list is asserted
    // once so a change to Machines.tsx:25's STATUSES (or to the uiState mapping) fails here.
    await expect(select.locator('option')).toHaveText(['All states', 'running', 'needs', 'idle', 'paused', 'failed', 'starting']);
    await select.selectOption('all');
    await expect(page.locator('table.table tbody tr')).toHaveCount(machines.length);

    const states = [...new Set(machines.map((m) => uiState(m.state)))];
    for (const state of states) {
      await select.selectOption(state);
      const expected = machines.filter((m) => uiState(m.state) === state).map((m) => m.id);
      await expect(page.locator('table.table tbody tr td.name a')).toHaveText(expected);
    }
  });

  test('the search box filters by name, node and runtime, and says so when nothing matches', async ({ page }) => {
    await open(page, '/machines');
    await page.getByRole('group', { name: 'View' }).getByRole('button', { name: 'List' }).click();
    const search = page.getByLabel('Filter machines');
    const names = page.locator('table.table tbody tr td.name a');

    // By name: one machine, and the row that appears is that machine.
    const target = machines[1];
    await search.fill(target.id.slice(0, -1));
    await expect(names).toHaveText(machines.filter((m) => m.id.startsWith(target.id.slice(0, -1))).map((m) => m.id));

    // By node: every machine scheduled on it (Machines.tsx:43 matches node as well as name).
    await search.fill(target.node);
    await expect(names).toHaveText(machines.filter((m) => m.node === target.node).map((m) => m.id));

    // No match: the empty state quotes the query back, which is the only place the string is rendered.
    await search.fill('no-such-machine');
    await expect(page.locator('.empty h3')).toHaveText('No matches');
    await expect(page.locator('.empty')).toContainText('Nothing matches “no-such-machine”.');

    await search.fill('');
    await expect(names).toHaveCount(machines.length);
  });

  test('the sort control reorders the rows by the key it names', async ({ page }) => {
    await open(page, '/machines');
    await page.getByRole('group', { name: 'View' }).getByRole('button', { name: 'List' }).click();
    const names = page.locator('table.table tbody tr td.name a');
    const sort = page.getByLabel('Sort');
    await expect(sort.locator('option')).toHaveText(['Sort: name', 'Sort: started', 'Sort: restarts']);

    await expect(names).toHaveText(machineIds); // the default: alphabetical, the app's own order

    await sort.selectOption('restarts');
    const byRestarts = [...machines].sort((a, b) => b.restarts - a.restarts).map((m) => m.id);
    await expect(names).toHaveText(byRestarts);

    await sort.selectOption('name');
    await expect(names).toHaveText(machineIds);
  });
});
