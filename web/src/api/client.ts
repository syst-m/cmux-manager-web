/**
 * The typed API client — one method per row of api/openapi.yaml's path catalog
 * (the spec's 55 paths / 63 operations — 46 / 48 before WP40 declared the three routes it
 * omitted and `confirm`, 50 / 52 after WP61 declared the logout, 52 / 55 after WP101
 * declared the three M8 tenancy routes, 54 / 61 after WP106 declared the M9 provisioning
 * pair and M10's terminal family, 55 / 63 after wp-users-rbac declared the machine-owner
 * pair — and the §3 index's 51 rows). The counts are
 * re-derived from the spec each wave, never incremented: `grep -cE '^  /'
 * api/openapi.yaml` for the paths, the method entries under it for the
 * operations, and the table's own rows for the index. Every method spells its
 * URL out in full, so this file is readable as the endpoint index M3's Go handlers
 * are built against: method → URL → params → response type.
 *
 * Conventions the server enforces and the client honours:
 *   - `X-Cmxweb: 1` on every cookie-authenticated write (§2.5) — set for any
 *     non-GET here, including the bodiless DELETE
 *   - `Idempotency-Key` on every endpoint that declares one (§1.7). The key
 *     belongs to the **logical operation**: mint one with `newIdempotencyKey()`
 *     and pass the same key to the `?dryRun=true` probe and to the confirmed
 *     write. Minting one per HTTP request (the pre-WP7 behaviour) meant a
 *     double-clicked confirm dialog was two operations, not one replay (B4).
 *   - `?dryRun=true` (§1.7): a write's 200 is `anyOf <Result> | DryRunResponse`,
 *     so every write method returns the union and callers narrow with
 *     `isDryRun()` before dereferencing.
 *   - `?confirm=true` (§4.7): the confirmed half of a gated write. The probe and
 *     the confirmed call share the operation's key; the caller sets
 *     `confirm: true` on the confirmed call so the gate executes instead of
 *     answering the plan a second time. Still a write — the `X-Cmxweb` marker
 *     rides it whatever the query string says.
 *   - errors are one envelope; the SPA switches on `code`, never `message` (§1.3).
 */

import type {
  AuditListResponse,
  AuthorizedKeyRequest,
  AuthorizedKeyResult,
  ConfigDiffResponse,
  ConfigEnv,
  ConfigEnvWriteRequest,
  ConfigFileWriteRequest,
  ConfigFiles,
  ConfigFilesWithEtag,
  ConfigHistoryResponse,
  ConfigWriteResult,
  ConnectInfo,
  ContainerStatusResponse,
  DriftReport,
  ErrorEnvelope,
  EventList,
  HealthResponse,
  HostKeyRegenerateResult,
  KeysList,
  Lease,
  LeaseListResponse,
  LeaseTTLRequest,
  LeaseWithToken,
  LoginResult,
  LogPage,
  MachineCreateRequest,
  MachineOwnerChangeRequest,
  MachineOwnerResponse,
  NamespaceGrant,
  NamespaceGrantRequest,
  NamespaceListResponse,
  QueryResult,
  RevealResult,
  RoleChangeRequest,
  ScaleRequest,
  SessionActionResult,
  SessionConfig,
  SessionDetail,
  SessionList,
  SessionMetrics,
  SessionStats,
  TerminalSession,
  TerminalSessionList,
  TerminalSessionRequest,
  TokenCreateRequest,
  TokenCreateResult,
  TokenListResponse,
  User,
  UserListResponse,
  VersionInfo,
  WriteResult,
} from './types';

/** `/api/v1` — kept for `wsUrl`; REST methods spell their full path instead. */
export const API_BASE = '/api/v1';

export class ApiError extends Error {
  code: string;
  status: number;
  requestId?: string;
  details?: Record<string, unknown>;

  constructor(body: { code: string; message: string; requestId?: string; details?: Record<string, unknown> }, status: number) {
    super(body.message);
    this.name = 'ApiError';
    this.code = body.code;
    this.status = status;
    this.requestId = body.requestId;
    this.details = body.details;
  }
}

