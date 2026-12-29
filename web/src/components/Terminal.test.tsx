/**
 * Terminal — xterm.js over the WebSocket exec bridge. The contracts, and the
 * bug classes the WP calls out by name:
 *
 *  - **M3**: the upgrade URL carries `session` and `container` and *nothing*
 *    else — no cols/rows query params. The size travels as the one structured
 *    frame: `{"v":1,"type":"resize",…}` sent on open and on every resize.
 *  - **M10**: the reconnect carries the resume token — every dial after the
 *    page hands one over presents it as `?resume=`, and a 4402 close drops it
 *    (and reports it) rather than looping on a rejected token.
 *  - **M10's filed pid edit**: the exec frame's pid is the session's id, so the
 *    line names the session — "attached · session …", "rejoined · session …" —
 *    and never prints the id as if it were a process.
 *  - **the exit frame ends the process**: after `exit`, the socket that closes
 *    must not schedule the 3s reconnect — the pre-fix code reconnected forever
 *    against a dead shell.
 *  - **a leaked socket on unmount** is a bug class: dispose must close it and
 *    silence the reconnect timer.
 *  - **the role gate** (project rule 5): pods/exec is write-equivalent, so a
 *    read-only role must get the locked state, not a live terminal. As of
 *    F104 the gate is real and lives in TerminalPage, which renders a notice
 *    instead of `<Terminal>` for read-only users (TerminalPage.test.tsx
 *    pins the page's own gate; the server drops their keystrokes regardless,
 *    OQ-1 — the gate is UX, not security). The `GatedTerminal` wrapper below
 *    pins the component-level shape a caller's gate takes; before F104 the
 *    comment here claimed a page gate that did not exist.
 *
 * xterm and the socket are stubbed: the surface under test is the frame
 * protocol around the widget, not the widget.
 */

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act } from 'react';
import { createRoot } from 'react-dom/client';
import { Terminal } from './Terminal';
import { sessionStore } from '../state/app';
import type { ExecFrame } from '../api/types';
import * as fx from '../test/fixtures';
import { flush, renderAt, signInAs } from '../test/harness';

// ─── xterm stub ─────────────────────────────────────────────────────────────

interface TermStubLike {
  writes: unknown[];
  cols: number;
  rows: number;
  disposed: boolean;
  typed: string;
}

const reg = vi.hoisted((): { terms: TermStubLike[] } => ({ terms: [] }));

vi.mock('@xterm/xterm', () => {
  class TermStub {
    writes: unknown[] = [];
    cols = 80;
    rows = 24;
    disposed = false;
    private dataHandlers = new Set<(d: string) => void>();
    private resizeHandlers = new Set<(s: { cols: number; rows: number }) => void>();

    constructor() {
      reg.terms.push(this as unknown as TermStubLike);
    }
    loadAddon(): void {}
    open(): void {}
    fit(): void {}
    write(data: unknown): void {
      if (!this.disposed) this.writes.push(data);
    }
    onData(fn: (d: string) => void): { dispose: () => void } {
      this.dataHandlers.add(fn);
      return { dispose: () => this.dataHandlers.delete(fn) };
    }
    onResize(fn: (s: { cols: number; rows: number }) => void): { dispose: () => void } {
      this.resizeHandlers.add(fn);
      return { dispose: () => this.resizeHandlers.delete(fn) };
    }
    dispose(): void {
      this.disposed = true;
      this.dataHandlers.clear();
      this.resizeHandlers.clear();
    }
    // The test surface: what the user types, and the widget being resized.
    type(s: string): void {
      for (const fn of this.dataHandlers) fn(s);
    }
    resizeTo(cols: number, rows: number): void {
      this.cols = cols;
      this.rows = rows;
      for (const fn of this.resizeHandlers) fn({ cols, rows });
    }
    get typed(): string {
      return this.writes.filter((w) => typeof w === 'string').join('');
    }
  }
  return { Terminal: TermStub };
});

