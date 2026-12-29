/**
 * NamespaceGrantPanel — M8's web half (§9.2, WP102): the per-user grant rows,
 * the add form, and the destructive remove with TypeToConfirm.
 *
 * Two constraints shape it. Its truth is `sessionStore.me.namespaces`, not a
 * fetch of its own: Settings.test.tsx pins the exact set of requests the page
 * makes, and `/api/v1/me` already answers the same field the tenancy list does
 * (§9.2 — one fact, two endpoints), so the panel fetches only *after* a
 * confirmed write and re-syncs the store through `setMyNamespaces`. And every
 * write is the §4.7/§1.7 pair: one idempotency key, the write and its 428
 * replay both under it — the caller replays with `confirm: true` when the
 * first answer comes back as the `DryRunResponse` arm.
 *
 * The WP102 review added a third constraint: the routes are `x-role: admin`,
 * so `me?.role !== 'admin'` renders the card read-only — the rows without the
 * add row or the Remove buttons.
 *
 * wp-users-rbac gave the panel a second home: the Users page manages *another*
 * account's grants, so the panel takes an optional `userId`. The self case —
 * no prop, or the prop equals the signed-in user — keeps the pin above exactly:
 * no fetch on mount, the store is the truth, writes resync through
 * `setMyNamespaces`. The other-user case has no `me` to read, so it fetches
 * `GET /users/{id}/namespaces` on mount and re-reads the same route after every
 * write into local state. One component, two truths, chosen by the prop.
 */

import { useEffect, useState } from 'react';
import { api, newIdempotencyKey } from '../api/client';
import type { NamespaceGrantRequest } from '../api/types';
import { isDryRun } from '../api/types';
import { sessionStore, setMyNamespaces, toast } from '../state/app';
import { useStore } from '../state/store';
import { Card, CardHead } from './Card';
import { ErrorPanel } from './EmptyState';
import { TypeToConfirm } from './TypeToConfirm';

interface Props {
  /** The account this panel manages. Absent — or equal to the signed-in user — is the self case. */
  userId?: string;
}

