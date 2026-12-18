/**
 * The app shell: sidebar, top bar with crumbs and the live indicator, content
 * well, mobile tab bar, command palette and the toast region. The shell also
 * owns the three boot obligations — load the session, apply the theme, and
 * open the live WebSocket once — plus the global ⌘K binding.
 */

import { useEffect } from 'react';
import { Link, NavLink, Route, Routes, useLocation } from 'react-router-dom';

import './styles/tokens.css';
import './styles/base.css';
import './styles/charts.css';
import './styles/components.css';
import './styles/app.css';

import { crumbsFor, routes } from './routes';
import {
  attentionItems,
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
import { Toasts } from './components/Toasts';

import { Login } from './pages/Login';
import { Overview } from './pages/Overview';
import { Machines } from './pages/Machines';
import { MachineDetail } from './pages/MachineDetail';
import { Logs } from './pages/Logs';
import { TerminalPage } from './pages/TerminalPage';
import { ConfigAndKeys } from './pages/ConfigAndKeys';
import { Secrets } from './pages/Secrets';
import { Audit } from './pages/Audit';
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
    return unsubTheme;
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

  const onLogin = location.pathname === '/login' || session.status === 'anon';

  return (
    <>
      <Routes>
        {onLogin ? (
          <Route path="*" element={<Login />} />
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
                      <Routes>
                        <Route path="/overview" element={<Overview />} />
                        <Route path="/machines" element={<Machines />} />
                        <Route path="/machines/:name" element={<MachineDetail />} />
                        <Route path="/machines/:name/logs" element={<Logs />} />
                        <Route path="/machines/:name/terminal" element={<TerminalPage />} />
                        <Route path="/config" element={<ConfigAndKeys />} />
                        <Route path="/secrets" element={<Secrets />} />
                        <Route path="/audit" element={<Audit />} />
                        <Route path="/settings" element={<Settings />} />
                        <Route path="*" element={<Overview />} />
                      </Routes>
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
      </div>
    </header>
  );
}

// ─── Mobile tab bar ────────────────────────────────────────────────────────

function Tabbar() {
  return (
    <nav className="tabbar" aria-label="Primary">
      {routes.slice(0, 4).map((r) => (
        <NavLink key={r.path} to={r.path} end>
          <span className="ico" aria-hidden="true">
            {r.ico}
          </span>
          {r.title.split(' ')[0]}
        </NavLink>
      ))}
    </nav>
  );
}