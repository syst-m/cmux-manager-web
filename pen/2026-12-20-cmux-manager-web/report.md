# Offensive-security audit — cmux-manager-web

| | |
|---|---|
| Date | 2026-12-20 |
| Auditor | `hacker-man` — offensive, source-first, non-runtime proof |
| Checkout audited | `/home/cmux/workspace/git/wp-hacker-man`, branch `wp-hacker-man`, based on `main` @ `59a36a8` |
| Deployed reference | image `sha256:5ce4a51e290f2228a45fb25e8a630563ffc193e9bcb0ea3d33bf5d56875a4390`, namespace `ade-sandbox`, `https://10.10.111.144/` |
| Proof artefacts | `pen/2026-12-20-cmux-manager-web/proofs/harness_test.go`, `proofs/f05_f06_test.go`, `proofs/run.sh`, `proofs/last-run.txt`, `fuzz/runtimeofsegment.tsv` |
| Verdict | **exploitable with preconditions** |

---

## 1. Executive summary

Attacked: the Go control plane of `cmux-manager-web` (`cmd/cmxweb`, `internal/**`, `deploy/templates`) in
`/home/cmux/workspace/git/wp-hacker-man` at `main` @ `59a36a8`. Source-first: nothing was run and no request was
sent to the live deployment; every finding carries a compiling, passing proof under `pen/.../proofs` that drives the
real packages through their own exported surface (`proofs/run.sh`, captured in `proofs/last-run.txt`).

Ranked:

1. **F-01** `internal/auth/oidc.go:335` — `Verify` never checks the `id_token` signature, and the `iss`/`exp` checks
   are gated on the *claim* being present, so a token that omits them passes; `groups` then decides the role
   (`oidc.go:375` → admin). Preconditioned by the deployed `REPLACE-ME` client secret, so today's adversary is a
   malicious/malfunctioning upstream IdP or a MITM on the IdP link — not an arbitrary LAN client.
2. **F-02** `internal/api/login.go:36` → `:90` → `:94` — `returnTo` goes from the query string into the callback's
   `Location` header unvalidated; chained with F-01 it delivers a freshly minted admin session to `https://evil/`.
3. **F-03** `internal/api/login.go:140` — the first `X-Forwarded-For` entry is trusted unconditionally, so the
   5-per-15m local-password budget is keyed on attacker-chosen text: 40 spoofed addresses × 5 attempts = 200 free
   guesses before the limiter saturates.
4. **F-04** `internal/collector/prometheus.go:233` — `io.ReadAll` on the upstream body with no limit (a 5 MiB
   response measured 68.5 MB allocated, ratio 13.7), plus an uncapped cache keyed on path+query (`prometheus.go:199`,
   `cache.go:44`) — one read-only caller can grow a single-replica pod.

**Worst chain:** F-01 + F-02 — one forged JWT at `/login/callback` yields an admin session *and* a redirect to an
attacker origin (proved end-to-end in `TestF02`). **Verdict: exploitable with preconditions** — F-02, F-03, F-04 and
F-09 are exploitable now by an unauthenticated or read-only caller; F-01 needs a JWT to reach the callback, which the
`REPLACE-ME` client secret currently blocks on the live box, so its severity is gated on the IdP path being fixed.

---

## 2. Scope & method

**In scope.** `cmd/cmxweb`, `internal/api` (+ `internal/api/dto`), `internal/auth`, `internal/collector`,
`internal/kube`, `internal/store`, `deploy/templates/**`, `deploy/plain-yaml/**`, `api/openapi.yaml` as the surface
enumeration, and `web/src` as a sink scan (what the SPA can be made to render).

**Out of scope.** The committed `web/dist` bundle internals (React/`react-dom` themselves), the Playwright specs,
`docs/**` prose except where it settles a config question, and the live deployment — which was never contacted. No
docker-dependent step was run (`docker` is absent on this box, so `make image` cannot run and `make lint-go` is
unreliable there).

**Method.** The five-step source-first loop: surface discovery (every entry point where untrusted bytes arrive: the
46 paths in `api/openapi.yaml` plus `/`, `/assets/`, `/metrics`, `/login`, `/login/callback`; plus env/config, the
mounted Secrets, and cluster data from the informer), reachability (untrusted entry → sink, or no finding), primitive
(named per finding), non-runtime proof, then composition (the chain above).

**The proof harness.** `proofs/harness_test.go` + `proofs/f05_f06_test.go`, `package proofs`, 9 test functions and
90 test/subtest lines, all passing:

```
$ ./pen/2026-12-20-cmux-manager-web/proofs/run.sh
ok  github.com/syst-m/cmux-manager-web/pen/2026-12-20-cmux-manager-web/proofs  0.365s
```

The tests import the real packages (`api.NewRouter`, `auth.New`, `auth.NewOIDCRP`, `auth.TokenStoreFromSecretData`,
`collector.New`, `kube.NewWithClientset`) and drive them through their exported surface; the only fakes are the seams
the repo itself documents — `k8s.io/client-go/kubernetes/fake` behind `kube.NewWithClientset`, and
`collector.Config.Transport` (documented at `internal/collector/prometheus.go:61` as the test seam). No server is
started, no port is opened, nothing in the repo is mutated (writes go to `t.TempDir()`). Because the harness compiles
`internal/api`, `internal/auth`, `internal/collector` and `internal/kube` from this worktree, it also confirms those
packages build here — the brief's `make e2e` / `go test ./...` green state was taken as given, not re-run.

**Corrections to the brief.**

1. The deployed **client id is not `REPLACE-ME`**: `deploy/templates/10-config.yaml.tmpl:65` sets
   `client_id: cmux-manager-web` (mirrored at `deploy/plain-yaml/10-config.yaml:65`). The literal `REPLACE-ME` is the
   **OIDC client secret** (`10-config.yaml.tmpl:140`, `plain-yaml/10-config.yaml:150`). This matters for F-01's
   preconditions: the secret is what makes freeidp answer `invalid_client`, which is why no real `id_token` currently
   reaches `Verify` on the live box.
2. **Cross-namespace RBAC reach is unverified from this box** — the kube context here is namespace-scoped, so the
   question "can this SA token read anything outside `ade-sandbox`" is answered by reading `deploy/templates/00-rbac.yaml.tmpl`
   (it grants a namespace-scoped `Role`, not a `ClusterRole`) and marked unverified rather than asserted. See F-11.
3. **`.gitignore` does not list `pen/`.** The role has no `Edit` tool and cannot fix it; flagged here instead. The
   file lists Go/Node/Playwright/editor/env rules and `!web/dist/`, but not `pen`, so the audit workspace will show up
   as untracked/committed content in the repo (this commit is the first instance).
