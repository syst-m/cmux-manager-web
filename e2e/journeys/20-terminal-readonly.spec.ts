/**
 * 20-terminal-readonly — F114: the read-only exec gate, reached in a browser for the first time.
 *
 * `TerminalPage.tsx:167` has rendered a notice for a read-only subject since F104 closed the gate,
 * and a component test asserts the branch. What no layer had was a *subject*: every account the
 * fixture held was `admin` or `member`, so no journey could ever land on the branch and the
 * component test was the only thing standing between the gate and a regression. F114 named that —
 * "the gate is correct; the fixture simply cannot reach it" — and the read-only role itself was
 * never the blocker: `auth.RoleReadOnly` has been in `internal/auth/auth.go` since M3, api.md §2.6's
 * 403-with-requiredRole exists because of it, and `internal/api/ws_test.go` asserts the server-side
 * keystroke drop against it. The gap was one row in one file.
 *
 * What this leg asserts, and why each half is here:
 *
 *   - **the notice renders.** `.empty h3` naming the role requirement, on the same URL 06-terminal
 *     and 19-terminal-persistence attach to. This is the branch, and it is the one F104 shipped
 *     unexercised in a browser.
 *   - **no exec socket is opened.** The client gate is the *reason* the notice exists (F104's own
 *     words: "this notice simply does not hand you a keyboard that cannot type"), so a page that
 *     rendered the notice and dialled anyway would be the defect. Ordering matters here: this
 *     assertion is only non-vacuous *after* the notice assertion, because a page that never loaded
 *     would also have opened no socket.
 *   - **the server refuses the dial anyway.** The two halves are independent and both are worth
 *     stating. The page's gate is UX; `auth/routes.go:173` puts `/api/v1/ws/exec` behind
 *     `RoleMember`, so the same request from the same session answers 403 `forbidden` before the
 *     handler runs. A leg that only checked the DOM would pass against a server that had lost the
 *     route's role, and one that only checked the API would never have noticed the page mounting a
 *     keyboard at all.
 *   - **the contrast.** The admin, on the same URL, gets no notice and a mounted xterm. Without it
 *     the first assertion is compatible with "the terminal page never renders for anyone", which is
 *     a different claim that happens to pass — the repo's standing vacuity rule.
 *
 * What this leg does *not* assert: that the machine is in carol's grant set. It is not — login seeds
 * `cmux-u-carol` and nothing else, so `GET …/sessions/<id>/connect` 404s for her and the page's
 * `conn` stays null. That is why the refusal below goes to the endpoint rather than through the
 * page's own fetches, and it is the honest shape of the leg: the role gate is checked on a machine
 * the subject could not attach to even if the gate were removed.
 */

import { expect, test, type Page } from '@playwright/test';
import { credentials, machines, readOnly } from '../lib/fixtures';
import { apiBody, clearTerminalSessions, open, type MeBody } from '../lib/session';

/** The machine every leg below attaches to — the same fixture pod 06 and 19 use. */
const target = machines.find((m) => m.id === 'cmux-dev-0') ?? machines[0];

/** `/api/v1/ws/exec` — auth/routes.go:173's row, and the only exec endpoint there is. */
const EXEC_PATH = '/api/v1/ws/exec';

/** The error envelope §2.2 gives every failing call; this leg expects one. */
interface ErrorBody {
  error?: { code?: string; message?: string };
}

/** Lenient JSON — a body that is not JSON is itself the finding, and the status assertion above says so. */
function parseJson(text: string): unknown {
  try {
    return JSON.parse(text) as unknown;
  } catch {
    return null;
  }
}

/** Every `/ws/exec` URL the page opened, in order. Empty is the claim; the listener is the proof. */
function watchExecSockets(page: Page): string[] {
  const opened: string[] = [];
  page.on('websocket', (ws) => {
    if (ws.url().includes(EXEC_PATH)) opened.push(ws.url());
  });
  return opened;
}

/** The notice `TerminalPage.tsx:167` renders in place of the xterm surface. */
function notice(page: Page) {
  return page.locator('.empty h3');
}

/** The xterm surface the lazy chunk mounts. 06-terminal proves the chunk resolves, so this is real. */
function xterm(page: Page) {
  return page.locator('.xterm-rows');
}

