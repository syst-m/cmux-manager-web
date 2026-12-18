/**
 * Formatting helpers — every number on screen goes through one of these so the
 * whole app speaks the same figure language (docs/design.md §1: "every number
 * on screen can be traced back to its source").
 */

/** Auto-compact: 1,284 / 12.9K / 4.2M. Stat-tile values use proportional figures. */
export function compact(n: number): string {
  const abs = Math.abs(n);
  if (abs < 1000) return n.toLocaleString('en-US');
  if (abs < 1_000_000) return `${trim1(n / 1000)}K`;
  if (abs < 1_000_000_000) return `$${trim1(n / 1_000_000)}M`;
  return trim1(n / 1_000_000_000) + 'B';
}

/** Signed variant with an explicit arrow — status is never direction alone. */
export function compactDelta(n: number): string {
  const sign = n > 0 ? '↗ +' : n < 0 ? '↘ −' : '±';
  return `${sign}${compact(Math.abs(n)).replace(/^−/, '')}`;
}

function trim1(x: number): string {
  const s = x.toFixed(1);
  return s.endsWith('.0') ? s.slice(0, -2) : s;
}

/**
 * Kubernetes quantity → a JS number in base units. "500m" and "4" compare with
 * Kubernetes quantity semantics; float math on the raw strings gets that wrong
 * (docs/api.md §1.2). Suffixes: m, k, M, G, T, P, E and their power-of-ten
 * twins (Ki, Mi, Gi…). Good enough for display; the server owns truth.
 */
export function parseQuantity(q: string | null | undefined): number {
  if (!q) return 0;
  const m = /^([0-9.]+)(|m|[kMGTPE]m?|[kMGTPE]i)$/.exec(q.trim());
  if (!m) return Number(q) || 0;
  const v = parseFloat(m[1]);
  const mult: Record<string, number> = {
    '': 1, m: 1e-3, k: 1e3, M: 1e6, G: 1e9, T: 1e12, P: 1e15, E: 1e18,
    Ki: 1024, Mi: 1024 ** 2, Gi: 1024 ** 3, Ti: 1024 ** 4, Pi: 1024 ** 5, Ei: 1024 ** 6,
  };
  return v * (mult[m[2]] ?? 1);
}

/**
 * Human display of a quantity: 16Gi stays 16Gi, 512Mi stays 512Mi.
 * M5: every quantity in the spec is optional, so the empty case renders as an
 * em dash rather than the empty string the pre-WP7 code produced.
 */
export function humanQuantity(q: string | null | undefined): string {
  if (!q) return '—';
  return q.replace(/^(\d+\.?\d*)([A-Za-z]*)$/g, (_m, num, suf) => `${num}${suf}`);
}

/** Memory display in Gi with one decimal. */
export function gib(q: string | null | undefined): number {
  return Math.round((parseQuantity(q) / 1024 ** 3) * 10) / 10;
}

/**
 * Render an arbitrary JSON value as one display string. `DriftField.committed`
 * and `.live` are `{}` in the spec (any JSON), and `MetricsPoint.value` is
 * `string | null`, so every place that shows one needs the same collapse.
 */
export function displayValue(v: unknown): string {
  if (v === null || v === undefined || v === '') return '—';
  if (typeof v === 'string') return v;
  if (typeof v === 'number' || typeof v === 'boolean') return String(v);
  try {
    return JSON.stringify(v);
  } catch {
    return String(v);
  }
}

/** Go duration string ("12h", "300ms", "2h45m") → milliseconds. */
export function parseGoDuration(d: string): number {
  const re = /(\d+(?:\.[0-9]+)?)(ms|s|m|h)/g;
  let ms = 0;
  let m: RegExpExecArray | null;
  while ((m = re.exec(d)) !== null) {
    const v = parseFloat(m[1]);
    const u: Record<string, number> = { ms: 1, s: 1000, m: 60_000, h: 3_600_000 };
    ms += v * u[m[2]];
  }
  return ms;
}

/** Milliseconds → "12d 4h" / "2h" / "45s". Stale rule: explicit timestamps everywhere. */
export function humanDuration(ms: number): string {
  if (ms < 0) ms = 0;
  const s = Math.floor(ms / 1000);
  const d = Math.floor(s / 86400);
  if (d > 0) return `${d}d ${Math.floor((s % 86400) / 3600)}h`;
  const h = Math.floor(s / 3600);
  if (h > 0) return `${h}h`;
  const m = Math.floor(s / 60);
  if (m > 0) return `${m}m`;
  return `${s}s`;
}

/** RFC 3339 timestamp → relative age: "4h ago". */
export function relTime(iso: string | null | undefined, now = Date.now()): string {
  if (!iso) return '—';
  const t = Date.parse(iso);
  if (Number.isNaN(t)) return '—';
  const age = now - t;
  if (age < 0) return new Intl.DateTimeFormat('en-GB', { hour: '2-digit', minute: '2-digit' }).format(t);
  if (age < 60_000) return 'just now';
  if (age < 3_600_000) return `${Math.floor(age / 60_000)}m ago`;
  if (age < 86_400_000) return `${Math.floor(age / 3_600_000)}h ago`;
  return `${Math.floor(age / 86_400_000)}d ago`;
}

/** Clock display for timestamps: "14:02". */
export function clockTime(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '—:—';
  return d.toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit' });
}

export function initials(name: string): string {
  return name.slice(0, 2).toUpperCase();
}

/**
 * Best-effort log level from the text, so the LogRow left rule can carry
 * severity without the k8s log stream providing structured levels.
 */
export function logLevelOf(text: string): 'ok' | 'warn' | 'error' | 'info' {
  const t = text.toLowerCase();
  if (/\b(error|fatal|panic|failed?|exit(ed)? [1-9]\d*)\b/.test(t)) return 'error';
  if (/\b(warn(ing)?|backoff|degraded|timeout)\b/.test(t)) return 'warn';
  if (/\b(started|ready|serving|listening|ok|success)\b/.test(t)) return 'ok';
  return 'info';
}

/** Heuristic image-tag extraction from "repo/name:v0.65.2.2@sha256:…". */
export function imageTag(imageRef: string | undefined): string | null {
  if (!imageRef) return null;
  const m = /(?::([^@/:]+))(?:@sha256:)?(?:[^/]*)?$/.exec(imageRef.split('@')[0].split('/').pop() ?? '');
  return m?.[1] ?? null;
}