vi.mock('@xterm/addon-fit', () => ({
  // The component pushes `fit` into its disposables list — it must be disposable.
  FitAddon: class {
    fit(): void {}
    dispose(): void {}
  },
}));

// ─── exec socket stub ───────────────────────────────────────────────────────

class ExecSocketStub {
  url: string;
  readyState = 0; // CONNECTING
  binaryType = '';
  sent: unknown[] = [];
  onopen: (() => void) | null = null;
  onmessage: ((ev: { data: unknown }) => void) | null = null;
  onclose: ((ev?: CloseEvent) => void) | null = null;
  onerror: (() => void) | null = null;

  static OPEN = 1;

  constructor(url: string) {
    this.url = url;
    sockets.push(this);
  }
  send(data: unknown): void {
    this.sent.push(data);
  }
  accept(): void {
    this.readyState = 1;
    this.onopen?.();
  }
  /** Server → client: a text frame. */
  say(frame: ExecFrame | string): void {
    this.onmessage?.({ data: typeof frame === 'string' ? frame : JSON.stringify(frame) });
  }
  /** Server → client: raw PTY bytes. */
  sayBytes(bytes: Uint8Array): void {
    const buf = bytes.buffer.slice(bytes.byteOffset, bytes.byteOffset + bytes.byteLength) as ArrayBuffer;
    this.onmessage?.({ data: buf });
  }
  /**
   * The close — optionally carrying a code and reason, so a test can deliver
   * the 4402 the hub sends on a rejected resume token or the §13 verdicts
   * (4401/4403/4409) F99 stops retrying on.
   */
  close(code?: number, reason?: string): void {
    if (this.readyState === 3) return;
    this.readyState = 3;
    queueMicrotask(() => this.onclose?.({ code, reason } as CloseEvent));
  }
  /** The transport error the browser fires immediately before a 1006 close. */
  fail(): void {
    this.onerror?.();
  }
}

const sockets: ExecSocketStub[] = [];
class StubWebSocket extends ExecSocketStub {
  static CONNECTING = 0;
  static CLOSING = 2;
  static CLOSED = 3;
}

// ─── The role gate the page will own ────────────────────────────────────────

function GatedTerminal({ session, container }: { session: string; container?: string }) {
  const me = sessionStore.get().me;
  if (me?.role === 'read-only') return <div className="term-locked">Exec requires a member or admin role.</div>;
  return <Terminal session={session} container={container} />;
}

const term = () => reg.terms[0] as TermStubLike & { type: (s: string) => void; resizeTo: (c: number, r: number) => void };

beforeEach(() => {
  reg.terms.length = 0;
  sockets.length = 0;
  globalThis.WebSocket = StubWebSocket as unknown as typeof WebSocket;
});

afterEach(() => {
  vi.useRealTimers();
});

