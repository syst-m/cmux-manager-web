/**
 * fixtures.ts — the typed view over e2e/fixtures/kube.json, and the only place the journey specs
 * take their expectations from.
 *
 * Why the specs re-derive from the fixture instead of reading the API response they are about to
 * compare against: the bug class this layer exists to catch is "the page renders fine but shows the
 * wrong number". If a spec asserted the DOM against the JSON the same server just served, a wrong
 * projection in internal/api would be invisible — page and assertion would be wrong together, and
 * the test would only prove the HTTP layer round-trips. So this file reproduces, in TypeScript, what
 * internal/api and web/src/lib do in their own languages, and the spec compares the DOM to *that*.
 * When the two implementations disagree the spec fails, which is the only way to tell a rendering bug
 * apart from a projection bug.
 *
 * Mirrored derivations (each citation names the source this file reproduces):
 *   runtime        api/sessions.go podRuntime      — image repo name first ("cmux"/"orca"), label as fallback
 *   state          api/sessions.go podState        — deletionTimestamp → cmux.io/NeedsInput condition → lowercase status.phase
 *   ready          api/sessions.go podReady        — AND over status.containerStatuses[].ready
 *   restarts       api/sessions.go (summary)       — sum of containerStatuses[].restartCount
 *   resources      api/sessions.go (summary)       — spec.containers[0].resources, verbatim
 *   connect        api/sessions.go podConnect      — cmux → cmux@<podIP>:2222; orca → http://<name>.<ns>.svc.cluster.local:6768
 *   imageRef       api/sessions.go splitImage      — tag after the last colon, digest after the @
 *   secretRefs     api/sessions.go secretRef       — sha256 over "key\0value\0" per key, sorted (api.md §12.3), and the name only when the Secret lives in another namespace
 *   userNamespace  api/login.go seedUser            — the cmux-u-<username> grant and pod-namespace convention (M8)
 *   configMapRefs  api/sessions.go (detail)        — spec.volumes[].configMap.name
 *   volumes        api/sessions.go (detail)        — name + mountPath + claim + the PVC's requested size
 *   persistence    api/sessions.go podPersistence  — PVC-backed mount paths + the spec's own "resets" sentence
 *   startedAt      api/sessions.go podStartTime    — earliest containerState.running, else status.startTime
 *   uiState/label  web/src/components/StatusDot.tsx — the spec state → the design system's six words
 *   humanQuantity  web/src/lib/format.ts           — "500m" → "500m"
 *   gib            web/src/lib/format.ts           — "4Gi" → 4
 *   initials       web/src/lib/format.ts           — "admin" → "AD"
 *
 * The two ConfigMap names are api/config.go's `configMapEnv` / `configMapFiles` constants; the two
 * ports (2222 ssh, 6768 orca-gateway) are api/sessions.go's `cmuxSSHPort` / `orcaWSPort`.
 */

import { createHash } from 'node:crypto';
import { existsSync, readFileSync } from 'node:fs';
import { join } from 'node:path';

// Where kube.json lives, from wherever this module is loaded. Playwright transpiles .ts to
// CommonJS (there is no package.json at the repo root to say otherwise), so __dirname is defined —
// but the two plausible cwds are listed too, so the module also resolves when the suite is started
// from web/ (npm run e2e) or from the repo root (make e2e). E2E_FIXTURES overrides everything,
// which is how a harness points the specs at a variant fixture set.
declare const __dirname: string | undefined;
function resolveFixturesFile(): string {
  if (process.env.E2E_FIXTURES) return process.env.E2E_FIXTURES;
  const candidates = [
    typeof __dirname === 'string' ? join(__dirname, '..', 'fixtures', 'kube.json') : undefined,
    join(process.cwd(), 'fixtures', 'kube.json'),
    join(process.cwd(), 'e2e', 'fixtures', 'kube.json'),
    join(process.cwd(), '..', 'e2e', 'fixtures', 'kube.json'),
  ].filter((p): p is string => typeof p === 'string');
  const found = candidates.find((p) => existsSync(p));
  if (!found) {
    throw new Error(`e2e/lib/fixtures: kube.json not found (looked in: ${candidates.join(', ')})`);
  }
  return found;
}

export const FIXTURES_FILE = resolveFixturesFile();

// ——— the fixture's own shape ——————————————————————————————————————————————————————————————

export interface OwnerRef {
  kind: string;
  name: string;
  uid?: string;
  controller?: boolean;
}

export interface ObjectMeta {
  name: string;
  namespace: string;
  uid?: string;
  resourceVersion?: string;
  creationTimestamp?: string;
  deletionTimestamp?: string;
  labels?: Record<string, string>;
  annotations?: Record<string, string>;
  ownerReferences?: OwnerRef[];
}

export interface ContainerSpec {
  name: string;
  image: string;
  resources?: {
    requests?: Record<string, string>;
    limits?: Record<string, string>;
  };
  volumeMounts?: { name: string; mountPath: string; readOnly?: boolean }[];
}

export interface Volume {
  name: string;
  configMap?: { name: string };
  secret?: { secretName: string };
  persistentVolumeClaim?: { claimName: string };
}

export interface ContainerStatus {
  name: string;
  ready: boolean;
  restartCount: number;
  image: string;
  imageID?: string;
  started?: boolean;
  state?: { running?: { startedAt?: string }; waiting?: { reason?: string }; terminated?: { startedAt?: string } };
}

