/**
 * LogRow — one line of the log stream. The level glyph is derived from the
 * line text (logLevelOf) and painted as the left rule; long lines clamp to
 * one row and expand on tap. The row renders both the live WebSocket stream
 * and the REST tail, same shape either way.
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
    <div className={`logline lv-${level}${expanded ? ' expanded' : ''}`} onClick={() => setExpanded((e) => !e)}>
      <span className="ts">{clockTime(line.ts)}</span>
      <span className="lv">{LEVEL_LABEL[level]}</span>
      <span className="msg">{line.text}</span>
    </div>
  );
}