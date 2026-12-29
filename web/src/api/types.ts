/**
 * Typed shapes of the REST contract — hand-written against api/openapi.yaml
 * (WP4). Every interface below mirrors a named schema in the spec's
 * `components/schemas` catalog: the field names, their required/optional status
 * and their nullability are the spec's, not invented. Where the spec allows two
 * shapes for one response — `anyOf: XResult | DryRunResponse` on every write
 * (§1.7) — the type here is the union. A caller that dereferences one arm
 * without narrowing is the bug class this file exists to prevent; `isDryRun()`
 * below is the narrowing.
 *
 * Naming: the *shapes* are the contract, and they are the spec's. Where the
 * spec's schema name differs from the name the SPA shipped with, the pre-spec
 * name stays exported and the spec's name is named in the docstring above it —
 * renaming every page import is churn this wave forbids. The pairs are
 * VersionInfo↔Version, SessionResources↔Resources, Condition↔SessionCondition,
 * SessionConnectInline↔SessionListConnect, ConnectInfo↔ConnectResponse,
 * DriftReport↔DriftResponse, SessionMetrics↔SessionMetricsResponse,
 * LogPage↔LogsResponse, KeysList↔KeysResponse, ConfigEnv↔ConfigEnvResponse,
 * ConfigFiles↔ConfigFilesResponse, QueryResult↔QueryResponse,
 * RevealResult↔SecretRevealResponse, ErrorBody/ErrorEnvelope↔Error.
 */

// ─── §1.1 primitives ────────────────────────────────────────────────────────

/** RFC 3339 UTC — `2026-12-17T09:00:00Z` (`Timestamp`). */
export type Timestamp = string;
/** Kubernetes quantity string: "4", "500m", "16Gi" (`Quantity`). */
export type Quantity = string;
/** Go duration string: "12h" (`Duration`). */
export type Duration = string;
/** `Role` — the spec's enum, reused by User, ApiToken and RoleChangeRequest. */
export type Role = 'read-only' | 'member' | 'admin';

// ─── §1.3 envelope & §1.4 pagination ────────────────────────────────────────

export interface ErrorBody {
  code: string;
  message: string;
  requestId?: string;
  details?: Record<string, unknown>;
}
export interface ErrorEnvelope {
  error: ErrorBody;
}
/** The list envelope the spec reuses for sessions (`SessionList`): all three required. */
export interface Page<T> {
  items: T[];
  nextCursor: string | null;
  totalCount: number;
}

/** The `{reason, checkedAt}` block every degrading endpoint shares (§11.3). */
export interface Degraded {
  reason: string;
  checkedAt: Timestamp;
}

// ─── Probes and meta (§3 rows 1–4) ──────────────────────────────────────────

export interface HealthResponse {
  status: string;
}
/** `Version` — both fields required (ldflags-injected commit). */
export interface VersionInfo {
  version: string;
  commit: string;
}

// ─── Sessions and lifecycle (§4) ────────────────────────────────────────────

/**
 * The spec's `SessionSummary.state` is a plain string — "Pod state (running,
 * pending, terminated, …)". It is deliberately not an enum, so the client must
 * not declare one.
 */
export type PodState = string;
/**
 * The UI's display vocabulary (design.md §5, `.dot-*` in styles/components.css).
 * `uiState()` in components/StatusDot maps any `PodState` onto it; `unknown`
 * exists so a state the SPA has never seen renders instead of crashing.
 */
export type MachineState = 'running' | 'starting' | 'needs' | 'idle' | 'paused' | 'failed' | 'unknown';

