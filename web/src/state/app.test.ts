/**
 * The client state: theme, session, machine store, attention inbox, toasts and
 * the palette flag. Three contracts carry the whole SPA and are pinned here:
 *
 *  - **loadSession's three arms** — 200 → authed; 401 → anon (the only arm
 *    that may sign you out); anything else → error, so a 500 on `/me` doesn't
 *    render the login screen over a valid session and throw away the route (B1).
 *  - **applySnapshot / applyDelta** — the live stream's two mutations: a
 *    snapshot sorts and replaces; a delta patches or removes *in place*,
 *    keeping insertion order (docs/data-flow.md §4.6 — no optimistic writes).
 *  - **resetStores actually resets** — the harness calls it between every
 *    test; a store that forgets to reset makes the suite order-dependent.
 */

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  applyDelta,
  applySnapshot,
  attentionItems,
  dismissToast,
  loadSession,
  machinesStore,
  paletteStore,
  sessionStore,
  setPaletteOpen,
  setTheme,
  themeStore,
  toast,
  toastStore,
  applyTheme,
} from './app';
import * as fx from '../test/fixtures';
import { installFetch, resetStores, res, tableWith } from '../test/harness';
import type { SessionSummary } from '../api/types';

let restoreFetch: typeof fetch;

beforeEach(() => {
  restoreFetch = globalThis.fetch;
  localStorage.clear();
  resetStores();
  toastStore.set([]);
  paletteStore.set(false);
});

afterEach(() => {
  globalThis.fetch = restoreFetch;
  vi.useRealTimers();
});

const machine = (id: string, patch: Partial<SessionSummary> = {}): SessionSummary => ({
  id,
  runtime: 'cmux',
  state: 'running',
  ready: true,
  restarts: 0,
  drift: false,
  ...patch,
});

describe('theme', () => {
  it('a cold browser (no stored preference) boots on the system preference', () => {
    // jsdom emulates prefers-color-scheme: light, so a fresh localStorage +
    // a fresh module boot must read `light` — the system answer, not a hardcode.
    expect(localStorage.getItem('cmxweb.theme')).toBeNull();
    const system = window.matchMedia('(prefers-color-scheme: light)').matches ? 'light' : 'dark';
    expect(themeStore.get()).toBe(system);
  });

  it('a stored preference wins over the system on the next cold boot', async () => {
    localStorage.setItem('cmxweb.theme', 'dark');
    vi.resetModules();
    const fresh = await import('./app');
    expect(fresh.themeStore.get()).toBe('dark');
    vi.resetModules();
  });

  it('setTheme persists under the documented key and moves the store', () => {
    setTheme('light');
    expect(themeStore.get()).toBe('light');
    expect(localStorage.getItem('cmxweb.theme')).toBe('light');
    setTheme('dark');
    expect(themeStore.get()).toBe('dark');
    expect(localStorage.getItem('cmxweb.theme')).toBe('dark');
  });

  it('applyTheme puts the switch on <html> — the same attribute the mockups use', () => {
    applyTheme('light');
    expect(document.documentElement.dataset.theme).toBe('light');
    applyTheme('dark');
    expect(document.documentElement.dataset.theme).toBe('dark');
  });
});

describe('loadSession', () => {
  it('200 → authed with the me payload', async () => {
    installFetch();
    sessionStore.set({ status: 'checking', me: null, intendedPath: null });
    await loadSession();
    expect(sessionStore.get()).toEqual({ status: 'authed', me: fx.user, intendedPath: null });
  });

  it('401 → anon, and the intended path is where you were', async () => {
    installFetch(tableWith({ 'GET /api/v1/me': res({ error: { code: 'unauthenticated', message: 'no session', requestId: 'r_1' } }, { status: 401 }) }));
    window.history.pushState({}, '', '/secrets');
    sessionStore.set({ status: 'checking', me: null, intendedPath: null });
    await loadSession();
    const s = sessionStore.get();
    expect(s.status).toBe('anon');
    expect(s.me).toBeNull();
    expect(s.intendedPath).toBe('/secrets');
    window.history.pushState({}, '', '/');
  });

  it('the login page itself is not its own intended path', async () => {
    installFetch(tableWith({ 'GET /api/v1/me': res({ error: { code: 'unauthenticated', message: 'no session', requestId: 'r_1' } }, { status: 401 }) }));
    window.history.pushState({}, '', '/login');
    sessionStore.set({ status: 'checking', me: null, intendedPath: null });
    await loadSession();
    expect(sessionStore.get().intendedPath).toBeNull();
    window.history.pushState({}, '', '/');
  });

  it('500 → error arm (B1): not signed out, and the failing code is named', async () => {
    installFetch(tableWith({ 'GET /api/v1/me': res({ error: { code: 'internal', message: 'boom', requestId: 'r_2' } }, { status: 500 }) }));
    sessionStore.set({ status: 'checking', me: null, intendedPath: null });
    await loadSession();
    const s = sessionStore.get();
    expect(s.status).toBe('error');
    expect(s.me).toBeNull();
    expect(s.error).toBe('internal');
  });
});

