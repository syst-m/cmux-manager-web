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
 */

import { useState } from 'react';
import { api, newIdempotencyKey } from '../api/client';
import type { NamespaceGrantRequest } from '../api/types';
import { isDryRun } from '../api/types';
import { sessionStore, setMyNamespaces, toast } from '../state/app';
import { useStore } from '../state/store';
import { Card, CardHead } from './Card';
import { ErrorPanel } from './EmptyState';
import { TypeToConfirm } from './TypeToConfirm';

export function NamespaceGrantPanel() {
  const me = useStore(sessionStore).me;
  const grants = me?.namespaces ?? [];
  const [draft, setDraft] = useState('');
  const [removing, setRemoving] = useState<string | null>(null);
  const [confirmWord, setConfirmWord] = useState('');
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<Error | null>(null);

  /** Re-read the server's rows after a confirmed write and mirror them into the store. */
  async function resync(id: string): Promise<void> {
    const list = await api.namespaces(id);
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

  // `User`'s mirror keeps every field optional, so the id is bound to a local
  // const and guarded — the writes need a `string`, not a `string | undefined`.
  const grant = async (): Promise<void> => {
    const id = me?.id;
    if (!me || !id || busy || !draft.trim()) return;
    const namespace = draft.trim();
    setBusy(true);
    setErr(null);
    try {
      const body: NamespaceGrantRequest = { namespace };
      await runWrite((opts) => api.addNamespace(id, body, opts), `Granted ${namespace}`);
      setDraft('');
      await resync(id);
    } catch (e) {
      setBusy(false);
      setErr(e instanceof Error ? e : new Error(String(e)));
    }
  };

  const revoke = async (): Promise<void> => {
    const id = me?.id;
    if (!me || !id || busy || !removing || confirmWord.trim() !== removing) return;
    const namespace = removing;
    setBusy(true);
    setErr(null);
    try {
      await runWrite((opts) => api.deleteNamespace(id, namespace, opts), `Revoked ${namespace}`);
      setRemoving(null);
      setConfirmWord('');
      await resync(id);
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
          without joining that pin. */}
      <div className="grant-rows" style={{ display: 'flex', flexDirection: 'column', gap: 'var(--s-2)' }}>
        {grants.length === 0 ? (
          <p className="hint">
            No namespaces granted yet — the routes bind to the namespaces listed here. Grant one below; the audit
            trail (§12) records every change.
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
              <button
                className="btn btn-sm btn-danger"
                onClick={() => {
                  setRemoving(ns);
                  setConfirmWord('');
                  setErr(null);
                }}
                disabled={busy}
              >
                Remove
              </button>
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
          <button className="btn btn-sm btn-primary" onClick={grant} disabled={!draft.trim() || busy}>
            Grant namespace
          </button>
        </div>
      </div>
    </Card>
  );
}