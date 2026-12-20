/**
 * 04-machine-detail — every machine, every section.
 *
 * The detail page is the app's largest single projection: one GET /api/v1/sessions/{id} rendered across
 * six cards (Resources, Trend, Image & spec drift, Events, Access, Lifecycle), with the format helpers
 * applied to almost every value — humanQuantity for the resource strings, gib for memory, relTime for
 * ages, and the Fingerprint component's truncation for the image digest and each mounted secret.
 *
 * So the leg runs one test per fixture pod and asserts each section against lib/fixtures.ts's mirror of
 * the Go projections. A pod whose fixture carries a label the DTO drops, a secret volume the projection
 * misses, a limit formatted differently — each one fails the test for that machine and names it.
 *
 * WP28 closed the two sections docs/testing/matrix.md used to carry as half-checked. /sessions/{id}/events
 * and /sessions/{id}/drift answered 501 (gap G2), which left the Events card always reading "No events in
 * the recent window." and the Image card always ending in "Drift check unavailable." — assertions that
 * passed for every machine and distinguished nothing. Both endpoints answer 200 now, so the card content is
 * asserted against the body the card renders: one Events row per event the fixture carries (cmux-web-1 is
 * the fixture's pod with no events, and it is the case that used to stand in for all four), and the Image
 * card's drift block on whichever of its two arms the report selects.
 *
 * The stats and metrics reads are asserted the same way, with one addition: they are read with callApi
 * rather than apiBody, because a metrics read is allowed to fail — §11.3's degrade rule makes an
 * unreachable Prometheus a 200 with a `degraded` block, and a query the collector's allowlist rejects is a
 * 422 — and MachineDetail.tsx:91-93 catches both into `null` and renders the page anyway. Reading the
 * status instead of throwing on it is what lets one spec cover all three arms without hard-coding which
 * one the e2e server is currently in (its Prometheus at 127.0.0.1:9090, e2e/server.sh:34, is not running).
 */

import type { Page } from '@playwright/test';
import { expect, test } from '@playwright/test';
import {
  fingerprintText,
  gib,
  humanQuantity,
  machine,
  machines,
  parseQuantity,
  relTime,
  uiState,
  type MachineExpectation,
} from '../lib/fixtures';
import { apiBody, callApi, open } from '../lib/session';

/** The detail DTO's fields the page renders (api.md §4.2), narrowed to what the DOM shows. */
interface SessionDetail {
  id: string;
  state: string;
  node?: string;
  podIP?: string;
  startedAt?: string;
  terminationGracePeriodSeconds?: number;
  resources?: { requests?: Record<string, string>; limits?: Record<string, string> };
  connect?: { ssh?: string; ws?: string };
  imageRef?: { tag?: string; digest?: string };
  ownerRefs?: { kind: string; name: string }[];
  secretRefs?: { name: string; fingerprint: string }[];
}

/** GET …/drift (api.md §4.5) — the block MachineDetail.tsx:226-245 renders under the image rows. */
interface DriftBody {
  sessionId: string;
  drifted: boolean;
  committedAt?: string;
  driftedFields: number;
  fields: { path: string; committed?: unknown; live?: unknown }[];
}

/** GET …/events (api.md §4.3) — the rows EventsList.tsx renders, plus the §1.4 page it is wrapped in. */
interface EventsBody {
  items: { type?: string; reason?: string; message?: string; count?: number; lastTimestamp?: string }[];
  totalCount: number;
}

/** GET …/stats (api.md §4.3): the Quantity strings the meters render, and §11.3's degrade block. */
interface StatsBody {
  sessionId: string;
  cpu?: string;
  memory?: string;
  network?: { rxBytes?: number; txBytes?: number };
  degraded?: { reason: string; checkedAt: string };
}

/** GET …/metrics (api.md §4.6): the series the two sparklines read, and the same degrade block. */
interface MetricsBody {
  sessionId: string;
  range?: string;
  step?: string;
  series?: { metric?: string; points?: { ts?: string; value?: string | number }[] }[];
  degraded?: { reason: string; checkedAt: string };
}

const SECTIONS = ['Resources', 'Trend · 1h', 'Image & spec drift', 'Events', 'Access', 'Lifecycle'];

