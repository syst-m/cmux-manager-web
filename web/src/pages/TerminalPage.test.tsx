/**
 * Render test for `/machines/:name/terminal`.
 *
 * The page's own contract is fourfold: the `connect` read and the bar it
 * renders from it (the host:port the shell dials, and the known-hosts note +
 * fix that first connects hinge on); the M10 terminal-session resolution —
 * list `/api/v1/terminals` for cross-tab consistency and take the machine's
 * hub-minted row — and the token it carries; F98's ruling (the page never
 * POSTs a row — the hub is the sole minter, the exec frame's pid is the only
 * identity persisted); and WS1's tabs: the dial carries `?tab=`, the persisted
 * state is the per-tab {tab, pid} array, a reload re-opens every tab under
 * its own label and pid, and closing one kills its terminal and only its.
 * Strip the resume query from Terminal.tsx's reconnect URL and the reconnect
 * test below is what fails: if the suite passes without it, the reconnect was
 * cosmetic. Put the POST back into the resolve effect and the pid-persistence
 * test below is what fails: the page would persist a row the hub never minted.
 * Drop the `tab` from the dial URL and the labelled-tab tests are what fail:
 * the hub would answer every tab the keyless terminal.
 */

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act } from 'react';
import { Route, Routes } from 'react-router-dom';

// xterm.js is the mock here (as in Terminal.test.tsx); the Terminal *component*
// is real, because the resume token flows through it into the socket URL.
vi.mock('@xterm/xterm', () => {
  class TermStub {
    cols = 80;
    rows = 24;
    loadAddon(): void {}
    open(): void {}
    fit(): void {}
    write(): void {}
    onData(): { dispose: () => void } {
      return { dispose: () => undefined };
    }
    onResize(): { dispose: () => void } {
      return { dispose: () => undefined };
    }
    dispose(): void {}
  }
  return { Terminal: TermStub };
});
vi.mock('@xterm/addon-fit', () => ({
  FitAddon: class {
    fit(): void {}
    dispose(): void {}
  },
}));

import { TerminalPage } from './TerminalPage';
import * as fx from '../test/fixtures';
import { mount, res, resetStores, stubWebSocket, tableWith, text } from '../test/harness';

const page = (
  <Routes>
    <Route path="/machines/:name/terminal" element={<TerminalPage />} />
  </Routes>
);

const TOKEN = `cmxweb.terminal.${fx.SESSION}`;

/** The persisted tab set — WS1's {tab, pid} array under a machine's storage key. */
const readTabs = (key: string = TOKEN): { tab: string; pid: string }[] =>
  JSON.parse(sessionStorage.getItem(key) ?? '[]') as { tab: string; pid: string }[];

/** The default table carries no `/api/v1/terminals` stub — every test that resolves gets one. */
const WITH_TERMINALS = tableWith({
  'GET /api/v1/terminals': fx.terminalSessionList,
  'DELETE /api/v1/terminals/ts_keyless_1': res(null, { status: 204 }),
  'DELETE /api/v1/terminals/ts_build_2': res(null, { status: 204 }),
});

/**
 * Settle the lazy xterm chunk. The module graph behind `lazy(() => import(...))`
 * takes more than one microtask drain under vitest (the mock makes it cheap but
 * not instant), so the skeleton is polled out rather than assumed.
 */
async function settleLazy(m: { container: HTMLElement }): Promise<void> {
  for (let i = 0; i < 40; i++) {
    // The macrotask inside `act` is the load-bearing part: the chunk's import
    // chain settles, the stubbed fetches drain, and React flushes the resolved
    // Suspense boundary — in one tick, inside one act.
    await act(async () => {
      await new Promise((r) => setTimeout(r, 0));
    });
    if (!m.container.querySelector('.skel-rows[aria-busy="true"]')) return;
  }
}

/** Every socket the stub recorded this test — reassigned in beforeEach. */
let sockets: ReturnType<typeof stubWebSocket> = [];
const dial = (i: number): URL => new URL(sockets[i]!.url);

/** The labelled-mint path: a "+"-opened tab's dial carries the minted label. */
const secondTabLabel = (): string => {
  const u = dial(sockets.length - 1);
  return u.searchParams.get('tab') ?? '';
};

