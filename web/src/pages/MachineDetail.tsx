/**
 * MachineDetail — the deep view of one agent machine. Resources (meters +
 * trend sparklines), the image/drift diff against the committed spec, the
 * event tail, and the access rows — plus the lifecycle actions. Actions go
 * through the documented flow: POST with ?dryRun=true first, the server
 * answers the computed plan, the dialog shows that plan, confirmation replays
 * the POST **with ?confirm=true under the same Idempotency-Key** (api.md §4.7,
 * §1.7 — one key per logical operation, which is what B4 was about; the flag
 * is what stops the gate answering the replay with the plan a second time).
 */

import { useCallback, useEffect, useState } from 'react';
import { Link, useParams } from 'react-router-dom';
import { api, ApiError, errorName, newIdempotencyKey } from '../api/client';
import type {
  DriftReport,
  DryRunResponse,
  K8sEvent,
  MachineOwnerResponse,
  MetricsPoint,
  SessionActionResult,
  SessionDetail,
  SessionMetrics,
  SessionStats,
  User,
  WriteResult,
} from '../api/types';
import { isDryRun } from '../api/types';
import { sessionStore, toast } from '../state/app';
import { useStore } from '../state/store';
import { Card, CardHead } from '../components/Card';
import { StatusDot, STATE_LABEL, uiState } from '../components/StatusDot';
import { Meter, MeterRow } from '../components/Meter';
import { Sparkline, type SparkPoint } from '../components/Sparkline';
import { ConfirmDialog, type PlanLine, type PlanState } from '../components/ConfirmDialog';
import { DegradedPanel, ErrorPanel } from '../components/EmptyState';
import { SkelRows } from '../components/Skeleton';
import { Fingerprint } from '../components/Fingerprint';
import { TypeToConfirm } from '../components/TypeToConfirm';
import { displayValue, gib, humanQuantity, parseQuantity, relTime } from '../lib/format';

type ActionKind = 'restart' | 'rollout' | 'scale';

interface PendingAction {
  kind: ActionKind;
  replicas?: 0 | 1;
  /** The key the dry-run probe used — the confirmed write replays under it (B4). */
  key: string;
  plan: PlanState;
}

/** Plan lines from a 428 error's details (the shape api.md §4.7 documents). */
function planFrom(err: ApiError): PlanLine[] {
  const d = (err.details ?? {}) as { plan?: unknown };
  if (!Array.isArray(d.plan)) return [];
  return d.plan.map((p) => {
    const o = (p ?? {}) as { field?: string; before?: unknown; after?: unknown };
    return { label: o.field ?? 'field', before: displayValue(o.before), after: displayValue(o.after) };
  });
}

/** Plan lines from a DryRunResponse body — `before`/`after` are JSON objects (§1.7). */
function planFromDryRun(d: DryRunResponse): PlanLine[] {
  const keys = [...new Set([...Object.keys(d.before ?? {}), ...Object.keys(d.after ?? {})])];
  const lines: PlanLine[] = keys.map((k) => ({
    label: k,
    before: displayValue(d.before?.[k]),
    after: displayValue(d.after?.[k]),
  }));
  for (const s of d.sideEffects ?? []) lines.push({ label: 'side effect', before: '—', after: s });
  return lines;
}

/** Plan lines from an executed result — the arm the dialog shows when the
 *  server ran the action instead of planning it. */
function planFromResult(r: SessionActionResult): PlanLine[] {
  const keys = [...new Set([...Object.keys(r.before ?? {}), ...Object.keys(r.after ?? {})])];
  return keys.map((k) => ({ label: k, before: displayValue(r.before?.[k]), after: displayValue(r.after?.[k]) }));
}