test.describe('20-terminal-readonly', () => {
  test('a read-only subject is told exec is write-equivalent and gets no keyboard', async ({ page }) => {
    const sockets = watchExecSockets(page);

    // The sign-in is the first claim: F114's whole gap was that no account could produce this
    // subject, so the leg fails here rather than somewhere unrecognisable further down if the
    // fixture row is missing. `logInViaApi` compares the server's role against the fixture's, so a `.readOnly`
    // block that drifted to `member` fails at this line and not at the notice.
    await open(page, `/machines/${encodeURIComponent(target.id)}/terminal`, readOnly.username);

    const me = await apiBody<MeBody>(page, '/api/v1/me');
    expect(me.username, 'the session is the read-only account').toBe(readOnly.username);
    expect(me.role, 'and holds the role the branch keys on').toBe('read-only');

    // ——— the branch —————————————————————————————————————————————————————————————————————
    // The notice, not a blank page and not a keyboard. `.empty` is this branch's own container —
    // the page's only other `.empty` is nothing — so the heading text is the assertion.
    await expect(notice(page), 'the read-only notice renders in place of the terminal').toHaveText(
      'Terminal needs a member or admin role',
    );
    await expect(page.locator('.empty p')).toContainText('Exec is write-equivalent');

    // ——— the client half of the gate ————————————————————————————————————————————————————
    // Ordering is load-bearing: the notice above is what proves the page loaded, so an empty socket
    // list after it means "no dial", not "nothing happened".
    await page.waitForTimeout(1_000);
    expect(sockets, 'the page opened no exec socket — the gate does not hand out a keyboard').toHaveLength(0);
    await expect(xterm(page), 'and the lazy xterm surface never mounted').toHaveCount(0);

    // ——— the server half, which the page cannot fake ——————————————————————————————————————
    // auth/routes.go:173 puts the route behind RoleMember, so the middleware answers before the
    // handler. 403 and not 404 is the discriminating pair: 404 would mean the *machine* is outside
    // carol's grant set (it is) and would say nothing about the role.
    //
    // A raw request and not callApi: callApi throws on a body that is not JSON, and the response to
    // a dial the middleware did *not* refuse is exactly that — the handler's upgrade attempt. That
    // is the failure this assertion exists to catch, so it has to arrive as "expected 403, got …"
    // rather than as a parse error three frames away from the expectation.
    const res = await page.request.get(`${EXEC_PATH}?session=${encodeURIComponent(target.id)}`);
    const text = await res.text();
    expect(
      res.status(),
      'the exec dial is refused on the role — anything else means the route lost its RoleMember gate',
    ).toBe(403);
    const body = parseJson(text) as ErrorBody | null;
    expect(body?.error?.code, 'with the envelope §2.2 gives a role failure').toBe('forbidden');
    expect(
      body?.error?.message ?? '',
      'and names the actual role, so a reader can tell which half failed',
    ).toContain('read-only');
  });

  test('the same URL gives an admin the terminal, so the notice is a role gate and not a broken page', async ({
    page,
  }) => {
    // The hub's sessions outlive their sockets and §14 caps a subject at two concurrent ones, so
    // the cap is cleared for the admin before this leg dials — the same reason 19 opens with it.
    await open(page, '/');
    await clearTerminalSessions(page);

    const sockets = watchExecSockets(page);
    await open(page, `/machines/${encodeURIComponent(target.id)}/terminal`, credentials.username);

    await expect(notice(page), 'an admin gets no notice').toHaveCount(0);
    // 06-terminal is the leg that proves the lazy chunk resolves; here the same mount is the
    // contrast that makes the leg above non-vacuous.
    // `.term .xterm-viewport` is 06-terminal's own mount assertion, reused rather than reinvented.
    await expect(page.locator('.term .xterm-viewport'), 'and the xterm surface mounts')
      .toBeVisible({ timeout: 20_000 });
    await expect
      .poll(() => sockets.length > 0, {
        timeout: 20_000,
        message: 'the admin dialled exec — the gate lets a member-or-admin through',
      })
      .toBe(true);
  });
});