/** `ResourceUsage` — both halves optional in the spec. */
export interface ResourceUsage {
  cpu?: Quantity;
  memory?: Quantity;
}
/** `Resources` — `requests` and `limits` are both optional. */
export interface SessionResources {
  requests?: ResourceUsage;
  limits?: ResourceUsage;
}
/** Inlined in the list deliberately (§4.1) — ssh is null for orca, ws null for cmux. */
export interface SessionConnectInline {
  ssh?: string | null;
  ws?: string | null;
}
/**
 * `SessionSummary` — required `[id, runtime, state, ready, namespace, restarts,
 * drift]` since WP101 (C5) added the tenancy field. Everything else the spec
 * leaves optional stays optional here — and so does `namespace`, kept optional
 * in the mirror so every pre-M8 literal (fixtures included) still compiles.
 * That is the difference between a type that lies and one that guards.
 */
export interface SessionSummary {
  id: string;
  runtime: string;
  state: PodState;
  ready: boolean;
  /**
   * The pod's namespace — the M8 tenancy field. Every machine lives in
   * `cmux-u-<username>` except the manager's own namespace, and a member's
   * session list is intersected with the namespaces their grant set carries.
   */
  namespace?: string;
  restarts: number;
  drift: boolean;
  readyContainers?: number;
  node?: string | null;
  startedAt?: Timestamp;
  resources?: SessionResources;
  terminationGracePeriodSeconds?: number;
  connect?: SessionConnectInline;
  etag?: string;
}
export type SessionList = Page<SessionSummary>;

/**
 * Runtime check for the one shape the live stream delivers as `unknown[]`
 * (`WsSnapshot.items`, §13.1 — the snapshot body is `items: {}`). The store is
 * typed `SessionSummary[]`, so a frame from a server that changed the shape has
 * to be filtered, not cast: `applySnapshot` would otherwise store objects with
 * no `id` and every row key/`localeCompare` downstream would throw.
 */
export function isSessionSummary(value: unknown): value is SessionSummary {
  if (typeof value !== 'object' || value === null) return false;
  const v = value as Record<string, unknown>;
  return typeof v.id === 'string' && typeof v.runtime === 'string' && typeof v.state === 'string';
}

/** `SessionVolume` — no `mechanism` field; that belongs to ConfigFileMount (§7.2). */
export interface SessionVolume {
  name?: string;
  claim?: string | null;
  size?: Quantity;
  mountPath?: string | null;
}
/**
 * `SecretRef` — names + fingerprints only (§12.1), one fingerprint per ref.
 * The spec has no `keys[]` array here and no `bytes`/`modifiedAt`: the field
 * names are `byteLength` and `lastModified`.
 */
export interface SecretRef {
  name: string;
  fingerprint: string;
  byteLength?: number | null;
  lastModified?: Timestamp;
}
export interface OwnerRef {
  kind?: string;
  name?: string;
  uid?: string | null;
}
/** The tag is a claim (plain-HTTP registry, mutable :latest); the digest is evidence. */
export interface ImageRef {
  tag?: string;
  digest?: string;
}
/** `SessionCondition` — `status` is the k8s tri-state, not a boolean. */
export interface Condition {
  type?: string;
  status?: 'True' | 'False' | 'Unknown';
  reason?: string | null;
  message?: string | null;
  lastTransitionTime?: Timestamp;
}
export interface SessionPersistence {
  survives?: string[];
  resets?: string;
}
/**
 * `SessionDetail` — `allOf: SessionSummary` plus the detail fields. Note
 * `configMapRefs` is an array of **strings**, not of `{name}` objects.
 */
export interface SessionDetail extends SessionSummary {
  podIP?: string | null;
  conditions?: Condition[];
  volumes?: SessionVolume[];
  configMapRefs?: string[];
  secretRefs?: SecretRef[];
  ownerRefs?: OwnerRef[];
  imageRef?: ImageRef;
  persistence?: SessionPersistence;
}

/** `K8sEvent` — the timestamp is `lastTimestamp`; there is no `ts` field. */
export interface K8sEvent {
  type?: string;
  reason?: string;
  message?: string;
  count?: number;
  lastTimestamp?: Timestamp;
  involvedObject?: { kind?: string; name?: string };
}
export interface EventList {
  items: K8sEvent[];
  nextCursor: string | null;
  totalCount: number;
}

