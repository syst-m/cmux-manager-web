/**
 * 26-session-patch-lands — WS1's follow-up to wp-users-rbac's PATCH branch: the fake
 * kube's `handlePatch` merges BOTH shapes the app's only patcher sends
 * (internal/kube/write.go), and this leg proves each one LANDS — read back through
 * the object the store holds, not through the response body alone.
 *
 * The defect this closes. Before the PATCH branch existed, every PATCH answered
 * 200-with-the-unmodified-object (the read path's fall-through), so both app writes
 * were silent no-ops against the fake: the rollout's `kubectl.kubernetes.io/restartedAt`
 * annotation and the scale's `{"spec":{"replicas":N}}`. The first fix merged
 * annotations only and returned early when annotations were absent — a scale patch
 * was still discarded with a 200, the same vacuous-consequence failure mode the
 * coverage audit found in Restart's consequence. This leg grades both:
 *
 *   - **rollout** — POST …/restart is not the patcher (it deletes the pod); the
 *     patcher is POST …/rollout, which stamps the annotation. Read the StatefulSet
 *     back from the fake's store (GET /apis/apps/v1/namespaces/<ns>/statefulsets/<name>)
 *     and assert `metadata.annotations["kubectl.kubernetes.io/restartedAt"]` is set
 *     and moves forward on a second rollout.
 *   - **scale** — POST …/scale?confirm=true (the §4.7 confirm-gated write), then
 *     GET the StatefulSet back and assert `spec.replicas` changed to what was asked.
 *     The boundary the coordinator drew: merging spec.replicas into the STORED OBJECT
 *     is in scope (no controller needed — only a later GET that reflects the write);
 *     synthesising pods in reaction to a replica count is not, and this leg does not
 *     assert pods either way.
 *
 * The read-back is the fake's own store, not the app's informer cache: the assertion
 * is about the PATCH landing in the object the store holds, which is what a later GET
 * (and the app's next read of it) will see. The app's routes are exercised too — the
 * POST goes through the real handler chain (sessionPod → sessionOwner → the patch),
 * so a route that stopped patching would fail here even if the fake were correct.
 *
 * State hygiene: the scale is restored to 1 in the same test that scales it (a
 * paused machine would change later legs' fixture-state assertions), and the
 * annotation is additive — a rollout stamps forward and no leg reads the absence.
 */

import { readFileSync } from 'node:fs';
import { expect, test, type Page } from '@playwright/test';
import { machines, namespace } from '../lib/fixtures';
import { BASE_URL } from '../lib/topology';
import { callApi, open } from '../lib/session';

/**
 * The fake kube's URL, published by server.sh at a fixed pointer (the same mechanism the
 * oidc profile's scratch pointer uses — see server.sh's Env block). The app's own routes
 * never expose spec.replicas or the annotations, so the read-back a PATCH leg needs is
 * the fake's store and nothing else; a run without the pointer skips the read-back legs
 * rather than failing on infrastructure (the POSTs still run, and a PATCH that is a
 * no-op still fails the response assertions where they exist).
 */
function readKubePointer(): string | null {
  try {
    // Two lines: the app's port, then the fake's URL. The port is the guard — the pointer
    // is a fixed path, so a stale pointer from an earlier run on another port would send
    // this leg's read-back to a fake that is no longer the one serving it. A port mismatch
    // reads as "no pointer" and the read-back legs skip, the same as an absent file.
    const [port, url] = readFileSync(`${process.env.TMPDIR ?? '/tmp'}/cmxweb-e2e-kube-url`, 'utf8').trim().split('\n');
    if (!url) return null;
    // The port guard reads the app's OWN address: BASE_URL is the one derivation of it
    // (lib/topology.ts — E2E_BASE_URL wins, else http://HOST:E2E_PORT), so the guard holds
    // under an explicit E2E_BASE_URL too, where E2E_PORT alone would not.
    if (port !== new URL(BASE_URL).port) return null;
    return url;
  } catch {
    return null;
  }
}

/**
 * The pointer, or a loud skip. The first version of this leg branched on a null pointer and let
 * the read-back assertions pass silently — and a mutant of the fake survived that way, green and
 * asserting nothing, because the three webServer entries share the pointer path and the oidc
 * server's write won. A leg whose read-back cannot run SKIPS; it does not pass.
 */
function kubeUrl(): string {
  const url = readKubePointer();
  test.skip(
    url === null,
    `no kube pointer for BASE_URL port ${new URL(BASE_URL).port} — read-back unavailable; skipping rather than passing vacuously`,
  );
  return url as string;
}

