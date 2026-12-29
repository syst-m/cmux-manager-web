/**
 * The test harness: a fetch stub with a stubbed response per URL, and a
 * `render` that mounts real components with react-dom (no @testing-library —
 * the stack constraint in docs/plan.md §8 Q6 keeps the dependency list short,
 * and `createRoot` + `act` are enough to catch M5's bug class).
 *
 * The fetch stub is the load-bearing part. It answers from `fixtures.ts` keyed
 * by `"METHOD /path"`, and a URL the client requests that the stub does not
 * know answers `404 not_found` — so a page that fetches the wrong path throws
 * `ApiError` instead of rendering an empty card and passing.
 */

import { act } from 'react';
import type { ReactElement } from 'react';
import { onTestFinished } from 'vitest';
import { createRoot } from 'react-dom/client';
import { MemoryRouter } from 'react-router-dom';
import { applySnapshot, machinesStore, sessionStore } from '../state/app';
import type { SessionSummary, User } from '../api/types';
import * as fx from './fixtures';

// React's `act` refuses to work (and warns on every call) unless the global
// flag says this is a test environment — @testing-library sets it, and the
// stack constraint (Q6) says there is no @testing-library here, so the
// harness sets it itself.
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

// ─── Browser APIs jsdom does not implement ──────────────────────────────────

// Terminal.tsx observes its host element; jsdom has no ResizeObserver, so the
// constructor is stubbed (the pages that matter are still really rendered).
if (typeof globalThis.ResizeObserver === 'undefined') {
  class StubResizeObserver {
    observe(): void {}
    unobserve(): void {}
    disconnect(): void {}
  }
  globalThis.ResizeObserver = StubResizeObserver as unknown as typeof ResizeObserver;
}

// ─── The fetch stub ─────────────────────────────────────────────────────────

export interface Call {
  method: string;
  url: string;
  headers: Record<string, string>;
  body?: string;
}

interface StubResponse {
  __stub: true;
  body?: unknown;
  text?: string;
  status: number;
  headers: Record<string, string>;
}

/** A stubbed answer with a non-default status or extra headers. */
export function res(body: unknown, init: { status?: number; headers?: Record<string, string> } = {}): StubResponse {
  return { __stub: true, body, status: init.status ?? 200, headers: init.headers ?? {} };
}

/** A non-JSON answer (the one text endpoint in the contract, `/metrics`). */
export function textRes(text: string, init: { status?: number; headers?: Record<string, string> } = {}): StubResponse {
  return { __stub: true, text, status: init.status ?? 200, headers: { 'content-type': 'text/plain', ...(init.headers ?? {}) } };
}

type RouteTable = Record<string, unknown>;

/** `"METHOD /path"` → the fixture every client method and page test reads from. */
export const routes: RouteTable = {
  'GET /healthz': fx.health,
  'GET /api/v1/healthz': fx.health,
  'GET /readyz': fx.health,
  'GET /api/v1/readyz': fx.health,
  'GET /metrics': textRes('# TYPE up gauge\nup 1\n'),
  'POST /api/v1/login/local': fx.loginResult,
  'POST /api/v1/logout': fx.loginResult,
  'GET /api/v1/me': fx.user,
  'GET /api/v1/version': fx.version,
  'GET /api/v1/sessions': fx.sessionList,
  [`GET /api/v1/sessions/${fx.SESSION}`]: fx.sessionDetail,
  [`GET /api/v1/sessions/${fx.SESSION}/events`]: fx.eventList,
  [`GET /api/v1/sessions/${fx.SESSION}/containers`]: fx.containerStatuses,
  [`GET /api/v1/sessions/${fx.SESSION}/stats`]: fx.sessionStats,
  [`GET /api/v1/sessions/${fx.SESSION}/metrics`]: fx.sessionMetrics,
  [`GET /api/v1/sessions/${fx.SESSION}/connect`]: fx.connectInfo,
  [`GET /api/v1/sessions/${fx.SESSION}/drift`]: fx.driftReport,
  [`GET /api/v1/sessions/${fx.SESSION}/config`]: fx.sessionConfig,
  [`GET /api/v1/sessions/${fx.SESSION}/logs`]: fx.logPage,
  [`POST /api/v1/sessions/${fx.SESSION}/restart`]: fx.sessionActionResult,
  [`POST /api/v1/sessions/${fx.SESSION}/rollout`]: fx.sessionActionResult,
  [`POST /api/v1/sessions/${fx.SESSION}/scale`]: fx.sessionActionResult,
  // Index rows 50–51 — the machine-owner pair (wp-users-rbac).
  [`GET /api/v1/sessions/${fx.SESSION}/owner`]: fx.machineOwner,
  [`PUT /api/v1/sessions/${fx.SESSION}/owner`]: fx.machineOwner,
  [`GET /api/v1/sessions/${fx.SESSION}/keys`]: fx.keysList,
  [`PUT /api/v1/sessions/${fx.SESSION}/keys/authorized`]: res(fx.authorizedKeyResult, { headers: { ETag: 'W/"auth-2"' } }),
  [`POST /api/v1/sessions/${fx.SESSION}/keys/host:regenerate`]: fx.hostKeyRegenerateResult,
  'GET /api/v1/config/env': res(fx.configEnv, { headers: { ETag: 'W/"env-1"' } }),
  // The ETag header is the If-Match target for the file writes (§1.5) — the only
  // place the client reads a response header, so the stub has to carry one.
  'GET /api/v1/config/files': res(fx.configFiles, { headers: { ETag: 'W/"files-1"' } }),
  'GET /api/v1/config/history': fx.configHistory,
  'GET /api/v1/config/history/rev_9/diff': fx.configDiff,
  'PUT /api/v1/config/env/LOG_LEVEL': res(fx.configWriteResult, { headers: { ETag: 'W/"env-2"' } }),
  'PUT /api/v1/config/files/agents.md': res(fx.configWriteResult, { headers: { ETag: 'W/"files-2"' } }),
  [`POST /api/v1/sessions/${fx.SESSION}/leases`]: fx.leaseWithToken,
  [`GET /api/v1/sessions/${fx.SESSION}/leases`]: fx.leaseList,
  'POST /api/v1/leases/lease_1:revoke': fx.lease,
  'POST /api/v1/leases/lease_1:rotate': fx.leaseWithToken,
  'GET /api/v1/users': fx.userList,
  'PUT /api/v1/users/u_1/role': fx.user,
  'GET /api/v1/users/u_1/tokens': fx.tokenList,
  'POST /api/v1/users/u_1/tokens': fx.tokenCreateResult,
  'DELETE /api/v1/users/u_1/tokens/tok_1': res(null, { status: 204 }),
  // §9.2's grant family for u_1 — the Users page's NamespaceGrantPanel reads
  // another account's rows through the route, not through `me` (wp-users-rbac).
  'GET /api/v1/users/u_1/namespaces': fx.namespaceGrantList,
  'POST /api/v1/users/u_1/namespaces': fx.namespaceGrant,
  'DELETE /api/v1/users/u_1/namespaces/cmux-u-sam': res(null, { status: 204 }),
  'GET /api/v1/audit': fx.auditList,
  'GET /api/v1/query': fx.queryResult,
  'GET /api/v1/query_range': fx.queryResult,
  [`POST /api/v1/sessions/${fx.SESSION}/secrets/ssh-key:reveal`]: fx.revealResult,
};

