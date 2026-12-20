/**
 * screenshots.ts — the tracked artifact set (WP23 finding 4).
 *
 * WP12's suite asserted DOM state and wrote its images into `e2e/test-results/`, which is gitignored:
 * reviewing what the app *looks like* meant running it. This module is the part that puts the pictures
 * in the repo, under `e2e/artifacts/`, so a reviewer can read the as-built UI against `docs/mockups/`
 * without a browser — and so wave 10's UI review has something to diff against.
 *
 * **Two widths, both taken from the design documents rather than from Playwright.** `docs/design.md`
 * renders its mockups at 1440px (desktop) and 390px (mobile) and `docs/ux.md` §7 fixes the tiers
 * (mobile <768, tablet 768–1023, desktop ≥1024), so the desktop shot is 1440×900 — the mockup's width,
 * not the 1280×720 the `Desktop Chrome` project runs at — and the mobile shot is 390×844. The project
 * viewport is restored afterwards, so a capture never changes what the assertions that follow it see.
 *
 * **Why the capture lives in `lib/session.ts`'s `open()` and not in each spec.** Every leg already
 * routes through `open(page, path)`; hooking it there means the artifact set is exactly "the pages the
 * suite visits", with no per-spec boilerplate to forget, and the shot is taken on the fresh load —
 * before the test's own clicks mutate the page. `logIn()` is not enough: it navigates to `/` and the
 * specs then navigate on, so only `open()` knows which route is being tested.
 *
 * **Why it is opt-in (`E2E_SHOTS=1`, and `make e2e-shots`).** The committed images must survive the
 * definition-of-done check that `git status --porcelain` is empty after `make e2e`. A screenshot taken
 * on every run cannot promise that: the pages render relative times (`relTime` → "5m ago",
 * `Machines.tsx:150`'s `title` timestamps) that change every minute, so the PNGs would drift and the
 * tree would be permanently dirty. So `make e2e` runs the assertions and writes nothing tracked, and
 * `make e2e-shots` — the same command with one variable set — refreshes the committed set when someone
 * decides the pictures should move. That keeps the artifact deliberate, which is what makes it reviewable.
 */

import { mkdirSync } from 'node:fs';
import { join } from 'node:path';
import type { Page } from '@playwright/test';

/** `E2E_SHOTS=1` turns capture on. Off by default — see the "why it is opt-in" note above. */
export const SHOTS_ENABLED = process.env.E2E_SHOTS === '1';

/** Where the tracked images live; `E2E_ARTIFACTS_DIR` moves them (used by tests of this module). */
export const ARTIFACTS_DIR = process.env.E2E_ARTIFACTS_DIR ?? join(__dirname, '..', 'artifacts');

/** docs/design.md's desktop mockup width, at a 16:10 height. */
export const DESKTOP_VIEWPORT = { width: 1440, height: 900 };
/** docs/design.md's mobile mockup width, at a 390×844 iPhone-class frame (ux.md §7's <768px tier). */
export const MOBILE_VIEWPORT = { width: 390, height: 844 };

const captured = new Set<string>();

/**
 * The file name for one route: `/machines/cmux-dev-0/logs` → `machines-cmux-dev-0-logs`.
 *
 * Derived from the route rather than from the spec's title so two legs that open the same page write
 * the same file, and a route added to `web/src/routes.ts` cannot be captured under a name a reviewer
 * would have to guess. Anything outside `[A-Za-z0-9._-]` becomes `-`, which keeps URL-encoded ids
 * (`%2F`) from producing names git and every filesystem disagree about.
 */
export function shotName(path: string): string {
  return path
    .replace(/^\/+/, '')
    .replace(/[^A-Za-z0-9._-]+/g, '-')
    .replace(/-+$/g, '') || 'root';
}

/**
 * Capture `path` at both design widths. Called from `open()`; a no-op unless `E2E_SHOTS=1`.
 *
 * Each route is captured **once per process** — `03-machines` opens `/machines` in five tests and the
 * five shots would be byte-identical writes to the same two files, so the set is memoised and the
 * suite's runtime does not scale with how many tests a page has.
 */
export async function captureShots(page: Page, path: string): Promise<void> {
  if (!SHOTS_ENABLED) return;
  const base = shotName(path);
  if (captured.has(base)) return;
  captured.add(base);

  mkdirSync(ARTIFACTS_DIR, { recursive: true });
  const restore = page.viewportSize() ?? DESKTOP_VIEWPORT;
  try {
    await page.setViewportSize(DESKTOP_VIEWPORT);
    await page.screenshot({ path: join(ARTIFACTS_DIR, `${base}-desktop.png`), fullPage: true });
    await page.setViewportSize(MOBILE_VIEWPORT);
    await page.screenshot({ path: join(ARTIFACTS_DIR, `${base}-mobile.png`), fullPage: true });
  } finally {
    // The viewport is a page-level side effect; a failed screenshot must not leave the next assertion
    // looking at a 390px layout in a 1440px project.
    await page.setViewportSize(restore).catch(() => undefined);
  }
}
