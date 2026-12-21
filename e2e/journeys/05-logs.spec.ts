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
 *
 * WP70 changed what the two writers are graded on. The fixture now serves unlabelled records — lines
 * whose `<RFC3339> <stream> ` prefix cannot be cut — so neither parser's unparseable-line branch, the
 * branch F18 settled, is reached under e2e rather than by go-unit alone (F39). And the stream's rows
 * are compared as well as counted: the comment that used to excuse their text described a divergence
 * between the two parsers that WP44 had already removed, and a test comment is a claim like any other
 * (F48). What the page could not show was the fallback's `stream`, because LogRow rendered only `ts`,
 * the level glyph and `text`. WP72 made LogRow carry the field as a `data-stream` attribute (F49) and
 * types.ts admit the `''` the DTO answers for a line the prefix cut cannot read (F50); `readRows` reads
 * it below, and the F18 attestation asserts it on both arms — the assertion WP70 said could not be
 * written.
 */

import { expect, test } from '@playwright/test';
import type { Locator } from '@playwright/test';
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
 * A row neither parser could cut a prefix from: no stamp and no stream label.
 *
 * `dto.LogLine` declares `ts` and `stream` with no `omitempty`, so both fields are always on the wire
 * and the pair is empty for exactly one reason — `parseLogLineParts` failed on the line. A stamped row
 * carries both; an unlabelled one carries neither. That is the whole F39 test (WP70): the fixture now
 * serves some of these, so the unparseable branch both parsers fell back to is reached under e2e
 * rather than only by go-unit.
 */
function isUnlabelled(line: { ts?: string; stream?: string }): boolean {
  return line.ts === '' && line.stream === '';
}

/**
 * One table row, read as the three things this journey grades.
 *
 * `stream` is `null` or a string, and the difference is the claim: `null` means the row does not carry
 * the field at all (LogRow renders no `data-stream` — F49's state, or a mutation that hard-codes it),
 * `''` means the row carries it and the line has no stream (F50's value, the one the DTO answers when
 * the prefix cut cannot read the line). Collapsing the two into `?? ''` would make an absent attribute
 * indistinguishable from an empty one, which is exactly the confusion F49 was filed under.
 */
interface Row {
  text: string;
  ts: string;
  stream: string | null;
}

/**
 * Read every row's message, stamp and stream as one snapshot.
 *
 * `settle` needs an array to count and to compare between attempts, so the read hands back rows rather
 * than one array of strings: the stamp and the message cannot then disagree about which row is which,
 * and settle's two-equal-reads rule works on the objects exactly as it did on the strings.
 */