export interface Pod {
  apiVersion: string;
  kind: string;
  metadata: ObjectMeta;
  spec: {
    nodeName?: string;
    terminationGracePeriodSeconds?: number;
    containers: ContainerSpec[];
    volumes?: Volume[];
  };
  status: {
    phase: string;
    podIP?: string;
    hostIP?: string;
    startTime?: string;
    conditions?: { type: string; status: string; lastTransitionTime?: string }[];
    containerStatuses?: ContainerStatus[];
  };
}

export interface ConfigMap {
  apiVersion: string;
  kind: string;
  metadata: ObjectMeta;
  data?: Record<string, string>;
}

export interface Secret {
  apiVersion: string;
  kind: string;
  metadata: ObjectMeta;
  data?: Record<string, string>;
}

/**
 * A fixture account the auth Secret's `users.json` key lists beside the admin — WP103's second
 * account (the member), F114's third (the read-only one). `grants` is the grant set login.go seeds
 * at every login — the `cmux-u-<username>` rule, restated — and 17-tenancy asserts it by value, so
 * the block and the rule below are checked against each other rather than trusted to agree.
 *
 * The name says "member" because that is the account it was written for; F114 reuses the shape rather
 * than inventing a parallel one, because the two blocks differ only in the `role` string.
 */
export interface MemberUser {
  username: string;
  password: string;
  displayName?: string;
  email?: string;
  role: string;
  grants: string[];
}

export interface Fixtures {
  _comment?: string;
  namespace: string;
  /** WP108: the scratch namespace journey 18 provisions into; part of the managed set. */
  scratchNamespace: string;
  credentials: { username: string; password: string; token: string };
  member: MemberUser;
  /**
   * F114: the read-only account. It exists for one reason — `TerminalPage.tsx`'s read-only notice
   * was unreachable from a browser, because no account in the fixture held `auth.RoleReadOnly`'s
   * value, so the branch 20-terminal-readonly walks had no subject to sign in as. The role itself
   * is not new: internal/auth/auth.go:29 has always named it, and api.md §2.6's 403-with-
   * requiredRole exists because of it.
   */
  readOnly: MemberUser;
  pods: Pod[];
  statefulSets: Record<string, unknown>[];
  services: Record<string, unknown>[];
  configMaps: ConfigMap[];
  secrets: Secret[];
  persistentVolumeClaims: Record<string, unknown>[];
  events: Record<string, unknown>[];
}

export const fixtures: Fixtures = JSON.parse(readFileSync(FIXTURES_FILE, 'utf8')) as Fixtures;

export const namespace = fixtures.namespace;
export const credentials = fixtures.credentials;
export const member: MemberUser = fixtures.member;
/** F114: the read-only account, beside the member. See the `Fixtures.readOnly` docblock. */
export const readOnly: MemberUser = fixtures.readOnly;

/**
 * WP108: the scratch namespace, and the managed set the informers fan over. e2e/server.sh exports
 * CMXW_KUBE_NAMESPACES with exactly this pair, so the app watches both namespaces and the admin's
 * unscoped list answers both — which is why `pods` below is the managed set and not one namespace's.
 */
export const scratchNamespace = fixtures.scratchNamespace;
export const managedNamespaces: string[] = [namespace, scratchNamespace];

/**
 * The pods the app can see — and every leg's expectation set is built from this list.
 *
 * WP103 spread the fixture across two namespaces, and the app only ever loaded one: the informer
 * factory was namespace-scoped (`informers.WithNamespace`) and `cache.go` read the pod lister through
 * `Pods(cfg.Namespace)`. WP104's fan (CMXW_KUBE_NAMESPACES) widened that to a *set*, and WP108 put
 * the scratch namespace in it — so the managed set is `ade-sandbox` plus `ade-scratch`, and `pods`
 * is the managed set. The member's own namespace still holds machines the app never loads
 * (`memberPods`), which is why `?namespace=<the member's>` answers 200 with zero items and why
 * `17-tenancy` states that scoping and tenancy are two independent intersections. A spec that took
 * the file's whole array would expect machines on a page that serves fewer.
 */
export const pods: Pod[] = fixtures.pods.filter((p) => managedNamespaces.includes(p.metadata.namespace));

/**
 * The role the seeded user ends up with. auth/local.go:169 falls back to RoleAdmin when the Secret
 * carries no `admin-role` key — which is the shape the fixtures' cmux-manager-web-auth Secret uses —
 * so the value is derived from a rule in Go, not from the JSON. Naming it here keeps 01-login and
 * every shell assertion reading one constant instead of each restating "admin".
 */
export const sessionRole = 'admin';

// ——— the tenancy fixtures (M8 / WP101-WP103) ————————————————————————————————————————————

/**
 * D2's convention, restated: login.go's seedUser grants `cmux-u-<username>` at both mints, and the
 * pod namespace an account's sessions live in is that same name. Both fixture accounts derive their
 * namespace from the rule rather than restating it, so a rename in the JSON moves the assertion.
 */
export function userNamespace(username: string): string {
  return `cmux-u-${username}`;
}

/** The admin account's own namespace grant — the set the panel shows before 17 grants it anything. */
export const adminNamespace = userNamespace(credentials.username);

/** The member account's own namespace grant, the one every leg of 17-tenancy scopes against. */
export const memberNamespace = userNamespace(member.username);

/** The member's grant set as the fixture states it. */
export const memberGrants: string[] = member.grants;

