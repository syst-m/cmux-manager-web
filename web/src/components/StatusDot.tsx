/**
 * StatusDot — the status system of design.md §5: colour AND glyph AND label,
 * so no single channel carries the meaning. The glyph itself lives in the CSS
 * (`.dot-<state> .glyph::after`) so it can never desync from the class.
 */

import type { MachineState } from '../api/types';

export const STATE_LABEL: Record<MachineState, string> = {
  running: 'Running',
  starting: 'Starting',
  needs: 'Needs input',
  idle: 'Idle',
  paused: 'Paused',
  failed: 'Failed',
};

interface Props {
  state: MachineState;
  /** Render the word next to the dot — cards and rows do; tight columns don't. */
  withLabel?: boolean;
}

export function StatusDot({ state, withLabel = true }: Props) {
  return (
    <span className={`dot dot-${state}`} title={STATE_LABEL[state]}>
      <span className="glyph" aria-hidden="true" />
      {withLabel && <span className="txt">{STATE_LABEL[state]}</span>}
    </span>
  );
}