/** The default table plus per-test overrides (a failing status, a dry-run body). */
export function tableWith(overrides: RouteTable): RouteTable {
  return { ...routes, ...overrides };
}

function toResponse(value: unknown): Response {
  const stub: StubResponse =
    typeof value === 'object' && value !== null && '__stub' in (value as StubResponse)
      ? (value as StubResponse)
      : { __stub: true, body: value, status: 200, headers: {} };
  const body = stub.text ?? (stub.status === 204 || stub.body === null ? null : JSON.stringify(stub.body));
  return new Response(body, { status: stub.status, headers: { 'content-type': 'application/json', ...stub.headers } });
}

/**
 * Replace `globalThis.fetch` with a stub over `table` and return the recorded
 * calls. Every request the client makes is recorded with its headers, so a test
 * can assert the verb, the path, the query string, `X-Cmxweb` and
 * `Idempotency-Key` from the same array.
 */
export function installFetch(table: RouteTable = routes): Call[] {
  const calls: Call[] = [];
  const realFetch = globalThis.fetch;
  const stub = async (input: RequestInfo | URL, init: RequestInit = {}): Promise<Response> => {
    const raw = typeof input === 'string' ? input : input.toString();
    const url = raw.startsWith('http') ? new URL(raw).pathname : raw.split('?')[0];
    const method = init.method ?? 'GET';
    calls.push({
      method,
      url: raw,
      headers: Object.fromEntries(new Headers(init.headers).entries()),
      body: typeof init.body === 'string' ? init.body : undefined,
    });
    const hit = table[`${method} ${url}`];
    if (hit === undefined) {
      // An unknown URL must fail loudly with the URL in the message: that is how
      // a page fetching `/api/v1/machine` instead of `/api/v1/sessions/x` shows up.
      return toResponse(
        res({ error: { code: 'not_found', message: `no stub for ${method} ${url}`, requestId: 'stub' } }, { status: 404 }),
      );
    }
    return toResponse(hit);
  };
  globalThis.fetch = stub as unknown as typeof fetch;
  // Restore on the next tick's cleanup is the caller's job; tests use `withFetch`.
  void realFetch;
  return calls;
}

/** Install the stub for one test and restore the previous fetch afterwards. */
export function withFetch(table: RouteTable = routes, run: (calls: Call[]) => void | Promise<void>): Promise<void> {
  const prev = globalThis.fetch;
  const calls = installFetch(table);
  return Promise.resolve()
    .then(() => run(calls))
    .finally(() => {
      globalThis.fetch = prev;
    });
}

// ─── Rendering ──────────────────────────────────────────────────────────────

export interface Rendered {
  container: HTMLElement;
  unmount: () => void;
}

