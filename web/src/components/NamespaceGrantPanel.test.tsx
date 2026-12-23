/**
 * Render test for the namespace grant panel — M8's web half (WP102).
 *
 * Four things are pinned. First, the list is asserted **by value**: the rendered
 * `.grant-row` namespaces equal `fx.user.namespaces` exactly, so a panel that
 * rendered an empty shell over the fixture would fail rather than pass on a
 * mount alone. Second, the panel never fetches on mount — its truth is
 * `sessionStore.me.namespaces` (Settings.test.tsx pins the page's fetch set,
 * and §9.2 says `/api/v1/me` and the tenancy list answer the same fact); the
 * only GETs it makes are the re-syncs after a confirmed write. Third, each
 * write is one logical operation: the recorded POST/DELETE carries `X-Cmxweb`
 * and an `Idempotency-Key`. Fourth, the destructive leg is gated — the Revoke
 * button stays disabled through a partial word and enables only on the exact
 * namespace, and the store collapses to the re-synced rows afterwards. Fifth
 * (WP102 follow-up): the two edges the original four never touched — the
 * re-sync against the wire's `null` empty shape, and the dry-run replay under
 * a single idempotency key. Sixth: the role gate — a member visitor sees the
 * rows read-only, and a `me` without an id never shows a live-looking button.
 */

import { beforeEach, describe, expect, it } from 'vitest';
import { NamespaceGrantPanel } from './NamespaceGrantPanel';
import { Toasts } from './Toasts';
import * as fx from '../test/fixtures';
import { click, mount, res, resetStores, setValue, tableWith, text } from '../test/harness';
import type { DryRunResponse } from '../api/types';
import { sessionStore, toastStore } from '../state/app';

const panel = <NamespaceGrantPanel />;

const GRANT_PATH = `/api/v1/users/${fx.user.id}/namespaces`;

/** The §9.2 stubs: the list answer (per-test overridable), the add's answer, and a bare 204 delete. */
function tenancyStubs(list: unknown = fx.namespaceGrantList, revoked = 'ade-sandbox'): Record<string, unknown> {
  return {
    [`GET ${GRANT_PATH}`]: list,
    [`POST ${GRANT_PATH}`]: fx.namespaceGrant,
    [`DELETE ${GRANT_PATH}/${revoked}`]: res(null, { status: 204 }),
  };
}

/** The rendered grant list — the rows' namespaces, in order. */
function renderedGrants(m: ReturnType<typeof mount>): (string | null)[] {
  return [...m.container.querySelectorAll('.grant-row')].map((r) => r.getAttribute('data-namespace'));
}

