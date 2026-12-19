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
 *  - the global ⌘K binding and the `cmx-toast` event seam both work without
 *    a page involved.
 */

import { act } from 'react';
import { describe, expect, it, beforeEach, afterEach, vi } from 'vitest';
import { App } from './App';
import { paletteStore, sessionStore } from './state/app';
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