describe('the machine store', () => {
  it('applySnapshot sorts by id and flips the status to ready', () => {
    applySnapshot([machine('c-3'), machine('a-1'), machine('b-2')]);
    const s = machinesStore.get();
    expect(s.status).toBe('ready');
    expect(s.items.map((m) => m.id)).toEqual(['a-1', 'b-2', 'c-3']);
  });

  it('applyDelta inserts in sorted position and patches in place', () => {
    applySnapshot([machine('a-1'), machine('c-3')]);
    applyDelta('update', 'b-2', machine('b-2'));
    expect(machinesStore.get().items.map((m) => m.id)).toEqual(['a-1', 'b-2', 'c-3']);

    // An update patches in place — the row does not move and nothing is lost.
    applyDelta('update', 'b-2', machine('b-2', { state: 'needs' }));
    const items = machinesStore.get().items;
    expect(items.map((m) => m.id)).toEqual(['a-1', 'b-2', 'c-3']);
    expect(items[1]?.state).toBe('needs');
  });

  it('applyDelta delete removes the row', () => {
    applySnapshot([machine('a-1'), machine('b-2')]);
    applyDelta('delete', 'a-1', null);
    expect(machinesStore.get().items.map((m) => m.id)).toEqual(['b-2']);
  });
});

describe('attentionItems', () => {
  it('the inbox question: only the machines waiting on you', () => {
    const items = attentionItems([
      machine('a-1', { state: 'needs', startedAt: '2026-12-18T07:45:00Z' }),
      machine('b-2', { state: 'running' }),
      machine('c-3', { state: 'CrashLoopBackOff' }),
      machine('d-4', { state: 'needs' }),
    ]);
    expect(items.map((i) => i.machine.id)).toEqual(['a-1', 'd-4']);
    expect(items[0]?.what).toBe('agent needs input — waiting on you');
    expect(items[0]?.since).toBe('2026-12-18T07:45:00Z');
    // startedAt is optional in the spec, so `since` is too (d-4 has none).
    expect(items[1]?.since).toBeUndefined();
  });
});

describe('toasts', () => {
  it('push, kind, and the TTL sweep on fake timers', () => {
    vi.useFakeTimers();
    toast('Lease renewed', 'ok');
    expect(toastStore.get()).toHaveLength(1);
    const [first] = toastStore.get();
    expect(first?.kind).toBe('ok');
    expect(first?.msg).toBe('Lease renewed');

    vi.advanceTimersByTime(4_999);
    expect(toastStore.get()).toHaveLength(1);
    vi.advanceTimersByTime(1);
    expect(toastStore.get()).toHaveLength(0);
  });

  it('ids grow monotonically and dismissToast removes by id', () => {
    toast('first', 'warn');
    toast('second', 'error');
    const ids = toastStore.get().map((t) => t.id);
    expect(ids).toHaveLength(2);
    expect(ids[1]!).toBeGreaterThan(ids[0]!);
    expect(toastStore.get()[1]?.kind).toBe('error');

    dismissToast(ids[0]!);
    expect(toastStore.get().map((t) => t.id)).toEqual([ids[1]]);
  });

  it('a custom ttl wins over the 5s default', () => {
    vi.useFakeTimers();
    toast('short-lived', 'ok', 100);
    vi.advanceTimersByTime(99);
    expect(toastStore.get()).toHaveLength(1);
    vi.advanceTimersByTime(1);
    expect(toastStore.get()).toHaveLength(0);
  });
});

describe('palette flag + resetStores', () => {
  it('setPaletteOpen moves the flag', () => {
    expect(paletteStore.get()).toBe(false);
    setPaletteOpen(true);
    expect(paletteStore.get()).toBe(true);
    setPaletteOpen(false);
    expect(paletteStore.get()).toBe(false);
  });

  it('resetStores puts every store back to a cold start', () => {
    // Dirty everything the reset is supposed to clean.
    sessionStore.set({ status: 'error', me: null, intendedPath: '/x', error: 'internal' });
    machinesStore.set({ status: 'ready', items: [machine('leftover')] });
    applySnapshot([machine('leftover')]);
    sessionStore.set({ status: 'anon', me: null, intendedPath: '/login' });

    resetStores();
    expect(sessionStore.get()).toEqual({ status: 'authed', me: fx.user, intendedPath: null });
    expect(machinesStore.get()).toEqual({ status: 'loading', items: [] });

    resetStores(null);
    expect(sessionStore.get().status).toBe('checking');
    expect(machinesStore.get()).toEqual({ status: 'loading', items: [] });
  });
});