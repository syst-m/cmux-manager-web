/**
 * 25-terminal-tabs — WS1's headline, walked end to end: **two tabs on one machine are two
 * terminals, and each survives a reload with its own content and its own pid.**
 *
 * Why this leg exists at the layer it does. The pre-WS1 hub keyed a session by (subject, machine)
 * — one terminal per machine, and the tmux name derived from the *user* — so every tab attached to
 * the same screen. The key is now subject\x00machine\x00label (?tab=), the row id carries the
 * label, and the tmux name derives from the id: two labelled dials are two sessions with two
 * scrollbacks. No layer below the browser could see the difference: the Go tests pin the hub's
 * invariants (exechub_tabs_test.go), and vitest stubs the socket — but only a real browser typing
 * into a real tmux can show that the two screens are independent and that each comes back after a
 * reload. This leg is that proof, in the one form that discriminates:
 *
 *   - **independence.** Two tabs, different text typed in each; each tab's buffer shows only its
 *     own marker. A hub still collapsing tabs onto one tmux session fails here: both buffers would
 *     carry both markers, or the second tab would show the first's screen.
 *   - **resume per tab.** Reload; both tabs come back — each with its own marker in its own buffer,
 *     and each with the pid its own exec frame named before the reload (equality, not presence:
 *     the F64 trap a fresh mint would define-and-pass).
 *   - **close is local.** Closing one tab kills its terminal (DELETE /terminals/{pid}) and leaves
 *     the other running — its marker is still there, and its socket was never touched.
 *   - **the negative.** A second subject on the same machine dialling the first subject's tab id
 *     does NOT attach to it: the key leads with sub.ID, so the foreign label mints the dialer's own
 *     terminal instead. Graded through the API (the page's own dials are the first subject's) with
 *     the 404-not-403 enumeration ruling in mind: the refusal is "no such terminal", never a
 *     denial that confirms the victim's terminal exists.
 *
 * What this leg cannot grade: §14's cap across tabs. The cap is two sessions per subject and the
 * leg opens exactly two — a third would 4409 by design, and the Go tests (TestExecHubTabLimitIs
 * TheSubjectBudget) pin that; an e2e that opened a third tab and asserted the 4409 would be
 * asserting the cap, which is not this leg's claim.
 */

import { expect, test, type Page } from '@playwright/test';
import { machines, member } from '../lib/fixtures';
import { clearTerminalSessions, logInViaApi, open } from '../lib/session';
import { BASE_URL } from '../lib/topology';

/** The machine this leg attaches to — a fixture pod, so the exec resolves without any setup. */
const target = machines.find((m) => m.id === 'cmux-dev-0') ?? machines[0];

/** One captured exec socket: the URL it dialled and the pids its exec frames named. */
interface CapturedSocket {
  url: string;
  pids: string[];
  /** The ?tab= the dial carried — null on a bare dial. */
  tab: string | null;
}

/** Every exec socket the page opens, in dial order. The listener outlives reloads (it is on the page). */
function captureExec(page: Page): CapturedSocket[] {
  const sockets: CapturedSocket[] = [];
  page.on('websocket', (ws) => {
    if (!ws.url().includes('/ws/exec')) return;
    const captured: CapturedSocket = { url: ws.url(), pids: [], tab: new URL(ws.url()).searchParams.get('tab') };
    sockets.push(captured);
    ws.on('framereceived', (frame) => {
      const payload = frame.payload;
      if (typeof payload !== 'string') return;
      try {
        const parsed = JSON.parse(payload) as { v?: number; type?: string; pid?: string };
        if (parsed.v === 1 && parsed.type === 'exec' && parsed.pid) captured.pids.push(parsed.pid);
      } catch {
        /* a binary frame or a partial — not the exec frame */
      }
    });
  });
  return sockets;
}

/** The attack dial's URL: the victim's tab id and pid, presented by a foreign subject. */
function attackerUrl(session: string, tab: string, resume: string): string {
  // The local profile's own origin (BASE_URL, lib/topology.ts — the same value
  // the page's own dials go to), spelled ws:// the way a browser dial is.
  const wsBase = BASE_URL.replace(/^http/, 'ws');
  return `${wsBase}/api/v1/ws/exec?session=${encodeURIComponent(session)}&tab=${encodeURIComponent(tab)}&resume=${encodeURIComponent(resume)}`;
}

/** The xterm surface's rendered rows — the buffer a marker assertion reads. */
function rows(page: Page) {
  return page.locator('.xterm-rows');
}

/** The tab bar's tab buttons, in order — the selectable tabs, not the + control. */
function tabButtons(page: Page) {
  return page.locator('[role="tablist"] [role="tab"]');
}

/** The "+" control: a sibling of the tab buttons inside the tablist, not a [role="tab"]. */
function newTabButton(page: Page) {
  return page.locator('[role="tablist"] [aria-label="new terminal tab"]');
}

