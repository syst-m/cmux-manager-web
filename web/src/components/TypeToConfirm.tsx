/**
 * TypeToConfirm — the destructive-action guard (host-key regenerate, config
 * file replace). The caller types the exact phrase; the input turns green on
 * match and the caller's submit stays disabled until it does.
 */

import { useId } from 'react';

interface Props {
  /** The phrase to type, e.g. "regenerate" or the machine name. */
  word: string;
  value: string;
  onChange: (v: string) => void;
  hint?: string;
}

export function TypeToConfirm({ word, value, onChange, hint }: Props) {
  const id = useId();
  const matched = value.trim() === word;
  return (
    <div className="field">
      <label htmlFor={id} style={matched ? { color: 'var(--status-good)' } : undefined}>
        Type <strong style={{ fontFamily: 'var(--font-mono)' }}>{word}</strong> to confirm
      </label>
      <input
        id={id}
        value={value}
        spellCheck={false}
        autoComplete="off"
        placeholder={word}
        style={matched ? { borderColor: 'var(--status-good)' } : undefined}
        onChange={(e) => onChange(e.target.value)}
      />
      {hint && !matched && <span className="hint">{hint}</span>}
    </div>
  );
}