/** `ContainerStatus.restarts` is an object, not a bare number. */
export interface ContainerRestartStatus {
  count?: number;
  reason?: string | null;
}
/** `ContainerStatus.state` is an object, not a bare string. */
export interface ContainerState {
  phase?: string | null;
  startedAt?: Timestamp;
  finishedAt?: Timestamp;
  exitCode?: number | null;
  reason?: string | null;
}
export interface ContainerStatus {
  name?: string;
  image?: string;
  digest?: string;
  restarts?: ContainerRestartStatus;
  state?: ContainerState;
  probes?: Record<string, unknown>;
  resources?: SessionResources;
}
/** `ContainerStatusResponse` — the array is `containers`, not `items`. */
export interface ContainerStatusResponse {
  sessionId?: string;
  containers?: ContainerStatus[];
}

/**
 * `SessionStats` (§4.3) — point-in-time usage as Kubernetes quantities.
 * `cpu`/`memory` are Quantity strings; net and disk are nested objects. There
 * is no `cpuCores`, `memoryBytes` or `netReadBytes` in the contract.
 */
export interface SessionStats {
  sessionId?: string;
  takenAt?: Timestamp;
  cpu?: Quantity;
  memory?: Quantity;
  network?: { rxBytes?: number; txBytes?: number };
  disk?: { readBytes?: number; writeBytes?: number };
  degraded?: Degraded | null;
}

/** `ConnectResponse` (§4.4) — `sessionId` required, the rest optional-or-null. */
export interface ConnectInfo {
  sessionId: string;
  ssh?: { host?: string; port?: number; user?: string; command?: string } | null;
  inCluster?: { dns?: string; sshPort?: number; wsPort?: number };
  knownHosts?: { note?: string; fix?: string };
  /** v1.1: present when a lease (§8) exists. */
  wsLease?: { active?: boolean; expiresAt?: Timestamp } | null;
}

/** `DriftField` — `committed`/`live` are any JSON value, not string|number. */
export interface DriftField {
  path: string;
  committed: unknown;
  live: unknown;
}
/** `DriftResponse` (§4.5) — required `[sessionId, drifted, driftedFields, fields, ignored]`. */
export interface DriftReport {
  sessionId: string;
  drifted: boolean;
  driftedFields: number;
  fields: DriftField[];
  ignored: string[];
  committedAt?: Timestamp;
}

/**
 * `SessionMetricsResponse` (§4.6) — `metric` is a string, not a union. The string carries the
 * collector allowlist's name (`session_cpu` / `session_memory`, internal/collector/queries.go),
 * which is what the handler echoes per series; openapi's SessionMetricsResponse example once
 * named `container_cpu`, the raw cadvisor metric inside session_cpu's query rather than a
 * servable name (WP41 item 3 — the openapi one-line fix is WP40's).
 */
export interface MetricsPoint {
  ts?: Timestamp;
  /** Quantity or float as a string; null when the sample is missing. */
  value?: string | null;
}
export interface MetricsSeries {
  container?: string;
  metric?: string;
  points?: MetricsPoint[];
}
export interface SessionMetrics {
  sessionId?: string;
  range?: string;
  step?: string;
  series?: MetricsSeries[];
  degraded?: Degraded | null;
}

/** `SessionConfig` (§4.8) — what `GET /sessions/{id}/config` returns. */
export interface SessionConfig {
  sessionId?: string;
  env?: Record<string, unknown>;
  files?: ConfigFile[];
  secretRefs?: SecretRef[];
}

// ─── §1.7 shared write shapes ───────────────────────────────────────────────

