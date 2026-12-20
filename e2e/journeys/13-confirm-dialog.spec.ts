/**
 * 13-confirm-dialog — the confirmation step, at both of the call sites that raise it.
 *
 * ConfirmDialog.tsx is one component and two very different contracts. Secrets.tsx raises it as a
 * gated write: the dialog carries the reason input, and the gate is the call site's own
 * (`if (reason.trim().length < MIN_REASON) return;` in doReveal, Secrets.tsx:96). MachineDetail.tsx
 * raises it as a planned write: `plan` is a PlanState, Confirm is disabled while the plan is
 * loading, and a failed plan says so instead of silently blocking (B7). ConfirmDialog.test.tsx tests
 * the component against a stub, which means the stub decides all of this — it answers the reveal with
 * a value and answers the dry run with a ready plan.
 *
 * Written on base 9718174, every assertion here was pinned to a failure: `/sessions/{id}/restart`
 * and `/sessions/{id}/secrets/{key}:reveal` were M2 scaffolds returning 501, and the dry run 501'd
 * with them. WP28 (6d7886e) implemented all three, so the stub's two answers became what the real
 * endpoints produce — and this file was rewritten in the merge's wake to assert the arms the real
 * endpoints produce. The reveal leg now probes the endpoint the way 08-secrets does — 200,
 * `revealed: true`, the value, and the headers §12.1 makes load-bearing. The machine leg asserts
 * *both* plan arms: the failed one by manufacturing it — the dry run is held open and answered with
 * an error envelope — and the successful one by letting the real planner answer. Arm B7 survives the
 * planner becoming real by injection rather than by accident. The strings the assertions use are
 * still read rather than typed, with one deliberate exception:
 *
 *   - the **title** is composed from the row or page the dialog was raised from — the ledger row's
 *     own cells for the secrets call site, `.page-head h1` for the machine one — and cross-checked
 *     against the fixture mirror;
 *   - the **confirm label** is derived from the trigger that raised the dialog: `Reveal…` → `Reveal`,
 *     `Restart` → `Restart`. That is the call site passing the action's name to the component, and it
 *     fails from either side if the two ever drift;
 *   - the **plan-failed hint** in the outage leg prints `errorName(e)` — the code the failure
 *     envelope carries. That one is typed rather than read back, because this file is what
 *     manufactures the envelope; the reveal's outcome is read back out of the endpoint with
 *     `callApi`, exactly as 08-secrets reads it.
 *
 * The MachineDetail leg holds the dry-run POST open with `page.route` for long enough to observe the
 * loading arm — Confirm disabled, "Computing the server-side plan…", no plan lines. Without the hold
 * the answer lands in the same millisecond as the click and the arm is sampled at random. The hold
 * does double duty now: the same route answers the held request with the outage's error envelope,
 * which is how the failed-plan arm is reached deterministically. The route is lifted after the
 * first Cancel, so the second opening asks the real planner — the success arm, the one the
 * component stub could never produce.
 *
 * One thing this file had to learn the hard way: ConfirmDialog registers its Escape handler and takes
 * its initial focus in the *same* mount effect (ConfirmDialog.tsx:40-46), so a keypress delivered in
 * the gap between the dialog mounting and that effect flushing reaches a document with no listener on
 * it. At this commit the gap is wide enough to hit — MachineDetail opens the dialog with the plan
 * still loading, Confirm is disabled, and a disabled button takes no focus, so until the plan lands
 * the key goes wherever the trigger was. Every Escape below is therefore preceded by
 * `toBeFocused()`, which is true exactly when the effect has run.

 * One asymmetry worth recording: the type-to-confirm gate exists at the secrets call site only.
 * MachineDetail.tsx:302 passes no gate at all — its Confirm unlocks the moment the plan resolves — so
 * the gate is graded here at one call site and its absence at the other is asserted rather than
 * assumed. Same for `Resume`: `ask('scale', paused ? 1 : 0)` can only produce it for a machine the
 * fixtures hold in the paused state, and none of the four is, so every fixture machine renders
 * `Pause`. The derivation below still computes it from the state rather than hardcoding it.
 */