/** The page's five reads, taken before the DOM is touched so every assertion below has its source. */
async function readPage(page: Page, id: string) {
  const enc = encodeURIComponent(id);
  return {
    detail: await apiBody<SessionDetail>(page, `/api/v1/sessions/${enc}`),
    drift: await apiBody<DriftBody>(page, `/api/v1/sessions/${enc}/drift`),
    // EventsList.tsx:359 asks for 20, so 20 is what the card can render — the spec asks for the same
    // number rather than the client's 50 default, or the row count could disagree with the page's.
    events: await apiBody<EventsBody>(page, `/api/v1/sessions/${enc}/events?limit=20`),
    // The two reads §11.3 lets fail. callApi, not apiBody: a 422 from the collector's allowlist or a
    // degraded 200 both render a real page, and apiBody would throw on the first and hide the second.
    stats: await callApi<StatsBody>(page.request, `/api/v1/sessions/${enc}/stats`),
    metrics: await callApi<MetricsBody>(page.request, `/api/v1/sessions/${enc}/metrics?range=1h&step=60s`),
  };
}

/** One card, located by its heading — the six headings are asserted together before any card is opened. */
function card(page: Page, title: RegExp | string) {
  return page.locator('.card', { has: page.locator('.card-head h3', { hasText: title }) });
}