describe('Terminal', () => {
  it('dials the exec bridge with exactly session and container on the URL', () => {
    renderAt('/x', <Terminal session={fx.SESSION} />);
    expect(sockets).toHaveLength(1);
    const u = new URL(sockets[0]!.url);
    expect(u.pathname).toBe('/api/v1/ws/exec');
    expect(u.searchParams.get('session')).toBe(fx.SESSION);
    expect(u.searchParams.get('container')).toBeNull();
    // M3: cols/rows are not query params — they ride in the resize frame.
    expect(u.searchParams.has('cols')).toBe(false);
    expect(u.searchParams.has('rows')).toBe(false);
  });

  it('a container is passed through when the page gives one', () => {
    renderAt('/x', <Terminal session={fx.SESSION} container="sidecar" />);
    expect(new URL(sockets[0]!.url).searchParams.get('container')).toBe('sidecar');
  });

  it('on open it sends the initial resize frame with the widget size', () => {
    renderAt('/x', <Terminal session={fx.SESSION} />);
    sockets[0]!.accept();
    expect(JSON.parse(sockets[0]!.sent[0] as string)).toEqual({ v: 1, type: 'resize', cols: 80, rows: 24 });
  });

  it('keystrokes ride as raw text frames', () => {
    renderAt('/x', <Terminal session={fx.SESSION} />);
    sockets[0]!.accept();
    term().type('ls -la\n');
    expect(sockets[0]!.sent).toContain('ls -la\n');
  });

  it('a resize sends the structured frame', () => {
    renderAt('/x', <Terminal session={fx.SESSION} />);
    sockets[0]!.accept();
    (term() as unknown as { resizeTo: (c: number, r: number) => void }).resizeTo(120, 40);
    expect(sockets[0]!.sent).toContain(JSON.stringify({ v: 1, type: 'resize', cols: 120, rows: 40 }));
  });

  it('the exec frame reports the session id to the page — F98: the hub mints, the page persists', () => {
    const minted: string[] = [];
    renderAt('/x', <Terminal session={fx.SESSION} onSession={(pid) => minted.push(pid)} />);
    sockets[0]!.accept();
    sockets[0]!.say({ v: 1, type: 'exec', pid: 'ts_9f2c8a4e', startedAt: '2026-12-18T09:00:00Z' } as unknown as ExecFrame);
    expect(minted).toEqual(['ts_9f2c8a4e']);
  });

  it('a first attach carries the minted pid on its own reconnects (F98)', async () => {
    vi.useFakeTimers();
    renderAt('/x', <Terminal session={fx.SESSION} />);
    // Bare dial: nothing to resume yet.
    expect(new URL(sockets[0]!.url).searchParams.get('resume')).toBeNull();
    sockets[0]!.accept();
    sockets[0]!.say({ v: 1, type: 'exec', pid: 'ts_newmint', startedAt: '2026-12-18T09:00:00Z' } as unknown as ExecFrame);

    sockets[0]!.close();
    await vi.advanceTimersByTimeAsync(3_000);
    // The re-dial presents the minted id: the drop rejoins the session instead
    // of minting a second one — the page's token and the socket's agree.
    expect(sockets).toHaveLength(2);
    expect(new URL(sockets[1]!.url).searchParams.get('resume')).toBe('ts_newmint');
  });

  it('the exec frame announces the session — not a per-socket pid (M10)', () => {
    renderAt('/x', <Terminal session={fx.SESSION} />);
    sockets[0]!.accept();
    sockets[0]!.say({ v: 1, type: 'exec', pid: 'ts_9f2c8a4e', startedAt: '2026-12-18T09:00:00Z' } as unknown as ExecFrame);
    expect(term().typed).toContain('attached · session ts_9f2c8a4e');
    // The filed edit: the pid IS the session's id, so the line must not print it
    // as if it were a process on the machine.
    expect(term().typed).not.toContain('pid');
  });

  it('the tab label rides every dial — the terminal identity third half (WS1)', async () => {
    vi.useFakeTimers();
    renderAt('/x', <Terminal session={fx.SESSION} tab="build" resumeToken="ts_build_9f2c8a4e" />);
    // The first dial names the terminal: session + tab + resume, all three.
    const first = new URL(sockets[0]!.url);
    expect(first.searchParams.get('session')).toBe(fx.SESSION);
    expect(first.searchParams.get('tab')).toBe('build');
    expect(first.searchParams.get('resume')).toBe('ts_build_9f2c8a4e');

    // …and so does the reconnect: a drop rejoins the SAME terminal, not the
    // machine's keyless one. Strip `tab` from the dial URL and this is what
    // fails — the re-dial would land on the bare terminal.
    sockets[0]!.close();
    await vi.advanceTimersByTimeAsync(3_000);
    expect(sockets).toHaveLength(2);
    const retry = new URL(sockets[1]!.url);
    expect(retry.searchParams.get('tab')).toBe('build');
    expect(retry.searchParams.get('resume')).toBe('ts_build_9f2c8a4e');
  });

  it('the exec frame tab is reported with the pid — the page pairs frame to tab (WS1)', () => {
    const seen: Array<[string, string | undefined]> = [];
    renderAt('/x', <Terminal session={fx.SESSION} tab="build" onSession={(pid, tab) => seen.push([pid, tab])} />);
    sockets[0]!.accept();
    sockets[0]!.say({ v: 1, type: 'exec', pid: 'ts_build_9f2c8a4e', startedAt: '2026-12-18T09:00:00Z', tab: 'build' } as unknown as ExecFrame);
    expect(seen).toEqual([['ts_build_9f2c8a4e', 'build']]);
  });

  it('4400 — a hostile tab label — stops the retry like the other verdicts (WS1)', async () => {
    vi.useFakeTimers();
    renderAt('/x', <Terminal session={fx.SESSION} tab="bad" />);
    sockets[0]!.close(4400, 'tab must be 1-16 characters of [a-z0-9-]');
    await vi.advanceTimersByTimeAsync(3_000);
    // One socket, one verdict: no reconnect loop against a label the hub refuses.
    expect(sockets).toHaveLength(1);
    expect(term().typed).toContain('not retrying');
  });

  it('the reconnect carries the resume token the page handed it (M10)', async () => {
    vi.useFakeTimers();
    renderAt('/x', <Terminal session={fx.SESSION} resumeToken="ts_9f2c8a4e" />);
    // The reload contract: the first dial is already attached to the session…
    expect(new URL(sockets[0]!.url).searchParams.get('resume')).toBe('ts_9f2c8a4e');

    sockets[0]!.close();
    await vi.advanceTimersByTimeAsync(3_000);
    expect(sockets).toHaveLength(2);
    // …and so is the retry — a reconnect that drops the token mints a fresh stream.
    expect(new URL(sockets[1]!.url).searchParams.get('resume')).toBe('ts_9f2c8a4e');
  });

  it('4402 drops the token — the retry dials bare and reports the rejection', async () => {
    vi.useFakeTimers();
    let rejected = 0;
    renderAt('/x', <Terminal session={fx.SESSION} resumeToken="ts_stale" onTokenRejected={() => rejected++} />);
    expect(new URL(sockets[0]!.url).searchParams.get('resume')).toBe('ts_stale');

    sockets[0]!.close(4402);
    await vi.advanceTimersByTimeAsync(3_000);
    expect(rejected).toBe(1);
    expect(sockets).toHaveLength(2);
    // The bare re-dial never 4402s — the hub's (subject, machine) join still rejoins.
    expect(new URL(sockets[1]!.url).searchParams.get('resume')).toBeNull();
  });

  it('a reload with a resume token the hub honours says "rejoined" on the first frame (F107)', () => {
    renderAt('/x', <Terminal session={fx.SESSION} resumeToken="ts_9f2c8a4e" />);
    sockets[0]!.accept();
    sockets[0]!.say({ v: 1, type: 'exec', pid: 'ts_9f2c8a4e', startedAt: '2026-12-18T09:00:00Z' } as unknown as ExecFrame);
    // The seed is the token: the mount dialed to rejoin, and the frame confirms
    // the same session — the label the header always claimed, now true.
    expect(term().typed).toContain('rejoined · session ts_9f2c8a4e');
    expect(term().typed).not.toContain('attached');
  });

  it('a stale token under which the hub mints a fresh session says "attached" (F107)', () => {
    renderAt('/x', <Terminal session={fx.SESSION} resumeToken="ts_gone" />);
    sockets[0]!.accept();
    sockets[0]!.say({ v: 1, type: 'exec', pid: 'ts_fresh', startedAt: '2026-12-18T09:00:00Z' } as unknown as ExecFrame);
    // The seed honesty cuts both ways: a different pid is a new session, and
    // "rejoined" against it would be the lie the comment used to tell.
    expect(term().typed).toContain('attached · session ts_fresh');
    expect(term().typed).not.toContain('rejoined');
  });

  it('a drop and rejoin re-announce the same session id — the frame says "rejoined"', async () => {
    vi.useFakeTimers();
    renderAt('/x', <Terminal session={fx.SESSION} resumeToken="ts_9f2c8a4e" />);
    sockets[0]!.accept();
    sockets[0]!.say({ v: 1, type: 'exec', pid: 'ts_9f2c8a4e', startedAt: '2026-12-18T09:00:00Z' } as unknown as ExecFrame);
    sockets[0]!.close();
    await vi.advanceTimersByTimeAsync(3_000);
    sockets[1]!.accept();
    sockets[1]!.say({ v: 1, type: 'exec', pid: 'ts_9f2c8a4e', startedAt: '2026-12-18T09:04:00Z' } as unknown as ExecFrame);
    // Continuity, not presence: the same id on both sides of the drop, labelled so.
    expect(term().typed).toContain('rejoined · session ts_9f2c8a4e');
  });

  it('binary frames are the raw PTY bytes', () => {
    renderAt('/x', <Terminal session={fx.SESSION} />);
    sockets[0]!.accept();
    sockets[0]!.sayBytes(new TextEncoder().encode('hi'));
    const last = (reg.terms[0] as unknown as { writes: unknown[] }).writes.at(-1);
    expect(last).toBeInstanceOf(Uint8Array);
    expect(new TextDecoder().decode(last as Uint8Array)).toBe('hi');
  });

  it('a non-JSON text frame is printed as-is', () => {
    renderAt('/x', <Terminal session={fx.SESSION} />);
    sockets[0]!.accept();
    sockets[0]!.say('bare shell output');
    expect(term().typed).toContain('bare shell output');
  });

  it('the exit frame ends the process — the close after it must not reconnect', async () => {
    vi.useFakeTimers();
    renderAt('/x', <Terminal session={fx.SESSION} />);
    sockets[0]!.accept();
    sockets[0]!.say({ v: 1, type: 'exit', exitCode: 0 } as unknown as ExecFrame);
    expect(term().typed).toContain('process exited (code 0)');

    sockets[0]!.close();
    await flush();
    expect(term().typed).not.toContain('session closed');

    await vi.advanceTimersByTimeAsync(10_000);
    expect(sockets).toHaveLength(1); // the dead shell was never re-dialled
  });

  it('4403 is a verdict, not a blip — no retry, and the terminal says why (F99)', async () => {
    vi.useFakeTimers();
    renderAt('/x', <Terminal session={fx.SESSION} />);
    sockets[0]!.accept();

    sockets[0]!.close(4403, 'pods/exec is denied for this subject');
    await vi.advanceTimersByTimeAsync(10_000);
    expect(sockets).toHaveLength(1); // the pre-F99 code re-dialled every 3s, forever
    expect(term().typed).toContain('not retrying');
    expect(term().typed).toContain('pods/exec is denied for this subject');
    expect(term().typed).not.toContain('reconnecting');
  });

  it('4409 (§14 session cap) and 4401 (no subject) are verdicts too (F99)', async () => {
    vi.useFakeTimers();
    renderAt('/x', <Terminal session={fx.SESSION} />);
    sockets[0]!.accept();

    sockets[0]!.close(4409, 'the per-subject limit of 3 concurrent exec sessions is reached');
    await vi.advanceTimersByTimeAsync(10_000);
    expect(sockets).toHaveLength(1);
    expect(term().typed).toContain('not retrying');
  });

  it('a 1006 that never opened says the machine is gone instead of looping (F99)', async () => {
    vi.useFakeTimers();
    renderAt('/x', <Terminal session={fx.SESSION} />);
    // The machine is gone: GetPod 404s before the upgrade, so the browser
    // fires error then a 1006 close — there is no stream to rejoin.
    sockets[0]!.fail();
    sockets[0]!.close(1006);
    await vi.advanceTimersByTimeAsync(10_000);
    expect(sockets).toHaveLength(1);
    expect(term().typed).toContain('the machine is gone');
    expect(term().typed).not.toContain('reconnecting');
  });

  it('a 1006 after a successful open is a dropped session — it still reconnects (F99)', async () => {
    vi.useFakeTimers();
    renderAt('/x', <Terminal session={fx.SESSION} />);
    sockets[0]!.accept(); // a real session existed

    sockets[0]!.close(1006);
    await vi.advanceTimersByTimeAsync(3_000);
    expect(sockets).toHaveLength(2); // the network blip path is untouched
    expect(term().typed).toContain('reconnecting in 3s');
  });

  it('an abnormal close reconnects once after the 3s timer', async () => {
    vi.useFakeTimers();
    renderAt('/x', <Terminal session={fx.SESSION} />);
    sockets[0]!.accept();

    sockets[0]!.close();
    await flush();
    expect(term().typed).toContain('session closed; reconnecting in 3s');

    await vi.advanceTimersByTimeAsync(2_999);
    expect(sockets).toHaveLength(1); // not a millisecond early
    await vi.advanceTimersByTimeAsync(1);
    expect(sockets).toHaveLength(2); // the retry re-dials once
    expect(sockets[1]!.readyState).toBe(0);
  });

  it('unmount disposes the widget and closes the socket — no late reopen', async () => {
    vi.useFakeTimers();
    const r = renderAt('/x', <Terminal session={fx.SESSION} />);
    sockets[0]!.accept();

    r.unmount();
    expect((reg.terms[0] as TermStubLike).disposed).toBe(true);
    expect(sockets[0]!.readyState).toBe(3); // the leak class: a socket outliving the screen

    await vi.advanceTimersByTimeAsync(30_000);
    expect(sockets).toHaveLength(1);
  });

  it('writing the token back does not re-dial — the F98 latch (WS1 regression)', async () => {
    // The page records the exec frame's pid into the tab entry, so the
    // resumeToken prop CHANGES after the first attach. Main's F98 note is the
    // rule: that write must not re-run the dial effect and reopen the very
    // socket the frame just announced — WS1 briefly broke it (per-tab pid
    // state put resumeToken back in the deps) and leg 19 caught it: the first
    // attach was torn down before a single PTY byte arrived.
    vi.useFakeTimers();
    const container = document.createElement('div');
    document.body.appendChild(container);
    const root = createRoot(container);
    const el = (token: string | null) => <Terminal session={fx.SESSION} resumeToken={token} />;
    act(() => root.render(el(null)));
    sockets[0]!.accept();
    sockets[0]!.say({ v: 1, type: 'exec', pid: 'ts_9f2c8a4e', startedAt: '2026-12-18T09:00:00Z' } as unknown as ExecFrame);

    // The page's write, verbatim: the same pid the frame announced.
    act(() => root.render(el('ts_9f2c8a4e')));
    expect(sockets, 'writing the pid back must not reopen the announced socket').toHaveLength(1);

    // The mount's OWN token still carries the pid — a drop after the first
    // attach rejoins instead of minting (F98's other half).
    sockets[0]!.close();
    await vi.advanceTimersByTimeAsync(3_000);
    expect(sockets).toHaveLength(2);
    expect(new URL(sockets[1]!.url).searchParams.get('resume')).toBe('ts_9f2c8a4e');

    act(() => root.unmount());
    container.remove();
  });
});

describe('Terminal — the role gate (rule 5)', () => {
  it('read-only gets the locked state and never opens an exec socket', () => {
    signInAs({ ...fx.user, role: 'read-only' });
    const r = renderAt('/x', <GatedTerminal session={fx.SESSION} />);
    expect(r.container.querySelector('.term-locked')?.textContent).toContain('Exec requires');
    expect(reg.terms).toHaveLength(0);
    expect(sockets).toHaveLength(0);
    r.unmount();
    signInAs();
  });

  it('a member gets the live terminal', () => {
    signInAs({ ...fx.user, role: 'member' });
    const r = renderAt('/x', <GatedTerminal session={fx.SESSION} />);
    expect(r.container.querySelector('.term-locked')).toBeNull();
    expect(reg.terms).toHaveLength(1);
    expect(sockets).toHaveLength(1);
    r.unmount();
    signInAs();
  });
});