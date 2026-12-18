/**
 * StatusDot — the status system of design.md §5: colour AND glyph AND label,
 * so no single channel carries the meaning. The glyph itself lives in the CSS
 * (`.dot-<state> .glyph::after`) so it can never desync from the class.
 *
 * M5: `SessionSummary.state` is a plain string in the spec (the runtimes name
 * their states — `Pending`, `ContainerCreating`, `CrashLoopBackOff`, …), while
 * the design system has a fixed six-state vocabulary plus `unknown`. `uiState()`
 * is the single mapping between them, so a state the API invents tomorrow
 * renders as "Unknown" instead of a dot with no colour and no label.
 */

import type { MachineState } from '../api/types';

export const STATE_LABEL: Record<MachineState, string> = {
  running: 'Running',
  starting: 'Starting',
  needs: 'Needs input',
  idle: 'Idle',
  paused: 'Paused',
  failed: 'Failed',
  unknown: 'Unknown',
};

/** Map a spec `state` string onto the design system's vocabulary. */
export function uiState(state: string): MachineState {
  switch (state) {
    case 'running':
      return 'running';
    case 'starting':
    case 'pending':
    case 'Pending':
    case 'ContainerCreating':
    case 'Initializing':
    case 'ImagePullBackOff':
    case 'ErrImagePull':
      return 'starting';
    case 'needs':
      return 'needs';
    case 'paused':
    case 'Suspended':
      return 'paused';
    case 'idle':
    case 'Succeeded':
    case 'Completed':
    case 'Terminating':
      return 'idle';
    case 'failed':
    case 'Failed':
    case 'Error':
    case 'CrashLoopBackOff':
    case 'Unknown':
      return 'failed';
    default:
      return 'unknown';
  }
}

interface Props {
  /** A spec state string, or the already-mapped design-system state. */
  state: string;
  /** Render the word next to the dot — cards and rows do; tight columns don't. */
  withLabel?: boolean;
}

export function StatusDot({ state, withLabel = true }: Props) {
  const ui = uiState(state);
  return (
    <span className={`dot dot-${ui}`} title={STATE_LABEL[ui]}>
      <span className="glyph" aria-hidden="true" />
      {withLabel && <span className="txt">{STATE_LABEL[ui]}</span>}
    </span>
  );
}
