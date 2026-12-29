#!/usr/bin/env node
/**
 * fake-kube-api.mjs — a minimal Kubernetes API server backed by e2e/fixtures/kube.json.
 *
 * Why this exists: cmd/cmxweb's kube.Client.Start() blocks until every informer reports HasSynced,
 * and an informer syncs only if its LIST succeeds. So "run the real binary against fixtures instead of
 * a live cluster" is not a flag on cmxweb — it needs something on the other end of the kubeconfig that
 * answers the seven LISTs the namespace-scoped factory issues (pods, services, configmaps, secrets,
 * events, persistentvolumeclaims, statefulsets). internal/kube's own no-cluster seam is
 * kube.NewWithClientset, which is Go code and belongs to the Go packages, not to this harness; the
 * e2e layer therefore supplies the transport instead of the clientset.
 *
 * What it implements:
 *   GET /version, /api, /api/v1, /apis, /apis/apps, /apis/apps/v1   discovery (client-go's typed
 *       clients hardcode their paths, so discovery is served for completeness, not necessity)
 *   GET /api/v1/namespaces/<ns>/<resource>       the six core lists
 *   GET /apis/apps/v1/namespaces/<ns>/statefulsets
 *   GET /api/v1/namespaces/<ns>/<resource>/<name>   one object (the read path is cache-only, so
 *       cmxweb never asks — but a fake that answers lists and 404s every GET turns a future direct
 *       read into a confusing failure, and this costs three lines)
 *   GET /api/v1/namespaces/<ns>/pods/<name>/log     the pods/log subresource, which is what
 *       kube.PodLogs opens for GET /api/v1/sessions/<id>/logs and for /ws/logs alike. Its lines are
 *       synthesized rather than read from the fixture — see the block above servePodLogs.
 *   …plus the cluster-scoped spellings (/api/v1/pods, /api/v1/pods/<name>, /api/v1/pods/<name>/log),
 *      because a factory built without the namespace option must not turn into a 404 the moment
 *      someone drops WithNamespace.
 *   ?watch=true → the event stream, in the shape client-go v0.37's reflector actually requires.
 *
 * WP108 (the wave's C6) grew two capabilities the provisioning and terminal-persistence journeys
 * cannot do without, and both are described where they live:
 *
 *   WRITES — POST/PUT/DELETE on every namespaced resource plus the cluster-scoped Namespace, with an
 *   in-memory store the watches then emit into. The store is the fixture at boot and every write
 *   mutates it, so a LIST answers what was written and a WATCH emits the change: without the emission
 *   a created machine lives in this process's memory and nowhere the app's informer cache can see,
 *   and journey 18's "sees it in the list" waits on a resync that WatchList never performs. A
 *   StatefulSet create also synthesizes its pods the way a real controller would (journey 18's list
 *   is a pod list — nothing else in the app reads StatefulSets), and a StatefulSet delete cascades
 *   them the way background propagation does. See the block above handleCreate/handleUpdate.
 *
 *   pods/exec — a minimal SPDY/3.1 server that bridges the subresource to a host `tmux` under a
 *   PTY (`script -qec`), which is what /ws/exec's stream ends up attached to and what makes journey
 *   19's type-reload-reattach a real terminal rather than a stub. See serveExecBridge.
 *
 * The watch is the part that cannot be faked lazily, and the reason is WatchList. From client-go 0.30
 * (beta in 0.33, still on in 0.37) a reflector does not LIST-then-WATCH: it opens
 * `?watch=true&sendInitialEvents=true&allowWatchBookmarks=true` and builds its store from the streamed
 * events, treating the list as complete only when it sees a BOOKMARK carrying the annotation
 * `k8s.io/initial-events-end: "true"`. A watch that answers 200 and stays silent therefore never syncs
 * — the reflector logs `awaiting required bookmark event for initial events stream` every ten seconds
 * and the server never becomes Ready. So openWatch() streams every object as ADDED and then sends that
 * bookmark, and keeps the socket open.
 *
 * Everything else answers 404 in a Kubernetes-shaped error body, so a request this file forgot shows
 * up as `the server could not find the requested resource` in cmxweb's log rather than as a silent
 * empty list.
 */

import { createServer } from 'node:http';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';
import { randomUUID } from 'node:crypto';
import { spawn, execFile } from 'node:child_process';
import zlib from 'node:zlib';

const HERE = dirname(fileURLToPath(import.meta.url));

// argv: [port, fixturePath] — both optional; the defaults are this directory's fixture file on an
// ephemeral port, which is what e2e/server.sh uses.
const PORT = Number(process.argv[2] ?? process.env.E2E_KUBE_PORT ?? 0);
const FIXTURES = process.argv[3] ?? process.env.E2E_KUBE_FIXTURES ?? join(HERE, 'fixtures', 'kube.json');

const fixtures = JSON.parse(readFileSync(FIXTURES, 'utf8'));
const NAMESPACE = fixtures.namespace;

// The managed namespace set — WP104's CMXW_KUBE_NAMESPACES, which e2e/server.sh exports for the
// scratch namespace journey 18 provisions into. The fake answers LIST/WATCH for exactly this set (a
// namespace outside it stays the named 404 it always was), plus any namespace a POST /api/v1/
// namespaces creates at runtime — EnsureNamespace's writes land here before the informer for the new
// namespace ever asks. The fixture's own namespaces (the member's, say) are not added: the app never
// watches them and a fake that serves every namespace in the file serves lies by omission about
// which ones it models.
const NAMESPACES = new Set(
  [NAMESPACE, ...(process.env.CMXW_KUBE_NAMESPACES ?? '').split(',')].map((s) => s.trim()).filter(Boolean),
);

// The seven types internal/kube/informers.go's wireInformers builds, grouped the way the URL space
// groups them. An eighth entry here is harmless (the factory never asks for one), a missing one is a
// cmxweb that never becomes Ready.
const GROUPS = {
  core: {
    // apiVersion is per group, not global: a StatefulSetList answering apiVersion "v1" decodes fine
    // through a typed client and lies to everything else, so it is taken from here instead of
    // hardcoded.
    apiVersion: 'v1',
    resources: {
      pods: { kind: 'Pod', listKind: 'PodList', collection: 'pods' },
      services: { kind: 'Service', listKind: 'ServiceList', collection: 'services' },
      configmaps: { kind: 'ConfigMap', listKind: 'ConfigMapList', collection: 'configmaps' },
      secrets: { kind: 'Secret', listKind: 'SecretList', collection: 'secrets' },
      events: { kind: 'Event', listKind: 'EventList', collection: 'events' },
      persistentvolumeclaims: {
        kind: 'PersistentVolumeClaim',
        listKind: 'PersistentVolumeClaimList',
        collection: 'persistentvolumeclaims',
      },
      // WP108: cluster-scoped, and no informer ever watches it — but EnsureNamespace (machine.go)
      // POSTs it on every provision, and a 404 here fails the provision before a single workload
      // object is written. Stored, answered, never watched.
      namespaces: { kind: 'Namespace', listKind: 'NamespaceList', collection: 'namespaces' },
    },
  },
  apps: {
    apiVersion: 'apps/v1',
    resources: {
      statefulsets: { kind: 'StatefulSet', listKind: 'StatefulSetList', collection: 'statefulsets' },
    },
  },
  // WP108: the RBAC half of EnsureNamespace's triangle — the per-namespace RoleBinding binding the
  // manager's ClusterRole. Stored and answered, never watched (no informer reads RoleBindings).
  rbac: {
    apiVersion: 'rbac.authorization.k8s.io/v1',
    resources: {
      rolebindings: { kind: 'RoleBinding', listKind: 'RoleBindingList', collection: 'rolebindings' },
    },
  },
};

// ——— the store (WP108) —————————————————————————————————————————————————————————————
//
// The fake answered LIST/GET/watch from the fixture file and nothing else, which is fine for a
// read-only suite and fatal for a suite that provisions: journey 18's POST /sessions/{id} writes a
// StatefulSet and two Services, and without a store the write either 404s or lands nowhere the
// informer cache can see. The store is the fixture at boot and every write mutates it in place, so:
//
//   - a LIST answers what was written (the app's cache is informer-fed, but the fake's own answers
//     must agree with its events or a re-LIST after a watch error would resurrect deleted objects);
//   - a WATCH emits the change (emit() below) — the piece the fixture-only fake structurally lacked,
//     and the one journey 18's "sees it in the list" times out without;
//   - objects are keyed `<resource>/<namespace>/<name>`, and LIST filters by namespace — the real
//     API server does, and client-go's namespace-scoped listers would filter the result anyway, so
//     an unfiltered fake would only lie about which objects a namespace holds.
//
// The fixture arrays seed it. The fixture file names its collections the way the TypeScript DTOs do
// — `configMaps`, `statefulSets`, `persistentVolumeClaims` — while the URL space is all-lowercase;
// lowercasing the keys once folds the two spellings together, and the `_comment` key is skipped so
// a doc array can't masquerade as a collection.
const store = new Map();