/** F114: the read-only account's own namespace grant, and its set as the fixture states it. */
export const readOnlyNamespace = userNamespace(readOnly.username);
export const readOnlyGrants: string[] = readOnly.grants;

/**
 * F114: the role the read-only account must hold, spelled out rather than read from the JSON.
 *
 * The whole finding was that a fixture account for this role did not exist, so the value is a
 * constant here and the check below fails when the fixture stops holding it — a `.readOnly` block
 * that drifted to `member` would otherwise turn 20-terminal-readonly into a leg that asserts a
 * member sees a read-only notice, which is a different (and wrong) claim that happens to pass.
 */
export const readOnlyRole = 'read-only';

/**
 * Every account `POST /api/v1/login/local` will authenticate, keyed by username: the password to sign
 * in with and the role the server must answer. One table rather than a per-spec guess, because both
 * halves are read at the same moment — session.ts's `logInViaApi` compares the response's role to
 * `fixtureRole(username)`, and a leg that signed in as an account the fixture does not hold would
 * otherwise be compared against somebody else's role.
 *
 * The admin's password comes from the flat `.credentials` pair and its role from `sessionRole`
 * (auth/local.go's no-`admin-role` fallback, derived rather than stored); the other two come from
 * their blocks. F114 added the third row.
 */
export const fixtureAccounts: Readonly<Record<string, { password: string; role: string }>> = {
  [credentials.username]: { password: credentials.password, role: sessionRole },
  [member.username]: { password: member.password, role: member.role },
  [readOnly.username]: { password: readOnly.password, role: readOnlyRole },
};

/** The role the fixture says `username` holds. Throws on an account the fixture does not hold. */
export function fixtureRole(username: string): string {
  const row = fixtureAccounts[username];
  if (!row) {
    throw new Error(
      `e2e/lib/fixtures: ${username} is not one of the fixture's accounts ` +
        `(${Object.keys(fixtureAccounts).join(', ')}) — e2e/fixtures/kube.json's .credentials, ` +
        `.member and .readOnly are the three POST /api/v1/login/local will authenticate`,
    );
  }
  return row.role;
}

/** The password the fixture signs `username` in with. Same guard as `fixtureRole`. */
export function passwordFor(username: string): string {
  const row = fixtureAccounts[username];
  if (!row) {
    throw new Error(`e2e/lib/fixtures: no fixture password for ${username}`);
  }
  return row.password;
}

/**
 * The two namespaces the fixture cluster spans, and the check that keeps 17 honest about both.
 *
 * "Cannot enumerate a machine in another namespace" is a claim about the grant set and nothing else
 * if the other namespace holds no machines: the denial reads the same either way, and a fixture that
 * emptied it would satisfy the assertion by accident. So the pod set is required to *partition* —
 * every pod lives in the manager's namespace or the member's, both halves non-empty, and the
 * member's grant block names exactly the namespace their pods live in. A fixture that drifts to one
 * namespace, or whose `.member.grants` stops matching the rule it restates, fails here rather than
 * silently turning 17's scoping leg into a tautology.
 */
export const memberPods: Pod[] = fixtures.pods.filter((p) => p.metadata.namespace === memberNamespace);
export const managerPods: Pod[] = fixtures.pods.filter((p) => p.metadata.namespace === namespace);

if (!member?.username || !member.password || !member.role) {
  throw new Error(`e2e/lib/fixtures: ${FIXTURES_FILE} has no usable .member block (username/password/role)`);
}
if (memberGrants.length !== 1 || memberGrants[0] !== memberNamespace) {
  throw new Error(
    `e2e/lib/fixtures: .member.grants is ${JSON.stringify(memberGrants)}, but login.go's ` +
      `cmux-u-<username> rule gives alice ${JSON.stringify([memberNamespace])}`,
  );
}
// F114: the same two checks the member block gets, on the read-only one. A users.json account that
// is not in the Secret cannot be signed into at all, and one whose grant block drifts from the rule
// it restates would make every grant assertion about it a claim about the fixture rather than about
// the server.
if (!readOnly?.username || !readOnly.password || !readOnly.role) {
  throw new Error(`e2e/lib/fixtures: ${FIXTURES_FILE} has no usable .readOnly block (username/password/role)`);
}
if (readOnly.role !== readOnlyRole) {
  throw new Error(
    `e2e/lib/fixtures: .readOnly.role is ${JSON.stringify(readOnly.role)}, but 20-terminal-readonly ` +
      `signs in as this account to reach the read-only branch — it must be ${JSON.stringify(readOnlyRole)} ` +
      `(auth.RoleReadOnly, internal/auth/auth.go)`,
  );
}
if (readOnlyGrants.length !== 1 || readOnlyGrants[0] !== readOnlyNamespace) {
  throw new Error(
    `e2e/lib/fixtures: .readOnly.grants is ${JSON.stringify(readOnlyGrants)}, but login.go's ` +
      `cmux-u-<username> rule gives ${readOnly.username} ${JSON.stringify([readOnlyNamespace])}`,
  );
}
if (readOnly.username === member.username || readOnly.username === credentials.username) {
  throw new Error(
    `e2e/lib/fixtures: .readOnly.username (${readOnly.username}) is another account's — F114's leg ` +
      `needs a third subject, not a second name for one of the two that already exist`,
  );
}
// The block and the Secret are two rows of one fact: the spec signs in with `.readOnly`, the server
// authenticates against the `users.json` key the cmux-manager-web-auth Secret carries. Both fixture
// accounts are checked against that key here, because the failure mode of a block without a Secret
// row is a 401 at the first login and nothing that names the missing row.
{
  const authSecret = fixtures.secrets.find((s) => s.metadata.name === 'cmux-manager-web-auth');
  const listed: { username?: string; role?: string }[] = authSecret?.data?.['users.json']
    ? (JSON.parse(Buffer.from(authSecret.data['users.json'], 'base64').toString('utf8')) as { username?: string; role?: string }[])
    : [];
  for (const account of [member, readOnly]) {
    const row = listed.find((u) => u.username === account.username);
    if (!row) {
      throw new Error(
        `e2e/lib/fixtures: ${account.username} has a top-level block but no row in the ` +
          `cmux-manager-web-auth Secret's users.json key — POST /api/v1/login/local would 401`,
      );
    }
    if (row.role !== account.role) {
      throw new Error(
        `e2e/lib/fixtures: the Secret lists ${account.username} as ${JSON.stringify(row.role)} ` +
          `but the block says ${JSON.stringify(account.role)} — the spec and the server disagree`,
      );
    }
  }
}
if (memberPods.length === 0 || memberPods.length === fixtures.pods.length || managerPods.length === 0) {
  throw new Error(
    `e2e/lib/fixtures: the fixture cluster spans one namespace only — ${memberPods.length} of ` +
      `${fixtures.pods.length} pods live in ${memberNamespace}, so 17-tenancy's ?namespace= denials ` +
      `would be satisfied by an empty foreign namespace rather than by the grant set`,
  );
}

