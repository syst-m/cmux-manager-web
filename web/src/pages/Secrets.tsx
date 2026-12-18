/**
 * Secrets — the audited view of every key the fleet mounts. The store only
 * ever holds fingerprints (api.md §12): a reveal is a POST with a *reason*,
 * the server records it, and the value lives on screen for its `expiresIn`
 * window with a live countdown before it blanks itself again.
 *
 * M9: `SecretRef` is `{name, fingerprint, byteLength?, lastModified?}` — there
 * is no `keys[]` array under it, and `RevealResult` has no `session` field, so
 * the revealed card names the row it came from instead of reading a field the
 * server never sends. The reason is required (spec minLength 8), not defaulted.
 */

import { useCallback, useEffect, useMemo, useState } from 'react';
import { Link } from 'react-router-dom';
import { api, errorName } from '../api/client';
import type { RevealResult } from '../api/types';
import { machinesStore } from '../state/app';
import { useStore } from '../state/store';
import { Card, CardHead } from '../components/Card';
import { ConfirmDialog } from '../components/ConfirmDialog';
import { Fingerprint } from '../components/Fingerprint';
import { EmptyState, ErrorPanel } from '../components/EmptyState';
import { SkelRows } from '../components/Skeleton';
import { parseGoDuration } from '../lib/format';

interface SecretRow {
  session: string;
  name: string;
  fingerprint: string;
  modifiedAt?: string;
}

/** The spec's SecretRevealRequest.reason is minLength 8 (§12.1). */
const MIN_REASON = 8;
const DEFAULT_WINDOW_MS = 120_000;

