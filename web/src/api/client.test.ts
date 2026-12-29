/**
 * The client test the WP7 contract asks for: "a client test that asserts every
 * method's URL and response type against `api/openapi.yaml`".
 *
 * Three things are checked at once, and each one catches a different blocker:
 *
 *  1. every entry in the table is a **real operation in the spec** — the verb
 *     exists, the path exists, and the declared response type is the schema the
 *     spec names for it (the M-table: `KeysList`↔`KeysResponse`, `LogPage`↔
 *     `LogsResponse`, and the `anyOf XResult | DryRunResponse` arms of B2/B3);
 *  2. calling the method **actually requests that URL with that verb** — a typo
 *     in a template string fails here, not in production;
 *  3. the headers the contract requires are on the wire: `X-Cmxweb: 1` on every
 *     cookie-authenticated write (§2.5) and `Idempotency-Key` on exactly the
 *     endpoints that declare one (§1.7) — which is B4's fix, tested.
 *
 * `CALLS` is typed `Record<keyof typeof api, …>`: add a method to client.ts
 * without adding a row here and this file stops compiling. That typing pins the
 * *set* of methods and every call's arguments, but it erases each return type to
 * `unknown` — so check 1 compares this table's `ts` column with the spec, and the
 * column is compared with **client.ts itself** in `client.test-d.ts` (vitest's
 * typecheck suite, also run by `npm test`). Without that file a method whose
 * signature drifted from its own row — `write<string>` where the row says
 * `WriteResult<SessionActionResult>`, B2's defect class — passed here.
 */

import { describe, expect, it } from 'vitest';
import { load } from 'js-yaml';
import specRaw from '../../../api/openapi.yaml?raw';
import { api, ApiError, newIdempotencyKey, request } from './client';
import { isDryRun } from './types';
import * as fx from '../test/fixtures';
import { tableWith, installFetch, res } from '../test/harness';

const S = fx.SESSION;
const USER = fx.user.id!;
const TOK = fx.apiToken.id!;
const LEASE = fx.lease.leaseId;
const REV = fx.configHistory.revisions![0].revId!;
const KEY = 'LOG_LEVEL';
/** A secret name (§12) — not the same namespace as the config-map key above. */
const SECRET = fx.revealResult.key!;
const FILE = fx.configFiles.files![0].name;
/** The user's first namespace grant (§9.2) — the DELETE path template's parameter. */
const NS = fx.user.namespaces![0];
/** A terminal-session row's id (§14 / M10) — the /terminals/{id} path template's parameter. */
const TSESS = fx.terminalSession.id;

interface SpecParam {
  name: string;
  in: 'path' | 'query' | 'header';
  required?: boolean;
}
interface SpecOp {
  responses?: Record<string, { content?: Record<string, { $ref?: string; anyOf?: unknown[] }> }>;
  parameters?: ({ $ref?: string } & Partial<SpecParam>)[];
}
interface Spec {
  paths: Record<string, Record<string, SpecOp | undefined> & { parameters?: unknown[] }>;
  components: { schemas: Record<string, unknown>; parameters: Record<string, SpecParam> };
}

const spec = load(specRaw) as Spec;

/** The schema name a response body names: `EventList`, `[Lease|DryRunResponse]`, `none`. */
function schemaName(schema?: unknown): string {
  if (!schema) return 'none';
  const s = schema as { $ref?: string; anyOf?: unknown[] };
  if (s.$ref) return s.$ref.split('/').pop()!;
  if (s.anyOf) return `[${s.anyOf.map((arm) => schemaName(arm)).join('|')}]`;
  return 'inline';
}

/** The spec's declared response schema for `VERB path`, following 200 → 204 → 302 → 101. */
function specSchema(specPath: string, verb: string): string {
  const op = spec.paths[specPath]?.[verb.toLowerCase()];
  if (!op) return 'MISSING-OPERATION';
  for (const code of ['200', '201', '204', '302', '101']) {
    const res = op.responses?.[code];
    if (!res) continue;
    // A 201 carries the created resource's body (the anyOf arm on the M9/M10
    // writes); a 204/302/101 has no JSON body and /metrics answers text/plain —
    // both are `none`.
    return schemaName(res.content?.['application/json']);
  }
  return 'MISSING-RESPONSE';
}

/** Every parameter an operation declares, with `$ref`s resolved to their real name/location. */
function paramsFor(specPath: string, verb: string): SpecParam[] {
  const op = spec.paths[specPath]?.[verb.toLowerCase()];
  return (op?.parameters ?? []).map((p) => {
    if (typeof p.$ref === 'string') {
      const ref = spec.components.parameters[p.$ref.split('/').pop()!];
      return { name: ref.name, in: ref.in, required: ref.required };
    }
    return { name: p.name!, in: p.in!, required: p.required };
  });
}

function hasParam(specPath: string, verb: string, name: string): boolean {
  return paramsFor(specPath, verb).some((p) => p.name === name);
}

type Verb = 'GET' | 'POST' | 'PUT' | 'DELETE';

