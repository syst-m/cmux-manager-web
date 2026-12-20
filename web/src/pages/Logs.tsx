/**
 * Logs — the tail-then-stream page. The REST call gives the initial tail
 * (which also works with the stream down); the /ws/logs stream appends live
 * lines while Follow is on. Container switching re-reads both. A container
 * with no logs yet shows the stream's own "waiting" instead of a dead page.
 *
 * A failure from either transport is stored in the same error shape — an
 * ApiError, built by client.ts from a REST envelope or by the WS arm below from
 * a §13.2 error frame — so the error panel's two slots always hold the kind of
 * content each one is for: the message in the div, the code in `.code`.
 *
 * The two transports do not share a slot (WP43). Each keeps its own: the tail's
 * `.catch` writes `tailErr`, the stream's error frame writes `streamErr`. They
 * were one `err`, so a stream failure overwrote the tail's — and with Follow
 * retrying every 3 s it rewrote it forever — and the panel rendered as
 * `err && !lines`, so once content existed *no* error was displayable at all:
 * a page with content and a dead transport said nothing. Now the failed tail
 * with no content yet takes the page over as before, and once content exists
 * each failure is reported above the table, which stays up.
 */

import { useEffect, useRef, useState } from 'react';
import { useParams } from 'react-router-dom';
import { api, ApiError } from '../api/client';
import type { ContainerStatus, LogLine, LogsFrame } from '../api/types';
import { LogRow } from '../components/LogRow';
import { ErrorPanel } from '../components/EmptyState';
import { SkelRows } from '../components/Skeleton';

const TAIL = 500;