for (const [key, value] of Object.entries(fixtures)) {
  if (key.startsWith('_') || !Array.isArray(value)) continue;
  const resource = key.toLowerCase();
  for (const object of value) {
    const name = object?.metadata?.name;
    if (!name) continue;
    store.set(`${resource}/${object.metadata.namespace ?? NAMESPACE}/${name}`, object);
  }
}

function storeKey(resource, ns, name) {
  return `${resource}/${ns}/${name}`;
}

/** The live items of one resource in one namespace — the LIST/WATCH answer, overlays included. */
function itemsFor(resource, ns) {
  const prefix = `${resource}/${ns}/`;
  const out = [];
  for (const [key, object] of store) if (key.startsWith(prefix)) out.push(object);
  return out;
}

// ——— watch emission (WP108) —————————————————————————————————————————————————————————
//
// A write that persists but is never emitted is the mutation this file must never ship: the write
// lives in this process's memory, the app's informer cache never hears of it, and the journey waiting
// on the list page times out against a resync WatchList does not perform. Every mutation below ends
// in an emit() to the watchers of that (resource, namespace).
const watchers = new Set();

function emit(resource, ns, type, object) {
  const line = JSON.stringify({ type, object }) + '\n';
  for (const w of watchers) {
    if (w.resource === resource && w.ns === ns) {
      try {
        w.res.write(line);
      } catch {
        // A watcher whose socket died is swept on its own close event; a failed write here is that
        // race, not an error the caller can act on.
      }
    }
  }
}

// ——— write plumbing (WP108) —————————————————————————————————————————————————————————

/** A Kubernetes Status body — the shape client-go's IsNotFound/IsAlreadyExists read the reason from. */
function statusBody(code, reason, message) {
  return {
    kind: 'Status',
    apiVersion: 'v1',
    status: code >= 400 ? 'Failure' : 'Success',
    message,
    reason,
    details: { kind: 'resource' },
    code,
  };
}

/** Read a request body, capped — the typed clients POST/PUT one JSON object and nothing else. */
function readBody(req, limit = 4 << 20) {
  return new Promise((resolve, reject) => {
    const chunks = [];
    let size = 0;
    req.on('data', (c) => {
      size += c.length;
      if (size > limit) {
        reject(new Error(`request body over ${limit} bytes`));
        req.destroy();
        return;
      }
      chunks.push(c);
    });
    req.on('end', () => resolve(Buffer.concat(chunks)));
    req.on('error', reject);
  });
}

/**
 * Synthesize a StatefulSet's pods the way its controller would — one `<name>-<ordinal>` per replica,
 * the template's container spec copied verbatim, an ownerReference back to the StatefulSet, and a
 * Running/Ready status. The app's session list is a pod list and nothing in it reads StatefulSets,
 * so a fake that stores the StatefulSet and synthesizes nothing answers journey 18's "sees it in
 * the list" with an empty table and a detail page that 404s.
 */
function synthesizePods(sts) {
  const meta = sts.metadata ?? {};
  const replicas = Number(sts.spec?.replicas ?? 1);
  const template = sts.spec?.template ?? {};
  const templateSpec = template.spec ?? {};
  const now = new Date().toISOString();
  const pods = [];
  for (let i = 0; i < replicas; i++) {
    const name = `${meta.name}-${i}`;
    const containers = templateSpec.containers ?? [{ name: 'dev', image: 'cmux:latest' }];
    const pod = {
      apiVersion: 'v1',
      kind: 'Pod',
      metadata: {
        name,
        namespace: meta.namespace,
        uid: randomUUID(),
        resourceVersion: '1',
        creationTimestamp: now,
        labels: { ...(template.metadata?.labels ?? {}), 'statefulset.kubernetes.io/pod-name': name },
        ownerReferences: [
          { apiVersion: 'apps/v1', kind: 'StatefulSet', name: meta.name, uid: meta.uid, controller: true },
        ],
      },
      spec: {
        terminationGracePeriodSeconds: templateSpec.terminationGracePeriodSeconds ?? 30,
        containers,
        ...(templateSpec.volumes ? { volumes: templateSpec.volumes } : {}),
      },
      status: {
        phase: 'Running',
        startTime: now,
        // A podIP so the connect projection (§4.4's cmux@ip:2222) has something to render; the
        // address is fake like everything else here.
        podIP: `10.244.0.${10 + pods.length}`,
        conditions: [],
        containerStatuses: containers.map((c) => ({
          name: c.name,
          ready: true,
          restartCount: 0,
          image: c.image ?? '',
          imageID: `containerd://${randomUUID()}`,
          started: true,
          state: { running: { startedAt: now } },
        })),
      },
    };
    pods.push(pod);
  }
  return pods;
}

/** The pods a StatefulSet owns — the cascade a background-propagating delete performs. */
function ownedPods(sts) {
  return itemsFor('pods', sts.metadata?.namespace).filter(
    (pod) =>
      (pod.metadata?.ownerReferences ?? []).some((o) => o.kind === 'StatefulSet' && o.name === sts.metadata?.name) ||
      (pod.metadata?.name ?? '').startsWith(`${sts.metadata?.name}-`),
  );
}

/** A Kubernetes List envelope. No `continue` field, which tells the reflector the list is complete. */
function listBody(group, entry, items) {
  return {
    apiVersion: GROUPS[group].apiVersion,
    kind: entry.listKind,
    metadata: { resourceVersion: RESOURCE_VERSION },
    items,
  };
}

/** The `GET /api/v1` APIResourceList — the verbs list matters less than the resource existing. */
function resourceList(group) {
  return {
    kind: 'APIResourceList',
    apiVersion: 'v1',
    groupVersion: GROUPS[group].apiVersion,
    resources: Object.values(GROUPS[group].resources).map((e) => ({
      name: e.collection,
      singularName: e.collection.replace(/s$/, ''),
      namespaced: true,
      kind: e.kind,
      verbs: ['get', 'list', 'watch', 'create', 'update', 'patch', 'delete'],
    })),
  };
}

// ——— the pods/log subresource —————————————————————————————————————————————————————————
//
// `GET /api/v1/namespaces/{ns}/pods/{name}/log` is what internal/kube's PodLogs opens for both halves
// of the logs page: the REST tail (GET /api/v1/sessions/{id}/logs) and the /ws/logs stream. The fake
// had every other subresource-shaped path except this one, so the tail answered 500 and the stream
// answered with §13.2's `log_unavailable` error frame — the journey graded the page and never noticed
// that no fixture stood behind the endpoint at all.
//
// Where the lines come from: kube.json carries no log collection, and a real API server has none
// either — the object store never holds pod logs, the node's container runtime does. So the fake
// synthesizes them, deterministically per (pod, container): the stamps count up from the pod's own
// startTime and the text names the container, so a page that read the wrong container's log shows the
// wrong text instead of an empty table.
//
// The wire shape is the API server's: `text/plain`, one record per line, newline separated. With
// timestamps=true — which both cmxweb readers ask for — each record is prefixed `<RFC3339> `, and
// that prefix is the only source for the ts the DTO carries: sessions.go's parseLogLine and ws.go's
// wsParseLogLine both cut it and require it to parse as time.RFC3339, and a record whose prefix does
// not parse keeps its whole text with no metadata. The stamp therefore carries microseconds, the form
// CRI emits.
//
// …except for the unlabelled records (WP70, F39), which carry no stamp to prefix and are served bare
// whatever the `timestamps` parameter says. Every record this fake served had a prefix, so under e2e
// neither parser's unparseable-line branch — the one F18 settled — was ever reached: the fallback
// was graded by go-unit alone. A record with an empty `ts` is the real-world case that branch exists
// for, and it is served unprefixed so both parsers meet it.
const LOG_LINES = 24;
const LOG_LINE_INTERVAL_MS = 5_000;

/** The synthetic log for one (pod, container), oldest first. */
function syntheticLog(pod, container) {
  const anchor = Date.parse(pod?.status?.startTime ?? pod?.metadata?.creationTimestamp ?? '2026-12-15T09:00:00Z') || 0;
  const lines = [];
  // Two unlabelled records, one at each end of the run. The leading one is the case parseLogLine's
  // own docblock names — a truncated first line — and the far one is here so the pair is not a single
  // record that a future edit to the loop below could quietly drop. Their `ts` is empty; that is the
  // marker logRecords keys on, not a guess about the text.
  lines.push({ ts: '', text: `INFO ${container}: heartbeat seq=0` });
  for (let i = 1; i <= LOG_LINES; i++) {
    // toISOString() lands on milliseconds; the CRI form carries microseconds.
    const ts = new Date(anchor + i * LOG_LINE_INTERVAL_MS).toISOString().replace(/\.\d{3}Z$/, '.000000Z');
    const text =
      i % 11 === 0
        ? `ERROR ${container}: sshd: bad packet length`
        : i % 7 === 0
          ? `WARN ${container}: heartbeat missed, link degraded`
          : i % 5 === 0
            ? `INFO ${container}: config reloaded, serving ${i} keys`
            : `INFO ${container}: heartbeat seq=${i}`;
    lines.push({ ts, text });
  }
  lines.push({ ts: '', text: `INFO ${container}: heartbeat seq=${LOG_LINES + 1}` });
  return lines;
}

