/**
 * EmptyState / ErrorPanel / DegradedPanel — the three ways a panel fails to
 * show content. Each names its actual next step: an empty state is never a
 * bare icon (ux.md §5), and a degraded metrics proxy still answers, so its
 * panel says *why* the numbers are stale instead of hiding the page.
 */

import type { ReactNode } from 'react';
import { errorName } from '../api/client';
import { relTime } from '../lib/format';

export function EmptyState({ glyph, title, children }: { glyph: string; title: string; children: ReactNode }) {
  return (
    <div className="empty">
      <span className="glyph" aria-hidden="true">
        {glyph}
      </span>
      <h3>{title}</h3>
      <p>{children}</p>
    </div>
  );
}

export function ErrorPanel({ err, onRetry }: { err: unknown; onRetry?: () => void }) {
  return (
    <div className="error-panel" role="alert">
      <div>{err instanceof Error ? err.message : String(err)}</div>
      <span className="code">{errorName(err)}</span>
      {onRetry && (
        <button className="btn btn-sm" style={{ marginTop: 8 }} onClick={onRetry}>
          Retry
        </button>
      )}
    </div>
  );
}

export function DegradedPanel({
  reason,
  checkedAt,
}: {
  reason: string;
  checkedAt: string;
}) {
  return (
    <div className="degraded-panel" role="status">
      Metrics proxy degraded: {reason} — last good read {relTime(checkedAt)}. Values below may be stale.
    </div>
  );
}