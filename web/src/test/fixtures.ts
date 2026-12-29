/**
 * One fixture per schema the SPA renders, typed by `api/types.ts`.
 *
 * Two jobs: the render tests mount pages against these, and the typing is
 * itself an assertion — a fixture only compiles if the declared type accepts a
 * realistic server response. That is the M1/M5 bug class (a page reading
 * `stats.cpuCores` off a schema that says `cpu`) caught at compile time, and
 * `npm test -- --run` runs tsc over this file.
 */

import type {
  ApiToken,
  AuditListResponse,
  AuthorizedKeyResult,
  ConfigDiffResponse,
  ConfigEnv,
  ConfigFiles,
  ConfigFilesWithEtag,
  ConfigHistoryResponse,
  ConfigWriteResult,
  ConnectInfo,
  ContainerStatusResponse,
  DriftReport,
  DryRunResponse,
  EventList,
  HealthResponse,
  HostKeyRegenerateResult,
  KeysList,
  Lease,
  LeaseListResponse,
  LeaseWithToken,
  LogPage,
  LoginResult,
  MachineCreateRequest,
  MachineOwnerResponse,
  NamespaceGrant,
  NamespaceListResponse,
  QueryResult,
  RevealResult,
  ScaleRequest,
  SessionActionResult,
  SessionConfig,
  SessionDetail,
  SessionList,
  SessionMetrics,
  SessionStats,
  SessionSummary,
  TerminalSession,
  TerminalSessionList,
  TokenCreateResult,
  TokenListResponse,
  User,
  UserListResponse,
  VersionInfo,
} from '../api/types';

export const SESSION = 'cmux-dev-0';

// ─── Probes / meta ──────────────────────────────────────────────────────────

export const health: HealthResponse = { status: 'ok' };

export const version: VersionInfo = { version: '1.1.0', commit: 'a1b2c3d4' };

export const loginResult: LoginResult = { username: 'sam', role: 'member' };

export const user: User = {
  id: 'u_1',
  username: 'sam',
  source: 'oidc',
  sub: '0b1f…',
  groups: ['ade-dev'],
  role: 'member',
  tokenCount: 2,
  namespaces: ['cmux-u-sam', 'ade-sandbox'],
  lastSeenAt: '2026-12-18T09:12:00Z',
};

/**
 * A second account — the one the Users page manages when the signed-in admin is
 * somebody else. `wp-users-rbac`'s tests need the managed account to differ from
 * `me`, or NamespaceGrantPanel's self case (store-mirrored rows, no fetch) hides
 * the other-user leg entirely.
 */
export const adminUser: User = {
  id: 'u_2',
  username: 'ada',
  source: 'oidc',
  sub: 'ada-sub-0001',
  groups: ['ade-dev', 'ade-admin'],
  role: 'admin',
  tokenCount: 0,
  namespaces: ['ade-sandbox'],
  lastSeenAt: '2026-12-19T08:00:00Z',
};

export const userList: UserListResponse = { users: [user, adminUser], nextCursor: null, totalCount: 2 };

export const apiToken: ApiToken = {
  id: 'tok_1',
  name: 'ci',
  owner: 'u_1',
  role: 'member',
  createdAt: '2026-12-01T00:00:00Z',
  lastUsedAt: '2026-12-18T08:00:00Z',
};

export const tokenList: TokenListResponse = { tokens: [apiToken], nextCursor: null, totalCount: 1 };

// ─── Namespace grants (§9.2, WP101's tenancy API) ─────────────────────────

/** One §9.2 grant row — the add endpoint's answer body, and the list's row shape. */
export const namespaceGrant: NamespaceGrant = {
  namespace: 'cmux-u-sam',
  sub: '0b1f…',
  username: 'sam',
  grantedAt: '2026-12-18T09:12:00Z',
};

/** The list answer: the same rows `user.namespaces` carries, plus their metadata. */
export const namespaceGrantList: NamespaceListResponse = {
  namespaces: [
    namespaceGrant,
    { namespace: 'ade-sandbox', sub: '0b1f…', username: 'sam', grantedAt: '2026-12-15T14:00:00Z' },
  ],
  nextCursor: null,
  totalCount: 2,
};