describe('NamespaceGrantPanel', () => {
  beforeEach(() => {
    // The panel gates the form on `me.role === 'admin'` — the routes are
    // `x-role: admin`. The write-path tests below therefore sign in an admin
    // explicitly; the member and missing-id tests re-reset the store with the
    // fixture's own defaults to see the gated render.
    resetStores({ ...fx.user, role: 'admin' });
  });

  it('renders the store\'s grant set by value, and fetches nothing on mount', async () => {
    const m = mount('/settings', panel, tableWith(tenancyStubs()));
    await m.load();

    // By value, not merely "rows exist": exactly the fixture's namespaces, in order.
    expect(renderedGrants(m)).toEqual(fx.user.namespaces);
    const rowTexts = [...m.container.querySelectorAll('.grant-row span')].map((s) => s.textContent);
    expect(rowTexts).toEqual(fx.user.namespaces);

    // The mount-time fetch pin: `/api/v1/me` already carried the grant set, so
    // the panel makes zero requests of its own.
    expect(m.calls).toEqual([]);

    // The add button waits for a draft.
    const grant = [...m.container.querySelectorAll('button')].find((b) => b.textContent === 'Grant namespace') as HTMLButtonElement;
    expect(grant.disabled).toBe(true);
  });

  it('grants a namespace: one keyed POST, then the store and the list re-sync from the server', async () => {
    resetStores({ ...fx.user, role: 'admin', namespaces: [fx.user.namespaces![0]] });
    const m = mount('/settings', panel, tableWith(tenancyStubs()));
    await m.load();
    expect(renderedGrants(m)).toEqual([fx.user.namespaces![0]]);

    const input = m.container.querySelector('#grant-new-namespace') as HTMLInputElement;
    setValue(input, 'ade-sandbox');
    const grant = [...m.container.querySelectorAll('button')].find((b) => b.textContent === 'Grant namespace') as HTMLButtonElement;
    expect(grant.disabled).toBe(false);
    click(grant);
    await m.load();

    const [post] = m.calls;
    expect(post.method).toBe('POST');
    expect(post.url.split('?')[0]).toBe(GRANT_PATH);
    expect(JSON.parse(post.body!)).toEqual({ namespace: 'ade-sandbox' });
    expect(post.headers['x-cmxweb']).toBe('1');
    expect(post.headers['idempotency-key']).toBeTruthy();
    // The write is followed by exactly one re-read, and the rows come from its answer.
    const expected = fx.namespaceGrantList.namespaces!.map((g) => g.namespace);
    expect(m.calls.filter((c) => c.method === 'GET').map((c) => c.url.split('?')[0])).toEqual([GRANT_PATH]);
    expect(renderedGrants(m)).toEqual(expected);
    expect(sessionStore.get().me?.namespaces).toEqual(expected);
    // The draft clears so the next grant starts clean.
    expect(input.value).toBe('');
  });

  it('revokes after the exact word is typed, and the list collapses to the server\'s rows', async () => {
    const m = mount(
      '/settings',
      panel,
      tableWith(tenancyStubs({ namespaces: [fx.namespaceGrant], nextCursor: null, totalCount: 1 })),
    );
    await m.load();
    expect(renderedGrants(m)).toEqual(fx.user.namespaces);

    const remove = m.container.querySelector('.grant-row[data-namespace="ade-sandbox"] button') as HTMLButtonElement;
    click(remove);

    // The confirm block appears, gated: a partial word must not enable it.
    const confirmInput = m.container.querySelector('.grant-confirm input') as HTMLInputElement;
    const revoke = m.container.querySelector('.grant-confirm button') as HTMLButtonElement;
    expect(revoke.disabled).toBe(true);
    setValue(confirmInput, 'ade');
    expect(revoke.disabled).toBe(true);
    setValue(confirmInput, 'ade-sandbox');
    expect(revoke.disabled).toBe(false);
    click(revoke);
    await m.load();

    const del = m.calls.find((c) => c.method === 'DELETE');
    expect(del).toBeDefined();
    expect(del!.url.split('?')[0]).toBe(`${GRANT_PATH}/ade-sandbox`);
    expect(del!.headers['x-cmxweb']).toBe('1');
    expect(del!.headers['idempotency-key']).toBeTruthy();
    // The re-sync answer carries one row; both the store and the list collapse to it.
    expect(renderedGrants(m)).toEqual([fx.namespaceGrant.namespace]);
    expect(sessionStore.get().me?.namespaces).toEqual([fx.namespaceGrant.namespace]);
    expect(m.container.querySelector('.grant-confirm')).toBeNull();
  });

  it('says so when the grant set is empty', async () => {
    resetStores({ ...fx.user, role: 'admin', namespaces: [] });
    const m = mount('/settings', panel);

    expect(m.container.querySelector('.grant-row')).toBeNull();
    expect(text(m.container)).toContain('No namespaces granted yet');
    const grant = [...m.container.querySelectorAll('button')].find((b) => b.textContent === 'Grant namespace') as HTMLButtonElement;
    expect(grant.disabled).toBe(true);
    setValue(m.container.querySelector('#grant-new-namespace') as HTMLInputElement, 'orca-sandbox');
    expect(grant.disabled).toBe(false);
  });

  // The wire's empty shape is `null`, not `[]`: `dto.go`'s `Namespaces` carries
  // no `omitempty`, so removing the last grant makes the re-read answer
  // `{ namespaces: null }`. Every other test in this file reaches the empty
  // state with `[]` — this one is the shape that crashed `resync`'s `.map`.
  it("the wire's null empty shape collapses the panel: removing the last grant re-syncs to `namespaces: null`", async () => {
    resetStores({ ...fx.user, role: 'admin', namespaces: ['ade-sandbox'] });
    const m = mount(
      '/settings',
      panel,
      tableWith(tenancyStubs({ namespaces: null, nextCursor: null, totalCount: 0 })),
    );
    await m.load();
    expect(renderedGrants(m)).toEqual(['ade-sandbox']);

    click(m.container.querySelector('.grant-row[data-namespace="ade-sandbox"] button') as HTMLButtonElement);
    setValue(m.container.querySelector('.grant-confirm input') as HTMLInputElement, 'ade-sandbox');
    click(m.container.querySelector('.grant-confirm button') as HTMLButtonElement);
    await m.load();

    // The DELETE returned 204 and the re-read answered `null`: the rows collapse
    // to the empty state and the store follows. A thrown `TypeError` here would
    // leave the revoked row rendered behind an error panel.
    expect(renderedGrants(m)).toEqual([]);
    expect(text(m.container)).toContain('No namespaces granted yet');
    expect(sessionStore.get().me?.namespaces).toEqual([]);
    expect(m.container.querySelector('.error-panel')).toBeNull();
  });

  // `runWrite` mints one key and replays under it when the gate answers the
  // `DryRunResponse` arm — the toast's `(dry run)` branch and the same-header
  // replay were both unpinned until now.
  it('a dry-run answer replays under the same key, and the toast says "(dry run)"', async () => {
    toastStore.set([]);
    resetStores({ ...fx.user, role: 'admin', namespaces: [fx.user.namespaces![0]] });
    const dryRun: DryRunResponse = { dryRun: true, action: 'namespace.grant', before: {}, after: {} };
    const m = mount(
      '/settings',
      (
        <>
          <NamespaceGrantPanel />
          <Toasts />
        </>
      ),
      tableWith({ ...tenancyStubs(), [`POST ${GRANT_PATH}`]: res(dryRun) }),
    );
    await m.load();

    setValue(m.container.querySelector('#grant-new-namespace') as HTMLInputElement, 'ade-sandbox');
    const grant = [...m.container.querySelectorAll('button')].find((b) => b.textContent === 'Grant namespace') as HTMLButtonElement;
    click(grant);
    await m.load();

    // The plan and the confirmed replay: two POSTs, one key, same body.
    const posts = m.calls.filter((c) => c.method === 'POST');
    expect(posts).toHaveLength(2);
    expect(posts[0].headers['idempotency-key']).toBeTruthy();
    expect(posts[1].headers['idempotency-key']).toBe(posts[0].headers['idempotency-key']);
    expect(posts[1].body).toBe(posts[0].body);
    expect(text(m.container)).toContain('Granted ade-sandbox (dry run)');
  });

  // The routes are `x-role: admin`; the SPA has no admin gate anywhere else, so
  // the panel gates its own form. A member visitor reads the card — rows yes,
  // input and buttons no — instead of meeting a 403 behind an enabled Grant.
  it('a member visitor sees the rows read-only: no add form, no Remove buttons', async () => {
    resetStores({ ...fx.user, namespaces: ['ade-sandbox'] }); // the fixture's default role is 'member'
    const m = mount('/settings', panel, tableWith(tenancyStubs()));
    await m.load();

    expect(renderedGrants(m)).toEqual(['ade-sandbox']);
    expect(m.container.querySelector('.grant-add')).toBeNull();
    expect(m.container.querySelector('#grant-new-namespace')).toBeNull();
    expect([...m.container.querySelectorAll('.grant-row button')]).toEqual([]);
    // The panel still fetches nothing on mount — the gate hides the form, it
    // does not replace the mirror with a fetch.
    expect(m.calls).toEqual([]);
  });

  // `User.id` is optional in the mirror. When it is absent the handlers bail —
  // and before F5 was folded into the `disabled` expressions, both buttons
  // looked live while doing nothing. Pin that they never look live.
  it('a `me` without an id: the write buttons never look live', async () => {
    resetStores({ ...fx.user, id: undefined, role: 'admin', namespaces: ['ade-sandbox'] });
    const m = mount('/settings', panel, tableWith(tenancyStubs()));
    await m.load();

    setValue(m.container.querySelector('#grant-new-namespace') as HTMLInputElement, 'ade-sandbox');
    const grant = [...m.container.querySelectorAll('button')].find((b) => b.textContent === 'Grant namespace') as HTMLButtonElement;
    expect(grant.disabled).toBe(true);

    const remove = m.container.querySelector('.grant-row button') as HTMLButtonElement;
    expect(remove.disabled).toBe(true);
  });
});