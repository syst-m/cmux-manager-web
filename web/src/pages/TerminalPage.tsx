/**
 * Terminal — the browser-side shell into one machine, over the SPDY exec
 * bridge. The bar carries the identity and the connect hint; the body is the
 * xterm surface. Known-hosts guidance rides along because first connects are
 * where users get stuck.
 *
 * M10 (WP107): the page also resolves the machine's terminal session — the
 * ts_ row behind the exec hub. F98 fixes the identity: **the hub is the sole
 * minter**. The page never POSTs a row — a row minted here names nothing the
 * hub knows, and the resume protocol never engages. Instead: the first dial
 * goes bare, the hub mints its own row, and the exec frame answers with that
 * row's id as the pid (`onSession`). The page persists *that* in sessionStorage
 * so a reload hands it back: `Terminal` dials with it as `?resume=` and
 * re-attaches to the very session the frame named. The list read stays — a
 * cross-tab visitor seeds the token from the row the hub already minted. If
 * the hub rejects the token (4402) the page drops its copy and Terminal
 * re-dials bare — the hub's (subject, machine) join still rejoins the session.
 */

import { lazy, Suspense, useCallback, useEffect, useState } from 'react';
import { useParams } from 'react-router-dom';
import { api } from '../api/client';
import type { ConnectInfo, TerminalSession } from '../api/types';
import { sessionStore } from '../state/app';
import { useStore } from '../state/store';
import { SkelRows } from '../components/Skeleton';

// xterm.js only ever renders on this one route — lazy-loading it (and its
// stylesheet) keeps the whole terminal stack out of the initial bundle.
const Terminal = lazy(() => import('../components/Terminal').then((m) => ({ default: m.Terminal })));

/** Where the machine's terminal-session id lives across reloads. */
const tokenKey = (name: string): string => `cmxweb.terminal.${name}`;

/**
 * F106: the bound on the resolve's cursor walk — 50 rows a page, ten pages,
 * and a walk that never finds the machine stops rather than spinning on a
 * cursor that never settles.
 */
