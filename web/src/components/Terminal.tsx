/**
 * Terminal — xterm.js over the WebSocket exec bridge: the browser speaks raw
 * text frames (stdin ⇄ stdout) to /api/v1/ws/exec, which the server bridges
 * through SPDY pods/exec. Resizes are the one structured frame on the wire:
 * {"v":1,"type":"resize","cols","rows"} as JSON text (docs/api.md §13.3).
 */

import { useEffect, useRef } from 'react';
import { Terminal as XTerm } from '@xterm/xterm';
import { FitAddon } from '@xterm/addon-fit';
import '@xterm/xterm/css/xterm.css';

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

    const open = () => {
      const qs = new URLSearchParams({ session, cols: String(term.cols), rows: String(term.rows) });
      if (container) qs.set('container', container);
      ws = new WebSocket(`${location.protocol === 'https:' ? 'wss:' : 'ws:'}//${location.host}/api/v1/ws/exec?${qs}`);
      ws.binaryType = 'arraybuffer';

      ws.onopen = () => {
        // The handshake size still travels as the structured frame even on a
        // fresh open — the server may rely on it to size the PTY.
        ws?.send(JSON.stringify({ v: 1, type: 'resize', cols: term.cols, rows: term.rows }));
      };
      ws.onmessage = (ev) => {
        const data = ev.data;
        if (typeof data === 'string') {
          // A JSON frame on the way down is an error notice; anything else is PTY output.
          if (data.startsWith('{') && data.includes('"type"')) {
            try {
              const frame = JSON.parse(data) as { type?: string; message?: string };
              if (frame.type === 'error') term.write(`\r\n\x1b[31m${frame.message ?? 'exec error'}\x1b[0m\r\n`);
              return;
            } catch {
              /* not JSON after all — print it */
            }
          }
          term.write(data);
          return;
        }
        // Binary frame: raw PTY bytes.
        term.write(new Uint8Array(data));
      };
      ws.onclose = () => {
        if (disposed) return;
        term.write('\r\n\x1b[2m— session closed; reconnecting in 3s —\x1b[0m\r\n');
        window.setTimeout(() => {
          if (!disposed) open();
        }, 3000);
      };
    };

    const disposables = [
      term.onData((data) => ws?.readyState === WebSocket.OPEN && ws.send(data)),
      term.onResize(({ cols, rows }) => {
        if (ws?.readyState === WebSocket.OPEN) {
          ws.send(JSON.stringify({ v: 1, type: 'resize', cols, rows }));
        }
      }),
      fit,
    ];
    open();

    const ro = new ResizeObserver(() => fit.fit());
    ro.observe(host);

    return () => {
      disposed = true;
      ro.disconnect();
      ws?.close();
      for (const d of disposables) d.dispose();
      term.dispose();
      termRef.current = null;
    };
  }, [session, container]);

  return <div className="term" ref={hostRef} />;
}