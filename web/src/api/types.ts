/**
 * Typed shapes of the REST contract — hand-written against docs/api.md §4–§13
 * because `api/openapi.yaml` (WP4) does not exist in this worktree yet. Where
 * WP4's file lands, `openapi-check` regenerates this layer from the spec and
 * this file becomes the generated output; the names below follow the spec's own
 * prose, not invention.
 */

// ─── Envelope & pagination (§1.3, §1.4) ────────────────────────────────────

export interface ErrorBody {
  code: string;
  message: string;
  requestId?: string;
  details?: Record<string, unknown>;
}
export interface ErrorEnvelope {
  error: ErrorBody;
}
export interface Page<T> {
  items: T[];
  nextCursor: string | null;
  totalCount: number;
}

// ─── Sessions & lifecycle (§4) ──────────────────────────────────────────────

export type MachineState =
  | 'running'
  | 'starting'
  | 'needs'
  | 'idle'
  | 'paused'
  | 'failed';

export interface QuantityPair {
  cpu: string;
  memory: string;
}
export interface SessionResources {
  requests: QuantityPair;
  limits: QuantityPair;
}
/** Inlined in the list deliberately — the Connect panel costs zero extra requests (§4.1). */
export interface SessionConnectInline {
  ssh: string | null;
  ws: string | null;
}
export interface SessionSummary {
  id: string;
  runtime: string;
  state: MachineState;
  ready: boolean;
  readyContainers: number;
  node: string;
  restarts: number;
  startedAt: string;
  resources: SessionResources;
  terminationGracePeriodSeconds: number;
  drift: boolean;
  connect: SessionConnectInline;
  etag: string;
}
export interface VolumeRef {
  name: string;
  claim?: string;
  mountPath: string;
  size?: string;
  mechanism?: string;
}
export interface SecretRef {
  name: string;
  keys: { name: string; fingerprint: string; bytes?: number; modifiedAt?: string }[];
}
export interface ConfigMapRef {
  name: string;
}
export interface OwnerRef {
  kind: string;
  name: string;
}
export interface ImageRef {
  /** tag is a claim; the digest is evidence — the registry is plain HTTP with mutable :latest. */
  tag: string | null;
  digest: string | null;
}
export interface Condition {
  type: string;
  status: string;
  reason?: string;
}
export interface SessionDetail extends SessionSummary {
  podIP: string | null;
  conditions: Condition[];
  volumes: VolumeRef[];
  configMapRefs: ConfigMapRef[];
  secretRefs: SecretRef[];
  ownerRefs: OwnerRef[];
  imageRef: ImageRef;
  persistence: { survives: string[]; resets: string };
}

export interface K8sEvent {
  ts: string;
  type: string;
  reason: string;
  message: string;
}

export interface ContainerStatus {
  name: string;
  image: string;
  digest?: string;
  restarts: number;
  lastRestartReason?: string;
  state: string;
  exitCode?: number;
}

export interface SessionStats {
  cpuCores?: number;
  cpuAvg1h?: number;
  memoryBytes?: number;
  memoryLimitBytes?: number;
  netReadBytes?: number;
  netWriteBytes?: number;
  degraded?: { reason: string; checkedAt: string };
}

export interface ConnectInfo {
  sessionId: string;
  ssh: { host: string; port: number; user: string; command: string } | null;
  inCluster: { dns: string; sshPort: number; wsPort: number };
  knownHosts: { note: string; fix: string };
}

export interface DriftField {
  path: string;
  committed: string | number;
  live: string | number;
}
export interface DriftReport {
  sessionId: string;
  drifted: boolean;
  committedAt: string;
  driftedFields: number;
  fields: DriftField[];
  ignored: string[];
}

export interface MetricsSeries {
  container: string;
  metric: 'cpu' | 'memory';
  points: { ts: string; value: number }[];
}
export interface SessionMetrics {
  sessionId: string;
  range: string;
  series: MetricsSeries[];
  degraded?: { reason: string; checkedAt: string };
}

