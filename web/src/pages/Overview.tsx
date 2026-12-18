/**
 * Overview — the landing page. Four stat tiles over the fleet, the machine
 * grid, and the attention inbox: which agents are in Needs-input right now.
 * All of it reads the live-patched machinesStore; the initial REST fetch
 * happens once here and deltas keep it honest afterwards.
 */

import { useEffect } from 'react';
import { Link } from 'react-router-dom';
import { api } from '../api/client';
import { attentionItems, machinesStore } from '../state/app';
import { useStore } from '../state/store';
import { StatTile } from '../components/StatTile';
import { Card, CardHead } from '../components/Card';
import { MachineCard } from '../components/MachineCard';
import { EmptyState, ErrorPanel } from '../components/EmptyState';
import { SkelCards, SkelStats } from '../components/Skeleton';
import { relTime } from '../lib/format';

export function Overview() {
  const { status, items, error } = useStore(machinesStore);

  useEffect(() => {
    if (machinesStore.get().status !== 'ready') {
      machinesStore.set({ status: 'loading', items: [] });
      api
        .listSessions()
        .then((page) => {
          const sorted = [...page.items].sort((a, b) => a.id.localeCompare(b.id));
          machinesStore.set({ status: 'ready', items: sorted });
        })
        .catch(() => machinesStore.set({ status: 'error', items: [], error: 'Could not reach the sessions endpoint.' }));
    }
  }, []);

  if (status === 'loading') {
    return (
      <>
        <SkelStats />
        <div style={{ height: 'var(--s-6)' }} />
        <SkelCards />
      </>
    );
  }

  const needs = attentionItems(items);
  const failed = items.filter((m) => m.state === 'failed');
  const drifted = items.filter((m) => m.drift);

  return (
    <>
      <div className="page-head">
        <h1>Overview</h1>
      </div>

      <div className="statgrid">
        <StatTile label="Machines" value={String(items.length)} />
        <StatTile label="Needs input" value={String(needs.length)} tone={needs.length > 0 ? 'warning' : undefined} />
        <StatTile label="Failed" value={String(failed.length)} />
        <StatTile label="Drifted specs" value={String(drifted.length)} tone={drifted.length > 0 ? 'drift' : undefined} />
      </div>

      <div style={{ height: 'var(--s-6)' }} />

      <div className="detail-grid" style={{ gridTemplateColumns: '1fr', gap: 'var(--s-6)' }}>
        <Card>
          <CardHead title="Needs attention" link={{ to: '/machines', label: 'All machines' }} />
          {needs.length === 0 ? (
            <div className="empty" style={{ padding: 'var(--s-6) var(--s-4)', borderStyle: 'dashed' }}>
              <h3>Nothing is waiting on you</h3>
              <p>Agents that stop for input land here, newest first.</p>
            </div>
          ) : (
            <div className="inbox">
              {needs.map((a) => (
                <div className="inbox-row" key={a.machine.id}>
                  <Link to={`/machines/${encodeURIComponent(a.machine.id)}`} style={{ textDecoration: 'none', color: 'inherit' }}>
                    <span className="who">{a.machine.id}</span>
                  </Link>
                  <span className="what">{a.what}</span>
                  <span className="when" title={a.since}>
                    {relTime(a.since)}
                  </span>
                </div>
              ))}
            </div>
          )}
        </Card>

        <Card>
          <CardHead title="Fleet" />
          {status === 'error' && error && <ErrorPanel err={new Error(error)} />}
          {items.length === 0 && status === 'ready' ? (
            <EmptyState glyph="▣" title="No machines yet">
              Deploy the first agent session and it will appear here within seconds — the live stream patches this page without a refresh.
            </EmptyState>
          ) : (
            <div className="grid">
              {items.slice(0, 12).map((m) => (
                <MachineCard key={m.id} m={m} />
              ))}
            </div>
          )}
          {items.length > 12 && (
            <div style={{ marginTop: 'var(--s-4)' }}>
              <Link className="link" to="/machines" style={{ fontWeight: 600, fontSize: 'var(--fs-sm)' }}>
                View all {items.length} machines →
              </Link>
            </div>
          )}
        </Card>
      </div>
    </>
  );
}