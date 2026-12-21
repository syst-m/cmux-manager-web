/**
 * Audit — the append-only trail. Cursor pagination straight from the API
 * (`nextCursor`), filters by actor and action, and a row's before/after opens
 * in the side sheet — not a client diff guess. The drawer is the audit-detail
 * of ux.md's "Drawers over new pages": the machine behind the sheet stays
 * visible so context isn't lost. (WP45 wired `Drawer` here; before this wave
 * the detail was an inline expansion `<tr>` and the component sat unused.)
 */

import { useCallback, useEffect, useState } from 'react';
import { Link } from 'react-router-dom';
import { api } from '../api/client';
import type { AuditEntry } from '../api/types';
import { Card, CardHead } from '../components/Card';
import { Drawer } from '../components/Drawer';
import { EmptyState, ErrorPanel } from '../components/EmptyState';
import { SkelRows } from '../components/Skeleton';
import { initials, relTime } from '../lib/format';

export function Audit() {
  const [entries, setEntries] = useState<AuditEntry[] | null>(null);
  const [cursor, setCursor] = useState<string | null>(null);
  const [actor, setActor] = useState('');
  const [action, setAction] = useState('');
  const [err, setErr] = useState<Error | null>(null);
  // The open row's key plus its entry — the drawer below renders the detail, so
  // the table itself stays one <tr> per entry.
  const [open, setOpen] = useState<{ key: string; entry: AuditEntry } | null>(null);

  const load = useCallback(
    async (reset: boolean) => {
      setErr(null);
      try {
        const page = await api.audit({
          actor: actor.trim() || undefined,
          action: action.trim() || undefined,
          limit: 50,
          cursor: reset ? undefined : cursor ?? undefined,
        });
        const items = page.items ?? [];
        setEntries((prev) => {
          if (reset || !prev) return items;
          // A page that repeats an id must not double it up: the row key is the id,
          // and React renders duplicate keys as a warning and dropped rows.
          const seen = new Set(prev.map((e) => e.id));
          return [...prev, ...items.filter((e) => !e.id || !seen.has(e.id))];
        });
        setCursor(page.nextCursor ?? null);
      } catch (e) {
        setErr(e instanceof Error ? e : new Error(String(e)));
      }
    },
    [actor, action, cursor],
  );

  // Filter changes reset the window; the Load-more path passes reset=false.
  useEffect(() => {
    void load(true);
  }, [actor, action]); // eslint-disable-line react-hooks/exhaustive-deps

  return (
    <>
      <div className="page-head">
        <h1>Audit</h1>
        <div style={{ marginLeft: 'auto', display: 'flex', gap: 'var(--s-2)' }}>
          <input value={actor} placeholder="Actor…" onChange={(e) => setActor(e.target.value)} style={{ width: 160 }} aria-label="Filter by actor" />
          <input value={action} placeholder="Action…" onChange={(e) => setAction(e.target.value)} style={{ width: 160 }} aria-label="Filter by action" />
        </div>
      </div>

      {err && <ErrorPanel err={err} onRetry={() => load(true)} />}

      {entries === null && !err && <SkelRows n={10} />}

      {entries !== null && entries.length === 0 && !err && (
        <EmptyState glyph="☰" title="No audit entries match">
          Mutations, reveals and key edits land here the moment they happen — the trail only grows.
        </EmptyState>
      )}

      {entries !== null && entries.length > 0 && (
        <Card>
          <CardHead title={`${entries.length} entries`} />
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th>When</th>
                  <th>Actor</th>
                  <th>Action</th>
                  <th>Machine</th>
                  <th />
                </tr>
              </thead>
              <tbody>
                {entries.map((e, i) => {
                  // `id` is optional in the spec — fall back to a stable composite.
                  const key = e.id ?? `${e.at ?? 'row'}-${i}`;
                  return <EntryRow key={key} entry={e} open={open?.key === key} onToggle={() => setOpen(open?.key === key ? null : { key, entry: e })} />;
                })}
              </tbody>
            </table>
          </div>
          {cursor && (
            <div style={{ marginTop: 'var(--s-4)', textAlign: 'center' }}>
              <button className="btn btn-sm" onClick={() => load(false)}>
                Load older
              </button>
            </div>
          )}
        </Card>
      )}

      {/* One drawer for the whole page: the audit-detail of ux.md's "Drawers over
          new pages". Rendered outside the table so its divs are never <tr> children,
          and unmounted entirely when no row is open. */}
      {open && (
        <Drawer open onClose={() => setOpen(null)} title={`Audit · ${open.entry.action ?? 'entry'}`}>
          <EntryDetail entry={open.entry} />
        </Drawer>
      )}
    </>
  );
}

/** What the server recorded for one entry — the sheet's whole body. */
function EntryDetail({ entry }: { entry: AuditEntry }) {
  return (
    <div className="diff">
      <div className="ctx">
        id {entry.id}
        {entry.requestId ? ` · request ${entry.requestId}` : ''}
        {entry.idempotencyKey ? ` · idempotency ${entry.idempotencyKey}` : ''}
      </div>
      {Object.entries(entry.before ?? {}).map(([k, v]) => (
        <div key={`b-${k}`}>
          <span className="ctx">{k}: </span>
          <span className="del">{JSON.stringify(v)}</span>
        </div>
      ))}
      {Object.entries(entry.after ?? {}).map(([k, v]) => (
        <div key={`a-${k}`}>
          <span className="ctx">{k}: </span>
          <span className="add">{JSON.stringify(v)}</span>
        </div>
      ))}
      {entry.userAgent && <div className="ctx">{entry.userAgent}</div>}
    </div>
  );
}

function EntryRow({ entry, open, onToggle }: { entry: AuditEntry; open: boolean; onToggle: () => void }) {
  // AuditEntry.actor and its fields are all optional in the spec (§10).
  const actor = entry.actor?.username ?? entry.actor?.id ?? '—';
  return (
    <>
      <tr>
        <td className="num" title={entry.at}>
          {relTime(entry.at)}
        </td>
        <td>
          <span className="avatar" style={{ width: 20, height: 20, fontSize: 9, display: 'inline-flex' }}>
            {entry.actor ? initials(actor) : '·'}
          </span>{' '}
          {actor}
          {entry.actor?.via && <span className="hint"> via {entry.actor.via}</span>}
        </td>
        <td style={{ fontFamily: 'var(--font-mono)', fontSize: 'var(--fs-xs)' }}>{entry.action}</td>
        <td style={{ fontFamily: 'var(--font-mono)', fontSize: 'var(--fs-xs)' }}>
          {entry.sessionId ? <Link to={`/machines/${encodeURIComponent(entry.sessionId)}`}>{entry.sessionId}</Link> : '—'}
        </td>
        <td style={{ textAlign: 'right' }}>
          <button className="btn btn-sm btn-ghost" onClick={onToggle} aria-expanded={open} aria-label={`Audit detail for ${entry.action ?? 'entry'}`}>
            {open ? '−' : '+'}
          </button>
        </td>
      </tr>
      {/* No expansion row any more: the detail lives in the page-level <Drawer> below
          the table, so the table keeps exactly one <tr> per entry. */}
    </>
  );
}