type QueryValue = string | number | boolean | null | undefined;

interface RequestOptions extends Omit<RequestInit, 'body'> {
  json?: unknown;
  /**
   * Query params. An array value serialises repeatable — `filter=runtime=cmux`
   * twice for the spec's `style: form, explode: true` arrays (§4.1).
   */
  query?: Record<string, QueryValue | QueryValue[]>;
  /** §1.7 — set on endpoints that declare `Idempotency-Key`; see newIdempotencyKey(). */
  idempotencyKey?: string;
}

export interface ApiResponse<T> {
  status: number;
  headers: Headers;
  data: T;
}

let idempotencySeq = 0;
/**
 * Mint an `Idempotency-Key` — once per **logical operation**, then reuse it for
 * every HTTP call that operation makes (the dry-run probe and the confirmed
 * write). Same key + same body replays; same key + different body is 409 (§1.7).
 */
export function newIdempotencyKey(): string {
  if (typeof crypto !== 'undefined' && 'randomUUID' in crypto) return crypto.randomUUID();
  return `${Date.now()}-${idempotencySeq++}`;
}

function buildUrl(path: string, query?: RequestOptions['query']): string {
  if (!query) return path;
  const qs = new URLSearchParams();
  for (const [k, v] of Object.entries(query)) {
    // Braces are load-bearing: without them the `else` binds to the `if` inside
    // the for-body, and every scalar param (limit, sort, range, dryRun…) is
    // silently dropped — which is what the client test caught.
    if (Array.isArray(v)) {
      for (const item of v) if (item !== undefined && item !== null) qs.append(k, String(item));
    } else if (v !== undefined && v !== null) {
      qs.set(k, String(v));
    }
  }
  const q = qs.toString();
  return q ? `${path}${path.includes('?') ? '&' : '?'}${q}` : path;
}

/** The full request path — response body, headers and status. Needed wherever the
 *  contract puts data in a header (the `ETag` that `putConfigFile` must echo). */
export async function requestRaw<T>(path: string, opts: RequestOptions = {}): Promise<ApiResponse<T>> {
  const { json, query, idempotencyKey, ...init } = opts;
  const method = init.method ?? 'GET';
  const headers = new Headers(init.headers);
  headers.set('Accept', 'application/json');

  if (method !== 'GET' && method !== 'HEAD') {
    // CSRF marker for cookie-authenticated writes (§2.5) — every write, body or not.
    headers.set('X-Cmxweb', '1');
    if (json !== undefined) headers.set('Content-Type', 'application/json');
    if (idempotencyKey) headers.set('Idempotency-Key', idempotencyKey);
  }

  const res = await fetch(buildUrl(path, query), {
    ...init,
    method,
    headers,
    body: json !== undefined ? JSON.stringify(json) : undefined,
    credentials: 'same-origin',
  });

  if (res.ok) {
    if (res.status === 204 || res.status === 304) return { status: res.status, headers: res.headers, data: undefined as T };
    return { status: res.status, headers: res.headers, data: (await res.json()) as T };
  }

  let body = { code: 'internal', message: res.statusText } as ErrorEnvelope['error'];
  try {
    const parsed = (await res.json()) as ErrorEnvelope;
    if (parsed?.error) body = parsed.error;
  } catch {
    /* non-JSON error body — keep the default envelope */
  }
  throw new ApiError(body, res.status);
}

/** The body of a successful response — the shape every read method returns. */
export async function request<T>(path: string, opts: RequestOptions = {}): Promise<T> {
  return (await requestRaw<T>(path, opts)).data;
}

/** For the one non-JSON endpoint in the contract: `/metrics`, text exposition (§3 row 3). */
export async function requestText(path: string, opts: RequestOptions = {}): Promise<string> {
  const { query, ...init } = opts;
  const res = await fetch(buildUrl(path, query), { ...init, credentials: 'same-origin' });
  if (!res.ok) {
    let body = { code: 'internal', message: res.statusText } as ErrorEnvelope['error'];
    try {
      const parsed = (await res.json()) as ErrorEnvelope;
      if (parsed?.error) body = parsed.error;
    } catch {
      /* keep the default envelope */
    }
    throw new ApiError(body, res.status);
  }
  return res.text();
}