/** The fixture pod names of one namespace, sorted the way `machines` sorts them. */
function idsIn(namespaceOf: string): string[] {
  return fixtures.pods
    .filter((p) => p.metadata.namespace === namespaceOf)
    .map((p) => p.metadata.name)
    .sort((a, b) => a.localeCompare(b));
}

/** The machines the member may enumerate: the pods in the namespace her grant names. */
export const memberMachineIds: string[] = idsIn(memberNamespace);

/**
 * The machines the admin's unscoped list answers — the whole managed cluster. WP108 widened the
 * managed set with the scratch namespace (see `pods` above), so this is the managed set's ids and
 * not one namespace's: 17-tenancy's admin-side control ("the admin's list is the whole cluster")
 * reads it. The scratch namespace starts empty — the machine journey 18 provisions there is created
 * and torn down inside that leg — so today the two readings coincide; the definition follows the
 * managed set, not the fixture's current contents, so a future fixture pod in the scratch namespace
 * moves this and the app together. The member may enumerate neither half — her grant names neither
 * namespace.
 */
export const managerMachineIds: string[] = managedNamespaces.flatMap(idsIn).sort((a, b) => a.localeCompare(b));

/**
 * One machine the member holds no grant for — the 404-by-id leg's target, taken as the first of the
 * manager's machines rather than typed, so it follows the fixture.
 */
export const foreignMachineId: string = managerMachineIds[0];

// api/config.go's constants, restated so a spec that wants "the env ConfigMap" never hardcodes a name.
export const CONFIG_MAP_ENV = 'ade-agent-env';
export const CONFIG_MAP_FILES = 'ade-agent-files';

// ——— the WP108 write bodies (M9's wizard, M10's terminal rows) ———————————————————————————

/**
 * POST /api/v1/sessions/{id}'s body — dto.MachineCreateRequest. The name rides the URL path; the
 * wizard renders more fields (resources, storage, key) than the body carries — the four below are
 * what travels. `namespace` is required — provision.go answers validation_failed for a blank
 * one — while an empty `owner` takes the actor, an empty `template` takes cmux, and (F110,
 * closed) an empty `image` takes the template's default, the pinned newest registry tag in
 * internal/kube/machine.go. This interface keeps `image` required: every journey fills it
 * explicitly, so the fixture stays stricter than the wire.
 */
export interface MachineCreateBody {
  namespace: string;
  template: 'cmux' | 'orca';
  image: string;
  owner: string;
}

/**
 * One /api/v1/terminals row — store.TerminalSession's projection, the ts_ identity the exec hub
 * mints and the pid /ws/exec's exec frame carries. Declared here (not imported from web/src) the
 * way every other body in this file is: the mirror is self-contained, and a drift between the two
 * fails the leg that reads it rather than the build.
 */
export interface TerminalSessionRow {
  id: string;
  /** The tmux session name (the -s value); derived from the row id when the row was created bare. */
  name: string;
  /** Nullable: the tmux socket's owner half, cmux-<appuser>; null is the empty shape. */
  socket: string | null;
  machine: string;
  namespace: string;
  owner: string;
}

// api/sessions.go's port constants.
const CMUX_SSH_PORT = 2222;
const ORCA_WS_PORT = 6768;

// api/sessions.go's needsInputCondition, matched exactly as the Go does — never by substring, so an
// `orca.io/NeedsInput` or a suffixed variant is a different condition (WP52).
const NEEDS_INPUT_CONDITION = 'cmux.io/NeedsInput';

// ——— the api/sessions.go projections, in TypeScript ————————————————————————————————————————