export function NamespaceGrantPanel({ userId }: Props = {}) {
  const me = useStore(sessionStore).me;
  // The self case reads the store; any other account has no `me` mirror, so its
  // rows live in local state fed by §9.2's own list route.
  const self = !userId || userId === me?.id;
  const [otherGrants, setOtherGrants] = useState<string[] | null>(null);
  const grants = self ? (me?.namespaces ?? []) : (otherGrants ?? []);
  // The three routes are `x-role: admin` (docs/api.md's row index), so a member
  // visitor sees the card read-only: no add row, no Remove buttons. And `User`'s
  // mirror keeps every field optional — the id is bound once here because the
  // writes need a `string`, and the `disabled` flags need to know when it is
  // absent (a button that looks live and silently does nothing is F53's class).
  const id = userId ?? me?.id;
  const isAdmin = me?.role === 'admin';
  const [draft, setDraft] = useState('');
  const [removing, setRemoving] = useState<string | null>(null);
  const [confirmWord, setConfirmWord] = useState('');
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<Error | null>(null);

  // The other-user case's only mount fetch — the self case makes none (the pin
  // above). A failed read degrades to the empty set exactly the way the store's
  // null does, and the ErrorPanel path covers a write failure.
  useEffect(() => {
    if (self || !userId) return;
    let alive = true;
    setOtherGrants(null);
    api
      .namespaces(userId)
      .then((list) => {
        if (alive) setOtherGrants((list.namespaces ?? []).map((g) => g.namespace));
      })
      .catch(() => {
        if (alive) setOtherGrants([]);
      });
    return () => {
      alive = false;
    };
  }, [self, userId]);

  /** Re-read the server's rows after a confirmed write and mirror them where they live. */
  async function resync(): Promise<void> {
    if (!self) {
      if (!userId) return;
      const list = await api.namespaces(userId);
      setOtherGrants((list.namespaces ?? []).map((g) => g.namespace));
      return;
    }
    // Re-read the id from the store rather than take the click-time `id`: a
    // resync that straddles a re-login must mirror the *current* user's grants,
    // not read the old user's rows into the new user's `me.namespaces`.
    const current = sessionStore.get().me?.id;
    if (!current) return;
    const list = await api.namespaces(current);
    // A write whose answer lands after `me` is cleared must not resurrect the
    // mirror into a session that no longer exists.
    if (!sessionStore.get().me) return;
    // Go answers `namespaces: null` when nothing is granted (the struct has no
    // `omitempty`) — the same convention Audit.tsx and MachineDetail.tsx use.
    const rows = list.namespaces ?? [];
    setMyNamespaces(rows.map((g) => g.namespace));
  }

  /** The shared write shape: mint one key, write, replay under the same key if the gate planned. */
  async function runWrite(
    call: (opts: { idempotencyKey: string; confirm?: boolean }) => Promise<unknown>,
    okMsg: string,
  ): Promise<void> {
    const key = newIdempotencyKey();
    let result = await call({ idempotencyKey: key });
    if (isDryRun(result)) result = await call({ idempotencyKey: key, confirm: true });
    setBusy(false);
    toast(isDryRun(result) ? `${okMsg} (dry run)` : okMsg);
  }

  // `User`'s mirror keeps every field optional, so the writes guard the id
  // again here even though the buttons already disable without it — the guard
  // is the last line, the `disabled` flag is the one a user sees.
  const grant = async (): Promise<void> => {
    if (!me || !id || busy || !draft.trim()) return;
    const namespace = draft.trim();
    setBusy(true);
    setErr(null);
    try {
      const body: NamespaceGrantRequest = { namespace };
      await runWrite((opts) => api.addNamespace(id, body, opts), `Granted ${namespace}`);
      setDraft('');
      await resync();
    } catch (e) {
      setBusy(false);
      setErr(e instanceof Error ? e : new Error(String(e)));
    }
  };

  const revoke = async (): Promise<void> => {
    if (!me || !id || busy || !removing || confirmWord.trim() !== removing) return;
    const namespace = removing;
    setBusy(true);
    setErr(null);
    try {
      await runWrite((opts) => api.deleteNamespace(id, namespace, opts), `Revoked ${namespace}`);
      setRemoving(null);
      setConfirmWord('');
      await resync();
    } catch (e) {
      setBusy(false);
      setErr(e instanceof Error ? e : new Error(String(e)));
    }
  };

  return (
    <Card>
      <CardHead title="Namespaces" />
      {err && (
        <div style={{ marginBottom: 'var(--s-3)' }}>
          <ErrorPanel err={err} onRetry={() => setErr(null)} />
        </div>
      )}
      {/* The rows deliberately do *not* carry the `.kv` class: Settings.test.tsx
          pins the exact `.kv` sequence of the page and is not WP102's to edit —
          the layout is inline so the grant rows render like key/value rows
          without joining that pin. The stack gap is the same `--s-1` the page's
          `.kv` rows use, so the two rhythms match. */}
      <div className="grant-rows" style={{ display: 'flex', flexDirection: 'column', gap: 'var(--s-1)' }}>
        {grants.length === 0 ? (
          <p className="hint">
            No namespaces granted yet — the routes bind to the namespaces listed here.{' '}
            {isAdmin ? 'Grant one below' : 'Ask an administrator for one'}; the audit trail (§12) records every change.
          </p>
        ) : (
          grants.map((ns) => (
            <div
              className="grant-row"
              key={ns}
              data-namespace={ns}
              style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 'var(--s-3)' }}
            >
              <span style={{ fontFamily: 'var(--font-mono)', fontSize: 'var(--fs-sm)', overflowWrap: 'anywhere' }}>{ns}</span>
              {isAdmin && (
                <button
                  className="btn btn-sm btn-danger"
                  onClick={() => {
                    setRemoving(ns);
                    setConfirmWord('');
                    setErr(null);
                  }}
                  disabled={!id || busy}
                >
                  Remove
                </button>
              )}
            </div>
          ))
        )}
      </div>
      {removing && (
        <div className="grant-confirm">
          <TypeToConfirm
            word={removing}
            value={confirmWord}
            onChange={setConfirmWord}
            hint="Removes the grant; the user loses the namespace immediately."
          />
          <div style={{ marginTop: 'var(--s-3)', display: 'flex', justifyContent: 'flex-end' }}>
            <button className="btn btn-sm btn-danger" onClick={revoke} disabled={confirmWord.trim() !== removing || busy}>
              Revoke {removing}
            </button>
          </div>
        </div>
      )}
      {isAdmin && (
        <div className="grant-add">
          <div className="field">
            <label htmlFor="grant-new-namespace">Grant a namespace</label>
            <input
              id="grant-new-namespace"
              value={draft}
              spellCheck={false}
              autoComplete="off"
              placeholder="e.g. ade-sandbox"
              onChange={(e) => setDraft(e.target.value)}
            />
          </div>
          <div style={{ marginTop: 'var(--s-3)', display: 'flex', justifyContent: 'flex-end' }}>
            <button className="btn btn-sm btn-primary" onClick={grant} disabled={!draft.trim() || !id || busy}>
              Grant namespace
            </button>
          </div>
        </div>
      )}
    </Card>
  );
}