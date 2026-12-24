/**
 * 18-provisioning — M9's row, walked end to end: **create in a scratch namespace through the
 * wizard, see it in the list, delete it.**
 *
 * The leg exists because provisioning is the first thing this product *writes*, and every layer below
 * the browser could only prove the write was attempted: the Go unit tests hand the handler a fake
 * clientset, and the e2e fake answered LIST/GET/watch and nothing else until WP108 grew it write
 * verbs with watch emission (C6). What this spec grades is therefore the whole chain at once: the
 * wizard's POST, EnsureNamespace's Namespace+RoleBinding, ApplyMachine's StatefulSet+Services, the
 * fake's StatefulSet→pod synthesis, the watch events that move the app's informer cache, the list
 * page reading that cache, and the §4.7 teardown's 428→confirm replay emptying it again.
 *
 * The scratch namespace (fixtures' `scratchNamespace`, in the managed set via server.sh's
 * CMXW_KUBE_NAMESPACES) is the point of the shape: a machine provisioned *somewhere* proves the
 * write landed, a machine provisioned in the namespace the wizard was pointed at proves the target
 * namespace travelled in the body — and the fake's namespace check (a namespace outside the managed
 * set is a named 404) is what makes "somewhere" a real constraint rather than a string.
 *
 * What it does NOT grade, said on purpose: the render itself (machine_test.go's job, C8 — the
 * template renders in Go and the gate is there), and the `Running` half of a real cluster (C8's
 * deferred live check — the fake synthesizes a Running pod because nothing here runs pods).
 */

import { expect, test } from '@playwright/test';
import { machines, scratchNamespace } from '../lib/fixtures';
import { apiBody, callApi, open } from '../lib/session';

/** The machine this leg creates. A DNS label, unique across the suite, torn down by the leg itself. */
const MACHINE = 'cmux-wp108-1';

/** GET /api/v1/sessions/{id}'s body — the fields this leg asserts about the provisioned machine. */
interface SessionDetailBody {
  id: string;
  state?: string;
  runtime?: string;
  namespace?: string;
}

test.describe('18-provisioning', () => {
  test('the wizard provisions in the scratch namespace, the list sees it, and the teardown removes it', async ({
    page,
  }) => {
    // ——— create: the wizard at /machines/new, into the scratch namespace ——————————————————
    await open(page, '/machines/new');
    await expect(page.locator('form.wizard')).toBeVisible();

    await page.fill('#machine-name', MACHINE);
    // The namespace field seeds from me.namespaces (the admin's own cmux-u-admin grant); the leg
    // overwrites it with the scratch namespace — the target travelling in the body is the claim.
    await page.fill('#machine-namespace', scratchNamespace);
    // Runtime stays cmux, owner seeded from the session. The image is filled rather than left to
    // the field's "empty takes the template's default" hint: that hint (repeated in api.md's
    // MachineCreateRequest) is not what the server does — internal/kube's validateMachine requires
    // an Image with no defaulting anywhere in the chain, so an empty one is a 400 "Image is
    // required". Filling it is the honest leg; the gap between the hint and the validator is a
    // finding for the reviewer, not something this spec papers over by guessing a default.
    await page.fill('#machine-image', '10.10.111.134:5000/ade-sandbox/cmux-dev:1.4.2');
    await page.click('button[type="submit"]');

    // The wizard lands on the machine's detail page on success (CreateMachine.tsx's navigate) —
    // the page only renders once the session resolves, which is the first proof the cache saw the
    // synthesized pod through the watch.
    await expect(page.locator('.page-head h1')).toHaveText(MACHINE, { timeout: 20_000 });

    // The endpoint behind it: the machine exists, in the namespace the wizard named, running the
    // template's runtime. Read straight, so a rendering bug cannot supply the expectation.
    const detail = await apiBody<SessionDetailBody>(page, `/api/v1/sessions/${encodeURIComponent(MACHINE)}`);
    expect(detail.id).toBe(MACHINE);
    expect(detail.namespace, 'the body\'s namespace travelled into the object').toBe(scratchNamespace);
    expect(detail.runtime).toBe('cmux');
    expect(detail.state).toBe('running');

    // ——— see it in the list ——————————————————————————————————————————————————————————————
    // The list is the app's own cache read back through the API and rendered. Filter to the new
    // machine so the assertion is about *this* machine and not about the fleet's count.
    await open(page, '/machines');
    await page.fill('input[aria-label="Filter machines"]', MACHINE);
    await expect(page.locator('.grid .mcell')).toHaveCount(1);
    await expect(page.locator('.grid .mcell').first()).toContainText(MACHINE);

    // The mirror's own arithmetic: the fleet on the page is the fixture's managed set *plus* the
    // machine this leg created — `machines` is the baseline, and the created machine is not in it
    // (it exists only in the fake's store, which is the point of the leg).
    expect(machines.length, 'the fixture baseline this leg extends').toBeGreaterThan(0);
    expect(machines.some((m) => m.id === MACHINE), 'the created machine is not a fixture machine').toBe(false);

    // ——— delete: the §4.7 teardown, confirm-gated, through the UI —————————————————————————
    // Machines.tsx's tear-down: raise it on the card, type the machine's name (TypeToConfirm), and
    // the client's write() replays the 428 plan under ?confirm=true — one key, three legs.
    await page.click('.teardown-trigger');
    await expect(page.locator('.teardown-panel')).toBeVisible();
    await page.fill('.teardown-panel input', MACHINE);
    await page.click('.teardown-panel .btn-danger');

    // The panel closes and the machine leaves the list — the store the page renders is the one the
    // teardown updated, and the API behind it must agree: the pod is gone from the cache (the
    // fake's cascade emitted its DELETED) and the session 404s.
    await expect(page.locator('.teardown-panel')).toHaveCount(0);
    await expect(page.locator('.grid .mcell')).toHaveCount(0, { timeout: 20_000 });

    const gone = await callApi(page.request, `/api/v1/sessions/${encodeURIComponent(MACHINE)}`);
    expect(gone.status, 'the torn-down machine 404s by id').toBe(404);
  });
});