/** podRuntime: the image's repo name is the discriminator, the label is the fallback. */
export function runtimeOf(pod: Pod): string {
  const image = pod.spec.containers[0]?.image ?? '';
  if (image) {
    const slash = image.lastIndexOf('/');
    const base = (slash >= 0 ? image.slice(slash + 1) : image).split(':')[0];
    for (const runtime of ['cmux', 'orca']) if (base.startsWith(runtime)) return runtime;
  }
  const name = pod.metadata.labels?.['app.kubernetes.io/name'] ?? '';
  for (const runtime of ['cmux', 'orca']) if (name.includes(runtime)) return runtime;
  return '';
}

/**
 * podState: three sources in a fixed order, mirroring internal/api/sessions.go's podState() —
 * `terminating` for a pod carrying a deletion timestamp; `needs` when the pod carries the
 * cmux.io/NeedsInput condition with status "True" (the literal the Go compares against
 * corev1.ConditionTrue); else the lowercased phase. The order is the mirror's whole payload: the
 * deletion check comes first because a terminating pod needs input from nobody, and the condition
 * comes before the phase because the newer claim wins — a Failed pod whose agent was blocked on a
 * prompt reads `needs`. `needs` is not gated on readiness. WP55 moved this from "lowercase phase"
 * to the full mirror; until the fixture carried the condition the two arms were indistinguishable.
 */
export function stateOf(pod: Pod): string {
  if (pod.metadata.deletionTimestamp != null) return 'terminating';
  for (const cond of pod.status.conditions ?? []) {
    if (cond.type === NEEDS_INPUT_CONDITION && cond.status === 'True') return 'needs';
  }
  return pod.status.phase.toLowerCase();
}

/** podReady: the AND over container statuses. */
export function readyOf(pod: Pod): boolean {
  const statuses = pod.status.containerStatuses ?? [];
  return statuses.length > 0 && statuses.every((c) => c.ready);
}

/** The sum over container statuses; the DTO omits the field when it is 0, so 0 is still the answer. */
export function restartsOf(pod: Pod): number {
  return (pod.status.containerStatuses ?? []).reduce((n, c) => n + (c.restartCount ?? 0), 0);
}

/** The first container's resources, verbatim — the DTO copies them rather than normalising. */
export function resourcesOf(pod: Pod): { requests: Record<string, string>; limits: Record<string, string> } {
  const r = pod.spec.containers[0]?.resources ?? {};
  return { requests: r.requests ?? {}, limits: r.limits ?? {} };
}

/** podConnect: a cmux session has ssh and no ws, an orca session is the mirror image. */
export function connectOf(pod: Pod): { ssh?: string; ws?: string } {
  switch (runtimeOf(pod)) {
    case 'cmux':
      // The user is the literal "cmux", not the container name — api/sessions.go's format string.
      return pod.status.podIP ? { ssh: `cmux@${pod.status.podIP}:${CMUX_SSH_PORT}` } : {};
    case 'orca':
      return { ws: `http://${pod.metadata.name}.${pod.metadata.namespace}.svc.cluster.local:${ORCA_WS_PORT}` };
    default:
      return {};
  }
}

/** splitImage: "registry/repo:tag@sha256:…" → {tag, digest}. */
export function imageRefOf(image: string): { tag?: string; digest?: string } {
  const out: { tag?: string; digest?: string } = {};
  let name = image;
  const at = name.indexOf('@');
  if (at >= 0) {
    out.digest = name.slice(at + 1);
    name = name.slice(0, at);
  }
  const colon = name.lastIndexOf(':');
  // Guarded against a registry:port — that colon is followed by a path segment, not by the end.
  if (colon >= 0 && !name.slice(colon + 1).includes('/')) out.tag = name.slice(colon + 1);
  return out;
}

/**
 * secretRef: the fingerprint covers the whole data map, not one value — api.md §12.3's rule is that a
 * Secret-bearing response exposes a fingerprint instead of values, and a per-key hash would leak
 * which keys share a value. The bytes are "key\0value\0" per key in sorted-key order, so the hash is
 * stable across map iteration and renaming a key changes it.
 */
export function fingerprintOf(secret: Secret): { fingerprint: string; byteLength: number } {
  const data = secret.data ?? {};
  const keys = Object.keys(data).sort();
  let blob = Buffer.alloc(0);
  let byteLength = 0;
  for (const key of keys) {
    const value = Buffer.from(data[key], 'base64');
    blob = Buffer.concat([blob, Buffer.from(key, 'utf8'), Buffer.from([0]), value, Buffer.from([0])]);
    byteLength += value.length;
  }
  return { fingerprint: createHash('sha256').update(blob).digest('hex'), byteLength };
}

/**
 * The Secrets a pod mounts, as the detail DTO projects them.
 *
 * The namespace check is Go's: sessions.go's `secretRef(ctx, pod.Namespace, name)` resolves the Secret
 * by name and then drops the fingerprint when `secret.Namespace != namespace`, answering the bare
 * `{name}` shape instead. It matters from WP103 on because the cluster now spans two namespaces — a
 * pod mounting a Secret the other namespace holds projects a reference with no fingerprint. Every
 * fixture Secret sits beside the pods that mount it today, so the check changes nothing for the
 * existing legs; it is here so the mirror is the rule and not the fixture's current accident.
 */