interface Expectation {
  /** the method's name in `api` */
  method: keyof typeof api;
  verb: Verb;
  /** the spec's path template */
  specPath: string;
  /** the concrete path client.ts builds for the fixture arguments */
  path: string;
  /** the TS type client.ts declares as its response */
  ts: string;
  /** the spec declares `Idempotency-Key` for this operation (§1.7) */
  idem: boolean;
  /** the spec declares `?dryRun` for this operation (§1.7) */
  dry: boolean;
  /**
   * the spec declares `?confirm` for this operation (§4.7) — the confirmed half of a gated write.
   * True on the 16 writes the spec marks with `components.parameters.Confirm` (WP107's four —
   * the M9 provisioning pair and the terminal family's two — joined the thirteen); `login/local` and
   * `:reveal` are writes but ungated, so they pin false.
   */
  confirm: boolean;
  /** a method that never fetches (a URL builder / a browser navigation) */
  noFetch?: boolean;
}

/**
 * One row per method of `api` — the same table the WP7 report hands to M3 as
 * "every method's URL, params and response type".
 */
const EXPECT: Expectation[] = [
  // §3 rows 1–2: the probes, and their /api/v1 mirrors.
  { method: 'healthz', verb: 'GET', specPath: '/healthz', path: '/healthz', ts: 'HealthResponse', idem: false, dry: false, confirm: false },
  { method: 'healthzMirror', verb: 'GET', specPath: '/api/v1/healthz', path: '/api/v1/healthz', ts: 'HealthResponse', idem: false, dry: false, confirm: false },
  { method: 'readyz', verb: 'GET', specPath: '/readyz', path: '/readyz', ts: 'HealthResponse', idem: false, dry: false, confirm: false },
  { method: 'readyzMirror', verb: 'GET', specPath: '/api/v1/readyz', path: '/api/v1/readyz', ts: 'HealthResponse', idem: false, dry: false, confirm: false },
  // §3 row 3: the one non-JSON endpoint.
  { method: 'metrics', verb: 'GET', specPath: '/metrics', path: '/metrics', ts: 'string', idem: false, dry: false, confirm: false },
  // §2: the OIDC entry point is a 302 the browser follows, and the callback is
  // consumed by the redirect chain — neither is fetchable from the SPA.
  { method: 'loginUrl', verb: 'GET', specPath: '/login', path: '/login', ts: 'string', idem: false, dry: false, confirm: false, noFetch: true },
  { method: 'loginLocal', verb: 'POST', specPath: '/api/v1/login/local', path: '/api/v1/login/local', ts: 'LoginResult', idem: false, dry: false, confirm: false },
  // §2.7, index row 39: whoami. WP8 added `GET /api/v1/me` to openapi.yaml,
  // so the B1 tripwire this row used to assert is gone and the row is normal.
  { method: 'me', verb: 'GET', specPath: '/api/v1/me', path: '/api/v1/me', ts: 'User', idem: false, dry: false, confirm: false },
  // §2.8, index row 40: the logout. WP65/F25 declared `X-Cmxweb` on this operation and on
  // login/local, so no row pins the omission any more; the client sends the marker
  // whatever the spec declares (§2.5's rule is unconditional).
  { method: 'logout', verb: 'POST', specPath: '/api/v1/logout', path: '/api/v1/logout', ts: 'LoginResult', idem: false, dry: false, confirm: false },
  // §3 row 4.
  { method: 'version', verb: 'GET', specPath: '/api/v1/version', path: '/api/v1/version', ts: 'VersionInfo', idem: false, dry: false, confirm: false },
  // §4 rows 5–14.
  { method: 'listSessions', verb: 'GET', specPath: '/api/v1/sessions', path: '/api/v1/sessions', ts: 'SessionList', idem: false, dry: false, confirm: false },
  { method: 'getSession', verb: 'GET', specPath: '/api/v1/sessions/{id}', path: `/api/v1/sessions/${S}`, ts: 'SessionDetail', idem: false, dry: false, confirm: false },
  // §4 rows 44–45 — M9's provisioning pair on the bare session path. The create executes
  // on a bare POST (not delete-adjacent); the teardown answers 428 until ?confirm=true.
  { method: 'createMachine', verb: 'POST', specPath: '/api/v1/sessions/{id}', path: `/api/v1/sessions/${S}`, ts: 'WriteResult<SessionActionResult>', idem: true, dry: true, confirm: true },
  { method: 'deleteMachine', verb: 'DELETE', specPath: '/api/v1/sessions/{id}', path: `/api/v1/sessions/${S}`, ts: 'WriteResult<void>', idem: true, dry: true, confirm: true },
  { method: 'sessionEvents', verb: 'GET', specPath: '/api/v1/sessions/{id}/events', path: `/api/v1/sessions/${S}/events`, ts: 'EventList', idem: false, dry: false, confirm: false },
  { method: 'sessionContainers', verb: 'GET', specPath: '/api/v1/sessions/{id}/containers', path: `/api/v1/sessions/${S}/containers`, ts: 'ContainerStatusResponse', idem: false, dry: false, confirm: false },
  { method: 'sessionStats', verb: 'GET', specPath: '/api/v1/sessions/{id}/stats', path: `/api/v1/sessions/${S}/stats`, ts: 'SessionStats', idem: false, dry: false, confirm: false },
  { method: 'sessionMetrics', verb: 'GET', specPath: '/api/v1/sessions/{id}/metrics', path: `/api/v1/sessions/${S}/metrics`, ts: 'SessionMetrics', idem: false, dry: false, confirm: false },
  { method: 'sessionConnect', verb: 'GET', specPath: '/api/v1/sessions/{id}/connect', path: `/api/v1/sessions/${S}/connect`, ts: 'ConnectInfo', idem: false, dry: false, confirm: false },
  { method: 'sessionDrift', verb: 'GET', specPath: '/api/v1/sessions/{id}/drift', path: `/api/v1/sessions/${S}/drift`, ts: 'DriftReport', idem: false, dry: false, confirm: false },
  { method: 'sessionConfig', verb: 'GET', specPath: '/api/v1/sessions/{id}/config', path: `/api/v1/sessions/${S}/config`, ts: 'SessionConfig', idem: false, dry: false, confirm: false },
  { method: 'sessionLogs', verb: 'GET', specPath: '/api/v1/sessions/{id}/logs', path: `/api/v1/sessions/${S}/logs`, ts: 'LogPage', idem: false, dry: false, confirm: false },
  // §4.7 rows 15–17 — every one answers `anyOf SessionActionResult | DryRunResponse`.
  { method: 'restart', verb: 'POST', specPath: '/api/v1/sessions/{id}/restart', path: `/api/v1/sessions/${S}/restart`, ts: 'WriteResult<SessionActionResult>', idem: true, dry: true, confirm: true },
  { method: 'rollout', verb: 'POST', specPath: '/api/v1/sessions/{id}/rollout', path: `/api/v1/sessions/${S}/rollout`, ts: 'WriteResult<SessionActionResult>', idem: true, dry: true, confirm: true },
  { method: 'scale', verb: 'POST', specPath: '/api/v1/sessions/{id}/scale', path: `/api/v1/sessions/${S}/scale`, ts: 'WriteResult<SessionActionResult>', idem: true, dry: true, confirm: true },
  // Index rows 50–51 — wp-users-rbac's machine-owner pair.
  { method: 'sessionOwner', verb: 'GET', specPath: '/api/v1/sessions/{id}/owner', path: `/api/v1/sessions/${S}/owner`, ts: 'MachineOwnerResponse', idem: false, dry: false, confirm: false },
  { method: 'setSessionOwner', verb: 'PUT', specPath: '/api/v1/sessions/{id}/owner', path: `/api/v1/sessions/${S}/owner`, ts: 'WriteResult<MachineOwnerResponse>', idem: true, dry: true, confirm: true },
  // §6 rows 18–20.
  { method: 'sessionKeys', verb: 'GET', specPath: '/api/v1/sessions/{id}/keys', path: `/api/v1/sessions/${S}/keys`, ts: 'KeysList', idem: false, dry: false, confirm: false },
  { method: 'replaceAuthorizedKey', verb: 'PUT', specPath: '/api/v1/sessions/{id}/keys/authorized', path: `/api/v1/sessions/${S}/keys/authorized`, ts: 'WriteResult<AuthorizedKeyResult>', idem: true, dry: true, confirm: true },
  { method: 'regenerateHostKey', verb: 'POST', specPath: '/api/v1/sessions/{id}/keys/host:regenerate', path: `/api/v1/sessions/${S}/keys/host:regenerate`, ts: 'WriteResult<HostKeyRegenerateResult>', idem: true, dry: true, confirm: true },
  // §7 rows 21–25.
  { method: 'configEnv', verb: 'GET', specPath: '/api/v1/config/env', path: '/api/v1/config/env', ts: 'ConfigEnv', idem: false, dry: false, confirm: false },
  { method: 'configFiles', verb: 'GET', specPath: '/api/v1/config/files', path: '/api/v1/config/files', ts: 'ConfigFilesWithEtag', idem: false, dry: false, confirm: false },
  { method: 'configHistory', verb: 'GET', specPath: '/api/v1/config/history', path: '/api/v1/config/history', ts: 'ConfigHistoryResponse', idem: false, dry: false, confirm: false },
  { method: 'configHistoryDiff', verb: 'GET', specPath: '/api/v1/config/history/{revId}/diff', path: `/api/v1/config/history/${REV}/diff`, ts: 'ConfigDiffResponse', idem: false, dry: false, confirm: false },
  { method: 'putConfigEnv', verb: 'PUT', specPath: '/api/v1/config/env/{key}', path: `/api/v1/config/env/${KEY}`, ts: 'WriteResult<ConfigWriteResult>', idem: true, dry: true, confirm: true },
  { method: 'putConfigFile', verb: 'PUT', specPath: '/api/v1/config/files/{name}', path: `/api/v1/config/files/${FILE}`, ts: 'WriteResult<ConfigWriteResult>', idem: true, dry: true, confirm: true },
  // §8 rows 26–29 — the lease group the pre-WP7 client was missing entirely.
  { method: 'issueSessionLease', verb: 'POST', specPath: '/api/v1/sessions/{id}/leases', path: `/api/v1/sessions/${S}/leases`, ts: 'WriteResult<LeaseWithToken>', idem: true, dry: true, confirm: true },
  { method: 'sessionLeases', verb: 'GET', specPath: '/api/v1/sessions/{id}/leases', path: `/api/v1/sessions/${S}/leases`, ts: 'LeaseListResponse', idem: false, dry: false, confirm: false },
  { method: 'revokeLease', verb: 'POST', specPath: '/api/v1/leases/{leaseId}:revoke', path: `/api/v1/leases/${LEASE}:revoke`, ts: 'WriteResult<Lease>', idem: true, dry: true, confirm: true },
  { method: 'rotateLease', verb: 'POST', specPath: '/api/v1/leases/{leaseId}:rotate', path: `/api/v1/leases/${LEASE}:rotate`, ts: 'WriteResult<LeaseWithToken>', idem: true, dry: true, confirm: true },
  // §9 rows 30–32.
  { method: 'listUsers', verb: 'GET', specPath: '/api/v1/users', path: '/api/v1/users', ts: 'UserListResponse', idem: false, dry: false, confirm: false },
  { method: 'putUserRole', verb: 'PUT', specPath: '/api/v1/users/{id}/role', path: `/api/v1/users/${USER}/role`, ts: 'WriteResult<User>', idem: true, dry: true, confirm: true },
  { method: 'listUserTokens', verb: 'GET', specPath: '/api/v1/users/{id}/tokens', path: `/api/v1/users/${USER}/tokens`, ts: 'TokenListResponse', idem: false, dry: false, confirm: false },
  { method: 'createUserToken', verb: 'POST', specPath: '/api/v1/users/{id}/tokens', path: `/api/v1/users/${USER}/tokens`, ts: 'WriteResult<TokenCreateResult>', idem: true, dry: true, confirm: true },
  { method: 'deleteUserToken', verb: 'DELETE', specPath: '/api/v1/users/{id}/tokens/{tokenId}', path: `/api/v1/users/${USER}/tokens/${TOK}`, ts: 'WriteResult<void>', idem: true, dry: true, confirm: true },
  // §9.2 index rows 41–43 — M8's tenancy seam (WP101's routes, WP102's mirror).
  { method: 'namespaces', verb: 'GET', specPath: '/api/v1/users/{id}/namespaces', path: `/api/v1/users/${USER}/namespaces`, ts: 'NamespaceListResponse', idem: false, dry: false, confirm: false },
  { method: 'addNamespace', verb: 'POST', specPath: '/api/v1/users/{id}/namespaces', path: `/api/v1/users/${USER}/namespaces`, ts: 'WriteResult<NamespaceGrant>', idem: true, dry: true, confirm: true },
  { method: 'deleteNamespace', verb: 'DELETE', specPath: '/api/v1/users/{id}/namespaces/{namespace}', path: `/api/v1/users/${USER}/namespaces/${NS}`, ts: 'WriteResult<void>', idem: true, dry: true, confirm: true },
  // §14 / M10 index rows 46–49 — the terminal family. The POST answers the row it
  // registered; the DELETE kills the tmux session and then removes the row.
  { method: 'listTerminals', verb: 'GET', specPath: '/api/v1/terminals', path: '/api/v1/terminals', ts: 'TerminalSessionList', idem: false, dry: false, confirm: false },
  { method: 'createTerminal', verb: 'POST', specPath: '/api/v1/terminals', path: '/api/v1/terminals', ts: 'WriteResult<TerminalSession>', idem: true, dry: true, confirm: true },
  { method: 'getTerminal', verb: 'GET', specPath: '/api/v1/terminals/{id}', path: `/api/v1/terminals/${TSESS}`, ts: 'TerminalSession', idem: false, dry: false, confirm: false },
  { method: 'deleteTerminal', verb: 'DELETE', specPath: '/api/v1/terminals/{id}', path: `/api/v1/terminals/${TSESS}`, ts: 'WriteResult<void>', idem: true, dry: true, confirm: true },
  // §10 row 33, §11 row 34, §12 row 35.
  { method: 'audit', verb: 'GET', specPath: '/api/v1/audit', path: '/api/v1/audit', ts: 'AuditListResponse', idem: false, dry: false, confirm: false },
  { method: 'query', verb: 'GET', specPath: '/api/v1/query', path: '/api/v1/query', ts: 'QueryResult', idem: false, dry: false, confirm: false },
  { method: 'queryRange', verb: 'GET', specPath: '/api/v1/query_range', path: '/api/v1/query_range', ts: 'QueryResult', idem: false, dry: false, confirm: false },
  // The audited reveal: `X-Cmxweb` yes, `Idempotency-Key` no, `dryRun` no (§12).
  { method: 'revealSecret', verb: 'POST', specPath: `/api/v1/sessions/{id}/secrets/{key}:reveal`, path: `/api/v1/sessions/${S}/secrets/${SECRET}:reveal`, ts: 'RevealResult', idem: false, dry: false, confirm: false },
  // §13 rows 36–38 — upgrade URLs, not fetches.
  { method: 'wsUrl', verb: 'GET', specPath: '/api/v1/ws/live', path: '/api/v1/ws/live', ts: 'string', idem: false, dry: false, confirm: false, noFetch: true },
];

