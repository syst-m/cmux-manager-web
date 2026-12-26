/**
 * Render test for `/machines/:name/terminal`.
 *
 * The page's own contract is threefold: the `connect` read and the bar it
 * renders from it (the host:port the shell dials, and the known-hosts note +
 * fix that first connects hinge on); the M10 terminal-session resolution —
 * list `/api/v1/terminals` for cross-tab consistency and take the machine's
 * hub-minted row — and the token it carries. F98's contract: the page never
 * POSTs a row. The hub is the sole minter; the first dial goes bare, the
 * exec frame answers with the pid (the row's id), and the page persists
 * *that*. The token is the reload contract: the page seeds from
 * sessionStorage, persists the identity the hub named, and the real `Terminal`
 * (xterm mocked, the socket stubbed) dials it as `?resume=` — a reload
 * re-attaches instead of minting, and the reconnect carries the same token.
 * Strip the resume query from Terminal.tsx's reconnect URL and the reconnect
 * test below is what fails: if the suite passes without it, the reconnect was
 * cosmetic. Put the POST back into the resolve effect and the pid-persistence
 * test below is what fails: the page would persist a row the hub never minted.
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

/** The default table carries no `/api/v1/terminals` stub — every test that resolves gets one. */
const WITH_TERMINALS = tableWith({ 'GET /api/v1/terminals': fx.terminalSessionList });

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

  it("resolves the machine's terminal session and persists its id", async () => {
    const m = mount(`/machines/${fx.SESSION}/terminal`, page, WITH_TERMINALS);
    await settleLazy(m);
    // The terminals read leads; the connect read follows. The list answers the
    // machine's existing row, so no POST happens.
    expect(m.calls.map((c) => `${c.method} ${c.url}`)).toEqual([`GET /api/v1/sessions/${fx.SESSION}/connect`, 'GET /api/v1/terminals']);
    expect(sessionStorage.getItem(TOKEN)).toBe(fx.terminalSession.id);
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
    expect(sessionStorage.getItem(`cmxweb.terminal.cmux-dev`)).toBe(fx.terminalSession.id);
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
    expect(sessionStorage.getItem(TOKEN)).toBeNull();

    // The hub answers the bare dial by minting its own row; the exec frame
    // carries that row's id as the pid. That is the only identity the page
    // persists — restore the POST branch and this assertion fails.
    sockets[0]!.push({ v: 1, type: 'exec', pid: fx.terminalSession.id, startedAt: '2026-12-18T09:00:00Z' });
    expect(sessionStorage.getItem(TOKEN)).toBe(fx.terminalSession.id);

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
    // The reload case: the key already holds the previous session's id before
    // a single request answers.
    sessionStorage.setItem(TOKEN, fx.terminalSession.id);
    const m = mount(`/machines/${fx.SESSION}/terminal`, page, WITH_TERMINALS);
    expect(dial(0).searchParams.get('resume')).toBe(fx.terminalSession.id);
    // The row the stub answers is the same id the seed held, so the token never
    // changes mid-mount — one dial, no re-mount flash.
    await settleLazy(m);
    expect(sockets).toHaveLength(1);
  });

  it("the reconnect carries the same token — M10's filed edit, tested from the page", async () => {
    sessionStorage.setItem(TOKEN, fx.terminalSession.id);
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
});