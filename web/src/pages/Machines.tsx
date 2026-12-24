/**
 * Machines — the fleet table and the fleet grid, one toggle between them.
 * Search and state filter run client-side over the live-patched store; the
 * sort is server semantics (name / started / restarts) applied locally so
 * the list never re-sorts underneath the reader mid-scroll.
 *
 * M9 (WP107) adds both ends of the lifecycle: the "New machine" entry into
 * the provisioning wizard, and the delete leg — DELETE /api/v1/sessions/{id},
 * confirm-gated by TypeToConfirm on the machine's own name. The teardown is the
 * §4.7/§1.7 pair NamespaceGrantPanel established: the bare DELETE answers 428,
 * the client replays the plan under the operation's key, and the confirmed
 * replay carries ?confirm=true — one logical operation, one key, three legs.
 */

import { useEffect, useMemo, useState } from 'react';
import { Link } from 'react-router-dom';
import { api, errorName, newIdempotencyKey } from '../api/client';
import { isDryRun } from '../api/types';
import { machinesStore, toast } from '../state/app';
import { useStore } from '../state/store';
import type { MachineState, SessionSummary } from '../api/types';
import { MachineCard } from '../components/MachineCard';
import { StatusDot, uiState } from '../components/StatusDot';
import { EmptyState, ErrorPanel } from '../components/EmptyState';
import { SkelCards } from '../components/Skeleton';
import { TypeToConfirm } from '../components/TypeToConfirm';
import { gib, humanQuantity, relTime } from '../lib/format';
import { machineRoutes } from '../routes';

type SortKey = 'name' | 'started' | 'restarts';

const STATUSES: (MachineState | 'all')[] = ['all', 'running', 'needs', 'idle', 'paused', 'failed', 'starting'];

export function Machines() {
  const { status, items, error } = useStore(machinesStore);
  const [view, setView] = useState<'grid' | 'list'>('grid');
  const [query, setQuery] = useState('');
  const [state, setState] = useState<MachineState | 'all'>('all');
  const [sort, setSort] = useState<SortKey>('name');
  // The teardown leg: the machine raised for deletion, and the phrase typed.
  const [tearing, setTearing] = useState<string | null>(null);
  const [confirmWord, setConfirmWord] = useState('');
  const [busy, setBusy] = useState(false);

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

  /** The §4.7 teardown: bare DELETE → the 428 plan → the confirmed replay, one key. */
  async function teardown(): Promise<void> {
    if (!tearing || busy || confirmWord.trim() !== tearing) return;
    const name = tearing;
    setBusy(true);
    const key = newIdempotencyKey();
    try {
      // F100: the final leg's result is what *happened*. If the confirmed
      // replay ever answers the plan arm again — a proxy stripping ?confirm,
      // a server that ignored it — nothing executed: the machine is still
      // running, and removing the row (and toasting "Tore down") would be a
      // lie. Keep the result, act on it, and label the dry run the way the
      // grant panel's runWrite does.
      let result = await api.deleteMachine(name, { idempotencyKey: key });
      if (isDryRun(result)) result = await api.deleteMachine(name, { idempotencyKey: key, confirm: true });
      setTearing(null);
      setConfirmWord('');
      if (isDryRun(result)) {
        toast(`Tore down ${name} (dry run)`);
        return; // finally clears busy; the machine stays in the fleet
      }
      // The torn-down machine leaves the store here.
      machinesStore.set((prev) => ({ ...prev, items: prev.items.filter((m) => m.id !== name) }));
      toast(`Tore down ${name}`);
      // F101: resync after the teardown, the way the grant panel resyncs its
      // rows — but the fresh list is filtered for the torn-down id, because
      // DestroyMachine deletes the StatefulSet while the pod lingers in
      // Terminating for seconds to minutes: a listSessions in that window
      // still lists the machine, and the live stream re-snapshots through
      // applySnapshot, which replaces items wholesale. Trusting that list
      // unconditionally brought the machine back with the toast gone. Filter
      // the torn-down id locally until the server's own delete lands; trust
      // it for everything else. (A live snapshot on a later reconnect can
      // still surface a Terminating pod — the durable fix is a delete delta,
      // which §13.1 does not carry.)
      try {
        const page = await api.listSessions();
        const fresh = [...page.items].filter((m) => m.id !== name).sort((a, b) => a.id.localeCompare(b.id));
        machinesStore.set({ status: 'ready', items: fresh });
      } catch {
        /* the resync degraded — the local removal already stands */
      }
    } catch (e) {
      toast(errorName(e), 'error');
    } finally {
      setBusy(false);
    }
  }

  const raiseTearDown = (name: string): void => {
    setTearing(name);
    setConfirmWord('');
  };

  return (
    <>
      <div className="page-head">
        <h1>Machines</h1>
        <div style={{ marginLeft: 'auto', display: 'flex', gap: 'var(--s-2)', flexWrap: 'wrap', alignItems: 'center' }}>
          <Link className="btn btn-primary" to={machineRoutes.create()}>
            New machine
          </Link>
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

      {tearing && (
        <div className="teardown-panel" style={{ marginBottom: 'var(--s-4)' }}>
          <TypeToConfirm
            word={tearing}
            value={confirmWord}
            onChange={setConfirmWord}
            hint="Tears the machine down: the StatefulSet, its Services and the workspace PVC go — the tmux sessions die with the pod."
          />
          <div style={{ marginTop: 'var(--s-3)', display: 'flex', justifyContent: 'flex-end', gap: 'var(--s-2)' }}>
            <button
              className="btn btn-sm"
              onClick={() => {
                setTearing(null);
                setConfirmWord('');
              }}
              disabled={busy}
            >
              Cancel
            </button>
            <button className="btn btn-sm btn-danger" onClick={() => void teardown()} disabled={confirmWord.trim() !== tearing || busy}>
              Delete {tearing}
            </button>
          </div>
        </div>
      )}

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
        <div className="grid">
          {filtered.map((m) => (
            <div className="mcell" key={m.id}>
              <MachineCard m={m} />
              <button
                className="btn btn-ghost btn-sm teardown-trigger"
                onClick={() => raiseTearDown(m.id)}
                style={{ marginTop: 'var(--s-2)' }}
                aria-label={`Tear down ${m.id}`}
              >
                Tear down
              </button>
            </div>
          ))}
        </div>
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
                <th className="teardown-col">Tear down</th>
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
                  <td>
                    <button className="btn btn-ghost btn-sm teardown-trigger" onClick={() => raiseTearDown(m.id)} aria-label={`Tear down ${m.id}`}>
                      Tear down
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </>
  );
}