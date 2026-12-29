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
 * re-attaches to the very session the frame named. If the hub rejects the
 * token (4402) the page drops its copy and Terminal re-dials bare.
 *
 * WS1 (tabs): one machine now hosts **several** terminals, presented as tabs.
 * The identity is (subject, machine, label) — the label is the page's:
 *
 *   - a mount mints `t<base36 time>` as the dial's `?tab=` (the hub validates
 *     it: [a-z0-9-]{1,16}, closed alphabet — a minted label always passes);
 *   - the persisted state is per label: `cmxweb.terminal.<machine>` holds
 *     `[{tab, pid}]`, and a reload re-opens every entry — each under its own
 *     label and its own `?resume=` pid, so every tab comes back to its own
 *     tmux session and its own scrollback;
 *   - the cross-tab seed (the /terminals read) joins on (machine, label) —
 *     the row's `label` field is the hub's echo of the dial's `?tab=` — so a
 *     second browser window on the same machine seeds the right terminal
 *     instead of the first row that happens to be on that machine;
 *   - closing a tab removes its entry and kills the terminal the product way:
 *     DELETE /api/v1/terminals/{pid}, which kills the tmux session first
 *     (terminals.go's order). The *other* tabs are untouched — the hub's key
 *     is per label, so one session's end is one session's end.
 *
 * The page never mints a row (F98 stands): the label is the page's, the row is
 * the hub's, and the pid the hub mints is what gets persisted — under the label
 * it was minted for.
 */

import { lazy, Suspense, useCallback, useEffect, useRef, useState } from 'react';
import { useParams } from 'react-router-dom';
import { api } from '../api/client';
import type { ConnectInfo, TerminalSession } from '../api/types';
import { sessionStore } from '../state/app';
import { useStore } from '../state/store';
import { SkelRows } from '../components/Skeleton';

// xterm.js only ever renders on this one route — lazy-loading it (and its
// stylesheet) keeps the whole terminal stack out of the initial bundle.
const Terminal = lazy(() => import('../components/Terminal').then((m) => ({ default: m.Terminal })));

/**
 * Where the machine's tab set lives across reloads: one JSON array of
 * {tab, pid} entries under the route's machine key. WS1 changed the shape from
 * a bare pid string to the array — a legacy string value is read as a single
 * keyless entry (tab "", the pre-WS1 terminal) rather than dropped, so a
 * reload mid-deploy loses nothing.
 */
const tokenKey = (name: string): string => `cmxweb.terminal.${name}`;

/** One persisted terminal: the label it dialled under ("" = the legacy keyless terminal) and the pid the hub minted for it. */
interface TabEntry {
  tab: string;
  pid: string;
}

/** The bound on how many tabs one page keeps — §14's cap is two live sessions per subject, and a
 *  stray array must not grow without end if the hub keeps refusing (every refusal stops its own
 *  mount; the array only grows on user action). */
const MAX_TABS = 8;

/**
 * F106: the bound on the resolve's cursor walk — 50 rows a page, ten pages,
 * and a walk that never finds the machine stops rather than spinning on a
 * cursor that never settles.
 */
const MAX_RESOLVE_PAGES = 10;

/** Read and parse the persisted tab set; a malformed or legacy value degrades to empty, never throws. */
function readStoredTabs(name: string): TabEntry[] {
  try {
    const raw = sessionStorage.getItem(tokenKey(name));
    if (!raw) return [];
    const parsed = JSON.parse(raw) as unknown;
    if (Array.isArray(parsed)) {
      return parsed.filter(
        (e): e is TabEntry =>
          typeof e === 'object' && e !== null && typeof (e as TabEntry).pid === 'string' && typeof (e as TabEntry).tab === 'string',
      );
    }
    // Legacy shape: the bare pid string M10 persisted. One keyless entry.
    if (typeof parsed === 'string' && parsed) return [{ tab: '', pid: parsed }];
    return [];
  } catch {
    /* private-mode phone — the bare dial still rejoins by the hub's key */
    return [];
  }
}

function writeStoredTabs(name: string, entries: TabEntry[]): void {
  try {
    sessionStorage.setItem(tokenKey(name), JSON.stringify(entries));
  } catch {
    /* storage can throw; the in-memory state still carries this mount */
  }
}

/**
 * The mint: `t` + a base-36 timestamp + a base-36 counter, always ≥ 3 and ≤ 16
 * characters of [a-z0-9] — inside the hub's validated alphabet, so a minted
 * label can never be the 4400 the hostile-label gate answers.
 */
let mintCounter = 0;
function mintTabLabel(): string {
  mintCounter = (mintCounter + 1) % 1296; // two base-36 digits
  const t = Date.now().toString(36);
  const c = mintCounter.toString(36).padStart(2, '0');
  return `t${t}${c}`.slice(0, 16);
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
  // F126: what the terminal list joins on is the machine the *server* resolved,
  // not the string the URL carried. `connect`'s sessionId is the pod — F109
  // resolves `/machines/cmux-dev` to `cmux-dev-0`, and F120 records the ts_ row
  // under the resolved pod — so joining on the route's string misses the row a
  // set-name URL's machine owns. The sessionStorage key stays the route's
  // `name` too — it is a purely local key, and consistency matters more than
  // spelling.
  const machine = conn?.sessionId ?? name;
  // WS1: the tab set, keyed on the machine it belongs to. A machine with no
  // persisted entries starts with ONE keyless entry (tab "") — the bare dial,
  // the pre-WS1 terminal the hub's keyless key still answers — so a first
  // visit is unchanged, and tabs are additive: "+" opens a labelled terminal
  // alongside it. The key on the state (and the set stored under it) is the
  // route's machine name: an in-place navigation to another machine therefore
  // re-seeds from that machine's own storage instead of carrying this one's
  // tabs over — the F126 ruling, for the tab set.
  const [tabs, setTabs] = useState<TabEntry[]>(() => {
    const stored = readStoredTabs(name);
    return stored.length > 0 ? stored : [{ tab: '', pid: '' }];
  });
  // The machine name the current `tabs` were seeded from — the route's `name`,
  // which is also the storage key. The re-seed effect below runs when the
  // route's name moves away from it, so an in-place navigation re-reads the
  // NEW machine's stored set instead of carrying this one's tabs over.
  const tabsRef = useRef(tabs);
  tabsRef.current = tabs;
  const tabsMachine = useRef(name);

  // Which tab is on screen. Clamped on every read: a closed tab must not leave
  // the view pointing at a removed entry.
  const [activeIdx, setActiveIdx] = useState(0);
  const active = tabs[Math.min(activeIdx, Math.max(tabs.length - 1, 0))];


  // The tab set is persisted from ONE effect — the only writer — under the
  // route's name, which IS the storage key (readStoredTabs reads the same key).
  // The write is keyed on `name`, not on tabsMachine: the two are the same
  // string at every point the effect runs, because the re-seed effect updates
  // tabsMachine in the same commit that replaces the set — and keying the write
  // on the route's name makes the invariant explicit: what is stored under a
  // machine's key is always the set that machine's route seeded.
  useEffect(() => {
    writeStoredTabs(name, tabs);
  }, [name, tabs]);

  // In-place navigation between two machines' terminals does not remount the
  // page, so the seed is re-read on the param change: the stored set for the
  // NEW machine replaces this one's (nothing is carried over — a tab set is a
  // per-machine fact), and the active tab resets to the first.
  useEffect(() => {
    if (tabsMachine.current === name) return;
    tabsMachine.current = name;
    const stored = readStoredTabs(name);
    setTabs(stored.length > 0 ? stored : [{ tab: '', pid: '' }]);
    setActiveIdx(0);
  }, [name]);

  useEffect(() => {
    api
      .sessionConnect(name)
      .then((info) => setConnFor({ name, info }))
      .catch(() => setConnFor(null));
  }, [name]);

  /**
   * The cross-tab seed (F98/F126, per tab now): walk /api/v1/terminals and
   * seed the pid for every entry whose (machine, label) row the hub minted.
   * A row joins only when BOTH halves match — the machine the server resolved
   * and the label the tab dialled under (the row's `label` field is the hub's
   * echo of `?tab=`). A tab with no row yet (first visit) seeds nothing: its
   * bare dial mints the row, and the exec frame reports the pid.
   *
   * The walk re-runs whenever the tab set changes (a tab added, a pid seeded,
   * a 4402 clearing one) — but it reads ONE page per run and returns: the
   * cursor walk is bounded by MAX_RESOLVE_PAGES across runs, and a second run
   * over a fully-seeded set bails out before any request (the guard below),
   * so the re-run costs nothing once every entry knows its pid.
   */
  useEffect(() => {
    if (tabs.every((t) => t.pid !== '')) return;
    let live = true;
    const resolve = async (): Promise<void> => {
      try {
        // F106: follow nextCursor, bounded — the walk ends when every entry
        // has a pid or the cursor never settles.
        let cursor: string | null | undefined;
        for (let page = 0; page < MAX_RESOLVE_PAGES; page++) {
          const list = await api.listTerminals(cursor ? { cursor } : {});
          if (!live) return;
          // The join reads the entries through the ref, which is current at
          // flush time — by the time this runs the re-seed effect has already
          // written the new machine's set. The BAIL-OUT is what breaks the
          // loop this effect used to spin: a setTabs with a fresh array every
          // time re-renders, re-runs the effect (tabs is a dep), and walks ten
          // pages per render forever. When nothing is seeded the updater
          // returns `prev` itself, React bails out of the re-render, and the
          // effect settles.
          // The join runs against the entries as the effect saw them — the
          // closure's own `tabs`, not the ref: StrictMode's double-invoke runs
          // this effect twice with the same closure, and a ref read would see
          // the first run's write and seed nothing the second time (the walk
          // would answer "nothing to seed" against a set the second closure
          // never seeded). The effect's own closure is the one that owns the
          // machine's set, and the write is idempotent per entry.
          let changed = false;
          const next = tabs.map((entry) => {
            if (entry.pid !== '') return entry;
            const row: TerminalSession | undefined = list.items?.find(
              (t) => t.machine === machine && (entry.tab === '' ? !t.label : t.label === entry.tab),
            );
            if (!row) return entry;
            changed = true;
            return { ...entry, pid: row.id };
          });
          if (changed) {
            setTabs(next);
            return;
          }
          if (!list.nextCursor) return;
          cursor = list.nextCursor;
        }
      } catch {
        /* the terminals read degraded — the bare dial rejoins by the hub's key */
      }
    };
    void resolve();
    return () => {
      live = false;
    };
    // The walk runs once per machine (and once per connect-identity change),
    // NOT on every tabs change: a tabs dep re-armed it on the seed's own write
    // and on every persist, which is the render loop this file spent a cycle
    // breaking. A tab added after the walk is covered by its own bare dial —
    // the exec frame reports its pid — and a 4402 clearing a pid does not
    // re-walk: the bare re-dial rejoins by the hub's key, and the frame
    // re-reports the pid.
  }, [name, machine]);

  /**
   * F98 + WS1: the hub is the sole minter. The exec frame the hub answers a
   * dial with carries the pid — the ts_ row's id — and the label it was
   * minted under; this is the only thing the page persists, per tab.
   * Deliberately not `setTabs` on the *active* index alone: the entry is
   * found by label, so a stale frame (a tab closed while its socket was
   * mid-attach) lands nowhere instead of on the wrong tab.
   */
  const onSession = useCallback(
    (pid: string, frameTab?: string): void => {
      // The label names the entry: the frame's own (the hub echoes ?tab= back)
      // or — a bare dial — the keyless entry the frame belongs to. Found by
      // label, so a frame that lands after its tab closed goes nowhere instead
      // of onto the wrong entry.
      const label = frameTab ?? '';
      const current = tabsRef.current;
      const idx = current.findIndex((t) => t.tab === label);
      if (idx === -1) return; // the tab was closed while this frame was in flight
      if (current[idx]!.pid === pid) return;
      setTabs(current.map((t, i) => (i === idx ? { ...t, pid } : t)));
    },
    [],
  );

  /**
   * The 4402 path: the token was rejected, so the entry drops its pid and the
   * dial re-runs bare — under the same label, which is what makes the bare
   * re-dial land on the same terminal (the hub's key join is per label now).
   */
  const onTokenRejected = useCallback(
    (tab: string): void => {
      const current = tabsRef.current;
      setTabs(current.map((t) => (t.tab === tab ? { ...t, pid: '' } : t)));
    },
    [],
  );

  /** Open a tab: a fresh label, mounted empty, dialling bare. */
  const openTab = useCallback((): void => {
    if (tabsRef.current.length >= MAX_TABS) return;
    setTabs([...tabsRef.current, { tab: mintTabLabel(), pid: '' }]);
    setActiveIdx(tabsRef.current.length);
    // The new tab's pid is '' until the exec frame reports it (its dial is
    // bare — a labelled first contact mints the row); the seed walk does not
    // need re-arming for it, and re-arming on every tabs change is the render
    // loop this file spent a cycle breaking.
  }, []);

  /**
   * Close a tab: drop the entry, and — when the hub minted a row for it — kill
   * the terminal the product way (DELETE kills the tmux session first). The
   * other tabs keep their sessions: the hub's key is per label, so one
   * session's end is one session's end, and the surviving tabs never re-dial.
   */
  const closeTab = useCallback(
    (tab: string, pid: string): void => {
      const next = tabsRef.current.filter((t) => t.tab !== tab);
      // If every tab closed, the page starts fresh rather than rendering an
      // empty body — one keyless entry, as a first visit would.
      const settled = next.length > 0 ? next : [{ tab: '', pid: '' }];
      setTabs(settled);
      setActiveIdx((i) => Math.min(i, Math.max(settled.length - 1, 0)));
      if (pid) {
        // Fire-and-forget: a failed kill leaves the row (terminals.go keeps it
        // on a failed kill), and the tmux session outlives the manager's
        // interest either way until the pod dies or the user deletes it.
        void api.deleteTerminal(pid).catch(() => undefined);
      }
    },
    [],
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
        <>
          {/* The bar renders from one tab up: the "+" has to be reachable before
              a second tab exists, and the selected tab is marked either way. */}
          <div className="tabs" role="tablist" aria-label="terminal tabs">
              {tabs.map((t, i) => (
                <button
                  key={t.tab}
                  role="tab"
                  aria-selected={i === Math.min(activeIdx, tabs.length - 1)}
                  onClick={() => setActiveIdx(i)}
                >
                  {t.tab || 'term'}
                  <span
                    role="button"
                    aria-label={`close ${t.tab || 'terminal'}`}
                    title="close this terminal"
                    onClick={(ev) => {
                      ev.stopPropagation();
                      closeTab(t.tab, t.pid);
                    }}
                  >
                    ×
                  </span>
                </button>
              ))}
            <button aria-label="new terminal tab" title="open another terminal on this machine" onClick={openTab}>
              +
            </button>
          </div>
          {active && (
            <Suspense
              fallback={
                <div className="term" style={{ minHeight: 320 }}>
                  <SkelRows n={6} />
                </div>
              }
            >
              <Terminal
                // WS1: a tab change swaps which terminal is mounted — the key is
                // the label, so switching tabs is a total remount (a fresh xterm,
                // a fresh dial under that label's resume token). A machine
                // change remounts everything (F102's ruling stands: the
                // remount must be total or the child's dial effect runs before
                // the parent's re-seed and produces a wrong-terminal attach).
                key={`${name}:${active.tab}`}
                session={name}
                // The keyless tab passes undefined, not "" — the wire shape of
                // the bare dial is unchanged (no ?tab= at all), which is also
                // what the e2e journeys' URL assertions read.
                tab={active.tab || undefined}
                resumeToken={active.pid || null}
                onSession={onSession}
                onTokenRejected={() => onTokenRejected(active.tab)}
              />
            </Suspense>
          )}
        </>
      )}
      {me?.role !== 'read-only' && conn?.knownHosts && (
        <p className="hint" style={{ marginTop: 'var(--s-3)' }}>
          {conn.knownHosts.note} {conn.knownHosts.fix}
        </p>
      )}
    </>
  );
}