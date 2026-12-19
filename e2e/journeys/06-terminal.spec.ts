/**
 * 06-terminal — the route that only a browser can prove.
 *
 * TerminalPage lazy-loads its xterm surface (`import('../components/Terminal')`, TerminalPage.tsx:16),
 * which vite splits into its own chunk — `assets/Terminal.js` in web/dist, embedded into the binary
 * next to the main bundle. A dynamic import is exactly the thing a jsdom test cannot verify: the URL
 * the chunk resolves to, the path the Go asset handler serves it from, and whether it executes are all
 * invisible to a render test that stubs the component away. If the chunk 404s, the Suspense fallback
 * stays on screen and every component test still passes.
 *
 * The rest of the leg is the page's own contract: the header names the machine, the bar carries the
 * connect line, and the connect endpoint's 501 (sessions.go:108) shows up as the bar's fallback text —
 * `ws/exec` with no host appended, because ConnectInfo never arrived.
 */

import { expect, test } from '@playwright/test';
import { machines } from '../lib/fixtures';
import { callApi, open } from '../lib/session';

const target = machines[0];

test.describe('06-terminal', () => {
  test('the lazy xterm chunk loads and mounts, and the bar falls back to the bare exec hint', async ({ page }) => {
    await open(page, `/machines/${encodeURIComponent(target.id)}/terminal`);

    await expect(page.locator('.page-head h1')).toHaveText(target.id);
    await expect(page.locator('.page-head .hint')).toHaveText('terminal');

    // The bar: the machine's name, a spacer, and the connect hint. TerminalPage.tsx:39 renders
    // `ws/exec` plus `· host:port` only when ConnectInfo arrived — and /connect is 501, so it did not.
    await expect(page.locator('.term-bar')).toContainText(target.id);
    await expect(page.locator('.term-bar .ctl')).toHaveText('ws/exec'); // Playwright normalises whitespace, so the JSX's trailing space is not compared

    const { status, body } = await callApi<{ error?: { code?: string } }>(
      page.request,
      `/api/v1/sessions/${encodeURIComponent(target.id)}/connect`,
    );
    expect(status).toBe(501);
    expect(body.error?.code).toBe('not_implemented');

    // The Suspense boundary resolved: xterm mounted into its host div, which means the chunk was
    // fetched from the Go server and executed. This is the assertion the leg exists for.
    await expect(page.locator('.term')).toBeVisible();
    await expect(page.locator('.term .xterm-viewport')).toBeVisible();
  });

  test('the route renders for every fixture machine, not just the first', async ({ page }) => {
    // The lazy chunk is fetched once and cached by the browser; navigating each machine proves the
    // route resolves for ids that need URL encoding as well as plain ones. open() re-authenticates
    // each time — a fresh page has no cookie, and an anonymous GET / is the 401 envelope, not the SPA.
    for (const m of machines.slice(1)) {
      await open(page, `/machines/${encodeURIComponent(m.id)}/terminal`);
      await expect(page.locator('.page-head h1')).toHaveText(m.id);
      await expect(page.locator('.term-bar .ctl')).toHaveText('ws/exec');
    }
  });
});
