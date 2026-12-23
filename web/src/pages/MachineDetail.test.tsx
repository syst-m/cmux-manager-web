/**
 * Render test for `/machines/:name` — the page with the most surface area in
 * the SPA and the most findings against it: M1 (it read `stats.cpuCores` off a
 * schema that says `cpu`), M5 (every field on the wire is optional), B2 (a
 * write answers `XResult | DryRunResponse`), and B4 (the confirmed action must
 * replay under the *same* Idempotency-Key as the dry-run probe).
 *
 * The B4 assertion is the one that pays: it reads the key off both recorded
 * requests and requires them to be identical.
 */

import { beforeEach, describe, expect, it } from 'vitest';
import { Route, Routes } from 'react-router-dom';
import { MachineDetail } from './MachineDetail';
import * as fx from '../test/fixtures';
import { click, mount, res, resetStores, tableWith, text } from '../test/harness';
// The third source: the collector allowlist grades the metric names this page asks for,
// so the page is checked against the Go and not merely against itself (WP38's Tests note).
import machineDetailSrc from './MachineDetail.tsx?raw';
import collectorQueriesSrc from '../../../internal/collector/queries.go?raw';

const page = (
  <Routes>
    <Route path="/machines/:name" element={<MachineDetail />} />
  </Routes>
);

