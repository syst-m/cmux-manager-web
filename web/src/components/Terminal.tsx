/**
 * Terminal — xterm.js over the WebSocket exec bridge: the browser speaks raw
 * text frames (stdin ⇄ stdout) to /api/v1/ws/exec, which the server bridges
 * through SPDY pods/exec. Resizes are the one structured frame on the wire:
 * {"v":1,"type":"resize","cols","rows"} as JSON text (docs/api.md §13.3).
 *
 * M3: the spec's /ws/exec takes `session` and `container` and nothing else —
 * `cols`/`rows` were invented query params, and the size belongs in the resize
 * frame (which is still sent on open). The `exit` frame is now handled, so a
 * shell that ends ends: the old code reconnected every 3s forever against a
 * dead process.
 *
 * M10 (WP107): the reconnect carries its resume token. The page resolves the
 * machine's terminal session via /api/v1/terminals and hands the row id here as
 * `resumeToken`; every dial after the first presents it as `?resume=` so the
 * hub *rejoins* the session instead of minting a fresh stream — the same id the
 * exec frame's `pid` carries. Two things follow, both filed:
 *
 *   - the exec frame no longer prints "pid …" as if it were a process. M10
 *     ended the per-socket mint: the pid IS the terminal session's id, a
 *     durable identity, and the line says "session …" — the same across every
 *     reconnect, which is how a user sees continuity after a reload;
 *   - 4402. A resume token the hub rejects (the shape check in ws.go, or one
 *     the registry has outlived) closes the socket. The live client already
 *     handles the same code by dropping the token and reconnecting cold
 *     (state/live.ts) — the terminal does the same here: clear the token, fire
 *     `onTokenRejected` so the page drops its persisted copy, and re-dial bare.
 *     A bare re-dial rejoins by the hub's own key anyway; the token is the
 *     explicit half, the key is the safety net.
 *
 * F99: the reconnect is close-code-aware. §13's verdicts — 4401 (no subject),
 * 4403 (exec denied), 4409 (§14's session cap) — are permanent from the
 * client's side: print the reason and stop, the way state/live.ts stays put
 * on 4403. A 1006 whose dial never opened is the machine itself (GetPod 404s
 * before the upgrade): say "the machine is gone" once instead of looping
 * "reconnecting in 3s" into the night. A 1006 after a real session is a drop
 * and still reconnects.
 *
 * WS1 (tabs): the dial carries `?tab=<label>` when the page gives one — the
 * terminal identity's third half, so two tabs on one machine are two sessions
 * with two scrollbacks instead of one shared screen. The label is the page's
 * to mint and the hub's to validate (a hostile one closes 4400, which is a
 * verdict like 4401/4403 and stops the retry for the same reason); every
 * reconnect of this mount carries it, and the exec frame echoes it back so the
 * page can pair the frame to the tab that asked. `onSession` reports the pid
 * AND the label together now: the page persists per tab, and a persisted id
 * without its label would resume the wrong terminal after a reload.
 */

import { useEffect, useRef } from 'react';
import { Terminal as XTerm } from '@xterm/xterm';
import { FitAddon } from '@xterm/addon-fit';
import '@xterm/xterm/css/xterm.css';
import { api } from '../api/client';
import type { ExecFrame } from '../api/types';

interface Props {
  session: string;
  container?: string;
  /**
   * WS1: the tab's label — the dial's `?tab=`. The hub validates it
   * ([a-z0-9-]{1,16}) and derives the terminal's identity from it; two mounts
   * with different labels are two terminals on one machine. Absent on the
   * legacy bare dial (one terminal per machine, the pre-WS1 join).
   */
  tab?: string;
  /**
   * The terminal session's id — the ts_ row the page resolved via
   * /api/v1/terminals. Presented as `?resume=` on every dial so a reload
   * re-attaches instead of minting. Absent on a cold first attach: a bare dial
   * is exactly what the hub expects there.
   */
  resumeToken?: string | null;
  /**
   * The hub answered 4402 on the token: the page drops its persisted copy and
   * re-resolves. Optional — the component works without it; the page just keeps
   * a token the hub already rejected until its next mount.
   */
  onTokenRejected?: () => void;
  /**
   * The exec frame named a session: the pid IS the ts_ row's id and, since
   * F98, the only identity the page persists — the hub is the sole minter and
   * this is the moment the page learns what to hand back on the next reload.
   * WS1: the label rides along, because the persisted id resumes only under
   * the label it was minted with (the key is subject+machine+label).
   */
  onSession?: (pid: string, tab?: string) => void;
}

