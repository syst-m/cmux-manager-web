/**
 * The typed API client — hand-written against docs/api.md §3's endpoint index
 * (WP4's api/openapi.yaml is not visible in this worktree; when it lands,
 * openapi-check regenerates this layer and this file's shapes align with it).
 *
 * Conventions the server enforces and the client must honour:
 *   - writes take `X-Cmxweb: 1` (CSRF over the cookie session, api.md §2.5)
 *   - mutations take an `Idempotency-Key`; a confirm dialog double-clicked on
 *     a flaky phone link must replay, not double-execute (§1.7)
 *   - delete-adjacent actions answer a bare POST with 428 `dry_run_required`
 *     until the client replays with `?dryRun=true` then confirmation (§4.7)
 *   - errors are one envelope; the SPA switches on `code`, never `message` (§1.3)
 */

import type {
  ActionResult,
  AuditEntry,
  ConfigEnv,
  ConfigFiles,
  ConnectInfo,
  ContainerStatus,
  DriftReport,
  ErrorEnvelope,
  KeysList,
  K8sEvent,
  LogPage,
  Page,
  QueryResult,
  RevealResult,
  SessionDetail,
  SessionMetrics,
  SessionStats,
  SessionSummary,
  User,
  VersionInfo,
} from './types';

const BASE = '/api/v1';

export class ApiError extends Error {
  code: string;
  status: number;
  requestId?: string;
  details?: Record<string, unknown>;

  constructor(body: ErrorBodyish, status: number) {
    super(body.message);
    this.code = body.code;
    this.status = status;
    this.requestId = body.requestId;
    this.details = body.details;
  }
}
type ErrorBodyish = { code: string; message: string; requestId?: string; details?: Record<string, unknown> };

interface RequestOptions extends Omit<RequestInit, 'body'> {
  json?: unknown;
  query?: Record<string, string | number | boolean | undefined>;
}

let idempotencySeq = 0;
function idempotencyKey(): string {
  if (typeof crypto !== 'undefined' && 'randomUUID' in crypto) return crypto.randomUUID();
  return `${Date.now()}-${idempotencySeq++}`;
}

export async function request<T>(path: string, opts: RequestOptions = {}): Promise<T> {
  const { json, query, ...init } = opts;
  let url = BASE + path;
  if (query) {
    const qs = new URLSearchParams();
    for (const [k, v] of Object.entries(query)) {
      if (v !== undefined) qs.set(k, String(v));
    }
    const q = qs.toString();
    if (q) url += (url.includes('?') ? '&' : '?') + q;
  }

  const headers = new Headers(init.headers);
  headers.set('Accept', 'application/json');
  if (json !== undefined) {
    headers.set('Content-Type', 'application/json');
    headers.set('Idempotency-Key', idempotencyKey());
    // Cookie-authenticated writes are CSRF-checked server-side on this header.
    headers.set('X-Cmxweb', '1');
  }

  const res = await fetch(url, {
    ...init,
    headers,
    body: json !== undefined ? JSON.stringify(json) : undefined,
    credentials: 'same-origin',
  });

  if (res.ok) {
    if (res.status === 204) return undefined as T;
    return (await res.json()) as T;
  }

  let body: ErrorBodyish = { code: 'internal', message: res.statusText };
  try {
    const parsed = (await res.json()) as ErrorEnvelope;
    if (parsed?.error) body = parsed.error;
  } catch {
    /* non-JSON error body — keep the default envelope */
  }
  throw new ApiError(body, res.status);
}

function wsBase(): string {
  const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
  return `${proto}//${window.location.host}`;
}

// ─── The endpoint index (§3), one function per row ──────────────────────────

