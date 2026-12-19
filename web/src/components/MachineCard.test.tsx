/**
 * MachineCard — the fleet card. Every chip on it is derived, and every derived
 * chip has one classic bug behind it: the singular/plural restart count, the
 * vCPU figure (`2` renders as `2 vCPU`, `500m` as `500m vCPU` — not `0.5`),
 * the paused recess keyed on uiState ('Suspended' maps to paused), the drift
 * badge that appears only when the live object drifted, and the open chip that
 * appears only when the connect info carries an ssh target.
 */

import { describe, expect, it } from 'vitest';
import type { SessionSummary } from '../api/types';
import { MachineCard } from './MachineCard';
import { renderAt, text } from '../test/harness';

const startedAnHourAgo = () => new Date(Date.now() - 3_600_000).toISOString();

function m(patch: Partial<SessionSummary> = {}): SessionSummary {
  return {
    id: 'web-1',
    runtime: 'cmux',
    state: 'running',
    ready: true,
    restarts: 0,
    drift: false,
    startedAt: startedAnHourAgo(),
    ...patch,
  };
}

const card = (machine: SessionSummary) => renderAt('/x', <MachineCard m={machine} />);

describe('MachineCard', () => {
  it('the name links to the encoded detail route', () => {
    const r = card(m({ id: 'cmux dev 0' }));
    const link = r.container.querySelector('a.name') as HTMLAnchorElement;
    expect(link.getAttribute('href')).toBe('/machines/cmux%20dev%200');
    expect(link.textContent).toBe('cmux dev 0');
    r.unmount();
  });

  it('the meta line carries runtime, node, restarts and the age', () => {
    const r = card(m({ node: 'node-7', restarts: 1 }));
    expect(text(r.container.querySelector('.mcard-meta') as HTMLElement)).toBe(`cmux·node-7·1 restart·1h ago`);
    r.unmount();
  });

  it('the restart count is singular, plural, or absent', () => {
    const one = card(m({ restarts: 1 }));
    expect(text(one.container.querySelector('.mcard-meta') as HTMLElement)).toContain('1 restart·');
    one.unmount();

    const many = card(m({ restarts: 7 }));
    expect(text(many.container.querySelector('.mcard-meta') as HTMLElement)).toContain('7 restarts·');
    many.unmount();

    const none = card(m({ restarts: 0 }));
    expect(text(none.container.querySelector('.mcard-meta') as HTMLElement)).not.toContain('restart');
    none.unmount();
  });

  it('a missing node reads as an em dash, not the word null', () => {
    const r = card(m({ node: null }));
    expect(text(r.container.querySelector('.mcard-meta') as HTMLElement)).toContain('cmux·—·');
    r.unmount();
  });

  it('the paused recess keys on uiState — Suspended is paused', () => {
    const paused = card(m({ state: 'Suspended' }));
    expect(paused.container.querySelector('article')?.className).toContain('is-paused');
    paused.unmount();

    const running = card(m({ state: 'running' }));
    expect(running.container.querySelector('article')?.className).not.toContain('is-paused');
    running.unmount();
  });

  it('the drift chip appears only when the live object drifted', () => {
    const drifted = card(m({ drift: true }));
    expect(drifted.container.querySelector('.chip-serious')?.textContent).toBe('drift');
    drifted.unmount();

    const clean = card(m({ drift: false }));
    expect(clean.container.querySelector('.chip-serious')).toBeNull();
    clean.unmount();
  });

  it('the vCPU chip renders cores and milli-cores the way an operator reads them', () => {
    const whole = card(m({ resources: { requests: { cpu: '2' } } }));
    expect(text(whole.container)).toContain('2 vCPU');
    whole.unmount();

    const half = card(m({ resources: { requests: { cpu: '500m' } } }));
    expect(text(half.container)).toContain('500m vCPU'); // 0.5 cores must not round to 1
    half.unmount();
  });

  it('the resource rows report the request and the Gi limit; missing quantities are dashes', () => {
    const full = card(m({ resources: { requests: { cpu: '2', memory: '4Gi' }, limits: { cpu: '4', memory: '16Gi' } } }));
    expect(text(full.container)).toContain('2 req');
    expect(text(full.container)).toContain('16Gi limit');
    full.unmount();

    const bare = card(m());
    expect(text(bare.container)).toContain('— req');
    expect(text(bare.container)).toContain('0Gi limit'); // gib of nothing is 0
    bare.unmount();
  });

  it('the open chip links to the terminal only when ssh exists', () => {
    const openable = card(m({ connect: { ssh: 'cmux@10.0.0.1:22' } }));
    const link = openable.container.querySelector('a.chip') as HTMLAnchorElement;
    expect(link?.textContent).toBe('⇥ open');
    expect(link?.getAttribute('href')).toBe('/machines/web-1/terminal');
    openable.unmount();

    const sealed = card(m({ connect: { ssh: null } }));
    expect(text(sealed.container.querySelector('.mcard-foot') as HTMLElement)).not.toContain('open');
    sealed.unmount();
  });
});