describe('MachineDetail', () => {
  beforeEach(() => resetStores());

  it('skeletons while the detail read is pending, then renders the page', async () => {
    const m = mount(`/machines/${fx.SESSION}`, page);
    // The pre-fetch render: `!detail` is the page's single loading branch.
    expect(m.container.querySelector('.skel-rows[aria-busy="true"]')).toBeTruthy();
    expect(m.container.querySelector('h1')).toBeNull();
    await m.load();
    expect(m.container.querySelector('h1')?.textContent).toBe(fx.SESSION);
    await m.load(); // EventsList mounts now and its own read lands on the second flush
    expect(m.container.querySelector('.skel-rows[aria-busy="true"]')).toBeNull();
    expect(text(m.container)).toContain('BackOff');
  });

  it('renders every card from the fixture responses and fetches exactly the documented reads', async () => {
    const m = mount(`/machines/${fx.SESSION}`, page);
    await m.load();
    await m.load(); // EventsList mounts once the detail arrives, so its read lands on the second flush

    expect([...m.calls.map((c) => `${c.method} ${c.url}`)].sort()).toEqual(
      [
        `GET /api/v1/sessions/${fx.SESSION}`,
        `GET /api/v1/sessions/${fx.SESSION}/drift`,
        `GET /api/v1/sessions/${fx.SESSION}/events?limit=20`,
        `GET /api/v1/sessions/${fx.SESSION}/metrics?range=1h&step=60s`,
        `GET /api/v1/sessions/${fx.SESSION}/stats`,
      ].sort(),
    );

    // Header: the id, the mapped state, the grace period from the detail.
    expect(m.container.querySelector('h1')?.textContent).toBe(fx.SESSION);
    expect(m.container.querySelector('.dot-running')).toBeTruthy();
    expect(text(m.container)).toContain('Running · started');
    expect(text(m.container)).toContain('grace period 30s');

    // M1: the meters read `cpu`/`memory`/`network.rxBytes` — the schema's names.
    const meters = [...m.container.querySelectorAll('.meter-row')].map((n) => ({
      k: n.querySelector('.k')?.textContent,
      v: n.querySelector('.v')?.textContent,
    }));
    expect(meters).toEqual([
      { k: 'cpu', v: '1.50 / 4 cores' },
      { k: 'memory', v: '4.0 / 16.0 Gi' },
      { k: 'net r/w', v: '12M / 9M this hour' },
    ]);
    expect(text(m.container)).toContain('requests 2 / 8Gi · limits 4 / 16Gi');

    // Drift card: the image tag, the digest, and the two drifted fields.
    const body = text(m.container);
    expect(body).toContain('v1.1.0');
    expect(body).toContain('2 field(s) drifted since');
    expect(body).toContain('spec.template.spec.containers[0].resources.limits.cpu');
    expect(body).toContain('metadata.annotations."ade.io/owner"');

    // Events card: the reason, the ×count, the message.
    expect(body).toContain('BackOff ×3');
    expect(body).toContain('Container back-off restarting failed container');

    // Access rows, including the secret refs (M1: `secretRefs[]`, not `keys[]`).
    expect(body).toContain('cmux@10.10.111.139:2222');
    expect(body).toContain('10.42.7.19');
    expect(body).toContain('StatefulSet/cmux-dev-0');
    expect(body).toContain('ssh-key');
    expect(body).toContain('gh-token');
  });

  it('shows the server-computed plan and replays the action under the probe key, with ?confirm=true (B4)', async () => {
    const m = mount(`/machines/${fx.SESSION}`, page);
    await m.load();
    const before = m.calls.length;

    const restart = [...m.container.querySelectorAll('button')].find((b) => b.textContent === 'Restart');
    click(restart as Element);
    await m.load(); // the ?dryRun=true probe resolves

    const dialog = m.container.querySelector('.dialog') as HTMLElement;
    expect(dialog.querySelector('h2')?.textContent).toBe(`Restart ${fx.SESSION}`);
    // The plan lines come from the response, not from a client guess (B7).
    expect(text(dialog)).toContain('podName: cmux-dev-0-0 → cmux-dev-0-0');
    expect(text(dialog)).toContain('The pod restarts in place');

    const confirm = dialog.querySelector('.dialog-actions .btn-primary') as Element;
    expect(confirm.hasAttribute('disabled')).toBe(false);
    click(confirm);
    await m.load();

    expect(m.container.querySelector('.dialog')).toBeNull(); // closed on success

    const probe = m.calls[before];
    const replay = m.calls[before + 1];
    expect(probe.url).toBe(`/api/v1/sessions/${fx.SESSION}/restart?dryRun=true`);
    // The confirmed half carries ?confirm=true — without it the gate answers the replay with the
    // plan again and the action never executes (§4.7).
    expect(replay.url).toBe(`/api/v1/sessions/${fx.SESSION}/restart?confirm=true`);
    // §1.7 — one key per logical operation: the probe and the replay share it.
    expect(probe.headers['idempotency-key']).toBeTruthy();
    expect(replay.headers['idempotency-key']).toBe(probe.headers['idempotency-key']);
    // …and both are cookie-authenticated writes (§2.5).
    expect(replay.headers['x-cmxweb']).toBe('1');
  });

  it('asks the metrics endpoint for names the collector allowlist actually serves (WP38)', () => {
    // The third source: a page that says session_cpu because a fixture says session_cpu
    // proves nothing — the pair is graded against internal/collector/queries.go.
    const asked = [...machineDetailSrc.matchAll(/s\.metric === '([^']+)'/g)].map((m) => m[1]);
    expect(asked.length, 'the page looks up exactly two series names').toBe(2);
    const allowed = new Set([...collectorQueriesSrc.matchAll(/Name:\s*"([^"]+)"/g)].map((m) => m[1]));
    for (const name of asked) {
      expect(allowed.has(name), `${name} is not in the collector allowlist`).toBe(true);
    }
  });

  it('keeps the page up when a secondary read fails', async () => {
    // A degraded metrics proxy must not blank the page (M5's blank-page class):
    // only the detail read is load-bearing, the rest are `.catch(() => null)`.
    const m = mount(
      `/machines/${fx.SESSION}`,
      page,
      tableWith({
        [`GET /api/v1/sessions/${fx.SESSION}/metrics`]: res({ error: { code: 'unavailable', message: 'prom down', requestId: 'r1' } }, { status: 503 }),
        [`GET /api/v1/sessions/${fx.SESSION}/drift`]: res({ error: { code: 'unavailable', message: 'no commit', requestId: 'r2' } }, { status: 503 }),
      }),
    );
    await m.load();
    expect(m.container.querySelector('h1')?.textContent).toBe(fx.SESSION);
    expect(text(m.container)).toContain('Drift check unavailable.');
    expect(m.container.querySelector('.meter-row')).toBeTruthy();
  });

  it('the pause dialog carries the tmux warning — the third filed spec edit (M10)', async () => {
    const m = mount(`/machines/${fx.SESSION}`, page);
    await m.load();
    await m.load();

    const pause = [...m.container.querySelectorAll('button')].find((b) => b.textContent === 'Pause');
    click(pause as Element);
    await m.load(); // the ?dryRun=true probe resolves

    const dialog = m.container.querySelector('.dialog') as HTMLElement;
    // The original half the e2e confirm-dialog journey pins:
    expect(text(dialog)).toContain('Scaled to zero: the machine pauses until resumed.');
    // The filed half: replicas 0 kills the machine's tmux sessions.
    expect(text(dialog)).toContain("Replicas 0 kills the machine's tmux sessions");
    // Its guard is the replicas, not the copy — and it rides beside the `p` the
    // journey's `.dialog-body > p:not(.hint)` locator matches, so it is a div,
    // outside that selector and outside the plan hint's.
    expect(dialog.querySelector('.dialog-body > .pause-note')?.textContent).toContain('hibernate takes the pod');
    expect(dialog.querySelector('.pause-note')?.closest('p')).toBeNull();

    // The pause is the dangerous direction — Confirm wears btn-danger there.
    const confirm = dialog.querySelector('.dialog-actions .btn-danger') as Element;
    click(confirm);
    await m.load();
    expect(m.container.querySelector('.dialog')).toBeNull();
  });

  it('the resume dialog carries no tmux warning — the guard is replicas === 0', async () => {
    // A paused machine: the trigger says Resume, the call is replicas 1 — and
    // the warning belongs to the pause alone. Flip the guard to `=== 1` and this
    // test and the one above fail together: the warning's condition, not its copy.
    const m = mount(
      `/machines/${fx.SESSION}`,
      page,
      tableWith({ [`GET /api/v1/sessions/${fx.SESSION}`]: res({ ...fx.sessionDetail, state: 'paused' }) }),
    );
    await m.load();
    await m.load();

    const resume = [...m.container.querySelectorAll('button')].find((b) => b.textContent === 'Resume');
    click(resume as Element);
    await m.load();

    const dialog = m.container.querySelector('.dialog') as HTMLElement;
    expect(dialog.querySelector('h2')?.textContent).toBe(`Resume ${fx.SESSION}`);
    expect(text(dialog)).toContain('Scaled back up on its committed spec.');
    expect(dialog.querySelector('.pause-note')).toBeNull();
    expect(text(dialog)).not.toContain('tmux sessions');
  });
});
