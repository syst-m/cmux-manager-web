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
 *     The pid is read off the **wire**, not the buffer: the exec frame is the hub's answer, and
 *     tmux's alternate-screen paint erases everything written before it — including the very
 *     "attached · session …" line the frame produced — from `.xterm-rows`. The frame is the source
 *     of truth; the buffer is a rendering of it.
 *   - the reload opened **exactly one** exec socket, and its URL carried `resume=<the pid>`. The
 *     4402 fallback re-dials bare after three seconds; a hub rejecting the token (the F97 grammar
 *     reverted) shows up here as a second socket and a reconnect banner, while the terminal itself
 *     still works via the key-join. Contents and continuity, not presence.
 *   - the marker typed before the reload is **visible after it** — the tmux history the bridge
 *     holds, redrawn into the reloaded page by the reattach (the fake's exec bridge is a real PTY
 *     around a real tmux server; `new-session -A` reattaches the very shell).
 *
 * What the reload proves rests on one thing the socket alone cannot: the exec session must **outlive
 * the socket**. That was the design (exechub.go's header: "the session outlives its sockets … the
 * stream stays open because tmux holds the shell's bytes") but not the code until WP108 — the
 * stream was dialed on the request context, which cancels when the handler returns, which is what
 * the socket closing does. The fix (context.WithoutCancel at the single ExecStream call site) is
 * what makes the marker below survive; before it, this leg failed at the marker with a fresh, empty
 * terminal, which is the same finding from the other side.
 *
 * The cleanup half exists because the hub's sessions now really do outlive their sockets and §14
 * caps a subject at two concurrent ones: 06-terminal's loop leaves live sessions behind, and
 * without lib/session.ts's clearTerminalSessions the cap is already spent here.
 *
 * F116 gave those sessions an end — a session with no socket attached for wsExecIdleAfter (five
 * minutes, exechub.go) is reaped and its slot returned — and it deliberately does not retire the
 * beforeEach. The reap bounds a leak, it does not prevent one: this suite runs in well under a
 * minute on one worker, so every terminal 06-terminal opened is still holding a slot by the time
 * this file starts. The reaper's own behaviour is guarded in Go, where the clock can be shrunk
 * (internal/api/exechub_test.go's TestExecHubIdleSessionIsReapedAndItsSlotReturns drives the window
 * to 50 ms); waiting five minutes here would not be an assertion, it would be a sleep.
 *
 * What this leg cannot grade is the other half of that lifetime — that a session eventually ends.
 * It grades the half that must NOT happen: the socket dies and the session does not.
 */

import { expect, test, type Page } from '@playwright/test';
import { machines } from '../lib/fixtures';
import { clearTerminalSessions, open } from '../lib/session';

/** The machine this leg attaches to — a fixture pod, so the exec resolves without any setup. */
const target = machines.find((m) => m.id === 'cmux-dev-0') ?? machines[0];

/** One captured exec socket: the URL it dialled, its text frames, and its binary byte count. */
interface CapturedSocket {
  url: string;
  frames: string[];
  /** Bytes of PTY output the socket carried — the bridge's proof it is attached to a live shell. */
  bytes: number;
  /**
   * One entry per received frame, in arrival order, whatever its kind — the F123 ordering ledger.
   * `frames` and `bytes` are aggregate views that cannot say which frame came first; this can:
   * the hub's contract is that the first frame on every exec socket is the `exec` frame, never a
   * PTY byte frame, and only an ordered log can grade that.
   */
  kinds: Array<'text' | 'binary'>;
}

/**
 * F123's wire contract: the socket's first received frame is a text frame, and that frame is the
 * `exec` frame. A terminal that renders bytes before the page knows which session it is watching
 * is the defect this pins — the same shape as F98, seen from the server side.
 */
function expectExecFrameFirst(sock: CapturedSocket, what: string) {
  expect(sock.kinds[0], `${what}: the first frame on the exec socket is text, not PTY bytes (F123)`).toBe('text');
  let parsed: { v?: number; type?: string };
  try {
    parsed = JSON.parse(sock.frames[0]) as { v?: number; type?: string };
  } catch {
    parsed = {};
  }
  expect(parsed.v, `${what}: the first text frame is a v1 frame`).toBe(1);
  expect(parsed.type, `${what}: the first frame is the exec frame (F123)`).toBe('exec');
}

/** The pid one captured socket's exec frame named — undefined until (or unless) one arrives. */
function execPid(sock: CapturedSocket | undefined): string | undefined {
  for (const frame of sock?.frames ?? []) {
    try {
      const parsed = JSON.parse(frame) as { v?: number; type?: string; pid?: string };
      if (parsed.v === 1 && parsed.type === 'exec' && parsed.pid) return parsed.pid;
    } catch {
      /* a binary frame stringified, or a partial — not the exec frame; keep looking */
    }
  }
  return undefined;
}

/** The xterm surface's rendered rows — the buffer the marker assertion reads. */
function rows(page: Page) {
  return page.locator('.xterm-rows');
}

test.describe('19-terminal-persistence', () => {
  // The harness owns the leaked sessions: every terminal page opened before this file leaves one
  // alive (the hub's design, now actually true), and the two-session cap would 4409 the first
  // attach below.
  test.beforeEach(async ({ page }) => {
    await open(page, '/');
    await clearTerminalSessions(page);
  });

  test('a typed marker survives a reload under the same pid, on a resume dial the hub resolves', async ({ page }) => {
    // Every exec socket this page opens, with its URL and frames. The listener outlives the
    // reload (it is on the page, not the document), which is what lets the reload phase count
    // sockets across the navigation. The frames are never filtered on opcode — Playwright 1.66.1
    // reports `opcode === undefined` on framereceived, and a filter on it silently drops everything.
    const sockets: CapturedSocket[] = [];
    page.on('websocket', (ws) => {
      if (!ws.url().includes('/ws/exec')) return;
      const captured: CapturedSocket = { url: ws.url(), frames: [], bytes: 0, kinds: [] };
      sockets.push(captured);
      ws.on('framereceived', (frame) => {
        const payload = frame.payload;
        if (typeof payload === 'string') {
          captured.frames.push(payload);
          captured.kinds.push('text');
        } else {
          captured.kinds.push('binary');
          captured.bytes += (payload as { byteLength?: number; length?: number }).byteLength ?? (payload as { length?: number }).length ?? 0;
        }
      });
    });

    // ——— attach, and read the session's identity off the wire ————————————————————————————
    await open(page, `/machines/${encodeURIComponent(target.id)}/terminal`);
    // The wait that doubles as the mutation's failure text: no exec frame means the fake's
    // pods/exec bridge did not answer (it bridges to a host tmux under a PTY — a 404 there is the
    // bridge missing, and the page would sit on its reconnect banner instead of a pid).
    await expect
      .poll(() => execPid(sockets[0]), {
        timeout: 20_000,
        message: 'the exec frame names the session — no frame means the pods/exec bridge did not answer',
      })
      .toBeTruthy();
    const pid = execPid(sockets[0]) as string;
    // The pid is the ts_ row the hub minted — the durable identity. A per-socket mint (the
    // exec_ ids pre-M10) would define a pid and fail the equality below; this pins the shape too.
    expect(pid, 'the pid is the hub-minted ts_ row id, not a per-socket mint').toMatch(/^ts_[0-9a-f]+$/);
    // F123: the exec frame led the socket — the pump's bytes came after the identity, not before
    // it. Graded off the ordered ledger, not off `frames`, which cannot say what came first.
    expectExecFrameFirst(sockets[0], 'the first attach');

    // The exec frame alone proves the hub answered; the PTY bytes prove the BRIDGE carried one.
    // Without this the mutation that removes the bridge (a named 404 for pods/exec) fails ten
    // seconds later at the marker with a diff full of reconnect banners — the hub mints a session
    // and prints its frame before the pump notices the dial died, so the frame passes and the
    // output never comes. This poll is the leg that fails by name.
    await expect
      .poll(() => sockets[0].bytes > 0, {
        timeout: 10_000,
        message:
          'the exec socket is open but carried no PTY bytes — the pods/exec bridge is not attached to a shell (or is not there)',
      })
      .toBe(true);

    // ——— type the marker ——————————————————————————————————————————————————————————————————
    await page.locator('.xterm').click();
    const marker = `WP108_PERSIST_${Date.now().toString(36)}`;
    await page.keyboard.type(`echo ${marker}`);
    await page.keyboard.press('Enter');
    // The command echoes through the PTY and runs; its output lands in the same buffer.
    await expect(rows(page)).toContainText(marker, { timeout: 10_000 });

    // ——— reload: the resume dial —————————————————————————————————————————————————————————
    sockets.length = 0;
    await page.reload();

    // The wait runs over *all* sockets, not just the first: under a hub that rejects the token the
    // first socket answers nothing and the fallback's bare re-dial is the one that prints — this
    // leg must find the pid wherever it lands and then let the socket count pass verdict.
    await expect
      .poll(() => sockets.map(execPid).find((p) => p !== undefined), {
        timeout: 20_000,
        message: 'the reload dialled exec and the hub answered with an exec frame',
      })
      .toBeTruthy();

    // ——— the protocol, not the outcome ————————————————————————————————————————————————————
    // The 4402 fallback re-dials bare after three seconds; a rejected token therefore shows up as
    // a second socket well before this settles. Wait out the fallback window, then demand the one
    // socket the resume dial should have made — carrying the token, and answered with the same pid.
    await page.waitForTimeout(3_500);
    expect(sockets, 'the reload dialled exec exactly once — a second dial is the 4402 fallback').toHaveLength(1);
    expect(sockets[0].url, 'the reload dial carried the session\'s resume token').toContain(`resume=${pid}`);
    // Equality, not presence: the F64 trap. A hub minting per socket defines a pid here and fails
    // this line — which is the whole point of reading it off the wire.
    const pidAfterReload = execPid(sockets[0]);
    expect(pidAfterReload, 'the session that came back is the session that was there').toBe(pid);
    // F123 again, on the resumed socket: a rejoin is where the ordering gap was widest — the pump
    // has been printing the whole time — so the reopened socket's first frame is the exec frame too.
    expectExecFrameFirst(sockets[0], 'the resumed attach');

    // ——— and the output itself ————————————————————————————————————————————————————————————
    // The tmux history the bridge holds, redrawn into the fresh xterm by the reattach. This is the
    // assertion a fresh-session mint cannot fake: an empty terminal has no marker.
    await expect(rows(page)).toContainText(marker, { timeout: 10_000 });
    await expect(rows(page), 'a resolved token never reaches the reconnect path').not.toContainText('reconnecting');
  });
});