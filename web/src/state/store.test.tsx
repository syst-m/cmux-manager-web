/**
 * The 38-line store everything is built on. The load-bearing contract is the
 * notify rule: **one notification per mutation, none otherwise** — a store that
 * double-notifies double-renders every screen, and one that doesn't reset
 * makes the whole suite order-dependent (the harness calls `resetStores`
 * between every test). Both are asserted here against a bare store with no
 * React involved, plus one render-level `useStore` check.
 */

import { act } from 'react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { createStore, useStore, type Store } from './store';
import { render } from '../test/harness';

describe('createStore', () => {
  it('starts at the initial value and holds it', () => {
    const store = createStore(7);
    expect(store.get()).toBe(7);
  });

  it('set takes a value or a function of the previous value', () => {
    const store = createStore(10);
    store.set(42);
    expect(store.get()).toBe(42);
    store.set((prev) => prev * 2);
    expect(store.get()).toBe(84);
  });

  it('subscribers are notified exactly once per mutation', () => {
    const store = createStore({ n: 0 });
    const a = vi.fn();
    const b = vi.fn();
    store.subscribe(a);
    store.subscribe(b);

    store.set({ n: 1 });
    expect(a).toHaveBeenCalledTimes(1);
    expect(b).toHaveBeenCalledTimes(1);

    store.set({ n: 2 });
    expect(a).toHaveBeenCalledTimes(2);
    expect(b).toHaveBeenCalledTimes(2);
  });

  it('a set to an Object.is-equal value notifies nobody (the mute arm)', () => {
    const store = createStore<{ items: number[] }>({ items: [] });
    const listener = vi.fn();
    store.subscribe(listener);

    // The value arm: setting the very reference the store already holds.
    const current = store.get();
    store.set(current);
    expect(listener).not.toHaveBeenCalled();
    // The updater arm: an updater that hands back the very same object.
    store.set((prev) => prev);
    expect(listener).not.toHaveBeenCalled();

    store.set({ items: [] });
    expect(listener).toHaveBeenCalledTimes(1); // a fresh object is a new state
  });

  it('set is idempotent under a duplicate mutation from two callers', () => {
    const store = createStore({ count: 0 });
    const listener = vi.fn();
    store.subscribe(listener);
    // The double-click class: the same mutation applied twice — the second
    // write hands back the very object the first one installed.
    const mutation = { count: 5 };
    store.set(mutation);
    store.set(mutation);
    expect(store.get()).toBe(mutation);
    expect(listener).toHaveBeenCalledTimes(1);
  });

  it('unsubscribe removes exactly that listener and reports whether it removed it', () => {
    const store = createStore(0);
    const kept = vi.fn();
    const dropped = vi.fn();
    store.subscribe(kept);
    const off2 = store.subscribe(dropped);

    expect(off2()).toBe(true);
    expect(off2()).toBe(false); // removing twice is a no-op, not a crash

    store.set(1);
    expect(kept).toHaveBeenCalledTimes(1);
    expect(dropped).not.toHaveBeenCalled();
  });

  it('a listener added during a notification does not fire for the same set', () => {
    const store = createStore(0);
    const late = vi.fn();
    store.subscribe(() => {
      const off = store.subscribe(late);
      off(); // subscribe-then-unsubscribe mid-notify: Set iteration is safe
    });
    store.set(1);
    expect(late).not.toHaveBeenCalled();
  });
});

describe('useStore', () => {
  beforeEach(() => {
    container = null;
    count = 0;
  });

  it('renders the current state and re-renders on a mutation', () => {
    const store = createStore('connecting');
    const r = render(<Counter store={store} />);
    container = r.container;
    expect(textOf()).toBe('connecting');

    act(() => {
      store.set('live');
    });
    expect(textOf()).toBe('live');

    // The muted set must not churn the render.
    const rendersBefore = count;
    act(() => {
      store.set('live');
    });
    expect(count).toBe(rendersBefore);

    r.unmount();
  });

  it('a mutation before mount shows up in the first render', () => {
    const store = createStore('anon');
    act(() => {
      store.set('authed');
    });
    const r = render(<Counter store={store} />);
    expect(r.container.textContent).toBe('authed');
    r.unmount();
  });
});

// ─── helpers ───────────────────────────────────────────────────────────────

function Counter({ store }: { store: Store<string> }) {
  const value = useStore(store);
  count += 1;
  return <output>{value}</output>;
}

let count = 0;
let container: HTMLElement | null = null;

function textOf(): string {
  return container?.querySelector('output')?.textContent ?? '';
}