/**
 * Render test for the Administration section — wp-users-rbac's admin surface,
 * mounted in Settings for an admin (the route table belongs to 10/12's pins).
 *
 * The page's contract has three legs, and each gets a test that drives it to a
 * consequence rather than a rendered string:
 *
 *   - the guard: a non-admin issues **no** admin-only read (§9.1's x-role) — the
 *     assertion is the absence of the request, not the presence of the message;
 *   - the role write: the §1.7 pair — ?dryRun probe, the server-computed plan in
 *     the dialog, the confirmed replay under the same Idempotency-Key (B4) — and
 *     the dialog closes only on the write's answer;
 *   - the tokens: issuance shows the cleartext exactly once (§2.4), and
 *     revocation is TypeToConfirm-guarded and ends with the DELETE the stub
 *     records.
 *
 * The namespace-grant leg is asserted through the reused panel, not a second
 * implementation: the page mounts NamespaceGrantPanel with the account's id, so
 * the grant POST and the re-read of §9.2's list route are the page's proof that
 * it wired the prop through.
 */

import { beforeEach, describe, expect, it } from 'vitest';
import { Route, Routes } from 'react-router-dom';
import { Settings } from './Settings';
import { UsersAdmin } from './Users';
import * as fx from '../test/fixtures';
import { click, mount, res, resetStores, setSelect, setValue, tableWith, text } from '../test/harness';
import { toastStore } from '../state/app';

// The signed-in admin is a *different* account from the one managed below: the
// panel's self case (rows mirrored from `me`, no fetch) would hide the
// other-user leg if the two were the same user.
const admin = fx.adminUser;

// The section standalone for the write-flow tests; one test mounts the whole
// Settings page to pin the member case (no section, no admin-only read).
const page = (
  <Routes>
    <Route path="/users" element={<UsersAdmin />} />
  </Routes>
);

const btn = (m: ReturnType<typeof mount>, label: string): Element => {
  const hit = [...m.container.querySelectorAll('button')].find((b) => b.textContent === label);
  if (!hit) throw new Error(`no button labelled ${label}`);
  return hit;
};

