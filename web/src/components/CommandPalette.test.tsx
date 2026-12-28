/**
 * CommandPalette — ⌘K. The contract that matters: it reads the same machinesStore
 * the live stream patches (so a machine the table has lost cannot appear here),
 * the page half is exactly the route table, keyboard navigation works end to
 * end (arrows move aria-selected, Enter navigates, Escape closes), and a closed
 * palette renders *nothing* — not a hidden sheet eating pointer events.
 *
 * Navigation is asserted through a probe that renders the current location, so
 * Enter and clicks are checked by where the router landed, not by vibes.
 */

import { describe, expect, it } from 'vitest';
import { act } from 'react';
import { useLocation } from 'react-router-dom';
import { CommandPalette } from './CommandPalette';
import { routes } from '../routes';
import { paletteStore, setPaletteOpen } from '../state/app';
import * as fx from '../test/fixtures';
import { click, renderAt, seedMachines, setValue, text } from '../test/harness';

function Probe() {
  const location = useLocation();
  return <output data-loc={location.pathname} />;
}

function palette() {
  const r = renderAt('/overview', (
    <>
      <Probe />
      <CommandPalette />
    </>
  ));
  const probe = r.container.querySelector('output') as HTMLElement;
  return {
    ...r,
    loc: () => probe.getAttribute('data-loc'),
    dialog: () => r.container.querySelector('.palette') as HTMLElement | null,
    input: () => r.container.querySelector('.palette input') as HTMLInputElement,
    options: () => [...r.container.querySelectorAll('[role="option"]')] as HTMLElement[],
  };
}

/** A real keydown on the palette input, flushed inside `act` like the harness clicks. */
const press = (input: HTMLInputElement, k: string): void => {
  act(() => {
    input.dispatchEvent(new KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true }));
  });
};

describe('CommandPalette', () => {
  function withMachines() {
    seedMachines([fx.sessionSummary, fx.sessionNeeds]);
    act(() => setPaletteOpen(true));
  }

  it('closed, it renders nothing', () => {
    seedMachines([fx.sessionSummary]);
    act(() => setPaletteOpen(false));
    const p = palette();
    expect(p.container.querySelector('.palette')).toBeNull();
    expect(p.container.innerHTML).toContain('data-loc'); // the probe alone
    p.unmount();
  });

  it('open, it takes focus and lists the machines above the pages', () => {
    withMachines();
    const p = palette();
    const dialog = p.dialog();
    expect(dialog?.getAttribute('role')).toBe('dialog');
    expect(dialog?.getAttribute('aria-modal')).toBe('true');
    expect(document.activeElement).toBe(p.input());

    const labels = p.options().map((o) => o.textContent ?? '');
    expect(labels[0]).toContain(fx.SESSION); // machines first…
    expect(labels[1]).toContain('orca-dev-3');
    expect(labels.some((l) => l.includes('Overview'))).toBe(true);
    expect(labels.some((l) => l.includes('Config & Keys'))).toBe(true);
    expect(p.options()).toHaveLength(2 + routes.length); // 2 seeded machines + every page
    p.unmount();
  });

  it('the query filters machines and pages together; a miss says so', () => {
    withMachines();
    const p = palette();

    setValue(p.input(), 'orca');
    expect(p.options()).toHaveLength(1);
    expect(p.options()[0]?.textContent).toContain('orca-dev-3');
    expect(p.options()[0]?.textContent).toMatch(/Needs/i); // the uiState hint ('Needs input')

    setValue(p.input(), 'att');
    expect(p.options()).toHaveLength(1);
    expect(p.options()[0]?.textContent).toContain('Attention');

    setValue(p.input(), 'zzz');
    expect(p.options()).toHaveLength(0); // the miss row carries no role="option"
    expect(text(p.container)).toContain('No matches — the machine may still be starting.');
    p.unmount();
  });

  it('arrow keys move the selection and clamp at both ends', () => {
    withMachines();
    const p = palette();

    press(p.input(), 'ArrowDown');
    press(p.input(), 'ArrowDown');
    // 2 seeded machines + 8 pages (wp-users-rbac added /users): the third
    // option is selected after two ArrowDowns, the rest unselected.
    expect(p.options().map((o) => o.getAttribute('aria-selected'))).toEqual([
      'false', 'false', 'true', 'false', 'false', 'false', 'false', 'false', 'false', 'false',
    ]);

    press(p.input(), 'ArrowUp');
    expect(p.options()[1]?.getAttribute('aria-selected')).toBe('true');

    // Clamping: nine ArrowUps cannot go past the first option.
    for (let i = 0; i < 12; i++) press(p.input(), 'ArrowUp');
    expect(p.options()[0]?.getAttribute('aria-selected')).toBe('true');
    p.unmount();
  });

  it('Enter navigates to the selected item and closes the palette', () => {
    withMachines();
    const p = palette();
    press(p.input(), 'Enter'); // the first item is the machine fx.SESSION
    expect(p.loc()).toBe(`/machines/${fx.SESSION}`);
    expect(p.dialog()).toBeNull();
    expect(paletteStore.get()).toBe(false);
    p.unmount();
  });

  it('clicking a machine option navigates to its encoded detail route', () => {
    withMachines();
    const p = palette();
    setValue(p.input(), 'orca');
    click(p.options()[0]!);
    expect(p.loc()).toBe('/machines/orca-dev-3');
    p.unmount();
  });

  it('Escape closes it', () => {
    withMachines();
    const p = palette();
    press(p.input(), 'Escape');
    expect(p.dialog()).toBeNull();
    expect(paletteStore.get()).toBe(false);
    p.unmount();
  });

  it('the scrim closes it — a click inside the sheet does not', () => {
    withMachines();
    const p = palette();
    click(p.container.querySelector('.palette-scrim') as HTMLElement);
    expect(p.dialog()).toBeNull();

    act(() => setPaletteOpen(true));
    click(p.dialog() as HTMLElement); // stopPropagation: the sheet itself must not dismiss
    expect(p.dialog()).toBeTruthy();
    p.unmount();
  });

  it('re-opening resets the query and the selection', () => {
    withMachines();
    const p = palette();
    setValue(p.input(), 'orca');
    press(p.input(), 'ArrowDown');
    act(() => setPaletteOpen(false));
    act(() => setPaletteOpen(true));
    expect(p.input().value).toBe('');
    expect(p.options()[0]?.getAttribute('aria-selected')).toBe('true');
    expect(text(p.container)).toContain(text(p.options()[0]!));
    p.unmount();
  });
});