/**
 * One write: URL + body + options, returning the spec's `anyOf <Result> | DryRunResponse`.
 *
 * B4 in code: the key is minted **once here** and reused for the 428 replay, so
 * the probe and the confirmed write are one logical operation. Minting a fresh
 * key inside `request()` made every HTTP call its own operation, which is what
 * let a double-clicked confirm dialog execute twice.
 *
 * §1.7 gate: a write the server has no plan for answers `428 dry_run_required`.
 * That is caught here and replayed once with `?dryRun=true` and the same key, so
 * callers always get a real answer instead of a raw 428 — and the answer arrives
 * as the `DryRunResponse` arm, which `isDryRun()` narrows (B2/B3's bug class).
 *
 * §4.7 confirm: the caller's Confirm click replays the write with
 * `confirm: true` under the probe's key. Without the flag the gate answers the
 * replay with the plan again and the action can never execute — the 428's own
 * message says "replay to confirm", and this is the half that means it.
 */
async function write<R>(path: string, opts: WriteBodyOptions = {}): Promise<WriteResult<R>> {
  const { json, query, etag, dryRun, confirm } = opts;
  const idempotencyKey = opts.idempotencyKey ?? newIdempotencyKey();
  const send = (withDryRun: boolean) =>
    requestRaw<WriteResult<R>>(path, {
      method: opts.method ?? 'POST',
      json,
      query: { ...(query ?? {}), ...(withDryRun ? { dryRun: true } : {}), ...(confirm ? { confirm: true } : {}) },
      headers: etag ? { 'If-Match': etag } : undefined,
      idempotencyKey,
    }).then((r) => r.data);

  if (dryRun) return send(true);
  try {
    return await send(false);
  } catch (e) {
    if (e instanceof ApiError && e.code === 'dry_run_required') return send(true);
    throw e;
  }
}

interface WriteBodyOptions {
  method?: 'POST' | 'PUT' | 'DELETE';
  json?: unknown;
  query?: Record<string, QueryValue | QueryValue[]>;
  /** §1.5 — the resource ETag for optimistic concurrency on ETag'd writes. */
  etag?: string;
  /** §1.7 — pass the key of the logical operation this write belongs to. */
  idempotencyKey?: string;
  /** §1.7 — `?dryRun=true`: validate and diff, don't do the thing. */
  dryRun?: boolean;
  /**
   * §4.7 — `?confirm=true`: the confirmed half of a gated write. Pass it
   * **under the same idempotencyKey as the dry-run probe** — the probe and the
   * confirmed write are one logical operation, and the flag is what turns the
   * gate's answer from "here is the plan, again" into the execution.
   */
  confirm?: boolean;
}

function wsBase(): string {
  const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
  return `${proto}//${window.location.host}`;
}

// ─── The endpoint index — every method, its URL, its params, its response ───

