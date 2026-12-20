/**
 * 05-logs — the log page, and the two endpoints that now decide what it shows.
 *
 * The page has two data sources: GET /api/v1/sessions/{id}/containers to pick a container, then
 * GET …/logs for the tail and /ws/logs for live lines. WP28 implemented the first two (they were the M2
 * scaffold, gap G3 in docs/testing/matrix.md); the third came with WP29 and became reachable through the
 * Router in WP35's responseRecorder.Unwrap() merge.
 *
 * Both transports now run under the fixture cluster, and the fixture decides which one fails: the fake
 * API server serves pods but has no `pods/{name}/log` subresource for kube.PodLogs to read, so the REST
 * tail answers 500 and the stream answers with §13.2's `log_unavailable` error frame. The page has a
 * single `err` state (Logs.tsx:24) that both arms write, and the panel renders from it — so the
 * failed-read arm below asserts the *shape* of what either arm produced: the div holds a message, the
 * code slot holds a code, and neither slot holds the other's content. WP39 is the package that made the
 * two arms agree: the stream's error frame used to become a bare `Error`, whose errorName fallback put
 * the compound "code: message" into both slots (the 05 failure on merged main after WP35).
 *
 * The tail is read with callApi rather than apiBody because the failed-read arm asserts the panel
 * against the server's own answer — the same body the page rendered the first time the tail failed.
 * So the assertion holds on a fake that gains the subresource (the populated branch) and on one that
 * never does.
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

    if (logs.status === 200) {
      // The populated branch: the table, and either its rows or its "Silent container" block.
      await expect(page.locator('.error-panel[role="alert"]')).toHaveCount(0);
      const table = page.locator('.logtable');
      await expect(table).toHaveCount(1);
      const lines = logs.body.lines ?? [];
      if (lines.length === 0) {
        await expect(table.locator('.empty h3')).toHaveText('Silent container');
      } else {
        // LogRow.tsx:24 — one div.logline per line, ts/level/text in three spans.
        await expect(table.locator('.logline')).toHaveCount(lines.length);
        await expect(table.locator('.logline').first().locator('.msg')).toHaveText(lines[0].text ?? '');
      }
    } else {
      // The failed read: Logs.tsx:131 renders the panel from `err && !lines`, and the panel's two lines are
      // the failing arm's message (EmptyState.tsx:27) and the code errorName derives from it (:28).
      // This is the arm the e2e fixture cluster produces — the fake API server has no pods/{name}/log
      // subresource, so the tail answers 500 internal *and* the stream answers with a `log_unavailable`
      // error frame.
      //
      // Both arms fail into the one `err` state, and while Follow is on the page re-opens the stream
      // every 3 s (Logs.tsx:90-94), each re-open re-writing `err` with a fresh error frame. The REST
      // tail fails once; the stream fails on a 3-second loop. Waiting one full re-open cycle therefore
      // makes the WebSocket arm the last writer deterministically — the arm that was wrong pre-WP39 —
      // so what follows reads a panel the WS arm produced on either build.
      await page.waitForTimeout(4_000);

      // Read the error frame the page's own stream receives: the spec opens /ws/logs from the page's
      // own context with the page's own parameters — same origin means the same session cookie — and
      // takes the first frame. The fake fails the same read for both connections, so this is the
      // exact `message` string the page rendered.
      const wsFrame = await page.evaluate(
        (q: string) =>
          new Promise<{ type?: string; code?: string; message?: string } | null>((resolve) => {
            const socket = new WebSocket(
              `${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}/api/v1/ws/logs${q}`,
            );
            const settle = (frame: { type?: string; code?: string; message?: string } | null) => {
              try {
                socket.close();
              } catch {
                // a socket that already closed has nothing to close
              }
              resolve(frame);
            };
            socket.onmessage = (ev) => {
              try {
                settle(JSON.parse(String(ev.data)));
              } catch {
                settle(null);
              }
            };
            socket.onclose = () => settle(null);
            window.setTimeout(() => settle(null), 10_000);
          }),
        `?session=${encodeURIComponent(target.id)}&container=${encodeURIComponent(container)}&tail=500`,
      );
      expect(wsFrame?.type, 'the spec’s own stream must receive the §13.2 error frame').toBe('error');

      const panel = page.locator('.error-panel[role="alert"]');
      await expect(panel).toHaveCount(1);
      const codeText = (await panel.locator('.code').textContent()) ?? '';
      const msgText = (await panel.locator('div').first().textContent()) ?? '';
      // The code slot holds a *code*: one of the two arms' codes, and never the pre-WP39 compound
      // "log_unavailable: …", which is in neither set.
      expect([logs.body.error?.code, 'log_unavailable'], '.code must hold a code, not the message again').toContain(codeText);
      // The div holds a *message*: one of the two arms' messages — the tail envelope's, sanitized to
      // "internal error" by response.go:225, or the frame's own.
      expect([logs.body.error?.message, wsFrame?.message], 'the panel div must hold a message').toContain(msgText);
      // And the two slots are not the same string: the failure this package fixes put the compound in
      // both, so errorName's fallback was visible as code slot === message slot.
      expect(codeText).not.toBe(msgText);
      // The skeleton is gone: `lines === null && !err` (Logs.tsx:133) needs the error to be absent.
      await expect(page.locator('.skel-rows[aria-busy="true"]')).toHaveCount(0);
    }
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
