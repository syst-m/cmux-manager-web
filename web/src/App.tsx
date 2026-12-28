/**
 * The app shell: sidebar, top bar with crumbs, the live indicator and the
 * sign-out control (WP62), content well, mobile tab bar, command palette and
 * the toast region. The shell also owns the three boot obligations — load the
 * session, apply the theme, and open the live WebSocket once — plus the global
 * ⌘K binding.
 */

import { useEffect } from 'react';
import { Link, NavLink, Route, Routes, useLocation } from 'react-router-dom';

import './styles/tokens.css';
import './styles/base.css';
import './styles/charts.css';
import './styles/components.css';
import './styles/app.css';

import { api, ApiError, errorName } from './api/client';
import { crumbsFor, routes } from './routes';
import {
  attentionItems,
  loadSession,
  machinesStore,
  liveStore,
  paletteStore,
  setPaletteOpen,
  sessionStore,
  themeStore,
  applyTheme,
  toast,
} from './state/app';
import { liveClient, startLive } from './state/live';
import { useStore } from './state/store';
import { initials } from './lib/format';

import { CommandPalette } from './components/CommandPalette';
import { ErrorPanel } from './components/EmptyState';
import { ErrorBoundary } from './components/ErrorBoundary';
import { Toasts } from './components/Toasts';

import { Login } from './pages/Login';
import { Overview } from './pages/Overview';
import { Machines } from './pages/Machines';
import { CreateMachine } from './pages/CreateMachine';
import { Attention } from './pages/Attention';
import { MachineDetail } from './pages/MachineDetail';
import { Logs } from './pages/Logs';
import { TerminalPage } from './pages/TerminalPage';
import { ConfigAndKeys } from './pages/ConfigAndKeys';
import { Secrets } from './pages/Secrets';
import { Audit } from './pages/Audit';
import { Users } from './pages/Users';
import { Settings } from './pages/Settings';

