/**
 * StatTile — label · value · delta · sparkline. The value is rendered
 * verbatim (pages format it with `compact` before handing it over), but the
 * delta is formatted and toned *inside* the component: sign arrow via
 * compactDelta, and a tone from the metric's polarity plus a >25 magnitude
 * rule. Each is asserted against the value it was given, including the
 * boundary at ±25 and the unit switch at 1000.
 */

import { describe, expect, it } from 'vitest';
import { StatTile } from './StatTile';
import { render } from '../test/harness';

const deltaEl = (container: HTMLElement) => container.querySelector('.delta')!;

describe('StatTile', () => {
  it('renders the label and the value it was handed, verbatim', () => {
    const { container } = render(<StatTile label="Sessions" value="12.9K" />);
    expect(container.querySelector('.label')?.textContent).toBe('Sessions');
    expect(container.querySelector('.value')?.textContent).toBe('12.9K');
    expect(container.querySelector('.stat')?.className).toBe('stat');
    expect(container.querySelector('.delta')).toBeNull();
    expect(container.querySelector('svg')).toBeNull();
  });

  it('presents the delta through compactDelta — the formatted figure, not the raw number', () => {
    expect(deltaEl(render(<StatTile label="a" value="1" delta={12} />).container).textContent).toBe('↗ +12');
    // The 1000-unit switch belongs to `compact` — the tile must show it.
    expect(deltaEl(render(<StatTile label="a" value="1" delta={-1500} />).container).textContent).toBe('↘ −1.5K');
    expect(deltaEl(render(<StatTile label="a" value="1" delta={2_500_000} />).container).textContent).toBe('↗ +2.5M');
  });

  it('a zero delta is flat, with the neutral ± glyph', () => {
    const el = deltaEl(render(<StatTile label="a" value="1" delta={0} />).container);
    expect(el.className).toBe('delta delta-flat');
    expect(el.textContent).toBe('±0');
  });

  it('tones the delta by polarity: up-good when the direction is the good one', () => {
    const tone = (delta: number, good?: 'up' | 'down'): string =>
      deltaEl(render(<StatTile label="a" value="1" delta={delta} {...(good ? { deltaGoodDirection: good } : {})} />).container)
        .className.replace('delta delta-', '');
    // Good = up (the default): growth improves, shrinkage worsens.
    expect(tone(12)).toBe('up-good');
    expect(tone(-12)).toBe('warn');
    // Good = down: the polarity flips which way is green.
    expect(tone(12, 'down')).toBe('warn');
    expect(tone(-26, 'down')).toBe('up-good');
  });

  it('the magnitude rule switches warn→crit at >25', () => {
    const tone = (delta: number): string =>
      deltaEl(render(<StatTile label="a" value="1" delta={delta} />).container).className.replace('delta delta-', '');
    expect(tone(-25)).toBe('warn'); // 25 is not > 25
    expect(tone(-26)).toBe('crit'); // just over
    expect(tone(-100)).toBe('crit');
  });

  it('tone overrides the tile: bare .stat only when no tone is given', () => {
    expect(render(<StatTile label="a" value="1" tone="drift" />).container.querySelector('.stat')?.className).toBe(
      'stat tone-drift',
    );
    expect(render(<StatTile label="a" value="1" tone="warning" />).container.querySelector('.stat')?.className).toBe(
      'stat tone-warning',
    );
    expect(render(<StatTile label="a" value="1" />).container.querySelector('.stat')?.className).toBe('stat');
  });

  it('the spark renders inside the tile, and only when given points', () => {
    const withSpark = render(
      <StatTile label="CPU" value="61%" spark={[{ ts: 't0', value: 40 }, { ts: 't1', value: 55 }, { ts: 't2', value: 61 }]} />,
    );
    expect(withSpark.container.querySelectorAll('svg.spark')).toHaveLength(1);
    expect(withSpark.container.querySelector('svg.spark path.cur')).toBeTruthy();
    const without = render(<StatTile label="CPU" value="61%" />);
    expect(without.container.querySelector('svg')).toBeNull();
  });
});