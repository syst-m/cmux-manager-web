# API reference

Status: **draft for review** · Owner: cmux-manager-web · Last updated: 2026-12-17

The contract the SPA is built against. Every rule is stated twice: once as the rule, once as the
reason — the endpoints are constrained by things the HTTP surface hides, so the reasoning is the
review surface. Stack: [architecture](architecture.md) · informers: [data-flow](data-flow.md) ·
UI gating: [ux](ux.md) — none restated here. **`verified`** = observed on the cluster;
**`assumed`** = proposed here, confirm at review.

---

## 1. Conventions

### 1.1 Base path, JSON, versioning

- All JSON endpoints live under `/api/v1`; WebSocket streams under `/api/v1/ws/*` (§13), covered
  by the same spec. Bodies are JSON; file payloads are base64 inside a JSON envelope — one
  content type, one error envelope.
- The OpenAPI spec lives in `api/`, embedded via `api/embed.go`. **The spec is the source of
  truth**: the CI gate **`openapi-check`** regenerates the SPA client from it and fails on
  drift, so a handler and the spec cannot disagree at merge time. Handlers: `internal/api`,
  DTOs: `internal/api/dto`.
- **Request body cap:** a request body is read to at most **1 MiB**. The spec previously stated no
  cap, which left the shape of the failure to the handler: an unbounded read on a `PUT` body turns a
  1 GB request into a 1 GB allocation on a single-replica pod. Over the cap the body is not
  decodable, so the endpoint answers 400 `invalid_request` (§1.3) rather than consuming the body.
- **Versioning:** additive within v1 (new optional fields, endpoints, enum values); removal or
  semantic change requires `/api/v2` as a new prefix, never a header.

### 1.2 Time format

All timestamps are **RFC 3339, UTC** (`2026-12-17T09:00:00Z`), including WebSocket frames.
Durations are Go duration strings (`"12h"`). Resource quantities are Kubernetes quantity strings
(`"4"`, `"500m"`, `"16Gi"`) compared with Kubernetes quantity semantics — the drift view (§4.5)
compares `"500m"` against `"4"`, and float math gets that wrong.

### 1.3 The error envelope

One shape everywhere:

```json
{"error": {"code": "session_not_found",
           "message": "no session named \"orca-dev-9\" in namespace ade-sandbox",
           "requestId": "req_01JH2Z7C",
           "details": {"sessionId": "orca-dev-9", "known": ["cmux-dev-0", "orca-dev-0"]}}}
```

`code` is stable and machine-readable (the SPA switches on it, never on `message`); `message`
is human prose; `requestId` correlates with the audit log (§10) and app logs. `details` is
per-code and **redacted server-side** — an error echoing a rejected PUT body must echo the
fingerprint, not the value (§12.3).

| code | HTTP | Meaning |
|---|---|---|
| `invalid_request` | 400 | Malformed, empty, or oversized body, or a bad query parameter (§1.1's cap, §2.2's callback) |
| `unauthenticated` | 401 | No/invalid credentials (§2.6) |
| `forbidden` | 403 | Authenticated, insufficient role |
| `not_found` / `session_not_found` | 404 | Unknown resource |
| `validation_failed` | 422 | `details.issues[]` lists per-field errors |
| `conflict` | 409 | `If-Match` failed, or `Idempotency-Key` reused with a different body |
| `rate_limited` | 429 | §14 |
| `dry_run_required` | 428 | Mutating call refused without explicit confirmation |
| `metrics_unavailable` | 503 | Proxy itself broken — only `/api/v1/query*` (§11.3) |
| `internal` | 500 | Catch-all — see the message rule below |
| `not_implemented` | 501 | Declared route with no handler body yet (the M2 scaffold marker) |

`invalid_request` and `not_implemented` were missing from this table until WP31 while the handlers
emitted both — `invalid_request` being by count the most-emitted code in `internal/api`. The 501
code was a known gap: `internal/api/response.go` flagged that "the spec has no concept of an
unimplemented endpoint, because the spec describes the finished product" and recorded the omission
rather than dressing the stub up as `internal`. It is recorded here now.

The 404 row carries two spellings and the handlers use one of them. Every 404 the code writes —
including an unknown session — goes through the shared `notFound` helper and emits `not_found`;
`session_not_found` appears in the spec's per-path 404 descriptions and nowhere in the Go source.
Which of the two is intended is unresolved and filed as a follow-up rather than guessed here: the
spec's session paths say `session_not_found`, the code says `not_found`, and this row has always
listed both, so narrowing it to either one is a decision the next wave should make once and then
apply to all ten session-path descriptions at once.

**The 500 message is fixed.** A 500's `message` is the string `"internal error"`, full stop, and the
underlying error is written to the server log under the `requestId` this body already quotes. It used
to pass any error's text through verbatim, so a kube cache miss naming informer paths or a collector
failure naming the upstream Prometheus URL handed a read-only caller the server's internal topology —
a class of failure the caller cannot act on, from a caller that may not be allowed to know it. The
auth classes (401/403/404) still pass their text through, because those are the messages a caller can
do something with ("token expired", "no such session").

#### 1.3.1 The `X-Cmxweb-Request-Id` response header

The `requestId` above is not only in the error body. The router mints one per request, before routing
is decided, and echoes it as the **`X-Cmxweb-Request-Id`** response header on every response it
writes — 200, 302, 304, 401, 500 — so a call that *succeeded* is correlatable with the audit log and
the app log too, which the body-only spelling could not do. The spec declares it once, as
`components.headers.RequestID`.

- **Minted shape:** `req_` plus 8 hex characters (`req_01JH2Z7C`). It is an id, not a token — nothing
  authorises with it.
- **A client may supply its own**, and have it echoed, so a script can correlate its own call. That is
  honoured only when the value is **at most 64 bytes** and is a valid HTTP header field value
  (RFC 9110's field-value grammar). 64 bytes admits any UUID or hex form with room to spare.
- **Anything else is replaced, not echoed.** A longer value, or one carrying CR/LF or any octet a
  header field cannot hold, is discarded and a fresh id minted. Echoing a client-supplied value
  verbatim let any caller put arbitrary content — response splitting via CR/LF on a lax server,
  megabyte-long values — into a response header that the client's own next request could bounce back.
  The rule makes the echo path symmetric: what comes back out is always a well-formed request id.

### 1.4 Pagination

Cursor-based, never offset: the session list changes under the cursor as pods restart, and
offset paging over a live list skips and repeats rows. `limit` defaults 50, max 200; responses
carry `nextCursor` (null when exhausted) and `totalCount`. Pagination is the fallback path —
the SPA's primary copy comes from the WS stream (§13.1) and never polls.

### 1.5 ETag and `If-None-Match`

Cacheable GETs return a weak `ETag` — a content-derived validator. The shared response writer
hashes the bytes it is about to send (`api.weakETag`); object-scoped reads may instead carry the
resource's own version (`kube.Client.ETag`, which prefixes the informer generation to the
`resourceVersion`). The informer generation is not part of the shared writer's formula: it is
undefined for the bodies no informer owns — the SPA shell, the embedded OpenAPI document,
`/version` — and a counter that moves on any cluster delta would re-validate bodies whose bytes
never changed. `If-None-Match` with a match yields a bare **304**. A response the writer sends in
full carries `Cache-Control: no-store` — the value is live, so only the ETag caches; this is what
`internal/api`'s `writeBody` emits on every 200 it writes. Writes take `If-Match` as
optimistic concurrency: a config write racing `ade-sandbox-deploy` fails 409 instead of clobbering.
ETags over Secret-bearing resources use the **redacted projection** (§12.3) — an ETag must not
become a per-value oracle.

### 1.6 `?watch=true`

Read endpoints accept `?watch=true`, holding the response open and re-emitting on informer
delta (max 2s debounce, matching the WS stream). It exists for scripts that have `curl` and no
WebSocket client. The SPA never uses it.

### 1.7 Idempotency and `dryRun`

Mutating calls accept an **`Idempotency-Key`** header: the same key with the same body replays
the original result (stored 24h); the same key with a different body is 409 — the UI's confirm
dialog can be double-clicked on a flaky phone link. They also accept **`?dryRun=true`**: RBAC
checks, validation, and diff are performed, then the response says what *would* change:

```json
{"dryRun": true, "action": "session.scale", "sessionId": "cmux-dev-0",
 "before": {"replicas": 1}, "after": {"replicas": 0},
 "sideEffects": ["pod deletion", "PVC retained", "~/.cmux/lease.json orphaned"],
 "reversibility": "trivial — scale back to 1; ~/workspace intact"}
```

Dry-run responses set `X-DryRun: true` and are not audited as actions, but a refused-then-granted
sequence (`428` → replay) is. The confirmation is a third parameter, **`?confirm=true`** — the
explicit marker the 428's replay carries so the gate does not have to guess at the caller's intent
(§4.7). It is declared in the spec like `dryRun` — `components.parameters.Confirm`, WP40 — on every
operation that honours it, and the client sends it uniformly on every write that does. OQ-3: global
or per-endpoint?

### 1.8 v1 vs v1.1 marking

v1 is **stateless**: everything except audit, config history, and leases is read live from the
Kubernetes API through shared informers in `internal/kube`; Postgres (`internal/store`,
CloudNativePG) arrives in v1.1. Endpoints are tagged **[v1]** / **[v1.1]** — "can this work on a
cluster with no database yet" is the cut line.

---

## 2. Authentication & authorization