/**
 * The records one log request serves, after the query parameters the API server honours:
 *   tailLines    the last N records (0 or absent: all of them)
 *   sinceSeconds only records at or after now − N. The fixture's log predates any small window, so
 *                a recent `since` legitimately answers with an empty log — which is what a real API
 *                server does for a container that has been quiet since before the window opened.
 *                The unlabelled records fall out of this filter and always have: Date.parse('') is
 *                NaN, and a line with no timestamp cannot be placed in a time window. That is the
 *                decision, taken in WP70 rather than inherited — the alternative (keeping every
 *                undatable line) would model a runtime that keeps lines it cannot date, which nothing
 *                here has evidence for. The cost is that a leg reading with `since` grades only the
 *                stamped run, so 05-logs reads without one.
 *   timestamps   the `<RFC3339> stdout ` prefix; false leaves the bare text
 * `previous=true` is not modelled: a synthetic log has no previous container, so the same records
 * answer either way.
 */
function logRecords(pod, container, query) {
  let records = syntheticLog(pod, container);
  const tail = Number.parseInt(query.get('tailLines') ?? '', 10);
  if (Number.isFinite(tail) && tail > 0) records = records.slice(-tail);
  const since = Number.parseFloat(query.get('sinceSeconds') ?? '');
  if (Number.isFinite(since) && since > 0) {
    const cutoff = Date.now() - since * 1000;
    records = records.filter((r) => Date.parse(r.ts) >= cutoff);
  }
  const stamps = (query.get('timestamps') ?? 'true') !== 'false';
  // Prefix only a record that has a stamp to prefix. An unlabelled record is served bare under either
  // `timestamps` value: there is nothing to put in front of it.
  return records.map((r) => (stamps && r.ts !== '' ? `${r.ts} stdout ${r.text}` : r.text));
}

/**
 * Answer one pods/log read. Without `follow=true` the whole body goes out with a Content-Length and
 * the response ends — the REST tail reads until the stream closes. With it the body is chunked, the
 * records go out once, and the socket stays open: the API server then tails the container's log as it
 * grows, and this fake has no growth to tail, so the connection is the only live thing on it.
 * internal/api/ws.go's pump scans the stream until it closes, which is why the socket must not end
 * by itself — an ended stream would be read as "the container finished".
 */
function servePodLogs(res, pod, query) {
  const containers = pod?.spec?.containers ?? [];
  const asked = (query.get('container') ?? '').trim();
  const container = asked || containers[0]?.name || '';
  if (!container || !containers.some((c) => c.name === container)) {
    return json(res, 404, {
      kind: 'Status',
      apiVersion: 'v1',
      status: 'Failure',
      message: `container "${container}" not found in pod "${pod?.metadata?.name}"`,
      reason: 'NotFound',
      details: { kind: 'pod', id: pod?.metadata?.name, name: container },
      code: 404,
    });
  }

  let lines = logRecords(pod, container, query);
  // limitBytes: the API server caps the *tail* of the output, so a cap that cuts mid-record drops
  // the partial leading record rather than serving half a line. internal/api always sends one
  // (maxLogBytes), and the synthetic log is far below it — this is here because the parameter is
  // part of the subresource's contract, not because the fixtures trigger it.
  const limit = Number.parseInt(query.get('limitBytes') ?? '', 10);
  if (Number.isFinite(limit) && limit > 0) {
    // Truncating the *tail* of the output, as the API server does: the leading record may come back
    // partial, and a reader that cannot parse its timestamp prefix keeps the whole line as text
    // rather than losing it (sessions.go's parseLogLine is written for exactly that case). The log is
    // ASCII, so a character slice is a byte slice.
    let body = lines.join('\n') + (lines.length ? '\n' : '');
    if (Buffer.byteLength(body) > limit) body = body.slice(Buffer.byteLength(body) - limit);
    lines = body.split('\n').filter((line) => line !== '');
  }

  if (query.get('follow') === 'true') {
    res.writeHead(200, { 'Content-Type': 'text/plain', 'Cache-Control': 'no-store', 'Transfer-Encoding': 'chunked' });
    res.flushHeaders();
    openSockets.add(res);
    res.on('close', () => openSockets.delete(res));
    res.write(lines.join('\n') + (lines.length ? '\n' : ''));
    return;
  }

  const payload = lines.join('\n') + (lines.length ? '\n' : '');
  res.writeHead(200, { 'Content-Type': 'text/plain', 'Cache-Control': 'no-store', 'Content-Length': Buffer.byteLength(payload) });
  res.end(payload);
}

const VER = { major: '1', minor: '29', gitVersion: 'v1.29.0', platform: 'linux/amd64', goVersion: 'go1.21.6', buildDate: '2024-01-01T00:00:00Z', commit: 'e021b60f20e6b7d1b8a1a1b1c1d1e1f1a1b1c1d1' };

// One resourceVersion for the whole fake cluster — every list, object and bookmark reports the same
// value. The fixtures are static, so there is no history to stay consistent with, and a reflector that
// saw a bookmark older than its list would re-list forever.
const RESOURCE_VERSION = '1';

// metav1.InitialEventsAnnotationKey (apimachinery pkg/apis/meta/v1/types.go:508). The spelling matters:
// it is `initial-events-end`, not `initial-events-endpoint`, and a reflector that doesn't see it never
// marks the watch-list stream as complete.
const INITIAL_EVENTS_END = 'k8s.io/initial-events-end';

/** The core group's server-address block, so a client that trusts it finds this very address. */
function serverAddress(host, port) {
  return [{ clientCIDR: '0.0.0.0/0', serverAddress: `${host}:${port}` }];
}

const openSockets = new Set();

function json(res, status, body) {
  const payload = JSON.stringify(body);
  res.writeHead(status, {
    'Content-Type': 'application/json',
    'Content-Length': Buffer.byteLength(payload),
    'Cache-Control': 'no-store',
  });
  res.end(payload);
}

/** A Kubernetes-shaped 404 — so a path this file lacks is a named failure, not an empty list. */
function notFound(res, path) {
  res.writeHead(404, { 'Content-Type': 'application/json', 'Cache-Control': 'no-store' });
  res.end(
    JSON.stringify({
      kind: 'Status',
      apiVersion: 'v1',
      status: 'Failure',
      message: `the server could not find the requested resource: ${path}`,
      reason: 'NotFound',
      details: { kind: 'resource' },
      code: 404,
    }),
  );
}

/**
 * One watch response: 200 headers, then the event stream, then an open socket that never ends.
 *
 * Two protocols have to be satisfied by one response, and which one a client asks for depends on the
 * client-go version, not on cmxweb:
 *
 *   classic (LIST then WATCH): the body stays silent until something changes. Streaming events the
 *     client already listed would be a lie, so with no sendInitialEvents the body stays empty.
 *   WatchList (client-go ≥0.30 beta, on by default in 0.37, which is what this repo pins): no LIST at
 *     all — the client opens ?watch=true&sendInitialEvents=true and builds its store from the streamed
 *     ADDED events, treating the set as complete only on a BOOKMARK annotated
 *     k8s.io/initial-events-end: "true".
 *
 * The first version of this file answered every watch with silence, which is correct for the classic
 * protocol and fatal for the other: the reflector logged `awaiting required bookmark event for initial
 * events stream` every ten seconds and cmxweb never reached Ready. Both branches are here because
 * client-go decides, not this server.
 */
function openWatch(req, res, group, entry, items, sendInitialEvents, resource, ns) {
  res.writeHead(200, {
    'Content-Type': 'application/json',
    'Cache-Control': 'no-store',
    'Transfer-Encoding': 'chunked',
  });
  res.flushHeaders();
  openSockets.add(res);
  req.on('close', () => openSockets.delete(res));
  // WP108: registered so writes to this (resource, namespace) emit into the stream — the emission
  // half of the store, and the half journey 18's list assertion waits on.
  const watcher = { res, resource, ns };
  watchers.add(watcher);
  res.on('close', () => watchers.delete(watcher));

  if (!sendInitialEvents) return; // classic watch: open and silent, the LIST already filled the store

  // Newline-delimited JSON is the wire format for a watch body, so the whole initial set goes out in
  // one write rather than one packet per object.
  const events = items.map((object) => JSON.stringify({ type: 'ADDED', object }));
  // The closing bookmark. client-go decodes it into the watched type and reads only metadata, so the
  // object is the type's empty shell with the annotation — that is all the protocol asks of it.
  // The key is metav1.InitialEventsAnnotationKey, spelled `k8s.io/initial-events-end`: apimachinery's
  // constant and the string the reflector compares against (reflector.go:1061). Getting it wrong is
  // silent — the reflector keeps waiting and logs "hasn't received required bookmark event".
  events.push(
    JSON.stringify({
      type: 'BOOKMARK',
      object: {
        apiVersion: GROUPS[group].apiVersion,
        kind: entry.kind,
        metadata: {
          resourceVersion: RESOURCE_VERSION,
          annotations: { [INITIAL_EVENTS_END]: 'true' },
        },
      },
    }),
  );
  res.write(events.join('\n') + '\n');
}

