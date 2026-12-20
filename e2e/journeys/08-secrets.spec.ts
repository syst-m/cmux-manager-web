/**
 * 08-secrets — the fingerprint ledger, and the reveal that now completes.
 *
 * Secrets.tsx builds its table by fetching every session detail (Secrets.tsx:61, `ids.slice(0, 50)`),
 * walking each one's `secretRefs`, deduping on `session:name` and sorting by session then key. That
 * derivation — not the render — is what this leg grades: the expected rows are computed from the
 * fixtures, then recomputed from the live detail endpoints, then compared with the DOM. Three sources,
 * one table; if the projection, the dedupe, or the sort moves, the failure names which one.
 *
 * The reveal is the half the component tests get wrong by construction. Their stub answers
 * POST …/secrets/{key}:reveal with a value, and the real handler was the M2 scaffold (501), so the real
 * page closed the dialog and raised a toast carrying the error name instead — the revealed card, the one
 * thing the page exists to show, never rendered outside a test. WP28 implemented the endpoint, so this leg
 * now asserts both halves: the dialog's contract (title, the 8-character reason gate) *and* the card a
 * successful reveal produces, with the value it carries checked against the endpoint's own body. The
 * response's headers are part of the assertion because §12.1 makes them load-bearing — a revealed secret
 * is `Cache-Control: no-store` and carries no ETag, so a cache cannot keep a copy of a secret the window
 * has already closed.
 */

import type { Locator } from '@playwright/test';
import { expect, test } from '@playwright/test';
import { fingerprintLabel, fingerprintText, machineIds, secretLedger } from '../lib/fixtures';
import { apiBody, callApi, open } from '../lib/session';

interface SessionDetail {
  id: string;
  secretRefs?: { name: string; fingerprint: string; byteLength?: number; lastModified?: string }[];
}

/** POST …/secrets/{key}:reveal (api.md §12.1) — the body the revealed card renders from. */
interface RevealBody {
  revealed?: boolean;
  key?: string;
  value?: string;
  revealedAt?: string;
  expiresIn?: string;
}

/** The first ledger row — the pair the reveal tests operate on. */
const row = secretLedger[0];