/** Mount `el` in a detached-but-connected container and flush effects. */
export function render(el: ReactElement): Rendered {
  const container = document.createElement('div');
  document.body.appendChild(container);
  const root = createRoot(container);
  act(() => root.render(el));
  return {
    container,
    unmount: () => {
      act(() => root.unmount());
      container.remove();
    },
  };
}

/** Mount a page at `path` the way the router mounts it. */
export function renderAt(path: string, el: ReactElement): Rendered {
  return render(
    <MemoryRouter initialEntries={[path]}>{el}</MemoryRouter>,
  );
}

/** Drain the microtask queue inside `act` so pending fetch promises settle. */
export async function flush(): Promise<void> {
  await act(async () => {
    for (let i = 0; i < 12; i++) await Promise.resolve();
  });
}

export interface Mounted extends Rendered {
  /** Every request the page made, in order (the stub records them all). */
  calls: Call[];
  /** Settle the in-flight requests inside `act` — assert after this, not before. */
  load: () => Promise<void>;
}

/**
 * Mount a page at `path` with the fetch stub installed, and unmount + restore
 * fetch when the test finishes — so a test can render, flush, interact, and
 * still assert on the requests its clicks caused.
 */
export function mount(path: string, el: ReactElement, table: RouteTable = routes): Mounted {
  const prev = globalThis.fetch;
  const calls = installFetch(table);
  const r = renderAt(path, el);
  onTestFinished(() => {
    r.unmount();
    globalThis.fetch = prev;
  });
  return { ...r, calls, load: flush };
}

/** Mount and let the fixture responses settle, then hand back the DOM + calls. */
export async function mountAndLoad(path: string, el: ReactElement, table: RouteTable = routes): Promise<Mounted> {
  const m = mount(path, el, table);
  await m.load();
  return m;
}

/** Mark the session as signed in (pages gate on `sessionStore`, App gates on it too). */
export function signInAs(user: User = fx.user): void {
  sessionStore.set({ status: 'authed', me: user, intendedPath: null });
}

/**
 * Put both singleton stores back to a cold start. The stores are module state,
 * so without this the first test's fetch answers the second test's page (the
 * page sees `status: 'ready'`, skips the request, and the test asserts on the
 * previous fixture). Every page test calls this in `beforeEach`.
 */
export function resetStores(user: User | null = fx.user): void {
  sessionStore.set({ status: user ? 'authed' : 'checking', me: user, intendedPath: null });
  machinesStore.set({ status: 'loading', items: [] });
}

/** Seed the machine store the sidebar/Overview/Machines all read from. */
export function seedMachines(items: SessionSummary[] = fx.sessionList.items): void {
  applySnapshot(items);
}

/** The visible text of a container, whitespace-collapsed. */
export function text(el: HTMLElement): string {
  return (el.textContent ?? '').replace(/\s+/g, ' ').trim();
}

/** Fire a real DOM event the way a user would (React 19 listens on the root). */
export function click(el: Element): void {
  act(() => {
    el.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true }));
  });
}

/** Set an input's value and fire the change event React listens for. */
export function setValue(el: HTMLInputElement | HTMLTextAreaElement, value: string): void {
  act(() => {
    const proto = el instanceof HTMLTextAreaElement ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
    const setter = Object.getOwnPropertyDescriptor(proto, 'value')?.set;
    setter?.call(el, value);
    el.dispatchEvent(new Event('input', { bubbles: true }));
  });
}

/** Set a select's value and fire the change event React listens for. */
export function setSelect(el: HTMLSelectElement, value: string): void {
  act(() => {
    const setter = Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, 'value')?.set;
    setter?.call(el, value);
    el.dispatchEvent(new Event('change', { bubbles: true }));
  });
}

/** Fire the submit event on a form (jsdom's click-to-submit is unreliable). */
export function submit(form: HTMLFormElement): void {
  act(() => {
    form.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
  });
}

// ─── WebSockets ─────────────────────────────────────────────────────────────

export interface FakeSocket {
  url: string;
  onmessage: ((ev: { data: string }) => void) | null;
  onclose: (() => void) | null;
  send(data: string): void;
  close(): void;
  /** Push a server frame into `onmessage` the way the live stream would. */
  push(frame: unknown): void;
}

/**
 * Replace `globalThis.WebSocket` with a fake and return the array it pushes
 * every constructed socket into. jsdom's own WebSocket tries a real connection
 * and reconnects on timers, so the live pages are tested against this instead:
 * the URL the page built is recorded, and `push` delivers a frame synchronously
 * inside `act` (M2's frame-union bug class is only catchable by delivering one).
 */
export function stubWebSocket(): FakeSocket[] {
  const created: FakeSocket[] = [];
  class Fake {
    onmessage: ((ev: { data: string }) => void) | null = null;
    onclose: (() => void) | null = null;
    sent: string[] = [];

    constructor(public url: string) {
      created.push(this);
    }
    send(data: string): void {
      this.sent.push(data);
    }
    close(): void {
      this.onclose?.();
    }
    push(frame: unknown): void {
      act(() => this.onmessage?.({ data: JSON.stringify(frame) }));
    }
  }
  globalThis.WebSocket = Fake as unknown as typeof WebSocket;
  return created;
}
