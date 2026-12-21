/**
 * 05-logs — the log page, and the two endpoints that decide what it shows.
 *
 * The page has two data sources: GET /api/v1/sessions/{id}/containers to pick a container, then
 * GET …/logs for the tail and /ws/logs for live lines. WP28 implemented the first two (they were the M2
 * scaffold, gap G3 in docs/testing/matrix.md); the third came with WP29 and became reachable through the
 * Router in WP35's responseRecorder.Unwrap() merge.
 *
 * WP43 gave the fake API its `pods/{name}/log` subresource, and that changes what this journey grades.
 * Before it, the fixture cluster served pods but no log, so kube.PodLogs failed on both arms: the REST
 * tail answered 500 and the stream answered with §13.2's `log_unavailable` error frame. The journey then
 * asserted the *shape* of the panel either arm produced — message in the div, code in `.code` — and it
 * passed while the endpoint 404ed behind it, because "the page rendered" was the whole claim.
 *
 * So the load-bearing assertion here is now the tail's **content**: the rows the table holds, in order,
 * are the lines GET …/logs returned. The tail is read with callApi, the same question the page asks
 * (same container, same tail), and the DOM is compared to that answer line by line.
 *
 * The failed-read arm's coverage moved down a layer with it. Making an error displayable at all — the
 * page rendered its panel only while `lines` was null, so an error arriving over content was
 * undisplayable — is Logs.tsx's own bug, and the test that catches it needs a controllable socket:
 * `Logs.test.tsx` delivers a §13.2 error frame after the tail has landed. That is a unit-layer claim;
 * here the two transports both answer, and the page must show no error panel.
 */

import { expect, test } from '@playwright/test';
import { machines, pods } from '../lib/fixtures';
import { apiBody, callApi, open } from '../lib/session';

/** The first fixture pod — the same machine 04 opens first, so the legs line up. */
const target = machines[0];

/** GET …/containers (api.md §4.3) — the picker's source, and the container the tail request names. */
interface ContainersBody {
  sessionId: string;
  containers?: { name?: string; image?: string; restarts?: { count?: number } }[];
}

/** GET …/logs (api.md §4.3) — the tail the table renders. */
interface LogsBody {
  sessionId?: string;
  container?: string;
  lines?: { ts?: string; text?: string; stream?: string }[];
  error?: { code?: string; message?: string };
}

/**
 * Poll `read` until its answer stops changing, and hand back the last one.
 *
 * Two writers race into the log table — the REST tail sets it, the stream appends to it — so one read
 * can catch the page mid-fill and compare a half-built table against a whole answer. `atLeast` makes
 * the wait mean something, and it does double duty here:
 *
 *   - `size >= atLeast` says the tail fetch has landed at all (an empty table means nothing settled);
 *   - `size > atLeast` says the **stream has appended at least one row on top of the tail**, because
 *     the tail can only ever fill the table to exactly `atLeast` rows. Without that half the helper
 *     settles on the first pair of equal reads, which it finds ~300 ms in — while the table still
 *     holds only the tail, because the stream's first frame lands after the WS handshake and the
 *     server's 250 ms pump batch. The first version of this helper did exactly that and returned the
 *     tail's own 24 rows, then failed the assertion below against them.
 *
 * Both halves plus two consecutive equal reads is "the page has finished filling".
 */
async function settle<T>(read: () => Promise<T>, atLeast: number, tries = 60, pauseMs = 200): Promise<T> {
  let previous: T | null = null;
  for (let attempt = 0; attempt < tries; attempt++) {
    const value = await read();
    const size = Array.isArray(value) ? value.length : 0;
    const settled = size > atLeast && previous !== null && JSON.stringify(previous) === JSON.stringify(value);
    if (size >= atLeast && settled) return value;
    previous = value;
    await new Promise((resolve) => setTimeout(resolve, pauseMs));
  }
  return previous as T;
}