export const api = {
  // ── Probes (§3 rows 1–2). Both paths exist; the /api/v1 mirrors are the same
  //    handlers, included so the SPA can read health before login. ──────────
  /** GET /healthz → HealthResponse */
  healthz: () => request<HealthResponse>('/healthz'),
  /** GET /api/v1/healthz → HealthResponse (mirror of /healthz) */
  healthzMirror: () => request<HealthResponse>('/api/v1/healthz'),
  /** GET /readyz → HealthResponse (200 only once informers are synced) */
  readyz: () => request<HealthResponse>('/readyz'),
  /** GET /api/v1/readyz → HealthResponse (mirror of /readyz) */
  readyzMirror: () => request<HealthResponse>('/api/v1/readyz'),

  // ── Metrics group (row 3) — text exposition, not JSON ─────────────────────
  /** GET /metrics → string (Prometheus text format; gated by --auth-metrics) */
  metrics: () => requestText('/metrics'),

  // ── Auth (§2) ─────────────────────────────────────────────────────────────
  /**
   * GET /login → 302 to freeidp. A browser navigation, not a fetch: the SPA links
   * at this URL (the pre-WP7 login screen linked `/login/oidc`, which is not a
   * route in the SPA and not a path in the spec — M7/M8).
   */
  loginUrl: () => '/login',
  /**
   * GET /login/callback?code&state → 302 + Set-Cookie. Consumed by the browser's
   * redirect chain, never by this client — fetching it would follow the redirect.
   */
  /** POST /api/v1/login/local {username, password} → LoginResult (not a full User) */
  loginLocal: (username: string, password: string) =>
    request<LoginResult>('/api/v1/login/local', { method: 'POST', json: { username, password } }),
  /**
   * GET /api/v1/me → User.
   * The whoami read (api.md §2.7, §3 index row 39): the caller's own `User` —
   * the same schema §9's user list names, not a whoami-only shape. B1 (WP7) was
   * that the spec never declared this URL the client was already calling; WP8
   * added it to all five places at once — openapi.yaml, api.md's index and §2.7,
   * the Go router's route table and handler — so the error arm loadSession()
   * keeps for it is 500/503, never "logged out" again.
   */
  me: () => request<User>('/api/v1/me'),
  /**
   * POST /api/v1/logout → LoginResult (the ended credential's summary, §2.3's schema)
   * §2.8, index row 40 (WP61's endpoint, WP62's caller): ends the caller's own session —
   * the session row revoked server-side and the cmxweb_session cookie expired in the
   * same response. The SPA signs out through this; App.tsx's signOut clears the
   * client-side session state on the answer.
   */
  logout: () => request<LoginResult>('/api/v1/logout', { method: 'POST' }),

  // ── Meta (row 4) ──────────────────────────────────────────────────────────
  /** GET /api/v1/version → VersionInfo */
  version: () => request<VersionInfo>('/api/v1/version'),

  // ── Sessions (§4, rows 5–14) ──────────────────────────────────────────────
  /**
   * GET /api/v1/sessions → SessionList.
   * `filter` is the spec's repeatable array (`style: form, explode: true`), so
   * `{runtime: 'cmux', state: 'running'}` serialises to
   * `filter=runtime=cmux&filter=state=running` — not the `f0.runtime=…` the
   * pre-WP7 client built. `sort` is the spec's enum (`-` prefix = descending).
   */
  listSessions: (params: { filter?: Record<string, string>; sort?: string; limit?: number; cursor?: string } = {}) =>
    request<SessionList>('/api/v1/sessions', {
      query: {
        filter: Object.entries(params.filter ?? {}).map(([k, v]) => `${k}=${v}`),
        sort: params.sort,
        limit: params.limit,
        cursor: params.cursor,
      },
    }),
  /** GET /api/v1/sessions/{id} → SessionDetail */
  getSession: (id: string) => request<SessionDetail>(`/api/v1/sessions/${encodeURIComponent(id)}`),
  /**
   * POST /api/v1/sessions/{id} {namespace, template, image, owner} → 201, anyOf SessionActionResult | DryRunResponse.
   * M9's provisioning half (index row 44, WP106's route): the first create *of a machine*
   * (C3). Not delete-adjacent — OQ-3's flagged set stays scale and host-key regeneration —
   * so a bare POST executes and `?dryRun=true` answers the plan without the 428 detour.
   */
  createMachine: (id: string, body: MachineCreateRequest, opts: WriteBodyOptions = {}) =>
    write<SessionActionResult>(`/api/v1/sessions/${encodeURIComponent(id)}`, { method: 'POST', json: body, ...opts }),
  /**
   * DELETE /api/v1/sessions/{id} → 204. M9's teardown (index row 45): delete-adjacent, so
   * the bare DELETE answers 428 dry_run_required and the teardown happens on the
   * ?confirm=true replay — write()'s 428 catch replays the plan under the same key, and
   * the caller answers the DryRunResponse arm with the confirm (the §4.7/§1.7 pair
   * NamespaceGrantPanel established).
   */
  deleteMachine: (id: string, opts: WriteBodyOptions = {}) =>
    write<void>(`/api/v1/sessions/${encodeURIComponent(id)}`, { method: 'DELETE', ...opts }),
  /** GET /api/v1/sessions/{id}/events?limit → EventList */
  sessionEvents: (id: string, limit = 50) =>
    request<EventList>(`/api/v1/sessions/${encodeURIComponent(id)}/events`, { query: { limit } }),
  /** GET /api/v1/sessions/{id}/containers → ContainerStatusResponse (`.containers`) */
  sessionContainers: (id: string) =>
    request<ContainerStatusResponse>(`/api/v1/sessions/${encodeURIComponent(id)}/containers`),
  /** GET /api/v1/sessions/{id}/stats → SessionStats (Quantity strings, §4.3) */
  sessionStats: (id: string) => request<SessionStats>(`/api/v1/sessions/${encodeURIComponent(id)}/stats`),
  /** GET /api/v1/sessions/{id}/metrics?range&step → SessionMetrics */
  sessionMetrics: (id: string, range = '1h', step = '60s') =>
    request<SessionMetrics>(`/api/v1/sessions/${encodeURIComponent(id)}/metrics`, { query: { range, step } }),
  /** GET /api/v1/sessions/{id}/connect → ConnectInfo (incl. v1.1 wsLease) */
  sessionConnect: (id: string) => request<ConnectInfo>(`/api/v1/sessions/${encodeURIComponent(id)}/connect`),
  /** GET /api/v1/sessions/{id}/drift → DriftReport */
  sessionDrift: (id: string) => request<DriftReport>(`/api/v1/sessions/${encodeURIComponent(id)}/drift`),
  /** GET /api/v1/sessions/{id}/config → SessionConfig (was mistyped as ConfigEnv) */
  sessionConfig: (id: string) => request<SessionConfig>(`/api/v1/sessions/${encodeURIComponent(id)}/config`),
  /** GET /api/v1/sessions/{id}/logs?container&tail&since&previous → LogPage */
  sessionLogs: (
    id: string,
    params: { container?: string; tail?: number; since?: string; previous?: boolean } = {},
  ) =>
    request<LogPage>(`/api/v1/sessions/${encodeURIComponent(id)}/logs`, {
      query: { container: params.container, tail: params.tail ?? 200, since: params.since, previous: params.previous },
    }),

  // ── Lifecycle (§4.7, rows 15–17) — every one is `anyOf SessionActionResult | DryRunResponse` ──
  /** POST /api/v1/sessions/{id}/restart → WriteResult<SessionActionResult> */
  restart: (id: string, opts: WriteBodyOptions = {}) =>
    write<SessionActionResult>(`/api/v1/sessions/${encodeURIComponent(id)}/restart`, { method: 'POST', json: {}, ...opts }),
  /** POST /api/v1/sessions/{id}/rollout → WriteResult<SessionActionResult> */
  rollout: (id: string, opts: WriteBodyOptions = {}) =>
    write<SessionActionResult>(`/api/v1/sessions/${encodeURIComponent(id)}/rollout`, { method: 'POST', json: {}, ...opts }),
  /** POST /api/v1/sessions/{id}/scale {replicas: 0|1} → WriteResult<SessionActionResult> */
  scale: (id: string, body: ScaleRequest, opts: WriteBodyOptions = {}) =>
    write<SessionActionResult>(`/api/v1/sessions/${encodeURIComponent(id)}/scale`, { method: 'POST', json: body, ...opts }),

  // ── Machine owner (index rows 50–51, wp-users-rbac) — the D8 cmux.io/owner stamp ──
  /** GET /api/v1/sessions/{id}/owner → MachineOwnerResponse (`owner` null while unstamped). */
  sessionOwner: (id: string) => request<MachineOwnerResponse>(`/api/v1/sessions/${encodeURIComponent(id)}/owner`),
  /**
   * PUT /api/v1/sessions/{id}/owner {owner, message} → WriteResult<MachineOwnerResponse>.
   * Metadata only — nothing restarts — but the write is administrative (x-role: admin) and
   * rides §1.7's probe/confirm pair like every other write here.
   */
  setSessionOwner: (id: string, body: MachineOwnerChangeRequest, opts: WriteBodyOptions = {}) =>
    write<MachineOwnerResponse>(`/api/v1/sessions/${encodeURIComponent(id)}/owner`, { method: 'PUT', json: body, ...opts }),

  // ── Keys (§6, rows 18–20) ─────────────────────────────────────────────────
  /** GET /api/v1/sessions/{id}/keys → KeysList */
  sessionKeys: (id: string) => request<KeysList>(`/api/v1/sessions/${encodeURIComponent(id)}/keys`),
  /**
   * PUT /api/v1/sessions/{id}/keys/authorized → WriteResult<AuthorizedKeyResult>
   * (the pre-WP7 client returned `KeysList`, which is the GET's shape, not this one's).
   */
  replaceAuthorizedKey: (id: string, body: AuthorizedKeyRequest, opts: WriteBodyOptions = {}) =>
    write<AuthorizedKeyResult>(`/api/v1/sessions/${encodeURIComponent(id)}/keys/authorized`, { method: 'PUT', json: body, ...opts }),
  /**
   * POST /api/v1/sessions/{id}/keys/host:regenerate → WriteResult<HostKeyRegenerateResult>
   * B3: the spec's params are SessionID + IdempotencyKey + DryRun + XCmxweb — the
   * pre-WP7 client could not ask for a dry run, so a confirm-gated write had no way
   * to preview, and the code dereferenced `restart` on the dry-run arm.
   */
  regenerateHostKey: (id: string, opts: WriteBodyOptions = {}) =>
    write<HostKeyRegenerateResult>(`/api/v1/sessions/${encodeURIComponent(id)}/keys/host:regenerate`, {
      method: 'POST',
      json: {},
      ...opts,
    }),

  // ── Config (§7, rows 21–25) ───────────────────────────────────────────────
  /** GET /api/v1/config/env → ConfigEnv (body carries resourceVersion — the If-Match target) */
  configEnv: () => request<ConfigEnv>('/api/v1/config/env'),
  /**
   * GET /api/v1/config/files → ConfigFilesWithEtag.
   * `ConfigFilesResponse` has no `resourceVersion` in the body: the spec puts the
   * etag in the **ETag response header** (§1.5), so this method reads it from there.
   */
  configFiles: () =>
    requestRaw<ConfigFiles>('/api/v1/config/files').then(
      (r) => ({ ...r.data, etag: r.headers.get('ETag') }) as ConfigFilesWithEtag,
    ),
  /** GET /api/v1/config/history?file&from&to&limit&cursor → ConfigHistoryResponse */
  configHistory: (params: { file?: string; from?: string; to?: string; limit?: number; cursor?: string } = {}) =>
    request<ConfigHistoryResponse>('/api/v1/config/history', { query: params }),
  /** GET /api/v1/config/history/{revId}/diff → ConfigDiffResponse */
  configHistoryDiff: (revId: string) =>
    request<ConfigDiffResponse>(`/api/v1/config/history/${encodeURIComponent(revId)}/diff`),
  /** PUT /api/v1/config/env/{key} {value, message} → WriteResult<ConfigWriteResult> */
  putConfigEnv: (key: string, body: ConfigEnvWriteRequest, opts: WriteBodyOptions = {}) =>
    write<ConfigWriteResult>(`/api/v1/config/env/${encodeURIComponent(key)}`, { method: 'PUT', json: body, ...opts }),
  /** PUT /api/v1/config/files/{name} {content, message} → WriteResult<ConfigWriteResult> */
  putConfigFile: (name: string, body: ConfigFileWriteRequest, opts: WriteBodyOptions = {}) =>
    write<ConfigWriteResult>(`/api/v1/config/files/${encodeURIComponent(name)}`, { method: 'PUT', json: body, ...opts }),

  // ── Leases (§8, rows 26–29) — absent from the pre-WP7 client ──────────────
  /** POST /api/v1/sessions/{id}/leases {ttl} → WriteResult<LeaseWithToken> (cleartext token, once) */
  issueSessionLease: (id: string, body: LeaseTTLRequest, opts: WriteBodyOptions = {}) =>
    write<LeaseWithToken>(`/api/v1/sessions/${encodeURIComponent(id)}/leases`, { method: 'POST', json: body, ...opts }),
  /** GET /api/v1/sessions/{id}/leases?limit&cursor → LeaseListResponse (hashes only) */
  sessionLeases: (id: string, params: { limit?: number; cursor?: string } = {}) =>
    request<LeaseListResponse>(`/api/v1/sessions/${encodeURIComponent(id)}/leases`, { query: params }),
  /** POST /api/v1/leases/{leaseId}:revoke {reason} → WriteResult<Lease> */
  revokeLease: (leaseId: string, reason: string, opts: WriteBodyOptions = {}) =>
    write<Lease>(`/api/v1/leases/${encodeURIComponent(leaseId)}:revoke`, { method: 'POST', json: { reason }, ...opts }),
  /** POST /api/v1/leases/{leaseId}:rotate {ttl} → WriteResult<LeaseWithToken> */
  rotateLease: (leaseId: string, body: LeaseTTLRequest, opts: WriteBodyOptions = {}) =>
    write<LeaseWithToken>(`/api/v1/leases/${encodeURIComponent(leaseId)}:rotate`, { method: 'POST', json: body, ...opts }),

  // ── Users and tokens (§9, rows 30–32) — absent from the pre-WP7 client ────
  /** GET /api/v1/users?limit&cursor → UserListResponse */
  listUsers: (params: { limit?: number; cursor?: string } = {}) =>
    request<UserListResponse>('/api/v1/users', { query: params }),
  /** PUT /api/v1/users/{id}/role {role, message} → WriteResult<User> */
  putUserRole: (id: string, body: RoleChangeRequest, opts: WriteBodyOptions = {}) =>
    write<User>(`/api/v1/users/${encodeURIComponent(id)}/role`, { method: 'PUT', json: body, ...opts }),
  /** GET /api/v1/users/{id}/tokens?limit&cursor → TokenListResponse (metadata only) */
  listUserTokens: (id: string, params: { limit?: number; cursor?: string } = {}) =>
    request<TokenListResponse>(`/api/v1/users/${encodeURIComponent(id)}/tokens`, { query: params }),
  /** POST /api/v1/users/{id}/tokens {name, role, expiresAt} → WriteResult<TokenCreateResult> (cleartext, once) */
  createUserToken: (id: string, body: TokenCreateRequest, opts: WriteBodyOptions = {}) =>
    write<TokenCreateResult>(`/api/v1/users/${encodeURIComponent(id)}/tokens`, {
      method: 'POST',
      json: body,
      ...opts,
    }),
  /** DELETE /api/v1/users/{id}/tokens/{tokenId} → 204 */
  deleteUserToken: (id: string, tokenId: string, opts: WriteBodyOptions = {}) =>
    write<void>(`/api/v1/users/${encodeURIComponent(id)}/tokens/${encodeURIComponent(tokenId)}`, {
      method: 'DELETE',
      ...opts,
    }),

  // ── Namespace grants (§9.2, index rows 41–43) — M8's tenancy seam ────────
  /**
   * GET /api/v1/users/{id}/namespaces?limit&cursor → NamespaceListResponse.
   * The grant rows store.Namespaces() holds for the user — the same set
   * `/api/v1/me` answers as `User.namespaces`, projected row by row.
   */
  namespaces: (id: string, params: { limit?: number; cursor?: string } = {}) =>
    request<NamespaceListResponse>(`/api/v1/users/${encodeURIComponent(id)}/namespaces`, { query: params }),
  /** POST /api/v1/users/{id}/namespaces {namespace, message} → WriteResult<NamespaceGrant> — grant one (idempotent Upsert). */
  addNamespace: (id: string, body: NamespaceGrantRequest, opts: WriteBodyOptions = {}) =>
    write<NamespaceGrant>(`/api/v1/users/${encodeURIComponent(id)}/namespaces`, { method: 'POST', json: body, ...opts }),
  /** DELETE /api/v1/users/{id}/namespaces/{namespace} → 204 — revoke one. */
  deleteNamespace: (id: string, namespace: string, opts: WriteBodyOptions = {}) =>
    write<void>(`/api/v1/users/${encodeURIComponent(id)}/namespaces/${encodeURIComponent(namespace)}`, {
      method: 'DELETE',
      ...opts,
    }),

  // ── Terminal sessions (§14 / M10, index rows 46–49) — the ts_ rows D5's store ──
  //    holds. The family WP106 landed; the terminal page reads it to resolve a
  //    machine's session and carries the row id across reloads.

  /** GET /api/v1/terminals?namespace&limit&cursor → TerminalSessionList. A member's rows are those of their granted namespaces. */
  listTerminals: (params: { namespace?: string; limit?: number; cursor?: string } = {}) =>
    request<TerminalSessionList>('/api/v1/terminals', { query: params }),
  /** POST /api/v1/terminals {machine, name?, namespace?} → 201, anyOf TerminalSession | DryRunResponse. The machine is the only required field; name and namespace derive when absent. */
  createTerminal: (body: TerminalSessionRequest, opts: WriteBodyOptions = {}) =>
    write<TerminalSession>('/api/v1/terminals', { method: 'POST', json: body, ...opts }),
  /** GET /api/v1/terminals/{id} → TerminalSession. 404 for a missing row and for a member whose grant set does not name its namespace. */
  getTerminal: (id: string) => request<TerminalSession>(`/api/v1/terminals/${encodeURIComponent(id)}`),
  /** DELETE /api/v1/terminals/{id} → 204 — kills the tmux session, then removes the row. */
  deleteTerminal: (id: string, opts: WriteBodyOptions = {}) =>
    write<void>(`/api/v1/terminals/${encodeURIComponent(id)}`, {
      method: 'DELETE',
      ...opts,
    }),

  // ── Audit (§10, row 33) ───────────────────────────────────────────────────
  /** GET /api/v1/audit?actor&session&action&from&to&limit&cursor → AuditListResponse */
  audit: (
    params: { actor?: string; session?: string; action?: string; from?: string; to?: string; limit?: number; cursor?: string } = {},
  ) => request<AuditListResponse>('/api/v1/audit', { query: params }),

  // ── Metrics proxy (§11, row 34) ───────────────────────────────────────────
  /** GET /api/v1/query?query&time → QueryResult */
  query: (q: string, time?: string) => request<QueryResult>('/api/v1/query', { query: { query: q, time } }),
  /** GET /api/v1/query_range?query&start&end&step → QueryResult */
  queryRange: (q: string, start: string, end: string, step = '60s') =>
    request<QueryResult>('/api/v1/query_range', { query: { query: q, start, end, step } }),

  // ── Secrets (§12, row 35) — the audited reveal ────────────────────────────
  /** POST /api/v1/sessions/{id}/secrets/{key}:reveal {reason} → RevealResult */
  revealSecret: (sessionId: string, key: string, reason: string) =>
    request<RevealResult>(`/api/v1/sessions/${encodeURIComponent(sessionId)}/secrets/${encodeURIComponent(key)}:reveal`, {
      method: 'POST',
      json: { reason },
    }),

  // ── WebSocket streams (§13, rows 36–38) ───────────────────────────────────
  /**
   * ws(s)://host/api/v1/ws/{stream}?… — same origin as REST, cookie carries auth.
   * The query params are exactly the spec's per channel:
   *   live  → resume, since
   *   logs  → session (required), container, tail, since, previous
   *   exec  → session (required), container   (cols/rows travel in the resize frame)
   */
  wsUrl: (stream: 'live' | 'logs' | 'exec', query: Record<string, QueryValue> = {}) => {
    const qs = new URLSearchParams();
    for (const [k, v] of Object.entries(query)) if (v !== undefined && v !== null) qs.set(k, String(v));
    return `${wsBase()}${API_BASE}/ws/${stream}${qs.size ? '?' + qs.toString() : ''}`;
  },
};

/** Human name for a known error code — the SPA names the failing thing (§1.3, §5). */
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