4. **NPU.** The gateway MCP tools (`mcp__halogen-npu__decide`, i.e. `decision-score` / `decision-verify`) were not
   present in this session's tool list, so severity was rated by judgment on a fixed scale (below) and the report was
   self-verified by re-reading every cited line after drafting. The scale: 8-10 = unauthenticated RCE/credential
   theft with no preconditions; 7 = auth bypass or credential-class exposure with one precondition; 5-6 = Medium,
   exploitable with real preconditions or a bounded blast radius; 3-4 = Low, information disclosure or a control gap;
   1-2 = Info, a correctness quirk with a security edge.

---

## 3. Use cases / attack scenarios

| # | Adversary | Wants | Path | Gets |
|---|---|---|---|---|
| A1 | Unauthenticated network client (LAN or in-cluster — the app has no IP allowlist) | a victim's session | Lures a victim to `GET /login?returnTo=https://evil/` (`login.go:36`, open group `routes.go:70`) → the callback 302s the browser, **with the fresh `cmxweb_session` cookie set**, to the attacker origin (`login.go:90-94`) | session fixation on an attacker-chosen return path; with F-01, a full session the attacker minted themselves |
| A2 | Malicious or malfunctioning upstream IdP, or a MITM on the IdP link | admin on the console | Any JWT with `iss`/`aud`/`exp` shaped to pass `Verify` (`oidc.go:335-355`) is accepted without a signature check; `groups: ["freeidp.admin"]` → `RoleAdmin` (`oidc.go:375`) | admin: config writes (`routes.go:123`), user/role mutation (`routes.go:134`), secret reveal (`routes.go:116`), `pods/exec` (`routes.go:147`) |
| A3 | Password-guesser against the one local account | guess the local password | `POST /api/v1/login/local` (open, `routes.go:77`) → `clientIP(req)` takes the attacker's own `X-Forwarded-For` as the rate-limit key (`login.go:140`, used at `:111`) | unlimited guesses: the 5-per-15m budget is per attacker-chosen key, and each spoofed key is a new map entry (`local.go:258-266`) |
| A4 | Authenticated read-only caller | memory pressure on a single-replica control plane | `GET /api/v1/query_range?query=…&time=…` (`routes.go:142`, read-only) → `query.go:58` → `collector.QueryRange` (`prometheus.go:178`) → `do` (`:198`) → `fetch` → `io.ReadAll(resp.Body)` (`:233`) → cached forever under a caller-varying key (`:199`, `cache.go:44`) | ~13.7 bytes of heap per upstream byte (measured), one new cache entry per distinct query, no eviction cap |
| A5 | Anyone who can create a pod in `ade-sandbox` | inject strings every caller renders | A pod named `orca-x;curl evil` (or with that as its `app.kubernetes.io/name` label) → `podConnect` interpolates `pod.Name` unescaped into the ws URL (`sessions.go:378`) and `Status.PodIP` into the ssh target (`:373`) | a URL/ssh string in every caller's session list whose content came from the pod author; today no XSS sink consumes it (see 4b), tomorrow the terminal does |
| A6 | Someone who compromises the container or reads the projected SA token | every Secret in the namespace | The projected token (`30-deployment.yaml.tmpl:62`) carries a Role with `get` on all `secrets` (`00-rbac.yaml.tmpl`), while the code path only ever needs a fingerprint (`sessions.go:463-503`) | raw values of all namespace Secrets, not just the console's own |

---

## 4. Actionable findings

| ID | Sev | Score | Location | Primitive in one line |
|---|---|---|---|---|
| F-01 | High | 7.5 | `internal/auth/oidc.go:335-355` | `id_token` signature never verified; `iss`/`exp` checks skippable by omitting the claim |
| F-02 | High | 7.0 | `internal/api/login.go:36` → `:90` → `:94` | open redirect: `returnTo` from query string to `Location` header, unvalidated |
| F-03 | Medium | 6.0 | `internal/api/login.go:140-150` (used at `:111`) | unconditional `X-Forwarded-For` trust → attacker-controlled rate-limit key |
| F-04 | Medium | 5.5 | `internal/collector/prometheus.go:233`, `:199`; `cache.go:44-57` | unbounded upstream read + uncapped cache cardinality |
| F-05 | Medium | 5.5 | `internal/auth/oidc.go:117-132` | `NewOIDCRP` discards the `caPool` error, contradicting its own doc; the CA pin silently becomes the system pool |
| F-06 | Medium | 5.0 | `internal/auth/token.go:137-165`; `internal/auth/local.go:168-175` | insecure default (CWE-1188): every API token / local account is admin unless `admin-role` says otherwise — and the shipped Secret never sets it |
| F-07 | Medium | 5.0 | `internal/api/routes.go:147` + `internal/api/ws.go:51` + `internal/kube/write.go:258` + `internal/api/audit.go:87` | rule 5's audit half is unimplemented, and auditing is per-handler opt-in rather than router-enforced |
| F-08 | Low | 4.0 | `internal/store/memory.go:232-246`, `:249-272` | unbounded audit-store growth + O(n) allocation per list call |
| F-09 | Low | 3.0 | `internal/api/middleware.go:60-69` (`api.HeaderRequestID`, `response.go:41`) | client-supplied request id reflected verbatim into the response header |
| F-10 | Low | 3.5 | `internal/api/response.go:196-200`; `internal/collector/prometheus.go:398-400`, `:407-416`; `internal/api/query.go:158` | verbose error paths (CWE-209): internal URLs and upstream response text reach a read-only caller |
| F-11 | Low | 4.0 | `deploy/templates/00-rbac.yaml.tmpl` (vs `internal/api/sessions.go:463-503`) | RBAC over-grant: `get` on every Secret in the namespace for a code path that needs a fingerprint |
| F-12 | Info | 2.0 | `internal/api/sessions.go:273-291`, `:369-380` | classifier quirks + two unescaped interpolations of cluster data into rendered strings |

### F-01 · High (7.5) · `internal/auth/oidc.go:335-355` — the `id_token` signature is never verified

**Primitive.** Authentication bypass via an unverified assertion (CWE-347, missing cryptographic-signature
verification) → the caller chooses `sub`, `email` and `groups`, and `groups` chooses the role.