/** The close control on the tab at index i. */
function closeTabButton(page: Page, i: number) {
  return tabButtons(page).nth(i).locator('[aria-label^="close"]');
}

/** Type a marker into the focused terminal and wait for it to render. */
async function typeMarker(page: Page, marker: string): Promise<void> {
  await page.locator('.xterm').click();
  await page.keyboard.type(`echo ${marker}`);
  await page.keyboard.press('Enter');
  await expect(rows(page)).toContainText(marker, { timeout: 15_000 });
}

/** The pid one captured socket's exec frame named — undefined until (or unless) one arrives. */
function pidOf(sock: CapturedSocket | undefined): string | undefined {
  return sock?.pids[0];
}

test.describe('25-terminal-tabs', () => {
  test.beforeEach(async ({ page }) => {
    await open(page, '/');
    await clearTerminalSessions(page);
  });

  test('two tabs are two terminals: independent screens, per-tab resume, local close', async ({ page }) => {
    const sockets = captureExec(page);
    await open(page, `/machines/${encodeURIComponent(target.id)}/terminal`);

    // ——— the first tab attaches ————————————————————————————————————————————————
    await expect
      .poll(() => pidOf(sockets[0]), {
        timeout: 20_000,
        message: 'the first exec frame names the terminal — no frame means the bridge did not answer',
      })
      .toBeTruthy();
    const firstPid = pidOf(sockets[0]) as string;
    expect(firstPid, 'the pid is the hub-minted ts_ row id').toMatch(/^ts_[0-9a-f]+$/);

    // ——— open the second tab ———————————————————————————————————————————————
    await newTabButton(page).click();
    await expect(tabButtons(page)).toHaveCount(2);
    // The second tab's dial is the one carrying a label — the first tab is the
    // keyless terminal (no ?tab=), so the labelled dial is unambiguous even
    // after the array is cleared for the reload below.
    await expect
      .poll(() => sockets.some((s) => s.tab && s.pids.length > 0), {
        timeout: 20_000,
        message: 'the second tab dialled under a label and the hub answered with an exec frame',
      })
      .toBe(true);
    const second = sockets.find((s) => s.tab && s.pids.length > 0) as CapturedSocket;
    const secondPid = second.pids[0];
    expect(secondPid, 'the two tabs are two sessions, not one').not.toBe(firstPid);
    expect(second.tab, 'the second tab dialled under a label').toBeTruthy();

    // ——— independence: different text in each screen —————————————————————————
    const markerA = `TABA_${Date.now().toString(36)}`;
    const markerB = `TABB_${Date.now().toString(36)}`;
    // Tab 1 is the mounted one (the second tab's mount replaced it? no — switching
    // back): click tab 1, type, switch to tab 2, type.
    await tabButtons(page).nth(0).click();
    await typeMarker(page, markerA);
    await tabButtons(page).nth(1).click();
    await typeMarker(page, markerB);

    // Each buffer shows only its own marker: tab 2's screen carries TABB and
    // NOT TABA. (Tab 1's screen is unmounted while tab 2 is active, so the
    // assertion that discriminates is the one on the mounted screen — and the
    // reload below re-opens BOTH and asserts each.)
    await expect(rows(page)).toContainText(markerB);
    await expect(rows(page)).not.toContainText(markerA);

    // ——— reload: both tabs come back, each with its own content and pid ———————
    sockets.length = 0;
    await page.reload();
    // The first tab is the mounted one after the reload.
    await expect
      .poll(() => sockets.some((s) => s.pids.length > 0), {
        timeout: 20_000,
        message: 'the reload dialled exec and the hub answered',
      })
      .toBe(true);
    await expect(rows(page)).toContainText(markerA, { timeout: 15_000 });
    // The resumed pid is the tab's OWN pid from before the reload — equality,
    // not presence: a hub minting per socket would define a pid and fail this.
    const resumedFirst = sockets.find((s) => s.pids.length > 0) as CapturedSocket;
    expect(resumedFirst.pids[0], 'tab 1 resumed its own session').toBe(firstPid);

    // Switch to the second tab and assert the same.
    await tabButtons(page).nth(1).click();
    await expect
      .poll(() => sockets.some((s) => s.tab === second.tab && s.pids.length > 0), {
        timeout: 20_000,
        message: 'the second tab re-dialled under its own label',
      })
      .toBe(true);
    const resumedSecond = sockets.find((s) => s.tab === second.tab && s.pids.length > 0) as CapturedSocket;
    expect(resumedSecond.pids[0], 'tab 2 resumed its own session').toBe(secondPid);
    await expect(rows(page)).toContainText(markerB, { timeout: 15_000 });
    await expect(rows(page)).not.toContainText(markerA);

    // ——— close is local: the other tab survives ———————————————————————————————
    // Close tab 2 (the labelled one — it has a row to delete). The DELETE is the
    // product's kill path: tmux first, row second (terminals.go's order).
    const delResponses: number[] = [];
    page.on('response', (res) => {
      if (res.request().method() === 'DELETE' && res.url().includes('/api/v1/terminals/')) {
        delResponses.push(res.status());
      }
    });
    await closeTabButton(page, 1).click();
    await expect(tabButtons(page)).toHaveCount(1);
    await expect.poll(() => delResponses.length, { timeout: 10_000 }).toBe(1);
    expect(delResponses[0], 'the close DELETEs the row (204) — the tmux kill ran first').toBe(204);
    // The surviving tab is untouched: still attached, still its own screen.
    await expect(rows(page)).toContainText(markerA);
    await expect(rows(page)).not.toContainText(markerB);
  });

  test('a foreign tab id does not attach to another user’s terminal (the negative)', async ({ page, browser }) => {
    // The first subject opens a labelled terminal and learns its pid.
    await open(page, `/machines/${encodeURIComponent(target.id)}/terminal`);
    const sockets = captureExec(page);
    await expect
      .poll(() => sockets.some((s) => s.pids.length > 0), { timeout: 20_000 })
      .toBe(true);
    // Open a labelled tab so the victim's terminal has a label to attack.
    await newTabButton(page).click();
    await expect
      .poll(() => sockets.some((s) => s.tab && s.pids.length > 0), { timeout: 20_000 })
      .toBe(true);
    const victim = sockets.find((s) => s.tab && s.pids.length > 0) as CapturedSocket;
    const victimPid = victim.pids[0];
    const victimTab = victim.tab as string;

    // A SECOND subject — the fixture's member account, a different cookie jar —
    // on the SAME machine, dialling the victim's tab id as its own ?tab= and
    // ?resume=. The key leads with sub.ID, so the attacker's dial cannot resolve
    // the victim's session: it mints (or joins) the attacker's OWN terminal
    // under the same label. The socket is opened from the page itself — the
    // browser's own WebSocket, with the attacker's cookie — so the dial is a
    // real browser dial and the frame it answers is captured by the listener.
    const attackerContext = await browser.newContext();
    const attacker = await attackerContext.newPage();
    await logInViaApi(attacker, member.password, member.username);
    const attackerSockets = captureExec(attacker);
    await attacker.goto(`/machines/${encodeURIComponent(target.id)}/terminal`);
    // The attack dial is refused BEFORE the upgrade for a member whose grant
    // set does not name the victim's namespace — the 404 the enumeration
    // ruling answers with, and the shape the page's own dials get too (alice
    // cannot enumerate cmux-dev-0 at all: the wsSessionPod scope check 404s
    // her pre-upgrade, the same 404 "unknown" and "not yours" share). So the
    // assertion is the DISJUNCTION the ruling states: either the socket never
    // upgrades (the refusal is a plain HTTP 404 and no exec frame ever
    // arrives), or it does and the frame names a pid that is NOT the
    // victim's. Attaching to the victim's terminal is the defect either
    // branch fails on.
    const dialDone = await attacker
      .evaluate(
        (url: string) =>
          new Promise<string>((resolve) => {
            const ws = new WebSocket(url);
            ws.onopen = () => resolve('upgraded');
            ws.onerror = () => resolve('refused');
            ws.onclose = () => resolve('refused');
            // The browser fires onerror before onclose on a refused upgrade;
            // whichever lands first, the verdict is the same.
            setTimeout(() => resolve('timeout'), 12_000);
          }),
        attackerUrl(target.id, victimTab, victimPid),
      )
      .catch(() => 'refused');
    if (dialDone === 'upgraded') {
      await expect
        .poll(() => attackerSockets.some((s) => s.pids.length > 0), { timeout: 15_000 })
        .toBe(true);
      const attackPid = attackerSockets.find((s) => s.pids.length > 0)?.pids[0];
      expect(attackPid, 'the attacker attached the VICTIM’s terminal').not.toBe(victimPid);
    } else {
      // Refused: the socket never opened, so no exec frame could name the
      // victim's terminal — the capture stays empty, and the REST 404 below
      // is the ruling's other half.
      expect(attackerSockets.some((s) => s.pids.length > 0), 'a refused dial still answered').toBe(false);
    }

    // The enumeration ruling, on the REST side: the attacker's GET of the
    // victim's row is 404 — "no such terminal", never a 403 that confirms it
    // exists (the by-id denial is one 404 shape for "missing" and "not yours").
    const res = await attacker.request.get(`/api/v1/terminals/${encodeURIComponent(victimPid)}`);
    expect(res.status(), 'the victim’s row is 404 to a foreign subject').toBe(404);

    await attackerContext.close();
  });
});