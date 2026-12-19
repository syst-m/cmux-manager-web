/**
 * Direct unit tests for the figure language — every number on the dashboard
 * flows through these helpers (docs/design.md §1). A wrong suffix is a wrong
 * dashboard. The M tier is bare — `4.2M`, not design.md:236's `$4.2M`: the K and
 * B tiers have no `$`, format.ts's own header says "1,284 / 12.9K / 4.2M", and
 * compactDelta's −-strip only makes sense on bare figures (with the `$` it
 * renders `$-2.5M`, a `$` outside the sign). WP13 removed the stray `$` in
 * `7e72621` and docs/wiring-audit.md named this file as the thing that must pin
 * it; the assertions below are that pin.
 *
 * Boundaries are asserted, not vibes: 999 vs 1000, 999_999 vs 1_000_000,
 * 59_999ms vs 60_000ms, and the empty/NaN arms every optional spec field can
 * reach (§1.7: every quantity in the spec is optional).
 */

import { describe, expect, it } from 'vitest';
import {
  clockTime,
  compact,
  compactDelta,
  displayValue,
  gib,
  humanDuration,
  humanQuantity,
  imageTag,
  initials,
  logLevelOf,
  parseGoDuration,
  parseQuantity,
  relTime,
} from './format';

describe('compact', () => {
  it('leaves sub-1000 numbers as locale figures', () => {
    expect(compact(0)).toBe('0');
    expect(compact(7)).toBe('7');
    expect(compact(999)).toBe('999');
    expect(compact(-999)).toBe('-999');
  });

  it('compacts the K tier and trims a zero decimal', () => {
    expect(compact(1000)).toBe('1K');
    expect(compact(12_840)).toBe('12.8K');
    expect(compact(12_900)).toBe('12.9K');
    expect(compact(999_499)).toBe('999.5K'); // 999.499 → toFixed(1) rounds up
    expect(compact(-1500)).toBe('-1.5K');
  });

  it('compacts the M tier — bare, like the K and B tiers', () => {
    expect(compact(1_000_000)).toBe('1M');
    expect(compact(2_500_000)).toBe('2.5M'); // the exact pin wiring-audit.md asks for
    expect(compact(4_200_000)).toBe('4.2M');
    expect(compact(-2_500_000)).toBe('-2.5M');
  });

  it('compacts the B tier', () => {
    expect(compact(1_000_000_000)).toBe('1B');
    expect(compact(2_500_000_000)).toBe('2.5B');
  });
});

describe('compactDelta', () => {
  it('carries the arrow and the sign — direction is never alone', () => {
    expect(compactDelta(0)).toBe('±0');
    expect(compactDelta(2000)).toBe('↗ +2K');
    expect(compactDelta(12_900)).toBe('↗ +12.9K');
    expect(compactDelta(-2000)).toBe('↘ −2K');
    expect(compactDelta(-0.4)).toBe('↘ −0.4');
  });
});

describe('parseQuantity', () => {
  it('parses Kubernetes quantities with decimal and binary suffixes', () => {
    expect(parseQuantity('500m')).toBe(0.5);
    expect(parseQuantity('1500m')).toBe(1.5);
    expect(parseQuantity('2')).toBe(2);
    expect(parseQuantity('2.5')).toBe(2.5);
    expect(parseQuantity('4Gi')).toBe(4 * 1024 ** 3);
    expect(parseQuantity('512Mi')).toBe(512 * 1024 ** 2);
    expect(parseQuantity('  3  ')).toBe(3); // the wire is allowed to have whitespace
  });

  it('falls back to plain Number() for anything the suffix grammar rejects', () => {
    expect(parseQuantity('1e3')).toBe(1000);
    expect(parseQuantity('abc')).toBe(0);
  });

  it('the empty case is 0 — every quantity in the spec is optional (§1.7)', () => {
    expect(parseQuantity(undefined)).toBe(0);
    expect(parseQuantity(null)).toBe(0);
    expect(parseQuantity('')).toBe(0);
  });
});

describe('humanQuantity', () => {
  it('keeps the quantity as written', () => {
    expect(humanQuantity('16Gi')).toBe('16Gi');
    expect(humanQuantity('500m')).toBe('500m');
    expect(humanQuantity('2')).toBe('2');
  });

  it('the empty case is an em dash, never the empty string (M5)', () => {
    expect(humanQuantity(undefined)).toBe('—');
    expect(humanQuantity(null)).toBe('—');
    expect(humanQuantity('')).toBe('—');
  });
});

describe('gib', () => {
  it('converts to Gi with one decimal', () => {
    expect(gib('16Gi')).toBe(16);
    expect(gib('512Mi')).toBe(0.5);
    expect(gib('1536Mi')).toBe(1.5);
  });

  it('the empty case is 0', () => {
    expect(gib(undefined)).toBe(0);
    expect(gib(null)).toBe(0);
    expect(gib('')).toBe(0);
  });
});

describe('displayValue', () => {
  it('collapses any JSON value to one display string', () => {
    expect(displayValue('plain')).toBe('plain');
    expect(displayValue(0)).toBe('0');
    expect(displayValue(false)).toBe('false');
    expect(displayValue({ name: 'sam' })).toBe('{"name":"sam"}');
    expect(displayValue([1, 2])).toBe('[1,2]');
  });

  it('null / undefined / empty string all read as an em dash', () => {
    expect(displayValue(null)).toBe('—');
    expect(displayValue(undefined)).toBe('—');
    expect(displayValue('')).toBe('—');
  });
});