// ─── M9/M10: the wizard's body and the terminal index (WP106's API, WP107's web) ─

/**
 * `MachineCreateRequest` — the wizard's wire body. The name rides in the path;
 * this carries the render's four fields. Resources, storage size and key are the
 * template's committed values until a milestone carries them through.
 */
export const machineCreateRequest: MachineCreateRequest = {
  namespace: 'cmux-u-sam',
  template: 'cmux',
  image: 'ghcr.io/ade/cmux:v1.1.0',
  owner: 'sam',
};

/** One ts_ row (§14 / M10): the metadata half of a terminal — its `id` is the `/ws/exec` frame's pid. */
export const terminalSession: TerminalSession = {
  id: 'ts_9f2c8a4e',
  name: 'term-9f2c8a4e',
  socket: 'cmux-sam',
  machine: SESSION,
  namespace: 'cmux-u-sam',
  owner: 'sam',
  createdAt: '2026-12-18T09:00:00Z',
  lastSeenAt: '2026-12-18T09:12:00Z',
};

/** The terminal index — a machine's session resolved by the terminal page. */
export const terminalSessionList: TerminalSessionList = {
  items: [terminalSession],
  nextCursor: null,
  totalCount: 1,
};

/** The empty index — the first-attach shape: the hub mints the row on the bare dial (F98), so nothing POSTs into it. */
export const emptyTerminalList: TerminalSessionList = { items: [], nextCursor: null, totalCount: 0 };

// ─── Sessions ───────────────────────────────────────────────────────────────

export const sessionSummary: SessionSummary = {
  id: SESSION,
  runtime: 'cmux',
  state: 'running',
  ready: true,
  namespace: 'cmux-u-sam',
  restarts: 1,
  drift: false,
  readyContainers: 2,
  node: 'node-7',
  startedAt: '2026-12-18T06:30:00Z',
  resources: { requests: { cpu: '2', memory: '8Gi' }, limits: { cpu: '4', memory: '16Gi' } },
  terminationGracePeriodSeconds: 30,
  connect: { ssh: 'cmux@10.10.111.139:2222', ws: 'http://cmux-dev-0.ade-sandbox.svc:6768' },
  etag: 'W/"sum-1"',
};

/** A `needs` machine — the row the Attention inbox and the sidebar badge count. */
export const sessionNeeds: SessionSummary = {
  id: 'orca-dev-3',
  runtime: 'orca',
  state: 'needs',
  ready: false,
  namespace: 'cmux-u-ada',
  restarts: 0,
  drift: true,
  node: null,
  startedAt: '2026-12-18T07:45:00Z',
};

/** A spec-shaped state string that is not one of the UI's six (M5/uiState). */
export const sessionCrashLoop: SessionSummary = {
  id: 'cmux-dev-9',
  runtime: 'cmux',
  state: 'CrashLoopBackOff',
  ready: false,
  namespace: 'cmux-u-dev',
  restarts: 7,
  drift: false,
  node: 'node-2',
  startedAt: '2026-12-18T05:00:00Z',
};

export const sessionList: SessionList = {
  items: [sessionSummary, sessionNeeds, sessionCrashLoop],
  nextCursor: null,
  totalCount: 3,
};

export const sessionDetail: SessionDetail = {
  ...sessionSummary,
  podIP: '10.42.7.19',
  conditions: [{ type: 'Ready', status: 'True', lastTransitionTime: '2026-12-18T06:31:00Z' }],
  volumes: [{ name: 'workspace', claim: 'pvc-cmux-dev-0', size: '20Gi', mountPath: '/home/cmux' }],
  configMapRefs: ['ade-agent-env', 'ade-agent-files'],
  secretRefs: [
    { name: 'ssh-key', fingerprint: 'SHA256:7Zl2mQ8yT1nZ4xVbKpQrS0tUvWxYz1234567890abcDE', byteLength: 1672, lastModified: '2026-12-17T22:10:00Z' },
    { name: 'gh-token', fingerprint: 'SHA256:9Qm3nR7sT2vWxYz01234567890abcDEfGhIjKlMnOpQ', byteLength: 96 },
  ],
  ownerRefs: [{ kind: 'StatefulSet', name: 'cmux-dev-0' }],
  imageRef: { tag: 'v1.1.0', digest: 'sha256:4f8b2d9a1c3e5f7089aabbccddeeff00112233445566778899aabbccddeeff00' },
  persistence: { survives: ['~/workspace'], resets: 'the rest of $HOME' },
};

