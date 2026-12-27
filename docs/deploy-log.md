# deploy-log.md — WP25: the first deploy of cmux-manager-web to ade-sandbox

WP25 (wave 9). Worktree `.claude/worktrees/wp25`, branch `wp25-deploy`, built from commit
`140462acbde261ac6090e333e7c877386fff78f7`. Deployed 2026-12-20 to `namespace/ade-sandbox` on the
k3s cluster this box talks to (`kubectl` from the host, no docker on it).

This file is the record of that deploy: the artifact, the apply order with its real output, every
manifest change and why, the address, the login result, and what is still open. It is the first
deploy, so it is also the file that says which parts of `docs/deployment.md` the deploy confirmed
and which parts it contradicted.

## 1. The URL

```
https://10.10.111.144/
```

The LoadBalancer address from §6.5's pool (`serv-net`, `10.10.111.128/25`). No hosts entry is
needed to open it — the certificate carries `IP Address:10.10.111.144` in its SAN, so the address
itself is valid. The browser will still warn about trust: the cluster's only issuer is a
self-signed one (§5). A hosts entry becomes necessary only for the OIDC round-trip, because
`auth.oidc.redirect_base` is `https://cmux-manager-web.ade-sandbox.svc` and that name does not
resolve off-cluster (§7.4).