async function readRows(table: Locator): Promise<Row[]> {
  const rows = await table.locator('.logline').all();
  return Promise.all(
    rows.map(async (row) => ({
      text: (await row.locator('.msg').textContent()) ?? '',
      ts: (await row.locator('.ts').textContent()) ?? '',
      // The attribute is on the row itself, so no `.msg`-shaped locator: LogRow puts `data-stream`
      // where the level's `lv-*` class is, and `getAttribute` is how the e2e layer reads a field the
      // design does not paint.
      stream: await row.getAttribute('data-stream'),
    })),
  );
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

    // F39 (WP70): the tail the subresource answered must contain records the prefix cut cannot read.
    // fake-kube-api.mjs serves two per pod — syntheticLog gives them an empty `ts`, and logRecords
    // serves an empty-`ts` record unprefixed whatever `timestamps` says — so this is the assertion that
    // keeps them there. Without it the fixture reverts to serving only stamped records, every journey
    // stays green, and neither parser's unparseable branch is exercised by anything but go-unit — the
    // state F18's closure was resting on when F39 was filed.
    //
    // Graded off the answer's own fields rather than off the table: `ts` and `stream` are both
    // non-omitempty, so an empty pair means the cut failed. This leg reads without `since`, which is
    // also why the unlabelled records survive the fixture's window filter (a `since` read drops them:
    // Date.parse('') is NaN and an undatable line cannot be placed in a window).
    const unlabelled = lines.filter(isUnlabelled);
    expect(
      unlabelled.length,
      'the log must include at least one record the prefix cut cannot read (F39): logRecords is stamping ' +
        'every record, so the fixture serves no unprefixed line for the fallback to answer',
    ).toBeGreaterThan(0);

    // And those records arrive *bare*, which is the half the count above cannot see. A regression of
    // logRecords' rule (prefix whenever `timestamps` says so, empty stamp or not) turns them into
    // `" stdout INFO cmux: …"` — an empty `ts`, so still unlabelled, so still counted above, and no
    // longer unprefixed. Both parsers agree about that line either way — the cut fails on the empty
    // stamp in both — so nothing downstream of the fixture notices; only the answer's own text does.
    // Hence the literals, spelled out here rather than read from the fixture: they are the claim.
    // `seq=25` is LOG_LINES + 1 in syntheticLog — the two numbers are meant to be edited together.
    expect(
      unlabelled.map((l) => l.text ?? ''),
      'the unlabelled records must be served bare: a text carrying a `<RFC3339> <stream> ` prefix means ' +
        'logRecords stamped a record with no stamp, and the log then holds no unprefixed line',
    ).toEqual([`INFO ${container}: heartbeat seq=0`, `INFO ${container}: heartbeat seq=25`]);

    const table = page.locator('.logtable');
    await expect(table).toHaveCount(1);

    // Two writers, one table: the REST tail sets it and the stream appends to it. Settle on the row
    // count before reading — not merely until it stops moving, but until it has moved *past* the tail
    // and then stopped — so the comparison is against the page's finished state rather than a frame
    // that was still in flight.
    const rows = await settle(() => readRows(table), lines.length);
    const messages = rows.map((r) => r.text);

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
    expect(messages.length, 'the /ws/logs stream must append to the tail, not replace it').toBeGreaterThanOrEqual(
      2 * lines.length,
    );

    // Those appended rows are graded for text as well as count (F48, WP70). The paragraph that used to
    // sit here gave the reason they were not: the two parsers disagreed. The REST arm's parseLogLine
    // (internal/api/sessions.go) cuts the `<RFC3339> <stream> ` prefix the subresource emits and puts
    // the message in `text`; ws.go's wsParseLogLine cut only the timestamp, so its rows still carried
    // the `stdout ` token. WP44 pointed wsParseLogLine's parseable branch at the same parseLogLineParts
    // call, so the two halves agree — and agreement is checkable from here, which is the e2e cover F39
    // says the log parsers did not have.
    //
    // The count above deliberately stays `>=`. The appended rows are compared as **tiling**: they must
    // be whole copies of the log, so their number is an exact multiple of `lines.length` and they read
    // as that log repeated. That is what `===` reached for — a frame delivered twice inside one copy
    // breaks the tiling — without the claim `===` would also be making: the page's own reconnect
    // (Logs.tsx:129-133, three seconds after the socket closes) legitimately appends another copy, and
    // exact equality would fail on correct behaviour. Batching is not the overshoot the old comment
    // meant: the 250 ms pump window decides when rows arrive, not how many.
    const appended = messages.slice(lines.length);
    const tiled = Array.from({ length: Math.ceil(appended.length / lines.length) }, () =>
      lines.map((l) => l.text ?? ''),
    ).flat();
    expect(appended.length, 'the appended rows must be whole copies of the log, not a half-delivered frame').toBe(
      tiled.length,
    );
    expect(appended, 'the appended rows must be the same lines as the tail\'s, in the same order').toEqual(tiled);

    // F18's `ts` half, observed through the DOM. The unlabelled record has no stamp the REST tail can
    // read, so its tail row renders clockTime('') — the em-dash LogRow falls back to — while the
    // stream's copy of the same line was stamped by wsParseLogLine's fallback with the clock it
    // arrived on. Two renderings of one line, each correct by design; the pair *is* the divergence the
    // go table test states. The other half of F18 — the fallback's `stream` — used to stay go-unit-only:
    // LogRow rendered `ts`, the glyph derived from the text and `text`, and nothing else.
    const unlabelledAt = lines.findIndex(isUnlabelled);
    expect(unlabelledAt, 'F39 needs an unlabelled record to read its two stamps from').toBeGreaterThanOrEqual(0);
    expect(rows[unlabelledAt].ts, "the tail's copy of an unlabelled line has no stamp to show").toBe('—:—');
    expect(rows[lines.length + unlabelledAt].ts, "the stream's copy of the same line is stamped with the clock it arrived on").not.toBe(
      '—:—',
    );

    // F18's `stream` half, read off the same rows through the `data-stream` attribute LogRow carries
    // it in (F49, WP72). The unlabelled record answers `''` — F50's value, and the one the DTO answers
    // when the prefix cut cannot read the line — and it answers it on *both* arms: wsParseLogLine's
    // fallback used to answer `"stdout"` there, a confident guess standing in for a missing label,
    // until WP66 made the two halves agree. So `''` on either row means the field is not making it to
    // the DOM at all, and `"stdout"` on either row means a constant is standing in for the data.
    expect(
      rows[unlabelledAt].stream,
      "the tail's copy of an unlabelled line has no stream label to show: LogRow must carry the field " +
        '(F49) and it must be the empty one (F50), not defaulted to "stdout"',
    ).toBe('');
    expect(
      rows[lines.length + unlabelledAt].stream,
      "the stream's copy of the same line answers the same empty stream — the two parsers agree about it (F18)",
    ).toBe('');

    // And the whole table, not just the two records: every row's stream is its own transport's answer
    // for that index. The tail rows against the REST body's own `stream` field; the appended rows
    // against the same per-index answer the text tiling above already compares them by, which holds
    // for the field as it holds for the text because both parsers run the same parseLogLineParts
    // (WP44). This is the assertion that kills a render which carries `stream` but hard-codes it —
    // the pair above dies on one row, here on every row that should not be `stdout`.
    const streamed = (rs: Row[]) => rs.map((r) => r.stream);
    const tailStreams = lines.map((l) => l.stream ?? '');
    expect(streamed(rows.slice(0, lines.length)), 'each tail row must carry the stream the REST tail answered for it').toEqual(
      tailStreams,
    );
    expect(streamed(rows.slice(lines.length)), 'each appended row must carry the stream the WS arm answered for it').toEqual(
      Array.from({ length: Math.ceil((rows.length - lines.length) / lines.length) }, () => tailStreams).flat(),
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
