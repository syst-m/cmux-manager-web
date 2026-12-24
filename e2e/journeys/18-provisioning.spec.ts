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
 * **The machine's name is the pod's, not the wizard's.** The wizard names a *StatefulSet*
 * (cmux-wp108-1); Kubernetes names its pods <sts>-<ordinal>, so the machine this leg creates is
 * `cmux-wp108-1-0` — and "a machine is a pod" is this product's own convention: the list is pods
 * (sessionSummary's ID is pod.Name), the {id} routes address pods (sessionPod → GetPod, exact),
 * and api.md's examples all carry the ordinal (POST /sessions/cmux-dev-0/…). Two consequences the
 * spec walks around rather than papers over:
 *
 *   - the wizard's landing page is the StatefulSet's name, which is not a pod — it lands on an
 *     ErrorPanel, and this leg proves success by the URL it navigated to instead. The landing is
 *     a filed follow-up, not an assertion here: grading the quirk would grade the bug.
 *   - the teardown below types the *pod's* name into TypeToConfirm, because that is the machine
 *     the panel names — and the teardown deletes the StatefulSet the pod's ownerReference carries
 *     (ownerStatefulSet), not the string typed: the wrong-name teardown this leg would otherwise
 *     have met is the bug WP108's first end-to-end write fixed.
 *
 * What it does NOT grade, said on purpose: the render itself (machine_test.go's job, C8 — the
 * template renders in Go and the gate is there), and the `Running` half of a real cluster (C8's
 * deferred live check — the fake synthesizes a Running pod because nothing here runs pods).
 */

import { expect, test } from '@playwright/test';
import { machines, scratchNamespace } from '../lib/fixtures';
import { apiBody, callApi, open } from '../lib/session';

/** The name typed into the wizard — the StatefulSet's name. */
const MACHINE = 'cmux-wp108-1';

/** The machine as the product knows it: the pod the StatefulSet materialises. */
const POD = `${MACHINE}-0`;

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
    // the field's "empty takes the template's default" hint: that hint (repeated in openapi's
    // MachineCreateRequest) is not what the server does — internal/kube's validateMachine requires
    // an Image with no defaulting anywhere in the chain, so an empty one is a 400 "Image is
    // required". Filling it is the honest leg; the gap between the hint and the validator is a
    // finding for the reviewer, not something this spec papers over by guessing a default.
    await page.fill('#machine-image', '10.10.111.134:5000/ade-sandbox/cmux-dev:1.4.2');
    await page.click('button[type="submit"]');

    // The wizard navigates on success (CreateMachine's navigate after the 201). The URL it lands
    // on is the StatefulSet's name — see the header: the detail page behind it 404s because the
    // machine is the pod. The navigation itself is the success proof this leg reads; grading the
    // landing page would grade the bug.
    await page.waitForURL(`**/machines/${MACHINE}`, { timeout: 20_000 });

    // The endpoint behind it: the machine exists, in the namespace the wizard named, running the
    // template's runtime. Read straight, so a rendering bug cannot supply the expectation.
    const detail = await apiBody<SessionDetailBody>(page, `/api/v1/sessions/${encodeURIComponent(POD)}`);
    expect(detail.id).toBe(POD);
    expect(detail.namespace, 'the body\'s namespace travelled into the object').toBe(scratchNamespace);
    expect(detail.runtime).toBe('cmux');
    expect(detail.state).toBe('running');

    // ——— see it in the list ——————————————————————————————————————————————————————————————
    // The list is the app's own cache read back through the API and rendered. Filter to the
    // created machine (the filter is a substring match, so the StatefulSet's name finds its pod)
    // so the assertion is about *this* machine and not about the fleet's count.
    await open(page, '/machines');
    await page.fill('input[aria-label="Filter machines"]', MACHINE);
    await expect(page.locator('.grid .mcell')).toHaveCount(1);
    await expect(page.locator('.grid .mcell').first()).toContainText(POD);

    // The mirror's own arithmetic: the fixture baseline this leg extends, and the created machine
    // is not in it (it exists only in the fake's store, which is the point of the leg).
    expect(machines.length, 'the fixture baseline this leg extends').toBeGreaterThan(0);
    expect(machines.some((m) => m.id === POD), 'the created machine is not a fixture machine').toBe(false);

    // ——— delete: the §4.7 teardown, confirm-gated, through the UI —————————————————————————
    // Machines.tsx's tear-down: raise it on the card, type the machine's name (TypeToConfirm —
    // the pod's, the machine the panel names), and the client's write() replays the 428 plan
    // under ?confirm=true — one key, three legs. The delete resolves the pod's ownerReference to
    // the StatefulSet it really belongs to; the fake cascades the pod with the set.
    await page.click('.teardown-trigger');
    await expect(page.locator('.teardown-panel')).toBeVisible();
    await page.fill('.teardown-panel input', POD);
    await page.click('.teardown-panel .btn-danger');

    // The panel closes and the machine leaves the list — the store the page renders is the one the
    // teardown updated, and the API behind it must agree: the pod is gone from the cache (the
    // fake's cascade emitted its DELETED) and the session 404s.
    await expect(page.locator('.teardown-panel')).toHaveCount(0);
    await expect(page.locator('.grid .mcell')).toHaveCount(0, { timeout: 20_000 });

    const gone = await callApi(page.request, `/api/v1/sessions/${encodeURIComponent(POD)}`);
    expect(gone.status, 'the torn-down machine 404s by id').toBe(404);
  });
});