**Path.** `GET /login` (open, `routes.go:70`) → `handleLogin` (`login.go:29-36`) → `OIDC.BeginLogin` mints a state
(`oidc.go:201-218`) → browser bounces to the IdP → `GET /login/callback?code=…&state=…` (open, `routes.go:71`) →
`handleLoginCallback` (`login.go:75-96`) → `TakeState` (`oidc.go:221-233`) → `Exchange` (`oidc.go:296-328`) →
`Verify` (`oidc.go:335-355`) → `Subject` (`oidc.go:358-369`) → `RoleFromGroups` (`oidc.go:375-382`) →
`Sessions.Issue` (`session.go:105`). `Verify` decodes the payload (`decodeJWTPayload`, `oidc.go:386-407`) and returns;
the signature segment is parsed and never read. The code documents this itself as an M2 stub (`oidc.go:330-334`:
"the JWKS signature is not yet verified — M3 adds the key fetch"), which makes it a *known* gap — the finding is that
the shipped binary still accepts unsigned assertions and that the surrounding checks have holes.

**Proof.** `proofs/harness_test.go:TestF01_OIDCIdTokenSignatureNotVerified` — a 10-case table run against the real
`Verify`. Every accepted token carries the signature `Z2FyYmFnZQ` ("garbage"), which the code never reads:

- `RS256` header + garbage signature → **accepted**; `alg:none` + empty signature → **accepted**; `HS256` header +
  garbage → **accepted** (the header's `alg` is never consulted, so `none` is not rejected either).
- `iss` omitted → **accepted** (the check is `if claims.Issuer != "" && …`, `oidc.go:340` — omitting the claim skips
  it). `exp` omitted → **accepted** (`if claims.ExpiresAt > 0`, `:348` — a token with no expiry never expires).
- `aud` omitted → **rejected** — the asymmetry worth knowing: that check is gated on the *config*
  (`if rp.cfg.ClientID != ""`, `:344`), not on the claim, so it cannot be skipped by omitting the claim. A second RP
  with an empty `ClientID` accepts `aud: "a-different-client"`, so the skip is real for a config that omits the id.
- Wrong `iss`, wrong `aud`, past `exp`, empty `sub` → all correctly rejected.
- `RoleFromGroups(["freeidp.admin"])`, `(["admin"])`, `(["FREEIDP.Admin"])` → `RoleAdmin` (`oidc.go:375-382`), so the
  forged `groups` claim is what buys the role.

**Impact.** Whoever controls the token controls the identity, and `groups` controls the role. Combined with F-02 the
attacker also controls where the browser goes afterwards.

**Preconditions.** The attacker needs (a) a live single-use `state` — trivially self-minted via `GET /login`, which is
in the open group — and (b) a JWT whose `iss` equals the configured issuer, whose `aud` includes the configured
`client_id`, and that is unexpired. On the live box, (b) is currently blocked for an arbitrary client: the deployed
`oidc-client-secret` is the literal `REPLACE-ME` (`deploy/templates/10-config.yaml.tmpl:140`), so freeidp answers
`invalid_client` and the exchange never returns a token. The realistic adversaries are therefore one who controls or
can forge the IdP's output (a malicious/malfunctioning upstream, or a MITM on the IdP link — see F-05 for why the CA
pin is weaker than documented), and any *other* client of the same IdP whose tokens carry the same `iss`/`aud` shape.

### F-02 · High (7.0) · `internal/api/login.go:36` → `:90` → `:94` — open redirect on `/login/callback` (CWE-601)

**Primitive.** Open redirect: an attacker-supplied absolute URL becomes the callback's `Location` value, so the
`Set-Cookie: cmxweb_session=…` response is delivered to an origin the attacker names.

**Path.** `handleLogin` reads `req.URL.Query().Get("returnTo")` and passes it verbatim to `BeginLogin`
(`login.go:36`) → stored as `LoginState.ReturnTo` (`oidc.go:213`) → on callback, `target := st.ReturnTo`
(`login.go:90`) → `w.Header().Set("Location", target)` (`login.go:94`) → `302`. No scheme check, no allowlist, no
"must start with a single `/`".

**Proof.** `proofs/harness_test.go:TestF02_OpenRedirectAndAdminSessionFromUnsignedToken` — a full chain proof against
a real `auth.Config{Auth: "both"}` + `api.NewRouter`, with an `httptest` IdP standing in for freeidp's token endpoint:

1. `GET /login?returnTo=https://evil.example/steal` → parse the `state` out of the 302 to the IdP.
2. `GET /login/callback?code=…&state=…` → the IdP answers with a **forged, unsigned** `id_token`
   (`iss: https://10.10.111.140`, `aud: cmux-manager-web`, `sub: attacker`, `groups: ["freeidp.admin"]`).
3. Asserts: `302`, `Location: https://evil.example/steal`, `Set-Cookie: cmxweb_session=…` present, the token endpoint
   hit exactly once, and a replayed callback → `401 invalid_state` (single-use `state` holds).
4. Then `GET /api/v1/me` with that cookie → `role: "admin"`, `source: "oidc"`; `GET /api/v1/users` → `200` — the
   privilege actually gained, not just asserted.

**Impact.** Standalone (F-01 fixed): a phishing primitive — the attacker's link ends at their own origin with a
session-bearing redirect, and the console has no other place a caller-supplied URL enters the response. Chained with
F-01 it is the delivery mechanism for a forged admin session.

**Preconditions.** The victim must follow an attacker-supplied `/login?returnTo=…` URL. The SPA's own login link is
static (`web/src/api/client.ts:267` `loginUrl: () => '/login'`, used at `web/src/pages/Login.tsx:73` — the only
dynamic `href` in the app), so the attacker supplies the URL directly rather than finding an injection point in the
app. That is exactly the open-redirect threat model.

### F-03 · Medium (6.0) · `internal/api/login.go:140-150`, used at `:111` — `X-Forwarded-For` trusted unconditionally (CWE-348)

**Primitive.** Header trust: the client picks the key the rate limiter keys on, so the budget is per
attacker-chosen-value rather than per source address.

**Path.** `handleLoginLocal` (`login.go:104-118`) → `ip := clientIP(req)` (`:111`) → `clientIP` returns the first
`X-Forwarded-For` entry whenever the header is present (`:141-144`), only falling back to `RemoteAddr` when it is
absent → `Local.AllowAttempt(body.Username, ip)` (`:112`, `local.go:239-255`). The header is trusted with no trusted-proxy
CIDR check, even though the comment at `:138-139` explains the intent (the Deployment sits behind a Service, so a
pod-local address would collapse every caller into one key).

**Proof.** `proofs/harness_test.go:TestF03_XFFDefeatsLoginRateLimit`, four sub-tests against the real router with
`auth.Config{Auth: "both"}` and a bcrypt `MinCost` local user:

- Fixed source address, no XFF → `401 401 401 401 401 429 429` — the documented 5-per-15m budget works as specified.
- 12 attempts, each with a different spoofed `X-Forwarded-For` → **all 401, never 429**: 12 free guesses where the
  budget allows 5.