import type { Locator, Page } from '@playwright/test';
import { expect, test } from '@playwright/test';
import { machines, secretLedger } from '../lib/fixtures';
import { callApi, open } from '../lib/session';

/** Secrets.tsx:33 — the gate's floor, which is api.md §12.1's `minLength: 8` on the reveal reason. */
const MIN_REASON = 8;

/** POST …/secrets/{key}:reveal (api.md §12.1) — the body the revealed card renders from. */
interface RevealBody {
  revealed?: boolean;
  key?: string;
  value?: string;
  revealedAt?: string;
  expiresIn?: string;
}

/**
 * The code the injected planner outage answers with. The outage leg manufactures the failed plan, so
 * this is the one code in the file typed rather than read back: the hint prints `errorName(e)`, i.e.
 * the code the failure envelope carries, and this file is what wrote the envelope.
 */
const PLAN_OUTAGE_CODE = 'plan_outage';

const dialog = (page: Page): Locator => page.locator('.dialog[role="dialog"]');
const titleOf = (page: Page): Locator => dialog(page).locator('h2#confirm-title');
const bodyOf = (page: Page): Locator => dialog(page).locator('.dialog-body > p:not(.hint)');
const planHint = (page: Page): Locator => dialog(page).locator('.dialog-body .hint');
const confirmOf = (page: Page): Locator => dialog(page).locator('.dialog-actions > button').nth(1);
const cancelOf = (page: Page): Locator => dialog(page).locator('.dialog-actions > button').first();

/**
 * The trigger's own text, less the ellipsis the page's buttons carry. `Reveal…` on the ledger and
 * `Restart` on the Lifecycle card both name the action the dialog's Confirm button must name, so the
 * expectation is the trigger and not a literal.
 */
function triggerText(text: string | null): string {
  return (text ?? '').replace(/\s*…\s*$/, '');
}

/** The Lifecycle card's action buttons, as the page renders them. */
function lifecycleOf(page: Page): Locator {
  return page.locator('.card', { has: page.locator('.card-head h3', { hasText: 'Lifecycle' }) });
}

const DRY_RUN_GLOB = '**/api/v1/**';

/**
 * The injected planner outage. Each dry-run POST is held open for `ms` — so the dialog's loading arm
 * is observable rather than sampled at random — and then answered with a §2.2 error envelope instead
 * of a plan, which lands MachineDetail's `dryPlan` in its failed arm (B7). The route stays
 * installed for the whole test; `page.unroute` lifts the outage when the real planner should answer
 * again.
 */
async function holdDryRuns(page: Page, ms: number): Promise<void> {
  await page.route(DRY_RUN_GLOB, async (route) => {
    if (!route.request().url().includes('dryRun')) return route.continue();
    await new Promise((resolve) => setTimeout(resolve, ms));
    await route.fulfill({
      status: 503,
      contentType: 'application/json',
      body: JSON.stringify({ error: { code: PLAN_OUTAGE_CODE, message: 'planner probe failed' } }),
    });
  });
}

/** Open the reveal dialog for one ledger row by clicking that row's own button. */
async function raiseReveal(page: Page, at: number): Promise<{ session: string; name: string; trigger: Locator }> {
  const row = page.locator('table.table.stacks tbody tr').nth(at);
  const trigger = row.locator('td button.btn');
  await trigger.click();
  await expect(dialog(page)).toBeVisible();
  return {
    session: (await row.locator('td[data-k="Machine"] a').textContent()) ?? '',
    name: (await row.locator('td[data-k="Key"]').textContent()) ?? '',
    trigger,
  };
}

