/**
 * Terminal — the browser-side shell into one machine, over the SPDY exec
 * bridge. The bar carries the identity and the connect hint; the body is the
 * xterm surface. Known-hosts guidance rides along because first connects are
 * where users get stuck.
 *
 * M10 (WP107): the page also resolves the machine's terminal session — the
 * ts_ row behind the exec hub. It lists `/api/v1/terminals` and takes the row
 * this machine owns; on first attach there is no row and the page POSTs one.
 * The row's id is the identity the exec frame's pid carries, and the page
 * persists it in sessionStorage so a reload hands it back: `Terminal` dials
 * with it as `?resume=` and re-attaches instead of minting a fresh stream. If
 * the hub rejects the token (4402) the page drops its copy and Terminal
 * re-dials bare — the hub's (subject, machine) join still rejoins the session.
 */

import { lazy, Suspense, useEffect, useState } from 'react';
import { useParams } from 'react-router-dom';
import { api } from '../api/client';
import { isDryRun } from '../api/types';
import type { ConnectInfo, TerminalSession } from '../api/types';
import { SkelRows } from '../components/Skeleton';

// xterm.js only ever renders on this one route — lazy-loading it (and its
// stylesheet) keeps the whole terminal stack out of the initial bundle.
const Terminal = lazy(() => import('../components/Terminal').then((m) => ({ default: m.Terminal })));

/** Where the machine's terminal-session id lives across reloads. */
const tokenKey = (name: string): string => `cmxweb.terminal.${name}`;

function readStoredToken(name: string): string | null {
  try {
    return sessionStorage.getItem(tokenKey(name));
  } catch {
    /* private-mode phone — the bare dial still rejoins by the hub's key */
    return null;
  }
}

export function TerminalPage() {
  const { name = '' } = useParams<{ name: string }>();
  const [conn, setConn] = useState<ConnectInfo | null>(null);
  // The persisted id is the state's seed: a reload starts attached to the same
  // session without waiting for a single request to answer.
  const [token, setToken] = useState<string | null>(() => readStoredToken(name));

  useEffect(() => {
    api
      .sessionConnect(name)
      .then(setConn)
      .catch(() => setConn(null));
  }, [name]);

  // In-place navigation between two machines' terminals does not remount the
  // page, so the seed is re-read on the param change too.
  useEffect(() => {
    setToken(readStoredToken(name));
  }, [name]);

  useEffect(() => {
    let live = true;
    const resolve = async (): Promise<void> => {
      try {
        // List first: a machine that has been attached before already owns its row.
        let row: TerminalSession | null | undefined = (await api.listTerminals()).items?.find((t) => t.machine === name);
        if (!row) {
          // First attach: register the row. Only `machine` is required — the name
          // and namespace derive server-side.
          const made = await api.createTerminal({ machine: name });
          row = isDryRun(made) ? null : made;
        }
        if (!row || !live) return;
        setToken(row.id);
        try {
          sessionStorage.setItem(tokenKey(name), row.id);
        } catch {
          /* storage can throw; the in-memory token still carries this mount */
        }
      } catch {
        /* the terminals read degraded — a bare dial rejoins by the hub's key */
      }
    };
    void resolve();
    return () => {
      live = false;
    };
  }, [name]);

  return (
    <>
      <div className="page-head">
        <h1 style={{ fontFamily: 'var(--font-mono)' }}>{name}</h1>
        <span className="hint">terminal</span>
      </div>
      <div className="term-bar">
        <span style={{ fontFamily: 'var(--font-mono)' }}>{name}</span>
        <span className="sp" />
        <span className="ctl" title={conn?.knownHosts?.note ?? 'exec via pods/exec'}>
          ws/exec {conn?.ssh ? `· ${conn.ssh.host}:${conn.ssh.port}` : ''}
        </span>
      </div>
      <Suspense
        fallback={
          <div className="term" style={{ minHeight: 320 }}>
            <SkelRows n={6} />
          </div>
        }
      >
        <Terminal
          session={name}
          resumeToken={token}
          onTokenRejected={() => {
            // The hub outlived the token — drop the persisted copy so the next
            // mount resolves fresh instead of replaying a rejected one.
            setToken(null);
            try {
              sessionStorage.removeItem(tokenKey(name));
            } catch {
              /* see above */
            }
          }}
        />
      </Suspense>
      {conn?.knownHosts && (
        <p className="hint" style={{ marginTop: 'var(--s-3)' }}>
          {conn.knownHosts.note} {conn.knownHosts.fix}
        </p>
      )}
    </>
  );
}