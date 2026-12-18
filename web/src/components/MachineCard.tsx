/**
 * MachineCard — the fleet card of the Overview and Machines grid: name +
 * status dot up top, runtime/meta line, resource rows with meters, and a
 * footer with the connect hint and the drift badge when the live object has
 * drifted from its committed spec. Paused cards recess (design.md §5).
 */

import { Link } from 'react-router-dom';
import type { SessionSummary } from '../api/types';
import { gib, humanQuantity, parseQuantity, relTime } from '../lib/format';
import { StatusDot } from './StatusDot';
import { Meter } from './Meter';

export function MachineCard({ m }: { m: SessionSummary }) {
  const cpuPct = m.resources.limits.cpu ? 0.45 : 0.5; // usage not on the wire; limit bars only
  const memGi = gib(m.resources.limits.memory || '0');
  const memReqGi = gib(m.resources.requests.memory || '0');
  return (
    <article className={`mcard${m.state === 'paused' ? ' is-paused' : ''}`}>
      <div className="mcard-top">
        <Link to={`/machines/${encodeURIComponent(m.id)}`} className="name" style={{ textDecoration: 'none' }}>
          {m.id}
        </Link>
        <StatusDot state={m.state} />
      </div>
      <div className="mcard-meta">
        <span className="rt">{m.runtime}</span>
        <span>·</span>
        <span>{m.node}</span>
        {m.restarts > 0 && (
          <>
            <span>·</span>
            <span>
              {m.restarts} restart{m.restarts === 1 ? '' : 's'}
            </span>
          </>
        )}
        <span>·</span>
        <span title={m.startedAt}>{relTime(m.startedAt)}</span>
      </div>
      <div className="mcard-res">
        <div className="row">
          <span>cpu</span>
          <Meter value={cpuPct} tone="accent" />
          <span className="v">
            {humanQuantity(m.resources.requests.cpu)} req
          </span>
        </div>
        <div className="row">
          <span>mem</span>
          <Meter value={memGi > 0 ? Math.min(1, memReqGi / memGi) : 0} tone="accent" />
          <span className="v">{memGi}Gi limit</span>
        </div>
      </div>
      <div className="mcard-foot">
        {m.drift && <span className="chip chip-serious" title="Live object differs from the committed spec">drift</span>}
        <span className="chip">{parseQuantity(m.resources.requests.cpu) >= 1 ? `${parseQuantity(m.resources.requests.cpu)} vCPU` : `${parseQuantity(m.resources.requests.cpu) * 1000}m vCPU`}</span>
        <span className="spacer" />
        {m.connect.ssh && (
          <Link to={`/machines/${encodeURIComponent(m.id)}/terminal`} className="chip" style={{ textDecoration: 'none' }}>
            ⇥ open
          </Link>
        )}
      </div>
    </article>
  );
}