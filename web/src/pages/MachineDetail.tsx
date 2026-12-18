/**
 * MachineDetail — the deep view of one agent machine. Resources (meters +
 * trend sparklines), the image/drift diff against the committed spec, the
 * event tail, and the access rows — plus the lifecycle actions. Actions go
 * through the documented flow: POST with ?dryRun=true first; the server
 * answers 428 `dry_run_required` carrying the computed plan; the dialog shows
 * that plan; confirmation replays the POST without the flag (api.md §4.7).
 */

import { useCallback, useEffect, useState } from 'react';
import { Link, useParams } from 'react-router-dom';
import { api, ApiError } from '../api/client';
import type { DriftReport, SessionDetail, SessionMetrics, SessionStats } from '../api/types';
import { Card, CardHead } from '../components/Card';
import { StatusDot, STATE_LABEL } from '../components/StatusDot';
import { Meter, MeterRow } from '../components/Meter';
import { Sparkline, type SparkPoint } from '../components/Sparkline';
import { ConfirmDialog } from '../components/ConfirmDialog';
import { DegradedPanel, ErrorPanel } from '../components/EmptyState';
import { SkelRows } from '../components/Skeleton';
import { Fingerprint } from '../components/Fingerprint';
import { gib, humanQuantity, parseQuantity, relTime } from '../lib/format';

type PendingAction = { kind: 'restart' | 'rollout' | 'scale'; replicas?: 0 | 1; plan?: { label: string; before: string; after: string }[] } | null;

function planFrom(err: ApiError): { label: string; before: string; after: string }[] {
  const d = (err.details ?? {}) as { plan?: unknown };
  if (Array.isArray(d.plan)) {
    return d.plan.map((p) => {
      const o = (p ?? {}) as { field?: string; before?: unknown; after?: unknown };
      return { label: String(o.field ?? 'field'), before: String(o.before ?? '?'), after: String(o.after ?? '?') };
    });
  }
  return [];
}