export const eventList: EventList = {
  items: [
    {
      type: 'Warning',
      reason: 'BackOff',
      message: 'Container back-off restarting failed container',
      count: 3,
      lastTimestamp: '2026-12-18T07:02:00Z',
      involvedObject: { kind: 'Pod', name: SESSION },
    },
    {
      type: 'Normal',
      reason: 'Pulled',
      message: 'Container image already present on machine',
      count: 1,
      lastTimestamp: '2026-12-18T06:30:30Z',
      involvedObject: { kind: 'Pod', name: SESSION },
    },
  ],
  nextCursor: null,
  totalCount: 2,
};

export const containerStatuses: ContainerStatusResponse = {
  sessionId: SESSION,
  containers: [
    {
      name: 'agent',
      image: 'ghcr.io/ade/agent:v1.1.0',
      digest: 'sha256:4f8b2d9a1c3e5f70',
      restarts: { count: 1, reason: null },
      state: { phase: 'Running', startedAt: '2026-12-18T06:30:10Z' },
      resources: { requests: { cpu: '2', memory: '8Gi' }, limits: { cpu: '4', memory: '16Gi' } },
    },
    {
      name: 'sidecar',
      image: 'ghcr.io/ade/sidecar:v1.1.0',
      restarts: { count: 0, reason: null },
      state: { phase: 'Running', startedAt: '2026-12-18T06:30:12Z' },
    },
  ],
};

/** M1: the schema's names are `cpu`/`memory`/`network.rxBytes` — not `cpuCores`. */
export const sessionStats: SessionStats = {
  sessionId: SESSION,
  takenAt: '2026-12-18T09:00:00Z',
  cpu: '1500m',
  memory: '4Gi',
  network: { rxBytes: 12345678, txBytes: 8765432 },
  disk: { readBytes: 4096, writeBytes: 8192 },
  degraded: null,
};

export const sessionMetrics: SessionMetrics = {
  sessionId: SESSION,
  range: '1h',
  step: '60s',
  series: [
    // The allowlist's names — the handler labels its series session_cpu/session_memory
    // (internal/collector/queries.go), so a fixture saying `cpu` tests a name the endpoint never serves.
    { container: 'agent', metric: 'session_cpu', points: [{ ts: '2026-12-18T08:58:00Z', value: '0.31' }, { ts: '2026-12-18T08:59:00Z', value: '0.44' }] },
    { container: 'agent', metric: 'session_memory', points: [{ ts: '2026-12-18T08:58:00Z', value: '4026531840' }] },
    { container: 'agent', metric: 'network', points: [{ ts: '2026-12-18T08:58:00Z', value: null }] },
  ],
  degraded: null,
};

export const connectInfo: ConnectInfo = {
  sessionId: SESSION,
  ssh: { host: '10.10.111.139', port: 2222, user: 'cmux', command: 'ssh cmux@10.10.111.139 -p 2222' },
  inCluster: { dns: 'cmux-dev-0.ade-sandbox.svc.cluster.local', sshPort: 22, wsPort: 6768 },
  knownHosts: { note: 'Host key changed on 2026-12-17.', fix: 'Remove the old entry from ~/.ssh/known_hosts.' },
  wsLease: { active: true, expiresAt: '2026-12-18T10:00:00Z' },
};

export const driftReport: DriftReport = {
  sessionId: SESSION,
  drifted: true,
  driftedFields: 2,
  fields: [
    { path: 'spec.template.spec.containers[0].resources.limits.cpu', committed: '4', live: '6' },
    { path: 'metadata.annotations."ade.io/owner"', committed: { name: 'sam' }, live: { name: 'sam', team: 'ade' } },
  ],
  ignored: ['status'],
  committedAt: '2026-12-17T18:00:00Z',
};