// The group a path belongs to, from its prefix: the core group's paths are /api/v1/…, the two API
// groups hang off /apis/<group>/<version>/…. WP108 added the rbac group (EnsureNamespace's
// RoleBinding); the spelling stays out of the caller because every handler below needs the group to
// render list envelopes and apiVersions.
function groupOf(path) {
  if (path.startsWith('/api/v1')) return 'core';
  if (path.startsWith('/apis/apps/')) return 'apps';
  if (path.startsWith('/apis/rbac.authorization.k8s.io/')) return 'rbac';
  return null;
}

// The URL shapes, widened by WP108 for the rbac group. The namespace is validated rather than
// ignored: a request for a namespace outside the managed set should say so instead of returning
// ade-sandbox's contents.
const NS_PATH =
  /^(?:\/api\/v1|\/apis\/(?:apps|rbac\.authorization\.k8s\.io)\/v1)\/namespaces\/([^/]+)\/([a-z]+)(?:\/([^/]+))?(?:\/([^/]+))?$/;
const CLUSTER_PATH = /^(?:\/api\/v1|\/apis\/(?:apps|rbac\.authorization\.k8s\.io)\/v1)\/([a-z]+)(?:\/([^/]+))?(?:\/([^/]+))?$/;

async function handle(req, res, host, port) {
  const url = new URL(req.url, `http://${host}:${port}`);
  const path = url.pathname.replace(/\/+$/, '') || '/';
  const watch = url.searchParams.get('watch') === 'true';
  const sendInitialEvents = url.searchParams.get('sendInitialEvents') === 'true';

  // ——— discovery ———
  if (req.method === 'GET' && path === '/version') return json(res, 200, VER);
  if (req.method === 'GET' && path === '/api') {
    return json(res, 200, { kind: 'APIVersions', versions: ['v1'], serverAddressByClientCIDRs: serverAddress(host, port) });
  }
  if (req.method === 'GET' && path === '/api/v1') return json(res, 200, resourceList('core'));
  if (req.method === 'GET' && path === '/apis') {
    return json(res, 200, {
      kind: 'APIGroupList',
      apiVersion: 'v1',
      groups: [
        {
          name: 'apps',
          versions: [{ groupVersion: 'apps/v1', version: 'v1' }],
          preferredVersion: { groupVersion: 'apps/v1', version: 'v1' },
        },
        {
          name: 'rbac.authorization.k8s.io',
          versions: [{ groupVersion: 'rbac.authorization.k8s.io/v1', version: 'v1' }],
          preferredVersion: { groupVersion: 'rbac.authorization.k8s.io/v1', version: 'v1' },
        },
      ],
      serverAddressByClientCIDRs: serverAddress(host, port),
    });
  }
  if (req.method === 'GET' && path === '/apis/apps') {
    return json(res, 200, {
      kind: 'APIGroup',
      apiVersion: 'v1',
      name: 'apps',
      versions: [{ groupVersion: 'apps/v1', version: 'v1' }],
      preferredVersion: { groupVersion: 'apps/v1', version: 'v1' },
    });
  }
  if (req.method === 'GET' && path === '/apis/apps/v1') return json(res, 200, resourceList('apps'));
  if (req.method === 'GET' && path === '/apis/rbac.authorization.k8s.io') {
    return json(res, 200, {
      kind: 'APIGroup',
      apiVersion: 'v1',
      name: 'rbac.authorization.k8s.io',
      versions: [{ groupVersion: 'rbac.authorization.k8s.io/v1', version: 'v1' }],
      preferredVersion: { groupVersion: 'rbac.authorization.k8s.io/v1', version: 'v1' },
    });
  }
  if (req.method === 'GET' && path === '/apis/rbac.authorization.k8s.io/v1') return json(res, 200, resourceList('rbac'));

  // ——— pods/exec (WP108) ————————————————————————————————————————————————————————————
  // The SPDY upgrade this file answers outside the request/response cycle (Node's 'upgrade' event
  // owns the socket from here). The request itself gets no answer — answering here would end the
  // upgrade — but the pod check runs first, because a real API server 404s an unknown pod before
  // it ever upgrades, and journey 19's exec must fail the same way.
  if (
    req.method === 'POST' &&
    NS_PATH.exec(path)?.[2] === 'pods' &&
    NS_PATH.exec(path)?.[4] === 'exec' &&
    String(req.headers.upgrade ?? '').toLowerCase() === 'spdy/3.1'
  ) {
    const m = NS_PATH.exec(path);
    const pod = store.get(storeKey('pods', m[1], m[3]));
    if (!pod) {
      return json(res, 404, statusBody(404, 'NotFound', `pods "${m[3]}" not found`));
    }
    return undefined; // no response: the 'upgrade' listener takes the socket over
  }

  // ——— lists, single objects and subresources ———
  // /api/v1/namespaces/<ns>/<resource>[/<name>[/<sub>]] and the apps/rbac spellings, plus the
  // cluster-scoped spellings.
  //
  // <sub> exists for two subresources today: pods/log (kube.PodLogs) and pods/exec (the SPDY
  // bridge above). Anything else in that position (status, eviction, …) falls through to the 404
  // below rather than being read as part of the name.
  const nsPath = NS_PATH.exec(path);
  const clusterPath = CLUSTER_PATH.exec(path);

  let group;
  let resource;
  let namespace;
  let name;
  let subresource;

  if (nsPath) {
    [, namespace, resource, name, subresource] = nsPath;
    group = groupOf(path);
  } else if (clusterPath) {
    [, resource, name, subresource] = clusterPath;
    group = groupOf(path);
    namespace = NAMESPACE;
  } else {
    return notFound(res, path);
  }
  if (!group) return notFound(res, path);

  const entry = GROUPS[group].resources[resource];
  if (!entry) return notFound(res, path);

  // The cluster-scoped Namespace resource — EnsureNamespace's first write. Cluster-scoped, so the
  // namespace check below does not apply, and stored under the empty namespace so itemsFor stays
  // uniform. A namespace created here also joins NAMESPACES, which is what lets the informers of a
  // freshly provisioned namespace LIST it (the managed set is a boot-time value; the runtime half
  // of "granted but absent" is this line).
  if (resource === 'namespaces') {
    if (name === undefined) {
      // POST creates; GET lists. A POST's body is the Namespace object.
      if (req.method === 'POST') return handleCreate(req, res, group, resource, '', null);
      return json(res, 200, listBody(group, entry, itemsFor('namespaces', '')));
    }
    const object = store.get(storeKey('namespaces', '', name));
    if (!object) return json(res, 404, statusBody(404, 'NotFound', `namespaces "${name}" not found`));
    if (req.method === 'GET') return json(res, 200, object);
    if (req.method === 'PUT') return handleUpdate(req, res, group, resource, '', name);
    if (req.method === 'DELETE') return handleDelete(res, resource, '', name);
    return notFound(res, path);
  }

  if (!NAMESPACES.has(namespace)) {
    return json(res, 404, {
      kind: 'Status',
      apiVersion: 'v1',
      status: 'Failure',
      message: `namespaces "${namespace}" not found (the managed set is ${[...NAMESPACES].join(', ')})`,
      reason: 'NotFound',
      details: { kind: 'namespaces', name: namespace },
      code: 404,
    });
  }

  const items = itemsFor(resource, namespace);
  if (watch) return openWatch(req, res, group, entry, items, sendInitialEvents, resource, namespace);

  // ——— writes (WP108) ———————————————————————————————————————————————————————————————
  // POST on the collection, PUT/DELETE on the object. The bodies are read here and nowhere else;
  // everything below answers from the store, and every mutation emits to the watchers of its
  // (resource, namespace).
  if (req.method === 'POST' && name === undefined && subresource === undefined) {
    return handleCreate(req, res, group, resource, namespace, null);
  }
  if (name !== undefined && subresource === undefined) {
    if (req.method === 'PUT') return handleUpdate(req, res, group, resource, namespace, name);
    if (req.method === 'DELETE') return handleDelete(res, resource, namespace, name);
    // PATCH (wp-users-rbac, extended for WS1's scale leg): the app's only patcher
    // is PatchStatefulSet, and it sends two shapes — the owner stamp and the
    // rollout annotation (metadata.annotations) and the scale ({"spec":{"replicas":N}}).
    // Both were answered 200-with-the-unmodified-object before the branch below.
    // The handler merges BOTH into the stored object: annotations are metadata the
    // store holds verbatim, and spec.replicas needs no controller — only a later GET
    // that reflects the write, which is what a scale leg asserts against. What stays
    // out of scope is synthesising pods in reaction to a replica count: the fake
    // synthesizes no controller, and pods reacting to a scale would lie about state
    // the fake never reconciles. The body is JSON: a patch's content type is the
    // patch type (application/strategic-merge-patch+json), never protobuf.
    if (req.method === 'PATCH') return handlePatch(req, res, resource, namespace, name);
  }

  if (name === undefined) return json(res, 200, listBody(group, entry, items));

  // The pod must exist before its log is read, and the check is the same one the object path below
  // makes — a log request for an unknown pod is a 404 about the pod, not an empty log.
  if (subresource !== undefined) {
    if (subresource !== 'log' || resource !== 'pods') return notFound(res, path);
    const pod = items.find((item) => item?.metadata?.name === name);
    if (!pod) return notFound(res, path);
    return servePodLogs(res, pod, url.searchParams);
  }

  const object = items.find((item) => item?.metadata?.name === name);
  if (!object) return notFound(res, path);
  return json(res, 200, object);
}