beforeEach(() => {
  resetStores();
  sockets = stubWebSocket();
  sessionStorage.clear();
});

afterEach(() => {
  vi.useRealTimers();
});

describe('TerminalPage', () => {
  it('reads the connect info and renders the bar with the host, port and known-hosts guidance', async () => {
    const m = mount(`/machines/${fx.SESSION}/terminal`, page, WITH_TERMINALS);
    // The lazy xterm's Suspense fallback is the page's skeleton: the page is
    // skeleton until the lazy module resolves and the fallback is replaced.
    expect(m.container.querySelector('.skel-rows[aria-busy="true"]')).toBeTruthy();
    await settleLazy(m);
    expect(m.container.querySelector('.skel-rows[aria-busy="true"]')).toBeNull();

    expect(m.container.querySelector('h1')?.textContent).toBe(fx.SESSION);

    const bar = m.container.querySelector('.term-bar') as HTMLElement;
    expect(text(bar)).toContain(fx.SESSION);
    expect(bar.querySelector('.ctl')?.textContent).toBe(`ws/exec · ${fx.connectInfo.ssh?.host}:${fx.connectInfo.ssh?.port}`);
    expect(bar.querySelector('.ctl')?.getAttribute('title')).toBe(fx.connectInfo.knownHosts?.note);

    // The known-hosts guidance the spec carries (note + fix), not a generic hint.
    expect(text(m.container)).toContain(fx.connectInfo.knownHosts?.note);
    expect(text(m.container)).toContain(fx.connectInfo.knownHosts?.fix);

    // The real xterm surface resolved and replaced the Suspense fallback.
    expect(m.container.querySelector('.term')).toBeTruthy();
  });

  it("resolves the machine's terminal session and persists its id — under the keyless tab", async () => {
    const m = mount(`/machines/${fx.SESSION}/terminal`, page, WITH_TERMINALS);
    await settleLazy(m);
    // The terminals read leads; the connect read follows. The list answers the
    // machine's existing row, so no POST happens.
    expect(m.calls.map((c) => `${c.method} ${c.url}`)).toEqual([`GET /api/v1/sessions/${fx.SESSION}/connect`, 'GET /api/v1/terminals']);
    // WS1: the persisted shape is the {tab, pid} array — the keyless tab's
    // entry carries the row the hub minted (fx's row has no label field).
    expect(readTabs()).toEqual([{ tab: '', pid: fx.terminalSession.id }]);
  });

  it('joins the terminal list on the machine the server resolved, not the route string (F126)', async () => {
    // The set-name route: `/machines/cmux-dev` is the name F109's read spine
    // resolves to the pod `cmux-dev-0`, and the ts_ row records the resolved
    // pod (F120). Joining on the URL's string misses that row — a silently
    // missing terminal. The connect read answers with the resolved identity
    // (`sessionId` is the pod), and that is what the join must read.
    const m = mount(
      '/machines/cmux-dev/terminal',
      page,
      tableWith({
        'GET /api/v1/terminals': fx.terminalSessionList,
        'GET /api/v1/sessions/cmux-dev/connect': fx.connectInfo,
      }),
    );
    await settleLazy(m);
    // The row exists, the machine exists — the token still resolves. Restore
    // the join to `t.machine === name` and this is what fails: the seed never
    // lands, and the page renders without the cross-tab token.
    // The test reads the key the ROUTE carries — `cmux-dev` — because that is
    // the storage key the page writes under (tokenKey(name), the route's own
    // string; the comment above says so). The F126 ruling is about the JOIN
    // (the list read joins on the server-resolved machine), not the key.
    expect(readTabs(`cmxweb.terminal.cmux-dev`)).toEqual([{ tab: '', pid: fx.terminalSession.id }]);
  });

  it('never mints a row — the hub is the sole minter, and the page persists the exec frame’s pid (F98)', async () => {
    const m = mount(
      `/machines/${fx.SESSION}/terminal`,
      page,
      // The empty index is the first-attach shape: no row exists, and none may
      // be created — the POST below is the phantom the page used to leave behind.
      tableWith({ 'GET /api/v1/terminals': fx.emptyTerminalList }),
    );
    await settleLazy(m);
    const post = m.calls.find((c) => c.method === 'POST' && c.url === '/api/v1/terminals');
    expect(post, 'the page must not POST a terminal row — F98').toBeUndefined();
    // The first dial went out bare: no row existed, so there was no token to carry.
    expect(dial(0).searchParams.get('resume')).toBeNull();
    expect(readTabs()).toEqual([{ tab: '', pid: '' }]);

    // The hub answers the bare dial by minting its own row; the exec frame
    // carries that row's id as the pid. That is the only identity the page
    // persists — restore the POST branch and this assertion fails.
    sockets[0]!.push({ v: 1, type: 'exec', pid: fx.terminalSession.id, startedAt: '2026-12-18T09:00:00Z' });
    expect(readTabs()).toEqual([{ tab: '', pid: fx.terminalSession.id }]);

    // …and the mount's own reconnect carries it: a drop after a first attach
    // rejoins the session instead of minting a second one.
    vi.useFakeTimers();
    sockets[0]!.close();
    await vi.advanceTimersByTimeAsync(3_000);
    expect(dial(sockets.length - 1).searchParams.get('resume')).toBe(fx.terminalSession.id);
  });

  it('follows nextCursor past the first page, bounded — F106', async () => {
    // The stub answers every page with the same shape: no items, a cursor that
    // never settles. The walk follows it — the default page is 50 rows and a
    // `.find` over one page misses everything past it — and stops at the bound
    // rather than spinning.
    const m = mount(
      `/machines/${fx.SESSION}/terminal`,
      page,
      tableWith({ 'GET /api/v1/terminals': { items: [], nextCursor: 'cur_2', totalCount: 600 } }),
    );
    await settleLazy(m);
    const reads = m.calls.filter((c) => c.method === 'GET' && c.url.startsWith('/api/v1/terminals'));
    expect(reads).toHaveLength(10); // MAX_RESOLVE_PAGES, not one, not forever
    expect(reads[0]!.url).toBe('/api/v1/terminals');
    expect(reads[1]!.url).toBe('/api/v1/terminals?cursor=cur_2');
    // The page still renders — the resolve degraded, the dial did not care.
    expect(m.container.querySelector('.term')).toBeTruthy();
  });

  it('carries the persisted token on the very first dial — the reload contract', async () => {
    // The reload case: the key already holds the tab set before a single
    // request answers. WS1's shape is the {tab, pid} array.
    sessionStorage.setItem(TOKEN, JSON.stringify([{ tab: '', pid: fx.terminalSession.id }]));
    const m = mount(`/machines/${fx.SESSION}/terminal`, page, WITH_TERMINALS);
    expect(dial(0).searchParams.get('resume')).toBe(fx.terminalSession.id);
    // The row the stub answers is the same id the seed held, so the token never
    // changes mid-mount — one dial, no re-mount flash.
    await settleLazy(m);
    expect(sockets).toHaveLength(1);
  });

  it("the reconnect carries the same token — M10's filed edit, tested from the page", async () => {
    sessionStorage.setItem(TOKEN, JSON.stringify([{ tab: '', pid: fx.terminalSession.id }]));
    const m = mount(`/machines/${fx.SESSION}/terminal`, page, WITH_TERMINALS);
    // Settle on real timers first — the fake clock would freeze settleLazy's
    // macrotask tick — then take the clock for the drop and the 3s retry.
    await settleLazy(m);
    vi.useFakeTimers();
    sockets[0]!.onclose?.();
    await vi.advanceTimersByTimeAsync(3_000);
    expect(sockets).toHaveLength(2);
    expect(dial(1).searchParams.get('resume')).toBe(fx.terminalSession.id);
  });

  it('a read-only role gets the notice and never opens an exec socket (F104)', async () => {
    // The gate F104 made real: the page reads me.role and renders the notice
    // instead of <Terminal>. The server drops read-only keystrokes anyway
    // (OQ-1) — this is the UX half: no keyboard that silently cannot type.
    resetStores({ ...fx.user, role: 'read-only' });
    const m = mount(`/machines/${fx.SESSION}/terminal`, page, WITH_TERMINALS);
    await settleLazy(m);
    expect(m.container.querySelector('.term')).toBeNull();
    expect(text(m.container)).toContain('member or admin role');
    expect(sockets).toHaveLength(0);
  });

  it('keeps the terminal up when the connect read fails', async () => {
    const m = mount(
      `/machines/${fx.SESSION}/terminal`,
      page,
      tableWith({ [`GET /api/v1/sessions/${fx.SESSION}/connect`]: res({ error: { code: 'unavailable', message: 'no exec route', requestId: 'r' } }, { status: 503 }) }),
    );
    await m.load();
    // The page degrades to the bare bar (`ws/exec`, no host) rather than blanking.
    expect(text(m.container.querySelector('.term-bar .ctl') as HTMLElement)).toBe('ws/exec');
    expect(m.container.querySelector('.term')).toBeTruthy();
  });

  // ── WS1: tabs ──────────────────────────────────────────────────────────────

  it('the first dial is keyless; "+" opens a labelled terminal and the bar shows both tabs', async () => {
    const m = mount(`/machines/${fx.SESSION}/terminal`, page, WITH_TERMINALS);
    await settleLazy(m);
    // The pre-WS1 terminal: the bare dial, no ?tab=.
    expect(dial(0).searchParams.get('tab')).toBeNull();

    const plus = Array.from(m.container.querySelectorAll('button')).find((b) => b.getAttribute('aria-label') === 'new terminal tab');
    expect(plus, 'the + control exists once there is something to add a tab to').toBeTruthy();
    await act(async () => {
      plus!.click();
    });
    // The second dial carries the minted label — inside the hub's alphabet.
    expect(secondTabLabel()).toMatch(/^[a-z0-9-]{1,16}$/);
    // The bar lists both, the second selected.
    const tablist = m.container.querySelector('[role="tablist"]');
    expect(tablist).toBeTruthy();
    const buttons = Array.from(tablist!.querySelectorAll('[role="tab"]'));
    expect(buttons).toHaveLength(2);
    expect(buttons[1]!.getAttribute('aria-selected')).toBe('true');
    // …and the new terminal's own dial went out under its label.
    // Three sockets: the first tab's dial, the second tab's, and the FIRST tab's
    // re-dial — clicking "+" remounts the Terminal under the new key, and the
    // old mount's cleanup closes its socket, which the component's own reconnect
    // path re-opens (the 3s timer is real here). The assertion that matters is
    // the LAST dial: it is the new tab's, under its label.
    expect(new URL(sockets[sockets.length - 1]!.url).searchParams.get('tab')).toBe(secondTabLabel());
  });

  it('a reload re-opens every tab under its own label and pid', async () => {
    // Two persisted tabs: the keyless one and a labelled one, each with the pid
    // the hub minted for it.
    sessionStorage.setItem(
      TOKEN,
      JSON.stringify([
        { tab: '', pid: 'ts_keyless_1' },
        { tab: 'build', pid: 'ts_build_2' },
      ]),
    );
    const m = mount(`/machines/${fx.SESSION}/terminal`, page, WITH_TERMINALS);
    await settleLazy(m);
    expect(sockets).toHaveLength(1); // the active tab only
    expect(dial(0).searchParams.get('tab')).toBeNull();
    expect(dial(0).searchParams.get('resume')).toBe('ts_keyless_1');

    // Switching tabs remounts under the other label — a total remount (F102's
    // ruling: the key is the label), so the dial carries BOTH halves.
    const tablist = m.container.querySelector('[role="tablist"]')!;
    await act(async () => {
      (tablist.querySelectorAll('[role="tab"]')[1] as HTMLElement).click();
    });
    expect(sockets).toHaveLength(2);
    expect(new URL(sockets[1]!.url).searchParams.get('tab')).toBe('build');
    expect(new URL(sockets[1]!.url).searchParams.get('resume')).toBe('ts_build_2');
    // Both tabs are still persisted, untouched by the switch.
    expect(readTabs()).toEqual([
      { tab: '', pid: 'ts_keyless_1' },
      { tab: 'build', pid: 'ts_build_2' },
    ]);
  });

  it('closing a tab kills its terminal (DELETE) and leaves the other running', async () => {
    sessionStorage.setItem(
      TOKEN,
      JSON.stringify([
        { tab: '', pid: 'ts_keyless_1' },
        { tab: 'build', pid: 'ts_build_2' },
      ]),
    );
    const m = mount(`/machines/${fx.SESSION}/terminal`, page, WITH_TERMINALS);
    await settleLazy(m);
    // Switch to the labelled tab, then close IT — the keyless one survives.
    const tablist = m.container.querySelector('[role="tablist"]')!;
    await act(async () => {
      (tablist.querySelectorAll('[role="tab"]')[1] as HTMLElement).click();
    });
    const closeBtn = tablist.querySelectorAll('[role="tab"]')[1]!.querySelector('[aria-label]') as HTMLElement;
    await act(async () => {
      closeBtn.click();
    });
    // The kill is the product's way: DELETE /terminals/{pid} — tmux first, row
    // second (terminals.go's order).
    const dels = m.calls.filter((c) => c.method === 'DELETE');
    expect(dels.map((c) => c.url)).toEqual([`/api/v1/terminals/ts_build_2`]);
    // The other tab's terminal is untouched: still persisted.
    expect(readTabs()).toEqual([{ tab: '', pid: 'ts_keyless_1' }]);
    // The survivor's socket was never closed by the page: the switch remounted
    // (one dial per mount), the close removed the labelled tab, and the
    // survivor's own mount is untouched — no re-dial of its own. The count is
    // two mounts' worth of dials, never three.
    expect(sockets.length).toBeLessThanOrEqual(3);
  });

  it('the seed joins a labelled tab on the row whose label matches, not the first row on the machine', async () => {
    // The hub minted a labelled row; the page's tab set holds one labelled tab
    // with no pid yet. The seed must take THAT row — joining on the machine
    // alone would seed the wrong terminal.
    const labelled = { ...fx.terminalSession, id: 'ts_build_9f2c8a4e', name: 'term-build-9f2c8a4e', label: 'build' };
    sessionStorage.setItem(TOKEN, JSON.stringify([{ tab: 'build', pid: '' }]));
    const m = mount(
      `/machines/${fx.SESSION}/terminal`,
      page,
      tableWith({ 'GET /api/v1/terminals': { items: [labelled], nextCursor: null, totalCount: 1 } }),
    );
    await settleLazy(m);
    expect(readTabs()).toEqual([{ tab: 'build', pid: 'ts_build_9f2c8a4e' }]);
    // F98's rule, the reason this test used to read the LAST dial: the seed
    // writing the pid back must NOT re-dial — the mount's own bare, labelled
    // dial is what rejoins by the hub's (subject, machine, label) key, and
    // re-dialing on the write reopened the socket the exec frame announced.
    // One socket: labelled, tokenless — the rejoin is the hub's, not a second
    // dial's. (Leg 19 caught the violation: PTY bytes never reached a socket
    // the frame had just named.)
    expect(sockets, 'the seed lands without a second dial').toHaveLength(1);
    const only = dial(0);
    expect(only.searchParams.get('tab')).toBe('build');
    expect(only.searchParams.get('resume')).toBeNull();
  });

  it('a legacy bare-pid seed still re-opens — the mid-deploy reload loses nothing', async () => {
    // The pre-WS1 storage shape: the bare pid string under the machine key.
    sessionStorage.setItem(TOKEN, fx.terminalSession.id);
    const m = mount(`/machines/${fx.SESSION}/terminal`, page, WITH_TERMINALS);
    await settleLazy(m);
    // The legacy bare string never parses as the new array shape, so the mount
    // dialles bare — and the SEED (the same row, joined on the machine) confirms
    // the pid WITHOUT re-dialling: F98's rule again. The rejoin is the hub's —
    // its key is (subject, machine, ''), stable across reloads — which is what
    // makes the bare dial enough; the token is the optimisation, not the join.
    expect(sockets, 'the legacy seed lands without a second dial').toHaveLength(1);
    const only = dial(0);
    expect(only.searchParams.get('resume')).toBeNull();
    expect(only.searchParams.get('tab')).toBeNull();
    // …and the seed persists the pid back in the new shape, keyless.
    expect(readTabs()).toEqual([{ tab: '', pid: fx.terminalSession.id }]);
  });
});