/** `SessionActionResult` — no `sideEffects`/`reversibility`: those are DryRunResponse's. */
export interface SessionActionResult {
  sessionId?: string;
  action?: string;
  before?: Record<string, unknown>;
  after?: Record<string, unknown>;
  pvc?: { claim?: string; phase?: string } | null;
  persistence?: { survives?: string[]; resetsOnWake?: string[] } | null;
}
/** `ScaleRequest` — `replicas` required, enum 0|1. */
export interface ScaleRequest {
  replicas: 0 | 1;
}
/** `DryRunResponse` — required `[dryRun, action, before, after]`; `dryRun` is the literal `true`. */
export interface DryRunResponse {
  dryRun: true;
  action: string;
  sessionId?: string | null;
  before: Record<string, unknown>;
  after: Record<string, unknown>;
  sideEffects?: string[];
  reversibility?: string;
}
/**
 * Every write's 200 in the spec is `anyOf: <XResult> | DryRunResponse`. The
 * client returns the union; `isDryRun()` picks the arm. Naming the union is the
 * point — a method typed as the plain result is a method that lies.
 */
export type WriteResult<R> = R | DryRunResponse;

/** Narrow a write response: true only on the DryRunResponse arm (`dryRun: true`). */
export function isDryRun(value: unknown): value is DryRunResponse {
  return typeof value === 'object' && value !== null && (value as { dryRun?: unknown }).dryRun === true;
}

/** The three lifecycle actions the SPA can invoke (§4.7). */
export type SessionAction = 'restart' | 'rollout' | 'scale';
/** Back-compat alias: the pre-spec name for the union of the two action arms. */
export type ActionResult = WriteResult<SessionActionResult>;

// ─── M9: provisioning (§4, index rows 44–45) — the wizard's body ───────────

/**
 * `MachineCreateRequest` — POST /api/v1/sessions/{id}'s body. The machine's name
 * rides in the path; this carries what the render needs: the target namespace
 * (one the caller's grant set carries), which of D8's two machine templates
 * renders it, the image the machine runs and the owner stamp.
 *
 * Only `namespace` is required — provision.go answers `validation_failed` for a
 * blank one, and openapi.yaml's `MachineCreateRequest.required` names the same
 * single field. `template` defaults to cmux, `owner` to the actor, and `image`
 * to the template's default (F110, closed the second time): the pinned newest
 * registry tag for the chosen template, held in internal/kube/machine.go's
 * defaultMachineImages and mirrored in CreateMachine.tsx's DEFAULT_IMAGES for
 * the wizard's pre-fill. The v2 3.1 form's resources, storage size and key are
 * the template's committed values until a milestone carries them through the
 * body.
 */
export interface MachineCreateRequest {
  namespace: string;
  template?: 'cmux' | 'orca';
  image?: string;
  owner?: string;
}

// ─── Logs (§5) ──────────────────────────────────────────────────────────────

export interface LogLine {
  ts: string;
  /**
   * `stdout` | `stderr` | `''` (F50). `dto.LogLine` declares the field with no
   * `omitempty`, so it is always on the wire, and the empty string is a real
   * answer: a line the `<RFC3339> <stream> ` prefix cut cannot read has no
   * stream either parser can name. Both parsers answer `''` for it — the
   * streaming half used to answer `"stdout"`, a confident guess standing in
   * for a missing label (F18, settled by WP66).
   */
  stream: 'stdout' | 'stderr' | '';
  text: string;
}
/** `LogsResponse` — only `lines` is required. */
export interface LogPage {
  lines: LogLine[];
  sessionId?: string;
  container?: string;
  truncated?: boolean;
}

// ─── Keys (§6) ──────────────────────────────────────────────────────────────