export function Logs() {
  const { name = '' } = useParams<{ name: string }>();
  const [containers, setContainers] = useState<ContainerStatus[] | null>(null);
  const [container, setContainer] = useState<string>('');
  const [lines, setLines] = useState<LogLine[] | null>(null);
  const [follow, setFollow] = useState(true);
  // One slot per transport: the REST tail's read and the stream's error frame each
  // report their own failure, and neither can hide the other's.
  const [tailErr, setTailErr] = useState<Error | null>(null);
  const [streamErr, setStreamErr] = useState<Error | null>(null);
  // Bumped by the panels' Retry. The tail+stream effect below is keyed on
  // [name, container], so without this a retry could not re-read anything — it
  // cleared the panel and left the page staring at a skeleton.
  const [reload, setReload] = useState(0);
  const bodyRef = useRef<HTMLDivElement>(null);

  /** Re-read the tail and re-open the stream; clears both slots on the way. */
  const retry = () => {
    setTailErr(null);
    setStreamErr(null);
    setReload((n) => n + 1);
  };

  useEffect(() => {
    api
      .sessionContainers(name)
      .then((p) => {
        // ContainerStatusResponse is `.containers`, and each entry's name is optional.
        const list = (p.containers ?? []).filter((c): c is ContainerStatus => typeof c.name === 'string');
        setContainers(list);
        setContainer(list[0]?.name ?? '');
      })
      .catch(() => setContainers([]));
  }, [name]);

  // Tail + stream, re-run on container change.
  useEffect(() => {
    if (!container) return;
    let ws: WebSocket | null = null;
    let disposed = false;

    api
      .sessionLogs(name, { tail: TAIL, container })
      .then((page) => {
        if (!disposed) setLines(page.lines ?? []);
      })
      .catch((e) => !disposed && setTailErr(e instanceof Error ? e : new Error(String(e))));

    let ended = false;
    const open = () => {
      const socket = new WebSocket(api.wsUrl('logs', { session: name, container, tail: TAIL }));
      ws = socket;
      // M2: the logs channel sends the spec's four frame types, not bare log
      // lines. Parse the union and switch on `type` instead of guessing a shape.
      socket.onmessage = (ev) => {
        let frame: LogsFrame;
        try {
          frame = JSON.parse(ev.data as string) as LogsFrame;
        } catch {
          return; // not a frame at all — ignore it, don't guess at it
        }
        if (frame.v !== 1) return;
        switch (frame.type) {
          case 'lines': {
            if (frame.container !== container || !Array.isArray(frame.lines)) return;
            const incoming: LogLine[] = frame.lines.filter(
              (l): l is LogLine => typeof l?.ts === 'string' && typeof l?.text === 'string',
            );
            setLines((prev) => [...(prev ?? []), ...incoming]);
            // A frame that carries lines is proof the stream works again, so a
            // previous error frame's panel retires by itself rather than
            // sitting above live output until the user hits Retry.
            setStreamErr(null);
            break;
          }
          case 'switched':
            // §13.2 — the server names the container it switched the stream to.
            setContainer(frame.container);
            break;
          case 'end':
            // pod_replaced | log_truncated | idle: this tail is finished. Stop
            // following and stop reconnecting; a container change re-opens it.
            ended = true;
            setFollow(false);
            break;
          case 'error':
            // §13.2's error frame — `code` and `message`, the same two things §1.3's error
            // envelope carries — becomes an ApiError, not a bare Error. A bare Error has no
            // `code`, so errorName (client.ts:468) falls back to its message and the panel's
            // code slot re-renders the message (the pre-WP39 defect: the slot's contents
            // depended on which transport failed). status 0 says what a frame has none of —
            // an HTTP status: the socket's upgrade already succeeded when this arrived.
            // Its own slot: the tail's error stays the tail's.
            setStreamErr(new ApiError({ code: frame.code, message: frame.message }, 0));
            break;
        }
      };
      socket.onclose = () => {
        if (disposed || ws !== socket || ended) return;
        ws = null;
        window.setTimeout(() => !disposed && open(), 3000);
      };
    };
    open();

    return () => {
      disposed = true;
      ws?.close();
      ws = null;
    };
  }, [name, container, reload]);

  // Follow: pin to the bottom as lines arrive.
  useEffect(() => {
    if (follow && bodyRef.current) bodyRef.current.scrollTop = bodyRef.current.scrollHeight;
  }, [lines, follow]);

  return (
    <>
      <div className="page-head">
        <h1 style={{ fontFamily: 'var(--font-mono)' }}>{name}</h1>
        <span className="hint">logs</span>
        <div style={{ marginLeft: 'auto', display: 'flex', gap: 'var(--s-2)', alignItems: 'center' }}>
          {containers && containers.length > 1 && (
            <select value={container} onChange={(e) => setContainer(e.target.value)} aria-label="Container" style={{ width: 'auto' }}>
              {containers.map((c) => (
                <option key={c.name} value={c.name}>
                  {c.name}
                </option>
              ))}
            </select>
          )}
          <button className="btn btn-sm" aria-pressed={follow} onClick={() => setFollow((f) => !f)}>
            {follow ? '◉ Following' : '○ Paused'}
          </button>
        </div>
      </div>

      {/* No content yet: the failed tail is the page — Retry re-reads. */}
      {lines === null && tailErr && <ErrorPanel err={tailErr} onRetry={retry} />}
      {lines === null && !tailErr && !streamErr && <SkelRows n={14} />}

      {/* Content exists: the table stays up and each transport reports above it. */}
      {lines !== null && tailErr && <ErrorPanel err={tailErr} onRetry={retry} />}
      {lines !== null && streamErr && <ErrorPanel err={streamErr} onRetry={retry} />}

      {lines !== null && (
        <div className="logtable" ref={bodyRef} style={{ height: 'calc(100vh - 220px)', overflowY: 'auto' }}>
          {lines.length === 0 && (
            <div className="empty" style={{ borderStyle: 'dashed' }}>
              <h3>Silent container</h3>
              <p>
                {container || 'The container'} has not written anything to the log stream yet. New lines will appear the moment it
                does — the stream opens the second the container produces output.
              </p>
            </div>
          )}
          {lines.map((l, i) => (
            <LogRow key={`${l.ts}-${i}`} line={l} />
          ))}
        </div>
      )}
    </>
  );
}