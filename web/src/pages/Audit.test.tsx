/**
 * Render test for `/audit` — the append-only trail.
 *
 * The type table's audit row was wrong in three places (`AuditListResponse`
 * has `items`, not `entries`; `AuditEntry` has `sessionId`/`before`/`after`,
 * not `target`/`result`; `AuditActor.via` is an enum, not a nested token
 * object), and every field on the wire is optional, so the row has to render
 * `aud_2`'s null `actor.addedBy`-style holes as well as `aud_1`'s full record.
 * Cursor pagination is asserted from the recorded request, not the DOM.
 *
 * WP45 moved the row detail out of its expansion `<tr>` and into the page-level
 * side sheet, so the first test now opens the drawer instead of counting a third
 * row — and pins that the table stays one `<tr>` per entry either way.
 */

import { beforeEach, describe, expect, it } from 'vitest';
import { Route, Routes } from 'react-router-dom';
import { Audit } from './Audit';
import * as fx from '../test/fixtures';
import { click, mount, res, resetStores, setValue, tableWith, text } from '../test/harness';

const page = (
  <Routes>
    <Route path="/audit" element={<Audit />} />
  </Routes>
);

describe('Audit', () => {
  beforeEach(() => resetStores());

  it('renders the rows, then the recorded before/after in the side sheet when a row is opened', async () => {
    const m = mount('/audit', page);
    expect(m.container.querySelector('.skel-rows')).toBeTruthy(); // skeleton until the read lands
    await m.load();

    expect(m.calls.map((c) => `${c.method} ${c.url}`)).toEqual(['GET /api/v1/audit?limit=50']);
    expect(m.container.querySelector('.card-head h3')?.textContent).toBe('2 entries');

    const rows = [...m.container.querySelectorAll<HTMLTableRowElement>('tbody tr')];
    expect(rows.length).toBe(2);
    expect(text(rows[0])).toContain('sam via token');
    expect(text(rows[0])).toContain('session.restart');
    expect(text(rows[0])).toContain(fx.SESSION);
    expect(text(rows[1])).toContain('ada via oidc');
    expect(text(rows[1])).toContain('secret.reveal');

    // Opening a row shows what the server recorded — not a client-side diff guess —
    // in the side sheet (ux.md's "Drawers over new pages"). The table keeps one <tr>
    // per entry either way, so the expansion-row count this used to assert is gone.
    click(rows[0].querySelector('button[aria-expanded]') as Element);
    expect([...m.container.querySelectorAll('tbody tr')].length).toBe(2);
    const drawer = m.container.querySelector('.drawer') as HTMLElement;
    expect(drawer).toBeTruthy();
    expect(drawer.querySelector('h3')?.textContent).toBe('Audit · session.restart');
    const detail = text(drawer);
    expect(detail).toContain('id aud_1');
    expect(detail).toContain('request req_1');
    expect(detail).toContain('idempotency 3f2a1c9e-0000-4000-8000-000000000001');
    expect(detail).toContain('podName: "cmux-dev-0-0"');
    expect(detail).toContain('node: "node-7"'); // before
    expect(detail).toContain('node: "node-3"'); // after
    expect(detail).toContain('cmxweb-web/1.0.0');

    // …and closing it again unmounts the sheet entirely — the drawer's own contract.
    click(rows[0].querySelector('button[aria-expanded]') as Element);
    expect(m.container.querySelector('.drawer')).toBeNull();
  });

  it('sends the actor and action filters as the query the spec declares', async () => {
    const m = mount('/audit', page);
    await m.load();
    setValue(m.container.querySelector('input[aria-label="Filter by actor"]') as HTMLInputElement, 'ada');
    await m.load();
    expect(m.calls[1]?.url).toBe('/api/v1/audit?actor=ada&limit=50');

    setValue(m.container.querySelector('input[aria-label="Filter by action"]') as HTMLInputElement, 'secret.reveal');
    await m.load();
    expect(m.calls[2]?.url).toBe('/api/v1/audit?actor=ada&action=secret.reveal&limit=50');
  });

  it('pages with the server cursor', async () => {
    const m = mount('/audit', page, tableWith({ 'GET /api/v1/audit': { items: fx.auditList.items, nextCursor: 'c2', totalCount: 3 } }));
    await m.load();
    click([...m.container.querySelectorAll('button')].find((b) => b.textContent === 'Load older') as Element);
    await m.load();
    expect(m.calls[1]?.url).toBe('/api/v1/audit?limit=50&cursor=c2');
    // The stub answers both pages with the same body, so the append has to dedupe
    // by id — a duplicate row key is a React warning and a dropped row.
    expect(m.container.querySelector('.card-head h3')?.textContent).toBe('2 entries');
    expect([...m.container.querySelectorAll<HTMLTableRowElement>('tbody tr')].length).toBe(2);
  });

  it('renders the empty state for an empty trail', async () => {
    const m = mount('/audit', page, tableWith({ 'GET /api/v1/audit': { items: [], nextCursor: null, totalCount: 0 } }));
    await m.load();
    expect(text(m.container)).toContain('No audit entries match');
  });

  it('names the failure instead of rendering a blank page', async () => {
    const m = mount('/audit', page, tableWith({ 'GET /api/v1/audit': res({ error: { code: 'unavailable', message: 'audit store down', requestId: 'r' } }, { status: 503 }) }));
    await m.load();
    expect(m.container.querySelector('.error-panel')).toBeTruthy();
    expect(text(m.container)).toContain('audit store down');
  });
});
