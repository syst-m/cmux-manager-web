/**
 * ConfirmDialog — the confirmation step of a mutation. When `plan` is given
 * the dialog shows the *server-computed* preview (the 428 dry-run replay's
 * before/after/side-effects per api.md §4.7) instead of the client's guess.
 *
 * B7: `plan` used to be a bare `PlanLine[]`, so "still computing", "the fetch
 * failed" and "the plan is legitimately empty" were all `{}`/`[]` and the
 * confirm button stayed disabled forever on the second two. `PlanState` makes
 * the three states distinct: Confirm is disabled only while the plan is
 * loading, and a failed plan says so instead of silently blocking.
 */

import { useEffect, useRef, useState, type ReactNode } from 'react';

export interface PlanLine {
  label: string;
  before: string;
  after: string;
}

/** The three things a plan can be — the old `PlanLine | undefined` collapsed them. */
export type PlanState = { status: 'loading' } | { status: 'ready'; lines: PlanLine[] } | { status: 'failed'; message: string };

interface Props {
  title: string;
  /** Description of the action; the plan lines render below it. */
  children: ReactNode;
  plan?: PlanState;
  confirmLabel: string;
  danger?: boolean;
  onConfirm: () => Promise<void> | void;
  onCancel?: () => void;
}

export function ConfirmDialog({ title, children, plan, confirmLabel, danger, onConfirm, onCancel }: Props) {
  const confirmRef = useRef<HTMLButtonElement>(null);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    confirmRef.current?.focus();
    const onKey = (ev: KeyboardEvent) => {
      if (ev.key === 'Escape') onCancel?.();
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, [onCancel]);

  const confirm = async () => {
    setBusy(true);
    try {
      await onConfirm();
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="dialog-scrim" onClick={onCancel} aria-hidden="true">
      <div className="dialog" role="dialog" aria-modal="true" aria-labelledby="confirm-title" onClick={(e) => e.stopPropagation()}>
        <h2 id="confirm-title">{title}</h2>
        <div className="dialog-body">
          {children}
          {plan?.status === 'loading' && <p className="hint">Computing the server-side plan…</p>}
          {plan?.status === 'failed' && <p className="hint">Plan unavailable — {plan.message}</p>}
          {plan?.status === 'ready' && (
            <div className="diff" style={{ marginTop: 'var(--s-3)' }}>
              {plan.lines.length === 0 && <div className="ctx">No field changes — the server computed an empty plan.</div>}
              {plan.lines.map((l) => (
                <div key={l.label}>
                  <span className="ctx">{l.label}: </span>
                  <span className="del">{l.before}</span>
                  <span className="ctx"> → </span>
                  <span className="add">{l.after}</span>
                </div>
              ))}
            </div>
          )}
        </div>
        <div className="dialog-actions">
          <button className="btn" onClick={onCancel} disabled={busy}>
            Cancel
          </button>
          <button
            ref={confirmRef}
            className={danger ? 'btn btn-danger' : 'btn btn-primary'}
            onClick={confirm}
            disabled={busy || plan?.status === 'loading'}
          >
            {busy ? 'Working…' : confirmLabel}
          </button>
        </div>
      </div>
    </div>
  );
}
