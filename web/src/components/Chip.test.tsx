/**
 * Chip — the small tabular badge. The severity variants take their tint from
 * the status palette via `chip-<tone>`; every tone in the enum must render
 * with exactly that class, an untinted chip must be the bare `chip` (not
 * `chip chip-undefined`), and `title` must survive onto the element.
 */

import { describe, expect, it } from 'vitest';
import { Chip, type ChipTone } from './Chip';
import { render } from '../test/harness';

describe('Chip', () => {
  it('the bare chip is <span class="chip"> around its children', () => {
    const { container } = render(<Chip>draft</Chip>);
    const chip = container.querySelector('span')!;
    expect(chip.tagName).toBe('SPAN');
    expect(chip.className).toBe('chip');
    expect(chip.textContent).toBe('draft');
  });

  it('every tone renders chip-<tone> — the class the palette keys its tint on', () => {
    const tones: ChipTone[] = ['ok', 'warn', 'serious', 'critical'];
    for (const tone of tones) {
      const { container } = render(<Chip tone={tone}>{tone}</Chip>);
      const chip = container.querySelector('span')!;
      expect(chip.className).toBe(`chip chip-${tone}`);
      expect(chip.textContent).toBe(tone);
    }
  });

  it('the title attribute lands on the chip', () => {
    const { container } = render(
      <Chip tone="critical" title="3 sessions in crashloop">
        3
      </Chip>,
    );
    expect(container.querySelector('span')?.getAttribute('title')).toBe('3 sessions in crashloop');
  });

  it('no title means no title attribute, not the string "undefined"', () => {
    const { container } = render(<Chip tone="ok">12</Chip>);
    expect(container.querySelector('span')?.hasAttribute('title')).toBe(false);
  });
});