/**
 * StatusDot — the status system of design.md §5. `state` is a plain string
 * the runtimes invent (`CrashLoopBackOff`, `ErrImagePull`, …), so the test
 * has two jobs: every design-system state renders with its own class, label
 * and title, and `uiState()` maps the spec vocabulary onto it — including an
 * invented state, which must land on `unknown` rather than an unstyled dot.
 */

import { describe, expect, it } from 'vitest';
import { StatusDot, STATE_LABEL, uiState } from './StatusDot';
import { render } from '../test/harness';
import type { MachineState } from '../api/types';

const dot = (container: HTMLElement) => container.querySelector('.dot')!;

describe('StatusDot — the design-system states', () => {
  const states: [MachineState, string][] = [
    ['running', 'Running'],
    ['starting', 'Starting'],
    ['needs', 'Needs input'],
    ['idle', 'Idle'],
    ['paused', 'Paused'],
    ['failed', 'Failed'],
    ['unknown', 'Unknown'],
  ];

  it('every state renders dot-<state> with the label the token system names', () => {
    for (const [state, label] of states) {
      const { container } = render(<StatusDot state={state} />);
      expect(dot(container).className).toBe(`dot dot-${state}`);
      expect(dot(container).getAttribute('title')).toBe(label);
      expect(dot(container).querySelector('.txt')?.textContent).toBe(label);
      expect(dot(container).querySelector('.glyph')?.getAttribute('aria-hidden')).toBe('true');
    }
  });

  it('STATE_LABEL agrees with the rendered label for every state', () => {
    for (const [state, label] of states) {
      expect(STATE_LABEL[state]).toBe(label);
    }
  });

  it('withLabel=false drops the word but keeps the class and title', () => {
    const { container } = render(<StatusDot state="failed" withLabel={false} />);
    expect(dot(container).className).toBe('dot dot-failed');
    expect(dot(container).getAttribute('title')).toBe('Failed');
    expect(dot(container).querySelector('.txt')).toBeNull();
    expect(dot(container).querySelector('.glyph')).toBeTruthy();
  });
});

describe('uiState — the spec-vocabulary mapping', () => {
  it('maps the runtime states onto the six-state vocabulary', () => {
    for (const s of ['starting', 'pending', 'Pending', 'ContainerCreating', 'Initializing', 'ImagePullBackOff', 'ErrImagePull']) {
      expect(uiState(s)).toBe('starting');
    }
    for (const s of ['needs']) expect(uiState(s)).toBe('needs');
    for (const s of ['paused', 'Suspended']) expect(uiState(s)).toBe('paused');
    for (const s of ['idle', 'Succeeded', 'Completed', 'Terminating']) expect(uiState(s)).toBe('idle');
    for (const s of ['failed', 'Failed', 'Error', 'CrashLoopBackOff', 'Unknown']) expect(uiState(s)).toBe('failed');
    expect(uiState('running')).toBe('running');
  });

  it('an invented state lands on unknown, never an unstyled dot', () => {
    expect(uiState('ContainerStalled')).toBe('unknown');
    expect(uiState('')).toBe('unknown');
    const { container } = render(<StatusDot state="ContainerStalled" />);
    expect(dot(container).className).toBe('dot dot-unknown');
    expect(dot(container).querySelector('.txt')?.textContent).toBe('Unknown');
  });

  it('the capitalised spec quirks survive: "Unknown" means Failed, not Unknown', () => {
    // The API names a dead pod "Unknown" (not-pod-ready); the design system's
    // own `unknown` means "a state we have never seen". Both must render.
    expect(uiState('Unknown')).toBe('failed');
    expect(dot(render(<StatusDot state="Unknown" />).container).className).toBe('dot dot-failed');
  });
});