export function Terminal({ session, container, tab, resumeToken, onTokenRejected, onSession }: Props) {
  const hostRef = useRef<HTMLDivElement>(null);
  const termRef = useRef<XTerm | null>(null);
  // The resume token this mount DIALS with, latched at first render. The prop
  // is reactive — the page records the pid the exec frame announced into the
  // tab entry — and main's F98 note is the rule this restores: writing the
  // token back must NOT re-run the dial effect and reopen the very socket the
  // frame just announced. Terminal's own `token` below carries the pid for
  // this mount's reconnects; the prop speaks once, at mount. (WS1 regression:
  // per-tab pid state put resumeToken back in the dep list, and leg 19 caught
  // it — the first attach re-dialled before a single PTY byte arrived.)
  const mountToken = useRef<string | null>(resumeToken ?? null);

  useEffect(() => {
    const host = hostRef.current;
    if (!host) return;

    const term = new XTerm({
      fontFamily: "var(--font-mono)",
      fontSize: 13,
      cursorBlink: true,
      scrollback: 4000,
      convertEol: true,
    });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(host);
    fit.fit();
    termRef.current = term;

    let ws: WebSocket | null = null;
    let disposed = false;
    // Set once the process exits — after that the socket is not reopened.
    let ended = false;
    // F99: whether any socket of this mount ever opened. A 1006 close after a
    // dial that never opened is a machine that is gone, not a dropped stream;
    // a 1006 after a real session is a drop and still reconnects.
    let everOpened = false;
    // F99: this socket's transport failed before it opened (the browser fires
    // `error` before the 1006 close). The close handler reads it so the
    // "machine is gone" verdict rests on a failed dial, not a guess.
    let dialFailed = false;
    // The token this mount dials with; 4402 clears it for the rest of the mount.
    let token: string | null = mountToken.current;
    // The pid the last exec frame named. F107: seeded from the resume token —
    // a mount that dialed with one is, by definition, trying to rejoin, and a
    // reload must not print "attached" against a session that outlived the
    // page. The label fires only when the frame's pid *is* the seed: a stale
    // token under which the hub mints a fresh session prints "attached",
    // because that would be the lie the seed would otherwise tell.
    let seen: string | null = mountToken.current;

    const open = () => {
      const socket = new WebSocket(
        api.wsUrl('exec', { session, container, tab, resume: token ?? undefined }),
      );
      ws = socket;
      socket.binaryType = 'arraybuffer';
      dialFailed = false;

      socket.onerror = () => {
        // F99: a transport failure always arrives as an error immediately
        // followed by a close — 1006 when no proper close frame was received.
        // The close handler below prints the line and decides the retry; this
        // records the failure so a close following a dial that never opened
        // knows the dial itself failed: the machine is gone, not the network
        // flapping. (It prints nothing — onerror and onclose would double it.)
        if (!everOpened) dialFailed = true;
      };

      socket.onopen = () => {
        everOpened = true;
        // The size travels as the structured resize frame (§13.3 clientFrames) —
        // M3's point: it is not a query parameter on the upgrade URL.
        socket.send(JSON.stringify({ v: 1, type: 'resize', cols: term.cols, rows: term.rows }));
      };

      socket.onmessage = (ev) => {
        if (ws !== socket) return;
        const data = ev.data;
        if (typeof data === 'string') {
          // A JSON text frame is one of the three server frames the channel
          // declares (exec | exit | error); raw PTY bytes arrive as binary.
          try {
            const frame = JSON.parse(data) as ExecFrame;
            if (frame.v === 1) {
              switch (frame.type) {
                case 'exec':
                  // M10's filed edit: the pid is the session's id, not a process
                  // on the machine — the line names what it is, and "rejoined"
                  // after a drop is the same session, which is the whole point.
                  term.write(
                    `\r\n\x1b[2m${seen === frame.pid ? 'rejoined' : 'attached'} · session ${frame.pid}\x1b[0m\r\n`,
                  );
                  seen = frame.pid;
                  // F98: the hub minted (or rejoined) its session and the frame
                  // carries the identity — hand it to the page to persist, and
                  // carry it on this mount's own reconnects so a drop after a
                  // first attach rejoins instead of minting a fresh stream.
                  // WS1: the label rides the id into the persistence — the id
                  // alone resumes under the wrong key once tabs exist.
                  token = frame.pid;
                  onSession?.(frame.pid, frame.tab);
                  return;
                case 'exit':
                  ended = true;
                  term.write(`\r\n\x1b[2m— process exited (code ${frame.exitCode}) —\x1b[0m\r\n`);
                  return;
                case 'error':
                  term.write(`\r\n\x1b[31m${frame.message}\x1b[0m\r\n`);
                  return;
              }
            }
          } catch {
            /* not JSON after all — fall through and print it */
          }
          term.write(data);
          return;
        }
        // Binary frame: raw PTY bytes.
        term.write(new Uint8Array(data as ArrayBuffer));
      };

      socket.onclose = (ev) => {
        if (disposed || ws !== socket || ended) return;
        ws = null;
        const ce = ev as CloseEvent | undefined;
        const code = ce?.code;
        // 4402 — the token was rejected. Drop it (and tell the page, whose
        // persisted copy is now a liability) and reconnect bare: the hub's key
        // join still rejoins the session, and a cold dial never 4402s.
        if (code === 4402) {
          token = null;
          onTokenRejected?.();
        }
        // F99 + WS1: §13's close codes are verdicts, not blips. 4401 (no
        // subject), 4403 (exec denied — a member without the role gets this
        // forever, and "reconnecting in 3s" against it runs overnight), 4409
        // (§14's session cap — with tabs it can mean "two terminals already
        // open", which no retry fixes) and 4400 (a tab label outside the
        // hub's alphabet — the page mints it, so a rejection here is a bug,
        // not a blip) are permanent from the client's side: print the reason
        // and stop. The model is state/live.ts, which stays put on 4403.
        if (code === 4400 || code === 4401 || code === 4403 || code === 4409) {
          const why = ce?.reason ? ` — ${ce.reason}` : '';
          term.write(`\r\n\x1b[2m— session closed (${code})${why} — not retrying —\x1b[0m\r\n`);
          return;
        }
        // F99: a 1006 whose dial never opened is the machine itself — GetPod
        // 404s before the upgrade, so there is no stream to rejoin and no
        // retry that will ever succeed. Say it once.
        if (code === 1006 && dialFailed && !everOpened) {
          term.write(`\r\n\x1b[2m— cannot reach ${session}: the machine is gone or the exec route is closed —\x1b[0m\r\n`);
          return;
        }
        term.write('\r\n\x1b[2m— session closed; reconnecting in 3s —\x1b[0m\r\n');
        window.setTimeout(() => {
          if (!disposed) open();
        }, 3000);
      };
    };

    open();

    const disposables = [
      term.onData((data) => ws?.readyState === WebSocket.OPEN && ws.send(data)),
      term.onResize(({ cols, rows }) => {
        if (ws?.readyState === WebSocket.OPEN) {
          ws.send(JSON.stringify({ v: 1, type: 'resize', cols, rows }));
        }
      }),
      fit,
    ];

    const ro = new ResizeObserver(() => fit.fit());
    ro.observe(host);

    return () => {
      disposed = true;
      ro.disconnect();
      ws?.close();
      ws = null;
      for (const d of disposables) d.dispose();
      term.dispose();
      termRef.current = null;
    };
    // No `resumeToken` in the deps — the latch above is the point (see mountToken).
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [session, container, tab]);

  return <div className="term" ref={hostRef} />;
}