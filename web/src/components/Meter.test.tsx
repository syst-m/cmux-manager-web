/**
 * Meter / MeterRow — the resource bars of the machine detail page. The bar
 * that matters most is the honest one: a Meter rendering 100% for a 12% input
 * still "renders fine" and lies, which is the failure mode a dashboard can
 * have. So the width the `<i>` fill gets is asserted against the fraction it
 * was given, the tone ladder (ok <70 ≤ warn <90 ≤ crit) is pinned at its
 * boundaries, and the clamp is exercised from both ends. `tone` must pin the
 * palette without touching the geometry.
 */

import { describe, expect, it } from 'vitest';
import { Meter, MeterRow, type MeterTone } from './Meter';
import { render } from '../test/harness';

const meterEl = (container: HTMLElement) => container.querySelector('[role="meter"]')!;
const fillEl = (container: HTMLElement) => meterEl(container).querySelector('i')!;

describe('Meter', () => {
  it('the fill width is the fraction it was given, not a constant', () => {
    // Binary-exact fractions so the assertion can be exact: 0.125 → 12.5%.
    expect(parseFloat(fillEl(render(<Meter value={0.125} />).container).style.width)).toBe(12.5);
    expect(parseFloat(fillEl(render(<Meter value={0.5} />).container).style.width)).toBe(50);
    expect(parseFloat(fillEl(render(<Meter value={0.875} />).container).style.width)).toBe(87.5);
  });

  it('an imprecise fraction keeps its precision in the width', () => {
    // 12.34% must not be rounded to the aria value's precision in the fill.
    const { container } = render(<Meter value={0.1234} />);
    expect(parseFloat(fillEl(container).style.width)).toBeCloseTo(12.34, 6);
    // The aria value is the rounded one — accessible rounding, not a lie.
    expect(meterEl(container).getAttribute('aria-valuenow')).toBe('12');
  });

  it('pins the scale: min 0, max 100', () => {
    const meter = meterEl(render(<Meter value={0.4} />).container);
    expect(meter.getAttribute('aria-valuemin')).toBe('0');
    expect(meter.getAttribute('aria-valuemax')).toBe('100');
  });

  it('clamps at both ends instead of overflowing or inverting', () => {
    // Over the limit: a full bar, not 300%. Under zero (a counter dip): 0.
    const over = render(<Meter value={3} />);
    expect(parseFloat(fillEl(over.container).style.width)).toBe(100);
    expect(meterEl(over.container).getAttribute('aria-valuenow')).toBe('100');
    const under = render(<Meter value={-0.5} />);
    expect(parseFloat(fillEl(under.container).style.width)).toBe(0);
    expect(meterEl(under.container).getAttribute('aria-valuenow')).toBe('0');
    expect(under.container.querySelector('.meter')?.className).toBe('meter ok');
  });

  it('walks the tone ladder at its exact boundaries: ok <70, warn <90, crit', () => {
    const toneOf = (value: number): string => meterEl(render(<Meter value={value} />).container).className;
    expect(toneOf(0)).toBe('meter ok');
    expect(toneOf(0.69)).toBe('meter ok'); // just under the warn boundary
    expect(toneOf(0.7)).toBe('meter warn'); // 70% is warn, not ok
    expect(toneOf(0.899)).toBe('meter warn');
    expect(toneOf(0.9)).toBe('meter crit'); // 90% is crit, not warn
    expect(toneOf(1)).toBe('meter crit');
  });

  it('tone overrides the palette without touching the geometry', () => {
    // An `accent` Meter at 12% still fills 12.5% — pinning the colour must not
    // silently pin the bar (the failure mode the whole file exists to catch).
    for (const tone of ['ok', 'warn', 'crit', 'accent'] as MeterTone[]) {
      const { container } = render(<Meter value={0.125} tone={tone} />);
      expect(meterEl(container).className).toBe(`meter ${tone}`);
      expect(parseFloat(fillEl(container).style.width)).toBe(12.5);
    }
  });

  it('a crit-tone row over the limit still reads as the value it carries', () => {
    const { container } = render(<Meter value={1} tone="accent" />);
    expect(meterEl(container).className).toBe('meter accent');
    expect(parseFloat(fillEl(container).style.width)).toBe(100);
  });
});

describe('MeterRow', () => {
  it('renders the label, the bar and the value in their three slots', () => {
    const { container } = render(
      <MeterRow label="Memory" value="3.2 / 4 Gi">
        <Meter value={0.8} />
      </MeterRow>,
    );
    const row = container.querySelector('.meter-row')!;
    expect(row.querySelector('.k')?.textContent).toBe('Memory');
    expect(row.querySelector('.v')?.textContent).toBe('3.2 / 4 Gi');
    expect(row.querySelector('[role="meter"]')).toBeTruthy();
    // Order: label, bar, value.
    const slots = [...row.children];
    expect(slots[0].className).toBe('k');
    expect(slots[1].getAttribute('role')).toBe('meter');
    expect(slots[2].className).toBe('v');
  });
});