- 12 attempts sharing one XFF value → `429` on the 6th (the limiter works when the key is constant).
- 40 spoofed addresses × 5 attempts = 200 requests, all 401; then all 40 addresses return `429` — the key space is
  caller-controlled and uncapped, so the attacker's cost per extra guess window is one header value.

**Impact.** The per-(username, IP) budget is the *only* defence against password guessing for local accounts (there is
no account lockout and no CAPTCHA). With XFF spoofing, the effective budget for one username is
`5 × (number of distinct values the attacker is willing to send)`. Secondary effect: `RecordFailure`
(`local.go:258-266`) inserts a map entry per distinct `"username|ip"` key and prunes only lazily per key, so the
spoofing also grows `attempts` unboundedly — the same class as F-04 and F-08.

**Preconditions.** None beyond network reachability — `/api/v1/login/local` is in the open group (`routes.go:77`) and
`--auth` never gates it. Note the blast radius is bounded: `clientIP` has exactly one consumer (this limiter), so the
spoofed value does not reach the audit actor or any allowlist.

### F-04 · Medium (5.5) · `internal/collector/prometheus.go:233`, `:199`; `internal/collector/cache.go:44-57` — unbounded upstream read + cache cardinality (CWE-770)

**Primitive.** Allocation without limits: the response body from the upstream is read in full with no cap, and every
distinct query string becomes a permanent cache entry.

**Path.** `GET /api/v1/query_range?query=…&start=…&end=…` (app group, read-only, `routes.go:142`) → `handleQueryRange`
(`query.go:58`) → `collector.Client.QueryRange` (`prometheus.go:178`) → `do` (`:198`), which computes
`key := path + "?" + q.Encode()` (`:199`) → cache miss → singleflight → `fetch` (`:214`) → `body, err :=
io.ReadAll(resp.Body)` (`:233`, no `io.LimitReader`) → `promResponse` (`:283`) → `Result` (`:299`) → `cache.put`
(`cache.go:44-57`, write-then-sweep, no entry cap).

**Proof.** `proofs/harness_test.go:TestF04_UnboundedUpstreamRead`, using the documented
`collector.Config.Transport` seam (`prometheus.go:61`) so the upstream is a counting `http.RoundTripper`:

```
harness_test.go:705: upstream body 5000062 bytes → 68565160 bytes allocated (ratio 13.71)
```

(a 40 000-sample vector body; measured with `runtime.ReadMemStats` around one `Query` call, so the figure includes
JSON decoding — `io.ReadAll` alone accounts for ≥ the body size, which is the part that is unbounded by construction).
The same test then issues 60 distinct `?time=` values → exactly 60 upstream calls, and replays all 60 → still 60
calls, proving each distinct query is cached and reused; `cache.put` has no entry cap, only TTL sweeping
(`cache.go:44-57`), so the entry count is bounded only by how many distinct queries a caller emits.

**Impact.** The asymmetry is the finding: **inbound** bodies are capped (`maxRequestBytes = 1 << 20`,
`response.go:30`, with the single-replica rationale written in the comment above it) while the **upstream** read is
not. A read-only caller — the lowest role the console has — can turn a 5 MiB upstream response into ~68 MB of heap,
and can keep every variant resident. On a single-replica distroless pod whose liveness probe is HTTP-only, that is one
step from an OOMKill and a full console outage.

**Preconditions.** Any authenticated caller (read-only suffices) with a reachable Prometheus; the amplification factor
depends on how large the upstream lets a response get.

### F-05 · Medium (5.5) · `internal/auth/oidc.go:117-132` — `NewOIDCRP` swallows the CA-bundle error

**Primitive.** Insecure fallback in a security control: every CA-bundle failure mode other than "no bundle
configured" silently replaces the pinned trust anchor with the system root pool, and the constructor cannot report it.

**Path.** The doc comment (`oidc.go:117-119`) promises: "A config with no CA bundle falls back to the system pool
rather than skipping verification; **an unreadable bundle is a construction error surfaced by New**, not a silently
weakened client." The constructor (`oidc.go:120`) returns only `*OIDCRP` — it has no error to surface — and its body
discards the one it gets: `if pool, err := caPool(cfg.CABundle); err == nil && pool != nil { … }` (`:127-132`).
`auth.New` (`auth.go:278`) builds the RP as `OIDC: NewOIDCRP(cfg.OIDC)` and therefore also cannot propagate a failure.

**Proof.** `proofs/f05_f06_test.go:TestF05_CABundleErrorSwallowed` — three sub-tests:

- A readable PEM (generated in-test) → `rp.Client().Transport` is an `*http.Transport` with a non-nil
  `TLSClientConfig.RootCAs` and `MinVersion == tls.VersionTLS12` — the pin is installed, as documented.
- An unreadable path (`caPool` → `read CA bundle: no such file`) → `rp.Client().Transport == nil`, i.e. the default
  transport with the **system** pool, and no error anywhere.
- A file with no certificates (`caPool` → `contains no certificates`) → same.
- Plus the assertion that makes it a finding rather than a style note: the *configured-but-unreadable* client and the
  *unconfigured* client are indistinguishable by inspection, so a caller cannot tell "no pin" from "pin configured but
  unreadable" — the exact thing the doc says is not allowed.

**Impact.** The type's own header (`oidc.go:20-27`) states the CA bundle "is the entire trust anchor (self-signed
cert), which is why the client builds a pool from the file instead of setting `InsecureSkipVerify`: skipping
verification makes the issuer check decorative." With a self-signed issuer, the practical failure mode of a broken
bundle is loud (the exchange fails TLS), so this is not an active live weakness today. The class of bug matters: for
any issuer whose cert chains to a public CA, a malformed bundle silently widens trust to *every* CA on the system,
which is precisely the precondition that turns F-01's "MITM on the IdP link" adversary into a working one.

**Preconditions.** A malformed, unreadable, or certificate-less `--oidc-ca` file — e.g. the same class of
manifest-vs-reality divergence that `docs/deploy-log.md` records for four other manifest fields.

### F-06 · Medium (5.0) · `internal/auth/token.go:137-165` and `internal/auth/local.go:168-175` — API tokens and local accounts default to admin (CWE-1188)

**Primitive.** Insecure default: an unspecified role resolves to the most privileged one.

**Path.** `TokenStoreFromSecretData` (`token.go:137`) reads `admin-token`, then `role := RoleAdmin` (`:147`) and only
overrides it if the Secret carries `admin-role` (`:148-153`). The shipped Secret defines `oidc-client-secret` and
`admin-token` and **no `admin-role` key** (`deploy/templates/10-config.yaml.tmpl:140-141`; mirrored at
`deploy/plain-yaml/10-config.yaml:149-150`), so any token an operator puts there is admin. `LoadSecretData`
(`local.go:144`) repeats the pattern for local accounts (`role := RoleAdmin` at `:168`).