export interface AuthorizedKey {
  name?: string;
  type?: string;
  comment?: string;
  fingerprint?: string;
  addedAt?: Timestamp;
  addedBy?: string | null;
}
/** `KeysResponse` — both fields optional; `addedBy` is explicitly nullable. */
export interface KeysList {
  secret?: string;
  keys?: AuthorizedKey[];
}
/** `AuthorizedKeyRequest` — `publicKey` required; `comment`/`restart` optional. */
export interface AuthorizedKeyRequest {
  publicKey: string;
  comment?: string;
  restart?: boolean;
}
/** `AuthorizedKeyResult` — what `PUT /keys/authorized` returns on the non-dry arm. */
export interface AuthorizedKeyResult {
  replaced?: boolean;
  fingerprint?: string;
  restart?: { performed?: boolean };
}
/** `HostKeyRegenerateResult` (§6.3) — the non-dry arm of `POST /keys/host:regenerate`. */
export interface HostKeyRegenerateResult {
  regenerated?: boolean;
  fingerprint?: string;
  restart?: { performed?: boolean };
  clientAction?: string;
}

// ─── Config (§7) ────────────────────────────────────────────────────────────

/** §7.2 — the mount semantics teach the caller which edits persist. */
export interface ConfigFileMount {
  path?: string;
  mechanism?: 'init-copy' | 'subPath-readonly';
  writableInPod?: boolean;
  persistsAcrossReplacement?: boolean;
}
/** `ConfigFile` — `name` and `content` required; `size`/`mount` optional. */
export interface ConfigFile {
  name: string;
  content: string;
  size?: number;
  mount?: ConfigFileMount;
}
/** `ConfigEnvResponse` (§7.1) — all three fields optional; no `secretKeys` here. */
export interface ConfigEnv {
  configMap?: string;
  resourceVersion?: string;
  values?: Record<string, string>;
}
/** `PUT /api/v1/config/env/{key}` body — declared inline in the spec, not as a schema. */
export interface ConfigEnvWriteRequest {
  value: string;
  /** Commit message for the history entry. */
  message?: string;
}
/**
 * `ConfigFilesResponse` (§7.1) — the body has no `resourceVersion`: the
 * If-Match target for file writes is the `ETag` **response header** (§1.5),
 * which is why `api.configFiles()` returns `ConfigFilesWithEtag`.
 */
export interface ConfigFiles {
  configMap?: string;
  files?: ConfigFile[];
}
export interface ConfigFilesWithEtag extends ConfigFiles {
  /** The `ETag` header of the GET — the spec puts the etag in the header, not the body. */
  etag: string | null;
}
/** `PUT /api/v1/config/files/{name}` body — declared inline in the spec. */
export interface ConfigFileWriteRequest {
  /** Base64-encoded file content (§1.1). */
  content: string;
  /** Commit message for the history entry. */
  message?: string;
}
/** `ConfigWriteResult` (§7.3) — every field optional-or-null. */
export interface ConfigWriteResult {
  key?: string | null;
  file?: string | null;
  resourceVersion?: string | null;
  restartRequired?: boolean | null;
  persistsAcrossReplacement?: boolean | null;
}
/** `ConfigRevision` — the id is `revId`, the actor is an object, not a string. */
export interface ConfigRevision {
  revId?: string;
  at?: Timestamp;
  actor?: { id?: string; username?: string };
  message?: string;
  target?: string;
}
export interface ConfigHistoryResponse {
  revisions: ConfigRevision[];
  nextCursor: string | null;
  totalCount: number;
}
export interface ConfigDiffResponse {
  revId?: string;
  target?: string;
  changes?: { path?: string; before?: unknown; after?: unknown }[];
}

// ─── Leases (§8, v1.1) ──────────────────────────────────────────────────────

/** `Lease` — required `[v, leaseId, sessionId, sessionUid, tokenHash, port, issuedAt, expiresAt, state]`. */
export interface Lease {
  v: 1;
  leaseId: string;
  sessionId: string;
  sessionUid: string;
  tokenHash: string;
  port: number;
  issuedAt: Timestamp;
  expiresAt: Timestamp;
  state: 'active' | 'expired' | 'revoked' | 'orphaned';
  /** Cleartext token — returned by issue/rotate exactly once; every later read shows the hash. */
  token?: string | null;
  tokenFingerprint?: string | null;
  previousTokenHash?: string | null;
  previousExpiresAt?: Timestamp;
}
/** `LeaseWithToken` — the spec's `allOf: [Lease]`; the cleartext arm of issue/rotate. */
export type LeaseWithToken = Lease;
export interface LeaseTTLRequest {
  ttl: Duration;
}
export interface LeaseListResponse {
  items: Lease[];
  nextCursor: string | null;
  totalCount: number;
}