export function secretRefsOf(pod: Pod): { name: string; fingerprint: string; byteLength: number }[] {
  const byName = new Map(fixtures.secrets.map((s) => [s.metadata.name, s] as const));
  const out: { name: string; fingerprint: string; byteLength: number }[] = [];
  for (const volume of pod.spec.volumes ?? []) {
    const name = volume.secret?.secretName;
    if (!name) continue;
    const secret = byName.get(name);
    if (!secret) continue; // the Go side skips a Secret the cache lacks, and so do we
    if (secret.metadata.namespace !== pod.metadata.namespace) out.push({ name, fingerprint: '', byteLength: 0 });
    else out.push({ name, ...fingerprintOf(secret) });
  }
  return out;
}

/** The ConfigMap names a pod mounts (detail DTO: configMapRefs). */
export function configMapRefsOf(pod: Pod): string[] {
  return (pod.spec.volumes ?? []).map((v) => v.configMap?.name).filter((n): n is string => !!n);
}

/** The volumes a pod mounts, with the mount path from the container and the size from the PVC. */
export function volumesOf(pod: Pod): { name: string; mountPath?: string; claim?: string; size?: string }[] {
  const mounts = new Map<string, string>();
  for (const container of pod.spec.containers) {
    for (const mount of container.volumeMounts ?? []) if (!mounts.has(mount.name)) mounts.set(mount.name, mount.mountPath);
  }
  const pvcs = new Map(
    fixtures.persistentVolumeClaims.map((p) => {
      const meta = p.metadata as ObjectMeta;
      const spec = (p as { spec?: { resources?: { requests?: Record<string, string> } } }).spec;
      return [meta.name, spec?.resources?.requests?.storage] as const;
    }),
  );
  return (pod.spec.volumes ?? []).map((volume) => {
    const claim = volume.persistentVolumeClaim?.claimName;
    const out: { name: string; mountPath?: string; claim?: string; size?: string } = { name: volume.name };
    const mountPath = mounts.get(volume.name);
    if (mountPath) out.mountPath = mountPath;
    if (claim) {
      out.claim = claim;
      const size = pvcs.get(claim);
      if (size) out.size = size;
    }
    return out;
  });
}

/** podPersistence: what a rebuild keeps, plus the spec's own sentence for what it does not. */
export function persistenceOf(pod: Pod): { survives: string[]; resets: string } {
  const pvcVolumes = new Set(
    (pod.spec.volumes ?? []).filter((v) => v.persistentVolumeClaim).map((v) => v.name),
  );
  const survives: string[] = [];
  for (const container of pod.spec.containers) {
    for (const mount of container.volumeMounts ?? []) {
      if (pvcVolumes.has(mount.name) && mount.mountPath) survives.push(mount.mountPath);
    }
  }
  return { survives, resets: 'everything else in $HOME' };
}

/** podStartTime: earliest running container, else the pod's own startTime, else absent. */
export function startedAtOf(pod: Pod): string | undefined {
  const running = (pod.status.containerStatuses ?? [])
    .map((c) => c.state?.running?.startedAt)
    .filter((s): s is string => !!s)
    .sort();
  return running[0] ?? pod.status.startTime;
}

// ——— the web/src/lib formatters the pages apply to those values —————————————————————————————

export type MachineState = 'running' | 'starting' | 'needs' | 'idle' | 'paused' | 'failed' | 'unknown';

/** StatusDot.tsx's STATE_LABEL, verbatim. */
export const STATE_LABEL: Record<MachineState, string> = {
  running: 'Running',
  starting: 'Starting',
  needs: 'Needs input',
  idle: 'Idle',
  paused: 'Paused',
  failed: 'Failed',
  unknown: 'Unknown',
};

/** StatusDot.tsx's uiState, verbatim — the spec's free-form state onto the design system's six words. */
export function uiState(state: string): MachineState {
  switch (state) {
    case 'running':
      return 'running';
    case 'starting':
    case 'pending':
    case 'Pending':
    case 'ContainerCreating':
    case 'Initializing':
    case 'ImagePullBackOff':
    case 'ErrImagePull':
      return 'starting';
    case 'needs':
      return 'needs';
    case 'paused':
    case 'Suspended':
      return 'paused';
    case 'idle':
    case 'Succeeded':
    case 'Completed':
    case 'Terminating':
      return 'idle';
    case 'failed':
    case 'Failed':
    case 'Error':
    case 'CrashLoopBackOff':
    case 'Unknown':
      return 'failed';
    default:
      return 'unknown';
  }
}

/** format.ts humanQuantity — for the fixture's values this is the identity ("500m" → "500m"). */
export function humanQuantity(q?: string): string {
  if (!q) return '—';
  return q.replace(/^(\d+\.?\d*)([A-Za-z]*)$/g, (_m, num, suf) => `${num}${suf}`);
}

/** format.ts parseQuantity, the subset the fixtures use (decimal + binary SI suffixes). */
export function parseQuantity(q?: string): number {
  if (!q) return 0;
  const match = /^(\d+(?:\.\d+)?)([A-Za-z]*)$/.exec(q);
  if (!match) return Number.isFinite(Number(q)) ? Number(q) : 0;
  const n = Number(match[1]);
  const suffixes: Record<string, number> = {
    n: 1e-9, u: 1e-6, m: 1e-3, k: 1e3, K: 1e3, M: 1e6, G: 1e9, T: 1e12, P: 1e15,
    Ki: 2 ** 10, Mi: 2 ** 20, Gi: 2 ** 30, Ti: 2 ** 40, Pi: 2 ** 50,
  };
  return match[2] ? n * (suffixes[match[2]] ?? 1) : n;
}