test.describe('05-logs', () => {
  test('the header renders the machine, and the body renders what the two endpoints returned', async ({ page }) => {
    await open(page, `/machines/${encodeURIComponent(target.id)}/logs`);

    await expect(page.locator('.page-head h1')).toHaveText(target.id);
    await expect(page.locator('.page-head .hint')).toHaveText('logs');

    // The page's first move is GET /containers (Logs.tsx:29), and it is the read that decides the rest of
    // the screen: the container list is what the tail request names. Checked against the fixture's pod —
    // the same container name, image and restart count the detail page renders.
    const containers = await apiBody<ContainersBody>(page, `/api/v1/sessions/${encodeURIComponent(target.id)}/containers`);
    // The projection's source is the pod itself, so the pod is the comparison — not target.imageTag, which
    // is the tag half of the image string (lib/fixtures.ts's imageRefOf splits registry/repo/tag apart for
    // the detail DTO) while this endpoint carries the whole string.
    const pod = pods.find((p) => p.metadata.name === target.id);
    expect(containers.sessionId).toBe(target.id);
    expect(containers.containers?.map((c) => c.name)).toEqual((pod?.spec.containers ?? []).map((c) => c.name));
    expect(containers.containers?.[0]?.image).toBe(pod?.spec.containers[0]?.image);
    expect(containers.containers?.[0]?.restarts?.count).toBe(target.restarts);

    // The picker renders only for a pod with more than one container (Logs.tsx:116), and every fixture pod
    // has one — so its absence here is the single-container case, not the failed fetch it used to stand for.
    await expect(page.getByLabel('Container')).toHaveCount(0);

    // Then the tail. The page asks for the container it just selected with tail=500 (Logs.tsx:16,46), so
    // the spec asks the same question and compares the page to that answer.
    const container = containers.containers?.[0]?.name ?? '';
    const logs = await callApi<LogsBody>(
      page.request,
      `/api/v1/sessions/${encodeURIComponent(target.id)}/logs?container=${encodeURIComponent(container)}&tail=500`,
    );
    expect(logs.status, 'GET …/logs must no longer be the scaffold').not.toBe(501);
    expect(logs.body.sessionId, 'the tail must be the tail of the machine the page opened').toBe(target.id);
    expect(logs.body.container, 'the tail must name the container the page selected').toBe(container);

    // The subresource answers, so the answer is non-empty — and if it ever is not, the row assertions
    // below would pass over an empty table and prove nothing.
    const lines = logs.body.lines ?? [];
    expect(lines.length, 'the fake cluster must serve a non-empty log for the content assertions to mean anything').toBeGreaterThan(0);

    const table = page.locator('.logtable');
    await expect(table).toHaveCount(1);

    // Two writers, one table: the REST tail sets it and the stream appends to it. Settle on the row
    // count before reading — not merely until it stops moving, but until it has moved *past* the tail
    // and then stopped — so the comparison is against the page's finished state rather than a frame
    // that was still in flight.
    const messages = await settle(async () => (await table.locator('.logline .msg').allTextContents()), lines.length);

    // The table's leading rows are the tail the endpoint served — verbatim, in order. This is the
    // assertion the "the page rendered" version of this journey was missing: the endpoint 404ed behind
    // it and the panel it rendered looked fine.
    expect(messages.slice(0, lines.length)).toEqual(lines.map((l) => l.text ?? ''));

    // And the rows after them are the stream's own copy of the same log, appended rather than
    // replacing. The fake's follow stream replays the log it just served and then holds the socket
    // open, which is what a container that keeps writing does: the page shows the tail and then
    // everything the stream delivers on top. So the count has to be at least two tails' worth — a
    // table of exactly `lines.length` rows means the stream appended nothing and the page is the
    // tail alone, which is what this assertion caught the first time it ran.
    //
    // Only the count is asserted, not those rows' text: they arrive through a different parser. The
    // REST arm's parseLogLine (internal/api/sessions.go) cuts the `<RFC3339> <stream> ` prefix the
    // subresource emits and puts the message in `text`; ws.go's wsParseLogLine cuts only the
    // timestamp, so its `text` still carries the `stdout ` token. Same log, two renderings — the
    // journey grades the REST half's text (above) and the stream half's presence (here), and which
    // parser should drop the token is internal/**'s question, not this file's.
    expect(messages.length, 'the /ws/logs stream must append to the tail, not replace it').toBeGreaterThanOrEqual(
      2 * lines.length,
    );

    // Neither transport is reporting a failure: the tail answered 200 above, and the stream is
    // appending. A panel here means one of the two broke — WP43's two slots (tailErr / streamErr)
    // render above a table that stays up.
    await expect(page.locator('.error-panel[role="alert"]')).toHaveCount(0);
    // The skeleton is gone: `lines === null && !tailErr` needs both to be false.
    await expect(page.locator('.skel-rows[aria-busy="true"]')).toHaveCount(0);
  });

  test('the follow toggle flips its own state, which is the page\'s only client-side control', async ({ page }) => {
    await open(page, `/machines/${encodeURIComponent(target.id)}/logs`);
    const toggle = page.locator('.page-head button.btn[aria-pressed]');
    await expect(toggle).toHaveText('◉ Following');
    await expect(toggle).toHaveAttribute('aria-pressed', 'true');

    await toggle.click();
    await expect(toggle).toHaveText('○ Paused');
    await expect(toggle).toHaveAttribute('aria-pressed', 'false');

    await toggle.click();
    await expect(toggle).toHaveText('◉ Following');
  });
});
