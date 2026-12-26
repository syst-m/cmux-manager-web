# Data flow

Status: **draft for review** · Last updated: 2026-12-17 · Related: [architecture](architecture.md) · [api](api.md) · [plan](plan.md)

How data gets from a pod on `ade-sandbox` to a pixel on a phone, and back again.

---

## 1. The one-line version

```
Kubernetes API ──watch──► informer cache ──► REST + WS fan-out ──► React store ──► render
Prometheus   ──query──► collector (cached) ─► REST                  │
Secrets      ──read──► fingerprinted DTO ───►                        │
cmux daemon  ──lease──► lease issuer ──────►                         │
                                                    user action ──► REST/WS ──► k8s API
```

Reads are served **from cache**, never from a fresh API call per request. Writes go to the
Kubernetes API and the resulting watch event propagates back to every connected client — the UI
never optimistically invents state it hasn't seen come back.

## 2. The cache <a id="cache"></a>

```
   ┌───────────────────────────── internal/kube ─────────────────────────────┐
   │                                                                          │
   │   SharedInformerFactory (client-go, namespace-scoped: ade-sandbox)      │
   │                                                                          │
   │    pods ──────┐  one LIST at start, then one long-lived WATCH per type.  │
   │    services ──┤  No per-request GET in the read path.                    │
   │    configmaps┤                                                           │
   │    events ────┤  resync period: 10m  (re-delivers known state so a       │
   │    pvcs ──────┘  missed watch event can't strand the cache forever)      │
   │    statefulsets                                                          │
   │                                                                          │
   │   → DeltaFIFO → Indexer (by namespace/name) → handlers                   │
   │                                              ↓                            │
   │                                    broadcast to WS subscribers            │
   └──────────────────────────────────────────────────────────────────────────┘
```

**Why one shared set of informers instead of per-request fetches.** Every dashboard of this shape
dies the same way: N browsers × M polls per minute × K resource types hits the API server, the
API server rate-limits the ServiceAccount, and the first user to open the page makes the second
user's page slow. One shared informer per type costs one LIST + one WATCH per type **regardless
of client count** — the standard pattern, and the reason this app can run one replica.

