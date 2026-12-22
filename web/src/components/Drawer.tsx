/**
 * Drawer — the side sheet (machine quick-view, config detail). Scrim click
 * and Escape both close it; focus moves in on open and returns to the
 * invoking element on close (the accessibility contract of ux.md §5).
 */

import { useEffect, useId, useRef, type ReactNode } from 'react';

interface Props {
  open: boolean;
  onClose: () => void;
  title: string;
  children: ReactNode;
}

export function Drawer({ open, onClose, title, children }: Props) {
  const titleId = useId();
  const panelRef = useRef<HTMLDivElement>(null);
  const restoreRef = useRef<HTMLElement | null>(null);

  useEffect(() => {
    if (!open) return;
    restoreRef.current = document.activeElement as HTMLElement | null;
    panelRef.current?.focus();

    const onKey = (ev: KeyboardEvent) => {
      if (ev.key === 'Escape') {
        ev.stopPropagation();
        onClose();
      }
    };
    document.addEventListener('keydown', onKey);
    return () => {
      document.removeEventListener('keydown', onKey);
      restoreRef.current?.focus();
    };
  }, [open, onClose]);

  if (!open) return null;

  return (
    <>
      {/* `.scrim` (z-index 40, under the panel's 41), not ConfirmDialog's `.dialog-scrim`
          (z-index 50): the panel is a *sibling* of the scrim, not a child of it — F74. */}
      <div className="scrim" onClick={onClose} aria-hidden="true" />
      <div
        className="drawer"
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        tabIndex={-1}
        ref={panelRef}
      >
        <div className="card-head" style={{ padding: 'var(--s-5) var(--s-5) 0' }}>
          <h3 id={titleId}>{title}</h3>
          <button className="icon-btn" style={{ marginLeft: 'auto' }} onClick={onClose} aria-label="Close">
            ✕
          </button>
        </div>
        <div style={{ padding: 'var(--s-4) var(--s-5) var(--s-5)' }}>{children}</div>
      </div>
    </>
  );
}