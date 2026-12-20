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
 * The rest of the leg is the page's own contract: the header names the machine and the bar carries the
 * connect line. That line used to be the 501's fallback — `ws/exec` with no host appended, because
 * /connect (sessions.go:108) never answered and TerminalPage.tsx:39 renders the `· host:port` half only
 * from a ConnectInfo. WP28 implemented the endpoint, so the bar now carries the real address and the
 * spec derives it from the connect body instead of pinning the fallback string: `ws/exec · host:port`
 * when the machine has an ssh endpoint, plain `ws/exec` when it does not (orca-ml-0 is the fixture's
 * orca pod, and it is the case the old assertion accidentally covered for all four machines). The
 * known-hosts guidance the same body carries is asserted too — it is the page's only other read-derived
 * text, and it is the half of §4.4 that used to be unreachable.
 */

import { expect, test } from '@playwright/test';
import { machines } from '../lib/fixtures';
import { apiBody, open } from '../lib/session';

const target = machines[0];

/** GET …/connect (api.md §4.4) — the bar's host:port and the known-hosts paragraph below the term. */
interface ConnectBody {
  sessionId: string;
  ssh?: { host?: string; port?: number; user?: string; command?: string };
  inCluster?: { dns?: string; sshPort?: number; wsPort?: number };
  knownHosts?: { note?: string; fix?: string };
}

/** The bar's text for one connect body — TerminalPage.tsx:39's template, applied to the response. */
function barText(conn: ConnectBody): string {
  return `ws/exec${conn.ssh?.host ? ` · ${conn.ssh.host}:${conn.ssh.port}` : ''}`;
}

test.describe('06-terminal', () => {
  test('the lazy xterm chunk loads and the bar carries the connect endpoint\'s answer', async ({ page }) => {
    await open(page, `/machines/${encodeURIComponent(target.id)}/terminal`);

    await expect(page.locator('.page-head h1')).toHaveText(target.id);
    await expect(page.locator('.page-head .hint')).toHaveText('terminal');

    // The connect body the page fetched (TerminalPage.tsx:24), read directly so the bar's text has a
    // source: the endpoint's projection is checked here, the page's rendering of it below.
    const conn = await apiBody<ConnectBody>(page, `/api/v1/sessions/${encodeURIComponent(target.id)}/connect`);
    expect(conn.sessionId).toBe(target.id);
    expect(conn.ssh?.host).toBe(target.podIP); // the ssh host is the pod IP, §4.4's in-cluster address

    // The bar: the machine's name, a spacer, and the connect hint — `ws/exec` plus the host the endpoint
    // named, and the known-hosts note in the title attribute (TerminalPage.tsx:38).
    await expect(page.locator('.term-bar')).toContainText(target.id);
    await expect(page.locator('.term-bar .ctl')).toHaveText(barText(conn));
    await expect(page.locator('.term-bar .ctl')).toHaveAttribute('title', conn.knownHosts?.note ?? 'exec via pods/exec');

    // The Suspense boundary resolved: xterm mounted into its host div, which means the chunk was
    // fetched from the Go server and executed. This is the assertion the leg exists for.
    await expect(page.locator('.term')).toBeVisible();
    await expect(page.locator('.term .xterm-viewport')).toBeVisible();

    // The known-hosts paragraph below the terminal (TerminalPage.tsx:51-55): the note and the fix command
    // the endpoint supplies, which is §4.4's "host key changes on pod replacement unless restored".
    if (conn.knownHosts?.note && conn.knownHosts.fix) {
      await expect(page.locator('.hint').last()).toHaveText(`${conn.knownHosts.note} ${conn.knownHosts.fix}`);
    }
  });

  test('the route renders for every fixture machine, not just the first', async ({ page }) => {
    // The lazy chunk is fetched once and cached by the browser; navigating each machine proves the
    // route resolves for ids that need URL encoding as well as plain ones. open() re-authenticates
    // each time — a fresh page has no cookie, and an anonymous GET / is the 401 envelope, not the SPA.
    for (const m of machines.slice(1)) {
      await open(page, `/machines/${encodeURIComponent(m.id)}/terminal`);
      await expect(page.locator('.page-head h1')).toHaveText(m.id);
      // Per machine, from that machine's own connect body: the cmux pods get `· ip:2222`, the orca pod
      // keeps the bare `ws/exec` because §4.4 gives it an in-cluster ws address and no ssh one.
      const conn = await apiBody<ConnectBody>(page, `/api/v1/sessions/${encodeURIComponent(m.id)}/connect`);
      expect(conn.sessionId).toBe(m.id);
      await expect(page.locator('.term-bar .ctl')).toHaveText(barText(conn));
    }
  });
});