// ─── Users and tokens (§9, v1.1) ────────────────────────────────────────────

/** `User` — every field optional; `sub` and `groups` were missing from the client. */
export interface User {
  id?: string;
  username?: string;
  source?: 'oidc' | 'local' | 'both';
  sub?: string;
  groups?: string[];
  role?: Role;
  tokenCount?: number;
  /**
   * M8's grant set (§9.2): the namespaces the namespace routes bind to the
   * user. `/api/v1/me` and the user list answer the same field, so the two
   * cannot disagree about who holds what. Nullable because Go's
   * `Namespaces []NamespaceGrant json:"namespaces"` carries no `omitempty`:
   * the wire answers `null` for "nothing granted", so the spec's `required`
   * is not honoured for the empty case.
   */
  namespaces?: string[] | null;
  lastSeenAt?: Timestamp;
}
export interface UserListResponse {
  users: User[];
  nextCursor: string | null;
  totalCount: number;
}
export interface RoleChangeRequest {
  role: Role;
  message?: string;
}
/** `LoginLocalRequest` — the body of `POST /api/v1/login/local`; both fields required (§2.3). */
export interface LoginLocalRequest {
  username: string;
  password: string;
}
/** `LoginResult` — what `POST /api/v1/login/local` returns (not a full `User`). */
export interface LoginResult {
  username?: string;
  role?: Role;
}
export interface ApiToken {
  id?: string;
  name?: string | null;
  owner?: string;
  role?: Role;
  expiresAt?: Timestamp;
  createdAt?: Timestamp;
  lastUsedAt?: Timestamp;
}
export interface TokenCreateRequest {
  name?: string;
  role: Role;
  expiresAt?: Timestamp;
}
/** `TokenCreateResult` — metadata plus the cleartext value, shown exactly once (§2.4). */
export interface TokenCreateResult extends ApiToken {
  token: string;
}
export interface TokenListResponse {
  tokens: ApiToken[];
  nextCursor: string | null;
  totalCount: number;
}

// ─── Namespace grants (§9.2, M8 / WP101) — the per-user grant rows ─────────

/**
 * `NamespaceGrant` — one namespace↔user binding (D2), keyed on the OIDC sub
 * claim. Required: `[namespace, sub, username, grantedAt]`.
 */
export interface NamespaceGrant {
  namespace: string;
  sub: string;
  username: string;
  grantedAt: Timestamp;
}
/** `NamespaceGrantRequest` — the body of `POST /api/v1/users/{id}/namespaces`; `namespace` required. */
export interface NamespaceGrantRequest {
  namespace: string;
  /** Feeds the audit entry. */
  message?: string;
}
/** `NamespaceListResponse` — `GET /api/v1/users/{id}/namespaces`; the array is `namespaces`, not `items`. */
export interface NamespaceListResponse {
  /** Nullable: `dto.go`'s `Namespaces` carries no `omitempty`, so `null` is the empty shape. */
  namespaces: NamespaceGrant[] | null;
  nextCursor: string | null;
  totalCount: number;
}

// ─── Machine owner (index rows 50–51, wp-users-rbac) — the D8 stamp ────────

/**
 * `MachineOwnerResponse` — the `cmux.io/owner` annotation off the machine's
 * StatefulSet. Nullable because the absence is a real state: a fixture machine,
 * or one created before the stamp existed, answers `{"owner": null}`.
 */
