/**
 * Attention — the inbox screen, and the answer to the one question a phone
 * opens the app for (ux.md §2: "which agents are waiting on me"). M8: the
 * route existed in no table even though `attentionItems()` was implemented —
 * a derived list with no consumer. This is that consumer: it reads the same
 * live-patched store the sidebar counts from, so the badge and the list can
 * never disagree.
 */

import { useEffect } from 'react';
import { Link } from 'react-router-dom';
import { api } from '../api/client';
import { attentionItems, machinesStore } from '../state/app';
import { useStore } from '../state/store';
import { Card, CardHead } from '../components/Card';
import { StatusDot } from '../components/StatusDot';
import { EmptyState, ErrorPanel } from '../components/EmptyState';
import { SkelRows } from '../components/Skeleton';
import { relTime } from '../lib/format';

export function Attention() {
  const { status, items, error } = useStore(machinesStore);

  // Bootstrap once; the live stream maintains the store after that.
  useEffect(() => {
    if (machinesStore.get().status !== 'ready') {
      machinesStore.set({ status: 'loading', items: [] });
      void api
        .listSessions()
        .then((page) => machinesStore.set({ status: 'ready', items: [...page.items].sort((a, b) => a.id.localeCompare(b.id)) }))
        .catch(() => machinesStore.set({ status: 'error', items: [], error: 'Could not reach the sessions endpoint.' }));
    }
  }, []);

  const pending = attentionItems(items);

  return (
    <>
      <div className="page-head">
        <h1>Attention</h1>
        <span className="hint">{pending.length} waiting on you</span>
      </div>

      {status === 'error' && error && <ErrorPanel err={new Error(error)} onRetry={() => undefined} />}

      {status === 'loading' && <SkelRows n={5} />}

      {status === 'ready' && pending.length === 0 && (
        <Card>
          <EmptyState glyph="✓" title="Nothing needs you">
            No machine is in a state that waits on a human. Machines that enter <code>needs</code> appear here, and the sidebar
            badge counts them.
          </EmptyState>
        </Card>
      )}

      {status === 'ready' && pending.length > 0 && (
        <Card>
          <CardHead title="Waiting on input" />
          <div className="table-wrap">
            <table className="table stacks">
              <thead>
                <tr>
                  <th>Machine</th>
                  <th>State</th>
                  <th>What</th>
                  <th>Since</th>
                  <th />
                </tr>
              </thead>
              <tbody>
                {pending.map((a) => (
                  <tr key={a.machine.id}>
                    <td data-k="Machine" style={{ fontFamily: 'var(--font-mono)' }}>
                      {a.machine.id}
                    </td>
                    <td data-k="State">
                      <StatusDot state={a.machine.state} />
                    </td>
                    <td data-k="What">{a.what}</td>
                    <td data-k="Since" className="num">
                      {a.since ? relTime(a.since) : '—'}
                    </td>
                    <td data-k="" style={{ textAlign: 'right' }}>
                      <Link className="btn btn-sm" to={`/machines/${encodeURIComponent(a.machine.id)}`}>
                        Open
                      </Link>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Card>
      )}
    </>
  );
}
