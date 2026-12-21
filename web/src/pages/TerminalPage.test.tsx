/**
 * Render test for `/machines/:name/terminal`.
 *
 * The xterm surface is lazy-loaded (and pulls in a stylesheet), so it is
 * mocked here — the page's own contract is the `connect` read it makes and the
 * bar it renders from it: the host:port the shell dials, and the known-hosts
 * note + fix that first connects hinge on. The mock also proves the lazy
 * import resolves and the Suspense fallback is replaced.
 */

import { beforeEach, describe, expect, it, vi } from 'vitest';
import { Route, Routes } from 'react-router-dom';

vi.mock('../components/Terminal', () => ({
  Terminal: ({ session }: { session: string }) => <div className="term-mock" data-session={session} />,
}));

import { TerminalPage } from './TerminalPage';
import * as fx from '../test/fixtures';
import { mount, res, resetStores, tableWith, text } from '../test/harness';

const page = (
  <Routes>
    <Route path="/machines/:name/terminal" element={<TerminalPage />} />
  </Routes>
);

describe('TerminalPage', () => {
  beforeEach(() => resetStores());

  it('reads the connect info and renders the bar with the host, port and known-hosts guidance', async () => {
    const m = mount(`/machines/${fx.SESSION}/terminal`, page);
    // The lazy xterm's Suspense fallback is the page's skeleton: the page is
    // skeleton until the lazy module resolves and the fallback is replaced.
    expect(m.container.querySelector('.skel-rows[aria-busy="true"]')).toBeTruthy();
    expect(m.container.querySelector('.term-mock')).toBeNull();
    await m.load();
    expect(m.container.querySelector('.skel-rows[aria-busy="true"]')).toBeNull();

    expect(m.calls.map((c) => `${c.method} ${c.url}`)).toEqual([`GET /api/v1/sessions/${fx.SESSION}/connect`]);
    expect(m.container.querySelector('h1')?.textContent).toBe(fx.SESSION);

    const bar = m.container.querySelector('.term-bar') as HTMLElement;
    expect(text(bar)).toContain(fx.SESSION);
    expect(bar.querySelector('.ctl')?.textContent).toBe(`ws/exec · ${fx.connectInfo.ssh?.host}:${fx.connectInfo.ssh?.port}`);
    expect(bar.querySelector('.ctl')?.getAttribute('title')).toBe(fx.connectInfo.knownHosts?.note);

    // The known-hosts guidance the spec carries (note + fix), not a generic hint.
    expect(text(m.container)).toContain(fx.connectInfo.knownHosts?.note);
    expect(text(m.container)).toContain(fx.connectInfo.knownHosts?.fix);

    // The lazy xterm surface resolved and replaced the Suspense fallback.
    expect(m.container.querySelector('.term-mock')?.getAttribute('data-session')).toBe(fx.SESSION);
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
    expect(m.container.querySelector('.term-mock')).toBeTruthy();
  });
});