export function App() {
  const location = useLocation();
  const session = useStore(sessionStore);
  const live = useStore(liveStore);
  const machines = useStore(machinesStore);

  // Boot: theme, session, live stream. Idempotent — StrictMode double-invokes.
  useEffect(() => {
    applyTheme(themeStore.get());
    const unsubTheme = themeStore.subscribe(() => applyTheme(themeStore.get()));
    void loadOrWait();
    // B6: liveClient.stop() had no call site, so the socket, its backoff timer
    // and its `online` listener outlived every unmount (and doubled up under
    // StrictMode's second mount). The cleanup now owns all three.
    return () => {
      unsubTheme();
      liveClient.stop();
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  useEffect(() => {
    const onKey = (ev: KeyboardEvent) => {
      if ((ev.metaKey || ev.ctrlKey) && ev.key.toLowerCase() === 'k') {
        ev.preventDefault();
        setPaletteOpen(!paletteStore.get());
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, []);

  // Pages report failures through the toast queue (used by the action flows).
  useEffect(() => {
    const onToast = (ev: Event) => toast(String((ev as CustomEvent).detail), 'error');
    window.addEventListener('cmx-toast', onToast);
    return () => window.removeEventListener('cmx-toast', onToast);
  }, []);

  if (session.status === 'checking') {
    return (
      <div className="login-stage">
        <span className="mark" style={{ width: 36, height: 36 }}>
          ▚
        </span>
      </div>
    );
  }

  // B1: a 500/503/offline identity read is not "signed out" — say so and retry,
  // instead of rendering the login form over a valid session.
  if (session.status === 'error') {
    return (
      <div className="login-stage">
        <div className="login-card">
          <h1>
            <span style={{ color: 'var(--accent)' }}>▚</span> cmxweb
          </h1>
          <ErrorPanel err={new Error(session.error ?? 'The session check failed.')} onRetry={() => void loadSession()} />
        </div>
      </div>
    );
  }

  const onLogin = location.pathname === '/login' || session.status === 'anon';

  return (
    <>
      <Routes>
        {onLogin ? (
          <Route
            path="*"
            element={
              <ErrorBoundary resetKey={location.pathname}>
                <Login />
              </ErrorBoundary>
            }
          />
        ) : (
          <>
            <Route
              path="*"
              element={
                <div className="app">
                  <Sidebar needs={attentionItems(machines.items).length} />
                  <div className="main">
                    <Topbar liveStatus={live.status} />
                    <main className="content">
                      {/* M5: the boundary sits inside the shell, so a throwing page
                          shows its own failure without blanking the app. */}
                      <ErrorBoundary resetKey={location.pathname}>
                        <Routes>
                          <Route path="/overview" element={<Overview />} />
                          <Route path="/machines" element={<Machines />} />
                          {/* M9: the wizard. Listed above the `:name` wildcard — the
                              router ranks the static segment higher anyway, and reading
                              order should not depend on that. */}
                          <Route path="/machines/new" element={<CreateMachine />} />
                          <Route path="/attention" element={<Attention />} />
                          <Route path="/machines/:name" element={<MachineDetail />} />
                          <Route path="/machines/:name/logs" element={<Logs />} />
                          <Route path="/machines/:name/terminal" element={<TerminalPage />} />
                          <Route path="/config" element={<ConfigAndKeys />} />
                          <Route path="/secrets" element={<Secrets />} />
                          <Route path="/audit" element={<Audit />} />
                          <Route path="/users" element={<Users />} />
                          <Route path="/settings" element={<Settings />} />
                          <Route path="*" element={<Overview />} />
                        </Routes>
                      </ErrorBoundary>
                    </main>
                    <Tabbar />
                  </div>
                </div>
              }
            />
          </>
        )}
      </Routes>
      {!onLogin && <CommandPalette />}
      <Toasts />
    </>
  );
}

async function loadOrWait(): Promise<void> {
  if (sessionStore.get().status === 'checking') await startLive();
  else liveClient.start();
}

/**
 * WP62: the sign-out the SPA never had. POST /api/v1/logout ends the session
 * server-side — the session row revoked and the cookie expired in one response —
 * and what remains is the client-side half, which this clears in the same click:
 *
 *   - `sessionStore` → anon: the login screen replaces the shell, and the
 *     intended path rides along the way loadSession() records it, so signing back
 *     in lands where the user signed out from.
 *   - `machinesStore` → cold: the live snapshot belonged to the session that just
 *     died; the next login's stream re-snapshots from scratch.
 *   - the live socket stops (it would otherwise reconnect against a dead cookie
 *     and backoff-loop into 4402), and its resume token dies with the session.
 *
 * `liveStore` is not cleared: the indicator unmounts with the shell and the next
 * connect() sets it. A failed logout that is **not a 401** is a report, not a
 * sign-out — the server never answered, so the session may still be live, and
 * the user keeps it and hears the errorName. A 401 means the session was already
 * gone server-side (e.g. the idle TTL fired under an open tab); the client
 * clears it anyway.
 */
async function signOut(): Promise<void> {
  try {
    await api.logout();
  } catch (e) {
    if (!(e instanceof ApiError) || e.status !== 401) {
      toast(errorName(e), 'error');
      return;
    }
  }
  liveClient.stop();
  try {
    // The key live.ts owns (its RESUME_KEY) — meaningless once the session dies.
    sessionStorage.removeItem('cmxweb.ws.resume');
  } catch {
    /* private-mode phone — the socket is stopped either way */
  }
  machinesStore.set({ status: 'loading', items: [] });
  const here = window.location.pathname + window.location.search;
  sessionStore.set({ status: 'anon', me: null, intendedPath: here === '/login' ? null : here });
}

// ─── Sidebar ───────────────────────────────────────────────────────────────

function Sidebar({ needs }: { needs: number }) {
  const me = useStore(sessionStore).me;
  return (
    <aside className="sidebar">
      <div className="brand">
        <span className="mark">▚</span>
        <span>
          <span className="brand-name">cmxweb</span>
          <br />
          <span className="brand-sub">sandbox manager</span>
        </span>
      </div>
      <nav className="nav" aria-label="Primary">
        <span className="nav-group-label">Workspace</span>
        {routes.map((r) => (
          <NavLink key={r.path} to={r.path}>
            <span className="ico" aria-hidden="true">
              {r.ico}
            </span>
            {r.title}
            {r.path === '/machines' && needs > 0 && <span className="count">{needs}</span>}
          </NavLink>
        ))}
      </nav>
      <div className="sidebar-foot">
        <div style={{ display: 'flex', alignItems: 'center', gap: 'var(--s-2)' }}>
          <span className="avatar">{initials(me?.username ?? '??')}</span>
          <span style={{ fontSize: 'var(--fs-sm)', fontWeight: 600, color: 'var(--ink)' }}>{me?.username ?? '—'}</span>
        </div>
        <span className="hint">{me?.role ?? ''}</span>
      </div>
    </aside>
  );
}

// ─── Top bar ───────────────────────────────────────────────────────────────

function Topbar({ liveStatus }: { liveStatus: 'connecting' | 'live' | 'reconnecting' }) {
  const crumbs = crumbsFor(useLocation().pathname);
  const me = useStore(sessionStore).me;
  return (
    <header className="topbar">
      <nav className="crumbs" aria-label="Breadcrumb">
        {crumbs.map((c, i) => (
          <span key={c.path}>
            {i > 0 && <span className="sep">›</span>}
            {i === crumbs.length - 1 ? <b>{c.title}</b> : <Link to={c.path}>{c.title}</Link>}
          </span>
        ))}
      </nav>
      <button className="search" onClick={() => setPaletteOpen(true)} aria-label="Search — opens command palette">
        ⌕ <span>Search…</span> <kbd>⌘K</kbd>
      </button>
      <div className="topbar-right">
        <span className={`live${liveStatus === 'reconnecting' ? ' live-reconnecting' : liveStatus === 'connecting' ? ' live-connecting' : ''}`}>
          {liveStatus === 'live' ? 'live' : liveStatus === 'connecting' ? 'connecting…' : 'reconnecting…'}
        </span>
        <span className="avatar" title={me ? `${me.username} · ${me.role}` : undefined}>
          {initials(me?.username ?? '??')}
        </span>
        <button className="btn btn-ghost btn-sm" onClick={() => void signOut()}>
          Sign out
        </button>
      </div>
    </header>
  );
}

// ─── Mobile tab bar ────────────────────────────────────────────────────────

/**
 * The four destinations ux.md names — Over · Mach · Attn · You — taken from the
 * `tab` labels in routes.ts (M8: `routes.slice(0, 4)` put Config & Keys and
 * Secrets on the phone, and dropped Attention, the screen the app is opened for).
 */
function Tabbar() {
  return (
    <nav className="tabbar" aria-label="Primary">
      {routes
        .filter((r) => r.tab)
        .map((r) => (
          <NavLink key={r.path} to={r.path} end>
            <span className="ico" aria-hidden="true">
              {r.ico}
            </span>
            {r.tab}
          </NavLink>
        ))}
    </nav>
  );
}