test.describe('08-secrets', () => {
  test('the ledger holds every (machine, key) pair the API reports, deduped and sorted', async ({ page }) => {
    await open(page, '/secrets');
    await expect(page.locator('.page-head h1')).toHaveText('Secrets');
    await expect(page.locator('.card-head h3', { hasText: 'Fingerprint ledger' })).toBeVisible();

    // The same derivation the page runs, but against the live endpoints: fetch each session detail,
    // flatten its secretRefs, dedupe on `session:name`, sort by session then key.
    const details = await Promise.all(machineIds.map((id) => apiBody<SessionDetail>(page, `/api/v1/sessions/${encodeURIComponent(id)}`)));
    const seen = new Map<string, { session: string; name: string; fingerprint: string }>();
    for (const d of details) for (const sr of d.secretRefs ?? []) {
      const key = `${d.id}:${sr.name}`;
      if (!seen.has(key)) seen.set(key, { session: d.id, name: sr.name, fingerprint: sr.fingerprint });
    }
    const fromApi = [...seen.values()].sort((a, b) => a.session.localeCompare(b.session) || a.name.localeCompare(b.name));

    // The fixture mirror and the server agree…
    expect(fromApi).toEqual(secretLedger);
    // …and the table renders that list. Cell by cell, not just a row count.
    const table = page.locator('table.table.stacks');
    const rows = table.locator('tbody tr');
    await expect(rows).toHaveCount(secretLedger.length);
    // Row by row: toHaveText takes an array, but toHaveAttribute does not, so the hrefs and the
    // fingerprint titles are asserted per row — which also names the row that moved.
    for (const [i, r] of secretLedger.entries()) {
      const row = rows.nth(i);
      await expect(row.locator('td[data-k="Machine"] a')).toHaveText(r.session);
      await expect(row.locator('td[data-k="Machine"] a')).toHaveAttribute('href', `/machines/${encodeURIComponent(r.session)}`);
      await expect(row.locator('td[data-k="Key"]')).toHaveText(r.name);
      await expect(row.locator('td[data-k="Fingerprint"] .fp')).toHaveText(fingerprintText(r.fingerprint));
      await expect(row.locator('td[data-k="Fingerprint"] .fp')).toHaveAttribute('title', `sha256:${r.fingerprint.replace(/^sha256:/, '')}`);
      await expect(row.locator('td[data-k=""] button.btn')).toHaveText('Reveal…');
    }

    // The footer's promise is the page's own claim about the audit trail — 09 is where it is checked.
    await expect(page.locator('.card p.hint')).toHaveText(
      'Every reveal is recorded in the audit log with its reason. Last-modified dates shown on hover.',
    );
  });

  test('the reveal dialog gates on the reason, then renders the value the endpoint returns', async ({ page }) => {
    await open(page, '/secrets');

    await page.locator('table.table.stacks tbody tr td button.btn').first().click();
    const dialog = page.locator('.dialog[role="dialog"]');
    await expect(dialog).toBeVisible();
    await expect(dialog.locator('h2#confirm-title')).toHaveText(`Reveal ${row.name} on ${row.session}`);
    await expect(dialog.locator('.dialog-body p')).toHaveText('The value shows for its lease window and the reveal is audited.');

    // The gate: api.md §12.1's minLength 8, enforced before the request is made.
    const reason = dialog.locator('#reveal-reason');
    await expect(dialog.locator('.hint')).toHaveText('At least 8 characters — the reason is what the audit entry records.');
    await reason.fill('rot');
    await expect(dialog.locator('.hint')).toHaveText('At least 8 characters — the reason is what the audit entry records.');
    await reason.fill('rotating after node migration');
    await expect(dialog.locator('.hint')).toHaveCount(0);

    // The endpoint, read directly: the client's URL carries the `:reveal` verb, which Go's router
    // registers as …/secrets/{key} (router.go:233-235). The 501 the old leg asserted here is gone, and
    // what replaced it is asserted in full — including the two headers §12.1 requires of a response that
    // carries a secret: no-store, and no ETag (writeJSON, not writeDTO, so a conditional GET can never
    // replay a value the window has closed).
    const probe = await callApi<RevealBody>(
      page.request,
      `/api/v1/sessions/${encodeURIComponent(row.session)}/secrets/${encodeURIComponent(row.name)}:reveal`,
      { method: 'POST', data: { reason: 'rotating after node migration' } },
    );
    expect(probe.status).toBe(200);
    expect(probe.body.revealed).toBe(true);
    expect(probe.body.key, 'the data key the Secret holds').toBeTruthy();
    expect(probe.body.value).toBeTruthy();
    expect(probe.body.expiresIn).toBeTruthy();
    expect(probe.headers['cache-control']).toBe('no-store');
    expect(probe.headers.etag, 'a revealed secret must not be cacheable').toBeUndefined();

    // Confirm: the dialog closes and the revealed card takes its place (Secrets.tsx:103 sets `revealed`
    // from the response, :106 clears the dialog, :107 clears the reason). No toast — the toast is the
    // catch's only output (Secrets.tsx:110), and this path has no error to report.
    await dialog.locator('.dialog-actions button.btn-primary').click();
    await expect(page.locator('.dialog[role="dialog"]')).toHaveCount(0);
    await expect(page.locator('.toasts[role="status"]')).toHaveCount(0);

    // The card the component test used to be the only place this rendered: heading naming the key the
    // response returned and the row it came from, the value verbatim, and the countdown that blanks it.
    const card = page.locator('.card', { has: page.locator('.card-head h3', { hasText: /^Revealed ·/ }) });
    await expect(card).toHaveCount(1);
    await expect(card.locator('.card-head h3').first()).toHaveText(
      `Revealed · ${probe.body.key ?? row.name} on ${row.session}`,
    );
    await expect(card.locator('.access-row .v').first()).toHaveText(probe.body.value ?? '');
    await expect(card.locator('.card-head .hint').last()).toHaveText(/blanks in \d+s/);

    // The ledger is still intact after the reveal.
    await expect(page.locator('table.table.stacks tbody tr')).toHaveCount(secretLedger.length);
  });

  test('cancelling the dialog reveals nothing and leaves the reason behind', async ({ page }) => {
    await open(page, '/secrets');
    await page.locator('table.table.stacks tbody tr td button.btn').nth(1).click();
    const dialog = page.locator('.dialog[role="dialog"]');
    const second = secretLedger[1];
    await expect(dialog.locator('h2#confirm-title')).toHaveText(`Reveal ${second.name} on ${second.session}`);

    await reasonOf(dialog).fill('checked during a deploy');
    await dialog.locator('.dialog-actions button.btn').first().click(); // Cancel
    await expect(dialog).toHaveCount(0);
    await expect(page.locator('.toasts[role="status"]')).toHaveCount(0); // no toast on cancel

    // Reopening the dialog shows the cancelled reason again. The text is page state (Secrets.tsx:42),
    // not dialog state: only a *successful* reveal clears it (Secrets.tsx:107), so Cancel leaves it
    // behind for the next row. Asserted rather than assumed, because it is the kind of behaviour a
    // component test writes from the JSX and an e2e run is the only place it is actually observed.
    await page.locator('table.table.stacks tbody tr td button.btn').nth(1).click();
    await expect(reasonOf(page.locator('.dialog[role="dialog"]'))).toHaveValue('checked during a deploy');
  });
});

/** The dialog's reason input, addressed the way the label associates it (`htmlFor="reveal-reason"`). */
function reasonOf(dialog: Locator): Locator {
  return dialog.locator('#reveal-reason');
}
