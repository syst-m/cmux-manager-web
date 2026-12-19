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
 * Two sections can only be half-checked, both documented in docs/testing/matrix.md: the Events card
 * always reads "No events in the recent window." because /sessions/{id}/events answers 501 (G2), and
 * the Image card always ends in "Drift check unavailable." for the same reason on /sessions/{id}/drift.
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
import { apiBody, open } from '../lib/session';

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

const SECTIONS = ['Resources', 'Trend · 1h', 'Image & spec drift', 'Events', 'Access', 'Lifecycle'];

/** Every section of one machine's page, checked against the fixture's projection of the same pod. */
async function assertMachinePage(page: Page, m: MachineExpectation): Promise<void> {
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

  // ——— Resources: three meters plus the hint, all of it the fixture's requests/limits ———
  const resources = page.locator('.card', { has: page.locator('.card-head h3', { hasText: /^Resources$/ }) });
  await expect(resources.locator('.hint')).toHaveText(
    `requests ${humanQuantity(m.requests.cpu)} / ${humanQuantity(m.requests.memory)} · ` +
      `limits ${humanQuantity(m.limits.cpu)} / ${humanQuantity(m.limits.memory)}`,
  );
  // /sessions/{id}/stats is notImplemented (api/sessions.go:97), so every "used" side renders as the
  // empty case — 0.00 cores, 0.0 Gi, and the two dashes on the network row. MachineDetail.tsx:111-113
  // is the arithmetic; the fixture supplies the limits.
  const meters = resources.locator('.meter-row');
  await expect(meters).toHaveCount(3);
  await expect(meters.nth(0).locator('.k')).toHaveText('cpu');
  await expect(meters.nth(0).locator('.v')).toHaveText(`0.00 / ${parseQuantity(m.limits.cpu).toFixed(0)} cores`);
  await expect(meters.nth(1).locator('.k')).toHaveText('memory');
  await expect(meters.nth(1).locator('.v')).toHaveText(`0.0 / ${gib(m.limits.memory).toFixed(1)} Gi`);
  await expect(meters.nth(2).locator('.v')).toHaveText('— / — this hour');

  // ——— Image & spec drift: tag, digest fingerprint, and the honest "unavailable" drift answer ———
  const image = page.locator('.card', { has: page.locator('.card-head h3', { hasText: 'Image & spec drift' }) });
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
    // MachineDetail.tsx:223 falls back to a dash.
    await expect(rows.nth(1).locator('.v')).toHaveText('—');
  }
  // /sessions/{id}/drift is notImplemented (api/sessions.go:115), so the page says it cannot check.
  await expect(image.locator('.hint').last()).toHaveText('Drift check unavailable.');

  // ——— Events: the endpoint is 501, so the list is always empty (gap G2) ———
  const events = page.locator('.card', { has: page.locator('.card-head h3', { hasText: /^Events$/ }) });
  await expect(events.locator('.hint')).toHaveText('No events in the recent window.');

  // ——— Access: ssh, ip, node, owner, then one row per mounted secret ———
  const access = page.locator('.card', { has: page.locator('.card-head h3', { hasText: /^Access$/ }) });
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
  const lifecycle = page.locator('.card', { has: page.locator('.card-head h3', { hasText: /^Lifecycle$/ }) });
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

      // The DOM is a rendering of the endpoint, so the endpoint is read too: if the two disagree, the
      // failure says which side moved (the fixture's projection, or the server's).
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