**Proof.** `proofs/f05_f06_test.go:TestF06_APITokenRoleDefaultsToAdmin` — four sub-tests: a Secret with only
`admin-token` + `admin-username` → `Lookup` returns `RoleAdmin`; adding `admin-role: read-only` → `RoleReadOnly` (so
the fix is a config line, not a code change); the shipped empty `admin-token: ""` → an empty store and
`ErrUnauthenticated` (which is why this is latent on the live box, not active); and the local-account path carries the
same default.

**Impact.** A bearer token minted for a read-only automation (a CI job polling `/api/v1/sessions`) also authorises
`PUT /api/v1/config/env/{key}` (`routes.go:123`, admin), `PUT /api/v1/users/{id}/role` (`routes.go:134`), and
`POST /api/v1/sessions/{id}/secrets/{key}:reveal` (`routes.go:116`) — the endpoints rule 6 exists to gate. Tokens are
the credential most likely to be copied into a pipeline script.

**Preconditions.** An operator must set `admin-token` (it ships empty). The default is the bug; the empty shipped
value is what keeps it from being live today.

### F-07 · Medium (5.0) · `routes.go:147` + `ws.go:51` + `kube/write.go:258` + `audit.go:87` — rule 5's audit half is unimplemented, and auditing is opt-in

**Primitive.** Missing control: the console's own rules make `pods/exec` write-equivalent and require every exec to be
audited, but nothing in the router enforces auditing, and the exec path that would be audited is a stub.

**Path.** Rule 5 has two halves and only one is implemented:

- *Role-gated*: `GET /api/v1/ws/exec` is `GroupApp` / `RoleMember` (`routes.go:147`) — correct, and asserted in the
  proof.
- *Every exec audited*: the handler is `func (r *Router) handleWSExec(w http.ResponseWriter, req *http.Request) {
  notImplemented(w, req) }` (`ws.go:51`) — a 501, whose own comment lists the missing pieces including "the
  attach/detach audit rows §13.3 requires". The non-WebSocket exec path, `kube.Client.Exec`
  (`internal/kube/write.go:258`), documents `ExecRequest.Actor` as required by "cmxweb_exec_sessions{actor} **and the
  audit record**" and then emits only metrics (`metrics.ExecSessions`, `metrics.ExecDurationSeconds`) — no audit row.
- The general mechanism is per-handler opt-in: `recordAction` (`internal/api/audit.go:87`) is called from exactly five
  places — `leases.go:70`, `leases.go:149`, `leases.go:185`, `users.go:188`, `users.go:217`. Every other write
  handler (`config/env/{key}`, `config/files/{name}`, `sessions/{id}/restart|rollout|scale`,
  `sessions/{id}/keys/authorized`, `keys/host:regenerate`) can perform a mutation without producing an audit event,
  and nothing at the router level would notice.
- Rule 6's counterpart is also unimplemented: `handleSessionSecretReveal` (`sessions.go:164`) is `notImplemented`, so
  the "explicit, audited reveal endpoint" the rule promises has no handler yet — the fingerprint-only surface
  (`sessions.go:463-503`) is currently the whole story, which is the safe direction but not the rule as written.

**Proof.** `proofs/harness_test.go:TestEvidence_AuthTableAndSessionKindChecks` asserts the route-table half (21
`Lookup` cases including `GET /api/v1/ws/exec` → app/member, and `POST /api/v1/sessions/cmux-dev/secrets/ssh:reveal` →
app/admin). The rest is cited source: the five `recordAction` call sites (grep-verifiable), `ws.go:51`, and
`kube/write.go:258`'s metrics-only body.

**Impact.** The pattern is the risk: auditing being a call inside a handler means the next write endpoint that forgets
it is silently unaudited, and there is no test or startup check that would tell anyone. For a product whose stated
control model is "the terminal is role-gated and every exec is audited", shipping the gate without the audit is a
half-implemented control — and the deploy log's own history (four manifest corrections found by breaking the live
deploy) argues for making the control structural.

**Preconditions.** None — this is a gap in the shipped code, not a conditional exploit.

### F-08 · Low (4.0) · `internal/store/memory.go:232-246`, `:249-272` — unbounded audit-store growth, O(n) per list

**Primitive.** Allocation without limits (CWE-770), second instance of the class.

**Path.** `MemoryAudit.Append` (`:232-246`) does `a.events = append(a.events, ev)` with no cap, no rotation and no
TTL; `List` (`:249-272`) allocates `matching := make([]logx.AuditEvent, 0, len(a.events))` (`:256`) on **every**
call, then slices a page out of it — so `GET /api/v1/audit` (`routes.go:138`, admin) costs O(total events) per page
fetched, not O(page size).

