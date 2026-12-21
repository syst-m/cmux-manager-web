/**
 * Render test for `/login` — mounts the page against the fixture responses.
 *
 * Three findings live in this one file: M6 (the intended path is read *before*
 * it is cleared, so a deep link survives the login instead of everyone landing
 * on /overview), M7 (the spec's `unauthenticated` code, §1.3, is what turns a
 * 401 into the friendly message — `invalid_credentials` never matched), and
 * M8's SSO link, which now points at the spec's `GET /login` instead of the
 * invented `/login/oidc`.
 */

import { beforeEach, describe, expect, it } from 'vitest';
import type { ReactElement } from 'react';
import { useLocation } from 'react-router-dom';
import { Login } from './Login';
import { sessionStore } from '../state/app';
import * as fx from '../test/fixtures';
import { flush, mount, res, submit, setValue, tableWith, text } from '../test/harness';

/** The shell the page renders in: /login shows the form, anywhere else reports the path. */
function Shell(): ReactElement {
  const { pathname } = useLocation();
  return pathname === '/login' ? <Login /> : <span>landed:{pathname}</span>;
}

describe('Login', () => {
  beforeEach(() => {
    sessionStore.set({ status: 'checking', me: null, intendedPath: null });
  });

  it('renders the form, gates submit on input, and links the spec\'s SSO entry point', () => {
    const { container } = mount('/login', <Shell />);
    // No loading state: the form renders synchronously — there is no skeleton
    // on this page, only the busy label on submit. Pin the absence so the
    // no-skeleton report stays honest.
    expect(container.querySelector('.skel-rows[aria-busy="true"]')).toBeNull();
    expect(container.querySelector('#login-user')).toBeTruthy();
    expect(container.querySelector('#login-pass')).toBeTruthy();
    expect(container.querySelector('button[type="submit"]')?.hasAttribute('disabled')).toBe(true);
    // M8: the OIDC entry point the spec has is `GET /login` (a 302 to the IdP).
    expect(container.querySelector('a.btn')?.getAttribute('href')).toBe('/login');
  });

  it('signs in and lands on the path the shell remembered (M6)', async () => {
    sessionStore.set({ status: 'anon', me: null, intendedPath: '/audit' });
    const m = mount('/login', <Shell />);
    setValue(m.container.querySelector('#login-user') as HTMLInputElement, 'sam');
    setValue(m.container.querySelector('#login-pass') as HTMLInputElement, 'hunter2');
    submit(m.container.querySelector('form') as HTMLFormElement);
    await flush();

    expect(m.calls.map((c) => `${c.method} ${c.url}`)).toEqual(['POST /api/v1/login/local']);
    // The shell holds what the endpoint answered — `LoginResult` (username +
    // role, §2.3); the full `User` shape comes from `me()`, which B1 covers.
    expect(sessionStore.get()).toEqual({ status: 'authed', me: fx.loginResult, intendedPath: null });
    expect(text(m.container)).toBe('landed:/audit');
  });

  it('defaults to /overview when nothing was remembered', async () => {
    const m = mount('/login', <Shell />);
    submit(m.container.querySelector('form') as HTMLFormElement);
    await flush();
    expect(text(m.container)).toBe('landed:/overview');
  });

  it('maps a 401 unauthenticated to the friendly message (M7)', async () => {
    const table = tableWith({
      'POST /api/v1/login/local': res(
        { error: { code: 'unauthenticated', message: 'invalid credentials', requestId: 'req_1' } },
        { status: 401 },
      ),
    });
    sessionStore.set({ status: 'anon', me: null, intendedPath: '/audit' });
    const m = mount('/login', <Shell />, table);
    submit(m.container.querySelector('form') as HTMLFormElement);
    await flush();

    // The spec's code is `unauthenticated` (§1.3); the pre-WP7 page checked
    // `invalid_credentials`, so this panel never appeared and the raw message
    // was dumped into the form instead.
    expect(m.container.querySelector('.error-panel')?.textContent).toBe('Wrong username or password.');
    expect(sessionStore.get().status).toBe('anon');
  });
});