/**
 * The machine this leg patches — a fixture StatefulSet's pod, so the owner resolves without
 * setup. Taken from `machines` (the sorted pod list, the same array 03 grades) rather than
 * managerMachineIds, whose first entry is cmux-api-2 — a pod whose StatefulSet carries a
 * higher-ordinal fixture (cmux-api under a replicas-1 set), which makes the owner's
 * read-back ambiguous. cmux-dev-0's owner is cmux-dev, one set, one pod, no ambiguity.
 */
const machine = machines.find((m) => m.id === 'cmux-dev-0')?.id ?? machines[0]!.id;

/** The StatefulSet the pod's ownerReference names — the object both patches land on. */
const STS = machine.replace(/-\d+$/, '');

interface StsBody {
  spec?: { replicas?: number };
  metadata?: { annotations?: Record<string, string> };
}

/** GET the StatefulSet back from the fake's store — the object a later read sees. */
async function getStatefulSet(page: Page): Promise<StsBody> {
  const url = kubeUrl();
  const res = await page.request.get(`${url}/apis/apps/v1/namespaces/${namespace}/statefulsets/${STS}`);
  expect(res.status(), 'the StatefulSet reads back').toBe(200);
  return (await res.json()) as StsBody;
}

test.describe('26-session-patch-lands', () => {
  test('the rollout annotation lands on the stored StatefulSet and moves forward', async ({ page }) => {
    await open(page, '/');

    // Before: the fixture's set carries no restartedAt stamp (the honest null).
    const before = await getStatefulSet(page);
    const stampKey = 'kubectl.kubernetes.io/restartedAt';
    expect(before.metadata?.annotations?.[stampKey] ?? null, 'the fixture set starts unstamped').toBeNull();

    // The rollout: POST …/rollout — the patcher (handleSessionRollout stamps the
    // annotation through RolloutStatefulSet). Not confirm-gated (writeGate's third
    // arm executes directly), so a bare POST runs it.
    const res = await callApi(page.request, `/api/v1/sessions/${encodeURIComponent(machine)}/rollout`, {
      method: 'POST',
    });
    expect(res.status, 'the rollout executes').toBe(200);

    // Read back: the stamp is on the STORED object, and it is a timestamp.
    const after = await getStatefulSet(page);
    const stamped = after.metadata?.annotations?.[stampKey];
    expect(stamped, 'the rollout annotation landed on the stored StatefulSet').toBeTruthy();
    expect(Number.isNaN(Date.parse(stamped as string)), 'the stamp is a parseable timestamp').toBe(false);

    // A second rollout moves it forward — the annotation only moves forward (the
    // plan's own reversibility line), and two rollouts in the same second are the
    // same patch, so assert monotonicity, not inequality.
    const res2 = await callApi(page.request, `/api/v1/sessions/${encodeURIComponent(machine)}/rollout`, {
      method: 'POST',
    });
    expect(res2.status).toBe(200);
    const again = await getStatefulSet(page);
    const stamped2 = again?.metadata?.annotations?.[stampKey];
    expect(Date.parse(stamped2 as string) >= Date.parse(stamped as string), 'the stamp never moves backward').toBe(true);
  });

  test('the scale replicas land on the stored StatefulSet — and restore', async ({ page }) => {
    await open(page, '/');

    // Before: the fixture's set is at 1.
    const before = await getStatefulSet(page);
    expect(before.spec?.replicas, 'the fixture set starts at 1 replica').toBe(1);

    // Scale to 0 (hibernate). §4.7 gates it: a bare POST answers 428, the confirmed
    // replay (?confirm=true) executes — the same three legs the SPA's write() runs.
    const bare = await callApi(page.request, `/api/v1/sessions/${encodeURIComponent(machine)}/scale`, {
      method: 'POST',
      data: { replicas: 0 },
    });
    expect(bare.status, 'a bare scale is confirmation-gated').toBe(428);

    const confirmed = await callApi(
      page.request,
      `/api/v1/sessions/${encodeURIComponent(machine)}/scale?confirm=true`,
      { method: 'POST', data: { replicas: 0 } },
    );
    expect(confirmed.status, 'the confirmed scale executes').toBe(200);

    // Read back: the STORED object carries replicas 0. This is the assertion the
    // annotations-only handlePatch could never pass — a scale patch discarded with
    // a 200 leaves the store at 1 and fails here.
    const after = await getStatefulSet(page);
    expect(after.spec?.replicas, 'the scale replicas landed on the stored StatefulSet').toBe(0);

    // Restore to 1 so later legs read the fixture state they expect.
    const restore = await callApi(
      page.request,
      `/api/v1/sessions/${encodeURIComponent(machine)}/scale?confirm=true`,
      { method: 'POST', data: { replicas: 1 } },
    );
    expect(restore.status).toBe(200);
    const restored = await getStatefulSet(page);
    expect(restored.spec?.replicas, 'the restore lands too').toBe(1);
  });
});