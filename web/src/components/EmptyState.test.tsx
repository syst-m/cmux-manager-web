/**
 * EmptyState / ErrorPanel / DegradedPanel — the three ways a panel fails to
 * show content. Each names its actual next step: the empty state is never a
 * bare icon, the error panel shows the message *and* the code the client's
 * errorName() derives (message, code, or 'unknown error' depending on what
 * threw), and the degraded panel says *why* the numbers are stale — including
 * the relative age, which is relTime(checkedAt), not the raw timestamp.
 */

import { describe, expect, it, vi } from 'vitest';
import { DegradedPanel, EmptyState, ErrorPanel } from './EmptyState';
import { ApiError } from '../api/client';
import { click, render, text } from '../test/harness';

describe('EmptyState', () => {
  it('glyph, title and the named next step', () => {
    const { container } = render(
      <EmptyState glyph="◇" title="No machines yet">
        Roll out the first session to populate the dashboard.
      </EmptyState>,
    );
    expect(container.querySelector('.empty')).toBeTruthy();
    expect(container.querySelector('.glyph')?.textContent).toBe('◇');
    expect(container.querySelector('.glyph')?.getAttribute('aria-hidden')).toBe('true');
    expect(container.querySelector('h3')?.textContent).toBe('No machines yet');
    expect(container.querySelector('p')?.textContent).toBe('Roll out the first session to populate the dashboard.');
  });
});

describe('ErrorPanel', () => {
  it('an ApiError shows its message and the code errorName derives from it', () => {
    const err = new ApiError(
      { code: 'forbidden', message: 'insufficient role for config write', requestId: 'req_1', details: { requiredRole: 'admin' } },
      403,
    );
    const { container } = render(<ErrorPanel err={err} />);
    expect(container.querySelector('.error-panel')?.getAttribute('role')).toBe('alert');
    expect(container.querySelector('.error-panel')!.firstChild?.textContent).toBe('insufficient role for config write');
    expect(container.querySelector('.code')?.textContent).toBe('forbidden — requires admin');
  });

  it('a plain Error still names itself instead of rendering an empty panel', () => {
    const { container } = render(<ErrorPanel err={new Error('socket dropped')} />);
    expect(container.querySelector('.error-panel')!.firstChild?.textContent).toBe('socket dropped');
    // errorName falls back to the message for non-ApiErrors — no blank code.
    expect(container.querySelector('.code')?.textContent).toBe('socket dropped');
  });

  it('a non-Error throw stringifies rather than vanishing', () => {
    const { container } = render(<ErrorPanel err={'gateway said no'} />);
    expect(container.querySelector('.error-panel')!.firstChild?.textContent).toBe('gateway said no');
    expect(container.querySelector('.code')?.textContent).toBe('unknown error');
  });

  it('Retry appears only when the page can actually retry', () => {
    const bare = render(<ErrorPanel err={new Error('x')} />);
    expect(bare.container.querySelector('button')).toBeNull();

    const onRetry = vi.fn();
    const withRetry = render(<ErrorPanel err={new Error('x')} onRetry={onRetry} />);
    const button = withRetry.container.querySelector('button')!;
    expect(button.textContent).toBe('Retry');
    click(button);
    expect(onRetry).toHaveBeenCalledTimes(1);
  });
});

describe('DegradedPanel', () => {
  it('names the reason and the age of the last good read', () => {
    const checkedAt = new Date(Date.now() - 2 * 3_600_000 - 5_000).toISOString();
    const { container } = render(<DegradedPanel reason="the proxy timed out" checkedAt={checkedAt} />);
    const panel = container.querySelector<HTMLElement>('.degraded-panel')!;
    expect(panel.getAttribute('role')).toBe('status');
    expect(text(panel)).toBe(
      'Metrics proxy degraded: the proxy timed out — last good read 2h ago. Values below may be stale.',
    );
  });

  it('an invalid checkedAt degrades to the em dash, not Invalid Date', () => {
    const { container } = render(<DegradedPanel reason="unknown" checkedAt="" />);
    expect(text(container)).toContain('last good read —');
  });
});