export function MachineDetail() {
  const { name = '' } = useParams<{ name: string }>();
  const [detail, setDetail] = useState<SessionDetail | null>(null);
  const [drift, setDrift] = useState<DriftReport | null>(null);
  const [stats, setStats] = useState<SessionStats | null>(null);
  const [metrics, setMetrics] = useState<SessionMetrics | null>(null);
  const [err, setErr] = useState<Error | null>(null);
  const [pending, setPending] = useState<PendingAction>(null);

  const load = useCallback(async () => {
    setErr(null);
    setDetail(null);
    try {
      // Independent loads: a degraded metrics proxy must not take the page down.
      const [d, dr, st, mt] = await Promise.all([
        api.getSession(name),
        api.sessionDrift(name).catch(() => null),
        api.sessionStats(name).catch(() => null),
        api.sessionMetrics(name, '1h', '60s').catch(() => null),
      ]);
      setDetail(d);
      setDrift(dr);
      setStats(st);
      setMetrics(mt);
    } catch (e) {
      setErr(e instanceof Error ? e : new Error(String(e)));
    }
  }, [name]);

  useEffect(() => {
    void load();
  }, [load]);

  if (err) return <ErrorPanel err={err} onRetry={load} />;
  if (!detail) return <SkelRows n={8} />;

  const cpuCoresUsed = stats?.cpuCores ?? 0;
  const cpuLimit = parseQuantity(detail.resources.limits.cpu || '0') || 1;
  const memUsedGi = (stats?.memoryBytes ?? 0) / 1024 ** 3;
  const memLimitGi = (stats?.memoryLimitBytes ?? 0) / 1024 ** 3 || gib(detail.resources.limits.memory || '0');
  const toSpark = (points: { ts: string; value: number }[] | undefined): SparkPoint[] =>
    (points ?? []).map((p) => ({ ts: p.ts, value: p.value }));
  const cpuSeries = metrics?.series.find((s) => s.metric === 'cpu')?.points;
  const memSeries = metrics?.series.find((s) => s.metric === 'memory')?.points;

  const runAction = async () => {
    if (!pending) return;
    const { kind, replicas } = pending;
    const call =
      kind === 'restart'
        ? api.restart(name)
        : kind === 'rollout'
          ? api.rollout(name)
          : api.scale(name, replicas ?? 1);
    try {
      await call;
      setPending(null);
      void load();
    } catch (e) {
      setPending(null);
      // The failure rides the toast queue; the page reloads its truth.
      window.dispatchEvent(new CustomEvent('cmx-toast', { detail: (e as Error).message }));
      void load();
    }
  };

  return (
    <>
      <div className="page-head">
        <h1 style={{ fontFamily: 'var(--font-mono)' }}>{detail.id}</h1>
        <StatusDot state={detail.state} />
        <div style={{ marginLeft: 'auto', display: 'flex', gap: 'var(--s-2)' }}>
          <Link to={`/machines/${encodeURIComponent(detail.id)}/logs`} className="btn btn-sm">
            Logs
          </Link>
          <Link to={`/machines/${encodeURIComponent(detail.id)}/terminal`} className="btn btn-sm">
            Terminal
          </Link>
        </div>
      </div>

      <p className="hint" style={{ marginTop: '-8px', marginBottom: 'var(--s-5)' }}>
        {STATE_LABEL[detail.state]} · started {relTime(detail.startedAt)} · grace period {detail.terminationGracePeriodSeconds}s
      </p>

      {stats?.degraded && <DegradedPanel reason={stats.degraded.reason} checkedAt={stats.degraded.checkedAt} />}

      <div className="detail-grid">
        <Card>
          <CardHead title="Resources" />
          <MeterRow label="cpu" value={`${cpuCoresUsed.toFixed(2)} / ${(parseQuantity(detail.resources.limits.cpu || '1')).toFixed(0)} cores`}>
            <Meter value={cpuCoresUsed / cpuLimit} />
          </MeterRow>
          <MeterRow label="memory" value={`${memUsedGi.toFixed(1)} / ${memLimitGi.toFixed(1)} Gi`}>
            <Meter value={memLimitGi > 0 ? memUsedGi / memLimitGi : 0} />
          </MeterRow>
          <MeterRow label="net r/w" value={`${humanQuantity(`${Math.round((stats?.netReadBytes ?? 0) / 1e6)}M`)} / ${humanQuantity(`${Math.round((stats?.netWriteBytes ?? 0) / 1e6)}M`)} this hour`}>
            <Meter value={0.5} tone="accent" />
          </MeterRow>
          <p className="hint" style={{ marginTop: 'var(--s-3)' }}>
            requests {humanQuantity(detail.resources.requests.cpu)} / {humanQuantity(detail.resources.requests.memory)} · limits{' '}
            {humanQuantity(detail.resources.limits.cpu)} / {humanQuantity(detail.resources.limits.memory)}
          </p>
        </Card>

        <Card>
          <CardHead title="Trend · 1h" />
          {metrics?.degraded ? (
            <DegradedPanel reason={metrics.degraded.reason} checkedAt={metrics.degraded.checkedAt} />
          ) : (
            <>
              <Sparkline points={toSpark(cpuSeries)} width={260} height={56} />
              <p className="hint">cpu cores</p>
              <Sparkline points={toSpark(memSeries)} width={260} height={56} />
              <p className="hint">memory</p>
            </>
          )}
        </Card>

        <Card>
          <CardHead title="Image &amp; spec drift" link={{ to: `/config`, label: 'Config' }} />
          <div className="access-row">
            <span className="k">image</span>
            <span className="v">{detail.imageRef.tag ?? detail.imageRef.digest ?? '—'}</span>
          </div>
          <div className="access-row">
            <span className="k">digest</span>
            {detail.imageRef.digest ? <Fingerprint fingerprint={detail.imageRef.digest} visible={24} /> : <span className="v">—</span>}
          </div>
          {drift?.drifted ? (
            <div className="diff" style={{ marginTop: 'var(--s-3)' }}>
              <div className="ctx">
                {drift.driftedFields} field(s) drifted since {relTime(drift.committedAt)}
              </div>
              {drift.fields.map((f) => (
                <div key={f.path}>
                  <span className="ctx">{f.path}: </span>
                  <span className="del">{String(f.committed)}</span>
                  <span className="ctx"> → live </span>
                  <span className="add">{String(f.live)}</span>
                </div>
              ))}
            </div>
          ) : (
            <p className="hint" style={{ marginTop: 'var(--s-3)' }}>
              {drift ? `In sync with the committed spec (checked ${relTime(drift.committedAt)}).` : 'Drift check unavailable.'}
            </p>
          )}
        </Card>

        <Card>
          <CardHead title="Events" />
          <EventsList name={detail.id} />
        </Card>

        <Card>
          <CardHead title="Access" />
          <div className="access-row">
            <span className="k">ssh</span>
            <span className="v">{detail.connect.ssh ?? `${detail.id}.ssh.local:22 (in-cluster)`}</span>
          </div>
          <div className="access-row">
            <span className="k">ip</span>
            <span className="v">{detail.podIP ?? '—'}</span>
          </div>
          <div className="access-row">
            <span className="k">node</span>
            <span className="v">{detail.node}</span>
          </div>
          <div className="access-row">
            <span className="k">owner</span>
            <span className="v">{detail.ownerRefs.map((o) => `${o.kind}/${o.name}`).join(', ') || '—'}</span>
          </div>
          {detail.secretRefs.map((sr) => (
            <div className="access-row" key={sr.name}>
              <span className="k">keys</span>
              <span className="v">
                {sr.name}: {sr.keys.length} key(s)
              </span>
            </div>
          ))}
        </Card>

        <Card>
          <CardHead title="Lifecycle" />
          <div style={{ display: 'flex', gap: 'var(--s-2)', flexWrap: 'wrap' }}>
            <button
              className="btn btn-sm"
              onClick={async () => {
                const plan = await dryPlan(() => api.restart(name, true));
                setPending({ kind: 'restart', plan });
              }}
            >
              Restart
            </button>
            <button
              className="btn btn-sm"
              onClick={async () => {
                const plan = await dryPlan(() => api.rollout(name, true));
                setPending({ kind: 'rollout', plan });
              }}
            >
              Rollout
            </button>
            <button
              className="btn btn-sm"
              onClick={async () => {
                const plan = await dryPlan(() => api.scale(name, detail.state === 'paused' ? 1 : 0, true));
                setPending({ kind: 'scale', replicas: detail.state === 'paused' ? 1 : 0, plan });
              }}
            >
              {detail.state === 'paused' ? 'Resume' : 'Pause'}
            </button>
          </div>
          <p className="hint" style={{ marginTop: 'var(--s-3)' }}>
            The dialog shows the server-computed plan; the action replays once confirmed.
          </p>
        </Card>
      </div>

      {pending && (
        <ConfirmDialog
          title={pending.kind === 'restart' ? `Restart ${detail.id}` : pending.kind === 'rollout' ? `Rollout ${detail.id}` : pending.replicas === 0 ? `Pause ${detail.id}` : `Resume ${detail.id}`}
          plan={pending.plan}
          confirmLabel={pending.kind === 'restart' ? 'Restart' : pending.kind === 'rollout' ? 'Rollout' : pending.replicas === 0 ? 'Pause' : 'Resume'}
          danger={pending.kind === 'scale' && pending.replicas === 0}
          onConfirm={runAction}
          onCancel={() => setPending(null)}
        >
          <p>
            {pending.kind === 'restart' && 'The pod restarts in place; ephemeral state resets, mounted volumes persist.'}
            {pending.kind === 'rollout' && 'The pod is replaced with a restarted spec — a fresh sandbox identity.'}
            {pending.kind === 'scale' && (pending.replicas === 0 ? 'Scaled to zero: the machine pauses until resumed.' : 'Scaled back up on its committed spec.')}
          </p>
        </ConfirmDialog>
      )}
    </>
  );
}

