/**
 * Secrets — the audited view of every key the fleet mounts. The store only
 * ever holds fingerprints (api.md §12): a reveal is a POST with a *reason*,
 * the server records it, and the value lives on screen for 120 seconds with
 * a live countdown before it blanks itself again.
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

interface SecretRow {
  session: string;
  secret: string;
  name: string;
  fingerprint: string;
  modifiedAt?: string;
}

export function Secrets() {
  const machines = useStore(machinesStore);
  const [rows, setRows] = useState<SecretRow[] | null>(null);
  const [err, setErr] = useState<Error | null>(null);
  const [revealing, setRevealing] = useState<SecretRow | null>(null);
  const [reason, setReason] = useState('');
  const [revealed, setRevealed] = useState<RevealResult | null>(null);
  const [countdown, setCountdown] = useState(0);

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
        for (const sr of d.secretRefs) {
          for (const k of sr.keys) {
            const id = `${d.id}:${sr.name}:${k.name}`;
            if (!seen.has(id)) {
              seen.set(id, { session: d.id, secret: sr.name, name: k.name, fingerprint: k.fingerprint, modifiedAt: k.modifiedAt });
            }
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

  // The 120s window: countdown ticks, and the value blanks itself at zero.
  useEffect(() => {
    if (!revealed) return;
    setCountdown(120);
    const iv = window.setInterval(() => {
      setCountdown((c) => {
        if (c <= 1) {
          window.clearInterval(iv);
          setRevealed(null);
          return 0;
        }
        return c - 1;
      });
    }, 1000);
    return () => window.clearInterval(iv);
  }, [revealed]);

  const doReveal = async () => {
    if (!revealing) return;
    try {
      const r = await api.revealSecret(revealing.session, revealing.name, reason.trim() || 'viewed via cmxweb');
      setRevealed(r);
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
              Revealed · {revealed.key} <span className="hint">on {revealed.session}</span>
            </h3>
            <span className="hint" style={{ marginLeft: 'auto', fontVariantNumeric: 'tabular-nums' }}>
              blanks in {countdown}s
            </span>
          </div>
          <div className="access-row">
            <span className="v" style={{ userSelect: 'all', wordBreak: 'break-all' }}>
              {revealed.value}
            </span>
            <button
              className="btn btn-sm copy"
              onClick={() => navigator.clipboard.writeText(revealed.value).catch(() => undefined)}
            >
              Copy
            </button>
          </div>
          <div className="meter" style={{ marginTop: 'var(--s-3)' }}>
            <i style={{ width: `${(countdown / 120) * 100}%` }} />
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
                  <tr key={`${r.session}:${r.secret}:${r.name}`}>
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
          <p>The value shows for 120 seconds and the reveal is audited.</p>
          <div className="field" style={{ marginTop: 'var(--s-3)' }}>
            <label htmlFor="reveal-reason">Reason</label>
            <input
              id="reveal-reason"
              value={reason}
              autoFocus
              placeholder="e.g. rotating after node migration"
              onChange={(e) => setReason(e.target.value)}
            />
          </div>
        </ConfirmDialog>
      )}
    </>
  );
}