export function MachineDetail() {
  const { name = '' } = useParams<{ name: string }>();
  const me = useStore(sessionStore).me;
  // Reachability and owner reassignment are the admin surface's leg of machine
  // access: the user list they derive from is `x-role: admin` (§9.1), so a member
  // visitor issues neither read and sees neither control.
  const isAdmin = me?.role === 'admin';
  const [detail, setDetail] = useState<SessionDetail | null>(null);
  const [drift, setDrift] = useState<DriftReport | null>(null);
  const [stats, setStats] = useState<SessionStats | null>(null);
  const [metrics, setMetrics] = useState<SessionMetrics | null>(null);
  const [owner, setOwner] = useState<MachineOwnerResponse | null>(null);
  const [accounts, setAccounts] = useState<User[] | null>(null);
  // The owner reassignment form's state. Declared up here with the rest: the
  // page's two early returns (error, not-yet-loaded) sit between this block and
  // the handlers below, and a hook may not live after a conditional return.
  const [ownerChanging, setOwnerChanging] = useState(false);
  const [ownerDraft, setOwnerDraft] = useState('');
  const [ownerConfirm, setOwnerConfirm] = useState('');
  const [ownerBusy, setOwnerBusy] = useState(false);
  const [err, setErr] = useState<Error | null>(null);
  const [pending, setPending] = useState<PendingAction | null>(null);

  const load = useCallback(async () => {
    setErr(null);
    setDetail(null);
    try {
      // Independent loads: a degraded metrics proxy must not take the page down.
      const [d, dr, st, mt, ow, us] = await Promise.all([
        api.getSession(name),
        api.sessionDrift(name).catch(() => null),
        api.sessionStats(name).catch(() => null),
        api.sessionMetrics(name, '1h', '60s').catch(() => null),
        api.sessionOwner(name).catch(() => null),
        // Admin-only read, issued only for an admin: the reachability card derives
        // from it, and a member must never probe the user list from a machine page.
        isAdmin ? api.listUsers().catch(() => null) : Promise.resolve(null),
      ]);
      setDetail(d);
      setDrift(dr);
      setStats(st);
      setMetrics(mt);
      setOwner(ow);
      setAccounts(us?.users ?? null);
    } catch (e) {
      setErr(e instanceof Error ? e : new Error(String(e)));
    }
  }, [name, isAdmin]);

  useEffect(() => {
    void load();
  }, [load]);

  if (err) return <ErrorPanel err={err} onRetry={load} />;
  if (!detail) return <SkelRows n={8} />;

  // M5: every resource field on the wire is optional, so each side of every
  // meter goes through the format helpers, which render '—'/0 for the empty case.
  const cpuCoresUsed = parseQuantity(stats?.cpu);
  const cpuLimit = parseQuantity(detail.resources?.limits?.cpu) || 1;
  const memUsedGi = gib(stats?.memory);
  const memLimitGi = gib(detail.resources?.limits?.memory) || gib(stats?.memory);
  const toSpark = (points?: MetricsPoint[]): SparkPoint[] =>
    (points ?? []).map((p) => ({ ts: p.ts ?? '', value: Number(p.value ?? 0) })).filter((p) => Number.isFinite(p.value));
  // The names the endpoints actually serve: GET …/metrics returns series named by the
  // collector allowlist (internal/collector/queries.go: session_cpu, session_memory) —
  // the bare `cpu`/`memory` this page asked for never matched a single point.
  const cpuSeries = (metrics?.series ?? []).find((s) => s.metric === 'session_cpu')?.points;
  const memSeries = (metrics?.series ?? []).find((s) => s.metric === 'session_memory')?.points;

  const runAction = async () => {
    if (!pending) return;
    const { kind, replicas, key } = pending;
    // The confirmed write reuses the probe's key — one logical operation (B4) —
    // and carries ?confirm=true, the marker the gate executes on (§4.7).
    const call: Promise<WriteResult<SessionActionResult>> =
      kind === 'restart'
        ? api.restart(name, { idempotencyKey: key, confirm: true })
        : kind === 'rollout'
          ? api.rollout(name, { idempotencyKey: key, confirm: true })
          : api.scale(name, { replicas: replicas ?? 1 }, { idempotencyKey: key, confirm: true });
    try {
      await call;
      setPending(null);
      void load();
    } catch (e) {
      setPending(null);
      // The failure rides the toast queue; the page reloads its truth.
      window.dispatchEvent(new CustomEvent('cmx-toast', { detail: errorName(e) }));
      void load();
    }
  };

  // ——— owner reassignment (index row 51): the §1.7 pair, one key ———
  const reassignOwner = async (): Promise<void> => {
    if (ownerBusy || !ownerDraft.trim() || ownerConfirm.trim() !== detail.id) return;
    setOwnerBusy(true);
    const key = newIdempotencyKey();
    const body = { owner: ownerDraft.trim() };
    try {
      // The pair NamespaceGrantPanel established: write under the key, replay
      // with ?confirm=true under the same key if the gate answers the plan.
      let result: WriteResult<MachineOwnerResponse> = await api.setSessionOwner(detail.id, body, { idempotencyKey: key });
      if (isDryRun(result)) result = await api.setSessionOwner(detail.id, body, { idempotencyKey: key, confirm: true });
      setOwnerChanging(false);
      setOwnerDraft('');
      setOwnerConfirm('');
      toast(isDryRun(result) ? 'Owner change planned (dry run)' : `Owner is now ${body.owner}`);
      void load();
    } catch (e) {
      toast(errorName(e), 'error');
    } finally {
      setOwnerBusy(false);
    }
  };

  const ask = async (kind: ActionKind, replicas?: 0 | 1) => {
    const key = newIdempotencyKey();
    setPending({ kind, replicas, key, plan: { status: 'loading' } });
    const call: Promise<WriteResult<SessionActionResult>> =
      kind === 'restart'
        ? api.restart(name, { dryRun: true, idempotencyKey: key })
        : kind === 'rollout'
          ? api.rollout(name, { dryRun: true, idempotencyKey: key })
          : api.scale(name, { replicas: replicas ?? 1 }, { dryRun: true, idempotencyKey: key });
    setPending({ kind, replicas, key, plan: await dryPlan(call) });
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
        {STATE_LABEL[uiState(detail.state)]} · started {relTime(detail.startedAt)} · grace period{' '}
        {detail.terminationGracePeriodSeconds ?? '—'}s
      </p>

      {stats?.degraded && <DegradedPanel reason={stats.degraded.reason} checkedAt={stats.degraded.checkedAt} />}

      <div className="detail-grid">
        <Card>
          <CardHead title="Resources" />
          <MeterRow
            label="cpu"
            value={`${cpuCoresUsed.toFixed(2)} / ${parseQuantity(detail.resources?.limits?.cpu || '1').toFixed(0)} cores`}
          >
            <Meter value={cpuCoresUsed / cpuLimit} />
          </MeterRow>
          <MeterRow label="memory" value={`${memUsedGi.toFixed(1)} / ${memLimitGi.toFixed(1)} Gi`}>
            <Meter value={memLimitGi > 0 ? memUsedGi / memLimitGi : 0} />
          </MeterRow>
          <MeterRow
            label="net r/w"
            value={`${humanQuantity(stats?.network?.rxBytes !== undefined ? `${Math.round(stats.network.rxBytes / 1e6)}M` : undefined)} / ${humanQuantity(stats?.network?.txBytes !== undefined ? `${Math.round(stats.network.txBytes / 1e6)}M` : undefined)} this hour`}
          >
            <Meter value={0.5} tone="accent" />
          </MeterRow>
          <p className="hint" style={{ marginTop: 'var(--s-3)' }}>
            requests {humanQuantity(detail.resources?.requests?.cpu)} / {humanQuantity(detail.resources?.requests?.memory)} ·
            limits {humanQuantity(detail.resources?.limits?.cpu)} / {humanQuantity(detail.resources?.limits?.memory)}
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
            <span className="v">{detail.imageRef?.tag ?? detail.imageRef?.digest ?? '—'}</span>
          </div>
          <div className="access-row">
            <span className="k">digest</span>
            {detail.imageRef?.digest ? <Fingerprint fingerprint={detail.imageRef.digest} visible={24} /> : <span className="v">—</span>}
          </div>
          {drift?.drifted ? (
            <div className="diff" style={{ marginTop: 'var(--s-3)' }}>
              <div className="ctx">
                {drift.driftedFields} field(s) drifted since {relTime(drift.committedAt)}
              </div>
              {drift.fields.map((f) => (
                <div key={f.path}>
                  <span className="ctx">{f.path}: </span>
                  {/* DriftField.committed/live are `{}` in the spec — any JSON. */}
                  <span className="del">{displayValue(f.committed)}</span>
                  <span className="ctx"> → live </span>
                  <span className="add">{displayValue(f.live)}</span>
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
            <span className="v">{detail.connect?.ssh ?? detail.connect?.ws ?? `${detail.id}.ssh.local:22 (in-cluster)`}</span>
          </div>
          <div className="access-row">
            <span className="k">ip</span>
            <span className="v">{detail.podIP ?? '—'}</span>
          </div>
          <div className="access-row">
            <span className="k">node</span>
            <span className="v">{detail.node ?? '—'}</span>
          </div>
          <div className="access-row">
            <span className="k">owner</span>
            <span className="v">{(detail.ownerRefs ?? []).map((o) => `${o.kind}/${o.name}`).join(', ') || '—'}</span>
          </div>
          {/* M1: SecretRef is {name, fingerprint, byteLength?, lastModified?} — no keys[]. */}
          {(detail.secretRefs ?? []).map((sr) => (
            <div className="access-row" key={sr.name}>
              <span className="k">secret</span>
              <span className="v">
                {sr.name} · <Fingerprint fingerprint={sr.fingerprint} />
              </span>
            </div>
          ))}
        </Card>

        <Card>
          <CardHead title="Lifecycle" />
          <div style={{ display: 'flex', gap: 'var(--s-2)', flexWrap: 'wrap' }}>
            <button className="btn btn-sm" onClick={() => void ask('restart')}>
              Restart
            </button>
            <button className="btn btn-sm" onClick={() => void ask('rollout')}>
              Rollout
            </button>
            <button className="btn btn-sm" onClick={() => void ask('scale', uiState(detail.state) === 'paused' ? 1 : 0)}>
              {uiState(detail.state) === 'paused' ? 'Resume' : 'Pause'}
            </button>
          </div>
          <p className="hint" style={{ marginTop: 'var(--s-3)' }}>
            The dialog shows the server-computed plan; the action replays once confirmed.
          </p>
        </Card>
      </div>

      {/* wp-users-rbac: the machine-access section — the D8 owner stamp with its
          reassignment form, and the admin's reachability derivation. It rides
          *below* the grid on purpose: 04-machine-detail pins the grid's six card
          headings and the Access card's rows exactly (and that journey is not
          this package's to edit), so the new surface joins the page without
          joining those pins. */}
      <div style={{ marginTop: 'var(--s-4)' }}>
        <Card>
          <CardHead title="Machine access" />
          <div className="access-row">
            <span className="k">owner</span>
            <span className="v" data-testid="machine-owner">
              {owner?.owner ?? '—'}
              {isAdmin && (
                <button
                  className="btn btn-sm"
                  style={{ marginLeft: 'var(--s-2)' }}
                  onClick={() => setOwnerChanging((c) => !c)}
                >
                  {ownerChanging ? 'cancel' : 'change…'}
                </button>
              )}
            </span>
          </div>
          <p className="hint" style={{ marginTop: 'var(--s-2)' }}>
            The cmux.io/owner stamp (D8) — reassignment moves the label, not the access ruling: who can reach the machine
            is the grant set, and it is managed in <Link to="/settings">Settings › Administration</Link>.
          </p>
          {isAdmin && ownerChanging && (
            <div className="owner-change" style={{ marginTop: 'var(--s-3)' }}>
              <div className="field">
                <label htmlFor="owner-new">New owner (the cmux.io/owner stamp)</label>
                <input
                  id="owner-new"
                  value={ownerDraft}
                  spellCheck={false}
                  autoComplete="off"
                  placeholder="e.g. alice"
                  onChange={(e) => setOwnerDraft(e.target.value)}
                />
              </div>
              <div className="owner-confirm" style={{ marginTop: 'var(--s-2)' }}>
                <TypeToConfirm
                  word={detail.id}
                  value={ownerConfirm}
                  onChange={setOwnerConfirm}
                  hint="Reassignment moves the stamp only — access is the grant set (§9.2), unchanged."
                />
              </div>
              <div style={{ marginTop: 'var(--s-3)', display: 'flex', justifyContent: 'flex-end' }}>
                <button
                  className="btn btn-sm btn-primary"
                  onClick={reassignOwner}
                  disabled={!ownerDraft.trim() || ownerConfirm.trim() !== detail.id || ownerBusy}
                >
                  Reassign owner
                </button>
              </div>
            </div>
          )}
          {isAdmin && (
            <div style={{ marginTop: 'var(--s-4)' }}>
              <Reachability namespace={detail.namespace} accounts={accounts} />
            </div>
          )}
        </Card>
      </div>

      {pending && (
        <ConfirmDialog
          title={
            pending.kind === 'restart'
              ? `Restart ${detail.id}`
              : pending.kind === 'rollout'
                ? `Rollout ${detail.id}`
                : pending.replicas === 0
                  ? `Pause ${detail.id}`
                  : `Resume ${detail.id}`
          }
          plan={pending.plan}
          confirmLabel={
            pending.kind === 'restart'
              ? 'Restart'
              : pending.kind === 'rollout'
                ? 'Rollout'
                : pending.replicas === 0
                  ? 'Pause'
                  : 'Resume'
          }
          danger={pending.kind === 'scale' && pending.replicas === 0}
          onConfirm={runAction}
          onCancel={() => setPending(null)}
        >
          <p>
            {pending.kind === 'restart' && 'The pod restarts in place; ephemeral state resets, mounted volumes persist.'}
            {pending.kind === 'rollout' && 'The pod is replaced with a restarted spec — a fresh sandbox identity.'}
            {pending.kind === 'scale' &&
              (pending.replicas === 0 ? 'Scaled to zero: the machine pauses until resumed.' : 'Scaled back up on its committed spec.')}
          </p>
          {/* The third filed spec edit (M10's row, api.md §13.3's last consequence): the
              pause warning gains the half it never said — replicas 0 kills the machine's
              tmux sessions. It rides beside the `p` rather than inside it because the
              e2e confirm-dialog journey pins that element's text exactly
              (`.dialog-body > p:not(.hint)` toHaveText) and counts `.hint` children for
              its plan-resolved check — neither of which a second paragraph could join
              without breaking. The guard is the warning's condition, not its copy: a
              pause (replicas 0) carries it, a resume never does. */}
          {pending.kind === 'scale' && pending.replicas === 0 && (
            <div className="pause-note" style={{ marginTop: 'var(--s-2)' }}>
              Replicas 0 kills the machine's tmux sessions — hibernate takes the pod, and the pod takes the server.
            </div>
          )}
        </ConfirmDialog>
      )}
    </>
  );
}

/**
 * The documented dry-run dance, in one place. The client asks with
 * `?dryRun=true`; the answer is a DryRunResponse (or, for endpoints that gate
 * on 428, the plan in the error details — client.ts replays that automatically).
 *
 * B7's fix: the return type is `PlanState`, so a failed fetch says
 * `{status:'failed'}` instead of returning `[]` and leaving the dialog
 * permanently disabled.
 */
async function dryPlan(call: Promise<WriteResult<SessionActionResult>>): Promise<PlanState> {
  try {
    const res = await call;
    return { status: 'ready', lines: isDryRun(res) ? planFromDryRun(res) : planFromResult(res) };
  } catch (e) {
    if (e instanceof ApiError && e.code === 'dry_run_required') return { status: 'ready', lines: planFrom(e) };
    return { status: 'failed', message: errorName(e) };
  }
}

/**
 * ReachabilityCard — who can reach this machine, and why. A **read over existing
 * data**, never a second ACL: it reproduces `sessionScope`'s ruling (internal/api
 * sessions.go) from the same inputs it rules on — a subject is unscoped iff
 * admin, and every other subject is admitted iff their §9.2 grant set names the
 * machine's namespace. The accounts come from `GET /api/v1/users` (§9.1), which
 * is admin-only by the route's own `x-role`, so the derivation cannot leak a
 * machine outside a member's grant set: a member never issues the read, and the
 * card is not rendered for them at all.
 */
function Reachability({ namespace, accounts }: { namespace?: string; accounts: User[] | null }) {
  const granted = (accounts ?? []).filter((u) => (u.namespaces ?? []).includes(namespace ?? ''));
  return (
    <div data-testid="reachability">
      {accounts === null ? (
        <p className="hint">
          The user list is unavailable — reachability is derived from it (§9.1) and cannot be shown without it.
        </p>
      ) : (
        <>
          <div className="reach-row" data-testid="reach-admins" style={{ display: 'flex', justifyContent: 'space-between', gap: 'var(--s-3)' }}>
            <span>
              <strong>every admin</strong>
            </span>
            <span className="hint">unscoped — sessionScope returns nil for admins</span>
          </div>
          {granted.length === 0 ? (
            <p className="hint" style={{ marginTop: 'var(--s-3)' }}>
              No account's grant set names <code style={{ fontFamily: 'var(--font-mono)' }}>{namespace ?? '—'}</code> — only
              admins reach this machine.
            </p>
          ) : (
            granted.map((u) => (
              <div
                className="reach-row"
                key={u.id ?? u.username}
                data-testid={`reach-${u.username}`}
                data-namespace={namespace}
                style={{ display: 'flex', justifyContent: 'space-between', gap: 'var(--s-3)', marginTop: 'var(--s-2)' }}
              >
                <span style={{ fontFamily: 'var(--font-mono)', fontSize: 'var(--fs-sm)' }}>{u.username}</span>
                <span className="hint">
                  {u.role ?? '—'} · grant: <code style={{ fontFamily: 'var(--font-mono)' }}>{namespace}</code>
                </span>
              </div>
            ))
          )}
          <p className="hint" style={{ marginTop: 'var(--s-3)' }}>
            Derived from the same predicate sessionScope enforces per request: admins unscoped, everyone else admitted iff
            their grant set names the machine's namespace. Change access in Users — not here.
          </p>
        </>
      )}
    </div>
  );
}

function EventsList({ name }: { name: string }) {
  const [events, setEvents] = useState<K8sEvent[] | null>(null);
  useEffect(() => {
    api
      .sessionEvents(name, 20)
      .then((p) => setEvents(p.items ?? []))
      .catch(() => setEvents([]));
  }, [name]);
  if (!events) return <SkelRows n={3} />;
  if (events.length === 0) return <p className="hint">No events in the recent window.</p>;
  return (
    <div className="skel-rows" style={{ gap: 0 }}>
      {events.map((e, i) => (
        <div key={`${e.lastTimestamp ?? 'event'}-${i}`} className="access-row" style={{ alignItems: 'flex-start' }}>
          <span className="k" style={{ width: 64, flex: 'none' }}>
            {relTime(e.lastTimestamp).replace(' ago', '')}
          </span>
          <span className="v" style={{ whiteSpace: 'normal' }}>
            <strong style={{ color: 'var(--ink)' }}>{e.reason ?? e.type ?? 'event'}</strong>
            {e.count && e.count > 1 ? ` ×${e.count}` : ''} — {e.message ?? ''}
          </span>
        </div>
      ))}
    </div>
  );
}
