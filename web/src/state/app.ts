/**
 * Client state: the session (who am I, which theme), the machine store the WS
 * live stream patches, the attention inbox derived from it, and the toast
 * queue. No optimistic mutation anywhere — a machine row stays as it was until
 * a watch frame or a REST read says otherwise (docs/data-flow.md §4.6).
 */

import { createStore } from './store';
import { api, ApiError, errorName } from '../api/client';
import type { LiveStatus, SessionSummary, User } from '../api/types';

// ─── Theme ──────────────────────────────────────────────────────────────────

export type Theme = 'light' | 'dark';

const THEME_KEY = 'cmxweb.theme';

function initialTheme(): Theme {
  try {
    const stored = localStorage.getItem(THEME_KEY);
    if (stored === 'light' || stored === 'dark') return stored;
  } catch {
    /* storage can throw on a locked-down phone browser */
  }
  return window.matchMedia?.('(prefers-color-scheme: light)').matches ? 'light' : 'dark';
}

export const themeStore = createStore<Theme>(initialTheme());

export function setTheme(t: Theme): void {
  try {
    localStorage.setItem(THEME_KEY, t);
  } catch {
    /* see above */
  }
  themeStore.set(t);
}

/** Apply data-theme to <html> — the same switch the mockups use. */
export function applyTheme(t: Theme): void {
  document.documentElement.dataset.theme = t;
}

// ─── Session ────────────────────────────────────────────────────────────────

export interface SessionState {
  /**
   * `error` is B1's arm: the identity read failed for a reason that is not
   * "you are not logged in" (500, 503, a dropped connection). Rendering the
   * login screen for those signed people out in the UI and threw away the
   * route they were on.
   */
  status: 'checking' | 'anon' | 'authed' | 'error';
  me: User | null;
  intendedPath: string | null;
  /** Set when status is `'error'` — the `errorName()` of the failed read. */
  error?: string;
}

export const sessionStore = createStore<SessionState>({
  status: 'checking',
  me: null,
  intendedPath: null,
});

/** Who am I? Only 401 → the login screen; anything else is a reportable error. */
export async function loadSession(): Promise<void> {
  try {
    const me = await api.me();
    sessionStore.set({ status: 'authed', me, intendedPath: null });
    return;
  } catch (e) {
    if (!(e instanceof ApiError) || e.status !== 401) {
      sessionStore.set({ status: 'error', me: null, intendedPath: null, error: errorName(e) });
      return;
    }
  }
  const intended = window.location.pathname + window.location.search;
  sessionStore.set({
    status: 'anon',
    me: null,
    intendedPath: intended === '/login' ? null : intended,
  });
}

/**
 * Write a confirmed grant change back into the signed-in user's grant set —
 * the same field `loadSession` put there from `/api/v1/me`. The panel reads its
 * rows from here rather than re-fetching on mount (§9.2's answer to the user
 * read and the tenancy list are the same fact); after a write it re-syncs from
 * `api.namespaces(id)`, so the mirror never drifts from the server's rows.
 */
export function setMyNamespaces(namespaces: string[]): void {
  sessionStore.set((prev) => (prev.me ? { ...prev, me: { ...prev.me, namespaces } } : prev));
}

// ─── Machines ───────────────────────────────────────────────────────────────

export interface MachinesState {
  status: 'loading' | 'ready' | 'error';
  /** Insertion order = name order from the snapshot; deltas patch in place. */
  items: SessionSummary[];
  error?: string;
}

export const machinesStore = createStore<MachinesState>({ status: 'loading', items: [] });

export function applySnapshot(items: SessionSummary[]): void {
  const sorted = [...items].sort((a, b) => a.id.localeCompare(b.id));
  machinesStore.set({ status: 'ready', items: sorted });
}

export function applyDelta(op: string, id: string, item: SessionSummary | null): void {
  machinesStore.set((prev) => {
    const rest = prev.items.filter((m) => m.id !== id);
    if (op !== 'delete' && item) {
      const at = rest.findIndex((m) => m.id > item.id);
      const next = at === -1 ? [...rest, item] : [...rest.slice(0, at), item, ...rest.slice(at)];
      return { status: 'ready', items: next };
    }
    return { ...prev, items: rest };
  });
}

// Attention: the inbox question — which agents are waiting on me.
export interface AttentionItem {
  machine: SessionSummary;
  what: string;
  /** `SessionSummary.startedAt` is optional in the spec, so this is too. */
  since?: string;
}

export function attentionItems(items: SessionSummary[]): AttentionItem[] {
  return items
    .filter((m) => m.state === 'needs')
    .map((m) => ({
      machine: m,
      what: 'agent needs input — waiting on you',
      since: m.startedAt,
    }));
}

// ─── Live stream status ─────────────────────────────────────────────────────

export interface LiveState {
  status: LiveStatus;
  /** Wall-clock ms at which the next reconnect attempt fires — the top bar counts it down. */
  nextRetryAt: number | null;
}

export const liveStore = createStore<LiveState>({ status: 'connecting', nextRetryAt: null });

// ─── Toasts ─────────────────────────────────────────────────────────────────

export interface Toast {
  id: number;
  kind: 'ok' | 'warn' | 'error';
  msg: string;
}

export const toastStore = createStore<Toast[]>([]);

let toastSeq = 0;

export function toast(msg: string, kind: Toast['kind'] = 'ok', ttl = 5000): void {
  const id = ++toastSeq;
  toastStore.set((prev) => [...prev, { id, kind, msg }]);
  window.setTimeout(() => {
    toastStore.set((prev) => prev.filter((t) => t.id !== id));
  }, ttl);
}

export function dismissToast(id: number): void {
  toastStore.set((prev) => prev.filter((t) => t.id !== id));
}

// ─── Command palette ────────────────────────────────────────────────────────

export const paletteStore = createStore<boolean>(false);

export function setPaletteOpen(open: boolean): void {
  paletteStore.set(open);
}