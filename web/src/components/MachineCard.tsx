/**
 * MachineCard — the fleet card of the Overview and Machines grid: name +
 * status dot up top, runtime/meta line, resource rows with meters, and a
 * footer with the connect hint and the drift badge when the live object has
 * drifted from its committed spec. Paused cards recess (design.md §5).
 */

import { Link } from 'react-router-dom';
import type { SessionSummary } from '../api/types';
import { gib, humanQuantity, parseQuantity, relTime } from '../lib/format';
import { StatusDot, uiState } from './StatusDot';
import { Meter } from './Meter';
import { Chip } from './Chip';

export function MachineCard({ m }: { m: SessionSummary }) {
  const cpuReq = m.resources?.requests?.cpu;
  const cpuCores = parseQuantity(cpuReq);
  const memGi = gib(m.resources?.limits?.memory);
  const memReqGi = gib(m.resources?.requests?.memory);
  const cpuPct = m.resources?.limits?.cpu ? 0.45 : 0.5; // usage not on the wire; limit bars only
  return (
    <article className={`mcard${uiState(m.state) === 'paused' ? ' is-paused' : ''}`}>
      <div className="mcard-top">
        <Link to={`/machines/${encodeURIComponent(m.id)}`} className="name" style={{ textDecoration: 'none' }}>
          {m.id}
        </Link>
        <StatusDot state={m.state} />
      </div>
      <div className="mcard-meta">
        <span className="rt">{m.runtime}</span>
        <span>·</span>
        <span>{m.node ?? '—'}</span>
        {m.restarts > 0 && (
          <>
            <span>·</span>
            <span>
              {m.restarts} restart{m.restarts === 1 ? '' : 's'}
            </span>
          </>
        )}
        <span>·</span>
        <span title={m.startedAt ?? undefined}>{relTime(m.startedAt)}</span>
      </div>
      <div className="mcard-res">
        <div className="row">
          <span>cpu</span>
          <Meter value={cpuPct} tone="accent" />
          <span className="v">{humanQuantity(cpuReq)} req</span>
        </div>
        <div className="row">
          <span>mem</span>
          <Meter value={memGi > 0 ? Math.min(1, memReqGi / memGi) : 0} tone="accent" />
          <span className="v">{memGi}Gi limit</span>
        </div>
      </div>
      <div className="mcard-foot">
        {/* The chip pair the component was built for (WP45): the card used to hand-write the
            same `.chip` markup inline. The `⇥ open` link stays a raw `.chip` because a Chip
            renders a <span> and this one has to be an <a>. */}
        {m.drift && <Chip tone="serious" title="Live object differs from the committed spec">drift</Chip>}
        <Chip>{cpuCores >= 1 ? `${cpuCores} vCPU` : `${Math.round(cpuCores * 1000)}m vCPU`}</Chip>
        <span className="spacer" />
        {m.connect?.ssh && (
          <Link to={`/machines/${encodeURIComponent(m.id)}/terminal`} className="chip" style={{ textDecoration: 'none' }}>
            ⇥ open
          </Link>
        )}
      </div>
    </article>
  );
}