/**
 * A 60-line external store over useSyncExternalStore. The stack is fixed by
 * plan.md §8 Q6 — React, router, visx, d3-scale — and no state library is in
 * that list, so the client state (session store, machine store, live status,
 * toasts) is hand-rolled on the same primitive Zustand itself sits on.
 */

import { useSyncExternalStore } from 'react';

export interface Store<T> {
  get(): T;
  set(next: T | ((prev: T) => T)): void;
  subscribe(listener: () => void): () => void;
}

export function createStore<T>(initial: T): Store<T> {
  let state = initial;
  const listeners = new Set<() => void>();

  const set: Store<T>['set'] = (next) => {
    const value = typeof next === 'function' ? (next as (prev: T) => T)(state) : next;
    if (Object.is(value, state)) return;
    state = value;
    for (const l of listeners) l();
  };

  return {
    get: () => state,
    set,
    subscribe: (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
  };
}

export function useStore<T>(store: Store<T>): T {
  return useSyncExternalStore(store.subscribe, store.get, store.get);
}