// ——— protobuf bodies (WP108) ————————————————————————————————————————————————————————
//
// client-go v0.38's generated typed clients force protobuf request bodies for built-in resources:
// gentype.PrefersProtobuf() marks every generated method, and rest.UseProtobufAsDefault sets the
// content type when the config left it unset — which cmxweb's rest.Config does. So every write the
// app makes (EnsureNamespace's Namespace, ApplyMachine's StatefulSet and Services, the RoleBinding)
// arrives as a k8s-protobuf message, and the first version of the write handlers JSON.parsed it and
// failed every provision with "a create body must be one JSON object" — measured, not guessed.
//
// The fake does not need the whole object — it needs what the store and the pod synthesis read from
// it: metadata.name (and uid/labels/namespace where they feed the store or a synthesized pod), and
// for a StatefulSet the replica count and the pod template. So this is a wire-level reader plus the
// field numbers of the few types the write path touches, taken from the API types' own protobuf
// tags (k8s.io/api@v0.38.0, apimachinery@v0.38.0) — not a general protobuf implementation:
//
//   ObjectMeta          name=1  namespace=3  uid=5  labels=11  annotations=12   (map entries: key=1, value=2)
//   StatefulSet         metadata=1  spec=2
//   StatefulSetSpec     replicas=1 (varint)  template=3
//   PodTemplateSpec     metadata=1  spec=2
//   PodSpec             containers=2 (repeated)  terminationGracePeriodSeconds=4 (varint)
//   Container           name=1  image=2
//   Namespace/Service/RoleBinding   metadata=1 (spec unread by the fake — skipped)
//
// Anything else in a body is skipped by its wire type, which is what makes the reader small: every
// field the fake ignores is one `continue`.

/** One protobuf varint at `pos`; returns [value, nextPos]. */
function pbVarint(buf, pos) {
  let value = 0;
  let shift = 1;
  let p = pos;
  for (;;) {
    const b = buf[p++];
    value += (b & 0x7f) * shift;
    if ((b & 0x80) === 0) return [value, p];
    shift *= 128;
    if (shift > Number.MAX_SAFE_INTEGER) throw new Error('protobuf varint overflows');
  }
}

/**
 * The fields of one message, in wire order: {field, wire, bytes?, varint?}. Wire types 0 (varint)
 * and 2 (length-delimited) are the only ones the schema below reads; the others are skipped here so
 * every caller sees the same shape.
 */
function pbFields(buf) {
  const out = [];
  let pos = 0;
  while (pos < buf.length) {
    const [key, next] = pbVarint(buf, pos);
    pos = next;
    const field = Math.floor(key / 8);
    const wire = key % 8;
    if (wire === 0) {
      const [value, after] = pbVarint(buf, pos);
      pos = after;
      out.push({ field, wire, varint: value });
    } else if (wire === 2) {
      const [len, after] = pbVarint(buf, pos);
      pos = after;
      out.push({ field, wire, bytes: buf.subarray(pos, pos + len) });
      pos += len;
    } else if (wire === 1) {
      pos += 8;
    } else if (wire === 5) {
      pos += 4;
    } else {
      throw new Error(`protobuf wire type ${wire} is not handled`);
    }
  }
  return out;
}

function pbMapEntry(bytes) {
  let key = '';
  let value = '';
  for (const f of pbFields(bytes)) {
    if (f.field === 1) key = f.bytes.toString('utf8');
    else if (f.field === 2) value = f.bytes.toString('utf8');
  }
  return { key, value };
}

function pbMeta(bytes) {
  const out = { labels: {}, annotations: {} };
  for (const f of pbFields(bytes)) {
    switch (f.field) {
      case 1:
        out.name = f.bytes.toString('utf8');
        break;
      case 3:
        out.namespace = f.bytes.toString('utf8');
        break;
      case 5:
        out.uid = f.bytes.toString('utf8');
        break;
      case 11: {
        const e = pbMapEntry(f.bytes);
        out.labels[e.key] = e.value;
        break;
      }
      case 12: {
        const e = pbMapEntry(f.bytes);
        out.annotations[e.key] = e.value;
        break;
      }
      default:
        break;
    }
  }
  return out;
}

function pbContainer(bytes) {
  const out = {};
  for (const f of pbFields(bytes)) {
    if (f.field === 1) out.name = f.bytes.toString('utf8');
    else if (f.field === 2) out.image = f.bytes.toString('utf8');
  }
  return out;
}

function pbPodSpec(bytes) {
  const out = { containers: [] };
  for (const f of pbFields(bytes)) {
    if (f.field === 2) out.containers.push(pbContainer(f.bytes));
    else if (f.field === 4) out.terminationGracePeriodSeconds = f.varint;
  }
  return out;
}

function pbPodTemplateSpec(bytes) {
  const out = {};
  for (const f of pbFields(bytes)) {
    if (f.field === 1) out.metadata = pbMeta(f.bytes);
    else if (f.field === 2) out.spec = pbPodSpec(f.bytes);
  }
  return out;
}

function pbStatefulSetSpec(bytes) {
  const out = {};
  for (const f of pbFields(bytes)) {
    if (f.field === 1) out.replicas = f.varint;
    else if (f.field === 3) out.template = pbPodTemplateSpec(f.bytes);
  }
  return out;
}

/**
 * Decode one write body into the shape the store consumes: {metadata, spec?}. `kind` is the URL's
 * resource (lowercase); only statefulsets carries a spec the fake reads. A JSON body (a curl probe,
 * a future client that negotiates JSON) takes the same shape by parsing — the two encodings meet
 * at this one function, so the handlers below never know which arrived.
 *
 * The protobuf branch is not a bare object: apimachinery's serializer (k8s.io/apimachinery's
 * runtime/serializer/protobuf, `protoEncodingPrefix`) frames every body as
 *
 *   6b 38 73 00  +  runtime.Unknown { TypeMeta = 1, Raw = 2 }
 *
 * — the four-byte magic followed by an envelope whose field 2 carries the actual object marshalled
 * again. Read the wire without the unwrap and field 13/group trips the first byte (`6b` = field 13,
 * wire type 3 — "protobuf wire type 3 is not handled" is that byte, not a corrupt body), and with
 * the unwrap the object hides one level down. A body without the magic (older serializer, hand-made
 * probe) is read as the bare object, so both forms decode here.
 */
const PB_MAGIC = Buffer.from([0x6b, 0x38, 0x73, 0x00]);

function pbObject(resource, buf) {
  const out = {};
  for (const f of pbFields(buf)) {
    if (f.field === 1 && f.wire === 2) out.metadata = pbMeta(f.bytes);
    else if (f.field === 2 && f.wire === 2 && resource === 'statefulsets') out.spec = pbStatefulSetSpec(f.bytes);
  }
  return out;
}

function pbDecode(resource, raw, contentType) {
  if (!contentType.includes('protobuf')) {
    const body = JSON.parse(raw.toString('utf8'));
    return { metadata: body?.metadata ?? {}, spec: body?.spec };
  }
  if (!raw.subarray(0, 4).equals(PB_MAGIC)) return pbObject(resource, raw);
  // The Unknown envelope: TypeMeta (field 1) names the type — already in the URL — and Raw (field 2)
  // is the object itself. A body carrying neither is an empty object, not an error.
  let object = null;
  for (const f of pbFields(raw.subarray(4))) {
    if (f.field === 2 && f.wire === 2) {
      object = f.bytes;
      break;
    }
  }
  return object ? pbObject(resource, object) : { metadata: {} };
}

// ——— the write handlers (WP108) ——————————————————————————————————————————————————————
//
// Create-or-update and delete, the two shapes internal/kube's write path uses: applyStatefulSet and
// applyService Create first and, on AlreadyExists, GET + PUT (which is why PUT answers the live
// object's ResourceVersion rather than rejecting a stale one); DestroyMachine deletes and
// tolerates NotFound. Every handler emits to the watchers of its (resource, namespace) — the
// emission is the whole reason the store exists, and a write that persists silently is the mutation
// this package must not ship.

