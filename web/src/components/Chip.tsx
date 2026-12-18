/**
 * Chip — small tabular badge. Severity variants take their tint from the
 * status palette (design.md §6); --fs-xs at weight 500 per the design doc.
 */

import type { ReactNode } from 'react';

export type ChipTone = 'ok' | 'warn' | 'serious' | 'critical';

interface Props {
  tone?: ChipTone;
  children: ReactNode;
  title?: string;
}

export function Chip({ tone, children, title }: Props) {
  return (
    <span className={tone ? `chip chip-${tone}` : 'chip'} title={title}>
      {children}
    </span>
  );
}