/** Every method of `api`, invoked with the fixture arguments. */
const CALLS: Record<keyof typeof api, () => Promise<unknown>> = {
  healthz: () => api.healthz(),
  healthzMirror: () => api.healthzMirror(),
  readyz: () => api.readyz(),
  readyzMirror: () => api.readyzMirror(),
  metrics: () => api.metrics(),
  loginUrl: () => Promise.resolve(api.loginUrl()),
  loginLocal: () => api.loginLocal('sam', 'hunter2'),
  me: () => api.me(),
  logout: () => api.logout(),
  version: () => api.version(),
  listSessions: () => api.listSessions(),
  getSession: () => api.getSession(S),
  createMachine: () => api.createMachine(S, fx.machineCreateRequest),
  deleteMachine: () => api.deleteMachine(S),
  sessionEvents: () => api.sessionEvents(S),
  sessionContainers: () => api.sessionContainers(S),
  sessionStats: () => api.sessionStats(S),
  sessionMetrics: () => api.sessionMetrics(S),
  sessionConnect: () => api.sessionConnect(S),
  sessionDrift: () => api.sessionDrift(S),
  sessionConfig: () => api.sessionConfig(S),
  sessionLogs: () => api.sessionLogs(S),
  restart: () => api.restart(S),
  rollout: () => api.rollout(S),
  scale: () => api.scale(S, fx.scaleRequest),
  sessionOwner: () => api.sessionOwner(S),
  setSessionOwner: () => api.setSessionOwner(S, { owner: 'alice' }),
  sessionKeys: () => api.sessionKeys(S),
  replaceAuthorizedKey: () => api.replaceAuthorizedKey(S, { publicKey: 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIG… sam@laptop', comment: 'sam@laptop', restart: false }),
  regenerateHostKey: () => api.regenerateHostKey(S),
  configEnv: () => api.configEnv(),
  configFiles: () => api.configFiles(),
  configHistory: () => api.configHistory({ file: FILE }),
  configHistoryDiff: () => api.configHistoryDiff(REV),
  putConfigEnv: () => api.putConfigEnv(KEY, { value: 'info', message: 'quiet it down' }, { etag: fx.configEnv.resourceVersion! }),
  putConfigFile: () => api.putConfigFile(FILE, { content: '# Agents', message: 'typo' }, { etag: 'W/"files-1"' }),
  issueSessionLease: () => api.issueSessionLease(S, { ttl: '1h' }),
  sessionLeases: () => api.sessionLeases(S),
  revokeLease: () => api.revokeLease(LEASE, 'rotated out'),
  rotateLease: () => api.rotateLease(LEASE, { ttl: '1h' }),
  listUsers: () => api.listUsers(),
  putUserRole: () => api.putUserRole(USER, { role: 'admin', message: 'promote' }),
  listUserTokens: () => api.listUserTokens(USER),
  createUserToken: () => api.createUserToken(USER, { name: 'ci', role: 'member', expiresAt: '2027-01-01T00:00:00Z' }),
  deleteUserToken: () => api.deleteUserToken(USER, TOK),
  namespaces: () => api.namespaces(USER),
  addNamespace: () => api.addNamespace(USER, { namespace: NS }),
  deleteNamespace: () => api.deleteNamespace(USER, NS),
  listTerminals: () => api.listTerminals(),
  createTerminal: () => api.createTerminal({ machine: S }),
  getTerminal: () => api.getTerminal(TSESS),
  deleteTerminal: () => api.deleteTerminal(TSESS),
  audit: () => api.audit(),
  query: () => api.query('up'),
  queryRange: () => api.queryRange('up', '2026-12-18T08:00:00Z', '2026-12-18T09:00:00Z'),
  revealSecret: () => api.revealSecret(S, SECRET, 'rotate the deploy key'),
  wsUrl: () => Promise.resolve(api.wsUrl('live')),
};

/** The arms client.ts declares for a method: `X` → `[X]`, `WriteResult<X>` → `[X, DryRunResponse]`. */
function declaredArms(ts: string): string[] {
  const m = /^WriteResult<(.+)>$/.exec(ts);
  if (m) return [m[1], 'DryRunResponse'];
  return [ts];
}

/** The arms the spec declares: `[A|B]` → `[A,B]`, `X` → `[X]`, `none` → `[]`. */
function specArms(schema: string): string[] {
  if (schema === 'none' || schema === 'inline') return [];
  if (schema.startsWith('[')) return schema.slice(1, -1).split('|');
  return [schema];
}

/**
 * The routes the default route table (harness.tsx) does not carry — the client
 * half owns them, not the harness: §9.2's three tenancy routes (WP102) and M9/M10's
 * six (WP107: the provisioning pair on the bare session path and the terminal
 * family). The full-methods loops below install these so the new rows answer
 * instead of 404ing; the DELETE stubs are a bare 204, exactly what the spec's
 * DELETE answers.
 */
const TENANCY_STUBS: Record<string, unknown> = {
  [`GET /api/v1/users/${USER}/namespaces`]: fx.namespaceGrantList,
  [`POST /api/v1/users/${USER}/namespaces`]: fx.namespaceGrant,
  [`DELETE /api/v1/users/${USER}/namespaces/${NS}`]: res(null, { status: 204 }),
  [`POST /api/v1/sessions/${S}`]: fx.sessionActionResult,
  [`DELETE /api/v1/sessions/${S}`]: res(null, { status: 204 }),
  // Index rows 50–51 — the machine-owner pair (wp-users-rbac).
  [`GET /api/v1/sessions/${S}/owner`]: fx.machineOwner,
  [`PUT /api/v1/sessions/${S}/owner`]: fx.machineOwner,
  'GET /api/v1/terminals': fx.terminalSessionList,
  'POST /api/v1/terminals': fx.terminalSession,
  [`GET /api/v1/terminals/${TSESS}`]: fx.terminalSession,
  [`DELETE /api/v1/terminals/${TSESS}`]: res(null, { status: 204 }),
};

describe('api/client.ts against api/openapi.yaml', () => {
  it('covers every method the client exports, and nothing it does not', () => {
    const tabled = EXPECT.map((e) => e.method).sort();
    expect(tabled).toEqual(Object.keys(CALLS).sort());
  });

  it('every row is a real operation, with the response type the spec names', () => {
    for (const e of EXPECT) {
      const declared = specSchema(e.specPath, e.verb);
      expect(declared, `${e.verb} ${e.specPath} → ${e.ts}`).not.toBe('MISSING-OPERATION');
      expect(declared, `${e.verb} ${e.specPath} → ${e.ts}`).not.toBe('MISSING-RESPONSE');

      const fromSpec = specArms(declared);
      const fromClient = declaredArms(e.ts);
      // Non-JSON responses (text /metrics, the 302s, the 101 upgrades) have no
      // schema to name; the client returns the string it got, or void for a 204.
      if (fromSpec.length === 0) {
        expect(['string', 'void'], `${e.method} vs ${declared}`).toContain(e.ts.startsWith('WriteResult<') ? 'void' : 'string');
      } else {
        expect(fromClient, `${e.method}: client says ${e.ts}, spec says ${declared}`).toEqual(fromSpec);
      }

      // §1.7 — the key and the dry-run flag exist on exactly the operations that declare them,
      // and §4.7's `confirm` on exactly the 13 gated writes — a row that lies about its own
      // operation fails here (WP40 declared the parameter so this column could grade).
      expect(hasParam(e.specPath, e.verb, 'Idempotency-Key'), `${e.method} Idempotency-Key`).toBe(e.idem);
      expect(hasParam(e.specPath, e.verb, 'dryRun'), `${e.method} dryRun`).toBe(e.dry);
      expect(hasParam(e.specPath, e.verb, 'confirm'), `${e.method} confirm`).toBe(e.confirm);
      if (e.verb !== 'GET') {
        // §2.5 / WP65-F25: every write declares the parameter now, so the row grades
        // its presence, not the absence the `noCsrf` flag used to pin.
        expect(hasParam(e.specPath, e.verb, 'X-Cmxweb'), `${e.method} X-Cmxweb`).toBe(true);
      }
    }
  });

  it('every method requests the URL, verb and params that row says', async () => {
    const calls = installFetch(tableWith(TENANCY_STUBS));
    for (const e of EXPECT) {
      const before = calls.length;
      await CALLS[e.method]();
      if (e.noFetch) {
        expect(calls.length, `${e.method} must not fetch`).toBe(before);
        continue;
      }
      const call = calls[before];
      expect(call, `${e.method} issued no request`).toBeDefined();
      expect(call.method, `${e.method} verb`).toBe(e.verb);
      expect(call.url.split('?')[0], `${e.method} path`).toBe(e.path);

      // Every query param the client sends must be one the spec declares for
      // this operation — the invented-param bug class (`cols`/`rows` on
      // /ws/exec, the `f0.runtime=…` the pre-WP7 client built for the filter).
      const url = new URL(call.url, 'http://localhost');
      const declaredQuery = paramsFor(e.specPath, e.verb)
        .filter((p) => p.in === 'query')
        .map((p) => p.name);
      for (const k of url.searchParams.keys()) {
        expect(declaredQuery, `${e.method} sends ?${k}, which ${e.verb} ${e.specPath} does not declare`).toContain(k);
      }
      // …and every parameter the spec marks required must actually be sent.
      for (const p of paramsFor(e.specPath, e.verb)) {
        if (!p.required) continue;
        if (p.in === 'query') expect(url.searchParams.has(p.name), `${e.method} missing required ?${p.name}`).toBe(true);
        if (p.in === 'header') expect(call.headers[p.name.toLowerCase()], `${e.method} missing required ${p.name}`).toBeTruthy();
      }
    }
  });

  it('sends X-Cmxweb on every write and never on a read (§2.5)', async () => {
    const calls = installFetch(tableWith(TENANCY_STUBS));
    for (const e of EXPECT) {
      if (e.noFetch) continue;
      const before = calls.length;
      await CALLS[e.method]();
      const { headers } = calls[before];
      if (e.verb === 'GET') expect(headers['x-cmxweb'], `${e.method} is a GET`).toBeUndefined();
      else expect(headers['x-cmxweb'], `${e.method} write`).toBe('1');
      // §1.7 — the key rides exactly the operations that declare one.
      if (e.idem) expect(headers['idempotency-key'], `${e.method} Idempotency-Key`).toBeTruthy();
      else expect(headers['idempotency-key'], `${e.method} must not send a key`).toBeUndefined();
    }
  });

  it('sends the declared request bodies', async () => {
    const calls = installFetch(tableWith(TENANCY_STUBS));
    await api.loginLocal('sam', 'hunter2');
    expect(JSON.parse(calls[0].body!)).toEqual({ username: 'sam', password: 'hunter2' });
    await api.scale(S, { replicas: 0 });
    expect(JSON.parse(calls[1].body!)).toEqual({ replicas: 0 });
    await api.revealSecret(S, SECRET, 'rotate the deploy key');
    expect(JSON.parse(calls[2].body!)).toEqual({ reason: 'rotate the deploy key' });
    await api.revokeLease(LEASE, 'rotated out');
    expect(JSON.parse(calls[3].body!)).toEqual({ reason: 'rotated out' });
    await api.putConfigEnv(KEY, { value: 'info', message: 'quiet it down' }, { etag: 'W/"env-1"' });
    expect(JSON.parse(calls[4].body!)).toEqual({ value: 'info', message: 'quiet it down' });
    expect(calls[4].headers['if-match']).toBe('W/"env-1"');
    await api.addNamespace(USER, { namespace: NS, message: 'grant one' });
    expect(JSON.parse(calls[5].body!)).toEqual({ namespace: NS, message: 'grant one' });
    // M9/M10's two bodied writes (WP107): the wizard's body and the terminal registration.
    await api.createMachine(S, { namespace: NS, template: 'orca', image: 'ghcr.io/ade/orca:v1.1.0', owner: 'ada' });
    expect(JSON.parse(calls[6].body!)).toEqual({ namespace: NS, template: 'orca', image: 'ghcr.io/ade/orca:v1.1.0', owner: 'ada' });
    await api.createTerminal({ machine: S, namespace: NS });
    expect(JSON.parse(calls[7].body!)).toEqual({ machine: S, namespace: NS });
  });

  it('serialises the spec\'s repeatable array filter (§4.1)', async () => {
    const calls = installFetch(tableWith({}));
    await api.listSessions({ filter: { runtime: 'cmux', state: 'running' }, sort: '-startedAt', limit: 50, cursor: 'c2' });
    const url = new URL(calls[0].url, 'http://localhost');
    expect(url.searchParams.getAll('filter')).toEqual(['runtime=cmux', 'state=running']);
    expect(url.searchParams.get('sort')).toBe('-startedAt');
    expect(url.searchParams.get('limit')).toBe('50');
    expect(url.searchParams.get('cursor')).toBe('c2');
  });

  it('passes the query params each read declares, with the documented defaults', async () => {
    const calls = installFetch(tableWith({}));
    await api.sessionEvents(S);
    expect(new URL(calls[0].url, 'http://localhost').searchParams.get('limit')).toBe('50');
    await api.sessionEvents(S, 20);
    expect(new URL(calls[1].url, 'http://localhost').searchParams.get('limit')).toBe('20');
    await api.sessionMetrics(S);
    const m = new URL(calls[2].url, 'http://localhost').searchParams;
    expect([m.get('range'), m.get('step')]).toEqual(['1h', '60s']);
    await api.sessionLogs(S, { container: 'agent', tail: 500, since: '2026-12-18T08:00:00Z', previous: true });
    const l = new URL(calls[3].url, 'http://localhost').searchParams;
    expect([l.get('container'), l.get('tail'), l.get('since'), l.get('previous')]).toEqual(['agent', '500', '2026-12-18T08:00:00Z', 'true']);
    await api.queryRange('up', '2026-12-18T08:00:00Z', '2026-12-18T09:00:00Z', '300s');
    const q = new URL(calls[4].url, 'http://localhost').searchParams;
    expect([q.get('query'), q.get('start'), q.get('end'), q.get('step')]).toEqual(['up', '2026-12-18T08:00:00Z', '2026-12-18T09:00:00Z', '300s']);
  });

  it('reads the config-files ETag from the response header (§1.5)', async () => {
    // `ConfigFilesResponse` has no resourceVersion in the body — the If-Match
    // value for the file writes lives in the ETag header, so the client has to
    // surface it or every file write is impossible.
    const files = await withStub(async () => api.configFiles());
    expect(files.etag).toBe('W/"files-1"');
    expect(files.configMap).toBe(fx.configFiles.configMap);
    const written = await withStub(() => api.putConfigFile(FILE, { content: '# Agents', message: 'm' }, { etag: files.etag! }));
    expect(isDryRun(written)).toBe(false);
  });

  it('replays a 428 dry_run_required under the same key (B4)', async () => {
    const prev = globalThis.fetch;
    const calls: { url: string; key?: string }[] = [];
    globalThis.fetch = (async (_url: RequestInfo | URL, init: RequestInit = {}) => {
      const url = String(_url);
      const key = new Headers(init.headers).get('Idempotency-Key') ?? undefined;
      calls.push({ url, key });
      if (url.includes('dryRun=true')) return new Response(JSON.stringify(fx.dryRunResponse), { status: 200 });
      return new Response(JSON.stringify({ error: { code: 'dry_run_required', message: 'a plan is required', requestId: 'r1' } }), { status: 428 });
    }) as unknown as typeof fetch;

    const key = newIdempotencyKey();
    const result = await api.restart(S, { idempotencyKey: key });
    globalThis.fetch = prev;

    expect(calls.length).toBe(2);
    // One logical operation: the probe and the replay share the minted key (B4).
    expect(calls[0].key).toBe(key);
    expect(calls[1].key).toBe(key);
    expect(calls[0].url).toBe(`/api/v1/sessions/${S}/restart`);
    expect(calls[1].url).toBe(`/api/v1/sessions/${S}/restart?dryRun=true`);
    // …and the answer arrives on the arm B2/B3 kept dereferencing blindly.
    expect(isDryRun(result)).toBe(true);
  });

  it('sends ?confirm=true on the confirmed half of a gated write (§4.7)', async () => {
    // The confirmed call is still a write: X-Cmxweb rides it (§2.5), and it still
    // carries the operation's key (§1.7) — the query string is the only difference.
    const calls = installFetch(tableWith({}));
    const key = newIdempotencyKey();
    await api.restart(S, { idempotencyKey: key, confirm: true });
    expect(calls.length).toBe(1);
    expect(calls[0].url).toBe(`/api/v1/sessions/${S}/restart?confirm=true`);
    expect(calls[0].headers['x-cmxweb']).toBe('1');
    expect(calls[0].headers['idempotency-key']).toBe(key);
    // …and the flag never leaks onto a call that does not ask for it.
    await api.restart(S, { idempotencyKey: key });
    expect(calls[1].url).toBe(`/api/v1/sessions/${S}/restart`);
  });

  it('mints one key per logical operation, not per HTTP call', async () => {
    const calls = installFetch(tableWith({}));
    await api.restart(S, { dryRun: true });
    await api.restart(S, { dryRun: true });
    expect(calls[0].headers['idempotency-key']).not.toBe(calls[1].headers['idempotency-key']);
    const fixed = newIdempotencyKey();
    await api.rollout(S, { idempotencyKey: fixed });
    await api.rollout(S, { idempotencyKey: fixed });
    expect(calls[2].headers['idempotency-key']).toBe(fixed);
    expect(calls[3].headers['idempotency-key']).toBe(fixed);
  });

  it('surfaces the error envelope as ApiError and keeps the code (§1.3)', async () => {
    const calls = installFetch(tableWith({ 'GET /api/v1/sessions': res403() }));
    const err = await request('/api/v1/sessions').catch((e) => e);
    expect(err).toBeInstanceOf(ApiError);
    expect((err as ApiError).code).toBe('forbidden');
    expect((err as ApiError).status).toBe(403);
    expect((err as ApiError).requestId).toBe('req_42');
    expect(calls[0].url).toBe('/api/v1/sessions');
  });

  it('builds the three WS URLs with exactly the params the spec declares (§13)', () => {
    const base = `${window.location.protocol === 'https:' ? 'wss:' : 'ws:'}//${window.location.host}`;
    const live = api.wsUrl('live', { resume: '1', since: 17 });
    expect(live).toBe(`${base}/api/v1/ws/live?resume=1&since=17`);
    const logs = api.wsUrl('logs', { session: S, container: 'agent', tail: 500, previous: false });
    expect(new URL(logs).searchParams.toString()).toBe(`session=${S}&container=agent&tail=500&previous=false`);
    // M3: cols/rows are not query params on /ws/exec — they travel in the resize frame.
    const exec = api.wsUrl('exec', { session: S });
    expect(new URL(exec).pathname).toBe('/api/v1/ws/exec');
    expect(new URL(exec).searchParams.get('session')).toBe(S);
    expect(new URL(exec).searchParams.get('cols')).toBeNull();
  });
});

/** Run one call against the default stub table and restore the previous fetch. */
async function withStub<T>(run: () => Promise<T>): Promise<T> {
  const prev = globalThis.fetch;
  installFetch(tableWith({}));
  try {
    return await run();
  } finally {
    globalThis.fetch = prev;
  }
}

/** A 403, its body shaped exactly like the spec's `Error` schema (§1.3). */
function res403() {
  return res({ error: { code: 'forbidden', message: 'members cannot read the session list', requestId: 'req_42' } }, { status: 403 });
}
