/**
 * Toasts — the queue region. Three contracts: the region renders **nothing**
 * when empty (an empty fixed overlay would eat clicks meant for the page);
 * every row carries its kind's class and a dismiss button that removes exactly
 * that row; and the store's TTL sweep unmounts rows without any interaction —
 * asserted on fake timers so the boundary is exact, not slept through.
 */

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { Toasts } from './Toasts';
import { dismissToast, toast, toastStore, type Toast } from '../state/app';
import { act } from 'react';
import { click, render, text } from '../test/harness';

beforeEach(() => {
  toastStore.set([]);
});

afterEach(() => {
  vi.useRealTimers();
});

describe('Toasts', () => {
  it('an empty queue renders nothing at all', () => {
    const r = render(<Toasts />);
    expect(r.container.innerHTML).toBe('');
    r.unmount();
  });

  it('the region is a polite live region carrying every row with its kind', () => {
    toast('Lease renewed', 'ok');
    toast('Disk at 90%', 'warn');
    toast('Regen failed', 'error');
    toast('Snapshot taken', 'info' as Toast['kind']);

    const r = render(<Toasts />);
    const region = r.container.querySelector('.toasts') as HTMLElement;
    expect(region.getAttribute('role')).toBe('status');
    expect(region.getAttribute('aria-live')).toBe('polite');

    const rows = [...region.querySelectorAll('.toast')];
    expect(rows).toHaveLength(4);
    expect(rows.map((row) => row.className)).toEqual(['toast toast-ok', 'toast toast-warn', 'toast toast-error', 'toast toast-info']);
    expect(text(region)).toBe('Lease renewed✕Disk at 90%✕Regen failed✕Snapshot taken✕');
    r.unmount();
  });

  it('the dismiss button removes exactly that row', () => {
    toast('first', 'ok');
    toast('second', 'error');
    const [first, second] = toastStore.get();

    const r = render(<Toasts />);
    const rows = [...r.container.querySelectorAll('.toast')];
    click(rows[0]!.querySelector('.toast-x') as HTMLElement);

    const after = toastStore.get();
    expect(after.map((t) => t.msg)).toEqual([second!.msg]);
    expect(text(r.container)).toBe(`${second!.msg}✕`);
    expect(first!.id).not.toBe(after[0]?.id);

    // The store-side dismiss is the same path App's flows use.
    act(() => dismissToast(after[0]!.id));
    expect(toastStore.get()).toHaveLength(0);
    expect(r.container.innerHTML).toBe('');
    r.unmount();
  });

  it('the TTL sweep unmounts rows on the exact 5s boundary', () => {
    vi.useFakeTimers();
    toast('short-lived', 'ok');
    const r = render(<Toasts />);
    expect(r.container.querySelectorAll('.toast')).toHaveLength(1);

    act(() => vi.advanceTimersByTime(4_999));
    expect(r.container.querySelectorAll('.toast')).toHaveLength(1);

    act(() => vi.advanceTimersByTime(1));
    expect(r.container.innerHTML).toBe(''); // the region unmounted itself
    r.unmount();
  });

  it('a custom ttl is honoured by the same render path', () => {
    vi.useFakeTimers();
    toast('brief', 'warn', 100);
    const r = render(<Toasts />);
    act(() => vi.advanceTimersByTime(100));
    expect(r.container.innerHTML).toBe('');
    r.unmount();
  });
});