export interface MachineOwnerResponse {
  owner?: string | null;
}

/** `MachineOwnerChangeRequest` — the body of `PUT /api/v1/sessions/{id}/owner`; `owner` required. */
export interface MachineOwnerChangeRequest {
  owner: string;
  /** Feeds the audit entry. */
  message?: string;
}

// ─── M10: terminal sessions (index rows 46–49) — the ts_ rows ──────────────

/**
 * `TerminalSession` — one ts_ row (D4/D5): tmux holds the bytes, the store holds
 * this metadata. `socket` is the tmux server the session lives on
 * (`cmux-<appuser>`), so sessions are scoped per app-user. Required on the wire:
 * `[id, name, machine, namespace, owner, createdAt, lastSeenAt]`. The `id` is
 * what the `/ws/exec` frame's `pid` carries (§13.3's third filed edit: the pid
 * ended the per-socket mint and *is* the ts_ row's id) — a durable identity, not
 * a claim about a process on the machine.
 */
export interface TerminalSession {
  id: string;
  /** The tmux session name (the -s value); the ts_ table's UNIQUE column. */
  name: string;
  /**
   * WS1: the ?tab= label the row's session was created under (derived from the
   * row id, ts_<label>_<mint>); absent on rows minted without a tab label —
   * a bare dial's, a POST's. A row the page joins on for its resume token
   * must carry the label the id was minted under.
   */
  label?: string;
  /**
   * Optional, not nullable: `dto.go`'s `Socket` is a `*string` with
   * `omitempty`, so the empty shape is the key being **absent** — never
   * `null` on the wire (F108; the old `string | null` was a lie in the type).
   */
  socket?: string;
  machine: string;
  namespace: string;
  owner: string;
  createdAt: Timestamp;
  lastSeenAt: Timestamp;
}

/**
 * `TerminalSessionList` — GET /api/v1/terminals. `items` is the array field's
 * name here (not `namespaces` like §9.2); nullable on the same Go convention as
 * `NamespaceListResponse`: a bare `[]` slice with no `omitempty` marshals `null`
 * when the store answers none.
 */
export interface TerminalSessionList {
  items: TerminalSession[] | null;
  nextCursor: string | null;
  totalCount: number;
}

/** `TerminalSessionRequest` — POST /api/v1/terminals' body; only `machine` is required. */
export interface TerminalSessionRequest {
  machine: string;
  /** The tmux session name; derived from the row id when empty. */
  name?: string;
  /** Defaults to the machine pod's namespace. */
  namespace?: string;
}

// ─── Audit (§10) ────────────────────────────────────────────────────────────

export interface AuditActor {
  id?: string;
  username?: string;
  /** openapi.yaml's enum: [oidc, local, token, none] — `none` came with WP36 (WP38 added it here). */
  via?: 'oidc' | 'local' | 'token' | 'none';
}
/** `AuditEntry` — every field is optional in the spec, `actor` included. */
export interface AuditEntry {
  id?: string;
  at?: Timestamp;
  actor?: AuditActor;
  action?: string;
  sessionId?: string | null;
  before?: Record<string, unknown> | null;
  after?: Record<string, unknown> | null;
  idempotencyKey?: string | null;
  requestId?: string | null;
  userAgent?: string | null;
}
export interface AuditListResponse {
  items: AuditEntry[];
  nextCursor: string | null;
  totalCount: number;
}

// ─── Metrics proxy (§11) ────────────────────────────────────────────────────

/**
 * One element of `QueryResponse.data.result`. The spec types the array items as
 * generic objects; this is the projection the SPA reads — `value` on an instant
 * query, `values` on a range query.
 */
export interface PrometheusSeries {
  metric?: Record<string, string>;
  value?: [number, string];
  values?: [number, string][];
}
/** `QueryResponse` — `status` and `data` are both required. */
export interface QueryResult {
  status: 'success' | 'degraded' | 'error';
  data: { resultType: 'scalar' | 'vector' | 'matrix'; result: PrometheusSeries[] };
  degraded?: Degraded | null;
}