Modeled on `pgsql-insights`' `internal/api/auth.go`: **a table of route groups**, not one global
middleware. The failure mode is concrete: a global auth middleware plus an exclusion list is
exactly how a gated `/healthz` happens — and a gated probe is a broken pod, because the image
is distroless (no exec probes), liveness must be HTTP, and kubelet sends no `Authorization`
header. Open paths here are the declared set, not the complement.

### 2.1 The route-group table

| Group | Paths | Gate | Flag |
|---|---|---|---|
| **open** | `/healthz`, `/readyz`, `/api/v1/healthz`, `/api/v1/readyz` | none | — |
| **metrics** | `/metrics` | Prometheus scrapes with no token | `--auth-metrics` |
| **app** | `/` (embedded SPA), `/assets/*`, `/api/openapi.yaml` (the embedded contract), `/api/v1/**` (except probe mirrors), `/api/v1/ws/**` | cookie session **or** Bearer token | `--auth` |

`--auth` / `--auth-metrics` take `oidc` / `local` / `both` / `off`; unset or invalid is a
**startup error** — the default must be a real mode, never silently open. The `/api/v1/*` probe
mirrors exist so the SPA can read health before login and scripts have one base path; they
serve the same handlers and are declared open in the table.

**The app group's two SPA rows content-negotiate for anonymous callers** (`wp-login-reach`): an
anonymous `GET`/`HEAD` that is a document navigation — `Accept` naming `text/html` on `/` (and
the client-side deep links the table resolves to it), any `Accept` on `/assets/*`, whose script
and stylesheet tags send `*/*` — receives the static shell and bundle without a credential. Both
rows' payloads are the embedded, tenant-free files, so serving them unauthenticated leaks nothing,
and it is what makes the login form reachable in a browser in every auth mode: an anonymous browser
loads the shell, the SPA's own `/api/v1/me` read 401s, and the shell renders the login form.
Everything else in the app group is unchanged — every `/api/v1/**` path still answers the §1.3
`unauthenticated` envelope to an anonymous caller, and an `Accept: application/json` (or `*/*`)
call to `/` keeps the 401. The implementation is `internal/api/spa.go`'s `spaGate`; the browser-
level contract is graded by `e2e/journeys/21-login-form-auth-on.spec.ts`.

### 2.2 Login: OIDC against freeidp (primary)

Authorization-code flow with **PKCE S256** against freeidp (verified: issuer `https://10.10.111.140`,
`/authorize`, `/token`, `/.well-known/jwks.json`, `/userinfo`; `response_types_supported: [code]`;
scopes `openid profile email offline_access freeidp.admin freeidp.register`). Gated path → 302
`/login` → server generates `state` + `code_verifier` → `/authorize` → callback at `/login/callback`
exchanges the code server-side, validates `iss`/`aud`, maps claims to roles, sets the cookie.
Three deliberate details:

- **The SPA is a public client.** PKCE, no client secret in the browser; the token exchange is
  server-side and the browser never holds an OIDC token — only the session cookie. A leaked SPA
  bundle is then not a credential. Secret-bearing calls are server-side only, and which shape the
  server uses at `/token` follows the registration rather than the code: with a secret configured
  (`auth.oidc.client_secret_file` / `client_secret_env`) it presents RFC 6749 §2.3.1 HTTP Basic,
  `client_secret_basic`, and omits `client_id` from the body; without one it posts `client_id` in
  the body, `client_secret_post`, and sends no `Authorization` header. Sending both is how a
  body/header disagreement becomes a silent `invalid_client`, and freeidp rejects a `none` client
  that presents a secret as firmly as it rejects a `confidential` one that presents none — so the
  conditional is what lets the row move from one to the other without a coordinated release.
- **Issuer validation is against the IP form** `https://10.10.111.140`, not the in-cluster DNS
  name — freeidp signs with the IP issuer, and validating `iss` against a name it never signs
  with fails every login. TLS is self-signed, so the server trusts the freeidp CA via
  `--oidc-ca` (mounted bundle), not `InsecureSkipVerify` — the CA pin is the entire trust
  anchor; skipping it makes the issuer check decorative.
- **Client registration** via RFC 7591 dynamic registration (`POST /register`, needs a bootstrap
  client holding `freeidp.register`) **or** the CRD `oauthclients.freeidp.io`. The deploy path
  prefers the CRD — reviewable in git; dynamic registration is the fallback. The `client_id` is
  config (`--oidc-client-id`), not code.

#### 2.2.1 The `returnTo` parameter

§2.6's 401 row says the SPA's behaviour on a 401 is "Redirect `/login`, **remember intended path**".
The parameter that carries that path is `GET /login`'s **`returnTo`**, and the callback's `Location` is
whatever it held. The spec declared `GET /login` with `parameters: []` for three waves while the
handler read the query parameter and stored it verbatim — so the value that aims the entire flow, and
that the callback then redirects the browser and its new session cookie to, existed in the code and not
in the contract.

It is now declared, with the validation the handler applies to it. The rule is a **whitelist**, and the
value is never rejected — it is redirected home:

| Input | Result |
|---|---|
| empty or omitted | `/` |
| does not start with `/` (`evil.example/x`) | `/` — not root-relative, so no scheme test is needed |
| `//host` (protocol-relative) | `/` — `//host/x` is a scheme-relative URL to *another* host |
| contains a backslash | `/` — browsers treat `\` as `/`, so `\evil.example` is a different origin |
| contains a control character or DEL | `/` |
| a path in the auth route table (with `{…}` and trailing `*` as wildcards) | the value itself |
| anything else | `/` |

The last two rows are the conservative half of the trade. Because the whitelist is the auth route
table, an **SPA deep link** (`/sessions`, `/settings`) is not in it, so a `returnTo` naming one lands
on `/` rather than on the deep link. Widening the set to the SPA's own routes is a follow-up if the
SPA starts sending `returnTo`; the security property — the callback can only ever redirect to a path
this binary serves — is what the table buys, and it costs deep links to get it.

### 2.3 Login: local credentials (bootstrap/fallback)

Secret `cmux-manager-web-auth` holds local users with bcrypt hashes
and roles — the always-working floor: freeidp down, wrong CA bundle, mid-`/register`, login
still works. `POST /api/v1/login/local` with `{"username": "alice", "password": "…"}`; failed
attempts are rate-limited per (username, IP) (§14). The two sources merge into one users table
from v1.1; in v1 roles resolve per request from the Secret / freeidp group claim.

Responses: **200** `LoginResult` (the credential's own summary — `username`, `role` — plus the
`cmxweb_session` cookie in the same response, which is what lets a non-browser client confirm which
identity it got); **400** `invalid_request` for a body that is empty, over §1.1's cap, or not the
declared JSON; **401** for bad credentials; **429** `rate_limited` from the limiter below; **501**
`not_implemented` when no session store is configured.

**Which IP the rate-limit key uses.** The key is the lowercased username plus the client address. The
address is the *peer* address; `X-Forwarded-For` is consulted only when the direct peer is inside a
configured trusted-proxy CIDR, and with no proxies configured it is **never** trusted. Trusting the
header unconditionally made the key per-request — a caller could send a different `X-Forwarded-For` on
every attempt and so draw the bucket of the account it was attacking without ever filling its own.
Behind a proxy, the first `X-Forwarded-For` entry is used; the client chooses that header, so it is
only meaningful when the peer that appended it is one we believe.

### 2.4 API tokens (scripts)

`Authorization: Bearer cmxweb_…` — 32 random bytes, stored **hashed**, with owner, role, and
optional expiry. Managed like users (§9.2); each token gets **its own rate-limit bucket** (§14).
A token authorizes identically to a cookie session; the difference is only how the subject is
established, plus tokens skip the login redirect and the cookie CSRF check.

### 2.5 Session cookie

`cmxweb_session`, `HttpOnly`, `Secure`, `SameSite=Lax`, 12h idle / 7d absolute,
refresh-on-use. `Lax` (not `Strict`) because the OIDC callback is a top-level navigation from
freeidp; CSRF is covered by `X-Cmxweb: 1`, rejected server-side on cookie-authenticated writes.

### 2.6 401 vs 403

| Status | Meaning | SPA behavior |
|---|---|---|
| **401** | No credentials, expired cookie, bad Bearer | Redirect `/login`, remember intended path |
| **403** | Authenticated, role insufficient | Read view + "insufficient permissions"; hide the action |

Role checks are per route group and per verb: a read-only user POSTing `/sessions/{id}/restart`
gets 403 with `details.requiredRole: "member"` — not a generic auth failure. WS connects (§13)
carry the same precision: a failed role check closes with a defined code.

### 2.7 `GET /api/v1/me` — whoami [v1]

The identity read: the authenticated subject — cookie session or Bearer token — projected onto the
`User` schema of §9.1. The same schema `GET /api/v1/users` lists, **not a second, whoami-only
shape**: `id`, `username`, `source`, `sub`, `groups`, `role`, `namespaces`, `tokenCount`,
`lastSeenAt`. The SPA
calls it before it renders anything — avatar, admin gating, Settings — so a failed read that is not
a 401 is an error state, not a logout (§2.6's split). Endpoint index row **39**: appended at the
end of the table rather than beside the auth rows above, so the insertion did not renumber it
(WP8). In v1 roles resolve per request from the Secret / freeidp group claim; `lastSeenAt` fills
with v1.1's users table.

`namespaces` (M8, WP101) is the caller's grant set: the namespaces their sessions may live in,
the same set §4.1's `?namespace=` scoping intersects the session list with. `null` when nothing
is granted — the answer is honestly empty, not an omitted field.

### 2.8 `POST /api/v1/logout` — log out [v1]

The other half of the auth pair: §2.7 reads the caller's identity, this ends the session it was
issued under. **Both halves, in one call** — the session behind the caller's credential is revoked
server-side (`SessionStore.Logout`, the combined method F10 named as missing: `Revoke` on the
session id), and the `cmxweb_session` cookie is expired in the same response (MaxAge `-1`, epoch
expiry, §2.5's policy preserved) — so a captured cookie stops resolving *and* the browser drops its
own. A Clear-only logout is exactly the bug F10 described: the browser cleans up, the session
stays valid until its idle timeout. Group **app**, not open: an open logout answers 200 to an
unauthenticated request while revoking nothing. A caller holding either credential (§2.1) can
meaningfully end it — cookie callers send `X-Cmxweb: 1` (§2.5); a Bearer caller's revoke is a
no-op on the empty session id. The body is the ended credential's summary — the `LoginResult` of
§2.3, not a logout-only shape. Endpoint index row **40**: appended after row 39 by the same rule
row 39 set (WP8) — appended, not inserted, so §3's numbering and every row citation survive it.
(WP61. The SPA sign-out button that calls this is wave 22's.)

---

## 3. Endpoint index

Role: `R` read-only · `M` member · `A` admin. Group per §2.1.

| # | Method | Path | Purpose | Role | Group | Ver |
|---|---|---|---|---|---|---|
| 1 | GET | `/healthz`, `/api/v1/healthz` | liveness + API mirror | — | open | v1 |
| 2 | GET | `/readyz`, `/api/v1/readyz` | readiness (informers synced) | — | open | v1 |
| 3 | GET | `/metrics` | own metrics, `cmxweb_*` | — | metrics | v1 |
| 4 | GET | `/api/v1/version` | build version/commit (ldflags) | R | app | v1 |
| 5 | GET | `/api/v1/sessions` | list (filter/sort/paginate) | R | app | v1 |
| 6 | GET | `/api/v1/sessions/{id}` | detail | R | app | v1 |
| 7 | GET | `/api/v1/sessions/{id}/events` | pod k8s events | R | app | v1 |
| 8 | GET | `/api/v1/sessions/{id}/containers` | container status detail | R | app | v1 |
| 9 | GET | `/api/v1/sessions/{id}/stats` | point-in-time usage | R | app | v1 |
| 10 | GET | `/api/v1/sessions/{id}/metrics` | per-session Prometheus series | R | app | v1 |
| 11 | GET | `/api/v1/sessions/{id}/connect` | ssh/DNS/WS endpoints | R | app | v1 |
| 12 | GET | `/api/v1/sessions/{id}/drift` | live vs committed diff | R | app | v1 |
| 13 | GET | `/api/v1/sessions/{id}/config` | per-session config projection | R | app | v1 |
| 14 | GET | `/api/v1/sessions/{id}/logs` | bounded log read (REST tail) | R | app | v1 |
| 15 | POST | `/api/v1/sessions/{id}/restart` | delete pod, STS recreates | M | app | v1 |
| 16 | POST | `/api/v1/sessions/{id}/rollout` | rolling restart | M | app | v1 |
| 17 | POST | `/api/v1/sessions/{id}/scale` | 0↔1 hibernate/wake | M | app | v1 |
| 18 | GET | `/api/v1/sessions/{id}/keys` | authorized keys (fingerprints) | R | app | v1 |
| 19 | PUT | `/api/v1/sessions/{id}/keys/authorized` | replace authorized key | M | app | v1 |
| 20 | POST | `/api/v1/sessions/{id}/keys/host:regenerate` | regenerate host key pair | A | app | v1 |
| 21 | GET | `/api/v1/config/env` | `ade-agent-env` values | R | app | v1 |
| 22 | GET | `/api/v1/config/files` | `ade-agent-files` blobs + mounts | R | app | v1 |
| 23 | GET | `/api/v1/config/history` | change history + diff | A | app | v1.1 |
| 24 | PUT | `/api/v1/config/env/{key}` | write one env value | A | app | v1.1 |
| 25 | PUT | `/api/v1/config/files/{name}` | write one file blob | A | app | v1.1 |
| 26 | POST | `/api/v1/sessions/{id}/leases` | issue WS lease | A | app | v1.1 |
| 27 | GET | `/api/v1/sessions/{id}/leases` | list leases | A | app | v1.1 |
| 28 | POST | `/api/v1/leases/{leaseId}:revoke` | revoke | A | app | v1.1 |
| 29 | POST | `/api/v1/leases/{leaseId}:rotate` | rotate token | A | app | v1.1 |
| 30 | GET | `/api/v1/users` | list users | A | app | v1.1 |
| 31 | PUT | `/api/v1/users/{id}/role` | set role | A | app | v1.1 |
| 32 | GET/POST | `/api/v1/users/{id}/tokens…` | API token management | A | app | v1.1 |
| 33 | GET | `/api/v1/audit` | audit log | A | app | v1.1 |
| 34 | GET | `/api/v1/query`, `/api/v1/query_range` | Prometheus proxy | R | app | v1 |
| 35 | POST | `/api/v1/sessions/{id}/secrets/{key}:reveal` | audited secret reveal | A | app | v1 |
| 36 | WS | `/api/v1/ws/live` | live state stream | R | app | v1 |
| 37 | WS | `/api/v1/ws/logs` | log stream | R | app | v1 |
| 38 | WS | `/api/v1/ws/exec` | terminal (pods/exec bridge) | M | app | v1 |
| 39 | GET | `/api/v1/me` | whoami — the caller's own user | R | app | v1 |
| 40 | POST | `/api/v1/logout` | log out — revoke the caller's session, clear the cookie | R | app | v1 |
| 41 | GET | `/api/v1/users/{id}/namespaces` | the user's namespace grants | A | app | v1.1 |
| 42 | POST | `/api/v1/users/{id}/namespaces` | grant a namespace | A | app | v1.1 |
| 43 | DELETE | `/api/v1/users/{id}/namespaces/{namespace}` | revoke one namespace grant | A | app | v1.1 |
| 44 | POST | `/api/v1/sessions/{id}` | provision a machine (M9) | M | app | v1 |
| 45 | DELETE | `/api/v1/sessions/{id}` | tear a machine down — confirm-gated (M9) | M | app | v1 |
| 46 | POST | `/api/v1/terminals` | register a terminal session (M10) | M | app | v1 |
| 47 | GET | `/api/v1/terminals` | list terminal sessions (M10) | M | app | v1 |
| 48 | GET | `/api/v1/terminals/{id}` | one terminal session (M10) | M | app | v1 |
| 49 | DELETE | `/api/v1/terminals/{id}` | kill the tmux session, then remove its row (M10) | M | app | v1 |
| 50 | GET | `/api/v1/sessions/{id}/owner` | who the `cmux.io/owner` stamp names | R | app | v1 |
| 51 | PUT | `/api/v1/sessions/{id}/owner` | reassign the owner stamp | A | app | v1 |

Rows 50–51 are wp-users-rbac's — the machine-owner pair: the D8 `cmux.io/owner`
stamp as a read/write surface, appended on the same convention. No new permission
model rides them: the grant set (§9.2) stays the single source of access, and both
routes sit behind §4.1's by-id ruling — a scoped caller outside the machine's
namespace answers **404**, never 403. The read is a read (R); the write is
administrative (A) because reassignment belongs to the users surface beside rows
30–32 and 41–43, not to the machine's own lifecycle.

Rows 44–49 are WP106's — M9's provisioning pair and M10's terminal family (D6's
`/api/v1/terminals/*`, C5's correction) — appended on the same WP8/WP61/WP101 convention:
appending does not renumber §3's table or the `x-index-row` back-pointers. The provisioning
pair sits on the bare session path beside §4's fifteen, the terminal family is the reader M7's
`ts_` table waited two waves for. One reservation on row 44: `new` is a reserved `{id}` — the
manager's wizard owns `/machines/new` — and provisioning a machine named `new` answers
`validation_failed` (F105); the SPA's wizard rejects the same name client-side.

---

## 4. Sessions & lifecycle

### 4.1 `GET /api/v1/sessions` — list [v1]

Params: `filter` (repeatable: `runtime=cmux`, `state=running`, `drift=true`), `sort`
(`name|state|restarts|startedAt`, `-` prefix desc), `limit`, `cursor`, and — M8 (WP101) —
`namespace` (§9.2). A non-admin caller's list is the pod set **intersected with their grant set**;
`?namespace=` names exactly one of those namespaces and answers 403 (`forbidden`) when the value
falls outside it. `filter=` is deliberately **not** extended for it: tenancy is not a filter key.
An admin is never scoped, so the 403 rule is the member's: for an admin `?namespace=` is a plain
filter — exactly that namespace and nothing else, and a value no pod lives in answers an empty
list, not a denial (the WP101 review's D). Each item also carries its pod's `namespace`.

```json
{"items": [{
  "id": "cmux-dev-0", "namespace": "ade-sandbox",
  "runtime": "cmux", "state": "running", "ready": true,
  "readyContainers": 1, "node": "k3s-node-1", "restarts": 2,
  "startedAt": "2026-10-10T14:22:07Z",
  "resources": {"requests": {"cpu": "4", "memory": "16Gi"},
                 "limits":   {"cpu": "4", "memory": "16Gi"}},
  "terminationGracePeriodSeconds": 30, "drift": true,
  "connect": {"ssh": "cmux@10.10.111.139:2222", "ws": null},
  "etag": "W/\"sess-cmux-dev-0-a91f\""},
 {"id": "orca-dev-0", "…": "same shape; ssh null, ws http://orca-dev-0…svc.cluster.local:6768"}],
 "nextCursor": null, "totalCount": 2}
```

`connect` is inlined in the list deliberately — the Connect panel on the list page costs zero
extra requests. Full detail (conditions, volumes, full resources) is only on `/sessions/{id}`.

**Both halves of `connect` are validated before they are put in the response.** They are cluster data
the API server hands back and the list writes straight back out, so a forged value would be echoed at
every reader of the list. A pod whose address does not parse gets no `ssh` endpoint rather than an
endpoint built from whatever string the cache held, and the `ws` URL is built only from a name and a
namespace that are both in the DNS-label character set — a name carrying a `;`, a quote or a space
would otherwise reshape the host every caller renders. A value that fails validation drops that half
of the pair, exactly as an absent address already made it null; the pair itself stays optional.

**`runtime` is `cmux` or `orca`, and can be `""`.** It is read from the pod's `app.kubernetes.io/name`
label's leading segment (the container image is the fallback only for a pod with no name label at all).
Two cases the classifier used to leave open are now settled: the name is case-folded first, so
`CMUX-x` classifies as `cmux` rather than being rejected — a runtime label differing from its lowercase
twin only in case is a typo of it, not a different machine — and the manager's own pod is excluded by
*prefix*, so `cmux-manager-web-2` is the manager and not a cmux machine an ssh endpoint gets offered
to. A pod that classifies as neither carries `""`; the field is required, so an unclassified pod is an
empty string rather than an absent field.

**`state` has three sources.** It is the lowercase pod phase (`running`, `pending`, `terminated`, …);
`terminating` for a pod carrying a deletion timestamp; and `needs` when the runtime publishes a True
`cmux.io/NeedsInput` condition — an agent blocked on a prompt. It is deliberately not an enum, so the
client declares no closed list. The condition must be said out loud: `kubectl get pods -n
ade-sandbox` publishes only the five standard Kubernetes conditions on every pod, so **no runtime in
the cluster publishes `cmux.io/NeedsInput` yet** — the contract names the signal ahead of the
runtime that owes it, and until one does, `state` is `terminating` or the phase, every time. The
same declared-ahead-of-the-signal position `drift` occupies in this projection.

### 4.2 `GET /api/v1/sessions/{id}` — detail [v1]

Adds to the list projection: `podIP`, `conditions[]`, `volumes[]` (the 120Gi `iscsi-ext4` PVC
at `~/workspace` appears here), `configMapRefs[]`, `secretRefs[]` (names + fingerprints only,
§12), `ownerRefs[]`, `imageRef` (**tag and digest** — the registry is plain HTTP with mutable
`:latest`, so the tag is a claim and the digest is evidence), and `persistence:
{survives: ["~/workspace"], resets: "everything else in $HOME"}` as renderable metadata.

**`{id}` names the machine, and a machine has two names.** `POST /api/v1/sessions/{id}` provisions a
*StatefulSet* — the id is the set's name (`cmux-wp108-1`) — and Kubernetes materialises it as the pod
`cmux-wp108-1-0`. Every `{id}` route in this family therefore accepts either spelling: the pod's name
by exact match, and the set's name by resolving to the pod that set owns. The body always carries the
pod's — `id` is `pod.Name`, so `GET /sessions/cmux-wp108-1` answers `{"id": "cmux-wp108-1-0", …}`,
and every other field the pod carries (namespace, runtime, state) is read from it, not from the name
that was asked for.

The resolution adds no answer of its own, and that is deliberate. It reads the pod at `<id>-0` and
nothing else — no StatefulSet lookup, so it cannot report a set that exists with no machine — and
both failure branches are the ones the bare name always took: 404 `not_found` naming **the id the
caller typed** (not the `-0` the spine looked up), and a scoped member's out-of-grant machine is
still 404 rather than 403, for both spellings alike. Without that last clause the set's name would
become a way to confirm a machine exists in a namespace the caller holds no grant for — the
enumeration oracle §1.3's by-id ruling exists to prevent.

### 4.3 `GET …/events`, `GET …/containers`, `GET …/stats` [v1]

- **`/events`** — `?limit=50`, newest first, from the informer's event cache. K8s already
  produces these events; the app must not invent an event log to say "OOMKilled at 03:14".
- **`/containers`** — per-container image/digest, restart count with reason, state with exit
  codes, probes, resource envelope: where the `4/16Gi` vs committed `500m/2Gi` numbers become
  clickable.
- **`/stats`** — point-in-time CPU/mem/net-disk from the metrics proxy (§11), kubelet-stats
  fallback when Prometheus is down; degrades per §11.3 rather than 500-ing the page.

### 4.4 `GET …/connect` [v1]

```json
{"sessionId": "cmux-dev-0",
 "ssh": {"host": "10.10.111.139", "port": 2222, "user": "cmux",
         "command": "cmux ssh -p 2222 cmux@10.10.111.139"},
 "inCluster": {"dns": "cmux-dev-0.cmux-dev.ade-sandbox.svc.cluster.local", "sshPort": 2222, "wsPort": 7777},
 "knownHosts": {"note": "host key changes on pod replacement unless restored",
                "fix": "ssh-keygen -R '[10.10.111.139]:2222'"}}
```

For `orca-dev-0`, `ssh` is null; `inCluster` exposes `:6768` plus LB `10.10.111.138:6768`.
In v1.1 it gains `"wsLease": {"active": true, "expiresAt": "…"}` when a lease (§8) exists. The
`knownHosts.fix` string ships with the response because the `ssh-keygen -R` footgun should be
delivered with the symptom.

### 4.5 `GET …/drift` [v1]

Live StatefulSet/pod spec vs the **committed** manifest, the committed side read from a pinned
checkout of the `ade-sandbox` git repo shipped into the image (**assumed** — a GitHub API call
per load adds a network dependency to a page that must render on a phone in a parking garage):

```json
{"sessionId": "cmux-dev-0", "drifted": true, "committedAt": "2026-08-02T11:20:00Z", "driftedFields": 3,
 "fields": [
  {"path": "spec.template.spec.containers[0].resources.requests.cpu", "committed": "500m", "live": "4"},
  {"path": "spec.template.spec.containers[0].resources.limits.cpu",   "committed": "2",   "live": "4"},
  {"path": "spec.template.spec.containers[0].resources.limits.memory","committed": "2Gi", "live": "16Gi"},
  {"path": "spec.template.spec.terminationGracePeriodSeconds",        "committed": 30,    "live": 30}],
 "ignored": ["metadata.generation", "status.*"]}
```

`ignored` makes the comparison **reviewable** — the drift view is trustworthy only if its
noise-field allowlist is itself visible. All compared fields are reported (the grace period
appears with equal values); the badge shows `driftedFields`. The secrets rule applies (§12.3):
Secret comparisons are fingerprint-vs-fingerprint, never value-vs-value.

### 4.6 `GET …/metrics` [v1]

Named-query wrapper over the Prometheus proxy (§11): `?range=1h&step=60s` returns per-container
CPU/memory series for the session detail page's sparklines. Same degrade semantics. The generic
`/query` endpoints are for Grafana-style deep queries.

WP46 pins what the cache underneath this may serve: `named.go` truncates the window's `end` to
`max(step, RangeTTL)` rather than passing `time.Now()` through, so two reads for the same
`(name, session, window, step)` inside the TTL are **one** upstream query, and the newest datapoint
they return is the one sitting on that boundary — up to one `step` behind the present. Before that,
a caller polling faster than `step` paid a fresh upstream query every time and could not tell a
cached answer from a fresh one; now it gets the cached answer, which is what the TTL was for.

### 4.7 Lifecycle actions [v1]

Three mutations, one contract: all `POST`, role **M**+, all support `Idempotency-Key` and
`?dryRun=true`, all **audited** (§10) and **confirmation-gated in the SPA** — a delete-adjacent
action is one keystroke away on a phone. Pod delete is `restart`, StatefulSet patch `rollout`,
replica change `scale`:

- **`POST …/restart`** — deletes the pod; the StatefulSet recreates it with the same name and
  identity. PVC untouched: `~/workspace` survives, everything else in `$HOME` resets.
- **`POST …/rollout`** — patches the `kubectl.kubernetes.io/restartedAt` annotation. Same net
  effect today (single replica); the audit trail says which one a human meant, and under v2
  multi-replica they diverge genuinely: restart surgical, rollout declarative.
- **`POST …/scale`** — `replicas` 0 or 1. This is **hibernate**: the PVC detaches and survives;
  the session returns as the same pod:

```json
{"sessionId": "cmux-dev-0", "action": "session.scale",
 "before": {"replicas": 1}, "after": {"replicas": 0},
 "pvc": {"claim": "workspace", "phase": "Retained"},
 "persistence": {"survives": ["~/workspace"], "resetsOnWake": ["$HOME dotfiles", "tools outside ~/workspace"]}}
```

**The `dryRun` contract** (§1.7) is what makes the UI confirmation honest: the dialog shows
server-computed `before`/`after`/`sideEffects`, not the client's guess. Actions the operator
flags delete-adjacent (`--confirm-required=…`; scale and host-key regeneration in v1) answer a
bare `POST` with **428 `dry_run_required`** until the client replays with confirmation.

### 4.8 `GET …/config` — per-session projection [v1]

The config **as this session sees it**: `ade-agent-env`'s 6 keys (`ANTHROPIC_BASE_URL`,
`CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC`, `CLAUDE_CODE_MAX_CONTEXT_TOKENS`,
`CLAUDE_CODE_AUTO_COMPACT_WINDOW`, `CLAUDE_CODE_MAX_OUTPUT_TOKENS`, `OPENAI_BASE_URL`), the
three `ade-agent-files` blobs, and the Secret refs (`ade-agent-keys`, `cmux-ssh-key`) as
**names + fingerprints only**. Global writes live in §7; this is the read the drift view and
detail page share.

### 4.9 `GET`/`PUT …/owner` — the D8 owner stamp [v1, index rows 50–51]

The `cmux.io/owner` annotation the machine's StatefulSet carries — stamped at create
time (D8) and readable as `{"owner": "alice"}`; `null` while a machine carries no stamp
(a fixture machine, or one created before the stamp existed). `PUT` takes
`{"owner": "alice", "message": "…"}` and rewrites the annotation through a
strategic-merge patch: **metadata only — nothing restarts**, and the grant set is
untouched, because reassignment moves the label, not the access ruling. The grant
set (§9.2) remains the single permission model for machines; this pair exists so an
admin can see and correct who a machine belongs to.

Both rows answer through §4.1's by-id ruling: the machine is resolved by either
spelling (bare name, ordinal-0 pod), a scoped caller outside the machine's namespace
gets **404 `session_not_found`** — never 403, so a probe cannot walk the cluster
through a denial — and a session with no owning StatefulSet answers 422
(`validation_failed`), the same shape §4.7's actions give. `PUT` is `x-role: admin`
(it belongs to the users surface, rows 30–32 and 41–43) and supports §1.7's `?dryRun`
probe; `GET` is a read, open to any role that may read the machine.

---

## 5. Logs (REST)

`GET /api/v1/sessions/{id}/logs?tail=200&container=cmuxd&since=…&previous=false` [v1] — a
bounded `pods/log` read for scripts and the initial paint before the WS stream (§13.2) takes
over. Parameters mirror the WS stream exactly.

```json
{"sessionId": "cmux-dev-0", "container": "cmuxd", "truncated": true,
 "lines": [{"ts": "2026-12-17T08:59:41Z", "stream": "stdout",
            "text": "cmuxd-remote: serving on :2222"}]}
```

`truncated: true` means `tail` clipped older lines — the SPA renders "showing last 200" rather
than pretending it is the whole log. Following is exclusively a WebSocket concern; a REST
endpoint that long-polls would be a second mechanism with half the guarantees.

---

## 6. Keys

Today, authorized-key rotation is a hand-run `kubectl create secret` and host keys are whatever
was in the Secret when the image built. These endpoints formalize the procedure.

### 6.1 `GET …/keys` — list [v1]

Authorized public keys parsed from the `cmux-ssh-key` Secret (key `publicKey`):

```json
{"secret": "cmux-ssh-key",
 "keys": [{"name": "authorized", "type": "ed25519", "comment": "cmux@macbook",
           "fingerprint": "SHA256:2jmj7l5rSw0yVb/vlWAYkK/YBwk",
           "addedAt": "2026-11-03T09:14:52Z", "addedBy": "alice"}]}
```

`addedAt` and `addedBy` are not fields of the key itself: the handler reads them from the annotations
`cmux.io/added-at` and `cmux.io/added-by` on the Secret — the Kubernetes convention for write
metadata, and the only place a write can put them without changing the key. A Secret without the two
annotations returns the fields empty, which is the honest answer for material the manifest created.

Public keys are public material — safe to return. What is *sensitive* is `ade-agent-keys` (§12).

### 6.2 `PUT …/keys/authorized` — rotate the authorized key [v1]

```http
PUT /api/v1/sessions/cmux-dev-0/keys/authorized
X-Cmxweb: 1
If-Match: "W/\"keys-cmux-dev-0-77aa\""

{"publicKey": "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5…", "comment": "cmux@new-laptop", "restart": true}
```

Replaces `publicKey` in `cmux-ssh-key`. `restart: true` deletes the pod so sshd re-reads the
key — **assumed** `cmuxd-remote`/sshd does not pick it up live; if it does, the default flips.
The write goes through the app's own ServiceAccount (`cmux-manager-web` in `ade-sandbox`) with a
namespaced Role: today's hand-run `kubectl create secret` becomes an audited API call with
`If-Match` protection against the deploy script.

### 6.3 `POST …/keys/host:regenerate` [v1, role A]

Regenerates the host key pair in `cmux-ssh-host-key` (`host_ed25519_key`, `host_ed25519_key.pub`)
and restarts the pod — the remediation for the class of failure where **every pod replacement
rotates the host key** and every client is forced through `ssh-keygen -R '[ip]:port'`:

```json
{"regenerated": true, "fingerprint": "SHA256:x7Q2…",
 "restart": {"performed": true},
 "clientAction": "ssh-keygen -R '[10.10.111.139]:2222'"}
```

Role **A**: a host-key change invalidates every client's `known_hosts` at once — the most
disruptive one-click operation after scale, and one that should require the 428 confirmation
path. OQ-6: whether a *stable* host key sourced outside the pod should replace rotation
entirely; v1 ships the operational fix.

---

## 7. Config

### 7.1 Reads [v1]

`GET /api/v1/config/env` returns `ade-agent-env` as `{"values": {KEY: value}}` plus ConfigMap
name/resourceVersion metadata. `GET /api/v1/config/files` returns the three `ade-agent-files`
blobs base64-wrapped, each with its **mount semantics** attached — not decoration; the response
teaches the caller which edits persist:

```json
{"configMap": "ade-agent-files", "files": [
  {"name": "codex-config.toml", "content": "…", "size": 1412,
   "mount": {"path": "~/.codex/config.toml", "mechanism": "init-copy", "writableInPod": true, "persistsAcrossReplacement": false}},
  {"name": "claude-settings.json", "content": "…",
   "mount": {"path": "~/.claude/settings.json", "mechanism": "init-copy", "writableInPod": true, "persistsAcrossReplacement": false}},
  {"name": "mcp.json", "content": "…",
   "mount": {"path": "~/.mcp.json", "mechanism": "subPath-readonly", "writableInPod": false, "persistsAcrossReplacement": true}}]}
```

### 7.2 The `subPath` subtlety — why the write side differs per file

The design center of config editing, encoded in the API:

- `codex-config.toml` and `claude-settings.json` are **copied into a writable emptyDir by an
  init container** at pod start. In-pod they are normal files: an edit takes effect
  **in-session**, but **silently vanishes at pod replacement** — the emptyDir resets and the
  init container re-copies the stale ConfigMap version.
- `mcp.json` is mounted **readOnly via `subPath`** as `~/.mcp.json`. A subPath mount does not
  pick up ConfigMap updates without a restart and is not writable in-pod. A ConfigMap rewrite
  requires a **pod restart** to take effect — and then it persists, because the ConfigMap is
  the durable source.

The failure being designed against: a user edits `mcp.json` (applies after the app restarts the
pod per §7.3), later edits `codex-config.toml` in the running pod, it applies, survives a
weekend — and disappears after Monday's restart with no error anywhere. Hence:

### 7.3 Writes [v1.1]

- `PUT /api/v1/config/env/{key}` and `PUT /api/v1/config/files/{name}` — role **A**, body
  `{"value": …}` / `{"content": "…base64…", "message": "…"}`, `If-Match` against the
  ConfigMap's ETag. Validation: JSON parse for the two `.json` files, TOML for
  `codex-config.toml`; failures are `validation_failed` with per-line details — enforced at the
  API **and** at the ConfigMap-rewrite layer, because hand-run `kubectl` edits remain possible
  around the app.
- Every write stores before/after, actor, and message in the history table; the diff endpoints
  below need two stored revisions, which is why they are v1.1.
- **`restartRequired`**: a `mcp.json` write returns `"restartRequired": true` with the same
  option as §6.2. Init-copy files return `"persistsAcrossReplacement": false` so the UI can
  warn: *edits here live until the next pod replacement unless committed back to the
  ConfigMap* — the editor's persisting path for all three files, and what stops the init-copy
  files from resetting.
- `GET /api/v1/config/history?file=mcp.json&from=…` returns revisions;
  `GET /api/v1/config/history/{revId}/diff` the before/after diff.

---

## 8. Leases (v1.1)

The missing `CMUX_WS_LEASE_FILE` contract: `cmuxd-remote serve --ws --auth-lease-file <path>`
exists and works, the reference repo says the file is "backend-written" and stops. **This API is
the backend** — but read this section with the divergence in mind: the schema `internal/lease`
writes is **this repo's choice**, and it shares **zero fields** with the struct the deployed
daemon actually reads (`{protocol, version, relay_id, nonce}` — observed from the binary's
strings, recorded in [plan §5.2](plan.md#52-the-lease-contract-v11)). The declaration the plan
asked for lives in §8.1 below; the evidence is the deliberately-red probe test
`internal/lease/observed_test.go` on the held branch `wp-lease-probe`; and the reconciliation —
which schema ships — is a pending design decision ([F119](FOLLOW-UPS.md)): **contract first,
milestone deferred.**

### 8.1 Lease schema

**Observed first.** The struct the deployed `cmuxd-remote` binary carries — read from its strings,
not from any public spec — is:

```json
{"protocol": "…", "version": 0, "relay_id": "…", "nonce": "…"}
```

Two runtime facts the M11 probe settled against the live binary, recorded in
[F119](FOLLOW-UPS.md): the daemon does **not** validate the lease at startup — it boots fine with
the file missing and answers `1008 invalid auth` on the first WebSocket frame when no auth is
presented, so write-after-boot is viable — and its auth is a **nonce challenge in that first
frame**, not a file read and not an HTTP header. The grammar of the exchange is not recoverable
from strings and is undocumented.

**Then the choice this repo has made.** `internal/lease` implements a *different* schema — the one
below — with **zero field overlap** with the observed struct. Every field in this block is
**chosen by this repo**; none is observed in the binary's lease vocabulary. The probe test
`TestMarshalFileMatchesObservedConsumerStruct` (held branch `wp-lease-probe`) asserts the
marshalled document carries exactly the observed fields, and fails loudly until the schema
decision lands.

```json
{"v": 1, "leaseId": "lease_8f31c2d4", "sessionId": "cmux-dev-0",
 "sessionUid": "b7a1c9e4-5d0f-4a2b-9c31-77e0f2a81d5c",
 "token": "Vn7Rq2Zk0Pq8sLm1Xw9eT3hJ", "tokenHash": "sha256:1f0c9e…", "port": 7777,
 "issuedAt": "2026-12-17T09:00:00Z", "expiresAt": "2026-12-17T21:00:00Z",
 "previousTokenHash": null, "previousExpiresAt": null, "state": "active"}
```

- `token` is 24 bytes base64url; `tokenHash` its sha256. The **DB stores the hash**; the file
  carries the token for this repo's own audit design. **The daemon is not known to consume it:**
  the observed file struct has no token field, and the binary's auth is the first-frame nonce
  challenge above — so the earlier reading of this file as a credential the daemon verifies
  locally is withdrawn (F119). The hash still lets the server audit token use without being able
  to steal tokens from its own database.
- `sessionUid` binds the lease to the **pod identity**, not the name: on replacement the UID
  changes and the lease goes `orphaned` — name-binding would make a recycled UID look valid
  and a renamed pod look revoked for no reason. Chosen: the observed struct carries no session
  identity at all.
- `port` (WS-PTY, `7777`) makes the file self-describing **for this repo's issuer**: the session
  runs

```bash
cmuxd-remote serve --ws --auth-lease-file ~/.cmux/lease.json
```

  with no arguments saying which port or token to use. The port is a choice, not an observation:
  the observed struct has no port field, and the binary's own default (`-listen`,
  `127.0.0.1:7777`) is a flag, not something read from the file
  ([plan §5.2](plan.md#52-the-lease-contract-v11)).

### 8.2 Endpoints

| Endpoint | Body | Returns |
|---|---|---|
| `POST /api/v1/sessions/{id}/leases` | `{"ttl": "12h"}` | lease object **including cleartext `token`** |
| `GET /api/v1/sessions/{id}/leases` | — | list; `token` as hash + fingerprint |
| `POST /api/v1/leases/{leaseId}:revoke` | `{"reason": "pod replaced"}` | lease with `state: "revoked"` |
| `POST /api/v1/leases/{leaseId}:rotate` | `{"ttl": "24h"}` | new lease, cleartext token |

The four routes exist in the tree today (`internal/api/leases.go`, wired at
`cmd/cmxweb/main.go`); what they manage is this repo's lease records. The file document they
would write is the divergent schema of §8.1, and nothing writes it yet.

**Issue and rotate return the cleartext token exactly once** — the one-shot pattern of an API
token (§2.4); every later read shows the hash. A UI that could re-read it in cleartext is a
token-export machine. **Who consumes the token is undetermined:** the schema above carries it,
but the observed daemon struct carries no token and its auth is the first-frame nonce challenge
(§8.1), so no in-pod process is known to read it — and the write path below has never run, so
today no consumer exists at all.

**Write path — design only, unbuilt** (F119: `MarshalFile` and `PathInPod` have zero callers
outside `internal/lease`). The design: the file lands at `~/.cmux/lease.json` inside the pod —
the only durable, app-writable path by construction (§4.2) — written over the same `pods/exec`
bridge the terminal uses (`sh -c 'cat > …'`). Under `~/workspace` it **survives pod replacement**:
a woken session comes back with its lease intact until natural expiry. (Assumed feasible; a
hostPath or sidecar writer fails the "no new cluster plumbing" constraint. F122 is the hazard
waiting for it: the e2e fake spawns every exec on the host, so when the writer lands it must be
captured by the fake, not executed.)

**TTL semantics — this repo's state machine, not an observed daemon behaviour:** default `12h`,
max `7d`, no auto-renewal in v1.1 — renewal is a new issue. On rotation the previous token stays
valid until `previousExpiresAt` = rotation + `--lease-rotation-grace` (default 15m) **in this
repo's records**; whether a mid-`serve` daemon picks up the rotated file is not observed and
cannot be assumed — the daemon does not validate the lease at startup and its auth is a per-frame
nonce challenge (§8.1), so "a session mid-`serve` picks up the rotated file without a hard 401
window" describes an integration neither schema currently has. Expiry sets `state: "expired"` in
this repo's rows; the binary's lease vocabulary does carry `lease expired` (observed), but it
carries **no revocation state**: `revoked` appears nowhere in it — the states present are
`lease expired`, `attach lease missing`, `superseded`, plus the `/admin/leases` admin endpoint
(M11 spec walk). So the `:revoke` endpoint's `state: "revoked"` is a manager-side notion until
the schema decision answers whether the file contract can carry revocation at all — the observed
struct has no state field for it to ride on. The earlier draft's claim that the WS-PTY handshake
re-validates the token server-side is withdrawn for the same reason: the observed auth is the
first-frame nonce challenge, and the daemon does not validate the lease at startup.

---

## 9. Users & roles (v1.1)

### 9.1 Roles

| Role | Can | Cannot |
|---|---|---|
| **read-only** | read everything; view logs; watch streams | act, exec terminal, write config, reveal secrets |
| **member** | read-only + restart / roll / scale / authorized-key replace / terminal | config writes, user/token/lease/secret management, host-key regenerate |
| **admin** | everything | — |

Read-only having logs but not exec is the load-bearing split: `pods/exec` is a
**write-equivalent permission** — it runs arbitrary commands in a peer pod — so the terminal sits
on the member side of the line even though it *feels* read-only. On mobile in v1 the terminal is
not offered (log view only), but enforcement is server-side regardless: a phone choosing not to
type is a courtesy, not a control.

**M8 (WP101): the grant set is the fourth per-user attribute.** Alongside role sits `namespaces`
— the namespaces the user's sessions may live in, the convention being `cmux-u-<username>` by
default and every login seeding that grant (`Users().Upsert` on both mints: the OIDC callback and
the local POST, so an OIDC-only account enters the users table without passing through the
deployment's local-config loop). Grants resolve **per request** — no cache, no invalidation: a
grant written through §9.2's routes takes effect on the subject's next request. They drive §4.1's
session scoping (the intersection above) and the §9.2 routes read and write them:

```json
{"namespaces": [{"namespace": "cmux-u-alice", "sub": "u_1", "username": "alice",
                 "grantedAt": "2026-12-16T22:41:09Z"}], "nextCursor": null, "totalCount": 1}
```

### 9.2 Endpoints

- `GET /api/v1/users` → `{"users": [{"id": "u_1", "username": "alice", "source": "freeidp",
  "sub": "…", "groups": ["freeidp.admin"], "role": "admin", "tokenCount": 2,
  "namespaces": ["cmux-u-alice"], "lastSeenAt": "2026-12-16T22:41:09Z"}],
  "nextCursor": null, "totalCount": 1}`. `source` is `oidc|local|both`. The list reads the
  **users table**, not the configured local-user list — an OIDC-only account whose
  `password_hash` is empty appears on it (M8, WP101). `namespaces` is the grant set of §9.1,
  `null` when nothing is granted.
- `PUT /api/v1/users/{id}/role` — `{"role": "member", "message": "…"}`; the message feeds the
  audit entry. Role resolution: freeidp group claims (`freeidp.admin` → admin) propose a
  default; the stored role overrides.
- `GET/POST /api/v1/users/{id}/tokens`, `DELETE …/tokens/{tokenId}` — token CRUD; creation
  returns the cleartext token once (§2.4). The list honours §1.4's `limit`/`cursor` (F87): a
  request with no `limit` answers the owner's whole set with `nextCursor: null`, as it always
  has; `?limit=` (max 200) pages the id-sorted set and `nextCursor` carries the offset of the
  next page, null once the set is exhausted. `totalCount` is always the whole set.
- `GET /api/v1/users/{id}/namespaces` (WP101) — the user's grant set, sorted by namespace, in the
  shape §9.1's block shows: `{"namespaces": [...], "nextCursor": null, "totalCount": N}`. An
  unknown `{id}` answers 404. The list honours §1.4's `limit`/`cursor` like the token list (F87):
  no `limit` answers the full grant set with `nextCursor: null`; `?limit=` (max 200) pages it and
  `?cursor=` takes the offset the previous page's `nextCursor` carried — a cursor that is not a
  non-negative integer answers 400 `invalid_request`.
- `POST /api/v1/users/{id}/namespaces` (WP101) — `{"namespace": "cmux-u-bob", "message": "…"}`;
  grants one namespace and answers the grant as the store holds it (a re-assert preserves the
  grant's original `grantedAt`; a fresh grant is stamped). Re-asserting a held grant renews the
  binding without rewriting its clock.
- `DELETE /api/v1/users/{id}/namespaces/{namespace}` (WP101) — revokes one grant, `204` on
  success; an unknown `{id}` or `{namespace}` answers 404. All three routes are audited under
  the action `users.{id}.namespaces`, and the two write routes honour the `?dryRun` plan shape
  of §1.7 — the plan is built before the write and the gate answers it without performing it.

Session scoping is the read side of the same table: §4.1's intersection and `?namespace=` ruling
(the 403-for-the-parameter, 404-for-the-{id} split that keeps a denial from becoming an
enumeration oracle) both read the grant set these routes write.

---

## 10. Audit (v1.1)

`GET /api/v1/audit` — filters: `actor`, `sessionId`, `action`, `from`, `to` (RFC 3339),
`limit`/`cursor`.

```json
{"items": [{
  "id": "10422", "at": "2026-12-17T09:14:31Z",
  "actor": {"id": "u_1", "username": "alice", "via": "oidc"},
  "action": "session.scale", "sessionId": "cmux-dev-0",
  "before": {"replicas": 1}, "after": {"replicas": 0},
  "idempotencyKey": "7d3e0a92-…", "requestId": "req_01JH2Z7C", "userAgent": "…"}],
 "nextCursor": "…", "totalCount": 1421}
```

Audited: every lifecycle action (§4.7), key op (§6), config write and role change (§7.3, §9.2),
every lease op (§8), every **secret reveal** (§12.2), every **exec attach/detach** with session,
actor, and duration. The audit table is the one v1.1 write where the alternative — losing the
history — is silent; that is why the DB exists.

`actor.via` is the credential the actor presented — `oidc`, `local`, or `token` — or `none` for a
row no credential authenticated: an open-group write whose subject the handler establishes from the
outcome (POST /api/v1/login/local names the account it just authenticated, `via: "local"`, rather
than serialising an empty actor).

---

## 11. Metrics proxy

### 11.1 Endpoints

`GET /api/v1/query?query=…&time=…` and `GET /api/v1/query_range?query=…&start=…&end=…&step=…`
— a pass-through to `prometheus-operated.monitoring.svc.cluster.local:9090` (verified
reachable), reshaped for the SPA: series arrays plus a `degraded` block. The per-session
`/metrics` (§4.6) are named queries against this.

### 11.2 Allowlist, not a tunnel

The proxy validates `query` against an **allowlist of named queries** plus a structural check
(promql parse).

The `namespace` and `session` arguments a named query is rendered with are validated before
substitution. Each must be 1-63 characters of `[A-Za-z0-9._-]`, the Kubernetes label-value
character set, so an argument carrying a quote, brace or space cannot turn into part of the
query. There is no leading-character rule: Kubernetes' label-value grammar has none, and `-dev-0`
is a legal value.

A naive tunnel re-exposes Prometheus's own API — including its admin surface —
behind a login form. Allowlisted queries are versioned in the spec; the Grafana deep link
covers "I want my own query".

### 11.3 Degrade behavior

Prometheus being down **must not fail the page**:

- If the proxy cannot reach Prometheus, `/api/v1/query*` return **200** with

```json
{"status": "degraded", "data": {"resultType": "matrix", "result": []},
 "degraded": {"reason": "prometheus unreachable", "checkedAt": "2026-12-17T09:20:00Z"}}
```

- The SPA renders chart regions as "metrics unavailable" placeholders; sessions, logs, and
  terminal — which never touch Prometheus — keep rendering.
- 503 `metrics_unavailable` is reserved for the case where the **proxy itself** is broken. A
  down *source* is a degraded 200: "the chart is missing" is a page state, "the app is broken"
  is a status code. This asymmetry gets flipped by accident in implementation — stated here to
  hold the code to it.

---

## 12. Secrets policy

### 12.1 The rule

**Secret values are never returned to the client** on any read path. `ade-agent-keys` holds
`ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`, `OPENAI_API_KEY`, `GH_TOKEN` — credentials for
Anthropic, OpenAI, and a GitHub account with repo scope; handing them to a browser on an ordinary
`GET /config` means every browser extension, proxy log, and screen-share can exfiltrate three
vendors plus GitHub. Hence:

- Default projections return **key name, fingerprint (`sha256` prefix), byte length, and
  last-modified** — nothing else. Uniformly, across `/sessions/{id}/config` (§4.8), the session
  detail's `secretRefs[]` (§4.2), and the users view.
- Fingerprints are computed over the decoded value: they answer "did the value change since
  Tuesday?" without the API ever returning the value.

### 12.2 The reveal

One narrow door:

```http
POST /api/v1/sessions/cmux-dev-0/secrets/anthropic_api_key:reveal
X-Cmxweb: 1

{"reason": "migrating to a new org, need to diff the key"}
```

```json
{"revealed": true, "key": "ANTHROPIC_API_KEY", "value": "sk-ant-…",
 "revealedAt": "2026-12-17T09:41:12Z", "expiresIn": "120s"}
```

Role **A**, `reason` required (min 8 chars, recorded in the audit entry), response
`Cache-Control: no-store`, never inside an ETag'd projection. Each reveal writes an audit row
(§10): actor, key name, reason — no value. The 120s framing is the SPA's contract: the dialog
shows the value with a countdown and a copy button; the server treats every reveal as one-shot.

### 12.3 Leak surfaces to close

The rule is only as good as its worst leak path:

| Surface | Failure | Rule |
|---|---|---|
| **Logs** | request logging echoes the body of a reveal or key write | logs record method/path/actor; bodies logged with redaction by DTO tag |
| **ETags** | ETag over raw Secret data becomes a per-value equality oracle | ETags computed over the **redacted projection** (§1.5) |
| **Error pages** | `validation_failed` echoes the rejected body | error `details` built from the DTO's redacted view — the fingerprint in the error, never the value |
| **Drift view** | comparing live vs committed Secret values renders both | drift compares **fingerprint vs fingerprint**; it says "value changed", never shows values (§4.5) |

The mechanism is a DTO-level tag, not handler-level scrubbing: redaction lives in
`internal/api/dto` where the projection is defined, so new endpoints inherit it instead of
having to remember it.

---

## 13. WebSocket endpoints

Three streams, one handshake convention: GET-upgraded under `/api/v1/ws/`, authenticated by the
same cookie/Bearer as REST (§2), speaking a JSON control plane — every control frame is
`{"v": 1, "type": "<name>", …}`. Text frames carry JSON; exec payloads (§13.3) are raw terminal
bytes and travel on binary **or** text frames. Custom close codes: `4401` auth failed,
`4402` resume token rejected, `4403` role denied, `4409` per-user stream limit hit (§14).

### 13.1 `/api/v1/ws/live` — live state [v1]

The SPA never polls the session list; this stream is why. One connection carries all subscribed
resources (multiplexed — OQ-5); server side is the shared informer set from
[data-flow](data-flow.md), debounced at 2s. Connect: `GET /api/v1/ws/live?resume=&since=`.

1. Server sends `hello` first:
   `{"v":1,"type":"hello","resumeToken":"rt_c81a…","serverTime":"2026-12-17T09:00:00Z","resources":["sessions","drift","audit"]}`
2. Client sends `{"v":1,"type":"subscribe","resources":["sessions"]}` (omitted = all).
3. Server replies with one `snapshot` per resource — the full list in the same shape as the
   REST projection (§4.1) — then streams deltas:

```json
{"v": 1, "type": "delta", "resource": "sessions", "op": "update", "id": "cmux-dev-0", "item": {}, "seq": 48213}
{"v": 1, "type": "delta", "resource": "sessions", "op": "delete", "id": "orca-dev-0", "seq": 48214}
```

4. **Heartbeat:** protocol-level ping every 30s; a client silent for 90s is dropped.

**Resume:** `resumeToken` marks the client's last acknowledged `seq`. On reconnect with
`?resume=rt_…&since=<ts>` the server replays deltas from a ring buffer (per resource: last 500
frames or 5 minutes, whichever fills first); if the buffer no longer covers `since` it sends
snapshots flagged `"resynced": true`. A malformed token closes `4402`; the SPA then reconnects
without resume. The token persists per resource in `sessionStorage` — a phone that locks and
unlocks reconnects mid-stream and loses nothing. Error frame (also the close path):

```json
{"v": 1, "type": "error", "code": "forbidden", "message": "role read-only cannot subscribe to resource audit"}
```

### 13.2 `/api/v1/ws/logs` — log stream [v1]

Connect: `GET /api/v1/ws/logs?session=cmux-dev-0&container=cmuxd&tail=500&since=2026-12-17T08:00:00Z&previous=false`.
The server opens `pods/log` (`follow=true`, `tailLines`, `sinceSeconds` derived from `since`,
`previous` per param) and relays:

```json
{"v": 1, "type": "lines", "container": "cmuxd",
 "lines": [{"ts": "2026-12-17T09:00:01Z", "stream": "stderr", "text": "…"}]}
```

Lines are **batched** (max 200 lines or 250ms, whichever first) — one frame per line is 4,000
frames/minute for a chatty agent and a JSON-parse death spiral in the browser.

- **Container switch mid-stream:** the client sends `{"v":1,"type":"switch","container":"agent"}`.
  The server closes the current `pods/log` read, opens the new one, and answers
  `{"v":1,"type":"switched","container":"agent","position":"tail","since":null}`. `position`
  says whether the new stream starts at live tail or at a `since` boundary. The client connection
  never re-dials — it is independent of the k8s read it bridges.
- **Stream ends:** `{"v":1,"type":"end","reason":"pod_replaced|log_truncated|idle","container":"cmuxd"}`.
  On `pod_replaced` the SPA auto-reconnects with `since=<last ts>` to bridge the gap across the
  new pod.
- **Errors:** `{"v":1,"type":"error","code":"previous_unavailable",…}` when `previous=true` but
  the pod has no previous instance — the SPA falls back to current logs with a toast.

> **The two log-line parsers, and where they still disagree.** `/api/v1/sessions/{id}/logs` (REST)
> and `/ws/logs` (WebSocket) share one line parser: a line that arrives as
> `<RFC3339> <stdout|stderr> <text>` splits into `ts`, `stream`, and `text`. When no parseable
> prefix is present — a line the API server labelled with nothing, or one cut mid-stream — both
> parsers keep the line's whole text as `text`, and the two fields part ways differently.
> **`ts`**: REST leaves it empty, because a tail read's timestamps all come from the line's own
> prefix; WS stamps the server clock, because a socket knows when a line *arrived* even when the
> line itself says nothing. The divergence is deliberate: consumers that sort a live stream by
> `ts` can rely on every WS frame carrying one. **`stream`**: both answer `""` — an unparseable
> line genuinely has no label, and each half leaves the field empty rather than filling it with a
> guess. (An earlier revision of both implementations answered `"stdout"` on the WS side; that was
> a confident guess standing in for a missing label, and since WP66 the two halves agree.)

### 13.3 `/api/v1/ws/exec` — terminal [v1]

The design-heavy one: xterm.js over a WebSocket bridged to the Kubernetes `pods/exec` SPDY
stream. Connect: `GET /api/v1/ws/exec?session=cmux-dev-0&container=cmuxd`.

**Bridge mechanics.** On handshake the server calls `POST /api/v1/namespaces/ade-sandbox/pods/cmux-dev-0/exec?container=cmuxd&stdin=true&stdout=true&stderr=true&tty=true`
over SPDY. The load-bearing parameter is **`tty=true`**: with a TTY the kubelet merges
stdin/stdout/stderr into a **single stream** — exactly what xterm.js needs, since a PTY without
a TTY has no resize and no job control, and separate SPDY streams would have to be
re-multiplexed by the app into one. The bridge is therefore dumb by construction: binary frames
in both directions are raw terminal bytes.

**Frame protocol.** Two frame classes:

| Direction | Binary frames | Text frames |
|---|---|---|
| client → server | stdin bytes | raw stdin text, and `{"v":1,"type":"resize","cols":120,"rows":30}` |
| server → client | terminal output (merged stdout+stderr) | `{"v":1,"type":"exec","pid":"…","startedAt":"…"}` once at attach; `{"v":1,"type":"exit","exitCode":0}` at shell exit |

**Which frame type carries keystrokes: both.** The server accepts stdin on binary *and* text
frames, and the table above now says so instead of naming one: the SPA's xterm.js binding
(`term.onData`) sends keystrokes as text, so a table that allowed only binary described a rule one
of the two implementations does not follow. Making the SPA send binary instead was the rejected
alternative — it would churn a working client to match a rule the server already declines to
enforce, and buys nothing a server accepting both does not. Text that is neither a `resize`
envelope nor stdin is dropped.

**Resize:** the SPA sends `resize` on xterm.js render settle and window resize; the server
translates each into a window change on the exec SPDY stream's terminal-resize channel — no
in-band escape sequences. Resizes arriving before the exec is established are queued and applied
at attach; that race makes naive implementations start every session at 80x24 for one frame.

**Lifecycle.** Detach closes the WebSocket; the SPDY stream behind it stays open. M10
([plan](plan.md#5-feature-inventory-and-phasing)) turned this endpoint from a 1:1 pipe into a
1:N hub: the session object owns the stream, the shell runs under
`tmux -L cmux-<appuser> new-session -A -s <name>` (D4/D5, with `history-limit 20000` set
explicitly — the 2000-line default scrolls away in seconds of a chatty build), and the single
output pump fans to every attached socket. A closed tab drops one viewer; the session ends only
when the shell exits or the Kubernetes side dies — an `exit` frame and a `1000` close on every
remaining socket. A denied `pods/exec` create closes `4403` before any SPDY call; the per-user
concurrent limit (§14) closes `4409`. Every attach/detach writes the §10 audit row.

**`pid` is the session's id (M10 — the third filed spec edit).** The `exec` frame's `pid` was
minted per socket — `exec_<hex>` at every attach, a process id in name only. It is now **the
id of the session's `store.TerminalSessions()` row**: stable for the session's whole life, the
same across every reconnect and every tab, and the same id `/api/v1/terminals/{id}` addresses
(WP106 carries this prose; WP105 carried the change it declares). The terminal's metadata —
name, socket, machine, owner — lives in the store, so `pid` is a durable identity, not a claim
about a process on the machine.

A consequence the UI owes its users (WP107 writes it on the page, here it is filed): a
machine paused to zero replicas (§4.7) **kills its tmux sessions** — hibernate takes the pod,
and the pod takes the server.

**Mobile is read-only in v1**, enforced server-side: for a subject with read-only exec rights
(OQ-1) the server **drops inbound stdin frames** — binary or text, since keystrokes ride either
(see above) — and the UI hides the keyboard affordance.
Server-side matters because "the mobile client doesn't type" is a convention any `websocat`
bypasses — and with `tty=true` there is no read-only exec mode at the k8s level; the app's gate
is the only place this can live.

### 13.4 Spec coverage

The `openapi-check` gate covers the handshake and frame schemas via asyncapi-style extensions
in the `api/` spec (OQ-7), so terminal and log frame shapes are as reviewable as the REST DTOs.

---

## 14. Rate limiting & abuse

Buckets are keyed by **subject** — the cookie session's user or the Bearer token — and each
token gets its own buckets, so a script cannot drain a human's budget and neither can be
drained to hide the other's abuse. Exceeding any limit is 429 `rate_limited` with
`Retry-After` (§1.3).

> **Contract vs code, recorded by WP31, closed by WP40.** `Retry-After` is what the contract promises
> on a 429 and the handlers did not send it — the only 429 the code reaches today is
> `POST /api/v1/login/local`'s (§2.3), and that path wrote the error envelope without the header. The
> spec was the document at fault here only in the sense that it is right and the code was behind it: a
> 429 without `Retry-After` tells a client to back off without saying for how long, which is the half
> of the response the header exists to carry. Filed as a Go fix rather than a spec edit — deleting the
> promise would be the wrong way to reconcile the two. **The Go fix shipped (WP40):** the 429 now goes
> through `writeRateLimited`, and its wait is measured by `auth.LocalUsers.RetryAfter` — the time
> until the oldest live failure leaves the window, delay-seconds, rounded up, never zero. The other
> 429 rows in the spec pick up the header when their limiters land.

| Surface | Limit (default) | Why this limit |
|---|---|---|
| `/ws/exec` concurrent sessions per subject | 2 | Two terminals is generous for two humans; more means a leaked terminal is a leaked fleet. Re-read in M10: the limit counts **sessions**, not sockets — the hub counts session objects, and a socket attaching to a counted session (a second tab on one terminal) consumes nothing; a third session per subject is the 4409 |
| `/ws/logs` concurrent streams per subject | 4 | Log pages open on phones too; generous but bounded |
| Metrics proxy queries | 60/min per subject | The allowlist (§11.2) bounds *what*; this bounds *how often* |
| Local login attempts | 5 per 15min per (username, IP) | Password brute force is the only online attack the local path admits; per-user lockout with audit so one IP cannot lock everyone |
| Mutating API calls | 30/min per subject | Slows a stolen cookie doing config writes; lifecycle actions audit individually anyway |

The two auth paths under limiting: the **Bearer path is script-shaped** (predictable patterns,
no browser, no idle timeout), so its effective limit is the tighter of its own bucket and the
owner's — a spiking token is throttled without dragging its human into the throttle; the
**cookie path** gets the interactive budgets above. Both converge on the same audit actor, so
abuse review (§10) does not care which door was used — the design intent behind "the same
subject, a different door."

---

## 15. Open questions

| ID | Question | Leaning / note |
|---|---|---|
| **OQ-1** | Does `pods/exec` need its own role (or a distinct `terminal` grant) rather than riding on member? | Member-and-above (§9.1) first; split only if audit shows read-only users need supervised shell |
| **OQ-2** | Is `dryRun` global (every mutation accepts it) or per-endpoint opt-in? | Global is uniform and the DTO layer can offer it generically; per-endpoint avoids meaningless dry-runs on idempotent writes |
| **OQ-3** | Which actions are delete-adjacent and therefore 428-confirm-gated (§4.7)? | Scale + host-key regeneration at minimum; restart/rollout exempted? |
| **OQ-4** | Metrics proxy in the app process (`internal/collector`) or a separate deployment? | In-process for v1: one artifact, one auth surface; split only under query load |
| **OQ-5** | WS live stream: one connection multiplexing all resources (§13.1) or one per resource type? | Multiplexed — fewer auth handshakes, one resume token; against: head-of-line blocking between a chatty audit feed and the session list |
| **OQ-6** | Host keys: operational regeneration (§6.3) only, or a stable-host-key design so replacement stops rotating them? | Ship §6.3 in v1; the stable-key fix belongs in its own RFC, like the lease |
| **OQ-7** | Does `openapi-check` cover WebSocket frames (asyncapi extension) or REST only? | Frames in the spec (§13.4) is the stated intent; confirm the gate tooling accepts it |
| **OQ-8** | Lease rotation grace: fixed 15m or a per-lease `grace` parameter (§8.2)? | Fixed default in v1.1; a per-lease knob only if a real rotation workflow demands it |

---

*Endpoints, frames, and error codes defined here are normative for `internal/api`,
`internal/api/dto`, and the generated SPA client. The prose around them is rationale. Where the
two disagree, the spec wins — that is what `openapi-check` enforces.*