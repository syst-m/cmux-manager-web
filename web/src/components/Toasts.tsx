/**
 * Toasts — the queue region of app state. Bottom-right on desktop, top-centre
 * on mobile (both via components.css); every toast is dismissible and the
 * store expires them on a TTL.
 */

import { useStore } from '../state/store';
import { dismissToast, toastStore } from '../state/app';

export function Toasts() {
  const toasts = useStore(toastStore);
  if (toasts.length === 0) return null;
  return (
    <div className="toasts" role="status" aria-live="polite">
      {toasts.map((t) => (
        <div key={t.id} className={`toast toast-${t.kind}`}>
          <span className="toast-msg">{t.msg}</span>
          <button className="toast-x" onClick={() => dismissToast(t.id)} aria-label="Dismiss">
            ✕
          </button>
        </div>
      ))}
    </div>
  );
}