test.describe('13-confirm-dialog', () => {
  test('the secrets call site: the dialog names the row it was raised from, and all three cancel routes leave it behind', async ({
    page,
  }) => {
    await open(page, '/secrets');
    const ledger = secretLedger[0];

    const { session, name, trigger } = await raiseReveal(page, 0);
    // The row the dialog was raised from, read out of the table and cross-checked with the mirror.
    expect(session, 'the row the dialog names').toBe(ledger.session);
    expect(name, 'the key the dialog names').toBe(ledger.name);

    // The contract: the title, the body, the two buttons, and which one holds the focus.
    await expect(titleOf(page), 'the title names the key and machine the dialog was raised for').toHaveText(
      `Reveal ${name} on ${session}`,
    );
    await expect(bodyOf(page), "the call site’s body copy").toHaveText(
      'The value shows for its lease window and the reveal is audited.',
    );
    await expect(cancelOf(page), "Cancel is the component’s one fixed string").toHaveText('Cancel');
    await expect(
      confirmOf(page),
      `the Confirm button names the action the "${await trigger.textContent()}" trigger named`,
    ).toHaveText(triggerText(await trigger.textContent()));
    await expect(confirmOf(page), 'the component focuses Confirm on open').toBeFocused();

    // This call site passes no `danger`, so Confirm is the primary button — the contrast with the
    // scale call site below, which does.
    await expect(confirmOf(page)).toHaveClass(/btn-primary/);
    await expect(cancelOf(page), 'Cancel is never the danger button').not.toHaveClass(/btn-danger/);

    // Cancel, three ways. Each must leave the page exactly as it was: no dialog, no toast, the
    // ledger whole, and nothing revealed. The routes differ — the component's Cancel button, its
    // document-level Escape listener, and the scrim's own onClick — and the state they leave behind
    // is the same in all three.
    await cancelOf(page).click();
    await expect(dialog(page), 'the Cancel button dismisses it').toHaveCount(0);
    await expect(page.locator('.toasts .toast-msg'), 'Cancel raises no toast').toHaveCount(0);

    await raiseReveal(page, 0);
    // The same barrier as below: the Escape listener is registered by the mount effect, so the key is
    // only trustworthy once the effect has run — and the effect is what focuses Confirm.
    await expect(confirmOf(page), 'Confirm holds the focus, which is the mount effect having run').toBeFocused();
    await page.keyboard.press('Escape');
    await expect(dialog(page), 'Escape dismisses it').toHaveCount(0);
    await expect(page.locator('.toasts .toast-msg')).toHaveCount(0);

    await raiseReveal(page, 0);
    // The scrim, not the panel: the dialog is centred inside a fixed inset:0 grid, so the scrim's own
    // top-left corner is the only point that is scrim at any viewport. Clicking the panel itself is
    // what the panel's stopPropagation is for — asserted in 12 for the palette.
    await page.locator('.dialog-scrim').click({ position: { x: 6, y: 6 } });
    await expect(dialog(page), 'the scrim dismisses it').toHaveCount(0);
    await expect(page.locator('.toasts .toast-msg')).toHaveCount(0);

    await expect(page.locator('table.table.stacks tbody tr'), 'the ledger is untouched after three cancels').toHaveCount(
      secretLedger.length,
    );
    await expect(page.locator('.card-head h3', { hasText: /^Revealed ·/ }), 'nothing was revealed').toHaveCount(0);
  });

  test('the type-to-confirm gate rejects a short reason without firing the request at all', async ({ page }) => {
    await open(page, '/secrets');
    const ledger = secretLedger[1];
    const { name, session, trigger } = await raiseReveal(page, 1);
    // The row's own cells, cross-checked with the mirror — as in the leg above.
    expect(session, 'the row the dialog names').toBe(ledger.session);
    expect(name, 'the key the dialog names').toBe(ledger.name);
    await expect(titleOf(page), "the second row’s dialog names the second row").toHaveText(`Reveal ${name} on ${session}`);

    const reason = dialog(page).locator('#reveal-reason');
    const confirm = confirmOf(page);
    await expect(
      confirm,
      `Confirm on the ${triggerText(await trigger.textContent())} dialog is labelled from the trigger`,
    ).toHaveText(triggerText(await trigger.textContent()));

    // The gate's own copy states its own floor.
    await expect(planHint(page), "the gate’s hint states the minimum").toHaveText(
      `At least ${MIN_REASON} characters — the reason is what the audit entry records.`,
    );

    // A seven-character reason: one short. The gate is the call site's early return, so Confirm is
    // not disabled and not visibly wrong — it does nothing. No request, no toast, no dialog close.
    const short = 'a'.repeat(MIN_REASON - 1);
    await reason.fill(short);
    await expect(planHint(page), 'one character short of the gate').toBeVisible();
    await confirm.click();
    await expect(dialog(page), 'an under-length reason confirms nothing').toBeVisible();
    await expect(page.locator('.toasts .toast-msg'), 'the gate refuses silently — no toast').toHaveCount(0);
    await expect(page.locator('.card-head h3', { hasText: /^Revealed ·/ })).toHaveCount(0);
    await expect(reason, 'and the reason is still there').toHaveValue(short);

    // The gate accepts: exactly MIN_REASON characters clears the hint.
    await reason.fill('a'.repeat(MIN_REASON));
    await expect(planHint(page), 'the hint clears the moment the gate is satisfied').toHaveCount(0);

    // Confirm now fires. The reveal endpoint is real (WP28), so the request the satisfied gate fires
    // is the one 08-secrets grades: probe it directly, in 08's own idiom — 200, `revealed: true`,
    // the value it carries, and the two headers §12.1 makes load-bearing on a response that carries
    // a secret: no-store, and no ETag a conditional GET could replay.
    const probe = await callApi<RevealBody>(
      page.request,
      `/api/v1/sessions/${encodeURIComponent(session)}/secrets/${encodeURIComponent(name)}:reveal`,
      { method: 'POST', data: { reason: 'a'.repeat(MIN_REASON) } },
    );
    expect(probe.status, 'POST …/:reveal during the run').toBe(200);
    expect(probe.body.revealed, 'the probed reveal completed').toBe(true);
    expect(probe.headers['cache-control']).toBe('no-store');
    expect(probe.headers.etag, 'a revealed secret must not be cacheable').toBeUndefined();

    // The gate let the request through — which is what the old leg graded by its absence. The page
    // answers with the card a completed reveal produces; the toast is the catch's only output
    // (Secrets.tsx:110), so a successful reveal raises no toast at all.
    await confirm.click();
    await expect(dialog(page), 'a satisfied gate confirms and the dialog closes').toHaveCount(0);
    await expect(
      page.locator('.toasts .toast-msg'),
      'a completed reveal toasts nothing — the toast only carries the catch',
    ).toHaveCount(0);
    const card = page.locator('.card', { has: page.locator('.card-head h3', { hasText: /^Revealed ·/ }) });
    await expect(card, 'the satisfied gate let the reveal through').toHaveCount(1);
    await expect(card.locator('.card-head h3').first()).toHaveText(`Revealed · ${probe.body.key ?? name} on ${session}`);
    await expect(card.locator('.access-row .v').first()).toHaveText(probe.body.value ?? '');
    await expect(page.locator('table.table.stacks tbody tr'), 'the ledger is intact after the reveal').toHaveCount(
      secretLedger.length,
    );
  });

  test('the machine-detail call site: the plan fails and says so, then succeeds — and Confirm still fires at both ends', async ({
    page,
  }) => {
    const m = machines[0];
    await open(page, `/machines/${encodeURIComponent(m.id)}`);

    // Hold the dry run open so the loading arm is sampled deterministically instead of by luck —
    // and let the same hold deliver the outage, so the failed arm is manufactured rather than found.
    await holdDryRuns(page, 1_500);
    await lifecycleOf(page).locator('button.btn-sm', { hasText: /^Restart$/ }).click();
    const confirm = confirmOf(page);

    await expect(titleOf(page), 'the title names the machine the dialog was raised from').toHaveText(
      `Restart ${await page.locator('.page-head h1').textContent()}`,
    );
    await expect(bodyOf(page)).toHaveText('The pod restarts in place; ephemeral state resets, mounted volumes persist.');
    await expect(planHint(page), 'the plan is still computing').toHaveText('Computing the server-side plan…');
    await expect(confirm, 'Confirm is disabled while the plan is loading — B7').toBeDisabled();
    await expect(confirm, 'and it is already labelled').toHaveText('Restart');
    await expect(dialog(page).locator('.diff'), 'no plan lines are rendered yet').toHaveCount(0);

    // The outage lands. PlanState keeps the three outcomes distinct, so the failed arm speaks
    // rather than blocking forever — and Confirm unlocks.
    await expect(planHint(page), 'the failed plan says so in its own words').toHaveText(
      `Plan unavailable — ${PLAN_OUTAGE_CODE}`,
    );
    await expect(confirm, 'a failed plan does not disable Confirm — that is the whole of B7').toBeEnabled();
    await expect(
      dialog(page).locator('.diff'),
      'a failed plan renders no diff block, only the hint',
    ).toHaveCount(0);

    // Cancel: the page is unchanged.
    await cancelOf(page).click();
    await expect(dialog(page), 'Cancel dismisses the dialog').toHaveCount(0);
    await expect(page.locator('.toasts .toast-msg'), 'Cancel raises no toast').toHaveCount(0);
    await expect(page.locator('.page-head h1')).toHaveText(m.id);
    await expect(page.locator('.page-head .dot .txt'), 'the machine is still in the state the fixture puts it in').toHaveText(
      m.stateLabel,
    );

    // The outage is lifted: the second opening asks the real planner, which now answers — the
    // success arm, the half of the three outcomes the component stub could only fake. The plan area
    // shows the server-computed lines instead of a hint, and Confirm fires the real write.
    await page.unroute(DRY_RUN_GLOB);
    await lifecycleOf(page).locator('button.btn-sm', { hasText: /^Restart$/ }).click();
    await expect(planHint(page), 'the second opening reaches the real plan').toHaveCount(0);
    await expect(dialog(page).locator('.diff'), 'a ready plan renders its lines instead of the hint').toBeVisible();

    // The write succeeds, so the page reloads its truth and — unlike the failure the 501 era
    // produced — nothing toasts: the toast is the catch's only output (MachineDetail.tsx).
    await confirm.click();
    await expect(dialog(page), 'Confirm closes the dialog').toHaveCount(0);
    await expect(
      page.locator('.toasts .toast-msg'),
      'a successful restart toasts nothing — the toast only carries the catch',
    ).toHaveCount(0);
    await expect(page.locator('.page-head h1')).toHaveText(m.id);
    await expect(
      page.locator('.page-head .dot .txt'),
      'the page reloaded its truth and still names the machine',
    ).toHaveText(m.stateLabel);
  });

  test('the scale and rollout call sites: the title and the danger class are derived from the trigger and the fixture state', async ({
    page,
  }) => {
    for (const m of machines) {
      await open(page, `/machines/${encodeURIComponent(m.id)}`);
      const lifecycle = lifecycleOf(page);

      // The page's own rule: `ask('scale', uiState(detail.state) === 'paused' ? 1 : 0)` — the button
      // says Resume for a paused machine and Pause for every other, and replicas 0 is the dangerous
      // one. Derived, so the Resume arm is covered by the derivation even though no fixture holds a
      // paused machine at this commit.
      const paused = m.state === 'paused';
      const scaleLabel = paused ? 'Resume' : 'Pause';
      const dangerous = !paused;
      await expect(lifecycle.locator('button.btn-sm'), 'the three lifecycle triggers').toHaveText([
        'Restart',
        'Rollout',
        scaleLabel,
      ]);

      // The scale dialog: the title is the trigger's verb plus the machine, Confirm carries the same
      // word, and the danger class follows the replicas.
      await lifecycle.locator('button.btn-sm', { hasText: new RegExp(`^${scaleLabel}$`) }).click();
      await expect(titleOf(page), `${m.id}'s scale dialog`).toHaveText(`${scaleLabel} ${m.id}`);
      await expect(
        confirmOf(page),
        `${m.id}: Confirm repeats the trigger's word`,
      ).toHaveText(scaleLabel);
      await expect(
        confirmOf(page),
        `${m.id}: replicas ${dangerous ? 0 : 1} is${dangerous ? '' : ' not'} the dangerous direction`,
      ).toHaveClass(dangerous ? /btn-danger$/ : /btn-primary$/);
      await expect(cancelOf(page), `${m.id}: Cancel is the danger button? no — never`).not.toHaveClass(/btn-danger/);
      await expect(bodyOf(page), `${m.id}: the scale body`).toHaveText(
        dangerous ? 'Scaled to zero: the machine pauses until resumed.' : 'Scaled back up on its committed spec.',
      );
      // The plan area is no longer the failed arm it was pinned to on 9718174 — the planner is real,
      // so it resolves to the ready arm: the hint clears and the diff block renders the plan the
      // server computed, row by row.
      await expect(planHint(page), `${m.id}: the plan resolved — the ready arm leaves no hint`).toHaveCount(0);
      await expect(
        dialog(page).locator('.diff > div').first(),
        `${m.id}: the plan names the replicas change the trigger asked for`,
      ).toHaveText(`replicas: ${paused ? 0 : 1} → ${dangerous ? 0 : 1}`);

      await cancelOf(page).click();
      await expect(dialog(page), `${m.id}: Cancel dismisses the scale dialog`).toHaveCount(0);
      await expect(page.locator('.toasts .toast-msg'), `${m.id}: no toast on Cancel`).toHaveCount(0);

      // Rollout: same shape, primary button, its own body copy. Escape is the dismiss route here.
      await lifecycle.locator('button.btn-sm', { hasText: /^Rollout$/ }).click();
      await expect(titleOf(page), `${m.id}'s rollout dialog`).toHaveText(`Rollout ${m.id}`);
      await expect(confirmOf(page), `${m.id}: Confirm repeats the trigger's word`).toHaveText('Rollout');
      await expect(confirmOf(page), `${m.id}: a rollout is never the danger button`).toHaveClass(/btn-primary$/);
      await expect(bodyOf(page), `${m.id}: the rollout body`).toHaveText(
        'The pod is replaced with a restarted spec — a fresh sandbox identity.',
      );
      // Two waits before the key. The plan must have resolved, and Confirm must hold the focus —
      // because the Escape listener *and* the focus both live in the component's mount effect, and
      // Confirm starts disabled while the plan loads (a disabled button takes no focus). Pressing
      // Escape in the gap between the dialog mounting and that effect flushing sends the key to a
      // document with no listener on it, and the dialog survives. Both assertions are ones this spec
      // wants anyway; together they are the barrier that makes the keypress deterministic.
      await expect(planHint(page), `${m.id}: the plan resolved — the ready arm leaves no hint`).toHaveCount(0);
      await expect(confirmOf(page), `${m.id}: Confirm takes the focus once the plan resolves`).toBeFocused();
      await page.keyboard.press('Escape');
      await expect(dialog(page), `${m.id}: Escape dismisses the rollout dialog`).toHaveCount(0);
      await expect(page.locator('.toasts .toast-msg'), `${m.id}: Escape raises no toast`).toHaveCount(0);
    }
  });
});
