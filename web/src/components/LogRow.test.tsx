/**
 * LogRow — one line of the log stream. The level glyph is derived from the
 * line text (logLevelOf), so the row's class and label are data: an "err"
 * row painted as `·` is a silent misattribution. Each level is asserted
 * through a line whose text demands it, the timestamp comes through
 * clockTime, and the tap-to-expand toggle is the row's one interaction.
 *
 * The third field, `stream`, is carried as a `data-stream` attribute (WP72,
 * F49/F50): asserted per value — `stdout`, `stderr`, and the empty string the
 * DTO answers for a line the prefix cut cannot read — and asserted *not* to
 * feed the glyph, since provenance and severity are different axes.
 */

import { describe, expect, it } from 'vitest';
import { LogRow } from './LogRow';
import { click, render, text } from '../test/harness';
import type { LogLine } from '../api/types';

const line = (text: string, stream: LogLine['stream'] = 'stdout'): LogLine => ({
  ts: '2026-12-18T14:02:00Z',
  stream,
  text,
});

const row = (container: HTMLElement) => container.querySelector('.logline')!;

describe('LogRow', () => {
  it('presents the line: timestamp, level glyph and message', () => {
    const { container } = render(<LogRow line={line('container started serving traffic')} />);
    // clockTime is en-GB local; whatever the host zone, the ts span carries a
    // real 24h clock, not the raw RFC 3339 string.
    expect(row(container).querySelector('.ts')?.textContent).toMatch(/^\d{2}:\d{2}$/);
    expect(row(container).querySelector('.msg')?.textContent).toBe('container started serving traffic');
  });

  it('paints each level the text demands: ok / warn / error / info', () => {
    const cases: [string, string, string][] = [
      ['agent started', 'lv-ok', 'ok'],
      ['upstream warning: degraded', 'lv-warn', 'warn'],
      ['panic: runtime error', 'lv-error', 'err'],
      ['received 4096 bytes', 'lv-info', '·'],
    ];
    for (const [body, cls, label] of cases) {
      const { container } = render(<LogRow line={line(body)} />);
      expect(row(container).className).toContain(cls);
      expect(row(container).querySelector('.lv')?.textContent).toBe(label);
    }
  });

  it('the level precedence holds: error beats warn, warn beats ok', () => {
    // logLevelOf checks error first — a line containing both must not be
    // painted warn by the weaker word.
    const { container } = render(<LogRow line={line('warning then the worker failed')} />);
    expect(row(container).className).toContain('lv-error');
    expect(row(container).querySelector('.lv')?.textContent).toBe('err');
  });

  it('the left rule survives the stream: stdout and stderr rows render the same shape', () => {
    const a = render(<LogRow line={line('listener ready', 'stdout')} />);
    const b = render(<LogRow line={line('listener ready', 'stderr')} />);
    // Same painting — the attribute is not painted — and the one thing the two
    // rows do differ in is the field the attribute carries (F49).
    expect(text(a.container)).toBe(text(b.container));
    expect(row(a.container).className).toBe(row(b.container).className);
    expect(row(a.container).getAttribute('data-stream')).toBe('stdout');
    expect(row(b.container).getAttribute('data-stream')).toBe('stderr');
  });

  it('the row carries the line\'s own stream, and the empty one is not defaulted away', () => {
    // F50's third value: `dto.LogLine` answers `stream: ""` for a line the
    // prefix cut cannot read. `getAttribute` must return the empty string —
    // present and empty — not `null` (attribute dropped) and not `"stdout"`
    // (a guess standing in for the missing label, which is what the streaming
    // parser answered until WP66). A row that hard-codes `"stdout"` fails here
    // and on every other stream it is handed.
    expect(row(render(<LogRow line={line('heartbeat seq=0', '')} />).container).getAttribute('data-stream')).toBe('');
    expect(row(render(<LogRow line={line('heartbeat seq=1')} />).container).getAttribute('data-stream')).toBe('stdout');
    expect(row(render(<LogRow line={line('bad packet length', 'stderr')} />).container).getAttribute('data-stream')).toBe(
      'stderr',
    );
    // The attribute is on the row itself, where the level's `lv-*` class is.
    expect(row(render(<LogRow line={line('heartbeat seq=2', 'stderr')} />).container).hasAttribute('data-stream')).toBe(true);
  });

  it('the stream does not feed the level glyph: provenance stays out of severity', () => {
    // logLevelOf reads the text and nothing else. An unlabelled line that says
    // "warning" still paints warn, and an unlabelled one that says "panic:"
    // still paints err — folding `stream` into the glyph would make the left
    // rule mean two things at once (F49's third option, argued away here).
    for (const [body, cls, label] of [
      ['WARN heartbeat missed, link degraded', 'lv-warn', 'warn'],
      ['panic: runtime error', 'lv-error', 'err'],
    ] as [string, string, string][]) {
      const { container } = render(<LogRow line={line(body, '')} />);
      expect(row(container).className).toContain(cls);
      expect(row(container).querySelector('.lv')?.textContent).toBe(label);
      expect(row(container).getAttribute('data-stream')).toBe('');
    }
  });

  it('tapping expands the row, and tapping again collapses it', () => {
    const long = 'x'.repeat(400);
    const { container } = render(<LogRow line={line(long)} />);
    expect(row(container).className).toBe('logline lv-info');
    click(row(container));
    expect(row(container).classList.contains('expanded')).toBe(true);
    expect(row(container).className).toBe('logline lv-info expanded');
    click(row(container));
    expect(row(container).classList.contains('expanded')).toBe(false);
  });

  it('an unparseable timestamp renders the em-dash clock, not Invalid Date', () => {
    const { container } = render(<LogRow line={{ ts: 'not-a-time', stream: 'stdout', text: 'orphan line' }} />);
    expect(row(container).querySelector('.ts')?.textContent).toBe('—:—');
  });
});