**Secrets are read by name and never served raw.** Secrets have no informer: the Role grants them
through `resourceNames` rules, a collection LIST carries an empty resource name and matches none of
them, so the Secrets informer that used to sit in the set above LISTed Forbidden from the first
start and its `HasSynced()` was never true — the v0.1.1 pod never passed `/readyz` on it.
`GetSecret` is a by-name GET of one of the three Secrets the Role names — exactly what the Role
authorises. The DTO layer reduces each Secret to `{name, keys[], fingerprints{}, modified}` — a
SHA-256 per value — and the raw bytes never enter the response struct. Detail in
[api](api.md#secrets).

**Namespace scoping is a hard edge, not a config nicety.** The identity in use
(`system:serviceaccount:ade-sandbox:cmux-dev`) is namespace-scoped: cluster-scope `kubectl get
pods --all-namespaces` returns Forbidden. The informer factory must therefore be built with
`WithNamespace("ade-sandbox")`; a cluster-scoped factory would fail to sync and the pod would sit
at `/readyz: 503` forever. Multi-namespace management is a v2 feature and needs a new
Role/RoleBinding per namespace — see [plan §7](plan.md#7-risks).

### Readiness

`/readyz` returns 503 until **every** informer reports `HasSynced()`. This is what makes the
probe meaningful: a pod that answers 200 with an empty cache shows the user an empty dashboard
and looks healthy while lying.

## 3. Sourcing every field on screen

The single most useful table in this project — each visible field and the one place it comes
from. Anything sourced from more than one place is a bug waiting to happen.

| Field on screen | Source | Notes |
|---|---|---|
| Machine name | pod name / StatefulSet name (`cmux-dev-0`) | surfaced as the cmux-style name; the STS ordinal is the identity |
| Machine state | pod `.status.phase` + `.status.conditions` | mapped to `Starting/Running/Failed/Paused/Deleted` — see [plan §2](plan.md#2-domain-model--the-words-the-product-already-uses) |
| Agent status (`Running` / `Needs input` / `Idle`) | v1: inferred from process list via a single exec probe, cached; v1.1: from the daemon's own reported status | the honest answer is that k8s cannot tell you this; v1 infers and labels the inference |
| Runtime (cmux / orca) | pod label `app.kubernetes.io/name` + container image | the image ref is the discriminator |
| Image tag + pinned versions | pod `.spec.containers[].image` | the *running* tag, not the manifest's |
| Desired image tag | StatefulSet spec | running ≠ desired ⇒ **image drift** badge |
| CPU / memory (live) | container metrics via pod annotations (`metrics-server`) **and** Prometheus | Prometheus is authoritative; annotations are the fallback when the scrape is stale |
| CPU / memory (history) | Prometheus `rate()`/range queries | served through `internal/collector`, never queried live per render |
| Resource limits | pod `.spec.containers[].resources` | shown as request→limit pair; the repo's cmux manifest (`500m/512Mi → 2/2Gi`) has drifted from live (`4/16Gi → 4/16Gi`) — this is the drift view's first real finding |
| Env var names | ConfigMap `ade-agent-env` | keys always, values only on reveal |
| Env var values | ConfigMap `ade-agent-env` | plain values, safe to show |
| Secret var names | Secret `ade-agent-keys` | **names only** by default |
| Secret var values | Secret `ade-agent-keys` | behind an audited reveal endpoint |
| Config files (`~/.claude/*`, `~/.codex/*`, `~/.mcp.json`) | ConfigMap `ade-agent-files`, `data` keys | shown as a file tree + content viewer |
| Config drift (repo vs mounted) | ConfigMap content vs the `seed-agent-config` initContainer's source | v1.1 |
| Pod events | Event informer, field-filtered by involved pod | the "why is this pod Pending" answer, inline |
| PVC name / size / storage class | PVC informer | `iscsi-ext4`, `reclaimPolicy: Delete` — surfaced as a warning, not a footnote |
| Access URLs (SSH / WS) | Service `.status.loadBalancer.ingress[].ip` + port | discovered, never hardcoded |
| `cmuxd-remote` version | v1: exec `cmuxd-remote version` (cached); v1.1: reported by the daemon | the pinned-vs-latest comparison comes from the upstream manifest, not npm |
| Latest available version | `cmuxd-remote-manifest.json` (upstream release artifact) | npm is not a source — both npm names 404; watch the 3-vs-4-part tag trap |
| Grafana dashboard link | constructed URL to the existing Grafana, templated on pod/namespace | deep-link, don't reimplement |
| Prometheus query behind a number | `?query=` deep-link back to Prometheus | every number in the UI is inspectable at its source |

The rule this table enforces: **no number without a link back to its source.** A dashboard that
shows `42%` with no way to ask "which query produced that" is a dashboard people stop trusting.

## 4. Request paths

### 4.1 Login (OIDC)

```
browser            cmxweb                     freeidp
   │  GET /            │                          │
   │──────────────────►│  401 / redirect to /login│
   │◄──────────────────│                          │
   │  click "Sign in with freeidp"                │
   │  GET /api/v1/auth/authorize                  │
   │──────────────────►│  generate verifier+state │
   │◄─── 302 ──────────│                          │
   │  GET /authorize?code_challenge=…&method=S256 │
   │──────────────────────────────────────────────►│
   │◄─────────────────────────────── 302 code=… ──│
   │  GET /api/v1/auth/callback?code=…&state=…    │
   │──────────────────►│── POST /token ─────────►│
   │                   │◄── id_token, access ────│
   │                   │  verify sig vs jwks,     │
   │                   │  verify iss/aud/nonce    │
   │◄── Set-Cookie: cmxw_session=… ──│            │
   │                   │  session store (in-mem,  │
   │                   │  signed, TTL-bound)      │
```

Notes that matter at implementation time: the client secret stays server-side (this is a
code-flow, not a public SPA-with-PKCE-only variant — the server exchanges the code); the session
cookie is `HttpOnly`, `Secure`, `SameSite=Lax`; and the local-credentials path short-circuits the
whole diagram with a POST to `/api/v1/auth/login`.

### 4.2 Load the overview

```
GET /api/v1/machines
    │
    ├── auth middleware (route-group table → mode=oidc → session valid?)
    │
    ├── internal/kube: read pods + services + pvcs from Indexer  (no API call)
    │
    ├── assemble: group pods by owner Reference (StatefulSet) → Machine DTOs
    │             join in Service LB IP, PVC size/class, event count
    │
    ├── internal/collector: instant vector for cpu/mem per pod  (cached ≤15s)
    │
    └── 200 JSON  → React store → render
        ETag from the informer resourceVersion → 304 on refetch
```

One request for the whole overview, not one per card. The ETag is derived from the informer's
`resourceVersion`, so a refetch with no change costs 304 bytes.

### 4.3 Live updates (WebSocket fan-out)

```
   browser                cmxweb                    k8s API
      │  WS /api/v1/watch?types=pods,services …       │
      │═════════════════►│                            │
      │                  │   (already watching via    │
      │                  │    the shared informer)    │
      │                  │◄═══════ watch event ═══════│
      │                  │                            │
      │◄═══ {type:"pod.updated", …} ══╡               │
      │◄═══ {type:"pod.updated", …} ══╡               │
      │                                              │
      │  on message → patch the store → React re-renders the row
```

Every connected browser gets the same event stream, derived from the shared informer's handler
registration. The alternative — the client polling `/api/v1/machines` every few seconds — works
but is what makes this class of app feel laggy and cost N× the API-server load.

**Reconnect:** exponential backoff 3s → 6s → 12s → 60s cap, with jitter, matching the interval
cmux itself documents for its own transports (`ServerAliveInterval=20`, `ServerAliveCountMax=2`
on the SSH side). On reconnect the client re-fetches once (REST) and then resumes the stream,
rather than trying to replay missed events.

**Fan-out bound.** A single Go process holds one goroutine + a small buffer per subscriber; the
practical ceiling for an internal tool is in the hundreds of clients, far past this app's
audience. Backpressure: a slow consumer's buffer overflows → the server closes that socket and
the client reconnects, rather than one slow phone stalling the broadcast for everyone.

### 4.4 Logs

```
GET /api/v1/machines/{name}/logs?tail=200&timestamps=true
      │
      ├── pods/log (RBAC: get) → returns N lines, closes
      │   → rendered as a virtualized log viewer
      │
      └── for follow: WS /api/v1/machines/{name}/logs?follow=true&tail=200
              → one pods/log request with Follow=true per open stream
              → streamed lines, chunked and flushed on a ~100ms tick
```

Two constraints worth writing down before code:

1. **`pods/log` needs its own RBAC verb** (`get`, and `list` for history) — it is not implied by
   `pods: get`. The existing `cmux-dev` Role grants it explicitly; a new Role must too, or the
   logs tab 403s while everything else works.
2. **Follow streams are a resource leak.** Each open follow is a held HTTP request to the API
   server. Cap concurrent follows per user (suggest 3) and per process (suggest 50), and close
   on navigation rather than waiting for GC.

### 4.5 Terminal

```
v1 (ship now):  xterm.js  ⇄  WS  ⇄  cmxweb  ⇄  SPDY/HTTP2  pods/exec
                                                     (RBAC: pods/exec create)

v2 (with leases): xterm.js ⇄ WS-PTY ⇄ cmuxd-remote serve --ws
                  frames: pty.input · pty.resize · pty.session.token · session_attached
```

v1 proxies `pods/exec` because that works today with the RBAC that already exists. It is a
straight proxy: stdin bytes in, stdout bytes out, plus resize events. The Go side uses
`remotecommand.NewSPDYExecutor` with `TerminalSizeQueue`.

v1's resize rule follows cmux's own documented behaviour — **smallest-screen-wins** when several
clients attach to one PTY — so a phone and a desktop opening the same terminal don't fight over
geometry.

v2 replaces the proxy with cmux's native WS-PTY transport, which is what the macOS app uses and
what the lease in §7 unlocks.

### 4.6 An action (restart, scale, edit config)

```
POST /api/v1/machines/{name}/actions   {action:"restart"}
      │
      ├── authz: role ≥ member?  (terminal/actions gated — see architecture §5)
      ├── validate against the action's allowlist
      ├── k8s write (delete pod / patch replicas / patch configmap)
      ├── write audit record (v1: structured log line; v1.1: Postgres row)
      └── 202 Accepted  {operation_id}
              │
              └── the k8s watch event arrives → WS → UI updates the row
                  (no optimistic state mutation)
```

**No optimistic UI.** The row stays as it was until the watch event says otherwise. A dashboard
that shows "Restarting…" from a guess and then never reconciles is worse than one that updates a
second late and is always true.

### 4.7 Metrics proxy

```
GET /api/v1/metrics/query?query=rate(container_cpu_usage_seconds_total{pod="cmux-dev-0"}[5m])
      │
      ├── internal/collector: proxy to http://prometheus-operated.monitoring:9090
      │     • allowlist of query templates (v1) — arbitrary user PromQL is a v1.1 feature
      │     • response cache keyed by (query, window), TTL 15s
      │     • singleflight: concurrent identical queries share one upstream request
      └── 200 Prometheus-shaped JSON (resultType/values) → visx chart
```

Proxying rather than pointing the browser at Prometheus: the browser can't reach the ClusterIP,
and the proxy is where the query allowlist and the response cache live. Every response carries
the original query string so the UI can render a "open in Prometheus" link.

## 5. Caching and freshness

| Data | Cache | TTL / invalidation | Shown as |
|---|---|---|---|
| pods/svcs/cm/pvcs | informer Indexer | watch-driven, 10m resync | "live" |
| one Secret, by name | none — live by-name GET per read | not cached; API round-trip | "live" |
| instant metrics | collector map | 15s | "live" |
| range metrics | collector map | 60s, keyed by query+window | "live" |
| latest-available versions | disk-backed cache | 6h | "checked 4h ago" |
| Grafana panel data | none (iframe/deeplink) | — | — |
| audit rows | none | append-only | — |

Since WP73 the two collector rows are stateable independently: the ConfigMap's
`prometheus.cache_instant` / `prometheus.cache_range` keys set the two TTLs as two numbers
(deployment.md §6.3). The legacy `prometheus.cache` key still sets both — a specific key wins its
own field — and is deprecated, warning on every use.

Anything older than its TTL is rendered with an explicit timestamp, not as if it were current.
The stale-marker is a design requirement, not a nice-to-have: the alternative is a UI that
quietly lies during a Prometheus outage.

## 6. Failure modes

| Failure | What the UI shows | Why |
|---|---|---|
| API server unreachable | banner: "Kubernetes unreachable — showing last known state (2m ago)"; reads served from cache | a cache read still works; writes return 503 with the reason |
| Informer never synced | `/readyz` 503 → pod not in Service endpoints | never serve an empty cache as "no machines" |
| Prometheus down | metrics columns show `—` + "metrics unavailable"; non-metric fields still render | a metrics outage must not blank the page |
| freeidp down | existing sessions keep working until TTL; login offers local credentials | the manager shouldn't be down because another pod is |
| WS drops | status dot flips to "reconnecting…", backoff visible, one REST refetch on reconnect | silent reconnects read as a frozen UI |
| Pod in CrashLoopBackOff | red row + last N log lines inline + the Events list | the answer to "why" should be one tap, not three navigations |
| Terminating pod | row persists with a "terminating" marker until the delete event | a row vanishing mid-restart reads as a bug |
| RBAC gap discovered at runtime | the specific panel shows the exact `can-i` failure, not a generic error | a 403 that names the verb and resource saves an hour |

## 7. Leases (v1.1) — the write path that has no k8s equivalent

```
   POST /api/v1/leases  {machine, client_key_fingerprint, ttl}
        │
        ├── sign with the manager's ed25519 key  (Secret: cmxweb-lease-signing)
        ├── persist to Postgres (leases table: id, machine, nonce, issued, expires, revoked)
        └── 200 {lease}  → written to the pod as CMUX_WS_LEASE_FILE
                             │
                             └── cmuxd-remote serve --ws --auth-lease-file <path>
                                   authenticates inbound WS PTY clients against it
```

> **Contract status (M11 spec walk, [F119](FOLLOW-UPS.md)):** the diagram is the design, not an
> observed integration. The write path has never run — `internal/lease`'s `MarshalFile` and
> `PathInPod` have zero callers — and the schema that package marshals shares **zero fields**
> with the struct the deployed binary reads (`{protocol, version, relay_id, nonce}`, observed
> from its strings). The daemon does not validate the lease at startup and its auth is a
> **nonce challenge in the first WebSocket frame**, not a token read from the file — so
> "authenticates inbound WS PTY clients against it" is intent, not behaviour. The observed
> vocabulary carries **no revocation state** either (`revoked` is absent; `lease expired`,
> `superseded` and `/admin/leases` are present). The observed-vs-chosen labels live in
> [api.md §8.1](api.md#81-lease-schema) and the divergence record in
> [plan §5.2](plan.md#52-the-lease-contract-v11); the reconciliation is contract first,
> milestone deferred.

The interesting part is what it *changes* — in the design: access acquires an expiry, so a key
can be revoked without a pod restart, and N machines stop needing N LoadBalancer IPs. The schema
is observed from binary strings rather than documented upstream — see
[plan §5.2](plan.md#52-the-lease-contract-v11) for the honesty note that has to ship with it.

---

**Next:** [ux](ux.md) for what all of this looks like, and [design](design.md) for how it's styled.
