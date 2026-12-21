/**
 * LogRow — one line of the log stream. The level glyph is derived from the
 * line text (logLevelOf) and painted as the left rule; long lines clamp to
 * one row and expand on tap. The row renders both the live WebSocket stream
 * and the REST tail, same shape either way.
 *
 * The third field, `stream`, is carried on the row as a `data-stream`
 * attribute rather than painted as a label (WP72, F49). The row is a three-
 * column grid — ts, level, message — and that is its spec in design.md's
 * component table; a visible `stdout` / `stderr` cell would be a fourth column
 * and an amendment to that spec, spent on the case where nearly every row says
 * the same thing. The level already travels as a hook the CSS keys on (`lv-*`,
 * the class the left rule's colour is selected by), the row's own state as one
 * (`expanded`), and this codebase carries field identity the same way on the
 * stacked tables — `data-k`, read by `content: attr(data-k)`. `data-stream` is
 * the field the row would otherwise drop, sitting where the level's hook sits;
 * a future rule can paint it with `[data-stream="stderr"]` without any markup
 * change, which is the argument for the attribute over either alternative.
 *
 * The value is `line.stream` verbatim, including `''`: the DTO declares the
 * field with no `omitempty`, so an unparseable line answers the empty string
 * (F50 — the union in types.ts admits it, and the DOM says so rather than
 * defaulting to "stdout" and guessing). The level glyph does **not** consult
 * it: severity comes from the text and provenance from the field, and folding
 * one into the other would make the left rule mean two things.
 */

import { useState } from 'react';
import type { LogLine } from '../api/types';
import { clockTime } from '../lib/format';
import { logLevelOf } from '../lib/format';

const LEVEL_LABEL: Record<'ok' | 'warn' | 'error' | 'info', string> = {
  ok: 'ok',
  warn: 'warn',
  error: 'err',
  info: '·',
};

export function LogRow({ line }: { line: LogLine }) {
  const [expanded, setExpanded] = useState(false);
  const level = logLevelOf(line.text);
  return (
    <div
      className={`logline lv-${level}${expanded ? ' expanded' : ''}`}
      data-stream={line.stream}
      onClick={() => setExpanded((e) => !e)}
    >
      <span className="ts">{clockTime(line.ts)}</span>
      <span className="lv">{LEVEL_LABEL[level]}</span>
      <span className="msg">{line.text}</span>
    </div>
  );
}