// ─── Actions (§4.7) ────────────────────────────────────────────────────────

export type SessionAction = 'restart' | 'rollout' | 'scale';
export interface ActionResult {
  sessionId: string;
  action: string;
  before: Record<string, unknown>;
  after: Record<string, unknown>;
  sideEffects?: string[];
  reversibility?: string;
}

// ─── Logs (§5) ──────────────────────────────────────────────────────────────

export interface LogLine {
  ts: string;
  stream: 'stdout' | 'stderr';
  text: string;
}
export interface LogPage {
  sessionId: string;
  container: string;
  truncated: boolean;
  lines: LogLine[];
}

// ─── Keys (§6) ──────────────────────────────────────────────────────────────

export interface AuthorizedKey {
  name: string;
  type: string;
  comment: string;
  fingerprint: string;
  addedAt: string;
  addedBy: string;
}
export interface KeysList {
  secret: string;
  keys: AuthorizedKey[];
}

// ─── Config (§7) ────────────────────────────────────────────────────────────

export interface ConfigEnv {
  configMap: string;
  resourceVersion: string;
  values: Record<string, string>;
  /** Keys sourced from ade-agent-keys — fingerprints only, never values (§12). */
  secretKeys?: { name: string; fingerprint: string; bytes?: number; modifiedAt?: string }[];
}
export interface FileMount {
  path: string;
  mechanism: 'init-copy' | 'subPath-readonly';
  writableInPod: boolean;
  persistsAcrossReplacement: boolean;
}
export interface ConfigFile {
  name: string;
  content: string;
  size: number;
  mount: FileMount;
}
export interface ConfigFiles {
  configMap: string;
  /** If-Match target for file edits; present when the endpoint projects it. */
  resourceVersion?: string;
  files: ConfigFile[];
}

// ─── Secrets policy (§12) ───────────────────────────────────────────────────

export interface RevealResult {
  revealed: boolean;
  /** The machine the key is mounted on — echoed so the UI can attribute it. */
  session: string;
  key: string;
  value: string;
  revealedAt: string;
  /** The 120s framing is the SPA's contract: countdown + copy button. */
  expiresIn: string;
}

// ─── Metrics proxy (§11) ────────────────────────────────────────────────────

export interface PrometheusSeries {
  metric: Record<string, string>;
  values: [number, string][];
}
export interface QueryResult {
  status?: string;
  data: { resultType: string; result: PrometheusSeries[] };
  degraded?: { reason: string; checkedAt: string };
}

// ─── Users, audit, version (§3, §9, §10) ────────────────────────────────────

export interface User {
  id: string;
  username: string;
  source: 'oidc' | 'local' | 'both';
  role: 'read-only' | 'member' | 'admin';
  tokenCount?: number;
  lastSeenAt?: string;
}

export interface AuditEntry {
  id: string;
  at: string;
  actor: { id: string; username: string; via: string };
  action: string;
  sessionId: string | null;
  before?: Record<string, unknown>;
  after?: Record<string, unknown>;
  idempotencyKey?: string;
  requestId?: string;
  userAgent?: string;
}

export interface VersionInfo {
  version: string;
  commit: string;
}

// ─── WebSocket frames (§13) — shared by the three streams ───────────────────

export interface WsFrame {
  v: 1;
  type: string;
}
export interface WsHello extends WsFrame {
  type: 'hello';
  resumeToken: string;
  serverTime: string;
  resources: string[];
}
export interface WsDelta extends WsFrame {
  type: 'delta';
  resource: 'sessions' | 'drift' | 'audit';
  op: 'update' | 'delete' | 'add';
  id: string;
  item: SessionSummary | null;
  seq: number;
}
export interface WsSnapshot extends WsFrame {
  type: 'snapshot';
  resource: 'sessions' | 'drift' | 'audit';
  items: SessionSummary[];
  resynced?: boolean;
}
export interface WsErrorFrame extends WsFrame {
  type: 'error';
  code: string;
  message: string;
}

export type LiveStatus = 'connecting' | 'live' | 'reconnecting';