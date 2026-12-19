/**
 * The live WebSocket client — one connection, four server frame types, and a
 * reconnect rule stated verbatim in the docs: exponential backoff with full
 * jitter, a 4402 drops the resume token and reconnects cold, a 4403 (role
 * denied) stays put. The bug classes this file hunts:
 *
 *  - **the leaked listener / double connection** — B5: a close event from a
 *    superseded socket must not null the new one or schedule a second retry;
 *  - **the un-unsubscribed `online` listener** — B6: start/stop must take the
 *    window listener down with it;
 *  - **resume** — hello's token is persisted and replayed on the next connect.
 *
 * The WebSocket stub here carries the close *code* (the harness's FakeSocket
 * calls `onclose` with no event, which a close-handler that reads `ev.code`
 * cannot survive) and delivers it like a browser does — asynchronously — so a
 * superseded socket's close cannot clobber its replacement.
 */

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { liveClient, startLive } from './live';
import { liveStore, machinesStore, sessionStore } from './app';
import type { LiveFrame } from '../api/types';
import * as fx from '../test/fixtures';
import { flush, installFetch, resetStores } from '../test/harness';

/** One fake exec/live socket per construction, close codes included. */
class LiveSocketStub {
  url: string;
  readyState = 0; // CONNECTING
  sent: string[] = [];
  onopen: (() => void) | null = null;
  onmessage: ((ev: { data: string }) => void) | null = null;
  onclose: ((ev: { code: number }) => void) | null = null;

  constructor(url: string) {
    this.url = url;
    sockets.push(this);
  }
  send(data: string): void {
    this.sent.push(data);
  }
  /** The test drives the server side: accept the connection. */
  accept(): void {
    this.readyState = 1;
    this.onopen?.();
  }
  push(frame: unknown): void {
    this.onmessage?.({ data: JSON.stringify(frame) });
  }
  /** A drop. Delivered on the microtask queue, like the browser delivers it. */
  drop(code = 1006): void {
    if (this.readyState === 3) return;
    this.readyState = 3;
    queueMicrotask(() => this.onclose?.({ code }));
  }
  close(code = 1006): void {
    this.drop(code);
  }
}

const sockets: LiveSocketStub[] = [];
class StubWebSocket extends LiveSocketStub {
  static CONNECTING = 0;
  static OPEN = 1;
  static CLOSING = 2;
  static CLOSED = 3;
}

const hello = (resumeToken: string): LiveFrame => ({
  v: 1,
  type: 'hello',
  resumeToken,
  serverTime: '2026-12-18T09:00:00Z',
  resources: ['sessions'],
});

let prevFetch: typeof fetch;
let prevWS: typeof WebSocket;

beforeEach(() => {
  prevFetch = globalThis.fetch;
  prevWS = globalThis.WebSocket;
  sockets.length = 0;
  sessionStorage.clear();
  liveClient.stop();
  resetStores();
  globalThis.WebSocket = StubWebSocket as unknown as typeof WebSocket;
});

afterEach(() => {
  liveClient.stop();
  globalThis.fetch = prevFetch;
  globalThis.WebSocket = prevWS;
  vi.useRealTimers();
});

describe('connect', () => {
  it('start opens /ws/live and marks the status connecting', () => {
    installFetch();
    liveClient.start();
    expect(sockets).toHaveLength(1);
    const u = new URL(sockets[0]!.url);
    expect(u.pathname).toBe('/api/v1/ws/live');
    expect([...u.searchParams.keys()]).toEqual([]);
    expect(liveStore.get()).toEqual({ status: 'connecting', nextRetryAt: null });
  });

  it('start is idempotent — a second call does not open a second socket', () => {
    installFetch();
    liveClient.start();
    liveClient.start();
    expect(sockets).toHaveLength(1);
  });

  it('hello flips the status to live and persists the resume token', async () => {
    installFetch();
    liveClient.start();
    sockets[0]!.accept();
    sockets[0]!.push(hello('rt_1'));
    expect(liveStore.get()).toEqual({ status: 'live', nextRetryAt: null });
    expect(sessionStorage.getItem('cmxweb.ws.resume')).toBe('rt_1');

    // The next connection replays it.
    liveClient.stop();
    liveClient.start();
    expect(sockets).toHaveLength(2);
    expect(new URL(sockets[1]!.url).searchParams.get('resume')).toBe('rt_1');
    await flush();
  });
});