In-cluster front door: `10.43.181.211` (80 → 31926, 443 → 31506). Scrape surface:
`10.43.81.240:8080` (§6.5's split Services).

## 2. The artifact

| | |
|---|---|
| registry reference | `10.10.111.134:5000/ade-sandbox/cmux-manager-web` |
| tag | `v0.1.0` |
| digest (what the Deployment pins) | `sha256:5ce4a51e290f2228a45fb25e8a630563ffc193e9bcb0ea3d33bf5d56875a4390` |
| built by | kaniko Job `cmxweb-kaniko-v0.1.0` in `ade-sandbox`, `nodeName: um760-1` |
| source | the worktree's tree at `140462a`, via the `workspace-cmux-dev-0` PVC |
| runtime base | `gcr.io/distroless/static:nonroot`, `runAsUser 65532`, `readOnlyRootFilesystem` |

`make image` was not an option: there is no docker on this box, so the `make push-local` → kaniko
path is the only build route here (§9). That path needed a new file — see §4.5.

**The Dockerfile's `TODO(M2)` risk, named before it was hit.** All three digests in the Dockerfile
(the `# syntax=docker/dockerfile:1.7@sha256:a57df69d…` frontend, `golang:1.26-alpine@sha256:ecb67f98…`,
and the distroless runtime) are inherited from pgsql-insights and the file itself says they must be
re-resolved against this repo's build date at M2 before being handed to Renovate. The risk is that a
pin copied from a sibling repo is stale relative to this repo's build date, so the image builds
against a base nobody chose for it. WP25 built with the pins as they are — kaniko resolved the OCI
index digests for both stages without complaint — so the risk is staleness, not breakage, and it
stays open as M2's item rather than becoming a WP25 change.

## 3. Apply order, and the two passes it took

`docs/deployment.md` §4 gives one order and one command. The order is
`00-rbac → 10-config → 20-service → 30-deployment → 40-monitoring` (RBAC before the pod that needs
it, config before the pod that mounts it, Service before the Deployment so the first pod has an
endpoint to join, monitoring last because it owns neither).

**The first pass applied the wrong files.** The first five `kubectl apply` calls ran from the primary
checkout on `main` rather than from this worktree — the shell's working directory does not carry
between commands, and only the first command carried the `cd`. The cluster therefore received the
*base* manifests: no `spec.loadBalancerIP`, an image reference in tag form, and
`route_group: "api"` in the alert rules. The second pass re-applied from the worktree with absolute
paths in every command, and everything below is that pass:

The first pass created the objects (`… created` for all nine); the output below is the second pass,
which is the one that applied this branch's files, so every line reads `configured`:

```
$ kubectl apply -f deploy/plain-yaml/00-rbac.yaml
serviceaccount/cmux-manager-web configured
role.rbac.authorization.k8s.io/cmux-manager-web configured
rolebinding.rbac.authorization.k8s.io/cmux-manager-web configured

$ kubectl apply -f deploy/plain-yaml/10-config.yaml
configmap/cmux-manager-web-config configured
configmap/freeidp-ca configured
secret/cmux-manager-web-auth configured

$ kubectl apply -f deploy/plain-yaml/20-service.yaml
service/cmux-manager-web configured
service/cmux-manager-web-metrics configured
certificate.cert-manager.io/cmux-manager-web-tls configured

$ kubectl apply -f deploy/plain-yaml/30-deployment.yaml
deployment.apps/cmux-manager-web configured

$ kubectl apply -f deploy/plain-yaml/40-monitoring.yaml
servicemonitor.monitoring.coreos.com/cmux-manager-web configured
prometheusrule.monitoring.coreos.com/cmux-manager-web configured
```

`40-monitoring.yaml` needed no gating: the Prometheus operator CRDs are already installed in this
cluster (the namespace's own stack runs on it), so the ServiceMonitor and PrometheusRule were
accepted as written and the brief's "gate it if the CRDs are missing" branch did not apply.

Nothing else in the namespace moved. `statefulset/cmux-dev` and `statefulset/orca-dev` were not
deleted, scaled, or restarted, and their Services were not touched; the only pods created beyond the
manifests were four throwaway probe pods (§4.2), all deleted afterwards. Post-deploy, the namespace
holds `cmux-dev-0`, `orca-dev-0`, and `cmux-manager-web-694496f9fc-dl7l7`.

## 4. Every manifest change, and why

### 4.1 `deploy/templates/30-deployment.yaml.tmpl` — the projected token's audience

The pod was in `CrashLoopBackOff` with `failed to list *v1.Pod: Unauthorized` on all seven informers.
§1.4 prescribes `audience: api` on the projected service-account token; k3s's kube-apiserver accepts
`https://kubernetes.default.svc.cluster.local` and `k3s`, so a token minted for `api` is correctly
signed and still refused. The pod never synced a cache, `/readyz` stayed false, and the crash read
like an RBAC bug from outside — but RBAC bugs answer 403 Forbidden and this was 401, which is
authentication. The fix is to omit `audience:` so the kubelet asks the serving API server for its own
audience, which is right on k3s and on upstream kube alike. Proven with a Go probe that replicated
`internal/kube/client.go`'s `rest.Config`: `LIST err: Unauthorized` with the `aud:["api"]` token,
`LIST ok` with a default-audience token.

### 4.2 `deploy/templates/20-service.yaml.tmpl` — `spec.loadBalancerIP`

The template rendered the address into the Certificate's SAN but not into the Service, so the address
was documentation rather than a request. MetalLB's auto-assign gave the Service `10.10.111.144`, and
`10.10.111.143` — the address §6.5 and `scripts/render-manifests.py` both name for this app — turned
out to belong to `svc/pgsi` in namespace `pgsi`. A render input that the Service does not ask for can
therefore disagree with what the cluster actually gave, which is exactly what happened on the first
pass. The template now renders `loadBalancerIP: "__LB_IP__"` from the same value the Certificate's
SAN uses, so the two cannot drift; k3s's MetalLB honours the field alongside its pool annotation.

### 4.3 `deploy/templates/40-monitoring.yaml.tmpl` — `route_group: "api"` → `"app"`

The alert rule grouped its recording rules under a `route_group` value the binary never emits;
`internal/auth` names its groups `open`, `metrics`, and `app` (observability.md §1.1). WP22 merged
the same one-token fix in the docs at `ec5666f`; the manifest still carried the old value, so the
rule recorded a series that would have been empty forever. Fixed in the template and the rendered
file. The live `/metrics` scrape now confirms all three values appear (§6.3).

### 4.4 `deploy/templates/10-config.yaml.tmpl` — `auth.mode: oidc` → `both`, plus `users.yaml`

Two problems, one file.

*The mode.* In `oidc` mode the gate consults only OIDC-issued cookies: `auth.SessionStore.Lookup`
calls `lookupKind(r, KindOIDC)`, which refuses a session whose subject carries `KindLocal`. So the
cookie `POST /api/v1/login/local` issues is rejected by the very mode `local_enabled: true` is meant
to back up — verified on the deployed pod, where the login answered 200 with a cookie and every
app-group route then answered 401 with that same cookie. `both` is the value `auth/mode.go` documents
for exactly this state ("once freeidp is up and the bootstrap users still exist"), and that is the
state here (§7.2). The comment on the line also used to list three of the five values `auth.ParseMode`
accepts; it now lists all five.

*The roster.* `auth.LoadSecretData` reads `users.yaml` in preference to the `admin-username` /
`admin-password` pair, and the pair's fallback builds exactly one user — so without `users.yaml`
"onboarding a friend" has no representation at all. The Secret now carries a two-entry roster: the
admin (role `admin`) and a `friend` account (role `member`), the latter created to exercise matrix
G4. Passwords are bcrypt hashes, so the file publishes nothing the `REPLACE-ME` placeholder did not
already.

### 4.5 `deploy/kaniko-job.yaml` (new) — the build Job the API accepts

`scripts/kaniko-build.sh` renders a Job with `subPath` under `volumes[].persistentVolumeClaim`,
where it is not a valid field (it belongs on the volumeMount), so `kubectl` answers
`strict decoding error: unknown field "spec.template.spec.volumes[1].persistentVolumeClaim.subPath"`
and the build never starts. `deploy/kaniko-job.yaml` is that same Job with the field in the place the
API accepts, plus two things the sibling build on this box taught: `--insecure`/`--insecure-pull`
(the registry at `10.10.111.134:5000` is plain HTTP, and `--skip-tls-verify` does not help), and a
4Gi memory limit (a three-stage Dockerfile OOM-kills at the 2Gi default). It also runs with
`--cache=false`, which is not a style choice: the registry volume was at capacity
(`Err:28`, `/dev/sda 39.3G/39.3G`) and a cache-enabled push writes a ~150 MB golang-stage layer to
the cache repo before pushing the ~35 MB image, so the cache costs four times the artifact and is
what runs the volume out. The script itself is not a WP25 file, so it is reported as a follow-up
rather than fixed.

## 5. The address and the certificate

```
service/cmux-manager-web           LoadBalancer  10.43.181.211  EXTERNAL-IP 10.10.111.144  80:31926/TCP,443:31506/TCP
service/cmux-manager-web-metrics   ClusterIP     10.43.81.240                              8080/TCP
certificate.cert-manager.io/cmux-manager-web-tls  Ready=True  → secret/cmux-manager-web-tls
```

MetalLB assigned `10.10.111.144` from `serv-net` and the Service now requests it explicitly (§4.2),
which answers the brief's "confirm MetalLB actually assigns one": yes, and the assignment survives a
re-apply now that the manifest asks for the address instead of only documenting it.

The certificate is issued by `ClusterIssuer/freeidp-selfsigned`, the cluster's only issuer
(`spec: {selfSigned: {}}`), with an ECDSA P-256 key and SANs
`cmux-manager-web.ade-sandbox.svc`, `cmux-manager-web.ade-sandbox.svc.cluster.local`,
`cmux-manager-web.ade-sandbox`, `IP Address:10.10.111.144`.

The trust story is worse than §7's "every browser will say so" implies. The leaf's `Issuer` and
`Subject` fields are **empty** — `openssl x509 -noout -subject -issuer` prints both blank — so the
leaf cannot be chained to `CN = freeidp lab CA`, which is the subject of both `deploy/freeidp-ca.pem`
and the `freeidp-selfsigned-ca` secret. `curl --cacert deploy/freeidp-ca.pem https://10.10.111.144/`
fails with `SSL certificate problem: self-signed certificate` (`verify=18`) and `-k` is required.
Every verification in this log uses `-k` and says so; a browser needs the cert-manager CA imported,
which is a different PEM from the one the repo ships.

## 6. What the deploy serves

### 6.1 The probes

Over the LB, with `-k`:

```
GET /healthz  HTTP/2 200  {"status":"ok"}   cache-control: no-store, etag: W/"a29ee2b15c494311"
GET /readyz   HTTP/2 200  {"status":"ok"}   x-cmxweb-request-id: req_…
```

`/readyz` returning 200 is the informer proof: the readiness gate is the first successful list, so a
200 means all seven informers synced against the API with the projected token (§4.1).

### 6.2 The routes

`auth.Default()` has 46 rows and `rawHandlers()` registers 50 patterns (the four extra are the
`/api/v1/healthz` / `/api/v1/readyz` aliases and the two `{name}` forms the mux grammar needs). Of
those, **29 have real handlers and 21 are `notImplemented` scaffolds**. The split, taken from the
source and then confirmed against the running pod:

Implemented: `/`, `/assets/`, `GET /healthz`, `GET /readyz`, `GET /api/v1/healthz`,
`GET /api/v1/readyz`, `GET /metrics`, `GET /api/openapi.yaml`, `GET /login`,
`GET /login/callback`, `POST /api/v1/login/local`, `GET /api/v1/me`, `GET /api/v1/version`,
`GET /api/v1/sessions`, `GET /api/v1/sessions/{id}`, `GET /api/v1/users`,
`GET /api/v1/users/{id}/tokens`, `POST /api/v1/users/{id}/tokens`,
`DELETE /api/v1/users/{id}/tokens/{tokenId}`, `GET /api/v1/config/env`,
`GET /api/v1/config/files`, `GET /api/v1/config/history`,
`GET /api/v1/config/history/{revId}/diff`, `GET /api/v1/audit`, `GET /api/v1/query`,
`GET /api/v1/query_range`, `POST /api/v1/sessions/{id}/leases`, `GET /api/v1/sessions/{id}/leases`,
`POST /api/v1/leases/{leaseId}`.

501 (`{"error":{"code":"not_implemented","message":"…: handler not implemented (M2 scaffold)"}`):
`GET /api/v1/sessions/{id}/config`, `/connect`, `/containers`, `/drift`, `/events`, `/keys`, `/logs`,
`/metrics`, `/stats`, `GET /api/v1/ws/exec`, `/ws/live`, `/ws/logs`,
`POST /api/v1/sessions/{id}/keys/host:regenerate`, `/restart`, `/rollout`, `/scale`,
`/secrets/{key}`, `PUT /api/v1/config/env/{key}`, `PUT /api/v1/config/files/{name}`,
`PUT /api/v1/sessions/{id}/keys/authorized`, `PUT /api/v1/users/{id}/role`.

Live, as the member session (§7.3) — status, content-type, first bytes:

```
GET /                                200 text/html  <!doctype html> <html lang="en" data-theme="dark">
GET /api/v1/version                  200 application/json {"version":"v0.1.0","commit":"140462acbde261ac6090e333e7c877386fff78f7"}
GET /api/v1/me                       200 application/json {"id":"friend","username":"friend","source":"local","sub":"friend","role":"member"}
GET /api/v1/sessions                 200 application/json {"items":[{"id":"cmux-dev-0","runtime":"cmux","state":"running","ready":true,…
GET /api/v1/sessions/cmux-dev-0      200 application/json {"id":"cmux-dev-0","runtime":"cmux","state":"running","ready":true,"readyContainers":1,…
GET /api/openapi.yaml                200 application/yaml  # cmux-manager-web — OpenAPI 3.1 wire contract. …
GET /api/v1/config/env               200 application/json {"configMap":"ade-agent-env","resourceVersion":"108291702","values":{"ANTHROPIC_BASE_URL":…
GET /api/v1/sessions/cmux-dev/stats  501 application/json {"error":{"code":"not_implemented","message":"GET /api/v1/sessions/cmux-dev/stats: handler not implemented (M2 scaffold)"}}
```

Two details the brief's route guesses got wrong. The namespace's sessions are **pods**, so the id is
`cmux-dev-0` and `orca-dev-0`, not `cmux-dev`: `GET /api/v1/sessions/cmux-dev` answers
`404 {"error":{"code":"not_found","message":"no session named \"cmux-dev\""}}`. And there is no
`/api/v1/machines` route at all — the brief names it, `auth.Default()` has no such row, and the mux's
`/` catch-all answers it with the SPA shell.

### 6.3 The metrics vocabulary

`GET /metrics` on the metrics ClusterIP (`10.43.81.240:8080`, reached with `--auth-metrics=none` from
the Deployment args) exports five of the 24 families observability.md §1.2 documents:

```
cmxweb_build_info{commit="140462acbde261ac6090e333e7c877386fff78f7",version="v0.1.0"} 1
cmxweb_cache_objects{resource="…"}            (the seven informer types)
cmxweb_http_requests_total{method,route_group,status_class}
cmxweb_http_request_duration_seconds{…}
cmxweb_auth_events_total{mode,result}
```

After the login traffic in §7, the three §1.1 groups all appear, which is what §4.3's fix was for:

```
cmxweb_http_requests_total{method="GET",route_group="app",status_class="2xx"} 13
cmxweb_http_requests_total{method="GET",route_group="app",status_class="4xx"} 4
cmxweb_http_requests_total{method="GET",route_group="app",status_class="5xx"} 1
cmxweb_http_requests_total{method="GET",route_group="metrics",status_class="2xx"} 4
cmxweb_http_requests_total{method="GET",route_group="open",status_class="2xx"} 17
cmxweb_http_requests_total{method="POST",route_group="open",status_class="2xx"} 2
cmxweb_http_requests_total{method="PUT",route_group="app",status_class="4xx"} 2

cmxweb_auth_events_total{mode="local",result="success"} 17
cmxweb_auth_events_total{mode="token",result="success"} 1
cmxweb_auth_events_total{mode="token",result="denied"}  1
```

The other 19 families belong to features that are still 501 scaffolds, so their absence is the route
table restated, not a metrics bug.

## 7. The dogfood: can anyone log in

### 7.1 freeidp is reachable and its discovery validates

```
$ curl --cacert deploy/freeidp-ca.pem https://10.10.111.140/.well-known/openid-configuration
http=200 tls=0        (ssl_verify_result 0 = the committed CA verifies the chain)
{"issuer":"https://10.10.111.140","authorization_endpoint":"https://10.10.111.140/authorize",
 "token_endpoint":"https://10.10.111.140/token","userinfo_endpoint":"https://10.10.111.140/userinfo",
 "jwks_uri":"https://10.10.111.140/.well-known/jwks.json", … }
```

The reported `issuer` is the IP form the config pins, so `auth.oidc.issuer` matches discovery — the
case the config comment warns about (validating the in-cluster hostname form fails every login) does
not apply here.

### 7.2 …but freeidp does not know this client

```
$ curl --cacert deploy/freeidp-ca.pem 'https://10.10.111.140/authorize?response_type=code&client_id=cmux-manager-web&redirect_uri=…&state=wp25test&code_challenge=…&code_challenge_method=S256'
HTTP/2 401  {"error":"invalid_client"}

$ curl --cacert deploy/freeidp-ca.pem -X POST https://10.10.111.140/token \
    -d 'grant_type=authorization_code&code=bogus&client_id=cmux-manager-web&client_secret=REPLACE-ME&…'
http=401  {"error":"invalid_client"}
```

`invalid_client` from both endpoints means the pair `cmux-manager-web` / `REPLACE-ME` is not a
registered client — the manifest's `oidc-client-secret` is still the §11.4 placeholder and freeidp has
never been given a real one for this app. So `GET /login` answers 302 to an `/authorize` that rejects
the browser at the door: **the OIDC login cannot complete for any identity, admin or friend, until the
real secret is seeded.** That is the answer to the brief's "is freeidp reachable and does its discovery
validate against the committed CA" (yes to both) and the reason the answer to "can a non-admin complete
OIDC login" is not yet.

### 7.3 The non-admin login, with evidence

Matrix G4 asks whether a non-admin identity can complete login. It has never been exercised in a
browser, and the browser path is currently blocked by §7.2, so the credential was exercised through
`POST /api/v1/login/local` — which `api.md` §2.4 says authorizes identically to a cookie session, and
which is the endpoint a non-browser client uses. The `friend` account is the one §4.4 added to the
roster (role `member`).

```
$ curl -c jar -X POST https://10.10.111.144/api/v1/login/local \
       -H 'content-type: application/json' --data '{"username":"friend","password":"…"}'
http=200  {"username":"friend","role":"member"}
set-cookie: cmxweb_session=…; Path=/; Max-Age=43200; HttpOnly; Secure; SameSite=Lax
```

With that cookie, the role gates behave exactly as §2.6 specifies:

| request | result |
|---|---|
| `GET /api/v1/version` | 200 `{"version":"v0.1.0","commit":"140462acbde261ac6090e333e7c877386fff78f7"}` |
| `GET /api/v1/me` | 200 `{"id":"friend","username":"friend","source":"local","sub":"friend","role":"member"}` |
| `GET /api/v1/sessions` | 200 — the real informer list (`cmux-dev-0`, `orca-dev-0`, the manager pod) |
| `GET /api/v1/sessions/cmux-dev-0` | 200 — detail with resources, `connect.ssh`, etag |
| `GET /api/v1/users` | **403** `{"error":{"code":"forbidden","message":"auth: role \"member\" is insufficient, \"admin\" required"}}` |
| `GET /api/v1/audit` | **403** same |
| `PUT /api/v1/config/env/FOUR` (no `X-Cmxweb`) | **403** `auth: missing X-Cmxweb header on a cookie-authenticated write` (§2.5's CSRF rule) |
| `PUT /api/v1/config/env/FOUR` with `X-Cmxweb: 1` | **403** role `member` insufficient, `admin` required |

The admin session behaves the same way one level up — `{"username":"admin","role":"admin"}` at login,
`GET /api/v1/users` then answers 200 with both users and `tokenCount` — and the bearer path was
checked alongside it, since the Secret now carries an `admin-token`:

```
GET /api/v1/me   Authorization: Bearer <admin-token>   → 200 {"id":"admin",…,"role":"admin","tokenCount":1}
GET /api/v1/me   Authorization: Bearer <a wrong token> → 401 {"error":{"code":"unauthenticated",…}}
```

So: **a non-admin identity does complete login and gets exactly the role its roster entry names** —
`member`, which reads everything and may mutate sessions but not config, users, or audit. What it does
*not* have is a browser path, and that is §7.2's missing client secret plus §4.4's mode fix, not a
missing role.

One caveat worth stating plainly: sessions live in memory (`SessionStore`, v1 has no store), so the
rollout that followed the config change logged out every session that existed before it. That is the
documented v1 behaviour, not a WP25 regression.

## 8. Verification commands and results

```
$ golangci-lint run ./...                     # direct, not `make lint-go` (its nested $(shell …) can exit 0 on a failed lint)
golangci-lint-exit=0                          # no findings

$ make render CMXW_IMAGE=10.10.111.134:5000/ade-sandbox/cmux-manager-web \
      CMXW_IMAGE_DIGEST=5ce4a51e290f2228a45fb25e8a630563ffc193e9bcb0ea3d33bf5d56875a4390 \
      CMXW_LB_IP=10.10.111.144
5 manifest(s); version=v0.1.0 lb_ip=10.10.111.144 image=…@sha256:5ce4a51e290f2228a45fb25e8a630563ffc193e9bcb0ea3d33bf5d56875a4390

$ make render-check CMXW_IMAGE=… CMXW_IMAGE_DIGEST=… CMXW_LB_IP=10.10.111.144
ok: deploy/plain-yaml matches the templates

$ kubectl -n ade-sandbox rollout status deployment/cmux-manager-web --timeout=240s
deployment "cmux-manager-web" successfully rolled out
```

`make render-check` passes **with the release inputs**. With the Makefile's own defaults it cannot:
line 65 pins `CMXW_LB_IP ?= 10.10.111.143`, and `render-check: render` re-renders before comparing, so
running it bare rewrites the tree to `.143` and then reports its own rewrite as a stale tree. Fixing
that is a one-line change in WP23's Makefile (§9).

## 9. Follow-ups (things WP25 found and did not do)

1. **Seed the real `oidc-client-secret` from freeidp** (register `cmux-manager-web` there). Until then
   no browser can log in through OIDC, and `auth.mode: both` is what keeps the deploy usable.
2. **`Makefile:65` `CMXW_LB_IP ?= 10.10.111.143`** — the address belongs to `svc/pgsi`; the default
   should be `10.10.111.144` (WP23's file).
   *Corrected 2026-12-22:* the default is now `10.10.111.144`, at `Makefile:86` — the `.143`
   this item named is gone from the file, so the item is closed and the line number moved.
3. **`docs/deployment.md` §1.4's `audience: api`** on the projected token is wrong for k3s and for
   upstream kube alike (WP22's file); §6.5's address and `render-manifests.py`'s `DEFAULT_LB_IP` name
   the same `.143` (WP22's file too).
4. **`scripts/kaniko-build.sh`** renders an invalid Job (`subPath` under the PVC); `deploy/kaniko-job.yaml`
   is the working copy and the script should be fixed to match, then this file deleted.
5. **The registry volume is at capacity** (`/dev/sda 39.3G/39.3G`, `Err:28`). Two `_uploads` directories
   from this build were removed; the registry needs GC and a capacity plan before the next push with
   `--cache`.
   *Corrected 2026-12-22:* measured on `local-registry-c9954585b-bfcx4` as
   `overlay 261168604 KB total, 115416872 used, 132829916 available, 46%` — the volume was
   grown since WP25 and `Err:28` no longer holds. `/var/lib/registry` is 40.5 GB, which is the
   figure the original `39.3G` measured; the capacity plan this item asked for turned out to be
   a filesystem resize rather than a GC pass.
6. **`make verify` port-forwards `svc/cmxweb`**, which no manifest in this repo creates; the Service is
   `cmux-manager-web` (WP23's target).
7. **No render input for `admin-token`**: the live Secret carries a minted bearer token
   (`sha256:7cde0a6fbe27fd81…`, value not in git) while the manifest keeps the documented empty string,
   so `kubectl apply` of the manifest alone would log the token out. A `CMXW_ADMIN_TOKEN` render input
   would close it.
8. **The cert-manager leaf has an empty Subject/Issuer** (§5), so nothing in the repo can verify it.
   Either ship the cert-manager CA alongside `deploy/freeidp-ca.pem` or document that the front-door
   certificate is unverifiable with the repo's material.

---

## 10. The 2026-12-26 dogfood roll — `d5f3f91`, and the four steps the runbook does not name

The cluster had been deliberately behind the tree since v0.1.6; the hold was
"until the milestone closes", and the milestone closed. Wave 41 merged, the register's
majors were fixed, and every gate was green, so the roll went.

**What shipped.** Built in-cluster by kaniko as Job `cmxweb-kaniko-d5f3f91` from
`d5f3f91` — `main` with PR 14 (the exec bridge's PTY TERM) included. Digest
`sha256:607007e3bc033ab133d9e6eb3d3b3d83dd7491fd3d49abf1f41c041f328a2b80`.
The running binary reports `v0.1.6-158-gd5f3f91 (d5f3f91f5c3fc185df1206e4065b06af186c6c4d)`,
`make verify` passes, and the front door answers `/healthz` 200, `/readyz` 200,
`/api/v1/version` 401 and `/` 401. The version label stays a `git describe` rather
than the bare tag because this is a dogfood roll, not a release; `Makefile:103` still
pins the v0.1.6 digest, which is what pinning it is for.

**Four things the runbook does not name, each of which cost a step.** All four are
filed — F127, F128, F129 — and the sequence is recorded here because the next roll
will hit them in the same order.

1. **A second kaniko build cannot reuse a Job name.** `KANIKO_JOB` is
   `cmxweb-kaniko-$(TAG)` and `TAG` defaults to `dev`, so rebuilding after a PR
   landed mid-flight was rejected: a Job's `spec.template` is immutable, and the
   differing `--build-arg` values make it differ. The error serialises the entire pod
   spec to report that one field, and never names the Job that is already there.
   **Workaround used:** `TAG=$(git rev-parse --short HEAD)`.
2. **`make render-check` reverted the render.** It depends on `render`, so running it
   without the same `CMXW_IMAGE`/`CMXW_IMAGE_DIGEST` re-renders with the *default*
   digest and silently overwrites the new one; the following commit then found nothing
   to stage. **Workaround used:** pass the same env vars to both targets.
3. **`render-check` compares against committed state**, so the order is render →
   commit → render-check, the opposite of what the names suggest. Running it before
   the commit fails with "deploy/plain-yaml is stale or untracked".
4. **`make deploy` cannot apply RBAC.** A `RoleBinding`'s `roleRef` is immutable, so
   the kustomize build piped into `apply` fails on it — and the target's own comment
   already says the command "had never succeeded". The Deployment landed anyway
   because `apply` works in order and RBAC comes last, which is luck rather than
   design. **Workaround used:** apply the five non-RBAC files individually.

The version half is subtler than it looks: `verify` compares the binary's
`git describe` against the manifest's `app.kubernetes.io/version`, and rendering
`CMXW_VERSION` as the *current* describe does not fix it, because the describe moves
every time you commit the render. The manifest has to carry the version the **binary**
reports, read back from the running pod.

### 10.1 Closed on `wp-deploy-gates`, 2026-12-26 — and one correction to the above

All four items are fixed. The closing paragraph above is also wrong in a way worth
correcting before the next roll reads it.

**The correction.** "The manifest has to carry the version the **binary** reports, read
back from the running pod" was the route this log recommended, and `007577f` took it: it
rendered `CMXW_VERSION` from the running binary and `verify` passed. It cost more than it
bought. `doc-copies-check` compares `docs/deployment.md`'s hand-maintained embedded
manifest copies against the rendered files, and those copies document v0.1.6 — the
release — so a `git describe` string in the manifests failed that gate on ten resources
(`007577f`'s message). Hand-editing the doc to a describe string is the wrong direction:
that file documents the release, and a describe that moves on every commit does not belong
in it. So `007577f` put the label back to `v0.1.6`, let the digest carry the dogfood
identity, and accepted that `verify` would fail. What it should have done in the same
breath is the other half — teach `verify` the *shape* of `git describe`. That is what
shipped here.

The rule now is that `vX.Y.Z-<commits>-g<sha>` satisfies a manifest reading `vX.Y.Z`.
Releases stay strict, because an exact match is still required; a dogfood roll verifies
clean without putting a moving string into a golden file. A `-dirty` build fails, and so
does any suffix that is not `<commits>-g<hex>` — including `v0.1.60-1-gabcdef0`, a longer
tag that merely starts with the manifest's string. The failure message states the rule
rather than leaving an operator to guess which of the two strings is wrong.

The four items, and where each landed:

1. **A second build cannot reuse a Job name.** `TAG ?= $(shell git describe --tags --always
   --dirty)` — the same string the binary is stamped with, not the entry's
   `git rev-parse --short HEAD` — so the default name moves with the tree and the common
   rebuild cannot collide. The describe form carries the release version as well as the
   commit, so the Job name answers "what built this" rather than only "when"; and
   `make sha-check` greps `scripts/*.sh` for `rev-parse --short`, so
   `scripts/kaniko-build.sh` derives its own default from `VERSION` instead of computing a
   second short SHA — one derivation, no gate to route around, and the Job name and the
   `--build-arg VERSION=` cannot disagree. The script additionally deletes a *finished* Job
   of the same name before submitting, for the deliberate re-run under one release tag, and
   refuses a *running* one, naming it: deleting a build in flight and then reporting success
   for it is the misreading this item recorded. `make -n push-local` resolves to
   `job/cmxweb-kaniko-v0.1.6-167-g05fcb76`.
2. **`render-check` reverted the render.** It now snapshots `deploy/plain-yaml` when that
   tree is dirty, and if the render *rewrote* anything it puts the snapshot back and fails
   naming the inputs it would have used. The false pass is not available any more; only
   content differences count, so an untracked stray reaches the committed-state check
   instead.
3. **The order is render → commit → render-check.** Now stated in `render-check`'s comment,
   in its failure message, in `make push-local`'s closing hint, and in
   `docs/deployment.md` §11.1 — not only here.
4. **`make deploy` cannot apply RBAC.** The piped kustomize form is gone. The target
   applies the six files one at a time in §10's order, waits for the Certificate before the
   workload, and prints which landed and which did not. It does not auto-migrate a drifted
   `roleRef`, and on this cluster that restraint is the difference between a deploy and a
   permissions outage: the live binding points at `Role/cmux-manager-web` while the
   manifest points at `ClusterRole/cmux-manager-web-namespaced` — a ClusterRole that does
   not exist in the cluster and that the credentials on the build host
   (`system:serviceaccount:ade-sandbox:cmux-dev`) cannot create. An auto-`replace` would
   have pointed the running app at nothing and exited 0.

Two facts about this cluster that the fixes surface rather than cause, recorded because the
next roll meets them:

- The cluster-scoped half of `00-rbac.yaml` (three ClusterRoles, two ClusterRoleBindings) is
  **absent** and cannot be applied with the build host's credentials, which the API rejects
  with "attempting to grant RBAC permissions not currently held". The
  `clusterrolebindings … not found` errors in item 4's quotation above are a cascade of
  that, not independent failures: a binding whose `roleRef` names a ClusterRole that was
  never created reports NotFound. So `make deploy` reports that one file failed and exits
  non-zero while the other five apply. That is the honest answer, and it is what the target
  now says out loud.
- `Makefile`'s `CMXW_IMAGE_DIGEST` default had been left on the v0.1.6 release digest after
  this roll moved `deploy/plain-yaml/30-deployment.yaml` past it, so a bare `make render`
  rewrote the Deployment back to the release image and `render-check` — and CI's
  `manifests` job, which runs it bare — was red on a tree whose other gates were green. The
  default now carries the rolled digest, `sha256:` prefix included, because the template
  substitutes `__IMAGE_DIGEST__` into a comment as well as the image ref and only the ref is
  normalized. The v0.1.6 release digest is not lost: it stays in `docs/plan.md`'s v0.1.6
  row, here, and on the `v0.1.6` tag. Note that plan.md's v0.1.6 row still says
  `Makefile:103` pins that digest; the sentence is now stale and was left alone.

### 10.2 The two-principal split — `wp-deploy-sa`, 2026-12-27 (F135)

§10.1 recorded the fact that forced this change: the cluster-scoped half of `00-rbac.yaml` is
absent, cannot be applied with the build host's credentials, and therefore `make deploy` exits
non-zero on *every* roll — including a roll where the workload converged perfectly. That makes its
exit code useless as a script or CI signal, which is not what a deploy gate should cost.

The fix is a split, not a `|| true`. **One identity cannot do both halves of this deploy**, so
the targets now say which half each one owns:

- **`make deploy` — the workload half.** Applies the five workload files
  (`10-config`, `20-service`, `30-deployment`, `40-monitoring`, `50-store`) one at a time in §10's
  order, keeps the Certificate wait and the per-file summary, and its exit code now means exactly
  one thing: **the workload converged**. Zero on convergence; non-zero on any workload failure,
  including the Certificate wait. It skips `00-rbac.yaml` entirely — not even its
  namespace-scoped ServiceAccount, because a partial file would leave a half-changed principal set
  behind — and instead *probes* whether the cluster-scoped documents exist and prints a WARNING
  naming them and `make deploy-rbac` on **every** run until they do. The warning does not change
  the exit code: the gap stays loud by being printed, not by being folded into a number.
  `DEPLOY_RBAC_REQUIRED=1` (a context that holds cluster-admin) turns the warning into a failure.
- **`make deploy-rbac` — the RBAC half, the operator's step.** Applies `00-rbac.yaml` whole, in
  one `kubectl apply`, and exits non-zero if it fails. Run as the cluster-admin operator, never
  from this environment; `DEPLOY_DRY_RUN=1` still proves the identity, because a server-side
  dry-run of a ClusterRole create is itself an authorization check.

Re-verified on this cluster 2026-12-27, all against the live API:

| run | result |
|---|---|
| `make deploy DEPLOY_DRY_RUN=1` | five files apply, the Certificate wait reports `condition met`, the WARNING block names the five absent cluster-scoped documents, exit **0** |
| `make deploy DEPLOY_DRY_RUN=1 DEPLOY_RBAC_REQUIRED=1` | same, then `FAIL: DEPLOY_RBAC_REQUIRED=1 but the cluster-scoped RBAC documents are absent`, exit **1** |
| `make deploy` with a deliberately broken extra manifest (`99-failproof.yaml`, malformed YAML, deleted after) | `FAIL: … did not apply (kubectl exit 1)`, exit **1** — the exit code fails when something genuinely fails |
| `make deploy` (real, no dry-run) | five files, all `unchanged` except the auth Secret (`configured` rather than `unchanged` on every observed apply — F135's residual 2, a wart this change did not touch), exit **0**, pod untouched (`Running 0 restarts`, 6h53m of uptime) |
| `make deploy-rbac DEPLOY_DRY_RUN=1` | the identity line prints `system:serviceaccount:ade-sandbox:cmux-dev`, every ClusterRole rejected with "attempting to grant RBAC permissions not currently held", the drifted `RoleBinding` named with `field is immutable`, exit **1** |

The `clusterrolebindings … not found` cascade F128 residual 1 describes is reproduced verbatim in
the `deploy-rbac` output above — it is a property of the file and the cluster, not of the target,
and it now surfaces only in the target whose job is that file.

Two robustness fixes inside the loop, both found while proving the exit code: the per-file branch
now captures kubectl's status explicitly (`rc=0; if kubectl apply …; then rc=0; else rc=$?; fi`)
and prints it in the FAIL line, so the named file and its code are both in the report; and the
loop sets `shopt -s nullglob`, so an empty `deploy/plain-yaml/` fails loudly at the pre-check
instead of handing the literal glob to kubectl as if it were a filename. The `99-failproof` proof
above is what checks the first: the file is named, its exit code is named, and the target exits 1.

What did not change: `make verify`, `make render-check`, `make lint` (all re-run green on this
tree), `push-local`'s runbook order (it now prints the RBAC split on its closing line), and the
per-file apply shape F128 bought — the files are still applied individually, in order, with the
Certificate wait between them.

**One pre-existing gate failure fixed along the way, and it is worth naming because it is F129
trap 1 a second time.** The bbc497d roll (2026-12-27, digest `012dfa2d…`) moved
`deploy/plain-yaml/30-deployment.yaml` past the `CMXW_IMAGE_DIGEST` default — `607007e3…`, the
2026-12-26 roll's — without updating the default, so a bare `make render-check` re-rendered the
Deployment back to the old image and `doc-copies-check` (via `make lint`) failed on
`docs/deployment.md`'s §6.4 copy still carrying `607007e3…`. Both were red on `bbc497d` itself,
before this branch touched anything. The fix: the default moves to the committed digest
(`sha256:012dfa2d…`, prefix included — the template substitutes it into a comment as well, so
the spelling is load-bearing), and the doc copy moves with it. The rule the Makefile already
states — *the default is whatever makes a bare `make render` reproduce the committed manifests* —
is the same rule; the roll simply did not execute it. A roll that moves the digest must move the
default in the same commit.

### 10.3 The 2026-12-27 security roll — `5e38118`'s tree, `85f5d84f…`

The roll that carried the 2026-12-27 security review's fixes. The cluster had been running
`v0.1.6-196-gbb33023` at `012dfa2d…` for seven and a half hours while a **critical** cross-tenant hole
was in the tree: `sessionScope` appeared zero times in `internal/api/ws.go` and `internal/api/exechub.go`,
so `GET /api/v1/ws/exec?session=<pod-in-another-namespace>` upgraded to 101 and attached the caller to
`pods/exec` with `tty=true` — a root shell in another tenant's machine, from a `RoleMember` credential.
F137 is that finding; F138 is the YAML injection through the machine bundle's `image`; F139 is
`/terminals` leaking the fleet index and letting any member delete any member's terminal.

**What gated the roll, and why the tree was not rolled first.** Each of the three fix branches was
verified *independently of its own report* before merging, which is the standing rule after this
register's history of "the diff trades one broken behaviour for another wearing the same diff":

- **F137** — mutating the scope branch to `false && !scope[...]` failed both `TestWSExecScopeRuling`
  and `TestWSLogsScopeRuling` with `the cross-namespace dial upgraded (101)`, the build still green,
  so the failure is a test result and not a broken build. Merged `149372f`.
- **F138** — three mutations, each grep-confirmed. Merged `e1b77ae`.
- **F139** — `if scope[row.Namespace]` → `if true` failed
  `TestTerminalsListMemberSeesOnlyGrantedNamespaces`, naming the leak. Merged `e175ff3`.

The combined tree then passed the whole gate set: `go build`, `go vet`, `go test ./... -count=1`
(12 packages), `go test ./internal/api -count=20 -race` (338s, exit 0 — F130's flake still fixed),
`make -s lint`, `make verify`, and `make e2e` at **72 passed**, the baseline. Only then was the image
built.

**The digest default moved in the same commit as the manifests**, which is §10.2's rule executed
rather than restated: `CMXW_IMAGE_DIGEST` and `docs/deployment.md`'s two embedded copies moved to
`85f5d84f…` alongside `30-deployment.yaml`, so a bare `make render-check` is green on the committed
tree. The previous roll left that red for four commits.

**What this roll does not do.** It does not close the RBAC half. `00-rbac.yaml`'s cluster-scoped
documents are still absent from the cluster and still need `make deploy-rbac` under cluster-admin,
which this environment's inherited `system:serviceaccount:ade-sandbox:cmux-dev` principal cannot
supply — and the reason is sharper than "needs cluster-admin", recorded at F141.

### 10.4 Detection instead of assertion — `wp-deploy-detect`, 2026-12-27 (F141, F142)

§10.2's split works here, and it works by hardcoding. `00-rbac.yaml` was skipped by a filename
comparison — `[ "$f" = "deploy/plain-yaml/00-rbac.yaml" ]` — and the target's own comment asserted
that this identity can never apply it. Both are facts about *this cluster's credentials*, encoded as
if they were facts about the target. On the operator's laptop, or on a context that genuinely holds
cluster-admin, `make deploy` would still skip the file and still print "run `make deploy-rbac`".

The ask that produced this section: *make deploy should detect and behave appropriately, like the
kaniko build does.* `scripts/kaniko-build.sh` already solves the analogous problem — it detects its
runtime and builds accordingly, and `.dockerignore` excludes cluster-side input because manifests are
applied with kubectl and never baked into the image. The deploy target now does the same for
itself.

**The obvious detection primitive gives a confident wrong answer, and it is worth recording before
anything else.** The natural way to ask "can this identity apply this?" is
`kubectl auth can-i`. Measured on this cluster, 2026-12-27, as
`system:serviceaccount:ade-sandbox:cmux-dev`:

```console
$ kubectl auth can-i create clusterroles.rbac.authorization.k8s.io
Warning: resource 'clusterroles' is not namespace scoped in group 'rbac.authorization.k8s.io'

yes
```

`kubectl auth can-i --list` agrees: `clusterroles` and `clusterrolebindings` with
`get list watch create update patch`. Object-level `create` really is allowed, so a `can-i`-based
detection would conclude "this identity can apply the RBAC", proceed, and fail. The authoritative
answer is a server dry-run of the actual document:

```console
$ kubectl apply --dry-run=server -f deploy/plain-yaml/00-rbac.yaml
serviceaccount/cmux-manager-web unchanged (server dry run)
Error from server (Forbidden): error when creating "deploy/plain-yaml/00-rbac.yaml": clusterroles.rbac.authorization.k8s.io "cmux-manager-web-namespaced" is forbidden: user "system:serviceaccount:ade-sandbox:cmux-dev" (groups=[...]) is attempting to grant RBAC permissions not currently held:
{APIGroups:[""], Resources:["configmaps"], Verbs:["get" "list" "watch"]}
{APIGroups:[""], Resources:["events"], Verbs:["get" "list" "watch"]}
{APIGroups:[""], Resources:["persistentvolumeclaims"], Verbs:["get" "list" "watch"]}
{APIGroups:[""], Resources:["pods"], Verbs:["get" "list" "watch" "delete"]}
{APIGroups:[""], Resources:["pods/exec"], Verbs:["create"]}
…
```

Same identity, two answers, one of them wrong. What rejects the document is the API's
**privilege-escalation check on its contents** — a role may not grant permissions the caller does
not itself hold — and `can-i` and `--list` both answer from object-level rules only, so neither can
see it. A server dry-run *is* the real authorization decision, because it is the real
authorization request. This is the repo's recurring "text-only guarantee" defect class wearing a
new hat: the primitive everyone reaches for returns an authoritative-looking answer about a
different question.

**What was built.** The recipe's ~90 lines of inline shell moved to `scripts/deploy.sh`, graded by
`scripts/test_deploy.sh` against a stub `kubectl` on PATH — `make deploy-test`, joined to the lint
umbrella and `.PHONY` the way `shell-test:` and `scripts-test:` are. The move is not cosmetic: the
detection has two directions, and this box's identity can never reach the "allowed" one against a
real cluster, so a detection tested only against the live cluster is a detection whose other half
has never executed. That is F78's "a check nobody runs", and F96's untested `go test ./...`, one
package over.

Inside the script, per document:

| The dry-run says | Behaviour |
|---|---|
| success | apply it for real — a cluster-admin context gets the whole deploy, `00-rbac.yaml` included, from one target |
| `Forbidden` / 403 | exclude it and print the API's own message, whose permission lines are what the operator has to change |
| anything else | a real failure, exit non-zero |

There is no skip list. The filename comparison is gone, and with it the assertion. A future manifest
this identity cannot apply is excluded by the same rule rather than needing a second hardcoded
case — which `test_deploy.sh` grades with a canary workload file, not just with the RBAC one. The
dry-run is per *file* and not per object, deliberately: §10.2's whole-file rule stands (a partial
`00-rbac.yaml` leaves a half-changed principal set behind), so the file is the unit of both
detection and application, and what is per-document is the answer — kubectl's error names the
object it refused, and that is what gets printed.

`DEPLOY_RBAC_REQUIRED` was reconciled rather than deleted. Detection answers *capability*; the flag
keeps the *policy* half, which is not the authorizer's to know — "this deploy is expected to leave
the RBAC half converged". Set, an excluded document fails the run; unset, it is reported and the
exit code stays about the workload (F135). F135's measured combination — the flag set under a
namespace-scoped identity — still exits 1, and the suite grades that case by name so it cannot
drift. The one behaviour that changes is stated in the script and the docs: under `DEPLOY_DRY_RUN=1`
the post-state probe reports but does not grade, because nothing was written and grading the
cluster's prior state would grade a claim the target never made.

The drifted-`roleRef` rule (F128 residual 2) survives, and is graded: `field is immutable` is
classified as a real failure and exits non-zero, so a cluster needing a human migration says so
instead of quietly excluding itself out of the problem. No world in the suite reaches
`kubectl replace`.

Verified on this box and against the stub, 2026-12-27:

| check | result |
|---|---|
| `DEPLOY_DRY_RUN=1 make deploy` (live cluster) | exit **0**; five workload files detected clean and applied (dry), `00-rbac.yaml` **excluded by detection** with the Forbidden message and its permission lines printed, the WARNING block and both notes intact — the same contract F135 bought, now decided by the API |
| stub: detection says yes for every document | `00-rbac.yaml` applied **for real**, all seven fixture files, exit **0** |
| stub: detection returns Forbidden for `00-rbac.yaml` | excluded, the other six applied, the API's `{APIGroups: … Verbs: …}` lines in the output, exit **0** |
| stub: the same, with `DEPLOY_RBAC_REQUIRED=1` | exit **1**, `FAIL: DEPLOY_RBAC_REQUIRED=1 …` |
| stub: detection fails with `field is immutable` | exit **1**, listed under `failed:` and **not** under `excluded:` |
| stub: a canary workload file is denied | that file excluded, the other six including `00-rbac.yaml` applied, exit **0** |
| stub: the real apply fails on a validation error | exit **1**, listed under `failed:`, no `ok:` line printed |
| stub: `DEPLOY_DRY_RUN=1` | seven detections, **zero** real applies, exit **0** |
| `bash scripts/test_deploy.sh` | 19 passed, 0 failed |
| mutation: detection forced to "always allowed" (the `can-i` world) | 4 cases fail |
| mutation: the `Forbidden` classification inverted | 5 cases fail |
| mutation: every detection failure excluded | 1 case fails — the immutable-`roleRef` one, exactly the case that owns it |
| mutation: the old filename skip reinstated | 6 cases fail, including "detection yes → RBAC applied" |
| mutation: a `$1`-only stub (`DEPLOY_STUB_OVERRIDE`) | 10 cases fail, including the Certificate wait one — the harness cannot pass on a stub that answers nothing |

`make deploy-rbac` is deliberately unchanged and not detection-driven: its job is to *be* the
principal and fail loudly when the identity cannot, and a target that quietly excludes its own
reason for existing would prove nothing.

Two things this section's own verification turned up, both recorded because both are instances of a
rule the repo already states and both cost a step to notice.

**F129 trap 1, a third time, from a stale brief rather than a stale tree.** This branch's task note
said to run `make render-check` with `CMXW_IMAGE_DIGEST=sha256:012dfa2d…` — the digest the previous
roll pinned. `main` had moved to `85f5d84f…` in the meantime (§10.3), so passing the brief's value
re-rendered `30-deployment.yaml` *backwards* and the target failed with `deploy/plain-yaml is stale
or untracked`, leaving the manifest dirty and `doc-copies-check` red on the next `make lint` —
because the doc's §6.4 copy still carried `85f5d84f…` while the working manifest had just been
rewritten to `012dfa2d…`. The guard worked exactly as designed; the inputs were stale. `git checkout
-- deploy/plain-yaml/30-deployment.yaml` restored it and both targets went green. The rule is
§10.2's and §10.3's: **pass the values the committed tree carries, or none at all** — here the bare
`make render-check` is the right invocation, and it is green.

**The kubectl error must name the file the way an operator would type it.** The script's first pass
passed an absolute `DEPLOY_DIR`, so the Forbidden line read `error when creating
"/home/cmux/workspace/git/…/deploy/plain-yaml/00-rbac.yaml"` — greppable, but not a path anyone can
copy into a re-apply, and not what §10 has always printed. The Makefile now passes
`DEPLOY_DIR=deploy/plain-yaml`, so the line reads
`error when creating "deploy/plain-yaml/00-rbac.yaml"` again. F128's first complaint about the piped
form was that kubectl named `STDIN`; this is the same contract from the other side, and it is the
kind of regression a summary line would not have shown.
**One stale guarantee this change created, caught on review and pinned.** `push-local`'s closing
hint ended *"a workload-only deploy exits 0; `00-rbac.yaml` is never applied here"*. That was true
the day it was written and false the day detection landed: a context whose dry-run succeeds **does**
get `00-rbac.yaml` applied for real, which is the whole point of the redesign and case 2 of the
suite. It is the same defect class as a spec row claiming a scope ruling the hub never had, or a
digest pin claiming to reproduce files it did not — a guarantee in prose that nothing enforces, and
that the next reader trusts. Two more instances of the same framing went with it: `scripts/deploy.sh`'s
header called itself "the WORKLOAD half", and §10's opening called `make deploy` "the workload half
of this sequence". All three now state what is true: the workload half always applies, exit 0 means
workload converged, and whether the RBAC file lands depends on what the authorizer says for the
identity in use.

The phrase is pinned by suite case 19 — a **text** gate, labelled as one, grading nothing about
behaviour and claiming no more than that. Its first version was itself the "red on a clean tree"
failure this suite exists to catch in others: it grepped `scripts/` for the phrase and matched its
own assertion, so it failed on an unmutated tree. It now excludes the harness, with the reason
written next to the exclusion, and it was verified by re-planting the claim in a copy of the tree —
`18 passed, 1 failed`, the one failure being the pin.

### 10.5 The 2026-12-27 hint-fix roll — `wp-roll-fix`, digest `1b4ec2cc…`

A roll whose only functional change is two semicolons, and whose real subject is why nothing caught
them.

**The defect.** `wp-deploy-detect`'s rewrite of `push-local`'s closing hint (this log's §10.4,
commit `cb16cdc`, merged `3abf143`) turned the hint's last step into a four-`echo` continuation and
left the second and third of those `echo`s ending in a bare `\` instead of `; \`. A Makefile
continuation is **line-folding**, not a statement boundary, so the shell folded those two into the
`echo` above them and `echo` became an *argument* of it. What an operator read at the end of a
build was:

```
  make deploy && make verify   (exit 0 = workload converged)
                                whether 00-rbac.yaml also lands depends on what the echo                                 authorizer says for the identity in use; where this echo                                 identity is refused, 'make deploy-rbac' is the step
```

Two literal `echo` tokens and runs of stray whitespace, in the one place the runbook (§11.1's
short route) tells the operator to read for the next three commands. Cosmetic in content, wrong in
the place an operator trusts: the hint is the interface between "the build finished" and "here is
what to run next", and it had stopped being readable.

**Why no gate saw it, which is the finding.** `scripts/test_deploy.sh` (19 cases) and
`scripts/test_kaniko_build.sh` (15 cases) both stub `kubectl` *around `scripts/*.sh`*. Neither
ever executed a Makefile recipe, and the hint is Makefile-internal `echo` prose, so both suites
were green on the broken tree — as was `make -s lint`. §10.4's own case 19 is a **source-text**
gate — the one that pins F142's stale RBAC guarantee across `Makefile`/`scripts`/`docs`, and that
this entry deliberately does not quote verbatim, because quoting it trips the pin — and it was green
too: the text it graded was fine, the *output* was not. The irony is worth stating
plainly — §10.4 fixed a stale guarantee in that hint and, in the same rewrite, shipped a hint that
printed garbage.

**What was done, and why the gate grades output and not source.**

| change | what |
|---|---|
| `Makefile` | the two missing `;`, and a paragraph in `push-local`'s docblock stating the rule: **every continuing line of a recipe ends `;`, not `\`** |
| `scripts/test_push_local_hint.sh` (new) | runs the **real** `make push-local` against a stub `kubectl` on PATH and grades the captured stdout |
| `Makefile` `push-local-test:` | joins the `lint` umbrella and `.PHONY` the way `scripts-test:`, `shell-test:` and `deploy-test:` are — fail, not warn |

The suite exercises the whole target, not a copy of its echo lines: `push-local` depends on
`kaniko-job`, which runs `scripts/kaniko-build.sh`, so PATH carries a stub `kubectl` that answers
every call both make — `get pod` (the F77 node derivation), `get job/…` (NotFound, so no delete
path), `apply -f -` (the Job YAML is captured off stdin), `wait` (success), `logs` (a kaniko push
line carrying a fixed digest). `VERSION`/`TAG`/`COMMIT`/`NODE`/`CMXW_IMAGE` are pinned on the make
command line, so the expected output can be written out literally. Nothing touches a cluster, a
network, or git.

Assertions: the target exits 0; the Job reached `apply` and carries the pinned `nodeName` (so the
suite cannot "pass" on a make that never ran the recipe — the stub-that-answers-nothing failure the
other two suites document); the digest is printed on its own line; **the hint is eight separate
lines, byte for byte, in order**; and no line of the output contains a standalone `echo` token.

**Why not a source-text gate.** A grep for `echo "…" \` lines missing their `;` is the weaker
version of this check, and this repo has already paid for knowing it: §10.4's case 19 is exactly
that shape and was green throughout. Two reasons. First, the defect is not in the text but in what
the text *evaluates to* — `echo "a" \` and `echo "a"; \` are one character apart in source and a
whole folded line apart in output, so a source gate has to reimplement make's continuation rules to
say anything, and then it is a second, weaker implementation of the thing being graded. Second, a
source gate is satisfied by the fix and by nothing else: it cannot tell whether the recipe still
runs, still parses the digest, or still reaches the hint at all. The precedent for grading the
artefact rather than its generator's source is `coverage-check`'s docblock — a *wrong generator*
produces a stale-but-self-consistent artefact that passes a diff forever, which is why the
generator's own suite runs first. Same lesson in its deploy-target form.

Verified 2026-12-27, mutations grep-confirmed **on the copy** before each run — a `sed` that
silently failed to match reads identically to a surviving mutation, and this session lost one that
way:

| check | result |
|---|---|
| `bash scripts/test_push_local_hint.sh` (fixed tree) | 6 passed, 0 failed |
| mutation M1 — the original two bare `\` endings restored (anchor asserted unique, `count == 1`) | 4 passed, **2 failed**: the eight-line diff, and the `echo` token on output line 9 |
| mutation M2 — the `;` removed from the hint's *first* line instead | 4 passed, **2 failed** — the same two cases, which is why all eight lines are asserted and not only the tail three |
| mutation M3 — the stub replaced with the historical `$1`-only shape (`PUSHLOCAL_STUB_OVERRIDE`) | 2 passed, **4 failed**; the harness is not exempt from the rule either |
| `make render-check` (bare, post-commit) | `ok: deploy/plain-yaml matches the templates` |
| `make doc-copies-check` | green — `docs/deployment.md`'s two copies moved with the manifest |

**The roll itself.** Image built from `af8f80d`'s tree plus this branch, digest
`sha256:1b4ec2cca6e51df2d7ad57884ac2c340dfbcc9bd5701df4c73a5af0e4c7931ca`. `CMXW_IMAGE_DIGEST`'s
default, `docs/deployment.md`'s two embedded copies, and the rendered
`deploy/plain-yaml/30-deployment.yaml` moved **in the same commit** — §10.2's rule, §10.3's
execution of it, and the rule the `bbc497d` roll broke for four commits. The `sha256:` prefix is
kept: the template substitutes the digest into a *comment* slot as well as the image ref, so the
spelling is load-bearing. Rendered by `make render`, not by hand, and `render-check` runs after the
commit because it grades against `HEAD` — F129 trap 1, which §10.4 records being hit a third time
from a stale brief. This time the invocation was the bare one, which is only correct because the
default carries this roll's digest.

**What this section does not do.** It does not deploy. Steps 2–4 of §11.1 (`render-check`,
`make deploy`, `make verify`) against `ade-sandbox` are the operator's next step; the RBAC half is
still §10.2's split, still pending `make deploy-rbac` under cluster-admin (F141).
