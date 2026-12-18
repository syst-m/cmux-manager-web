/**
 * ErrorBoundary — M5's white-screen fix. A boundary that swallows without
 * showing anything is indistinguishable from a blank page, so the tests pin
 * all three promises: a throwing child is *caught* (the fallback renders,
 * the message the child threw appears in `.code`), the *shell around it
 * survives* the subtree that died, and *both reset paths* work — the "Try
 * again" button clears the error, and a changed `resetKey` remounts the
 * subtree (the route-change path the shell relies on).
 */

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ReactNode } from 'react';
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { ErrorBoundary } from './ErrorBoundary';
import { click, render, text } from '../test/harness';

/** A child that throws while `fail` is set — the flag lets tests heal it. */
let fail = true;
function Bomb({ message = 'render blew up' }: { message?: string }): ReactNode {
  if (fail) throw new Error(message);
  return <b>healthy panel</b>;
}

const containers: HTMLElement[] = [];
const roots: Root[] = [];

/** The resetKey tests need to re-render the boundary with new props, so they
 *  hold the root open the way the harness's `render` does internally. */
function mountOpen(el: (resetKey: string) => ReactNode): { container: HTMLElement; rerender: (resetKey: string) => void } {
  const container = document.createElement('div');
  document.body.appendChild(container);
  containers.push(container);
  const root = createRoot(container);
  roots.push(root);
  return {
    container,
    rerender: (resetKey: string) => act(() => root.render(el(resetKey))),
  };
}

beforeEach(() => {
  fail = true;
  // componentDidCatch logs to console.error by design — keep it out of the
  // report and assert it happened instead.
  vi.spyOn(console, 'error').mockImplementation(() => {});
});

afterEach(() => {
  for (const root of roots.splice(0)) act(() => root.unmount());
  for (const c of containers.splice(0)) c.remove();
  vi.restoreAllMocks();
});

describe('ErrorBoundary — catching', () => {
  it('a throwing child is caught and the fallback names the error', () => {
    const { container } = render(<ErrorBoundary><Bomb /></ErrorBoundary>);
    expect(container.querySelector('.error-panel')?.getAttribute('role')).toBe('alert');
    expect(container.querySelector('.error-panel')!.firstChild?.textContent).toBe('This panel failed to render.');
    expect(container.querySelector('.code')?.textContent).toBe('render blew up');
    expect(text(container)).not.toBe(''); // not a blank page
  });

  it('the console keeps the stack the UI abbreviates', () => {
    render(<ErrorBoundary><Bomb message="kaboom" /></ErrorBoundary>);
    const logged = (console.error as ReturnType<typeof vi.fn>).mock.calls.map((c) => c[0]);
    expect(logged).toContain('[cmxweb] render error:');
    // React may hand componentDidCatch the original Error or its dev-mode
    // wrapper — the message survives either as the string form.
    expect(
      (console.error as ReturnType<typeof vi.fn>).mock.calls.some((call) =>
        call.some((a) => typeof a === 'object' && a !== null && String(a).includes('kaboom')),
      ),
    ).toBe(true);
  });

  it('the shell around the boundary survives the dead subtree', () => {
    const container = document.createElement('div');
    document.body.appendChild(container);
    containers.push(container);
    const root = createRoot(container);
    roots.push(root);
    act(() =>
      root.render(
        <div>
          <header>app shell</header>
          <ErrorBoundary><Bomb /></ErrorBoundary>
          <footer>live socket still here</footer>
        </div>,
      ),
    );
    expect(container.querySelector('header')?.textContent).toBe('app shell');
    expect(container.querySelector('footer')?.textContent).toBe('live socket still here');
    expect(container.querySelector('.error-panel')).toBeTruthy();
  });

  it('a healthy child renders untouched', () => {
    fail = false;
    const { container } = render(
      <ErrorBoundary><Bomb /></ErrorBoundary>,
    );
    expect(container.querySelector('b')?.textContent).toBe('healthy panel');
    expect(container.querySelector('.error-panel')).toBeNull();
  });
});

describe('ErrorBoundary — resetting', () => {
  it('"Try again" re-renders the subtree: healed, it stays healthy', () => {
    const { container } = render(<ErrorBoundary><Bomb /></ErrorBoundary>);
    expect(container.querySelector('.error-panel')).toBeTruthy();
    fail = false; // the page reloads, the bug is fixed
    click(container.querySelector('.error-panel button')!);
    expect(container.querySelector('b')?.textContent).toBe('healthy panel');
    expect(container.querySelector('.error-panel')).toBeNull();
  });

  it('"Try again" against a still-broken child retries — it rethrows into the panel again', () => {
    const { container } = render(<ErrorBoundary><Bomb /></ErrorBoundary>);
    click(container.querySelector('.error-panel button')!); // still failing
    // The retry genuinely re-rendered the subtree; the throw was caught again.
    expect(container.querySelector('.error-panel')?.firstChild?.textContent).toBe('This panel failed to render.');
  });

  it('a changed resetKey clears the error without a click', () => {
    const { container, rerender } = mountOpen((key) => (
      <ErrorBoundary resetKey={key}>
        <PanelFor key={key} which={key} />
      </ErrorBoundary>
    ));
    rerender('a');
    expect(container.querySelector('.error-panel')).toBeTruthy(); // key 'a' throws
    rerender('b');
    expect(container.querySelector('.error-panel')).toBeNull();
    expect(container.querySelector('b')?.textContent).toBe('healthy panel');
  });

  it('a changed resetKey with no error is a no-op', () => {
    fail = false;
    const { container, rerender } = mountOpen((key) => (
      <ErrorBoundary resetKey={key}>
        <b>panel {key}</b>
      </ErrorBoundary>
    ));
    rerender('a');
    rerender('b');
    expect(container.querySelector('b')?.textContent).toBe('panel b');
    expect(container.querySelector('.error-panel')).toBeNull();
  });
});

/** Throws only when mounted as panel 'a' — used by the resetKey test. */
function PanelFor({ which }: { which: string }): ReactNode {
  if (which === 'a') throw new Error('panel a crashed');
  return <b>healthy panel</b>;
}