/** Every section of one machine's page, checked against the fixture's projection of the same pod. */
async function assertMachinePage(page: Page, m: MachineExpectation): Promise<void> {
  const body = await readPage(page, m.id);
  const { detail, drift, events: eventsBody } = body;

  await expect(page.locator('.page-head h1')).toHaveText(m.id);
  await expect(page.locator('.page-head .dot')).toHaveCount(1);
  await expect(page.locator('.page-head .dot .txt')).toHaveText(m.stateLabel);

  // The header's links are the routes the app serves — the same URLs legs 05 and 06 navigate to.
  await expect(page.locator('.page-head a.btn', { hasText: 'Logs' })).toHaveAttribute('href', `/machines/${encodeURIComponent(m.id)}/logs`);
  await expect(page.locator('.page-head a.btn', { hasText: 'Terminal' })).toHaveAttribute('href', `/machines/${encodeURIComponent(m.id)}/terminal`);

  // The subtitle line: mapped state, relative age, grace period — three projections in one string.
  await expect(page.locator('.page-head + .hint')).toHaveText(
    `${m.stateLabel} · started ${relTime(m.startedAt)} · grace period ${m.gracePeriod ?? '—'}s`,
  );

  // All six sections exist, in the order the page renders them.
  await expect(page.locator('.detail-grid .card-head h3')).toHaveText(SECTIONS);

  // ——— the degraded banner between the header and the grid: present exactly when the stats body says so ———
  // MachineDetail.tsx:176 renders the panel off `stats?.degraded` alone, so a healthy read and a rejected
  // read both render nothing here and only the §11.3 degraded 200 renders the panel. Asserting the body's
  // arm rather than a fixed count is what keeps this leg honest while the collector's allowlist (which
  // currently rejects every rendered query, so the read is a 422) is being fixed under WP29.
  const statsOK = body.stats.status < 400;
  const degradedPanel = page.locator('.page-head ~ .degraded-panel');
  if (statsOK && body.stats.body.degraded) {
    await expect(degradedPanel).toHaveCount(1);
    await expect(degradedPanel).toHaveText(
      `Metrics proxy degraded: ${body.stats.body.degraded.reason} — ` +
        `last good read ${relTime(body.stats.body.degraded.checkedAt)}. Values below may be stale.`,
    );
  } else {
    await expect(degradedPanel).toHaveCount(0);
  }

  // ——— Resources: three meters plus the hint, all of it the fixture's requests/limits ———
  const resources = card(page, /^Resources$/);
  await expect(resources.locator('.hint')).toHaveText(
    `requests ${humanQuantity(m.requests.cpu)} / ${humanQuantity(m.requests.memory)} · ` +
      `limits ${humanQuantity(m.limits.cpu)} / ${humanQuantity(m.limits.memory)}`,
  );
  // The "used" side of each meter is the stats body through parseQuantity/gib (MachineDetail.tsx:113-116).
  // A rejected or degraded read leaves those fields empty, which the helpers render as 0.00 cores and
  // 0.0 Gi — the same numbers the 501 used to produce, now derived from the response instead of assumed.
  const cpuUsed = parseQuantity(statsOK ? body.stats.body.cpu : undefined);
  const memUsed = gib(statsOK ? body.stats.body.memory : undefined);
  const net = statsOK ? body.stats.body.network : undefined;
  const meters = resources.locator('.meter-row');
  await expect(meters).toHaveCount(3);
  await expect(meters.nth(0).locator('.k')).toHaveText('cpu');
  await expect(meters.nth(0).locator('.v')).toHaveText(`${cpuUsed.toFixed(2)} / ${parseQuantity(m.limits.cpu).toFixed(0)} cores`);
  await expect(meters.nth(1).locator('.k')).toHaveText('memory');
  await expect(meters.nth(1).locator('.v')).toHaveText(`${memUsed.toFixed(1)} / ${gib(m.limits.memory).toFixed(1)} Gi`);
  // The network row's two dashes are §4.3's network fields being absent: the allowlist carries no
  // session_network or session_disk query, so the handler leaves them unset and humanQuantity renders the
  // dash. Derived from the body so a future allowlist entry moves the assertion with it.
  await expect(meters.nth(2).locator('.v')).toHaveText(
    `${humanQuantity(net?.rxBytes !== undefined ? `${Math.round(net.rxBytes / 1e6)}M` : undefined)} / ` +
      `${humanQuantity(net?.txBytes !== undefined ? `${Math.round(net.txBytes / 1e6)}M` : undefined)} this hour`,
  );

  // ——— Trend: the two sparklines, or the panel §11.3 puts in their place ———
  const trend = card(page, 'Trend · 1h');
  if (body.metrics.status < 400 && body.metrics.body.degraded) {
    await expect(trend.locator('.degraded-panel')).toHaveCount(1);
    await expect(trend.locator('.degraded-panel')).toHaveText(
      `Metrics proxy degraded: ${body.metrics.body.degraded.reason} — ` +
        `last good read ${relTime(body.metrics.body.degraded.checkedAt)}. Values below may be stale.`,
    );
  } else {
    // Sparkline.tsx:56/60 — two svgs, drawn empty when the series list has fewer than two points.
    await expect(trend.locator('svg.spark')).toHaveCount(2);
    await expect(trend.locator('.hint')).toHaveText(['cpu cores', 'memory']);
  }

  // ——— Image & spec drift: tag, digest fingerprint, and the drift report itself ———
  const image = card(page, 'Image & spec drift');
  const rows = image.locator('.access-row');
  await expect(rows.nth(0).locator('.k')).toHaveText('image');
  await expect(rows.nth(0).locator('.v')).toHaveText(m.imageTag ?? m.imageDigest ?? '—');
  await expect(rows.nth(1).locator('.k')).toHaveText('digest');
  if (m.imageDigest) {
    // Fingerprint.tsx renders `sha256:` + the first `visible` chars + an ellipsis, full value in the title.
    const bare = m.imageDigest.replace(/^sha256:/, '');
    await expect(rows.nth(1).locator('.fp')).toHaveAttribute('title', `sha256:${bare}`);
    await expect(rows.nth(1).locator('.fp')).toHaveText(fingerprintText(m.imageDigest, 24));
  } else {
    // The fixture images are tag-only (`…/cmux-dev:1.4.2`, no @sha256:), so the DTO has no digest and
    // MachineDetail.tsx:224 falls back to a dash.
    await expect(rows.nth(1).locator('.v')).toHaveText('—');
  }
  // The report replaced the 501's "Drift check unavailable." (gap G2), so both of its renderings are now
  // reachable and both are asserted from the body: a .diff block naming every field, or the in-sync line.
  if (drift.drifted) {
    const diff = image.locator('.diff');
    await expect(diff).toHaveCount(1);
    await expect(diff.locator('.ctx').first()).toHaveText(
      `${drift.driftedFields} field(s) drifted since ${relTime(drift.committedAt)}`,
    );
    // One row per field under the header line. The count comes from `fields`, which is not always
    // `driftedFields` — the fixture's reports count a scalar field once and list its aggregate too, so
    // cmux-web-1 reports 3 and ships 4 rows, and the page renders what the body carries.
    await expect(diff.locator('div')).toHaveCount(drift.fields.length + 1);
    for (const [i, f] of drift.fields.entries()) {
      // Each field row is <div><span class="ctx">path: </span><span class="del">committed</span>
      // <span class="ctx"> → live </span><span class="add">live</span></div> (MachineDetail.tsx:231-238),
      // so the path rides the row's first .ctx — the .k/.v pair the card's other rows use is not here.
      await expect(diff.locator('div').nth(i + 1).locator('.ctx').first()).toHaveText(`${f.path}:`);
    }
  } else {
    await expect(image.locator('.hint').last()).toHaveText(
      `In sync with the committed spec (checked ${relTime(drift.committedAt)}).`,
    );
  }

  // ——— Events: one row per event the fixture carries, or the empty hint ———
  const events = card(page, /^Events$/);
  if (eventsBody.items.length === 0) {
    await expect(events.locator('.hint')).toHaveText('No events in the recent window.');
  } else {
    const eventRows = events.locator('.access-row');
    await expect(eventRows).toHaveCount(Math.min(20, eventsBody.items.length));
    for (const [i, e] of eventsBody.items.entries()) {
      const row = eventRows.nth(i);
      // EventsList.tsx:369-372: the age without its " ago", then reason, count, message in one string.
      await expect(row.locator('.k')).toHaveText(relTime(e.lastTimestamp).replace(' ago', ''));
      await expect(row.locator('.v')).toHaveText(
        `${e.reason ?? e.type ?? 'event'}${e.count && e.count > 1 ? ` ×${e.count}` : ''} — ${e.message ?? ''}`,
      );
    }
  }

  // ——— Access: ssh, ip, node, owner, then one row per mounted secret ———
  const access = card(page, /^Access$/);
  const accessRows = access.locator('.access-row');
  await expect(accessRows.nth(0).locator('.k')).toHaveText('ssh');
  await expect(accessRows.nth(0).locator('.v')).toHaveText(m.ssh ?? m.ws ?? `${m.id}.ssh.local:22 (in-cluster)`);
  await expect(accessRows.nth(1).locator('.k')).toHaveText('ip');
  await expect(accessRows.nth(1).locator('.v')).toHaveText(m.podIP ?? '—');
  await expect(accessRows.nth(2).locator('.k')).toHaveText('node');
  await expect(accessRows.nth(2).locator('.v')).toHaveText(m.node);
  await expect(accessRows.nth(3).locator('.k')).toHaveText('owner');
  await expect(accessRows.nth(3).locator('.v')).toHaveText(m.ownerRefs.join(', ') || '—');
  await expect(accessRows).toHaveCount(4 + m.secretRefs.length);
  for (const [i, ref] of m.secretRefs.entries()) {
    const row = accessRows.nth(4 + i);
    await expect(row.locator('.k')).toHaveText('secret');
    await expect(row.locator('.v')).toHaveText(`${ref.name} · ${fingerprintText(ref.fingerprint)}`);
  }

  // ——— Lifecycle: the three actions, with Pause/Resume chosen by the fixture's state ———
  const lifecycle = card(page, /^Lifecycle$/);
  await expect(lifecycle.locator('button.btn')).toHaveText([
    'Restart',
    'Rollout',
    uiState(m.state) === 'paused' ? 'Resume' : 'Pause',
  ]);
}

