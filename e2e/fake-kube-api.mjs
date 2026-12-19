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
 * What it implements, and only this:
 *   GET /version, /api, /api/v1, /apis, /apis/apps, /apis/apps/v1   discovery (client-go's typed
 *       clients hardcode their paths, so discovery is served for completeness, not necessity)
 *   GET /api/v1/namespaces/<ns>/<resource>       the six core lists
 *   GET /apis/apps/v1/namespaces/<ns>/statefulsets
 *   GET /api/v1/namespaces/<ns>/<resource>/<name>   one object (the read path is cache-only, so
 *       cmxweb never asks — but a fake that answers lists and 404s every GET turns a future direct
 *       read into a confusing failure, and this costs three lines)
 *   …plus the cluster-scoped spellings (/api/v1/pods, /api/v1/pods/<name>), because a factory built
 *      without the namespace option must not turn into a 404 the moment someone drops WithNamespace.
 *   ?watch=true → the event stream, in the shape client-go v0.37's reflector actually requires.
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

const HERE = dirname(fileURLToPath(import.meta.url));

// argv: [port, fixturePath] — both optional; the defaults are this directory's fixture file on an
// ephemeral port, which is what e2e/server.sh uses.
const PORT = Number(process.argv[2] ?? process.env.E2E_KUBE_PORT ?? 0);
const FIXTURES = process.argv[3] ?? process.env.E2E_KUBE_FIXTURES ?? join(HERE, 'fixtures', 'kube.json');

const fixtures = JSON.parse(readFileSync(FIXTURES, 'utf8'));
const NAMESPACE = fixtures.namespace;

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
    },
  },
  apps: {
    apiVersion: 'apps/v1',
    resources: {
      statefulsets: { kind: 'StatefulSet', listKind: 'StatefulSetList', collection: 'statefulsets' },
    },
  },
};

/**
 * The fixture arrays, keyed by lowercased fixture key.
 *
 * The fixture file names its collections the way the TypeScript DTOs do — `configMaps`,
 * `statefulSets`, `persistentVolumeClaims` — while the URL space is all-lowercase (`configmaps`,
 * `statefulsets`, `persistentvolumeclaims`). Indexing `fixtures` by the URL's resource name silently
 * returned [] for those three, which showed up as `GET /api/v1/config/env → 404 no configmap named
 * "ade-agent-env"` against a fixture file that plainly had one. Lowercasing the keys once folds the two
 * spellings together; the `_comment` key is skipped so a doc array can't masquerade as a collection.
 */
const COLLECTIONS = Object.fromEntries(
  Object.entries(fixtures)
    .filter(([key, value]) => !key.startsWith('_') && Array.isArray(value))
    .map(([key, value]) => [key.toLowerCase(), value]),
);

/** The fixture array for one resource, or [] when the fixture file carries no such collection. */
function itemsFor(resource) {
  return COLLECTIONS[resource] ?? [];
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
function openWatch(req, res, group, entry, items, sendInitialEvents) {
  res.writeHead(200, {
    'Content-Type': 'application/json',
    'Cache-Control': 'no-store',
    'Transfer-Encoding': 'chunked',
  });
  res.flushHeaders();
  openSockets.add(res);
  req.on('close', () => openSockets.delete(res));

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

function handle(req, res, host, port) {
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

  // ——— lists and single objects ———
  // /api/v1/namespaces/<ns>/<resource>[/<name>] and the apps spelling, plus the cluster-scoped
  // spellings. The namespace is validated rather than ignored: a request for a namespace the fixtures
  // do not model should say so instead of returning ade-sandbox's contents.
  const nsPath = /^(?:\/api\/v1|\/apis\/apps\/v1)\/namespaces\/([^/]+)\/([a-z]+)(?:\/([^/]+))?$/.exec(path);
  const clusterPath = /^(?:\/api\/v1|\/apis\/apps\/v1)\/([a-z]+)(?:\/([^/]+))?$/.exec(path);

  let group;
  let resource;
  let namespace;
  let name;

  if (nsPath) {
    [, namespace, resource, name] = nsPath;
    group = path.startsWith('/api/v1') ? 'core' : 'apps';
  } else if (clusterPath) {
    [, resource, name] = clusterPath;
    group = path.startsWith('/api/v1') ? 'core' : 'apps';
    namespace = NAMESPACE;
  } else {
    return notFound(res, path);
  }

  const entry = GROUPS[group].resources[resource];
  if (!entry) return notFound(res, path);
  if (namespace !== NAMESPACE) {
    return json(res, 404, {
      kind: 'Status',
      apiVersion: 'v1',
      status: 'Failure',
      message: `namespaces "${namespace}" not found (the e2e fixtures model only ${NAMESPACE})`,
      reason: 'NotFound',
      details: { kind: 'namespaces', name: namespace },
      code: 404,
    });
  }

  const items = itemsFor(resource);
  if (watch) return openWatch(req, res, group, entry, items, sendInitialEvents);
  if (name === undefined) return json(res, 200, listBody(group, entry, items));

  const object = items.find((item) => item?.metadata?.name === name);
  if (!object) return notFound(res, path);
  return json(res, 200, object);
}

const server = createServer((req, res) => {
  const host = req.headers.host ?? '127.0.0.1';
  try {
    handle(req, res, host.split(':')[0] || '127.0.0.1', server.address()?.port ?? PORT);
  } catch (err) {
    // A handler that throws must not kill the process: cmxweb's reflectors retry, and a crash here
    // would surface as a connection-refused in a Go stack trace instead of this line.
    process.stderr.write(`fake-kube-api: ${req.method} ${req.url}: ${err && err.stack ? err.stack : err}\n`);
    if (!res.headersSent) json(res, 500, { kind: 'Status', apiVersion: 'v1', status: 'Failure', message: String(err), code: 500 });
    else res.end();
  }
});

server.listen(PORT, '127.0.0.1', () => {
  // The contract e2e/server.sh waits on: one line, `READY <url>`, then silence. The script blocks on
  // it before writing the kubeconfig, so a half-started fake API can never be handed to cmxweb.
  process.stdout.write(`READY http://127.0.0.1:${server.address().port}\n`);
});

function shutdown() {
  for (const socket of openSockets) socket.end();
  server.close(() => process.exit(0));
  // A watch socket that refuses to close would keep the process alive past its own exit; this is the
  // backstop, not the normal path.
  setTimeout(() => process.exit(0), 500).unref();
}

process.on('SIGTERM', shutdown);
process.on('SIGINT', shutdown);
