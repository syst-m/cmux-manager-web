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
}

export function Terminal({ session, container }: Props) {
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

    const open = () => {
      const socket = new WebSocket(api.wsUrl('exec', { session, container }));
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
                  term.write(`\r\n\x1b[2mattached · pid ${frame.pid}\x1b[0m\r\n`);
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

      socket.onclose = () => {
        if (disposed || ws !== socket || ended) return;
        ws = null;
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
  }, [session, container]);

  return <div className="term" ref={hostRef} />;
}
