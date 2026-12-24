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
 *     A bare re-dial rejoins by the hub's own (subject, machine) key anyway;
 *     the token is the explicit half, the key is the safety net.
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
   */
  onSession?: (pid: string) => void;
}

export function Terminal({ session, container, resumeToken, onTokenRejected, onSession }: Props) {
  const hostRef = useRef<HTMLDivElement>(null);
  const termRef = useRef<XTerm | null>(null);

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
    // The token this mount dials with; 4402 clears it for the rest of the mount.
    let token: string | null = resumeToken ?? null;
    // The pid the last exec frame named — null until one arrives, which is what
    // separates "attached" from "rejoined" on the next one.
    let seen: string | null = null;

    const open = () => {
      const socket = new WebSocket(api.wsUrl('exec', { session, container, resume: token ?? undefined }));
      ws = socket;
      socket.binaryType = 'arraybuffer';

      socket.onopen = () => {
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
                    `\r\n\x1b[2m${seen === null ? 'attached' : 'rejoined'} · session ${frame.pid}\x1b[0m\r\n`,
                  );
                  seen = frame.pid;
                  // F98: the hub minted (or rejoined) its session and the frame
                  // carries the identity — hand it to the page to persist, and
                  // carry it on this mount's own reconnects so a drop after a
                  // first attach rejoins instead of minting a fresh stream.
                  token = frame.pid;
                  onSession?.(frame.pid);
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
        // 4402 — the token was rejected. Drop it (and tell the page, whose
        // persisted copy is now a liability) and reconnect bare: the hub's key
        // join still rejoins the session, and a cold dial never 4402s.
        if ((ev as CloseEvent | undefined)?.code === 4402) {
          token = null;
          onTokenRejected?.();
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
  }, [session, container, resumeToken]);

  return <div className="term" ref={hostRef} />;
}