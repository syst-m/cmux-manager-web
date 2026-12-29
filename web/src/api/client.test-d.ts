/**
 * The response-type half of the client table, written as types.
 *
 * `client.test.ts` checks a method's verb, its URL and its arguments, but its
 * `CALLS` table is typed `Record<keyof typeof api, () => Promise<unknown>>`:
 * that pins *which* methods exist (deleting one stops the file compiling) and
 * type-checks every call's arguments, while each **return type is erased to
 * `unknown`**. So the table's `ts` column was compared with the spec only, and a
 * signature that drifted from its own row — `write<string>` where the row says
 * `WriteResult<SessionActionResult>`, which is exactly B2's defect class —
 * compiled and tested green.
 *
 * This file is the other half. `Declared` is the table's `ts` column as types,
 * `Methods` pins that the table covers exactly the methods `api` exports, and the
 * `test()` blocks assert, per method, that the client's return type *is* the row's
 * — so a drift surfaces as a failing test that names the method.
 *
 * It runs in `npm test` — vite.config.ts sets `test.typecheck` to this file with
 * `ignoreSourceErrors`, so a `.test-d.ts` failure cannot turn the *other* test
 * files into typecheck targets — and `tsc --noEmit` / `make typecheck` covers it
 * anyway, since tsconfig includes everything under `src`.
 */

import { expectTypeOf, test } from 'vitest';
import { api } from './client';
import type {
  AuthorizedKeyResult,
  AuditListResponse,
  ConfigDiffResponse,
  ConfigEnv,
  ConfigFilesWithEtag,
  ConfigHistoryResponse,
  ConfigWriteResult,
  ConnectInfo,
  ContainerStatusResponse,
  DriftReport,
  EventList,
  HealthResponse,
  HostKeyRegenerateResult,
  KeysList,
  Lease,
  LeaseListResponse,
  LeaseWithToken,
  LogPage,
  LoginResult,
  MachineOwnerResponse,
  NamespaceGrant,
  NamespaceListResponse,
  QueryResult,
  RevealResult,
  SessionActionResult,
  SessionConfig,
  SessionDetail,
  SessionList,
  SessionMetrics,
  SessionStats,
  TerminalSession,
  TerminalSessionList,
  TokenCreateResult,
  TokenListResponse,
  User,
  UserListResponse,
  VersionInfo,
  WriteResult,
} from './types';

/** The fixture arguments `client.test.ts`'s `CALLS` uses, so every method is really called here. */
const S = 'cmux-dev-0';
const USER = 'u_1';
const TOK = 't_1';
const LEASE = 'l_1';
const REV = 'r_1';
const KEY = 'LOG_LEVEL';
const FILE = 'agents.md';
const SECRET = 'gh-token';

/** TS's strictest type equality — unions, optionality and readonly all included. */
type Equals<A, B> = (<T>() => T extends A ? 1 : 2) extends <T>() => T extends B ? 1 : 2 ? true : false;

/** `false` is a compile error: that is the assertion. */
type Expect<T extends true> = T;

/**
 * Every method's declared response type — the `ts` column of `client.test.ts`'s
 * `EXPECT`, written as types so it can be compared with the client itself.
 */
