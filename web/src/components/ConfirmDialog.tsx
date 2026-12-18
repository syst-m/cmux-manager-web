/**
 * ConfirmDialog — the confirmation step of a mutation. When `plan` is given
 * the dialog shows the *server-computed* preview (the 428 dry-run replay's
 * before/after/side-effects per api.md §4.7) instead of the client's guess,
 * and the confirm button stays disabled until the plan arrives.
 */

import { useEffect, useRef, useState, type ReactNode } from 'react';

interface PlanLine {
  label: string;
  before: string;
  after: string;
}

interface Props {
  title: string;
  /** Description of the action; may include server-computed plan lines. */
  children: ReactNode;
  plan?: PlanLine[];
  confirmLabel: string;
  danger?: boolean;
  onConfirm: () => Promise<void> | void;
  onCancel?: () => void;
}

export function ConfirmDialog({ title, children, plan, confirmLabel, danger, onConfirm, onCancel }: Props) {
  const confirmRef = useRef<HTMLButtonElement>(null);
  const [busy, setBusy] = useState(false);
  const waitingOnPlan = plan !== undefined && plan.length === 0;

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
          {plan !== undefined &&
            (waitingOnPlan ? (
              <p className="hint">Computing the server-side plan…</p>
            ) : (
              <div className="diff" style={{ marginTop: 'var(--s-3)' }}>
                {plan.map((l) => (
                  <div key={l.label}>
                    <span className="ctx">{l.label}: </span>
                    <span className="del">{l.before}</span>
                    <span className="ctx"> → </span>
                    <span className="add">{l.after}</span>
                  </div>
                ))}
              </div>
            ))}
        </div>
        <div className="dialog-actions">
          <button className="btn" onClick={onCancel} disabled={busy}>
            Cancel
          </button>
          <button
            ref={confirmRef}
            className={danger ? 'btn btn-danger' : 'btn btn-primary'}
            onClick={confirm}
            disabled={busy || waitingOnPlan}
          >
            {busy ? 'Working…' : confirmLabel}
          </button>
        </div>
      </div>
    </div>
  );
}