**Impact.** Every audited action (see F-07's five call sites) grows the process heap permanently; the cost of reading
the audit log grows with it. Bounded today only because the app writes few audit events; it becomes the same failure
class as F-04 on a single-replica pod once leases and users are in active use.

**Preconditions.** A store-backed deployment (`r.deps.Store != nil`; with a nil store `recordAction` returns early,
`audit.go:88-90`).

### F-09 · Low (3.0) · `internal/api/middleware.go:60-69` — the client's request id is reflected verbatim (CWE-116)

**Primitive.** Header reflection: an arbitrary client-supplied string is echoed back in the response with no length
cap and no character validation.

**Path.** `Router.Handler()` = `withAccessLog(logger, withRequestID(mux))` (`router.go:147`) → `withRequestID`
(`middleware.go:60-69`) reads `HeaderRequestID` and, if the client sent one, uses it verbatim:
`w.Header().Set(HeaderRequestID, id)` (`:66`). The constant is `api.HeaderRequestID = "X-Cmxweb-Request-Id"`
(`response.go:41`); `newRequestID` (`middleware.go:34-40`) mints `req_` + 8 hex chars when the header is absent.

**Proof.** `proofs/harness_test.go:TestF09_RequestIDReflection`:

- A 300-character `X-Cmxweb-Request-Id` is echoed **verbatim** (no truncation); a generated id is 12 bytes
  (`req_` + 8 hex), so the ceiling on the echoed value is the client's, not the server's.
- A CRLF-bearing value (`a\r\nX-Injected: yes`) is **not** response splitting: `resp.Write` serialises it as
  `X-Cmxweb-Request-Id: a  X-Injected: yes` — exactly one header line, with Go folding the CR/LF into spaces. The
  injected text is folded into the value, so a downstream log viewer or proxy UI sees attacker text inside a
  server-controlled header.
- Also documented from the same file: the access log (`middleware.go:124-140`) logs method, path, status, bytes,
  duration, actor and actor_mode — but **not** `request_id`, so the id the API returns cannot be correlated with the
  log line it is documented to correlate with (`response.go:39-40` says the header exists so "a client that got a bare
  200 can still correlate the call with the audit log"). Two constants name two different headers for the same
  concept: `api.HeaderRequestID` = `X-Cmxweb-Request-Id` (`response.go:41`) vs `auth.HeaderRequestID` =
  `X-Request-Id` (`session.go:20`); the middleware uses the api one.

**Impact.** Ceiling is a poisoned log line or a proxy/console UI showing attacker-controlled text, not code execution —
`web/src` has no HTML-injection sink that consumes it (see 4b).

**Preconditions.** Any client that sends the header — including an attacker crafting a request to any endpoint, open or
gated (the header is echoed on 401 and 404 responses too, per `middleware.go:61`).

### F-10 · Low (3.5) · `response.go:196-200`, `prometheus.go:398-400`, `:407-416`, `query.go:158` — verbose error paths (CWE-209)

**Primitive.** Information disclosure through error text.

**Path.** `WriteAuthError` (`response.go:196-200`) ends in
`WriteError(w, r, auth.Status(err), auth.Code(err), err.Error(), nil)` — for any non-auth error the raw internal
message becomes the response body's `message`. On the collector side, `UpstreamError.Error()`
(`prometheus.go:398-400`) formats `collector: query %s against %s: %v` with the **upstream URL** and the cause, and
`Reason()` (`:407-416`) carries up to 256 bytes of the upstream's response text into the `degraded.reason` field of an
otherwise-200 response (`query.go:158` `writeQueryError`).

**Proof.** `proofs/harness_test.go:TestF04_UnboundedUpstreamRead` includes a 500-from-upstream case asserting the
returned type is `*collector.UpstreamError`, that `Error()` names the upstream URL, and that `Reason()` is
`"prometheus answered 500 …"` capped at 256 bytes — i.e. the exact text a read-only caller receives.

**Impact.** To a read-only caller: the internal Prometheus URL (topology the SPA does not need), the query echo, and a
slice of upstream response body. Low, but it is the kind of leak that turns a second finding into a chain (an attacker
reading the Prometheus URL can target it directly if it is reachable).

**Preconditions.** Any error path reachable by an authenticated caller.

### F-11 · Low (4.0) · `deploy/templates/00-rbac.yaml.tmpl` — `get` on every Secret in the namespace for a fingerprint-only code path

**Primitive.** RBAC over-grant: the permission is wider than any code path that uses it.

**Path.** The Role grants `secrets` `get`/`list`/`watch` across `ade-sandbox` (alongside `pods`, `pods/exec`,
`pods/log`, etc.), bound to a dedicated ServiceAccount — `serviceAccountName: cmx-manager-web`
(`30-deployment.yaml.tmpl:62`), with SA/Role/RoleBinding all named `cmux-manager-web` (`00-rbac.yaml.tmpl:34-36`,
`:71`, `:107`, `:122`). The code path that consumes secrets derives only a fingerprint: `sessions.go:463-503` builds
`dto` fields for `sha256:` fingerprint, byte length and last-modified, and the raw value is only ever returned by the
explicit reveal endpoint (`routes.go:116`, admin — currently a 501, `sessions.go:164`).

**Impact.** The projected token in the pod authorises reading the **raw value** of every Secret in `ade-sandbox`, not
just the console's own — so a container compromise (or anyone who can read the projected token off a mounted volume)
harvests every other workload's credentials in that namespace. The dedicated SA bounds the blast radius to
container-compromise scope: no other workload shares this identity. **Cross-namespace reach is unverified from this
box** (the kube context here is namespace-scoped): the template grants a namespaced `Role`, not a `ClusterRole`, which
is the correct shape, but that is a reading of the YAML, not a live check.

**Preconditions.** Container compromise or SA-token theft. Not reachable by an ordinary API caller, whose access is
mediated by the code, not by RBAC.

### F-12 · Info (2.0) · `internal/api/sessions.go:273-291`, `:369-380` — classifier quirks and two unescaped interpolations

**Primitive.** Untrusted cluster data interpolated into rendered strings without encoding (CWE-20 / CWE-74); plus
three correctness quirks in the classifier the brief asked to be fuzzed.

**Path.** `runtimeOfSegment` (`:273-291`) cuts the input at the first `-` and accepts only the exact lowercase strings
`cmux` and `orca`; `podRuntime` (`:293`) prefers the `app.kubernetes.io/name` label and consults the image base only
when the label is absent, excluding the manager's own pod by exact name (`managerName`, `:265`); `podConnect`
(`:369-380`) builds `ssh := fmt.Sprintf("cmux@%s:%d", pod.Status.PodIP, cmuxSSHPort)` (`:373`) and
`ws := fmt.Sprintf("http://%s.%s.svc.cluster.local:%d", pod.Name, pod.Namespace, orcaWSPort)` (`:378`) — both
interpolations unescaped.

**Proof.** `proofs/harness_test.go:TestF12_RuntimeClassifierCorpus` over a 22-pod corpus (mirrored in
`fuzz/runtimeofsegment.tsv`) loaded into one fake clientset and read back through one authenticated
`GET /api/v1/sessions`. The brief's named inputs and what they actually do:

| Input | Result | Why it matters |
|---|---|---|
| `cmux-dev`, `orca-ml` | `cmux` + `cmux@10.42.0.11:2222`; `orca` + `http://orca-ml.…:6768` | the normal cases hold |
| `CMUX-x` | no runtime, no ssh | the comparison is case-sensitive, so an upstream that labels `CMUX-` loses both the runtime **and** the connect endpoint |
| `cmux;rm -rf /` (label) | no runtime, no ssh | the cut yields the segment `cmux;rm`, which is not `cmux` — so shell metacharacters after the prefix *remove* the ssh string rather than being injected into it |
| `orca;X` (label) | no runtime, no ws | same rule |
| `orca-x;curl evil` (name, label `orca-x`) | ws `http://orca-x;curl evil.ade-sandbox.svc.cluster.local:6768` | **the injection**: `pod.Name` is interpolated unescaped into a URL every caller renders (`:378`) |
| `cmux-ip"` (PodIP `1.2.3.4"`) | ssh `cmux@1.2.3.4":2222` | `Status.PodIP` interpolated unescaped (`:373`) |
| `cmux-../../etc` | `cmux` + `cmux@10.42.0.28:2222` | path metacharacters survive into the runtime name; nothing consumes them as a path today |
| `cmux-manager-web` | excluded | correct, by exact name (`:265`) |
| `cmux-manager-web-2` | `cmux` + `cmux@10.42.0.21:2222` | **quirk**: the exclusion is exact-name only, so a second manager replica (canary, rollout straggler) is published to every caller as a cmux machine with an ssh endpoint |
| `cmuxbox`, `oracled`, `cmuxbox2`, `-`, `nolabel-CMUX` | no runtime | the segment rule is not a substring test, and the image fallback is case-sensitive too |
| `nolabel-cmux` (image `registry.example/cmux-dev:v1`) | `cmux` | the image fallback fires only when the label is absent |

**Impact.** No injection sink exists today — the SPA renders these as text (see 4b), so the ws URL and ssh target are
displayed, not executed. The finding is forward-looking: when `ws/exec` lands (`ws.go:51`), the ws URL becomes the
connection target, and a pod author in `ade-sandbox` will be able to influence it. The three classifier quirks
(case-sensitivity, exact-name exclusion, dash-cut on metacharacter labels) are correctness bugs with a security edge:
each one silently removes a session's connect endpoint.

**Preconditions.** Anyone able to create (or name) a pod in `ade-sandbox`.

### 4b. Checked and correctly handled (no finding)

The brief asked for these explicitly; each was checked and is correct, with the proof where one exists:

| Area | Verdict | Evidence |
|---|---|---|
| Route table completeness | A path in neither list is a **404**, never an open default: `Lookup` returns `false` (`routes.go:215-225`) and `auth.RouteError` turns it into a 404 rather than a 500. 21 cases asserted (open rows, `/metrics`, `/`, `/assets/index.js`, app rows with their roles, `GET /api/v1/nope` → false, `POST /healthz` → false, `DELETE /api/v1/version` → false, `GET /api/v1/sessions/cmux-dev/extra` → false) | `TestEvidence_AuthTableAndSessionKindChecks` |
| `GET /api/v1/sessions/` (trailing slash) | Matches the `/api/v1/sessions` row (app/read-only) because `matchPath` trims trailing slashes (`routes.go:258-259`) — correct, and the `len(pattern) > 1` guard (`:256`) is what stops the SPA `/` row from swallowing gated API paths | same test |
| The `both` mode / `lookupKind` class (the shipped 200-then-401 bug) | Fixed: a `KindOIDC` session resolves under `Lookup` (`session.go:137`) but not `LookupLocal` (`:140`), and vice versa; `Accepts` (`mode.go:108`) gates by credential kind | same test |
| CSRF | Cookie-authenticated writes require `X-Cmxweb: 1` (`auth/csrf`, `auth.go:461`, `isWrite` `:472`); bearer-token requests are correctly exempt (no ambient credential to forge) and an anonymous POST gets 401, not 403 | same test |
| SPA path traversal | `/assets/…`, `/../secrets`, `/%2e%2e/`, `/./` and friends never serve a Go source file out of the embedded bundle | same test |
| OIDC `state` | Single-use and TTL-bounded (`oidc.go:221-233`): a replayed callback returns `401 invalid_state`; PKCE is S256 (`:162-170`), `plain` is not offered | `TestF02_…` |
| PromQL injection / SSRF via the query param | The named-query allowlist is exact normalized-expression membership plus a structural parse, and `validLabelValue` runs pre-substitution; the query URL is built from config, not from a caller-supplied host (`prometheus.go:143` rejects non-http(s) `BaseURL`) | audited; re-confirmed via `query.go:32-58` |
| Inbound request bodies | Bounded at `maxRequestBytes = 1 << 20` (`response.go:30`) — the asymmetry with the upstream read is F-04, but the inbound side is correct | cited |
| Local password check | Real bcrypt (`local.go:207`), and wrong-password vs unknown-user return the identical error (`:199-208`), so the endpoint is not a user-enumeration oracle | cited + `TestF03_…` |
| API-token lookup | A map lookup on the SHA-256 of the token (`token.go:168-190`), so there is no timing oracle on the secret; note (non-security) that the read path takes the **write** lock at `:183-188` to stamp `LastUsedAt`, which serialises all token-authenticated requests | cited |
| Secret exposure surface | `sessions.go:463-503` returns only `sha256:` fingerprint, byte length and last-modified, with 0x00 separators in the hashed material — rule 6's shape holds; the reveal endpoint is a 501 (F-07) | cited |
| XSS sinks in `web/src` | No `dangerouslySetInnerHTML`, no `innerHTML`/`href`/`src` assignment from API data; the only dynamic `href` in the app is the static `/login` link (`web/src/api/client.ts:267`, `web/src/pages/Login.tsx:73`) | grep-verified |
| `/healthz`, `/readyz` in the open group | Accepted deviations, not findings (per the brief); `/api/v1/healthz` and `/api/v1/readyz` are the same two probes under the API prefix (`routes.go:66-69`) | cited |

---

## 5. Remediation steps

Ordered so the cheapest high-impact fix runs first. The role prescribes; `deep-coder` applies.

| # | Finding | Fix | The test that would have caught it |
|---|---|---|---|
| 1 | **F-03** | One function, no schema change: make `clientIP` (`login.go:140`) trust `X-Forwarded-For` only when the peer address is in a configured trusted-proxy CIDR set (add `trustedProxies []string` to `auth.Config`/`api.Deps`, default empty = never trust XFF), else use `RemoteAddr`. Also cap the `attempts` map (evict expired keys globally in `RecordFailure`, `local.go:258-266`). | `TestF03_XFFDefeatsLoginRateLimit` — all four sub-tests already encode the correct behaviour; today the 12-with-XFF case fails. |
| 2 | **F-02** | Validate `returnTo` at `login.go:36` before storing it: accept only a path that starts with exactly one `/` (reject `//x`, `http://`, `https://`, `\`), and prefer matching it against `auth.Default()`'s path set; otherwise fall back to `/`. One helper, ~10 lines, no API change. | `TestF02_…`'s `Location` assertion (change the expectation to `/` for an absolute URL, keep a relative-path case). |
| 3 | **F-01** | Verify the signature against the JWKS (`JWKSURL` is already in `OIDCConfig`, `oidc.go:33`). Interim, same day: reject `alg: none`/empty signature, require the `alg` to be in an allowlist (`RS256`, `ES256`), and make `iss`/`exp` **mandatory** claims rather than conditionally checked (`oidc.go:340`, `:348`) — the interim closes the "omit the claim" holes without needing the key fetch. | `TestF01_OIDCIdTokenSignatureNotVerified` — the 10-case table is exactly the regression suite; every "garbage signature accepted" row flips to rejected once the check lands. |
| 4 | **F-05** | Give `NewOIDCRP` an error return (`(*OIDCRP, error)`) and propagate `caPool`'s error; have `auth.New` (`auth.go:278`) surface it. If a no-error signature must be kept, at minimum log the failure and refuse to construct when `CABundle != ""` and the pool is nil — the doc comment already promises this behaviour. | `TestF05_CABundleErrorSwallowed` — the two error-case sub-tests assert the current (wrong) shape and flip to asserting the error once the signature changes. |
| 5 | **F-04** | Wrap the upstream read: `body, err := io.ReadAll(io.LimitReader(resp.Body, maxUpstreamBytes))` with a documented cap (8 MiB is generous for a 40 000-sample vector), and add an entry cap + LRU to `collector/cache.go` (`put`, `:44-57`) so cache size is bounded independently of query cardinality. | `TestF04_UnboundedUpstreamRead` — add an assertion that a body over the cap returns an error rather than allocating, and that inserting N+1 keys evicts the LRU entry. |
| 6 | **F-06** | Default to the *least* privilege: `role := RoleReadOnly` in `token.go:147` and `local.go:168`, requiring an explicit `admin-role: admin` to mint an admin token. Add the key to both manifests (`10-config.yaml.tmpl:140-141`, `plain-yaml/10-config.yaml:149-150`) so the intent is visible in git. | `TestF06_APITokenRoleDefaultsToAdmin` — the first sub-test flips from `RoleAdmin` to `RoleReadOnly`; the `admin-role: read-only` case already passes. |
| 7 | **F-07** | Make auditing structural rather than per-handler: have `Table.Register` (`routes.go:292`) require an `Audit` field on every write-method row (or wrap the handler so the audit row is written by the router, with the handler supplying only the event), and add the exec audit row to `kube.Client.Exec` (`write.go:258`) before `ws/exec` stops being a 501. Ship the reveal handler (`sessions.go:164`) with its audit row in the same change, as rule 6 requires. | A router-level test that walks `auth.Default()`, issues one request per write row against a `MemoryAudit`, and asserts an event count of ≥1 per row — it currently fails for every row except the five `recordAction` call sites. |
| 8 | **F-08** | Cap the audit ring (e.g. 10 000 events, drop-oldest) in `MemoryAudit.Append` (`store/memory.go:232-246`), and make `List` build its result from the page window instead of `make([]logx.AuditEvent, 0, len(a.events))` (`:256`). | A store test asserting `Append` past the cap keeps the length bounded and that `List`'s allocation scales with the page, not the store. |
| 9 | **F-10** | Map internal errors to a fixed client message and log the detail server-side: in `WriteAuthError` (`response.go:196-200`) pass `err.Error()` only for auth-class errors, and use a generic `"internal error"` + the request id for the 500 branch. Keep `UpstreamError.Reason()` for the degraded payload but stop embedding the upstream URL in the client-facing string. | A response test asserting a 500 body's `message` contains no `http://`/`https://` substring. |
| 10 | **F-09** | Cap the echoed id (e.g. 64 chars) and reject values failing `httpguts.ValidHeaderFieldValue` instead of echoing them; log `request_id` in `withAccessLog` (`middleware.go:124-140`) so the header does what its doc says; collapse the duplicate constants (`response.go:41` vs `session.go:20`) into one. | `TestF09_RequestIDReflection` — add an assertion that the echoed value is ≤64 bytes. |
| 11 | **F-11** | Narrow the Role: use `resourceNames` on the `secrets` rule for the secrets this pod actually reads (its own auth Secret), or split a second Role for the reveal path so the SA that serves the SPA does not by default hold every Secret in the namespace. Verify the cross-namespace question on a box with cluster-scoped context before acting. | `kubectl auth can-i --as system:serviceaccount:ade-sandbox:cmux-manager-web get secrets -n ade-sandbox` per Secret name, plus the existing RBAC template test. |
| 12 | **F-12** | Before `ws/exec` ships: URL-encode (or validate) `pod.Name` and `Status.PodIP` in `podConnect` (`sessions.go:373`, `:378`) so cluster data cannot reshape a rendered URL; make the manager exclusion prefix-aware so `cmux-manager-web-2` is excluded too; decide whether `CMUX-x` should be normalised (case-folded) or deliberately rejected, and record the decision in the fixture corpus. | `TestF12_RuntimeClassifierCorpus` + `fuzz/runtimeofsegment.tsv` — the corpus is the regression suite; each fix flips a documented row. |

---

## 6. Residual risk

**Not covered, and why.**

- **The live deployment.** The brief's constraint (and this role's) is non-runtime: no request was sent to
  `https://10.10.111.144/`, so everything about the running pod — the actual mounted Secret contents, whether the
  `REPLACE-ME` secret is still in place, the real freeidp behaviour — is read from the manifests, not observed. The
  deploy log's own history (four manifest corrections found by breaking the live deploy rather than reading the YAML)
  is the reason this is called out: manifest-vs-reality divergence is this repo's demonstrated failure mode, and F-05
  is exactly a case where the code's error handling hides one.
- **Cross-namespace RBAC reach** — unverified from this box (namespace-scoped context). The template grants a
  namespaced `Role`, which is the correct shape; confirming it needs cluster-scoped `kubectl`.
- **`web/dist` internals.** The committed bundle was treated as opaque (React + `react-dom`); the sink scan covered
  `web/src` only. A dependency CVE sweep of `web/package-lock.json` and `go.mod` was not in scope for this pass.
- **`internal/metrics`, `internal/logx`, `internal/config`** were read where a finding cited them (the audit event
  shape, the config keys) but not audited line-by-line.
- **The e2e suite and `make cover`** were not re-run; the brief's numbers are taken as given. `go test ./pen/...` does
  compile `internal/api`, `internal/auth`, `internal/collector` and `internal/kube` from this worktree.

**What to fuzz next.**

1. `decodeJWTPayload` (`oidc.go:386-407`) with a corpus of malformed compact JWS values — 2-segment, 4-segment,
   empty segments, padded/unpadded base64url, non-UTF-8 payloads, JSON with `aud` as an object or a nested array. It is
   the parser that F-01's fix will put on the hot path, and it currently has two decode fallbacks.
2. The PromQL structural validator (`internal/collector`'s expression validation) with adversarial expressions — deep
   nesting, unbalanced brackets, unicode label values, `~` regex labels — to look for a parser-level ReDoS or a
   recursion-depth bomb behind the allowlist.
3. `Audience.UnmarshalJSON` (`oidc.go:276-293`) — the string-or-array union is exactly the shape that hides decode
   edge cases; fuzz it with `["a", 1]`, `[]`, `""`, `null`, and double-encoded values.
4. Once the SPA gains any HTML rendering (markdown, ANSI, log viewer), re-run the sink scan — the current "no XSS sink"
   result is a property of today's `web/src`, not of the architecture.

**Housekeeping.** `.gitignore` does not list `pen/` (see §2.3) — the target project should add it so audit
workspaces do not accumulate as tracked content; this role has no `Edit` tool and did not change the file.