export type Declared = {
  // §3 rows 1–2: the probes, and their /api/v1 mirrors.
  healthz: HealthResponse;
  healthzMirror: HealthResponse;
  readyz: HealthResponse;
  readyzMirror: HealthResponse;
  // §3 row 3 — text exposition, so a string rather than a schema.
  metrics: string;
  // §2 — the OIDC entry point is a URL the browser navigates to; the local login
  // answers `LoginResult`, which is not a full `User` (M6).
  loginUrl: string;
  loginLocal: LoginResult;
  // §2.7, index row 39 — the whoami read. The client method predates the spec entry (WP7's
  // B1); WP8 added the spec path, not a new method, so this row is unchanged.
  me: User;
  // §2.8, index row 40 — the logout (WP61's endpoint, WP62's caller). The body is
  // §2.3's LoginResult, the ended credential's summary, not a second result type.
  logout: LoginResult;
  // §4 row 4.
  version: VersionInfo;
  // §4 rows 5–14.
  listSessions: SessionList;
  getSession: SessionDetail;
  // §4 rows 44–45 — M9's provisioning pair (WP107's client half of WP106's routes).
  // The create answers the same SessionActionResult arm the lifecycle trio does; the
  // teardown answers nothing (§4.7's DELETE has no content body).
  createMachine: WriteResult<SessionActionResult>;
  deleteMachine: WriteResult<void>;
  sessionEvents: EventList;
  sessionContainers: ContainerStatusResponse;
  sessionStats: SessionStats;
  sessionMetrics: SessionMetrics;
  sessionConnect: ConnectInfo;
  sessionDrift: DriftReport;
  sessionConfig: SessionConfig;
  sessionLogs: LogPage;
  // §4.7 rows 15–17 — every one answers `anyOf SessionActionResult | DryRunResponse` (B2).
  restart: WriteResult<SessionActionResult>;
  rollout: WriteResult<SessionActionResult>;
  scale: WriteResult<SessionActionResult>;
  // Index rows 50–51 — wp-users-rbac's machine-owner pair: the D8 stamp, read
  // (nullable owner) and reassigned (the write arm union, like every write here).
  sessionOwner: MachineOwnerResponse;
  setSessionOwner: WriteResult<MachineOwnerResponse>;
  // §6 rows 18–20 — the PUT answers AuthorizedKeyResult, not the GET's KeysList.
  sessionKeys: KeysList;
  replaceAuthorizedKey: WriteResult<AuthorizedKeyResult>;
  regenerateHostKey: WriteResult<HostKeyRegenerateResult>;
  // §7 rows 21–25 — configFiles carries the header ETag the spec has no field for (§1.5).
  configEnv: ConfigEnv;
  configFiles: ConfigFilesWithEtag;
  configHistory: ConfigHistoryResponse;
  configHistoryDiff: ConfigDiffResponse;
  putConfigEnv: WriteResult<ConfigWriteResult>;
  putConfigFile: WriteResult<ConfigWriteResult>;
  // §8 rows 26–29 — the lease group the pre-WP7 client was missing entirely.
  issueSessionLease: WriteResult<LeaseWithToken>;
  sessionLeases: LeaseListResponse;
  revokeLease: WriteResult<Lease>;
  rotateLease: WriteResult<LeaseWithToken>;
  // §9 rows 30–32.
  listUsers: UserListResponse;
  putUserRole: WriteResult<User>;
  listUserTokens: TokenListResponse;
  createUserToken: WriteResult<TokenCreateResult>;
  deleteUserToken: WriteResult<void>;
  // §9.2 rows 41–43 — M8's tenancy seam (WP101's routes, WP102's mirror). The
  // list answers the spec's NamespaceListResponse; add answers the single row
  // granted, delete answers nothing (§9.2's DELETE has no content body).
  namespaces: NamespaceListResponse;
  addNamespace: WriteResult<NamespaceGrant>;
  deleteNamespace: WriteResult<void>;
  // §14 / M10 index rows 46–49 — the terminal family. `TerminalSession` is
  // referenced by name here, so deleting the interface from types.ts breaks this
  // file's import: the one mutation a `.test-d.ts` can suffer.
  listTerminals: TerminalSessionList;
  createTerminal: WriteResult<TerminalSession>;
  getTerminal: TerminalSession;
  deleteTerminal: WriteResult<void>;
  // §10 row 33, §11 row 34, §12 row 35.
  audit: AuditListResponse;
  query: QueryResult;
  queryRange: QueryResult;
  revealSecret: RevealResult;
  // §13 rows 36–38 — a URL builder, not a fetch.
  wsUrl: string;
};

/** The table's method set must be `api`'s: a method added without a row is an error here. */
export type Methods = Expect<Equals<keyof Declared, keyof typeof api>>;

/**
 * The one field `Declared` cannot pin by itself: `User` is referenced *by name*,
 * so deleting a field from it moves `Declared['me']` and the assertion still
 * passes. This is the structural inverse — `Pick`'s keyof constraint fails the
 * moment `User.namespaces` stops existing, so the WP102 mutation ("delete the
 * field from types.ts") surfaces here as a TS error even though every other
 * `Equals` assertion in the file is name-based. The `| null` is pinned too —
 * Go's `Namespaces` carries no `omitempty`, so `null` is the wire's empty
 * shape, and a mirror that drops it lies the other way.
 */
export type UserGrantSet = Expect<Equals<Required<Pick<User, 'namespaces'>>['namespaces'], string[] | null>>;

