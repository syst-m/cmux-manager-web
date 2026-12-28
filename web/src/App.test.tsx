/**
 * App — the shell and its three boot obligations. What is pinned here:
 *
 *  - **cold boot**: `status: 'checking'` renders only the login stage — no
 *    chrome over a half-loaded identity — and the full shell arrives when
 *    startLive()'s session load settles.
 *  - **B1**: a 500 on `/api/v1/me` is an error, not a sign-out: the error
 *    screen says so with a Retry instead of dropping an admin onto the login
 *    form. Only a 401 reaches the login card.
 *  - **the shell is the route table**: 7 sidebar links, 4 phone tabs
 *    (Over·Mach·Attn·You), and an unknown path falls back to Overview.
 *  - **B6**: the live WebSocket actually opens from the shell, and a hello
 *    frame flips the topbar indicator from connecting to live.
 *  - **WP62**: the topbar sign-out control — the POST it makes, the state clears
 *    it owes (session anon, machines cold, the live socket and its resume token
 *    dead), and the two failure arms: a 401 still signs out; anything else is a
 *    toast and stays signed in.
 *  - the global ⌘K binding and the `cmx-toast` event seam both work without
 *    a page involved.
 */

import { act } from 'react';
import { describe, expect, it, beforeEach, afterEach, vi } from 'vitest';
import { App } from './App';
import { machinesStore, paletteStore, sessionStore, toastStore } from './state/app';
import { initials } from './lib/format';
import * as fx from './test/fixtures';
import { click, mount, res, resetStores, seedMachines, stubWebSocket, tableWith, text } from './test/harness';

beforeEach(() => {
  resetStores();
  try {
    sessionStorage.clear();
  } catch {
    /* jsdom always has it */
  }
  stubWebSocket();
});

afterEach(() => {
  vi.useRealTimers();
});

const q = (root: HTMLElement, sel: string) => root.querySelector(sel);