/** POST on a collection: store the body, emit ADDED, synthesize pods for a StatefulSet. */
async function handleCreate(req, res, group, resource, ns, _unused) {
  // The body: protobuf for every client-go typed write (see the block above), JSON for a probe.
  let decoded;
  const raw = await readBody(req);
  try {
    decoded = pbDecode(resource, raw, req.headers['content-type'] ?? '');
  } catch (err) {
    process.stderr.write(`fake-kube-api: create body unparsable (${req.headers['content-type'] ?? '?'}): ${err}\n`);
    return json(res, 400, statusBody(400, 'BadRequest', 'a create body must be one decodable object'));
  }
  const meta = decoded.metadata ?? {};
  const name = meta.name;
  if (!name) return json(res, 400, statusBody(400, 'BadRequest', `${resource} without metadata.name cannot be created`));
  const key = storeKey(resource, ns, name);
  if (store.has(key)) {
    return json(res, 409, statusBody(409, 'AlreadyExists', `${resource} "${name}" already exists`));
  }
  // The stored object carries what the read path and the synthesis read — not the whole body, which
  // no reader here ever asks for back.
  const object = {
    apiVersion: GROUPS[group].apiVersion,
    kind: GROUPS[group].resources[resource].kind,
    metadata: {
      name,
      namespace: ns,
      uid: meta.uid || randomUUID(),
      labels: meta.labels && Object.keys(meta.labels).length ? meta.labels : undefined,
      resourceVersion: '1',
      creationTimestamp: new Date().toISOString(),
    },
  };
  if (resource === 'statefulsets') {
    object.spec = {
      replicas: decoded.spec?.replicas ?? 1,
      template: decoded.spec?.template ?? {},
    };
  }
  store.set(key, object);
  emit(resource, ns, 'ADDED', object);
  process.stderr.write(`fake-kube-api: created ${resource}/${ns}/${name}\n`);

  // The StatefulSet controller's half: the pods. Emitted after the StatefulSet itself so a watcher
  // that sees one sees the other in the same order the API server would deliver them.
  if (resource === 'statefulsets') {
    for (const pod of synthesizePods(object)) {
      store.set(storeKey('pods', ns, pod.metadata.name), pod);
      emit('pods', ns, 'ADDED', pod);
      process.stderr.write(`fake-kube-api: synthesized pod ${ns}/${pod.metadata.name} (statefulset ${name})\n`);
    }
  }
  return json(res, 201, object);
}

/** PUT on an object: replace it, emit MODIFIED. ResourceVersion is carried, not enforced. */
async function handleUpdate(req, res, group, resource, ns, name) {
  let decoded;
  try {
    decoded = pbDecode(resource, await readBody(req), req.headers['content-type'] ?? '');
  } catch (err) {
    return json(res, 400, statusBody(400, 'BadRequest', `an update body must be one decodable object: ${err}`));
  }
  const key = storeKey(resource, ns, name);
  const existing = store.get(key);
  if (!existing) return json(res, 404, statusBody(404, 'NotFound', `${resource} "${name}" not found`));
  const object = {
    ...existing,
    metadata: {
      ...existing.metadata,
      namespace: ns,
      name,
      resourceVersion: '1',
    },
  };
  if (resource === 'statefulsets' && decoded.spec) object.spec = decoded.spec;
  store.set(key, object);
  emit(resource, ns, 'MODIFIED', object);
  return json(res, 200, object);
}

/**
 * PATCH on an object (wp-users-rbac, extended for WS1's scale leg): merge the patch's
 * metadata.annotations AND spec.replicas into the stored object, emit MODIFIED, answer
 * with the merged object — the shape client-go's typed Patch hands back.
 *
 * The two patch shapes the app actually sends (internal/kube/write.go):
 *   - RolloutStatefulSet — the kubectl.kubernetes.io/restartedAt annotation,
 *     metadata.annotations;
 *   - ScaleStatefulSet — {"spec":{"replicas":N}}, spec.replicas.
 *
 * The boundary: merging spec.replicas into the STORED OBJECT is in scope — it needs no
 * controller, only a subsequent GET that reflects the write, which is the whole point
 * (a scale leg that asserts against a fake discarding it is the vacuous-consequence
 * failure mode). Synthesising or removing pods in reaction to a replica count is NOT:
 * the fake synthesizes no controller, and pods reacting to a scale would lie about
 * state the fake never reconciles. The pods a StatefulSet holds are created at PUT/POST
 * time (synthesizePods) and only deleted/returned by handleDelete's owner cascade — a
 * scale changes the recorded count, nothing more.
 */
async function handlePatch(req, res, resource, ns, name) {
  let patch;
  try {
    patch = JSON.parse((await readBody(req)).toString('utf8'));
  } catch (err) {
    return json(res, 400, statusBody(400, 'BadRequest', `a patch body must be one JSON object: ${err}`));
  }
  const key = storeKey(resource, ns, name);
  const existing = store.get(key);
  if (!existing) return json(res, 404, statusBody(404, 'NotFound', `${resource} "${name}" not found`));

  const annotations = patch?.metadata?.annotations;
  const hasAnnotations = annotations && typeof annotations === 'object' && !Array.isArray(annotations);
  const replicas = patch?.spec?.replicas;
  const hasReplicas = typeof replicas === 'number' && Number.isInteger(replicas) && replicas >= 0;

  if (!hasAnnotations && !hasReplicas) {
    // A patch that asks for nothing this fake can honour: answer the object it
    // already holds, the way the read path always did — 200, and no mutation.
    return json(res, 200, existing);
  }

  const object = { ...existing };
  const merged = [];
  if (hasAnnotations) {
    object.metadata = {
      ...existing.metadata,
      annotations: { ...(existing.metadata?.annotations ?? {}), ...annotations },
    };
    merged.push('annotations');
  }
  if (hasReplicas) {
    object.spec = { ...(existing.spec ?? {}), replicas };
    merged.push(`replicas=${replicas}`);
  }
  store.set(key, object);
  emit(resource, ns, 'MODIFIED', object);
  process.stderr.write(`fake-kube-api: patched ${resource}/${ns}/${name} ${merged.join(', ')}\n`);
  return json(res, 200, object);
}

/** DELETE on an object: remove it, emit DELETED, cascade a StatefulSet's pods. */
function handleDelete(res, resource, ns, name) {
  const key = storeKey(resource, ns, name);
  const existing = store.get(key);
  if (!existing) return json(res, 404, statusBody(404, 'NotFound', `${resource} "${name}" not found`));
  store.delete(key);
  emit(resource, ns, 'DELETED', existing);
  process.stderr.write(`fake-kube-api: deleted ${resource}/${ns}/${name}\n`);
  if (resource === 'statefulsets') {
    // Background propagation, the way DestroyMachine's delete asks for: the pods go with it, and
    // their DELETED events are what drop the machine from the app's list.
    for (const pod of ownedPods(existing)) {
      store.delete(storeKey('pods', ns, pod.metadata.name));
      emit('pods', ns, 'DELETED', pod);
      process.stderr.write(`fake-kube-api: cascaded pod ${ns}/${pod.metadata.name}\n`);
    }
  }
  if (resource === 'pods') {
    // The StatefulSet controller's other half: a deleted pod whose owner still exists comes back
    // with the same name — that is what api.md §4.1's restart promises ("deletes the pod; the
    // StatefulSet recreates it with the same name"), and 13-confirm-dialog's restart call site
    // reloads the detail page right after the 200, so a fake that leaves the pod deleted fails a
    // leg that was never about restart at all. Measured: the machine vanished from the fleet and
    // every later leg read a 404 until the end of the run.
    const owner = (existing.metadata?.ownerReferences ?? []).find((o) => o.kind === 'StatefulSet');
    const sts = owner && store.get(storeKey('statefulsets', ns, owner.name));
    if (sts) {
      // The recreated pod is the deleted one's own shape, not a re-synthesis: the fixture's sets
      // carry one replica but hold pods at higher ordinals (cmux-api-2 under a replicas-1
      // cmux-api), so synthesizing from the template would name cmux-api-0 and leave the deleted
      // name gone — the exact failure this branch exists to prevent. A real controller recreates
      // the SAME name; so does this, with a fresh uid and a Running status.
      const pod = {
        ...existing,
        metadata: {
          ...existing.metadata,
          uid: randomUUID(),
          resourceVersion: '2',
          creationTimestamp: new Date().toISOString(),
        },
        status: { ...(existing.status ?? {}), phase: 'Running' },
      };
      store.set(storeKey('pods', ns, name), pod);
      emit('pods', ns, 'ADDED', pod);
      process.stderr.write(`fake-kube-api: recreated pod ${ns}/${name} (statefulset ${owner.name})\n`);
    }
  }
  return json(res, 200, statusBody(200, 'Success', `${resource} "${name}" deleted`));
}