/** format.ts gib — "4Gi" → 4. */
export function gib(q?: string): number {
  return Math.round((parseQuantity(q) / 1024 ** 3) * 10) / 10;
}

/** format.ts initials — "admin" → "AD". */
export function initials(name: string): string {
  return name.slice(0, 2).toUpperCase();
}

/** format.ts relTime — "5m ago" / "3h ago" / "12d ago", or an absolute clock time for future stamps. */
export function relTime(iso: string | null | undefined, now: number = Date.now()): string {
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

// ——— what the specs assert ——————————————————————————————————————————————————————————————————

/** Everything a page is supposed to show about one machine, derived from its pod. */
export interface MachineExpectation {
  id: string;
  runtime: string;
  state: string;
  stateLabel: string;
  ready: boolean;
  restarts: number;
  node: string;
  podIP?: string;
  startedAt?: string;
  gracePeriod?: number;
  requests: Record<string, string>;
  limits: Record<string, string>;
  /** The list row's CPU/Mem cells, i.e. the fixture values after the app's formatters. */
  cpuCell: string;
  memCell: string;
  ssh?: string;
  ws?: string;
  imageTag?: string;
  imageDigest?: string;
  ownerRefs: string[];
  secretRefs: { name: string; fingerprint: string; byteLength: number }[];
  configMapRefs: string[];
  volumes: { name: string; mountPath?: string; claim?: string; size?: string }[];
  persistence: { survives: string[]; resets: string };
}

function expectMachine(pod: Pod): MachineExpectation {
  const resources = resourcesOf(pod);
  const connect = connectOf(pod);
  const image = pod.spec.containers[0]?.image ?? '';
  const imageRef = imageRefOf(image);
  return {
    id: pod.metadata.name,
    runtime: runtimeOf(pod),
    state: stateOf(pod),
    stateLabel: STATE_LABEL[uiState(stateOf(pod))],
    ready: readyOf(pod),
    restarts: restartsOf(pod),
    node: pod.spec.nodeName ?? '',
    podIP: pod.status.podIP,
    startedAt: startedAtOf(pod),
    gracePeriod: pod.spec.terminationGracePeriodSeconds,
    requests: resources.requests,
    limits: resources.limits,
    cpuCell: humanQuantity(resources.requests.cpu),
    memCell: resources.limits.memory ? `${gib(resources.limits.memory)}Gi` : '—',
    ssh: connect.ssh,
    ws: connect.ws,
    imageTag: imageRef.tag,
    imageDigest: imageRef.digest,
    ownerRefs: (pod.metadata.ownerReferences ?? []).map((o) => `${o.kind}/${o.name}`),
    secretRefs: secretRefsOf(pod),
    configMapRefs: configMapRefsOf(pod),
    volumes: volumesOf(pod),
    persistence: persistenceOf(pod),
  } as MachineExpectation;
}

/**
 * Every pod, as the pages present it, **sorted by id**. The sort is not cosmetic: Overview.tsx:29 and
 * Machines.tsx:34 both re-sort the API's list by id before rendering, so the app's row order is the
 * sorted one and a spec that expects pods in kube.json's file order fails on the ordering alone. With
 * `machines` sorted, `machines.map(m => m.id)` and `machineIds` are the same array.
 */
export const machines: MachineExpectation[] = pods.map(expectMachine).sort((a, b) => a.id.localeCompare(b.id));
export const machineIds: string[] = machines.map((m) => m.id).sort();

/**
 * The list's restarts cell as the app renders it: `dto.SessionSummary.Restarts` is now a plain
 * `json:"restarts"` (api/dto/dto.go:65), so a pod with zero restarts serves `"restarts":0` and
 * Machines.tsx:138 (`{m.restarts}`) prints `"0"`.
 *
 * The function survives as the single place the spec reads, because it used to be a lie worth
 * encoding: through `5e4d086` the field was `json:"restarts,omitempty"` and the cell for a
 * zero-restarts pod was the empty string, not `"0"` — the helper existed so 03 could assert the
 * omitempty shape instead of typing `''` by hand. `77cd99d` (WP15's dto suite) dropped the
 * `omitempty`, the cell became `"0"`, and the spec that read this helper was the only test in the
 * repo that noticed. Keeping the indirection means the next time the DTO moves, one line moves here.
 */
export function restartsCell(m: MachineExpectation): string {
  return String(m.restarts);
}

export function machine(id: string): MachineExpectation {
  const found = machines.find((m) => m.id === id);
  if (!found) throw new Error(`e2e/lib/fixtures: no pod named ${id} in ${FIXTURES_FILE}`);
  return found;
}

/**
 * The Overview "Needs input" tile. The app counts `state === 'needs'` (state/app.ts
 * attentionItems), and a pod projects to `needs` only through the cmux.io/NeedsInput condition —
 * the fixture cluster carries it on exactly one pod (cmux-web-1, added by WP55 to close G1), so the
 * correct number against these fixtures is 1. The spec asserts this derived value rather than a
 * literal so the number carries its reason; if the fixture moves the condition, every assertion
 * keyed to it moves with the file.
 */
export const attentionCount = pods.filter((p) => stateOf(p) === 'needs').length;

/** The Overview tiles the way the app computes them, from the same pods. */
export const overviewTiles = {
  machines: pods.length,
  needsInput: attentionCount,
  failed: pods.filter((p) => stateOf(p) === 'failed').length,
  // Overview.tsx:48 counts items with `drift`, and api/sessions.go:195 hardcodes `out.Drift = false`
  // (the drift endpoint at :115 is still notImplemented), so no pod can ever be drifted here.
  drifted: 0,
};

/**
 * The same tiles as the pairs the DOM renders — Overview.tsx:57-60's four StatTiles, in order, with
 * the label text and the stringified value each one prints. A spec iterates this instead of
 * restating four numbers, so a change to the page's tile set fails the spec that reads the list
 * rather than the one that happens to have the old labels typed in.
 */
export const overviewTileList: { label: string; value: string; className: string }[] = [
  // StatTile.tsx:35 — `stat tone-<tone>` when a tone is passed, plain `stat` otherwise; Overview.tsx
  // passes tone-warning only when needs > 0 and tone-drift only when drifted > 0.
  { label: 'Machines', value: String(overviewTiles.machines), className: 'stat' },
  {
    label: 'Needs input',
    value: String(overviewTiles.needsInput),
    className: overviewTiles.needsInput > 0 ? 'stat tone-warning' : 'stat',
  },
  { label: 'Failed', value: String(overviewTiles.failed), className: 'stat' },
  {
    label: 'Drifted specs',
    value: String(overviewTiles.drifted),
    className: overviewTiles.drifted > 0 ? 'stat tone-drift' : 'stat',
  },
];

/** /api/v1/config/env's expected body: the ade-agent-env ConfigMap's data, verbatim. */
export const configEnv = (() => {
  const cm = fixtures.configMaps.find((c) => c.metadata.name === CONFIG_MAP_ENV);
  if (!cm) throw new Error(`e2e/lib/fixtures: ${CONFIG_MAP_ENV} is not in ${FIXTURES_FILE}`);
  return { configMap: CONFIG_MAP_ENV, values: cm.data ?? {} };
})();

/**
 * api/config.go:97's `configFileMounts` table, restated. The files endpoint attaches one of these per
 * key and it is a Go table rather than something the ConfigMap can express (§7.2's subPath subtlety),
 * so the spec side has to carry its own copy — dto.ConfigFileMount's field set, minus the omitempty.
 */
export const CONFIG_FILE_MOUNTS: Record<
  string,
  { path: string; mechanism: string; writableInPod?: boolean; persistsAcrossReplacement?: boolean }
> = {
  'codex-config.toml': { path: '~/.codex/config.toml', mechanism: 'init-copy', writableInPod: true },
  'claude-settings.json': { path: '~/.claude/settings.json', mechanism: 'init-copy', writableInPod: true },
  'mcp.json': { path: '~/.mcp.json', mechanism: 'subPath-readonly', persistsAcrossReplacement: true },
};

/** /api/v1/config/files's expected entries: one per key in ade-agent-files, in the order the handler sorts them. */
export const configFiles = (() => {
  const cm = fixtures.configMaps.find((c) => c.metadata.name === CONFIG_MAP_FILES);
  if (!cm) throw new Error(`e2e/lib/fixtures: ${CONFIG_MAP_FILES} is not in ${FIXTURES_FILE}`);
  return Object.entries(cm.data ?? {})
    .map(([name, text]) => ({
      name,
      // The DTO's `content` is base64 of the ConfigMap value — api/config.go:87 encodes `cm.Data[name]`
      // with base64.StdEncoding — while `size` at :89 is the byte length of the *value*, the raw text
      // rather than the encoded string. The page renders `content` verbatim in its editor, so the specs
      // need both: `content` to compare with the endpoint and the textarea, `text` for what the file
      // actually holds (the fixture's own string).
      content: Buffer.from(text, 'utf8').toString('base64'),
      size: Buffer.byteLength(text, 'utf8'),
      text,
      mount: CONFIG_FILE_MOUNTS[name],
    }))
    .sort((a, b) => a.name.localeCompare(b.name));
})();

/** Every fixture Secret, with the fingerprint the API is expected to report for it. */
export const secrets: Record<string, { fingerprint: string; byteLength: number }> = Object.fromEntries(
  fixtures.secrets.map((s) => [s.metadata.name, fingerprintOf(s)] as const),
);

/**
 * The Secrets page's ledger: one row per (session, secret) pair, the way Secrets.tsx builds it —
 * every session's secretRefs, deduped by `session:name`, sorted by session then key.
 */
export const secretLedger = (() => {
  const rows: { session: string; name: string; fingerprint: string }[] = [];
  for (const m of machines) {
    for (const ref of m.secretRefs) rows.push({ session: m.id, name: ref.name, fingerprint: ref.fingerprint });
  }
  return rows.sort((a, b) => a.session.localeCompare(b.session) || a.name.localeCompare(b.name));
})();

/** Fingerprint.tsx's rendering: `sha256:` + the first 16 chars + an ellipsis, full value in the title. */
export function fingerprintLabel(fingerprint: string, visible = 16): string {
  const bare = fingerprint.replace(/^sha256:/, '');
  return `sha256:${bare.length > visible ? `${bare.slice(0, visible)}…` : bare}`;
}

/**
 * The whole textContent of Fingerprint's span — the label *plus* the copy button's glyph, which
 * React renders inside the same element. `toHaveText` compares textContent, so asserting the label
 * alone fails on the trailing `⧉`; this is the string the DOM actually holds.
 */
export function fingerprintText(fingerprint: string, visible = 16): string {
  return `${fingerprintLabel(fingerprint, visible)}⧉`;
}
