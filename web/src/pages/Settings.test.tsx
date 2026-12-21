/**
 * Render test for `/settings` — the identity, the build, and the theme switch.
 *
 * The page is small but it is the only place the SPA shows the `User` the
 * session read returns (B1's payload) next to the version the binary reports,
 * and the theme segment is the one control that writes client state. The
 * metrics-proxy row is asserted in both of its states, since a degraded proxy
 * has to say so rather than disappear.
 */

import { beforeEach, describe, expect, it } from 'vitest';
import { Route, Routes } from 'react-router-dom';
import { Settings } from './Settings';
import * as fx from '../test/fixtures';
import { click, mount, res, resetStores, tableWith, text } from '../test/harness';
import { setTheme, themeStore } from '../state/app';

const page = (
  <Routes>
    <Route path="/settings" element={<Settings />} />
  </Routes>
);

const seg = (m: ReturnType<typeof mount>, label: string): Element => {
  const hit = [...m.container.querySelectorAll('.seg[aria-label="Theme"] button')].find((b) => b.textContent === label);
  if (!hit) throw new Error(`no theme button labelled ${label}`);
  return hit;
};

describe('Settings', () => {
  beforeEach(() => {
    setTheme('dark'); // the store is module state — pin it before mounting so the segment is deterministic
    resetStores();
  });

  it('shows who you are, the build version, and the proxy health', async () => {
    const m = mount('/settings', page);
    // No loading state: the page renders synchronously from the session store,
    // with '—' placeholders until the version read lands. Pin the absence.
    expect(m.container.querySelector('.skel-rows[aria-busy="true"]')).toBeNull();
    const versionRow = [...m.container.querySelectorAll('.kv')].find((n) => n.querySelector('.k')?.textContent === 'version');
    expect(versionRow?.querySelector('.v')?.textContent).toBe('—');
    await m.load();

    expect([...m.calls.map((c) => `${c.method} ${c.url}`)].sort()).toEqual([
      'GET /api/v1/query?query=prometheus_build_info',
      'GET /api/v1/version',
    ].sort());

    // B1: the identity card renders the User the session read returned.
    const kvs = [...m.container.querySelectorAll('.kv')].map((n) => [n.querySelector('.k')?.textContent, n.querySelector('.v')?.textContent]);
    expect(kvs).toEqual([
      ['username', 'sam'],
      ['role', 'member'],
      ['source', 'oidc'],
      ['tokens', '2'],
      ['version', `${fx.version.version} (${fx.version.commit.slice(0, 7)})`],
      ['metrics proxy', 'up'],
    ]);
    expect(text(m.container)).toContain('Signed in through the IdP.');

    // The theme segment reflects the store, and clicking the other half changes it.
    expect(seg(m, 'Dark').getAttribute('aria-pressed')).toBe('true');
    expect(seg(m, 'Light').getAttribute('aria-pressed')).toBe('false');
    click(seg(m, 'Light'));
    expect(themeStore.get()).toBe('light');
    expect(seg(m, 'Light').getAttribute('aria-pressed')).toBe('true');
  });

  it('reports an unreachable proxy as degraded, not as a missing card', async () => {
    const m = mount(
      '/settings',
      page,
      tableWith({ 'GET /api/v1/query': res({ error: { code: 'unavailable', message: 'prometheus unreachable', requestId: 'r' } }, { status: 503 }) }),
    );
    await m.load();
    expect(text(m.container)).toContain('unreachable');
    expect(m.container.querySelector('.error-panel')).toBeTruthy();
  });
});
