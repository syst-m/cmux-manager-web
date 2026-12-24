/**
 * 19-terminal-persistence — M10's headline, walked end to end: **type, reload, and the same session
 * comes back with its prior output, under the same pid.**
 *
 * Why this leg is the only layer that could carry F97. The resume protocol's failure mode was a
 * reload dialling `?resume=ts_…` and the hub's §13.1 shape check answering 4402 — and every layer
 * below the browser missed it: vitest stubs the socket (the shape check never runs), and the e2e
 * fake answered LIST/GET/watch with no `pods/exec` at all, so no exec stream ever existed to resume
 * (C6, and F97's own commit message names both gaps). The page also *heals* the failure — its 4402
 * handling drops the token and re-dials bare, and the hub's (subject, machine) key-join rejoins the
 * same session — so the terminal kept working while §13.1 never engaged. Persistence surviving on a
 * fallback is exactly what a presence-only assertion cannot see.
 *
 * So this leg asserts the protocol, not just the outcome, in the one form that discriminates:
 *
 *   - the pid is **equal across the reload**, not merely defined. A hub minting a pid per socket
 *     again would define a pid after the reload and fail this equality — the F64-class trap the
 *     wave's mutation list names (asserting `pid !== undefined` passes against exactly that hub).
 *   - the reload opened **exactly one** exec socket, and its URL carried `resume=<the pid>`. The
 *     fallback re-dial is a *second* socket three seconds later; a hub rejecting the token (the F97
 *     grammar reverted) shows up here as a second socket and a reconnect banner, while the terminal
 *     itself still works. Contents and continuity, not presence.
 *   - the marker typed before the reload is **visible after it** — the tmux history the bridge holds,
 *     redrawn into the reloaded page by the resize frame's refresh (the fake's exec bridge).
 *
 * The cleanup half exists because the hub's sessions outlive their sockets by design and §14 caps a
 * subject at two concurrent ones: 06-terminal's loop leaves live sessions behind, and without
 * lib/session.ts's clearTerminalSessions the cap is already spent here.
 */

import { expect, test, type Page } from '@playwright/test';
import { machines } from '../lib/fixtures';
import { clearTerminalSessions, open } from '../lib/session';

/** The machine this leg attaches to — a fixture pod, so the exec resolves without any setup. */
const target = machines.find((m) => m.id === 'cmux-dev-0') ?? machines[0];

/** The pid the terminal's own line names: `attached · session <pid>` / `rejoined · session <pid>`. */
const PID_RE = /session (ts_[0-9a-f]+)/;

/** The xterm surface's rendered rows — the buffer the assertions read. */
function rows(page: Page) {
  return page.locator('.xterm-rows');
}

test.describe('19-terminal-persistence', () => {
  // The harness owns the leaked sessions: every terminal page opened before this file leaves one
  // alive (the hub's design), and the two-session cap would 4409 the first attach below.
  test.beforeEach(async ({ page }) => {
    await open(page, '/');
    await clearTerminalSessions(page);
  });

  test('a typed marker survives a reload under the same pid, on a resume dial the hub resolves', async ({ page }) => {
    // Every exec socket this page opens, with its URL — the reload-phase count is the assertion
    // that separates "the hub resolved the token" from "the page fell back and re-dialled".
    const execUrls: string[] = [];
    page.on('websocket', (ws) => {
      if (ws.url().includes('/ws/exec')) execUrls.push(ws.url());
    });

    // ——— attach, and read the session's identity —————————————————————————————————————————
    await open(page, `/machines/${encodeURIComponent(target.id)}/terminal`);
    // The wait that doubles as the mutation's failure text: no exec frame means the fake's
    // pods/exec bridge did not answer (it bridges to a host tmux under a PTY — a 404 there is the
    // bridge missing, and the page would sit on its reconnect banner instead of a pid).
    await expect(rows(page), 'the exec frame names the session — no frame means the pods/exec bridge did not answer').toContainText('session ts_', {
      timeout: 20_000,
    });
    const pid = PID_RE.exec(await rows(page).innerText())?.[1];
    expect(pid, 'the exec frame names a ts_ row id — the session\'s identity, not a per-socket mint').toBeTruthy();

    // ——— type the marker ——————————————————————————————————————————————————————————————————
    await page.locator('.xterm').click();
    const marker = `WP108_PERSIST_${Date.now().toString(36)}`;
    await page.keyboard.type(`echo ${marker}`);
    await page.keyboard.press('Enter');
    // The command echoes through the PTY and runs; its output lands in the same buffer.
    await expect(rows(page)).toContainText(marker, { timeout: 10_000 });

    // ——— reload: the resume dial —————————————————————————————————————————————————————————
    execUrls.length = 0;
    await page.reload();

    // The same session comes back: same pid (equality, not presence), marker visible (the tmux
    // history redrawn into the fresh xterm by the resize frame's refresh).
    await expect(rows(page)).toContainText(`session ${pid}`, { timeout: 20_000 });
    await expect(rows(page)).toContainText(marker, { timeout: 10_000 });

    // ——— the protocol, not the outcome ————————————————————————————————————————————————————
    // The 4402 fallback re-dials bare after three seconds; a rejected token therefore shows up as a
    // second socket (and a "reconnecting" banner in the buffer) well before this settles. Wait out
    // the fallback window, then demand the one socket the resume dial should have made — carrying
    // the token.
    await page.waitForTimeout(3_500);
    expect(execUrls, 'the reload dialled exec exactly once — a second dial is the 4402 fallback').toHaveLength(1);
    expect(execUrls[0], 'the reload dial carried the session\'s resume token').toContain(`resume=${pid}`);
    await expect(rows(page)).not.toContainText('reconnecting');
  });
});