/**
 * The documented dry-run dance: POST ?dryRun=true. Success means the server
 * answered the plan directly; a 428 `dry_run_required` is the *expected*
 * first answer and its details carry the plan. Either way the dialog shows
 * whatever the server computed; an empty plan degrades to the static copy.
 */
async function dryPlan(call: () => Promise<unknown>): Promise<{ label: string; before: string; after: string }[]> {
  try {
    const res = (await call()) as { sideEffects?: string[] } | undefined;
    return (res?.sideEffects ?? []).map((s) => ({ label: 'side effect', before: '—', after: s }));
  } catch (e) {
    if (e instanceof ApiError && e.code === 'dry_run_required') return planFrom(e);
    return [];
  }
}

function EventsList({ name }: { name: string }) {
  const [events, setEvents] = useState<{ ts: string; type: string; reason: string; message: string }[] | null>(null);
  useEffect(() => {
    api
      .sessionEvents(name, 20)
      .then((p) => setEvents(p.items))
      .catch(() => setEvents([]));
  }, [name]);
  if (!events) return <SkelRows n={3} />;
  if (events.length === 0) return <p className="hint">No events in the recent window.</p>;
  return (
    <div className="skel-rows" style={{ gap: 0 }}>
      {events.map((e, i) => (
        <div key={i} className="access-row" style={{ alignItems: 'flex-start' }}>
          <span className="k" style={{ width: 64, flex: 'none' }}>{relTime(e.ts).replace(' ago', '')}</span>
          <span className="v" style={{ whiteSpace: 'normal' }}>
            <strong style={{ color: 'var(--ink)' }}>{e.reason}</strong> — {e.message}
          </span>
        </div>
      ))}
    </div>
  );
}