// ─── Secrets policy (§12) ───────────────────────────────────────────────────

/** `SecretRevealRequest` — `reason` required, min 8 chars, recorded in the audit entry. */
export interface SecretRevealRequest {
  reason: string;
}
/**
 * `SecretRevealResponse` — there is no `session` field on it. The UI attributes
 * a reveal to the row it came from, not to a field the schema doesn't have.
 */
export interface RevealResult {
  revealed?: boolean;
  key?: string;
  value?: string;
  revealedAt?: Timestamp;
  /** The 120s framing is the SPA's contract: countdown + copy button. */
  expiresIn?: string;
}

// ─── WebSocket frames (§13) — one type per frame the spec declares ──────────

export interface WsFrame {
  v: 1;
  type: string;
}

// /api/v1/ws/live — serverFrames: hello, snapshot, delta, error; client: subscribe
export interface WsHello extends WsFrame {
  type: 'hello';
  resumeToken: string;
  serverTime: Timestamp;
  resources: string[];
}
export interface WsSubscribe extends WsFrame {
  type: 'subscribe';
  resources?: string[];
}
export interface WsSnapshot extends WsFrame {
  type: 'snapshot';
  resource: string;
  items: unknown[];
  resynced?: boolean;
}
export interface WsDelta extends WsFrame {
  type: 'delta';
  resource: string;
  /** The spec's enum is `[update, delete]` — there is no `add`. */
  op: 'update' | 'delete';
  id: string;
  item: SessionSummary | null;
  seq: number;
}
export interface WsErrorFrame extends WsFrame {
  type: 'error';
  code: string;
  message: string;
}
export type LiveFrame = WsHello | WsSnapshot | WsDelta | WsErrorFrame;

// /api/v1/ws/logs — serverFrames: lines, switched, end, error; client: switch
/** Batched log lines — max 200 lines or 250ms (§13.2). The stream never sends a bare line. */
export interface WsLinesFrame extends WsFrame {
  type: 'lines';
  container: string;
  lines: LogLine[];
}
export interface WsSwitchFrame extends WsFrame {
  type: 'switch';
  container: string;
}
export interface WsSwitchedFrame extends WsFrame {
  type: 'switched';
  container: string;
  position: 'tail' | 'since';
  since?: Timestamp;
}
export interface WsEndFrame extends WsFrame {
  type: 'end';
  reason: 'pod_replaced' | 'log_truncated' | 'idle';
  container: string;
}
export type LogsFrame = WsLinesFrame | WsSwitchedFrame | WsEndFrame | WsErrorFrame;

// /api/v1/ws/exec — serverFrames: exec, exit, error + raw binary output; client: resize + stdin
/**
 * Sent once at exec attach (§13.3). M10's filed edit: `pid` is no longer a
 * per-socket mint — it is the id of the session's `TerminalSession` row, the
 * same id across every reconnect and the id /api/v1/terminals/{id} addresses.
 */
export interface WsExecFrame extends WsFrame {
  type: 'exec';
  pid: string;
  startedAt: Timestamp;
  /**
   * WS1: the ?tab= label the session was dialled under, echoed back so a page
   * keeping N tabs open can pair each frame to its tab. Absent on the legacy
   * keyless dial (omitempty on the Go side).
   */
  tab?: string;
}
/** Client control frame — the only structured frame the terminal sends. */
export interface WsResizeFrame extends WsFrame {
  type: 'resize';
  cols: number;
  rows: number;
}
/** The shell ended. A client that ignores this reconnects forever. */
export interface WsExitFrame extends WsFrame {
  type: 'exit';
  exitCode: number;
}
export type ExecFrame = WsExecFrame | WsExitFrame | WsErrorFrame;

export type LiveStatus = 'connecting' | 'live' | 'reconnecting';
