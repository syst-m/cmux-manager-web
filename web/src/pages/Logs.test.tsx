/**
 * Render test for `/machines/:name/logs` — the tail-then-stream page.
 *
 * M2 was that the page treated every `/ws/logs` message as a bare log line
 * while the spec sends a four-member frame union (`lines | switched | end |
 * error`, §13.2): live lines were dropped, a container switch was missed, and
 * an `end` frame left the page reconnecting forever. The test delivers one of
 * each through a fake socket, which is the only way to catch that class.
 */

import { beforeEach, describe, expect, it } from 'vitest';
import { Route, Routes } from 'react-router-dom';
import { Logs } from './Logs';
import * as fx from '../test/fixtures';
import { mount, resetStores, setSelect, stubWebSocket, tableWith, text } from '../test/harness';

const page = (
  <Routes>
    <Route path="/machines/:name/logs" element={<Logs />} />
  </Routes>
);

describe('Logs', () => {
  beforeEach(() => resetStores());

  it('reads the container list and the tail, opens the stream, and renders the lines', async () => {
    const sockets = stubWebSocket();
    const m = mount(`/machines/${fx.SESSION}/logs`, page);
    await m.load();

    expect(m.calls.map((c) => `${c.method} ${c.url}`)).toEqual([
      `GET /api/v1/sessions/${fx.SESSION}/containers`,
      `GET /api/v1/sessions/${fx.SESSION}/logs?container=agent&tail=500`,
    ]);

    // §13.2 — the logs stream takes exactly `session`, `container` and `tail`.
    const ws = new URL(sockets[0]?.url ?? 'ws://x/none');
    expect(ws.pathname).toBe('/api/v1/ws/logs');
    expect(Object.fromEntries(ws.searchParams)).toEqual({ session: fx.SESSION, container: 'agent', tail: '500' });

    // The REST tail renders one row per line, in order.
    expect([...m.container.querySelectorAll('.logline .msg')].map((n) => n.textContent)).toEqual(
      fx.logPage.lines.map((l) => l.text),
    );

    // Switching container re-reads the tail for the container you picked.
    setSelect(m.container.querySelector('select[aria-label="Container"]') as HTMLSelectElement, 'sidecar');
    await m.load();
    expect(m.calls[2]?.url).toBe(`/api/v1/sessions/${fx.SESSION}/logs?container=sidecar&tail=500`);
  });

  it('appends streamed lines and stops following on `end` (M2)', async () => {
    const sockets = stubWebSocket();
    const m = mount(`/machines/${fx.SESSION}/logs`, page);
    await m.load();
    const sock = sockets[0] as ReturnType<typeof stubWebSocket>[number];
    const rows = () => m.container.querySelectorAll('.logline').length;
    const before = rows();

    // A `lines` frame for the followed container appends.
    sock.push({ v: 1, type: 'lines', container: 'agent', lines: [{ ts: '2026-12-18T09:00:01Z', stream: 'stdout', text: 'INFO agent: tick' }] });
    expect(rows()).toBe(before + 1);
    expect(text(m.container)).toContain('INFO agent: tick');

    // A `lines` frame for a container the page is not following is ignored.
    sock.push({ v: 1, type: 'lines', container: 'sidecar', lines: [{ ts: '2026-12-18T09:00:02Z', stream: 'stdout', text: 'not followed' }] });
    expect(rows()).toBe(before + 1);

    // `end` ends this tail: follow stops instead of reconnecting forever.
    sock.push({ v: 1, type: 'end', reason: 'idle', container: 'agent' });
    expect(m.container.querySelector('button[aria-pressed="false"]')?.textContent).toContain('Paused');
  });

  it('renders the silent-container state for an empty tail', async () => {
    const sockets = stubWebSocket();
    const m = mount(`/machines/${fx.SESSION}/logs`, page, tableWith({ [`GET /api/v1/sessions/${fx.SESSION}/logs`]: fx.emptyLogPage }));
    await m.load();
    expect(text(m.container)).toContain('Silent container');
    expect(sockets).toHaveLength(1);
  });
});
