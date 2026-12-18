/**
 * The WebSocket client for /api/v1/ws/live (docs/data-flow.md §4.3,
 * docs/api.md §13.1). One connection, multiplexed over the subscribed
 * resources — the SPA never polls the session list.
 *
 * Reconnect rule, stated by the docs and implemented verbatim: exponential
 * backoff 3s → 6s → 12s → 60s cap with jitter; on reconnect the client
 * re-fetches once over REST and then resumes the stream from the persisted
 * resume token, rather than replaying missed events client-side. A 4402
 * (token rejected) means reconnect *without* resume.
 */

import { api } from '../api/client';
import { applyDelta, applySnapshot, liveStore, loadSession, machinesStore, sessionStore } from './app';
import type { LiveFrame, WsDelta, WsErrorFrame, WsHello, WsSnapshot } from '../api/types';
import { isSessionSummary } from '../api/types';

const RESUME_KEY = 'cmxweb.ws.resume';
const BACKOFF_MS = [3000, 6000, 12_000, 60_000];

export class LiveClient {
  private ws: WebSocket | null = null;
  private attempt = 0;
  private timer: number | null = null;
  private started = false;
  /** B6: the `online` listener is registered against this so stop() can remove it. */
  private onlineAbort: AbortController | null = null;

  start(): void {
    if (this.started) return;
    this.started = true;
    this.connect();
    // B6: an AbortController, not an anonymous listener. The old one could not be
    // removed, so every start/stop pair in a session stacked another handler that
    // kept calling reconnectNow() on a dead client.
    const abort = new AbortController();
    this.onlineAbort = abort;
    window.addEventListener('online', () => this.reconnectNow(), { signal: abort.signal });
  }

  stop(): void {
    this.started = false;
    this.onlineAbort?.abort();
    this.onlineAbort = null;
    if (this.timer !== null) window.clearTimeout(this.timer);
    this.timer = null;
    this.ws?.close();
    this.ws = null;
  }

  private resumeToken(): string | null {
    try {
      return sessionStorage.getItem(RESUME_KEY);
    } catch {
      return null;
    }
  }

  private connect(): void {
    liveStore.set({ status: this.attempt === 0 ? 'connecting' : 'reconnecting', nextRetryAt: null });
    const resume = this.resumeToken();
    const url = api.wsUrl('live', resume ? { resume } : {});
    const ws = new WebSocket(url);
    this.ws = ws;

    ws.onmessage = (ev) => {
      // B5: a frame from a socket we already replaced is not the truth any more.
      if (this.ws !== ws) return;
      let frame: LiveFrame;
      try {
        frame = JSON.parse(ev.data as string) as LiveFrame;
      } catch {
        return; // not a frame at all — ignore it, don't guess at a shape
      }
      if (frame.v !== 1) return; // §13 protocol version we don't speak
      switch (frame.type) {
        case 'hello': {
          const hello: WsHello = frame;
          this.attempt = 0;
          liveStore.set({ status: 'live', nextRetryAt: null });
          try {
            sessionStorage.setItem(RESUME_KEY, hello.resumeToken);
          } catch {
            /* private-mode phone; resume is a nicety */
          }
          break;
        }
        case 'snapshot': {
          const snap: WsSnapshot = frame;
          // `items` is `{}` in the spec (§13.1): validate before it reaches the store.
          if (snap.resource === 'sessions') applySnapshot(snap.items.filter(isSessionSummary));
          break;
        }
        case 'delta': {
          const d: WsDelta = frame;
          if (d.resource === 'sessions') applyDelta(d.op, d.id, d.item);
          break;
        }
        case 'error': {
          const err: WsErrorFrame = frame;
          if (err.code === 'forbidden') {
            // A read-only-role frame the client cannot recover from alone.
            liveStore.set({ status: 'live', nextRetryAt: null });
          }
          break;
        }
      }
    };

    ws.onclose = (ev) => {
      // B5: only the socket that is still *the* socket may clear it. A close
      // event from a superseded socket used to null the new one and schedule a
      // second reconnect — a flaky network grew one extra live connection per retry.
      if (this.ws !== ws) return;
      this.ws = null;
      if (!this.started) return;
      // 4402 — resume token rejected: drop it and reconnect cold.
      if (ev.code === 4402) {
        try {
          sessionStorage.removeItem(RESUME_KEY);
        } catch {
          /* ditto */
        }
        this.attempt = 0;
      }
      if (ev.code === 4403) return; // role denied on the stream; stay put.
      this.scheduleRetry();
    };
  }

  private scheduleRetry(): void {
    const idx = Math.min(this.attempt, BACKOFF_MS.length - 1);
    const base = BACKOFF_MS[idx];
    // Full jitter on the capped window: the phones on one cafeteria Wi-Fi
    // must not retry in lockstep.
    const delay = base / 2 + Math.random() * (base / 2);
    this.attempt += 1;
    liveStore.set({ status: 'reconnecting', nextRetryAt: Date.now() + delay });
    this.timer = window.setTimeout(() => {
      this.timer = null;
      // Re-fetch once over REST, then resume the stream — the documented
      // order on reconnect (data-flow.md §4.3).
      void (async () => {
        try {
          const page = await api.listSessions();
          applySnapshot(page.items);
        } catch {
          machinesStore.set((prev) => ({ ...prev, status: prev.status === 'ready' ? 'ready' : 'error' }));
        }
        this.connect();
      })();
    }, delay);
  }

  /** Explicit reconnect (e.g. the browser came back online). */
  reconnectNow(): void {
    if (!this.started) return;
    if (this.timer !== null) window.clearTimeout(this.timer);
    this.timer = null;
    this.ws?.close();
    this.ws = null;
    this.attempt = 0;
    this.connect();
  }
}

export const liveClient = new LiveClient();

/** Load the session, then open the live stream — the App entrypoint's order. */
export async function startLive(): Promise<void> {
  if (sessionStore.get().status === 'checking') await loadSession();
  liveClient.start();
}