// ——— the pods/exec bridge (WP108) ————————————————————————————————————————————————————
//
// What /ws/exec ends up attached to. cmxweb's ExecStream dials client-go's SPDY executor at
// POST …/pods/<name>/exec, so the fake has to speak enough SPDY/3.1 to carry one terminal: the
// upgrade handshake, the four v4.channel.k8s.io streams (error/stdin/stdout/resize), and the
// metav1.Status the client reads the exit from. The command itself runs under `script -qec …
// /dev/null` — a PTY — because the C6 measurement settled it: a tmux attach through plain pipes
// produced zero bytes on this box, and the bridge's payload is `tmux -L cmux-<appuser> new-session
// -A -s <name>`, which only renders into a terminal. Journey 19 types, reloads, and gets the same
// session back with its prior output because tmux (not this process) holds the session.
//
// Three protocol details were measured against client-go v0.38 / moby spdystream v0.5.1, not
// guessed, and each one is load-bearing:
//
//   1. Header frames share ONE zlib stream per connection. SPDY/3 deflates every SYN_STREAM and
//      SYN_REPLY header block against a single context, and the Go framer reuses one decompressor
//      across frames (uncorkHeaderDecompressor keeps f.headerDecompressor after the first). A
//      server that starts a fresh zlib stream per reply desynchronises the client from its second
//      frame on — the streams after the first never get answered and CreateStream hangs on its
//      30-second WaitTimeout. Hence the persistent createDeflate below, sync-flushed per frame.
//   2. The client's SYN_STREAM headers are compressed and are NOT decoded here: the v4 channel is
//      identified by stream id alone (error=1, stdin=3, stdout=5, resize=7 — the fixed order
//      remotecommand's v2/v3 createStreams builds for a TTY), so the header block is skipped by
//      its length and the channel mapped by id. That also keeps the fake free of a JS inflate with
//      a preset dictionary, which Node's zlib does not offer.
//   3. Pings are echoed. The round-tripper pings every five seconds and a server that never answers
//      leaks a blocked goroutine per ping; the echo is four bytes.
//
// Resizes are applied to the tmux window (`resize-window`) and every attached client is refreshed
// (`refresh-client`): the refresh is what makes a page reload show its prior content — the hub
// re-attaches to the same stream, so the only bytes a reloaded xterm receives are the redraw a
// resize frame triggers.
const execChildren = new Set();
const tmuxSockets = new Set();

const SPDY_DICT = Buffer.from(
  // The SPDY header dictionary — the exact bytes moby/spdystream's spdy/dictionary.go initializes
  // its framer with (and client-go's reads against, via the same preset). Node's zlib deflate
  // accepts a preset dictionary; Go's zlib.NewReaderDict validates the FDICT header Node writes
  // and inflates with the same bytes. Extracted from the module, not retyped.
  '000000076f7074696f6e73000000046865616400000004706f7374000000037075740000000664656c657465000000057472616365000000066163636570740000000e6163636570742d636861727365740000000f6163636570742d656e636f64696e670000000f6163636570742d6c616e67756167650000000d6163636570742d72616e6765730000000361676500000005616c6c6f770000000d617574686f72697a6174696f6e0000000d63616368652d636f6e74726f6c0000000a636f6e6e656374696f6e0000000c636f6e74656e742d6261736500000010636f6e74656e742d656e636f64696e6700000010636f6e74656e742d6c616e67756167650000000e636f6e74656e742d6c656e67746800000010636f6e74656e742d6c6f636174696f6e0000000b636f6e74656e742d6d64350000000d636f6e74656e742d72616e67650000000c636f6e74656e742d74797065000000046461746500000004657461670000000665787065637400000007657870697265730000000466726f6d00000004686f73740000000869662d6d617463680000001169662d6d6f6469666965642d73696e63650000000d69662d6e6f6e652d6d617463680000000869662d72616e67650000001369662d756e6d6f6469666965642d73696e63650000000d6c6173742d6d6f646966696564000000086c6f636174696f6e0000000c6d61782d666f72776172647300000006707261676d610000001270726f78792d61757468656e7469636174650000001370726f78792d617574686f72697a6174696f6e0000000572616e676500000007726566657265720000000b72657472792d61667465720000000673657276657200000002746500000007747261696c6572000000117472616e736665722d656e636f64696e6700000007757067726164650000000a757365722d6167656e74000000047661727900000003766961000000077761726e696e67000000107777772d61757468656e746963617465000000066d6574686f64000000036765740000000673746174757300000006323030204f4b0000000776657273696f6e00000008485454502f312e310000000375726c000000067075626c69630000000a7365742d636f6f6b69650000000a6b6565702d616c697665000000066f726967696e313030313031323031323032323035323036333030333032333033333034333035333036333037343032343035343036343037343038343039343130343131343132343133343134343135343136343137353032353034353035323033204e6f6e2d417574686f726974617469766520496e666f726d6174696f6e323034204e6f20436f6e74656e74333031204d6f766564205065726d616e656e746c7934303020426164205265717565737434303120556e617574686f72697a656434303320466f7262696464656e343034204e6f7420466f756e6435303020496e7465726e616c20536572766572204572726f72353031204e6f7420496d706c656d656e746564353033205365727669636520556e617661696c61626c654a616e20466562204d617220417072204d6179204a756e204a756c204175672053657074204f6374204e6f76204465632030303a30303a3030204d6f6e2c205475652c205765642c205468752c204672692c205361742c2053756e2c20474d546368756e6b65642c746578742f68746d6c2c696d6167652f706e672c696d6167652f6a70672c696d6167652f6769662c6170706c69636174696f6e2f786d6c2c6170706c69636174696f6e2f7868746d6c2b786d6c2c746578742f706c61696e2c746578742f6a6176617363726970742c7075626c6963707269766174656d61782d6167653d677a69702c6465666c6174652c73646368636861727365743d7574662d38636861727365743d69736f2d383835392d312c7574662d2c2a2c656e713d302e',
  'hex',
);

/** A control frame: [0x80][version 3][type u16][flags u8][length 24b][body]. */
function spdyCtl(type, flags, body) {
  const head = Buffer.alloc(8);
  head.writeUInt8(0x80, 0);
  head.writeUInt8(3, 1);
  head.writeUInt16BE(type, 2);
  head.writeUInt8(flags, 4);
  head.writeUIntBE(body.length, 5, 3);
  return Buffer.concat([head, body]);
}

/** A data frame: [stream-id u32, msb clear][flags u8][length 24b][data]. */
function spdyData(streamId, data, fin) {
  const head = Buffer.alloc(8);
  head.writeUInt32BE(streamId >>> 0, 0);
  head.writeUInt8(fin ? 0x01 : 0x00, 4);
  head.writeUIntBE(data.length, 5, 3);
  return Buffer.concat([head, data]);
}

function spdyU32(n) {
  const b = Buffer.alloc(4);
  b.writeUInt32BE(n >>> 0, 0);
  return b;
}

/**
 * The v4.error channel's closing frame: a metav1.Status the client decodes into its exit error.
 * Zero is Success; anything else is the NonZeroExitCode shape remotecommand's v4 decoder reads —
 * reason NonZeroExitCode plus an ExitCode cause carrying the code — so a command that fails on the
 * "machine" fails the exec the way it would on a real API server (a kill-session for a session
 * that is already gone exits 1, and the one-shot Exec that runs it reports that).
 */
function spdyStatusExit(streamId, code) {
  const body =
    code === 0
      ? Buffer.from(JSON.stringify({ kind: 'Status', apiVersion: 'v1', status: 'Success', message: 'command terminated with exit code 0' }))
      : Buffer.from(
          JSON.stringify({
            kind: 'Status',
            apiVersion: 'v1',
            status: 'Failure',
            message: `command terminated with exit code ${code}`,
            reason: 'NonZeroExitCode',
            details: { causes: [{ reason: 'NonZeroExitCode', message: String(code), type: 'ExitCode' }] },
            code: 0,
          }),
        );
  return spdyData(streamId, body, true);
}

/**
 * One exec bridge: the socket Node's 'upgrade' event handed over, the frames the client already
 * pipelined (`head`), and the parsed URL. Streams: 1 error, 3 stdin, 5 stdout, 7 resize — the fixed
 * order remotecommand builds for tty=true, which is why the compressed SYN_STREAM headers are
 * skipped rather than decoded (see the block above).
 */