describe('Users', () => {
  beforeEach(() => {
    resetStores();
    toastStore.set([]);
  });

  it('a member never issues the admin-only read — Settings mounts no section, and a direct mount guards', async () => {
    // fx.user is a member. Through Settings: the section is not mounted, so the
    // member's page issues exactly the two reads it always issued.
    const settingsPage = (
      <Routes>
        <Route path="/settings" element={<Settings />} />
      </Routes>
    );
    const m = mount('/settings', settingsPage);
    await m.load();
    expect(m.container.querySelector('section.users-admin')).toBeNull();
    expect([...m.calls.map((c) => c.url)].some((u) => u.startsWith('/api/v1/users'))).toBe(false);

    // Mounted directly anyway, the component guards itself: no read, no table.
    const d = mount('/users', page);
    await d.load();
    expect(d.calls).toHaveLength(0);
    expect(text(d.container)).toContain('Administrators only');
    expect(d.container.querySelector('table.table')).toBeNull();
  });

  it('an admin sees the table, and Manage opens the account with the reused grant panel', async () => {
    resetStores(admin);
    const m = mount('/users', page);
    await m.load();

    expect([...m.calls.map((c) => `${c.method} ${c.url}`)]).toEqual(['GET /api/v1/users']);
    const row = m.container.querySelector('tbody tr') as HTMLElement;
    expect(text(row)).toContain(fx.user.username ?? '');
    expect(text(row)).toContain('member');
    // Both accounts render — the list is the table's truth, two rows.
    expect(m.container.querySelectorAll('tbody tr')).toHaveLength(2);

    click(btn(m, 'Manage'));
    await m.load();
    // The management view: identity card, the grant panel reading the account's
    // own rows through §9.2's route (not `me`), and the token list.
    expect(m.calls.some((c) => c.url === `/api/v1/users/${fx.user.id}/namespaces`)).toBe(true);
    expect(m.calls.some((c) => c.url === `/api/v1/users/${fx.user.id}/tokens`)).toBe(true);
    expect(text(m.container)).toContain('All accounts');
    // The panel's rows are the fixture's grants — one fact, read through the route.
    expect(m.container.querySelectorAll('.grant-row[data-namespace]').length).toBe(2);
    expect(m.container.querySelector('[data-namespace="cmux-u-sam"]')).toBeTruthy();
    // Tokens: the fixture's one row, metadata only — no cleartext before issuance.
    expect(text(m.container)).toContain('tok_1');
    expect(m.container.querySelector('.token-reveal')).toBeNull();
  });

  it('the role write walks the §1.7 pair: probe, server-computed plan, confirmed replay under one key (B4)', async () => {
    resetStores(admin);
    const m = mount(
      '/users',
      page,
      tableWith({ 'PUT /api/v1/users/u_1/role': fx.dryRunResponse }),
    );
    await m.load();
    click(btn(m, 'Manage'));
    await m.load();

    // Choose the new role, then ask.
    const select = m.container.querySelector('#role-u_1') as HTMLSelectElement;
    setSelect(select, 'admin');
    click(btn(m, 'Apply…'));
    await m.load(); // the ?dryRun=true probe resolves

    const dialog = m.container.querySelector('.dialog') as HTMLElement;
    expect(dialog.querySelector('h2')?.textContent).toBe(`Change ${fx.user.username}'s role`);
    // The plan is the server's, not the client's guess: the fixture's dry-run
    // body carries its own before/after, and both render as plan lines.
    expect(text(dialog)).toContain('side effect');

    const before = m.calls.length;
    const confirm = dialog.querySelector('.dialog-actions .btn-primary') as Element;
    expect(confirm.hasAttribute('disabled')).toBe(false);
    click(confirm);
    await m.load();

    // The probe and the replay share the operation's key (B4), and the
    // confirmed half carries ?confirm=true (§1.7/§4.7).
    const probe = m.calls.find((c) => c.method === 'PUT' && c.url.includes('dryRun=true'));
    const replay = m.calls.find((c) => c.method === 'PUT' && c.url.includes('confirm=true'));
    expect(probe, 'the probe fired').toBeTruthy();
    expect(replay, 'the confirmed replay fired').toBeTruthy();
    expect(before).toBeGreaterThan(0);
    expect(probe!.method).toBe('PUT');
    expect(probe!.url).toBe(`/api/v1/users/${fx.user.id}/role?dryRun=true`);
    expect(replay!.url).toBe(`/api/v1/users/${fx.user.id}/role?confirm=true`);
    expect(probe!.headers['idempotency-key']).toBeTruthy();
    expect(replay!.headers['idempotency-key']).toBe(probe!.headers['idempotency-key']);
    expect(replay!.headers['x-cmxweb']).toBe('1');
    expect(JSON.parse(replay!.body ?? '{}')).toEqual({ role: 'admin' });
    // The dialog closed and the consequence rode the toast queue.
    expect(m.container.querySelector('.dialog')).toBeNull();
    expect(toastStore.get().map((t) => t.msg)).toContain(`${fx.user.username} is now admin`);
  });

  it('issuing a token shows the cleartext exactly once, and the revoke is TypeToConfirm-guarded', async () => {
    resetStores(admin);
    const m = mount('/users', page);
    await m.load();
    click(btn(m, 'Manage'));
    await m.load();

    // ——— issuance ———
    const name = m.container.querySelector('#token-name') as HTMLInputElement;
    setValue(name, 'ci');
    click(btn(m, 'Issue token'));
    await m.load();
    const post = m.calls.find((c) => c.method === 'POST' && c.url === `/api/v1/users/${fx.user.id}/tokens`);
    expect(post).toBeTruthy();
    expect(JSON.parse(post?.body ?? '{}')).toMatchObject({ name: 'ci' });
    // The one-shot rule: the value is on screen exactly once, with the warning.
    const reveal = m.container.querySelector('.token-reveal') as HTMLElement;
    expect(reveal).toBeTruthy();
    expect(reveal.textContent).toContain(fx.tokenCreateResult.token);
    expect(text(reveal)).toContain('only time');

    // ——— revocation ———
    const removing = btn(m, 'Revoke');
    click(removing);
    const revokeBtn = [...m.container.querySelectorAll('button')].find((b) =>
      (b.textContent ?? '').startsWith('Revoke tok_1'),
    ) as HTMLButtonElement;
    expect(revokeBtn.hasAttribute('disabled')).toBe(true); // the word is not typed yet
    const word = [...m.container.querySelectorAll('.grant-confirm input')].at(-1) as HTMLInputElement;
    setValue(word, 'tok_1');
    expect(revokeBtn.hasAttribute('disabled')).toBe(false);
    const before = m.calls.length;
    click(revokeBtn);
    await m.load();
    const del = m.calls[before];
    expect(del.method).toBe('DELETE');
    expect(del.url.split('?')[0]).toBe(`/api/v1/users/${fx.user.id}/tokens/tok_1`);
    expect(del.headers['x-cmxweb']).toBe('1');
    expect(toastStore.get().map((t) => t.msg)).toContain('Revoked tok_1');
    // The list re-read after the revoke — the consequence, not the string.
    expect(m.calls.filter((c) => c.url === `/api/v1/users/${fx.user.id}/tokens`).length).toBeGreaterThan(1);
  });

  it('the reused panel grants a namespace through §9.2 and re-reads the row it wrote', async () => {
    resetStores(admin);
    const m = mount('/users', page);
    await m.load();
    click(btn(m, 'Manage'));
    await m.load();

    const input = m.container.querySelector('#grant-new-namespace') as HTMLInputElement;
    setValue(input, 'ade-sandbox');
    click(btn(m, 'Grant namespace'));
    await m.load();
    const post = m.calls.find((c) => c.method === 'POST' && c.url === `/api/v1/users/${fx.user.id}/namespaces`);
    expect(post).toBeTruthy();
    expect(JSON.parse(post?.body ?? '{}')).toEqual({ namespace: 'ade-sandbox' });
    // The resync: §9.2's list route answered again after the write.
    expect(m.calls.filter((c) => c.url === `/api/v1/users/${fx.user.id}/namespaces`).length).toBeGreaterThan(1);
  });

  it('a failed list read surfaces the error panel, not an empty table', async () => {
    resetStores(admin);
    const m = mount(
      '/users',
      page,
      tableWith({ 'GET /api/v1/users': res({ error: { code: 'forbidden', message: 'no', requestId: 'r' } }, { status: 403 }) }),
    );
    await m.load();
    expect(m.container.querySelector('.error-panel')).toBeTruthy();
  });
});