export function Secrets() {
  const machines = useStore(machinesStore);
  const [rows, setRows] = useState<SecretRow[] | null>(null);
  const [err, setErr] = useState<Error | null>(null);
  const [revealing, setRevealing] = useState<SecretRow | null>(null);
  const [reason, setReason] = useState('');
  const [revealed, setRevealed] = useState<{ row: SecretRow; result: RevealResult } | null>(null);
  const [expiresAt, setExpiresAt] = useState(0);
  const [now, setNow] = useState(() => Date.now());

  useEffect(() => {
    if (machinesStore.get().status !== 'ready') {
      machinesStore.set({ status: 'loading', items: [] });
      void api
        .listSessions()
        .then((page) => machinesStore.set({ status: 'ready', items: [...page.items].sort((a, b) => a.id.localeCompare(b.id)) }))
        .catch(() => machinesStore.set({ status: 'error', items: [], error: 'unreachable' }));
    }
  }, []);

  const load = useCallback(async () => {
    setErr(null);
    const ids = machinesStore.get().items.map((m) => m.id);
    try {
      const details = await Promise.all(ids.slice(0, 50).map((id) => api.getSession(id).catch(() => null)));
      const seen = new Map<string, SecretRow>();
      for (const d of details) {
        if (!d) continue;
        for (const sr of d.secretRefs ?? []) {
          const id = `${d.id}:${sr.name}`;
          if (!seen.has(id)) {
            seen.set(id, { session: d.id, name: sr.name, fingerprint: sr.fingerprint, modifiedAt: sr.lastModified });
          }
        }
      }
      setRows([...seen.values()].sort((a, b) => a.session.localeCompare(b.session) || a.name.localeCompare(b.name)));
    } catch (e) {
      setErr(e instanceof Error ? e : new Error(String(e)));
    }
  }, []);

  useEffect(() => {
    if (machines.status === 'ready') void load();
  }, [machines.status, load]);

  // The reveal window ticks once a second; the value blanks itself at zero.
  // (M9: a plain `now` tick — the old code called setRevealed from inside a
  // setCountdown updater, which React is allowed to run twice.)
  useEffect(() => {
    if (!revealed) return;
    const iv = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(iv);
  }, [revealed]);

  useEffect(() => {
    if (revealed && now >= expiresAt) setRevealed(null);
  }, [now, revealed, expiresAt]);

  const secondsLeft = revealed ? Math.max(0, Math.ceil((expiresAt - now) / 1000)) : 0;
  const windowMs = expiresAt > 0 ? Math.max(1, expiresAt - (revealed ? expiresAt - Math.max(0, expiresAt - now) : 0)) : DEFAULT_WINDOW_MS;

  const doReveal = async () => {
    if (!revealing || reason.trim().length < MIN_REASON) return;
    const row = revealing;
    try {
      const result = await api.revealSecret(row.session, row.name, reason.trim());
      setRevealed({ row, result });
      setExpiresAt(Date.now() + (parseGoDuration(result.expiresIn ?? '') || DEFAULT_WINDOW_MS));
      setNow(Date.now());
      setRevealing(null);
      setReason('');
    } catch (e) {
      setRevealing(null);
      window.dispatchEvent(new CustomEvent('cmx-toast', { detail: errorName(e) }));
    }
  };

  const rowsByKey = useMemo(() => rows, [rows]);

  return (
    <>
      <div className="page-head">
        <h1>Secrets</h1>
      </div>

      {revealed && (
        <Card>
          <div className="card-head">
            <h3>
              Revealed · {revealed.result.key ?? revealed.row.name}{' '}
              <span className="hint">on {revealed.row.session}</span>
            </h3>
            <span className="hint" style={{ marginLeft: 'auto', fontVariantNumeric: 'tabular-nums' }}>
              blanks in {secondsLeft}s
            </span>
          </div>
          <div className="access-row">
            <span className="v" style={{ userSelect: 'all', wordBreak: 'break-all' }}>
              {revealed.result.value ?? '—'}
            </span>
            <button
              className="btn btn-sm copy"
              onClick={() => navigator.clipboard.writeText(revealed.result.value ?? '').catch(() => undefined)}
            >
              Copy
            </button>
          </div>
          <div className="meter" style={{ marginTop: 'var(--s-3)' }}>
            <i style={{ width: `${Math.min(100, (secondsLeft / (windowMs / 1000)) * 100)}%` }} />
          </div>
        </Card>
      )}

      {err && <ErrorPanel err={err} onRetry={load} />}

      {rows === null && !err && <SkelRows n={8} />}

      {rows !== null && rows.length === 0 && (
        <EmptyState glyph="⚿" title="No keys mounted yet">
          Keys appear here as machines mount them from ade-agent-keys — the page only ever holds their fingerprints.
        </EmptyState>
      )}

      {rowsByKey !== null && rowsByKey.length > 0 && (
        <Card>
          <CardHead title="Fingerprint ledger" />
          <div className="table-wrap">
            <table className="table stacks">
              <thead>
                <tr>
                  <th>Machine</th>
                  <th>Key</th>
                  <th>Fingerprint</th>
                  <th>Reveal</th>
                </tr>
              </thead>
              <tbody>
                {rowsByKey.map((r) => (
                  <tr key={`${r.session}:${r.name}`}>
                    <td data-k="Machine" style={{ fontFamily: 'var(--font-mono)' }}>
                      <Link to={`/machines/${encodeURIComponent(r.session)}`} style={{ color: 'inherit' }}>
                        {r.session}
                      </Link>
                    </td>
                    <td data-k="Key" style={{ fontFamily: 'var(--font-mono)', fontSize: 'var(--fs-xs)' }}>
                      {r.name}
                    </td>
                    <td data-k="Fingerprint">
                      <Fingerprint fingerprint={r.fingerprint} />
                    </td>
                    <td data-k="">
                      <button
                        className="btn btn-sm"
                        onClick={() => {
                          setRevealed(null);
                          setRevealing(r);
                        }}
                      >
                        Reveal…
                      </button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <p className="hint" style={{ marginTop: 'var(--s-3)' }}>
            Every reveal is recorded in the audit log with its reason. Last-modified dates shown on hover.
          </p>
        </Card>
      )}

      {revealing && (
        <ConfirmDialog
          title={`Reveal ${revealing.name} on ${revealing.session}`}
          confirmLabel="Reveal"
          onConfirm={doReveal}
          onCancel={() => setRevealing(null)}
        >
          <p>The value shows for its lease window and the reveal is audited.</p>
          <div className="field" style={{ marginTop: 'var(--s-3)' }}>
            <label htmlFor="reveal-reason">Reason</label>
            <input
              id="reveal-reason"
              value={reason}
              autoFocus
              placeholder="e.g. rotating after node migration"
              onChange={(e) => setReason(e.target.value)}
            />
            {reason.trim().length < MIN_REASON && (
              <span className="hint">At least {MIN_REASON} characters — the reason is what the audit entry records.</span>
            )}
          </div>
        </ConfirmDialog>
      )}
    </>
  );
}