/**
 * The per-method assertions — one line per row of the table above, and `Methods`
 * is what guarantees the list matches `api` so no method can be skipped.
 *
 * `.resolves` unwraps the promise, which pins the async half too: a method that
 * stopped returning a `Promise` lands on `never` and fails. The two URL builders
 * (`loginUrl`, `wsUrl`) are synchronous, so they are asserted directly.
 *
 * A mapped type (`{ [K in keyof typeof api]: Expect<Equals<Actual<K>, Declared[K]>> }`)
 * looks shorter, but `Equals` inside a *generic* mapped type defers to `boolean`
 * instead of resolving per method — every method then fails, and none of them
 * correctly. The 55 explicit lines are the form that actually checks 55 things.
 */

test('probes, metrics and auth (§2–§3)', () => {
  expectTypeOf(api.healthz()).resolves.toEqualTypeOf<Declared['healthz']>();
  expectTypeOf(api.healthzMirror()).resolves.toEqualTypeOf<Declared['healthzMirror']>();
  expectTypeOf(api.readyz()).resolves.toEqualTypeOf<Declared['readyz']>();
  expectTypeOf(api.readyzMirror()).resolves.toEqualTypeOf<Declared['readyzMirror']>();
  expectTypeOf(api.metrics()).resolves.toEqualTypeOf<Declared['metrics']>();
  expectTypeOf(api.loginUrl()).toEqualTypeOf<Declared['loginUrl']>();
  expectTypeOf(api.loginLocal('sam', 'hunter2')).resolves.toEqualTypeOf<Declared['loginLocal']>();
  expectTypeOf(api.me()).resolves.toEqualTypeOf<Declared['me']>();
  expectTypeOf(api.logout()).resolves.toEqualTypeOf<Declared['logout']>();
  expectTypeOf(api.version()).resolves.toEqualTypeOf<Declared['version']>();
});

test('session reads (§4 rows 5–14)', () => {
  expectTypeOf(api.listSessions()).resolves.toEqualTypeOf<Declared['listSessions']>();
  expectTypeOf(api.getSession(S)).resolves.toEqualTypeOf<Declared['getSession']>();
  // F110 (closed): `namespace` is the only required field of the create body; `image` is
  // optional and a blank takes the template's pinned default. The type test pins the shape.
  expectTypeOf(api.createMachine(S, { namespace: 'cmux-u-sam', image: 'ghcr.io/ade/cmux:v1.1.0' }))
    .resolves.toEqualTypeOf<Declared['createMachine']>();
  expectTypeOf(api.deleteMachine(S)).resolves.toEqualTypeOf<Declared['deleteMachine']>();
  expectTypeOf(api.sessionEvents(S)).resolves.toEqualTypeOf<Declared['sessionEvents']>();
  expectTypeOf(api.sessionContainers(S)).resolves.toEqualTypeOf<Declared['sessionContainers']>();
  expectTypeOf(api.sessionStats(S)).resolves.toEqualTypeOf<Declared['sessionStats']>();
  expectTypeOf(api.sessionMetrics(S)).resolves.toEqualTypeOf<Declared['sessionMetrics']>();
  expectTypeOf(api.sessionConnect(S)).resolves.toEqualTypeOf<Declared['sessionConnect']>();
  expectTypeOf(api.sessionDrift(S)).resolves.toEqualTypeOf<Declared['sessionDrift']>();
  expectTypeOf(api.sessionConfig(S)).resolves.toEqualTypeOf<Declared['sessionConfig']>();
  expectTypeOf(api.sessionLogs(S)).resolves.toEqualTypeOf<Declared['sessionLogs']>();
});

test('lifecycle writes (§4.7 rows 15–17) — B2: the result or the DryRunResponse', () => {
  expectTypeOf(api.restart(S)).resolves.toEqualTypeOf<Declared['restart']>();
  expectTypeOf(api.rollout(S)).resolves.toEqualTypeOf<Declared['rollout']>();
  expectTypeOf(api.scale(S, { replicas: 1 })).resolves.toEqualTypeOf<Declared['scale']>();
  expectTypeOf(api.sessionOwner(S)).resolves.toEqualTypeOf<Declared['sessionOwner']>();
  expectTypeOf(api.setSessionOwner(S, { owner: 'alice' })).resolves.toEqualTypeOf<Declared['setSessionOwner']>();
});

test('keys (§6 rows 18–20)', () => {
  expectTypeOf(api.sessionKeys(S)).resolves.toEqualTypeOf<Declared['sessionKeys']>();
  expectTypeOf(api.replaceAuthorizedKey(S, { publicKey: 'ssh-ed25519 AAAA', comment: 'sam@laptop', restart: false })).resolves.toEqualTypeOf<
    Declared['replaceAuthorizedKey']
  >();
  expectTypeOf(api.regenerateHostKey(S)).resolves.toEqualTypeOf<Declared['regenerateHostKey']>();
});

