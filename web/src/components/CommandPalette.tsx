/**
 * CommandPalette — ⌘K. Page navigation and machine lookup in one list; the
 * machine half reads the same machinesStore the live stream patches, so the
 * palette never shows a machine the table has lost. Arrow keys + Enter work
 * throughout; on mobile the sheet drops to the bottom (components.css).
 */

import { useEffect, useMemo, useRef, useState, type KeyboardEvent as ReactKeyboardEvent } from 'react';
import { useNavigate } from 'react-router-dom';
import { routes, machineRoutes } from '../routes';
import { useStore } from '../state/store';
import { machinesStore, paletteStore, setPaletteOpen } from '../state/app';
import { STATE_LABEL, uiState } from './StatusDot';

interface Item {
  id: string;
  ico: string;
  label: string;
  hint?: string;
  to: string;
}

export function CommandPalette() {
  const open = useStore(paletteStore);
  const machines = useStore(machinesStore).items;
  const navigate = useNavigate();
  const [query, setQuery] = useState('');
  const [sel, setSel] = useState(0);
  const inputRef = useRef<HTMLInputElement>(null);
  const listRef = useRef<HTMLDivElement>(null);

  const items: Item[] = useMemo(() => {
    const pages: Item[] = routes.map((r) => ({
      id: `p:${r.path}`,
      ico: r.ico ?? '·',
      label: r.title,
      hint: 'Go',
      to: r.path,
    }));
    const ms: Item[] = machines.map((m) => ({
      id: `m:${m.id}`,
      ico: '▣',
      label: m.id,
      hint: STATE_LABEL[uiState(m.state)],
      to: machineRoutes.detail(m.id),
    }));
    const q = query.trim().toLowerCase();
    const all = [...ms, ...pages];
    return q ? all.filter((i) => i.label.toLowerCase().includes(q)) : all;
  }, [query, machines]);

  useEffect(() => {
    if (open) {
      setQuery('');
      setSel(0);
      inputRef.current?.focus();
    }
  }, [open]);

  useEffect(() => {
    setSel(0);
  }, [query]);

  if (!open) return null;

  const go = (item: Item) => {
    setPaletteOpen(false);
    navigate(item.to);
  };

  const onKeyDown = (ev: ReactKeyboardEvent) => {
    if (ev.key === 'ArrowDown') {
      ev.preventDefault();
      setSel((s) => Math.min(s + 1, items.length - 1));
    } else if (ev.key === 'ArrowUp') {
      ev.preventDefault();
      setSel((s) => Math.max(s - 1, 0));
    } else if (ev.key === 'Enter') {
      ev.preventDefault();
      const item = items[sel];
      if (item) go(item);
    } else if (ev.key === 'Escape') {
      ev.preventDefault();
      setPaletteOpen(false);
    }
  };

  return (
    <div className="palette-scrim" onClick={() => setPaletteOpen(false)} aria-hidden="true">
      <div
        className="palette"
        role="dialog"
        aria-modal="true"
        aria-label="Command palette"
        onClick={(ev) => ev.stopPropagation()}
      >
        <input
          ref={inputRef}
          value={query}
          placeholder="Search machines and pages…"
          aria-label="Search machines and pages"
          onChange={(ev) => setQuery(ev.target.value)}
          onKeyDown={onKeyDown}
        />
        <div className="palette-list" role="listbox" ref={listRef}>
          {items.length === 0 && (
            <div className="palette-item" style={{ cursor: 'default' }}>
              <span className="hint">No matches — the machine may still be starting.</span>
            </div>
          )}
          {items.map((item, i) => (
            <button
              key={item.id}
              role="option"
              aria-selected={i === sel}
              className="palette-item"
              onMouseEnter={() => setSel(i)}
              onClick={() => go(item)}
            >
              <span className="ico" aria-hidden="true">
                {item.ico}
              </span>
              <span>{item.label}</span>
              {item.hint && <span className="hint">{item.hint}</span>}
            </button>
          ))}
        </div>
      </div>
    </div>
  );
}