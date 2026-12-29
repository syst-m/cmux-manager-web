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
 * **One machine, two names — and the leg grades both.** The wizard names a *StatefulSet*
 * (cmux-wp108-1); Kubernetes names its pods <sts>-<ordinal>, so the machine this leg creates is
 * `cmux-wp108-1-0` — and "a machine is a pod" is this product's own convention: the list is pods
 * (sessionSummary's ID is pod.Name), and api.md's examples all carry the ordinal
 * (POST /sessions/cmux-dev-0/…). F109 closed the gap between the two spellings: the {id} routes
 * resolve a StatefulSet name to the pod its set owns (statefulSetPod, beside ownerStatefulSet), so
 * the wizard lands on `/machines/cmux-wp108-1` and the page behind it renders. Two consequences:
 *
 *   - the landing leg asserts the **page**, not the URL: the detail page's heading is the pod the
 *     set materialised and no ErrorPanel is on screen. A spec that graded the URL it navigated to
 *     would grade the navigation and not the render — which is exactly how the ErrorPanel this leg
 *     used to land on went unnoticed.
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
    // Runtime stays cmux, owner seeded from the session. The image field pre-fills the
    // template's default (F110, closed — the pinned newest registry tag); the leg overwrites
    // it with this journey's own reference so the provisioned machine is the fixture's, not
    // the default's. The defaulting itself is pinned in internal/api/provision_test.go and
    // internal/kube/machine_test.go, where the whole body is the subject.
    await page.fill('#machine-image', '10.10.111.134:5000/ade-sandbox/cmux-dev:1.4.2');
    await page.click('button[type="submit"]');

    // The wizard navigates on success (CreateMachine's navigate after the 201) to the name it
    // posted — the StatefulSet's, not the pod's. F109 is what makes the page behind that URL real:
    // the {id} spine resolves the set to the pod it owns, so the landing *renders the machine*.
    // This is the assertion the leg used to skip — it graded the URL it navigated to, which is
    // proof of a navigation and not of a render, and it is how an ErrorPanel on the product's
    // success path went unnoticed until someone read the comment instead of the screen.
    await page.waitForURL(`**/machines/${MACHINE}`, { timeout: 20_000 });
    await expect(page.locator('.page-head h1')).toHaveText(POD, { timeout: 20_000 });
    await expect(page.locator('.error-panel'), "the wizard\u2019s success path lands on a machine, not a failure").toHaveCount(0);

    // The endpoint behind it, read both ways: the pod's name and the set's name are the same
    // machine, and both answer with the pod's id. Read straight, so a rendering bug cannot supply
    // the expectation.
    const detail = await apiBody<SessionDetailBody>(page, `/api/v1/sessions/${encodeURIComponent(POD)}`);
    const bySet = await apiBody<SessionDetailBody>(page, `/api/v1/sessions/${encodeURIComponent(MACHINE)}`);
    expect(bySet.id, "the StatefulSet\u2019s name resolves to the machine").toBe(POD);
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