function serveExecBridge(sock, head, url) {
  const commands = url.searchParams.getAll('command');
  // script(1) hands its command string to /bin/sh -c, so the argv is re-quoted back into one shell
  // line: each element single-quoted (embedded quotes escaped the sh way), elements space-joined.
  const shellLine = commands.map((a) => `'${a.replace(/'/g, `'\\''`)}'`).join(' ');
  // The tmux the app's argv names — `-L cmux-<appuser> new-session -A -s <name>` — is parsed out
  // of the command line for the resize half: the window geometry and the redraw a reload needs.
  const joined = commands.join(' ');
  const newSession = /-L\s+(cmux-\S+)\s+new-session\s+(?:-A\s+)?-s\s+(\S+)/.exec(joined);
  const killSession = /-L\s+(cmux-\S+)\s+kill-session\s+-t\s+(\S+)/.exec(joined);
  const tmux = newSession ?? killSession;
  if (tmux) tmuxSockets.add(tmux[1]);

  process.stderr.write(`fake-kube-api: exec bridge: ${JSON.stringify(commands)}\n`);
  // tmux's attach client (`new-session -A`, no -d) refuses to start when TERM is unset or `dumb` —
  // "open terminal failed: terminal does not support clear" — and a CI runner (or any supervisor-
  // spawned process) inherits no TERM at all, which is why journey 19 failed on the runner while
  // passing on a dev shell. script(1) gives the PTY but not a terminal type, so the bridge supplies
  // one: keep a usable inherited TERM, else fall back to xterm-256color (always in terminfo).
  const term = process.env.TERM && process.env.TERM !== 'dumb' ? process.env.TERM : 'xterm-256color';
  const child = spawn('script', ['-qec', shellLine, '/dev/null'], {
    stdio: ['pipe', 'pipe', 'pipe'],
    env: { ...process.env, TERM: term },
  });
  execChildren.add(child);
  let closed = false;
  const close = () => {
    if (closed) return;
    closed = true;
    execChildren.delete(child);
    try {
      child.kill();
    } catch {
      /* already gone */
    }
    try {
      sock.destroy();
    } catch {
      /* already gone */
    }
  };

  sock.write(
    'HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: SPDY/3.1\r\nX-Stream-Protocol-Version: v4.channel.k8s.io\r\n\r\n',
  );
  sock.on('error', close);

  // The connection's one header compressor (detail 1 above): every SYN_REPLY's header block is
  // written into it and sync-flushed, and the flush callback fires once all of that frame's output
  // has been emitted — so the collected bytes are exactly one reply's payload.
  const def = zlib.createDeflate({ dictionary: SPDY_DICT });
  let collected = Buffer.alloc(0);
  let replyPending = null;
  def.on('data', (c) => {
    collected = Buffer.concat([collected, c]);
  });
  def.on('error', close);
  const replyTo = (streamId) => {
    replyPending = streamId;
    def.write(Buffer.alloc(4)); // numHeaders = 0 — the reply carries no headers the client reads
    def.flush(zlib.constants.Z_SYNC_FLUSH, () => {
      const id = replyPending ?? streamId;
      replyPending = null;
      const payload = collected;
      collected = Buffer.alloc(0);
      sock.write(spdyCtl(2, 0, Buffer.concat([spdyU32(id), payload])));
    });
  };

  child.stdout.on('data', (chunk) => {
    if (!closed) sock.write(spdyData(5, chunk, false));
  });
  child.stderr.on('data', (chunk) => {
    if (!closed) sock.write(spdyData(5, chunk, false));
  });
  child.on('exit', (code, signal) => {
    const exitCode = signal ? 128 : (code ?? 0);
    process.stderr.write(`fake-kube-api: exec bridge child exited ${exitCode}\n`);
    if (!closed) {
      sock.write(spdyStatusExit(1, exitCode));
      sock.write(spdyData(5, Buffer.alloc(0), true));
      close();
    }
  });

  let acc = Buffer.isBuffer(head) && head.length ? Buffer.from(head) : Buffer.alloc(0);
  const pump = (chunk) => {
    acc = Buffer.concat([acc, chunk]);
    for (;;) {
      if (acc.length < 8) return;
      const first = acc.readUInt32BE(0);
      if (first & 0x80000000) {
        const type = acc.readUInt16BE(2);
        const flags = acc.readUInt8(4);
        const len = acc.readUIntBE(5, 3);
        if (acc.length < 8 + len) return;
        const body = acc.subarray(8, 8 + len);
        acc = acc.subarray(8 + len);
        onControl(type, flags, body);
      } else {
        const streamId = first & 0x7fffffff;
        const flags = acc.readUInt8(4);
        const len = acc.readUIntBE(5, 3);
        if (acc.length < 8 + len) return;
        const data = acc.subarray(8, 8 + len);
        acc = acc.subarray(8 + len);
        onData(streamId, flags, data);
      }
    }
  };
  sock.on('data', pump);
  sock.on('close', close);
  sock.on('end', close);
  pump(Buffer.alloc(0));

  function onControl(type, flags, body) {
    switch (type) {
      case 1: // SYN_STREAM — answered immediately; the client's CreateStream waits on the reply.
        replyTo(body.readUInt32BE(0));
        break;
      case 6: // PING — echoed (detail 3).
        sock.write(spdyCtl(6, 0, body));
        break;
      case 7: // GOAWAY — the client is leaving; the bridge ends with it.
        close();
        break;
      case 3: // RST_STREAM
      case 8: // HEADERS
      case 9: // WINDOW_UPDATE — moby's spdy has no flow control; all three are skipped by length.
      case 4: // SETTINGS
        break;
      default:
        process.stderr.write(`fake-kube-api: exec bridge: unknown control frame type ${type}\n`);
    }
  }

  function onData(streamId, flags, data) {
    const fin = (flags & 0x01) !== 0;
    if (streamId === 3) {
      // stdin: keystrokes into the PTY, and FIN ends the input the way a closed socket would.
      if (data.length && !closed) child.stdin.write(data);
      if (fin && !closed) child.stdin.end();
    } else if (streamId === 7 && tmux) {
      // resize: apply the geometry, then refresh every attached client — the refresh is the redraw a
      // reloaded page's xterm lives on (the hub re-attaches to the same stream, so no new attach
      // bytes ever arrive for it).
      for (const line of data.toString('utf8').split('\n')) {
        if (!line.trim()) continue;
        let size;
        try {
          size = JSON.parse(line);
        } catch {
          continue;
        }
        const cols = Number(size.Width ?? size.cols ?? 0);
        const rows = Number(size.Height ?? size.rows ?? 0);
        if (!cols || !rows) continue;
        const tmuxArgs = ['-L', tmux[1]];
        execFile('tmux', [...tmuxArgs, 'resize-window', '-t', tmux[2], '-x', String(cols), '-y', String(rows)], () => {
          execFile('tmux', [...tmuxArgs, 'list-clients', '-F', '#{client_name}'], (err, out) => {
            if (err) return;
            for (const client of out.toString().split('\n').filter(Boolean)) {
              execFile('tmux', [...tmuxArgs, 'refresh-client', '-t', client], () => {});
            }
          });
        });
      }
    }
  }
}

const server = createServer((req, res) => {
  const host = req.headers.host ?? '127.0.0.1';
  handle(req, res, host.split(':')[0] || '127.0.0.1', server.address()?.port ?? PORT).catch((err) => {
    // A handler that throws must not kill the process: cmxweb's reflectors retry, and a crash here
    // would surface as a connection-refused in a Go stack trace instead of this line.
    process.stderr.write(`fake-kube-api: ${req.method} ${req.url}: ${err && err.stack ? err.stack : err}\n`);
    if (!res.headersSent) json(res, 500, { kind: 'Status', apiVersion: 'v1', status: 'Failure', message: String(err), code: 500 });
    else res.end();
  });
});

// The SPDY upgrade: Node fires this for a request that carried an Upgrade header and got no answer,
// handing over the raw socket and whatever frames the client pipelined behind the request. The exec
// POST deliberately gets no response from handle(), so this is where it lands.
server.on('upgrade', (req, socket, head) => {
  try {
    const url = new URL(req.url, 'http://x');
    const path = url.pathname.replace(/\/+$/, '') || '/';
    const m = NS_PATH.exec(path);
    if (
      req.method === 'POST' &&
      m &&
      m[2] === 'pods' &&
      m[4] === 'exec' &&
      String(req.headers.upgrade ?? '').toLowerCase() === 'spdy/3.1'
    ) {
      serveExecBridge(socket, head, url);
      return;
    }
  } catch {
    /* fall through to the destroy below */
  }
  socket.destroy();
});

server.listen(PORT, '127.0.0.1', () => {
  // The contract e2e/server.sh waits on: one line, `READY <url>`, then silence. The script blocks on
  // it before writing the kubeconfig, so a half-started fake API can never be handed to cmxweb.
  process.stdout.write(`READY http://127.0.0.1:${server.address().port}\n`);
});

function shutdown() {
  for (const socket of openSockets) socket.end();
  // WP108: the exec bridge's children and the tmux servers they attach to. Killing the children
  // ends the attaches; the tmux servers are daemons and would otherwise outlive the run as leaked
  // sockets under /tmp/tmux-<uid>/ — the harness owns them because it spawned them.
  for (const child of execChildren) {
    try {
      child.kill();
    } catch {
      /* already gone */
    }
  }
  for (const socket of tmuxSockets) {
    try {
      execFile('tmux', ['-L', socket, 'kill-server'], () => {});
    } catch {
      /* best effort */
    }
  }
  server.close(() => process.exit(0));
  // A watch socket that refuses to close would keep the process alive past its own exit; this is the
  // backstop, not the normal path.
  setTimeout(() => process.exit(0), 500).unref();
}

process.on('SIGTERM', shutdown);
process.on('SIGINT', shutdown);