export const api = {
  // 1–2: open probes (readable before login)
  healthz: () => request<{ status: string }>('/healthz'),

  // 4
  version: () => request<VersionInfo>('/version'),

  // 5
  listSessions: (params: {
    filter?: Record<string, string>;
    sort?: string;
    limit?: number;
    cursor?: string;
  } = {}) => {
    const qs: Record<string, string | number> = {};
    let i = 0;
    for (const [k, v] of Object.entries(params.filter ?? {})) qs[`f${i++}.${k}`] = v;
    if (params.sort) qs.sort = params.sort;
    if (params.limit) qs.limit = params.limit;
    if (params.cursor) qs.cursor = params.cursor;
    return request<Page<SessionSummary>>('/sessions', { query: qs });
  },

  // 6
  getSession: (id: string) => request<SessionDetail>(`/sessions/${encodeURIComponent(id)}`),

  // 7–8
  sessionEvents: (id: string, limit = 50) =>
    request<{ items: K8sEvent[] }>(`/sessions/${encodeURIComponent(id)}/events`, { query: { limit } }),
  sessionContainers: (id: string) =>
    request<{ items: ContainerStatus[] }>(`/sessions/${encodeURIComponent(id)}/containers`),

  // 9–10
  sessionStats: (id: string) => request<SessionStats>(`/sessions/${encodeURIComponent(id)}/stats`),
  sessionMetrics: (id: string, range = '1h', step = '60s') =>
    request<SessionMetrics>(`/sessions/${encodeURIComponent(id)}/metrics`, { query: { range, step } }),

  // 11
  sessionConnect: (id: string) => request<ConnectInfo>(`/sessions/${encodeURIComponent(id)}/connect`),

  // 12
  sessionDrift: (id: string) => request<DriftReport>(`/sessions/${encodeURIComponent(id)}/drift`),

  // 13
  sessionConfig: (id: string) => request<ConfigEnv>(`/sessions/${encodeURIComponent(id)}/config`),

  // 14
  sessionLogs: (id: string, params: { tail?: number; container?: string; previous?: boolean } = {}) =>
    request<LogPage>(`/sessions/${encodeURIComponent(id)}/logs`, {
      query: { tail: params.tail ?? 200, container: params.container, previous: params.previous },
    }),

  // 15–17 — actions. `dryRun` gets the server-computed before/after/sideEffects
  // the dialog shows instead of the client's guess.
  restart: (id: string, dryRun = false) =>
    request<ActionResult>(`/sessions/${encodeURIComponent(id)}/restart`, {
      method: 'POST',
      json: {},
      query: dryRun ? { dryRun: true } : undefined,
    }),
  rollout: (id: string, dryRun = false) =>
    request<ActionResult>(`/sessions/${encodeURIComponent(id)}/rollout`, {
      method: 'POST',
      json: {},
      query: dryRun ? { dryRun: true } : undefined,
    }),
  scale: (id: string, replicas: 0 | 1, dryRun = false) =>
    request<ActionResult>(`/sessions/${encodeURIComponent(id)}/scale`, {
      method: 'POST',
      json: { replicas },
      query: dryRun ? { dryRun: true } : undefined,
    }),

  // 18–20
  sessionKeys: (id: string) => request<KeysList>(`/sessions/${encodeURIComponent(id)}/keys`),
  replaceAuthorizedKey: (
    id: string,
    body: { publicKey: string; comment: string; restart: boolean },
    etag: string,
  ) =>
    request<KeysList>(`/sessions/${encodeURIComponent(id)}/keys/authorized`, {
      method: 'PUT',
      json: body,
      headers: { 'If-Match': etag },
    }),
  regenerateHostKey: (id: string) =>
    request<{ regenerated: boolean; fingerprint: string; restart: { performed: boolean }; clientAction: string }>(
      `/sessions/${encodeURIComponent(id)}/keys/host:regenerate`,
      { method: 'POST', json: {} },
    ),

  // 21–25
  configEnv: () => request<ConfigEnv>('/config/env'),
  configFiles: () => request<ConfigFiles>('/config/files'),
  configHistory: (params: { file?: string; from?: string } = {}) =>
    request<{ revisions: { id: string; at: string; actor: string; message?: string }[] }>('/config/history', {
      query: params,
    }),
  putConfigEnv: (key: string, value: string, etag: string) =>
    request<ConfigEnv>(`/config/env/${encodeURIComponent(key)}`, {
      method: 'PUT',
      json: { value },
      headers: { 'If-Match': etag },
    }),
  putConfigFile: (name: string, contentBase64: string, message: string, etag: string) =>
    request<ConfigFiles>(`/config/files/${encodeURIComponent(name)}`, {
      method: 'PUT',
      json: { content: contentBase64, message },
      headers: { 'If-Match': etag },
    }),

  // 33
  audit: (params: { actor?: string; action?: string; limit?: number; cursor?: string } = {}) =>
    request<Page<AuditEntry>>('/audit', { query: params }),

  // 34
  query: (q: string, time?: string) => request<QueryResult>('/query', { query: { query: q, time } }),
  queryRange: (q: string, start: string, end: string, step: string) =>
    request<QueryResult>('/query_range', { query: { query: q, start, end, step } }),

  // 35 — the audited reveal
  revealSecret: (sessionId: string, key: string, reason: string) =>
    request<RevealResult>(`/sessions/${encodeURIComponent(sessionId)}/secrets/${encodeURIComponent(key)}:reveal`, {
      method: 'POST',
      json: { reason },
    }),

  // whoami — the SPA's /me projection (docs/api.md §2; the client needs the
  // session identity for the avatar, theme store and role gating).
  me: () => request<User>('/me'),

  // local login (bootstrap/fallback, §2.3)
  loginLocal: (username: string, password: string) =>
    request<User>('/login/local', { method: 'POST', json: { username, password } }),

  /** WebSocket URL for /api/v1/ws/* — same origin as REST, cookie carries auth. */
  wsUrl: (stream: 'live' | 'logs' | 'exec', query: Record<string, string | number> = {}) => {
    const qs = new URLSearchParams();
    for (const [k, v] of Object.entries(query)) qs.set(k, String(v));
    return `${wsBase()}${BASE}/ws/${stream}${qs.size ? '?' + qs.toString() : ''}`;
  },
};

/** Human name for a known error code — the SPA names the failing thing (§5, ux). */
export function errorName(err: unknown): string {
  if (err instanceof ApiError) {
    if (err.code === 'forbidden' && typeof err.details?.requiredRole === 'string') {
      return `forbidden — requires ${err.details.requiredRole}`;
    }
    if (err.details && typeof err.details.resource === 'string') {
      return `${err.code} — ${err.details.resource}`;
    }
    return err.code;
  }
  return err instanceof Error ? err.message : 'unknown error';
}