const MAX_RESOLVE_PAGES = 10;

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
  // F104: the role gate the test comment always claimed. pods/exec is
  // write-equivalent, so a read-only role gets a notice instead of a terminal.
  // This is UX, not security — the server drops a read-only subject's
  // keystrokes regardless (OQ-1, ws.go) — but handing the phone a keyboard
  // that silently cannot type is the confusion the gate exists to prevent.
  const me = useStore(sessionStore).me;
  // F126: the connect answer is stored keyed on the machine it was asked for,
  // and read only while that key still matches the route — an in-place
  // navigation between two machines must never use the machine just left's
  // resolved identity.
  const [connFor, setConnFor] = useState<{ name: string; info: ConnectInfo } | null>(null);
  const conn = connFor?.name === name ? connFor.info : null;
  // The persisted id is the state's seed: a reload starts attached to the same
  // session without waiting for a single request to answer.
  const [token, setToken] = useState<string | null>(() => readStoredToken(name));
  // F126: what the terminal list joins on is the machine the *server* resolved,
  // not the string the URL carried. `connect`'s sessionId is the pod — F109
  // resolves `/machines/cmux-dev` to `cmux-dev-0`, and F120 records the ts_ row
  // under the resolved pod — so joining on the route's string misses the row a
  // set-name URL's machine owns: a silently missing terminal. While the connect
  // read is in flight or failed, the route string stands in; it is the same
  // string the dial carries and the server resolves on its side (F120), so the
  // dial itself always wants the route's `name`, never this. The sessionStorage
  // key stays the route's `name` too — it is a purely local key, and consistency
  // matters more than spelling.
  const machine = conn?.sessionId ?? name;

  useEffect(() => {
    api
      .sessionConnect(name)
      .then((info) => setConnFor({ name, info }))
      .catch(() => setConnFor(null));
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
        // The list read is cross-tab consistency only: a machine attached
        // before already owns a hub-minted row, and this tab can seed the
        // token from it. F98: the page never POSTs one — a row minted here
        // names nothing the hub knows (a phantom with no deleter), and the
        // identity the resume protocol speaks is the exec frame's pid.
        // F106: follow nextCursor, bounded — the server's default page is 50
        // rows and a `.find` over one page silently misses everything past
        // it. Found ends the walk (one request in the common case); the bound
        // ends it when the cursor never stops moving.
        let cursor: string | null | undefined;
        for (let page = 0; page < MAX_RESOLVE_PAGES; page++) {
          const list = await api.listTerminals(cursor ? { cursor } : {});
          // F126: the join is on the resolved machine, not the route's string.
          const row: TerminalSession | null | undefined = list.items?.find((t) => t.machine === machine);
          if (row) {
            if (!live) return;
            setToken(row.id);
            try {
              sessionStorage.setItem(tokenKey(name), row.id);
            } catch {
              /* storage can throw; the in-memory token still carries this mount */
            }
            return;
          }
          if (!list.nextCursor) return;
          cursor = list.nextCursor;
        }
      } catch {
        /* the terminals read degraded — a bare dial rejoins by the hub's key */
      }
    };
    void resolve();
    return () => {
      live = false;
    };
    // F126: `machine` joins with the connect read in deps, so the walk runs
    // again once the server's resolved identity lands — the first pass joined
    // on the route's string and a set-name URL misses the pod-spelled row.
  }, [name, machine]);

  /**
   * F102: keyed on the machine so its identity is stable across renders —
   * passing it inline would remount xterm on every parent render if it ever
   * joined the dial effect's deps, and the page's other effect re-seeds the
   * token on the param change, so this is the one function whose identity
   * must not move.
   */
  const onTokenRejected = useCallback((): void => {
    // The hub outlived the token — drop the persisted copy so the next mount
    // resolves fresh instead of replaying a rejected one.
    setToken(null);
    try {
      sessionStorage.removeItem(tokenKey(name));
    } catch {
      /* storage can throw; see above */
    }
  }, [name]);

  /**
   * F98: the hub is the sole minter of session identity. The exec frame the
   * hub answers a dial with carries the pid — the ts_ row's id — and this is
   * the only thing the page persists for the next mount. Deliberately not
   * `setToken`: the in-memory prop would re-run Terminal's dial effect and
   * re-open the very socket the frame just announced; the local token inside
   * Terminal carries the id for this mount's reconnects.
   */
  const onSession = useCallback(
    (pid: string): void => {
      try {
        sessionStorage.setItem(tokenKey(name), pid);
      } catch {
        /* storage can throw; this mount's reconnects still carry the pid */
      }
    },
    [name],
  );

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
      {me?.role === 'read-only' ? (
        <div className="empty">
          <h3>Terminal needs a member or admin role</h3>
          <p>
            Exec is write-equivalent, so read-only sessions do not get a live terminal. The server
            drops the keystrokes regardless (OQ-1) — this notice simply does not hand you a
            keyboard that cannot type.
          </p>
        </div>
      ) : (
      <Suspense
        fallback={
          <div className="term" style={{ minHeight: 320 }}>
            <SkelRows n={6} />
          </div>
        }
      >
        <Terminal
          // F102: a machine change remounts the component. In-place navigation
          // from A's terminal to B's used to run the child's dial effect before
          // the parent's re-seed effect, producing one commit of
          // /ws/exec?session=B&resume=<A's token> — a wrong-terminal attach
          // (the hub's key check is the other half of this fix). The key makes
          // the remount total: a fresh xterm, a fresh dial, B's own seed.
          key={name}
          session={name}
          resumeToken={token}
          onSession={onSession}
          onTokenRejected={onTokenRejected}
        />
      </Suspense>
      )}
      {me?.role !== 'read-only' && conn?.knownHosts && (
        <p className="hint" style={{ marginTop: 'var(--s-3)' }}>
          {conn.knownHosts.note} {conn.knownHosts.fix}
        </p>
      )}
    </>
  );
}