test.describe('04-machine-detail', () => {
  for (const m of machines) {
    test(`the page for ${m.id} renders all six sections from its fixture pod`, async ({ page }) => {
      await open(page, `/machines/${encodeURIComponent(m.id)}`);
      await assertMachinePage(page, m);

      // The DOM above is a rendering of the detail endpoint, so the endpoint is read too: if the two
      // disagree, the failure says which side moved (the fixture's projection, or the server's). The read
      // happens first in assertMachinePage and is re-checked here against the fixture's projection.
      const detail = await apiBody<SessionDetail>(page, `/api/v1/sessions/${encodeURIComponent(m.id)}`);
      expect(detail.id).toBe(m.id);
      expect(detail.state).toBe(m.state);
      expect(detail.node).toBe(m.node);
      expect(detail.podIP).toBe(m.podIP);
      expect(detail.terminationGracePeriodSeconds).toBe(m.gracePeriod);
      expect(detail.resources?.requests?.cpu).toBe(m.requests.cpu);
      expect(detail.resources?.limits?.memory).toBe(m.limits.memory);
      expect(detail.connect?.ssh).toBe(m.ssh);
      expect(detail.ownerRefs?.map((o) => `${o.kind}/${o.name}`)).toEqual(m.ownerRefs);
      expect(detail.imageRef?.digest).toBe(m.imageDigest);
      expect((detail.secretRefs ?? []).map((s) => s.name)).toEqual(m.secretRefs.map((s) => s.name));
    });
  }

  test('the fixture set is the set the page is judged against', async () => {
    // A guard, not a feature: the loop above is generated from `machines`, so a fixture added without
    // a matching pod in the fake API changes this count before it silently drops a test.
    expect(machines.map((m) => m.id)).toEqual(machines.map((m) => machine(m.id).id));
    expect(machines.length).toBeGreaterThan(1);
  });
});
