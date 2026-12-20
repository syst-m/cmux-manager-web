/**
 * 09-audit — the trail, the filters, and what an empty log looks like from the inside.
 *
 * GET /api/v1/audit is implemented (internal/api/audit.go:20) against the store's audit sink, and in
 * this harness the sink has no history: the binary serves the §1.4 envelope of an empty list —
 * `items` empty, `nextCursor` null. It is null and not absent because WP21 gave the five list
 * envelopes a `required` list (docs/api.md §1.4: "responses carry nextCursor (null when exhausted)
 * and totalCount"), the dto lost its `,omitempty`, and every other consumer of the shape —
 * dto/wire_test.go's golden, web/src/api/types.ts's `string | null` — pins null. This leg's
 * `toBeUndefined` was the one copy written against the pre-WP21 tree, and it was the sixth failure
 * of WP26's 32/6 run that no podRuntime fix could reach. The
 * page turns that into its empty state, and that is the state worth asserting: the component tests
 * render Audit with a hand-written list of entries, so the empty branch, the absent `Load older`
 * button, and the exact query string the filters produce are all things only a run against the real
 * server can check.
 *
 * So the leg asserts three things at once: the rendered empty state, the endpoint's body, and the
 * requests the filter inputs cause (Audit.tsx:39 refetches on every filter change with `limit: 50`).
 */

import { expect, test } from '@playwright/test';
import { credentials } from '../lib/fixtures';
import { apiBody, open } from '../lib/session';

interface AuditListBody {
  items?: { id?: string; action?: string }[];
  totalCount?: number;
  nextCursor?: string | null;
}

/** The audit URL, so the query-string assertions can parse it the same way in both tests. */
const AUDIT_PATH = '/api/v1/audit';

test.describe('09-audit', () => {
  test('the page renders the empty state the empty store produces', async ({ page }) => {
    await open(page, '/audit');
    await expect(page.locator('.page-head h1')).toHaveText('Audit');

    // The two filters, both by their accessible names and their placeholders — the only place the
    // strings exist is the JSX, so a rename fails here.
    await expect(page.getByLabel('Filter by actor')).toHaveAttribute('placeholder', 'Actor…');
    await expect(page.getByLabel('Filter by action')).toHaveAttribute('placeholder', 'Action…');

    // The endpoint: 200 with an empty list (no entries), the §1.4 trio intact — nextCursor is the
    // required "null when exhausted" value, not an absent key.
    const body = await apiBody<AuditListBody>(page, AUDIT_PATH);
    expect(body.items ?? [], 'audit items').toEqual([]);
    expect(body.nextCursor, 'audit nextCursor').toBeNull();

    // The page's rendering of that body: the empty state, and no table.
    await expect(page.locator('.empty')).toBeVisible();
    await expect(page.locator('.empty .glyph')).toHaveText('☰');
    await expect(page.locator('.empty h3')).toHaveText('No audit entries match');
    await expect(page.locator('.empty p')).toHaveText(
      'Mutations, reveals and key edits land here the moment they happen — the trail only grows.',
    );
    await expect(page.locator('table.table')).toHaveCount(0);
    // The `Load older` button only renders when the list does (Audit.tsx:96), so it is absent too.
    await expect(page.getByRole('button', { name: 'Load older' })).toHaveCount(0);
  });

  test('each filter change refires the query with the parameters the client documents', async ({ page }) => {
    // Every audit response the page produces, recorded from the moment the context exists. Recording
    // beats page.waitForResponse here: the request the mount fires is still in flight when the first
    // fill happens, so a waitForResponse can resolve with *that* one and read an empty query string.
    const seen: { url: string; status: number }[] = [];
    page.on('response', (res) => {
      if (new URL(res.url()).pathname === AUDIT_PATH) seen.push({ url: res.url(), status: res.status() });
    });

    /** How many recorded requests carry every parameter in `params` ({} matches all of them). */
    const countMatching = (params: Record<string, string>) =>
      seen.filter((r) => Object.entries(params).every(([k, v]) => new URL(r.url).searchParams.get(k) === v)).length;

    /** Asserts the page issued exactly `expected` requests with that query string, all of them 200. */
    async function expectQuery(params: Record<string, string>, expected: number): Promise<void> {
      await expect.poll(() => countMatching(params), { timeout: 10_000 }).toBe(expected);
      for (const r of seen.filter((r) => Object.entries(params).every(([k, v]) => new URL(r.url).searchParams.get(k) === v))) {
        expect(r.status, `GET ${r.url}`).toBe(200);
      }
    }

    // Audit.tsx:39 sends `limit: 50` and, on a reset, no cursor — and client.ts's buildUrl drops
    // undefined params entirely rather than sending `actor=`. Both halves are asserted per request.
    await open(page, '/audit');
    await expectQuery({}, 1);
    await expectQuery({ limit: '50' }, 1);

    const actor = page.getByLabel('Filter by actor');
    const action = page.getByLabel('Filter by action');

    await actor.fill(credentials.username);
    await expectQuery({ actor: credentials.username, limit: '50' }, 1);
    await expectQuery({}, 2);

    await action.fill('secret.reveal');
    await expectQuery({ actor: credentials.username, action: 'secret.reveal', limit: '50' }, 1);
    await expectQuery({}, 3);

    // Both filters set, the store still has nothing — and the same query asked directly returns the
    // same empty body, so the page is rendering the server's answer, not its own fallback.
    await expect(page.locator('.empty h3')).toHaveText('No audit entries match');
    const direct = await apiBody<AuditListBody>(
      page,
      `${AUDIT_PATH}?actor=${encodeURIComponent(credentials.username)}&action=secret.reveal&limit=50`,
    );
    expect(direct.items ?? []).toEqual([]);

    // Clearing one filter refires with the other still applied (the second request without
    // `secret.reveal`'s partner), which is what keeps the two inputs independent.
    await actor.fill('');
    await expectQuery({ action: 'secret.reveal', limit: '50' }, 2);
    await expectQuery({ actor: credentials.username, action: 'secret.reveal', limit: '50' }, 1);
    await expectQuery({}, 4);
  });
});