test('config (§7 rows 21–25)', () => {
  expectTypeOf(api.configEnv()).resolves.toEqualTypeOf<Declared['configEnv']>();
  expectTypeOf(api.configFiles()).resolves.toEqualTypeOf<Declared['configFiles']>();
  expectTypeOf(api.configHistory()).resolves.toEqualTypeOf<Declared['configHistory']>();
  expectTypeOf(api.configHistoryDiff(REV)).resolves.toEqualTypeOf<Declared['configHistoryDiff']>();
  expectTypeOf(api.putConfigEnv(KEY, { value: 'info', message: 'quiet it down' })).resolves.toEqualTypeOf<Declared['putConfigEnv']>();
  expectTypeOf(api.putConfigFile(FILE, { content: '# Agents', message: 'typo' })).resolves.toEqualTypeOf<Declared['putConfigFile']>();
});

test('leases (§8 rows 26–29)', () => {
  expectTypeOf(api.issueSessionLease(S, { ttl: '1h' })).resolves.toEqualTypeOf<Declared['issueSessionLease']>();
  expectTypeOf(api.sessionLeases(S)).resolves.toEqualTypeOf<Declared['sessionLeases']>();
  expectTypeOf(api.revokeLease(LEASE, 'rotated out')).resolves.toEqualTypeOf<Declared['revokeLease']>();
  expectTypeOf(api.rotateLease(LEASE, { ttl: '1h' })).resolves.toEqualTypeOf<Declared['rotateLease']>();
});

test('users, tokens and the tenancy seam (§9 rows 30–32, 41–43)', () => {
  expectTypeOf(api.listUsers()).resolves.toEqualTypeOf<Declared['listUsers']>();
  expectTypeOf(api.putUserRole(USER, { role: 'admin', message: 'promote' })).resolves.toEqualTypeOf<Declared['putUserRole']>();
  expectTypeOf(api.listUserTokens(USER)).resolves.toEqualTypeOf<Declared['listUserTokens']>();
  expectTypeOf(api.createUserToken(USER, { name: 'ci', role: 'member', expiresAt: '2027-01-01T00:00:00Z' })).resolves.toEqualTypeOf<
    Declared['createUserToken']
  >();
  expectTypeOf(api.deleteUserToken(USER, TOK)).resolves.toEqualTypeOf<Declared['deleteUserToken']>();
  expectTypeOf(api.namespaces(USER)).resolves.toEqualTypeOf<Declared['namespaces']>();
  expectTypeOf(api.addNamespace(USER, { namespace: 'ade-sandbox' })).resolves.toEqualTypeOf<Declared['addNamespace']>();
  expectTypeOf(api.deleteNamespace(USER, 'ade-sandbox')).resolves.toEqualTypeOf<Declared['deleteNamespace']>();
});

test('the terminal family (§14 / M10 rows 46–49)', () => {
  expectTypeOf(api.listTerminals()).resolves.toEqualTypeOf<Declared['listTerminals']>();
  expectTypeOf(api.listTerminals({ namespace: 'ade-sandbox' })).resolves.toEqualTypeOf<Declared['listTerminals']>();
  expectTypeOf(api.createTerminal({ machine: S })).resolves.toEqualTypeOf<Declared['createTerminal']>();
  expectTypeOf(api.getTerminal('ts_9f2c8a4e')).resolves.toEqualTypeOf<Declared['getTerminal']>();
  expectTypeOf(api.deleteTerminal('ts_9f2c8a4e')).resolves.toEqualTypeOf<Declared['deleteTerminal']>();
});

test('audit, metrics proxy and the audited reveal (§10–§12)', () => {
  expectTypeOf(api.audit()).resolves.toEqualTypeOf<Declared['audit']>();
  expectTypeOf(api.query('up')).resolves.toEqualTypeOf<Declared['query']>();
  expectTypeOf(api.queryRange('up', '2026-12-18T08:00:00Z', '2026-12-18T09:00:00Z')).resolves.toEqualTypeOf<Declared['queryRange']>();
  expectTypeOf(api.revealSecret(S, SECRET, 'rotate the deploy key')).resolves.toEqualTypeOf<Declared['revealSecret']>();
});

test('the ws URL builder (§13 rows 36–38)', () => {
  expectTypeOf(api.wsUrl('live')).toEqualTypeOf<Declared['wsUrl']>();
});
