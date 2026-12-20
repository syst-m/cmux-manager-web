/**
 * 05-logs — the log page, and the two endpoints that now decide what it shows.
 *
 * The page has two data sources: GET /api/v1/sessions/{id}/containers to pick a container, then
 * GET …/logs for the tail and /ws/logs for live lines. WP28 implemented the first two (they were the M2
 * scaffold, gap G3 in docs/testing/matrix.md); the third is ws.go, which is not this leg's file and still
 * answers 501, so the WebSocket never opens and the page's lines can only ever come from the REST tail.
 *
 * What changed on screen is worth stating because the old version of this leg asserted its opposite. With
 * /containers answering 501, Logs.tsx:36 turned the failure into an empty list, the selected container
 * stayed empty, the tail effect at :41 returned before making its request, and the page sat on its loading
 * skeleton with no error panel — a stubbed render, whose fake answers /containers with two entries, could
 * never see that. Now /containers answers 200, the page selects the pod's container, issues the tail, and
 * renders whatever the tail returns: the log table when it answers, the error panel when it does not.
 *
 * The tail is read with callApi rather than apiBody because the two arms are both real here. The handler
 * answers 200 with the pod's log lines; against e2e/fake-kube-api.mjs it answers 500, because the fake
 * serves pods but has no `pods/{name}/log` subresource for kube.PodLogs to read (recorded in FOLLOW-UPS).
 * The page renders the error panel for that 500, and the spec asserts the panel's text against the same
 * body — so the assertion holds on a fake that gains the subresource and on one that never does.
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
      // the envelope's message and its code (EmptyState.tsx:27-30, client.ts:76 puts the server's message in
      // ApiError.message). This is the arm the e2e fixture cluster produces — the fake API server has no
      // pods/{name}/log subresource, so kube.PodLogs fails and the handler answers 500 internal.
      const panel = page.locator('.error-panel[role="alert"]');
      await expect(panel).toHaveCount(1);
      await expect(panel.locator('.code')).toHaveText(logs.body.error?.code ?? '');
      await expect(panel.locator('div').first()).toHaveText(logs.body.error?.message ?? '');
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