export const sessionConfig: SessionConfig = {
  sessionId: SESSION,
  env: { ADE_ENV: 'dev', LOG_LEVEL: 'info' },
  files: [{ name: 'agents.md', content: '# agents', size: 8, mount: { path: '/home/cmux/agents.md', mechanism: 'subPath-readonly' } }],
  secretRefs: [{ name: 'ssh-key', fingerprint: 'SHA256:7Zl2mQ8yT1nZ4xVbKpQrS0tUvWxYz1234567890abcDE' }],
};

export const logPage: LogPage = {
  sessionId: SESSION,
  container: 'agent',
  truncated: false,
  lines: [
    { ts: '2026-12-18T08:59:58Z', stream: 'stdout', text: 'INFO agent: heartbeat' },
    { ts: '2026-12-18T08:59:59Z', stream: 'stderr', text: 'WARN sshd: bad packet' },
    { ts: '2026-12-18T09:00:00Z', stream: 'stdout', text: 'INFO agent: session ready' },
  ],
};

/** An empty-but-valid tail — the "silent container" state the page must handle. */
export const emptyLogPage: LogPage = { sessionId: SESSION, container: 'agent', lines: [] };

// ─── Writes: both arms of every `anyOf XResult | DryRunResponse` ─────────────

export const sessionActionResult: SessionActionResult = {
  sessionId: SESSION,
  action: 'restart',
  before: { podName: 'cmux-dev-0-0', node: 'node-7' },
  after: { podName: 'cmux-dev-0-0', node: 'node-3' },
  pvc: { claim: 'pvc-cmux-dev-0', phase: 'Bound' },
  persistence: { survives: ['~/workspace'], resetsOnWake: ['.cache'] },
};

export const dryRunResponse: DryRunResponse = {
  dryRun: true,
  action: 'restart',
  sessionId: SESSION,
  before: { podName: 'cmux-dev-0-0' },
  after: { podName: 'cmux-dev-0-0' },
  sideEffects: ['delete pod', 'audit log entry'],
  reversibility: 'immediate',
};

export const configWriteResult: ConfigWriteResult = {
  key: 'LOG_LEVEL',
  file: null,
  resourceVersion: '5432',
  restartRequired: true,
  persistsAcrossReplacement: null,
};

export const authorizedKeyResult: AuthorizedKeyResult = {
  replaced: true,
  fingerprint: 'SHA256:7Zl2mQ8yT1nZ4xVbKpQrS0tUvWxYz1234567890abcDE',
  restart: { performed: false },
};

export const hostKeyRegenerateResult: HostKeyRegenerateResult = {
  regenerated: true,
  fingerprint: 'SHA256:5Xk9pQ2mT8vWxYz01234567890abcDEfGhIjKlMnOpQ',
  restart: { performed: true },
  clientAction: 'Remove the old entry from ~/.ssh/known_hosts before connecting.',
};

export const tokenCreateResult: TokenCreateResult = {
  ...apiToken,
  token: 'cmxweb_2f9c…',
};

export const lease: Lease = {
  v: 1,
  leaseId: 'lease_1',
  sessionId: SESSION,
  sessionUid: 'uid-1',
  tokenHash: 'sha256:aaa',
  port: 2222,
  issuedAt: '2026-12-18T09:00:00Z',
  expiresAt: '2026-12-18T10:00:00Z',
  state: 'active',
};

/** `LeaseWithToken` — the spec's `allOf: [Lease]`; the cleartext arm of issue/rotate. */
export const leaseWithToken: LeaseWithToken = { ...lease, token: 'cmxweb_l_9f2c8a4e', tokenFingerprint: 'sha256:bbb' };

/** `LeaseListResponse` — the field is `items`, not `leases`. */
export const leaseList: LeaseListResponse = { items: [lease], nextCursor: null, totalCount: 1 };

export const scaleRequest: ScaleRequest = { replicas: 0 };

/** The D8 owner stamp as GET …/owner answers it (index row 50, wp-users-rbac). */
export const machineOwner: MachineOwnerResponse = { owner: 'sam' };

// ─── Config, keys, audit, metrics proxy, secrets ─────────────────────────────

