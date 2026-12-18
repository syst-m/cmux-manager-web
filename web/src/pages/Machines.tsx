/**
 * Machines — the fleet table and the fleet grid, one toggle between them.
 * Search and state filter run client-side over the live-patched store; the
 * sort is server semantics (name / started / restarts) applied locally so
 * the list never re-sorts underneath the reader mid-scroll.
 */

import { useEffect, useMemo, useState } from 'react';
import { Link } from 'react-router-dom';
import { api } from '../api/client';
import { machinesStore } from '../state/app';
import { useStore } from '../state/store';
import type { MachineState, SessionSummary } from '../api/types';
import { MachineCard } from '../components/MachineCard';
import { StatusDot, uiState } from '../components/StatusDot';
import { EmptyState, ErrorPanel } from '../components/EmptyState';
import { SkelCards } from '../components/Skeleton';
import { gib, humanQuantity, relTime } from '../lib/format';

type SortKey = 'name' | 'started' | 'restarts';

const STATUSES: (MachineState | 'all')[] = ['all', 'running', 'needs', 'idle', 'paused', 'failed', 'starting'];

export function Machines() {
  const { status, items, error } = useStore(machinesStore);
  const [view, setView] = useState<'grid' | 'list'>('grid');
  const [query, setQuery] = useState('');
  const [state, setState] = useState<MachineState | 'all'>('all');
  const [sort, setSort] = useState<SortKey>('name');

  // Bootstrap once; the live stream maintains it after that.
  useEffect(() => {
    if (machinesStore.get().status !== 'ready') {
      machinesStore.set({ status: 'loading', items: [] });
      void api
        .listSessions()
        .then((page) => machinesStore.set({ status: 'ready', items: [...page.items].sort((a, b) => a.id.localeCompare(b.id)) }))
        .catch(() => machinesStore.set({ status: 'error', items: [], error: 'Could not reach the sessions endpoint.' }));
    }
  }, []);

  const filtered = useMemo(() => {
    let list: SessionSummary[] = items;
    const q = query.trim().toLowerCase();
    if (q) list = list.filter((m) => m.id.toLowerCase().includes(q) || (m.node ?? '').toLowerCase().includes(q) || m.runtime.includes(q));
    // M5: filter on the mapped state, so "Failed" also matches CrashLoopBackOff.
    if (state !== 'all') list = list.filter((m) => uiState(m.state) === state);
    const startedAt = (s?: string) => (s ? Date.parse(s) : 0);
    return [...list].sort((a, b) => {
      if (sort === 'restarts') return b.restarts - a.restarts;
      if (sort === 'started') return startedAt(b.startedAt) - startedAt(a.startedAt);
      return a.id.localeCompare(b.id);
    });
  }, [items, query, state, sort]);

  return (
    <>
      <div className="page-head">
        <h1>Machines</h1>
        <div style={{ marginLeft: 'auto', display: 'flex', gap: 'var(--s-2)', flexWrap: 'wrap', alignItems: 'center' }}>
          <div className="seg" role="group" aria-label="View">
            <button aria-pressed={view === 'grid'} onClick={() => setView('grid')}>
              Grid
            </button>
            <button aria-pressed={view === 'list'} onClick={() => setView('list')}>
              List
            </button>
          </div>
          <select value={state} onChange={(e) => setState(e.target.value as MachineState | 'all')} aria-label="Filter by state" style={{ width: 'auto' }}>
            {STATUSES.map((s) => (
              <option key={s} value={s}>
                {s === 'all' ? 'All states' : s}
              </option>
            ))}
          </select>
          <select value={sort} onChange={(e) => setSort(e.target.value as SortKey)} aria-label="Sort" style={{ width: 'auto' }}>
            <option value="name">Sort: name</option>
            <option value="started">Sort: started</option>
            <option value="restarts">Sort: restarts</option>
          </select>
        </div>
      </div>

      <div style={{ marginBottom: 'var(--s-4)', maxWidth: 360 }}>
        <input value={query} placeholder="Filter by name, node, runtime…" onChange={(e) => setQuery(e.target.value)} aria-label="Filter machines" />
      </div>

      {status === 'loading' && <SkelCards />}

      {status === 'error' && <ErrorPanel err={new Error(error ?? 'unknown')} />}

      {status === 'ready' && items.length === 0 && (
        <EmptyState glyph="▣" title="No machines yet">
          A fresh deployment shows up here as soon as the first agent session is created — no refresh needed.
        </EmptyState>
      )}

      {status === 'ready' && items.length > 0 && filtered.length === 0 && (
        <EmptyState glyph="⌕" title="No matches">
          Nothing matches “{query || state}”. Try clearing the filter.
        </EmptyState>
      )}

      {status === 'ready' && filtered.length > 0 && view === 'grid' && (
        <div className="grid">{filtered.map((m) => <MachineCard key={m.id} m={m} />)}</div>
      )}

      {status === 'ready' && filtered.length > 0 && view === 'list' && (
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th>Name</th>
                <th>State</th>
                <th>Runtime</th>
                <th>Node</th>
                <th className="num">CPU</th>
                <th className="num">Mem</th>
                <th className="num">Restarts</th>
                <th>Started</th>
              </tr>
            </thead>
            <tbody>
              {filtered.map((m) => (
                <tr key={m.id}>
                  <td className="name">
                    <Link to={`/machines/${encodeURIComponent(m.id)}`} style={{ color: 'inherit', textDecoration: 'none' }}>
                      {m.id}
                    </Link>
                  </td>
                  <td>
                    <StatusDot state={m.state} />
                  </td>
                  <td>{m.runtime}</td>
                  <td>{m.node ?? '—'}</td>
                  <td className="num">{humanQuantity(m.resources?.requests?.cpu)}</td>
                  <td className="num">{m.resources?.limits?.memory ? `${gib(m.resources.limits.memory)}Gi` : '—'}</td>
                  <td className="num">{m.restarts}</td>
                  <td title={m.startedAt ?? undefined}>{relTime(m.startedAt)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </>
  );
}