describe('frames', () => {
  it('a sessions snapshot validates, sorts and patches the store', () => {
    installFetch();
    liveClient.start();
    sockets[0]!.push({
      v: 1,
      type: 'snapshot',
      resource: 'sessions',
      items: [fx.sessionNeeds, { id: 42 }, fx.sessionSummary, 'not even'],
    } satisfies LiveFrame);
    expect(machinesStore.get().items.map((m) => m.id)).toEqual([fx.SESSION, 'orca-dev-3']);
  });

  it('a snapshot of another resource does not touch the session list', () => {
    installFetch();
    liveClient.start();
    sockets[0]!.push({ v: 1, type: 'snapshot', resource: 'sessions', items: [fx.sessionSummary] } satisfies LiveFrame);
    sockets[0]!.push({ v: 1, type: 'snapshot', resource: 'audit', items: [{ anything: 1 }] } satisfies LiveFrame);
    expect(machinesStore.get().items.map((m) => m.id)).toEqual([fx.SESSION]);
  });

  it('a delta patches in place and a delete removes the row', () => {
    installFetch();
    liveClient.start();
    sockets[0]!.push({ v: 1, type: 'snapshot', resource: 'sessions', items: [fx.sessionSummary, fx.sessionNeeds] } satisfies LiveFrame);
    sockets[0]!.push({
      v: 1,
      type: 'delta',
      resource: 'sessions',
      op: 'update',
      id: 'orca-dev-3',
      item: { ...fx.sessionNeeds, state: 'running' },
      seq: 2,
    } satisfies LiveFrame);
    const after = machinesStore.get().items;
    expect(after.map((m) => m.id)).toEqual([fx.SESSION, 'orca-dev-3']);
    expect(after[1]?.state).toBe('running');

    sockets[0]!.push({
      v: 1,
      type: 'delta',
      resource: 'sessions',
      op: 'delete',
      id: fx.SESSION,
      item: null,
      seq: 3,
    } satisfies LiveFrame);
    expect(machinesStore.get().items.map((m) => m.id)).toEqual(['orca-dev-3']);
  });

  it('garbage is ignored: broken JSON, a foreign protocol version, a bad frame', async () => {
    installFetch();
    liveClient.start();
    sockets[0]!.push(hello('rt_g'));
    // A raw text frame that is not JSON at all.
    sockets[0]!.onmessage?.({ data: 'not json at all' });
    // A frame from a protocol version we do not speak.
    sockets[0]!.onmessage?.({ data: JSON.stringify({ v: 2, type: 'hello', resumeToken: 'rt_9' }) });
    expect(sessionStorage.getItem('cmxweb.ws.resume')).toBe('rt_g');
    expect(liveStore.get().status).toBe('live');
    await flush();
  });

  it('a forbidden error frame is survivable — the stream stays live', () => {
    installFetch();
    liveClient.start();
    sockets[0]!.push({ v: 1, type: 'error', code: 'forbidden', message: 'role read-only cannot subscribe' } satisfies LiveFrame);
    expect(liveStore.get().status).toBe('live');
  });
});

describe('reconnect', () => {
  it('a drop schedules a retry within the jittered window and reconnects after the REST refetch', async () => {
    vi.useFakeTimers();
    const calls = installFetch();
    liveClient.start();
    sockets[0]!.accept();
    sockets[0]!.push(hello('rt_1'));

    const before = Date.now();
    sockets[0]!.drop(1006);
    await flush();
    const s = liveStore.get();
    expect(s.status).toBe('reconnecting');
    expect(s.nextRetryAt).not.toBeNull();
    // Full jitter on the 3s window: base/2 + rand*base/2 ∈ (1500, 3000].
    expect(s.nextRetryAt! - before).toBeGreaterThan(1_000);
    expect(s.nextRetryAt! - before).toBeLessThanOrEqual(3_000);

    await vi.advanceTimersByTimeAsync(3_100);
    expect(sockets).toHaveLength(2);
    // The documented order: one REST re-fetch, then the stream resumes.
    expect(calls.filter((c) => c.method === 'GET' && c.url === '/api/v1/sessions')).toHaveLength(1);
    expect(new URL(sockets[1]!.url).searchParams.get('resume')).toBe('rt_1');
    await flush();
  });

  it('4402: the resume token is rejected — drop it and reconnect cold', async () => {
    vi.useFakeTimers();
    installFetch();
    liveClient.start();
    sockets[0]!.push(hello('rt_1'));
    expect(sessionStorage.getItem('cmxweb.ws.resume')).toBe('rt_1');

    sockets[0]!.drop(4402);
    await flush();
    expect(sessionStorage.getItem('cmxweb.ws.resume')).toBeNull();

    await vi.advanceTimersByTimeAsync(3_100);
    expect(sockets).toHaveLength(2);
    expect(new URL(sockets[1]!.url).searchParams.has('resume')).toBe(false);
    await flush();
  });

  it('4403: the role is denied on the stream — stay put, do not retry', async () => {
    vi.useFakeTimers();
    installFetch();
    liveClient.start();
    sockets[0]!.push(hello('rt_1'));

    sockets[0]!.drop(4403);
    await flush();
    expect(liveStore.get().status).toBe('live');

    // Nothing was scheduled — an hour of timers must not grow a socket.
    await vi.advanceTimersByTimeAsync(3_600_000);
    expect(sockets).toHaveLength(1);
  });
});

describe('the `online` event and startLive', () => {
  it('coming back online reconnects immediately (B5/B6 through the window listener)', async () => {
    vi.useFakeTimers();
    installFetch();
    liveClient.start();
    sockets[0]!.push(hello('rt_1'));

    window.dispatchEvent(new Event('online'));
    expect(sockets).toHaveLength(2);
    // attempt reset by reconnectNow: the status is the cold-connect one.
    expect(liveStore.get().status).toBe('connecting');

    // The superseded socket's close must not schedule a second retry — the
    // B5 bug grew one extra live connection per retry.
    await vi.advanceTimersByTimeAsync(60_000);
    expect(sockets).toHaveLength(2);
    expect(liveStore.get().status).toBe('connecting');
    await flush();
  });

  it('stop takes the socket and the listener down — online again is silent', async () => {
    vi.useFakeTimers();
    installFetch();
    liveClient.start();
    sockets[0]!.accept();
    sockets[0]!.push(hello('rt_1'));

    liveClient.stop();
    expect(sockets[0]!.readyState).toBe(3);

    window.dispatchEvent(new Event('online'));
    await vi.advanceTimersByTimeAsync(60_000);
    // The listener was removed on stop — no zombie reconnect.
    expect(sockets).toHaveLength(1);
  });

  it('startLive loads the session first when it is still checking', async () => {
    installFetch();
    sessionStore.set({ status: 'checking', me: null, intendedPath: null });
    await startLive();
    expect(sessionStore.get().status).toBe('authed');
    expect(sockets).toHaveLength(1);
  });
});