describe('parseGoDuration', () => {
  it('sums the compound Go duration units', () => {
    expect(parseGoDuration('300ms')).toBe(300);
    expect(parseGoDuration('1.5s')).toBe(1500);
    expect(parseGoDuration('90s')).toBe(90_000);
    expect(parseGoDuration('2h')).toBe(7_200_000);
    expect(parseGoDuration('2h45m')).toBe(9_900_000);
    expect(parseGoDuration('1h30m10s')).toBe(5_410_000);
  });

  it('the empty string is zero', () => {
    expect(parseGoDuration('')).toBe(0);
  });
});

describe('humanDuration', () => {
  it('picks the largest unit that is non-zero', () => {
    expect(humanDuration(0)).toBe('0s');
    expect(humanDuration(999)).toBe('0s');
    expect(humanDuration(59_000)).toBe('59s');
    expect(humanDuration(60_000)).toBe('1m');
    expect(humanDuration(3_599_000)).toBe('59m');
    expect(humanDuration(3_600_000)).toBe('1h');
    expect(humanDuration(90_061_000)).toBe('1d 1h');
  });

  it('clamps a negative duration — an age is never negative', () => {
    expect(humanDuration(-5_000)).toBe('0s');
  });
});

describe('relTime', () => {
  const now = Date.parse('2026-12-18T12:00:00Z');

  it('walks the documented age bands', () => {
    expect(relTime('2026-12-18T11:59:59Z', now)).toBe('just now'); // 1s old
    expect(relTime('2026-12-18T11:59:00Z', now)).toBe('1m ago');
    expect(relTime('2026-12-18T11:55:00Z', now)).toBe('5m ago');
    expect(relTime('2026-12-18T09:00:00Z', now)).toBe('3h ago');
    expect(relTime('2026-12-16T12:00:00Z', now)).toBe('2d ago');
  });

  it('the band edges belong to the wider band', () => {
    expect(relTime(new Date(now - 59_999).toISOString(), now)).toBe('just now');
    expect(relTime(new Date(now - 60_000).toISOString(), now)).toBe('1m ago');
    expect(relTime(new Date(now - 3_599_999).toISOString(), now)).toBe('59m ago');
    expect(relTime(new Date(now - 3_600_000).toISOString(), now)).toBe('1h ago');
    expect(relTime(new Date(now - 86_399_999).toISOString(), now)).toBe('23h ago');
    expect(relTime(new Date(now - 86_400_000).toISOString(), now)).toBe('1d ago');
  });

  it('a future timestamp falls back to the clock face', () => {
    const future = new Date(now + 60_000).toISOString();
    // Same contract the implementation uses: en-GB HH:MM in the local zone.
    const expected = new Intl.DateTimeFormat('en-GB', { hour: '2-digit', minute: '2-digit' }).format(new Date(future));
    expect(relTime(future, now)).toBe(expected);
  });

  it('missing or unparseable timestamps read as an em dash', () => {
    expect(relTime(null, now)).toBe('—');
    expect(relTime(undefined, now)).toBe('—');
    expect(relTime('not-a-timestamp', now)).toBe('—');
  });
});

describe('clockTime', () => {
  it('renders HH:MM in the local zone', () => {
    const iso = '2026-12-18T14:02:00Z';
    const expected = new Intl.DateTimeFormat('en-GB', { hour: '2-digit', minute: '2-digit' }).format(new Date(iso));
    expect(clockTime(iso)).toBe(expected);
    expect(clockTime('nonsense')).toBe('—:—');
    expect(clockTime('')).toBe('—:—');
  });
});

describe('initials', () => {
  it('takes the first two characters, upper-cased', () => {
    expect(initials('sam')).toBe('SA');
    expect(initials('ada lovelace')).toBe('AD');
    expect(initials('')).toBe('');
  });
});

describe('logLevelOf', () => {
  it('reads severity out of the raw log text', () => {
    expect(logLevelOf('sshd: bad packet length')).toBe('info');
    expect(logLevelOf('agent: heartbeat')).toBe('info');
    expect(logLevelOf('ERROR sshd: bad packet')).toBe('error');
    expect(logLevelOf('panic: nil pointer dereference')).toBe('error');
    expect(logLevelOf('sidecar: container exited 1')).toBe('error');
    expect(logLevelOf('WARN sshd: bad packet')).toBe('warn');
    expect(logLevelOf('WARN[0003] slow start')).toBe('warn'); // the warning tag itself is only warn
    expect(logLevelOf('systemd: unit started')).toBe('ok');
    expect(logLevelOf('INFO agent: session ready')).toBe('ok');
  });

  it('the word boundary holds — "restart" is not "error" and not "ok"', () => {
    expect(logLevelOf('kubelet: pod restart')).toBe('info');
  });
});

describe('imageTag', () => {
  it('extracts the tag from a repo reference', () => {
    expect(imageTag('ghcr.io/ade/agent:v1.1.0')).toBe('v1.1.0');
    expect(imageTag('ghcr.io/ade/agent:v1.1.0@sha256:4f8b2d9a')).toBe('v1.1.0');
    expect(imageTag('nginx:latest')).toBe('latest');
  });

  it('an untagged reference is null, even with a registry port', () => {
    expect(imageTag('registry.io:5000/team/app')).toBeNull();
    expect(imageTag('nginx')).toBeNull();
    expect(imageTag(undefined)).toBeNull();
  });
});