describe('App', () => {
  it('cold boot shows only the login stage until the session settles', async () => {
    resetStores(null); // status: 'checking'
    const m = mount('/overview', <App />);

    expect(q(m.container, '.login-stage')).toBeTruthy();
    expect(q(m.container, '.app')).toBeNull(); // no chrome over a half-loaded identity

    await m.load(); // startLive() resolves: /api/v1/me said authed
    expect(sessionStore.get().status).toBe('authed');
    expect(q(m.container, '.login-stage')).toBeNull();
    expect(q(m.container, '.app')).toBeTruthy();
    expect(q(m.container, '.sidebar')).toBeTruthy();
    expect(q(m.container, '.topbar')).toBeTruthy();
    expect(q(m.container, '.content')).toBeTruthy();
    expect(q(m.container, '.tabbar')).toBeTruthy();
  });

  it('the sidebar is the whole route table and the foot carries the identity', () => {
    const m = mount('/overview', <App />);
    const links = [...m.container.querySelectorAll('.sidebar .nav a')] as HTMLAnchorElement[];
    expect(links.map((l) => l.getAttribute('href'))).toEqual([
      '/overview',
      '/machines',
      '/attention',
      '/config',
      '/secrets',
      '/audit',
      '/users',
      '/settings',
    ]);

    const tabs = [...m.container.querySelectorAll('.tabbar a')] as HTMLAnchorElement[];
    // The ico glyph is a child span; the label is the trailing text.
    expect(tabs.map((t) => text(t).replace(/^[^A-Za-z]+/, ''))).toEqual(['Over', 'Mach', 'Attn', 'You']);

    expect(text(q(m.container, '.sidebar-foot') as HTMLElement)).toContain(fx.user.username);
    expect(text(q(m.container, '.sidebar-foot') as HTMLElement)).toContain(fx.user.role ?? '');
    expect(q(m.container, '.topbar-right .avatar')?.getAttribute('title')).toBe(`${fx.user.username} · ${fx.user.role}`);
    expect(q(m.container, '.topbar-right .avatar')?.textContent).toBe(initials(fx.user.username ?? '??'));
  });

  it('an unknown path renders the Overview fallback with empty crumbs', () => {
    seedMachines([fx.sessionSummary, fx.sessionNeeds]);
    const m = mount('/nowhere', <App />);
    expect(q(m.container, '.crumbs')?.textContent).toBe('');
    expect(text(m.container)).toContain(fx.sessionSummary.id);
    expect(text(m.container)).toContain(fx.sessionNeeds.id);
  });

  it('the live stream opens from the shell and a hello frame turns the indicator live', () => {
    const sockets = stubWebSocket();
    const m = mount('/overview', <App />);
    expect(sockets).toHaveLength(1);
    expect(new URL(sockets[0]!.url).pathname).toBe('/api/v1/ws/live');

    expect(text(q(m.container, '.topbar-right .live') as HTMLElement)).toBe('connecting…');
    sockets[0]!.push({ v: 1, type: 'hello', resumeToken: 'resume-1' });
    expect(text(q(m.container, '.topbar-right .live') as HTMLElement)).toBe('live');
    expect(sessionStorage.getItem('cmxweb.ws.resume')).toBe('resume-1');
  });

  it('a 401 on the identity read is a sign-out: the login card, no error panel', async () => {
    resetStores(null);
    const m = mount(
      '/overview',
      <App />,
      tableWith({ 'GET /api/v1/me': res({ error: { code: 'unauthenticated', message: 'no cookie', requestId: 'r' } }, { status: 401 }) }),
    );
    await m.load();
    expect(sessionStore.get().status).toBe('anon');
    expect(q(m.container, '.login-card')).toBeTruthy();
    expect(q(m.container, '.sidebar')).toBeNull();
    expect(q(m.container, '.error-panel')).toBeNull();
  });

  it('a 500 on the identity read is B1: the error screen with Retry, not a login form', async () => {
    resetStores(null);
    const m = mount(
      '/overview',
      <App />,
      tableWith({ 'GET /api/v1/me': res({ error: { code: 'internal', message: 'the database blinked', requestId: 'r' } }, { status: 500 }) }),
    );
    await m.load();
    expect(sessionStore.get().status).toBe('error');
    const panel = q(m.container, '.error-panel') as HTMLElement;
    expect(panel).toBeTruthy();
    expect(text(panel)).toContain('Retry');
    expect(q(m.container, '.login-card')).toBeTruthy(); // inside the login stage
  });

  it('⌘K opens the palette from anywhere; again closes it', () => {
    const m = mount('/overview', <App />);
    expect(paletteStore.get()).toBe(false);

    const chord = () =>
      act(() => {
        window.dispatchEvent(new KeyboardEvent('keydown', { key: 'k', metaKey: true, bubbles: true, cancelable: true }));
      });
    chord();
    expect(paletteStore.get()).toBe(true);
    expect(q(m.container, '.palette')).toBeTruthy();

    chord();
    expect(paletteStore.get()).toBe(false);
    expect(q(m.container, '.palette')).toBeNull();
  });

  it('the search button in the topbar opens the palette too', () => {
    const m = mount('/overview', <App />);
    click(q(m.container, '.topbar .search') as HTMLElement);
    expect(paletteStore.get()).toBe(true);
  });

  it('the topbar Sign out control posts the logout and drops the session to the login screen', async () => {
    seedMachines([fx.sessionSummary]);
    const sockets = stubWebSocket();
    const m = mount('/overview', <App />);
    // A live session has a resume token — the one the sign-out has to kill with it.
    sockets[0]!.push({ v: 1, type: 'hello', resumeToken: 'resume-1' });
    expect(sessionStorage.getItem('cmxweb.ws.resume')).toBe('resume-1');

    const btn = q(m.container, '.topbar-right button.btn') as HTMLElement;
    expect(text(btn)).toBe('Sign out');

    click(btn);
    await m.load();

    // The POST the control owes — exactly one, on the logout URL.
    expect(m.calls.filter((c) => c.method === 'POST' && c.url.split('?')[0] === '/api/v1/logout')).toHaveLength(1);

    // The client-side half: the session anon with the loadSession-style intended
    // path, the machine store cold again, the resume token gone, and the socket
    // stopped — a backoff-looping one would have constructed a second here.
    const here = window.location.pathname + window.location.search;
    expect(sessionStore.get()).toEqual({ status: 'anon', me: null, intendedPath: here === '/login' ? null : here });
    expect(machinesStore.get()).toEqual({ status: 'loading', items: [] });
    expect(sessionStorage.getItem('cmxweb.ws.resume')).toBeNull();
    expect(sockets).toHaveLength(1);

    // The screen half: the login card replaces the shell.
    expect(q(m.container, '.login-card')).toBeTruthy();
    expect(q(m.container, '.app')).toBeNull();
  });

  it('a failed logout that is not a 401 is a report, not a sign-out', async () => {
    const m = mount(
      '/overview',
      <App />,
      tableWith({ 'POST /api/v1/logout': res({ error: { code: 'internal', message: 'the session store blinked', requestId: 'r' } }, { status: 500 }) }),
    );
    click(q(m.container, '.topbar-right button.btn') as HTMLElement);
    await m.load();

    // The server never answered, so the session may still be live — the user keeps
    // it and hears the errorName (§5: the SPA names the failing thing by code).
    expect(sessionStore.get().status).toBe('authed');
    expect(q(m.container, '.login-card')).toBeNull();
    expect(text(q(m.container, '.toast.toast-error') as HTMLElement)).toContain('internal');

    // And don't leak it: the queue holds 5s, `resetStores` does not clear it, and
    // the next test asserts the first `.toast-error` row it finds.
    toastStore.set([]);
  });

  it('a 401 on the logout itself still signs out: the session was already dead', async () => {
    seedMachines([fx.sessionSummary]);
    const m = mount(
      '/overview',
      <App />,
      tableWith({ 'POST /api/v1/logout': res({ error: { code: 'unauthenticated', message: 'no session', requestId: 'r' } }, { status: 401 }) }),
    );
    click(q(m.container, '.topbar-right button.btn') as HTMLElement);
    await m.load();

    // The idle TTL fired under an open tab: logout answered 401, and the client
    // clears the corpse rather than keeping a session the server no longer knows.
    expect(sessionStore.get().status).toBe('anon');
    expect(machinesStore.get().items).toHaveLength(0);
    expect(q(m.container, '.login-card')).toBeTruthy();
    expect(q(m.container, '.app')).toBeNull();
  });

  it('a cmx-toast event surfaces in the toast region as an error', () => {
    const m = mount('/overview', <App />);
    act(() => {
      window.dispatchEvent(new CustomEvent('cmx-toast', { detail: 'Host key regeneration failed' }));
    });
    const row = q(m.container, '.toast.toast-error');
    expect(row).toBeTruthy();
    expect(text(row as HTMLElement)).toContain('Host key regeneration failed');
  });
});