export const configEnv: ConfigEnv = {
  configMap: 'ade-agent-env',
  resourceVersion: '1234',
  values: { ADE_ENV: 'dev', LOG_LEVEL: 'info', ADE_REGION: 'eu-west-1' },
};

export const configFiles: ConfigFiles = {
  configMap: 'ade-agent-files',
  files: [
    {
      name: 'agents.md',
      content: '# Agents\n\nSandbox notes.',
      size: 24,
      mount: { path: '/home/cmux/agents.md', mechanism: 'subPath-readonly', writableInPod: false, persistsAcrossReplacement: true },
    },
    { name: 'ssh_config', content: 'Host *\n  StrictHostKeyChecking no', size: 34, mount: { path: '/home/cmux/.ssh/config', mechanism: 'init-copy', writableInPod: true, persistsAcrossReplacement: false } },
  ],
};

/** The GET's ETag lives in the header (§1.5) — `configFiles()` surfaces it as `etag`. */
export const configFilesWithEtag: ConfigFilesWithEtag = { ...configFiles, etag: 'W/"files-1"' };

export const configHistory: ConfigHistoryResponse = {
  revisions: [
    { revId: 'rev_9', at: '2026-12-17T18:00:00Z', actor: { id: 'u_1', username: 'sam' }, message: 'raise cpu limit', target: 'configmap/ade-agent-env' },
  ],
  nextCursor: null,
  totalCount: 1,
};

export const configDiff: ConfigDiffResponse = {
  revId: 'rev_9',
  target: 'configmap/ade-agent-env',
  changes: [{ path: 'LOG_LEVEL', before: 'debug', after: 'info' }],
};

export const keysList: KeysList = {
  secret: 'ade-agent-keys',
  keys: [
    {
      name: 'cmux-dev-0',
      type: 'ssh-ed25519',
      comment: 'cmux@cmux-dev-0',
      fingerprint: 'SHA256:7Zl2mQ8yT1nZ4xVbKpQrS0tUvWxYz1234567890abcDE',
      addedAt: '2026-12-17T22:10:00Z',
      addedBy: 'sam',
    },
    { name: 'ci', type: 'ssh-ed25519', fingerprint: 'SHA256:9Qm3nR7sT2vWxYz01234567890abcDEfGhIjKlMnOpQ', addedAt: '2026-12-16T10:00:00Z', addedBy: null },
  ],
};

/**
 * `AuditListResponse` — the field is `items`, not `entries`; `AuditEntry` has
 * `sessionId`/`before`/`after` (no `target`/`result`), and `AuditActor.via` is
 * an enum (`oidc|local|token`), not a nested token object.
 */
export const auditList: AuditListResponse = {
  items: [
    {
      id: 'aud_1',
      at: '2026-12-18T08:59:00Z',
      actor: { id: 'u_1', username: 'sam', via: 'token' },
      action: 'session.restart',
      sessionId: SESSION,
      before: { podName: 'cmux-dev-0-0', node: 'node-7' },
      after: { podName: 'cmux-dev-0-0', node: 'node-3' },
      idempotencyKey: '3f2a1c9e-0000-4000-8000-000000000001',
      requestId: 'req_1',
      userAgent: 'cmxweb-web/1.0.0',
    },
    {
      id: 'aud_2',
      at: '2026-12-18T08:00:00Z',
      actor: { id: 'u_2', username: 'ada', via: 'oidc' },
      action: 'secret.reveal',
      sessionId: SESSION,
      before: null,
      after: { key: 'ssh-key' },
      idempotencyKey: null,
      requestId: 'req_2',
      userAgent: null,
    },
  ],
  nextCursor: null,
  totalCount: 2,
};

export const queryResult: QueryResult = {
  status: 'success',
  data: {
    resultType: 'vector',
    result: [{ metric: { __name__: 'up' }, value: [1700000000, '1'] }],
  },
};

/** M9: `SecretRevealResponse` has `key`/`value`/`expiresIn` — no `session` field. */
export const revealResult: RevealResult = {
  revealed: true,
  key: 'ssh-key',
  value: '-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXk-\n-----END OPENSSH PRIVATE KEY-----',
  revealedAt: '2026-12-18T09:00:00Z',
  expiresIn: '120s',
};
