# identity.md — Identity and sign-in against freeidp: how it is meant to work, and what to expect

Re-derived 2026-12-29 against `main` at `282ffe2`. Every claim below is either cited to a
`file:line` in this tree or to a probe run against the live deployment (`https://10.10.111.144`,
issuer freeidp at `https://10.10.111.140`) on that date; §7 is the full ledger, including what
could **not** be verified from here. Where this document repeats a figure from `docs/plan.md`,
`docs/deployment.md` or `docs/deploy-log.md`, the figure was re-checked against the tree or the
live issuer rather than carried — this repo has a documented history of docs asserting guarantees
that later proved false (**F134**, `docs/FOLLOW-UPS.md:4486`; **F147**, `:5158`), and a doc that
hedges honestly is worth more than one that reads confidently and is wrong.

---

## 0. The operational reality — read this before anything else

**Sign-in through freeidp is currently known-broken in a real browser. The local login form is
what actually works today.**

Three findings, all verified against the tree, compose into that sentence:

1. **F61** (`docs/FOLLOW-UPS.md:1405`, **Open**) — a real Chromium cannot complete a sign-in
   through this issuer. `POST /signin` completes server-side (303, session cookie rotates), but
   the browser aborts the *final* cross-origin commit of the app's `/login/callback` response with
   `net::ERR_ABORTED` after 1–3 ms, firing a CSP violation: the issuer's `/signin` document
   carries `form-action 'self'`, and the compliance check re-anchors `'self'` to the origin of
   the document being committed — which is the app, not the issuer. The trigger is the origin
   flip, not Go, not the app: WP78's bisect committed the same response when the final 302 was
   same-origin and aborted it when it was cross-origin. **The quoting source was probed live on
   2026-12-29** (the issuer's `/signin` still answers with `form-action 'self'` in its CSP — see
   §5.6), so the blocker is live, not historical. What this means for a user: they can reach the
   issuer's sign-in page, authenticate, and watch the return trip to the app die in the browser —
   the server side of the flow completed, but no session lands in their tab. **curl never hits
   it**, which is why every curl-driven proof of the chain has held while every browser walk died.

2. **`handleLogin` 302s to the issuer unconditionally** (`internal/api/login.go:35-52`: the
   handler runs whenever `Auth.OIDC != nil`, and `auth.New` builds the RP for every mode —
   `internal/auth/auth.go:337` — while `cmd/cmxweb`'s `defaultConfig` fills the OIDC endpoint
   set on every profile, `cmd/cmxweb/config.go:178-207`). So the URL a browser reaches by
   following `/login` is *never* the app's own form; it is the issuer.

3. **F144** (`docs/FOLLOW-UPS.md:5007`) — until `80735d0` (merged 2026-12-28), the whole SPA
   shell was gated, so an anonymous browser at `/` got the 401 JSON envelope and the login form
   never loaded. **The fix is live and was probed on 2026-12-29**: `internal/api/spa.go:126-169`'s
   `spaGate` content-negotiates the two shell rows, so an anonymous **HTML navigation** gets
   `index.html` (and the SPA renders `<Login />` for an anonymous session,
   `web/src/App.tsx:118`), while an XHR still gets the 401 envelope.

The deployed configuration is `auth.mode: both` with `local_enabled: true`
(`deploy/plain-yaml/10-config.yaml:55-56` — the manifest's own comment: *"bootstrap floor: works
when freeidp is down"*), and `both` accepts either credential kind (`internal/auth/mode.go:120-123`).
Net effect, verified live: **a user opens `https://10.10.111.144/`, gets the shell, gets the form,
and signs in with a local credential.** The OIDC path from a real browser is not there yet (F61),
and even a curl-driven OIDC walk additionally depends on the client-secret pairing agreeing with
freeidp's row (§6.3 — unverified for the live pod).

Everything below describes how the OIDC flow is *meant* to operate, what is registered, what a
healthy step looks like, and how to tell the failure modes apart.

---

## 1. The flow, end to end

Authorization-code flow with **PKCE S256** against freeidp. The SPA is not the client that holds
credentials — the **server** is (the SPA is a *public* browser client; the RP exchange is
server-side). `docs/api.md` §2.2 is the contract; the code is `internal/api/login.go` and
`internal/auth/oidc.go`.

### 1.1 `/login` — mint state + verifier, 302 to the issuer

`GET /login` (`internal/api/login.go:35`) calls `OIDCRP.BeginLogin`
(`internal/auth/oidc.go:327`), which:

- generates a PKCE pair — 32 random bytes, base64url, and the base64url SHA-256 of the verifier
  as the challenge (`NewPKCE`, `internal/auth/oidc.go:288-298`);
- mints a 16-byte base64url `state` and remembers `{state, code_verifier, returnTo}` for 5
  minutes (`stateTTL`, `internal/auth/oidc.go:228`);
- builds the `/authorize` URL (`AuthorizeURL`, `internal/auth/oidc.go:301-315`) with
  `response_type=code`, the configured `client_id`, the registered `redirect_uri`, the configured
  `scope`, `state`, `code_challenge` and `code_challenge_method=S256`. `plain` is never sent —
  the challenge is always S256.

`returnTo` comes from `?returnTo=` and is whitelist-validated before it is stored
(`sanitizeReturnTo`, `internal/api/login.go:355-374`): root-relative, no `//host`, no backslash,
no control characters, and a path in the auth route table — anything else falls back to `/`.
The handler then answers **302** with that URL as `Location` and no body.

The `redirect_uri` is derived from config, never from the request's Host header:
`redirect_base` in the config file (`deploy/plain-yaml/10-config.yaml:68`) + `/login/callback`
(`redirectURL`, `cmd/cmxweb/config.go:609-613`). That is why the same deployment emits the same
`redirect_uri` no matter which origin the browser arrived on — and why the value must be an exact
member of the registered list (§2).

### 1.2 The issuer — sign-in, consent, code

The browser lands on freeidp's `/authorize`, which answers 302 to `/signin` (probed live —
§5.6). With `consent_mode: auto` the user is not shown a consent screen. On success the issuer
redirects the browser to the registered `redirect_uri` with `?code=…&state=…`.

**This hop is where F61 kills the browser walk** (§0.1): the final cross-origin commit is aborted
by Chromium's deferred form-action check. The server-side story does not fail here — the user's
issuer session exists and the code exists — the *browser* just never delivers the code to the app.

### 1.3 `/login/callback` — exchange, verify, map, mint, return

`handleLoginCallback` (`internal/api/login.go:60-117`):

1. **State** — `TakeState` consumes the state *before* checking expiry (`internal/auth/oidc.go:347-359`),
   so a replayed callback fails at the state (`401 invalid_state`), not at the token endpoint. A
   missing `code`/`state` is `400 invalid_request` (probed live — §5.4).
2. **Exchange** — `POST /token` server-side with `grant_type=authorization_code`, `code`,
   `redirect_uri`, `code_verifier`, and client authentication in **one of two shapes, chosen by
   `hasClientSecret()`** (`internal/auth/oidc.go:438-460`): with a real secret, RFC 6749 §2.3.1
   HTTP Basic (`client_secret_basic`) and no `client_id` in the body; without one, `client_id` in
   the body and no header. Sending both is the body/header disagreement that becomes a silent
   `invalid_client`. A non-200 is parsed into a typed error naming `invalid_grant` /
   `invalid_client` / `server_error` rather than a bare status (F51, closed WP71 —
   `tokenRejectedError`, `internal/auth/oidc.go:595`).
3. **Verify** — the id_token (`Verify`, `internal/auth/oidc.go:770-805`): compact JWS, three
   segments, non-empty signature; `alg` in the allowlist **[RS256, ES256]** (`:776-779`); signature checked
   against the JWKS key the `kid` names (jwks.go — F58, the ES256 DER bug, closed WP77: before
   that fix *no* conformant ES256 token ever verified); then `iss` must equal the configured
   issuer **exactly** (the IP form `https://10.10.111.140` — the in-cluster DNS name fails every
   login, `deploy/plain-yaml/10-config.yaml:70-72`), `aud` must include the `client_id`, `exp`
   and `sub` must be present. Claims are read only after the signature passes.
4. **Map** — claims to a `Subject` (§3).
5. **Seed** — `seedUser` (`internal/api/login.go:232-341`, M8/WP101): the users table gains (or
   re-asserts) the account, and the account gains its default `cmux-u-<username>` namespace grant.
   A failed seed warns and the login proceeds.
6. **Mint** — `Sessions.Issue` sets the session cookie (§4.3).
7. **Return** — 302 to the stored `returnTo`, `/` when empty (`internal/api/login.go:110-116`).

### 1.4 What the browser holds

Only the session cookie. The browser never holds an OIDC token, a client secret, or the PKCE
verifier — those stay server-side, which is why `/login` is a redirect and not a JSON call
(`internal/api/login.go:23-26, 32-34`). A leaked SPA bundle is not a credential.

---

## 2. What must be registered in freeidp, and why each value

The client row `cmux-manager-web` in freeidp's `oauthclients.freeidp.io` CRD. The values below
are from the two dated confirmations in this repo — `docs/plan.md`'s M3 cell (row confirmed
against freeidp **2026-12-21**) and `docs/deployment.md` §11.4 (row read back **from the
database**, `select … from clients`, **2026-12-22**: `cmux-manager-web | confidential |
client_secret_basic`, created 2026-12-21) — plus one live probe on 2026-12-29 that the client is
**currently known to the issuer** (§5.6). The row's *field values* cannot be re-read without
freeidp admin access; see the ledger, §7.

| Registered value | Value | The app's relationship to it |
|---|---|---|
| `client_id` | `cmux-manager-web` | **Depends.** Config, not code (`cmd/cmxweb/config.go:207`, `deploy/plain-yaml/10-config.yaml:74`). Also the `aud` the app checks (§1.3.3). |
| `redirect_uris` | `https://10.10.111.144/login/callback` and `https://cmux-manager-web.ade-sandbox.svc/login/callback` | **Depends.** The issuer validates `redirect_uri` by exact membership; a miss is `400 "The requested redirect_uri is missing in the client configuration"` (observed by the e2e harness when it aimed at loopback — `e2e/journeys/16-oidc-login.spec.ts` header). The app derives its value from `redirect_base` (`deploy/plain-yaml/10-config.yaml:68`), so changing the LB address without re-registering breaks login silently at the issuer. |
| `scope` | `openid profile email` | **Depends — the deployed app requests exactly this.** The deployed config narrows the app's six-scope default to these three (`deploy/plain-yaml/10-config.yaml:69`; the 302 probe shows `scope=openid+profile+email`, §5.1). The app requires the request to be a subset of the registered scope; requesting an unregistered scope fails at `/authorize`. |
| `grant_types` | `[authorization_code, refresh_token]` | `authorization_code` is **depended on** (it is the only grant the app exercises). `refresh_token` is a **free choice** for this app: the token response is parsed (`TokenResponse.RefreshToken`, `internal/auth/oidc.go:375`) and never used — there is no refresh path in `internal/auth`. |
| `response_types` | `[code]` | **Depends.** `response_type=code` is hard-coded in `AuthorizeURL` (`internal/auth/oidc.go:303`) because it is the only value freeidp advertises (`docs/api.md` §2.2; discovery's `response_modes_supported: ["query"]` was re-probed 2026-12-29). |
| `id_token_signed_response_alg` | `ES256` | **Depends on the intersection.** freeidp signs ES256; the app's allowlist is [RS256, ES256] (`internal/auth/oidc.go:776-779`). Either freeidp algorithm works; anything outside the allowlist is rejected before the network is touched. |
| `pkce_required` | `true` | **Effectively free.** The app always sends an S256 challenge (§1.1), so it satisfies `true` unconditionally; `false` would not change the app's behaviour. (freeidp's discovery lists `code_challenge_methods_supported: ["S256"]` — re-probed 2026-12-29 — so `plain` is unavailable regardless.) |
| `consent_mode` | `auto` | **Free choice.** `explicit` would insert a consent screen into the user's walk; the flow works either way. `auto` is what removes the click from §1.2. |
| `client_type` + `token_endpoint_auth_method` | `confidential` + `client_secret_basic` | **Depends — and this is the pairing that breaks silently.** The app is a confidential client **only when a real secret is configured** (§2.1). freeidp rejects a `confidential` client that presents no credential and a `none` client that presents one as firmly as each other (`docs/api.md` §2.2). The row says `confidential`; therefore the pod **must** mount the rotated secret or every token exchange fails. |

### 2.1 The app is confidential or public depending on the secret — `hasClientSecret()`

`OIDCConfig.hasClientSecret()` (`internal/auth/oidc.go:120-122`): non-empty **and** past the
`REPLACE-ME` placeholder constant (`internal/auth/oidc.go:112`). The placeholder counts as "no
credential" — that is F22's resolution (closed WP56, `docs/FOLLOW-UPS.md:304-330`): a plain
`!= ""` let a deploy that never rotated authenticate as a confidential client holding a value that
is definitionally not a credential. The predicate is called at both client-auth sites in
`Exchange` and only there (`internal/auth/oidc.go:445-449, 456-458`), because fixing one site
alone produces the body/header disagreement.

The switch is loud, not silent: `newOIDCRP` warns once at construction when the secret is the
placeholder (`internal/auth/oidc.go:241-249`, naming the config key and the mounted file, never
the value). **That warning line is a diagnostic** — §5.5.

### 2.2 The manifest still ships the placeholder

`deploy/plain-yaml/10-config.yaml:178` and `docs/deployment.md:993` both carry
`oidc-client-secret: "REPLACE-ME"` in the `cmux-manager-web-auth` Secret. Whether the **live**
Secret was seeded with the rotated value (the out-of-cluster copy at
`~/.secrets-cmux-manager-web-oidc-client-secret` — which exists on the operator host and which
the e2e OIDC leg uses, `e2e/server.sh:126`; `docs/plan.md` records its fingerprint as matching
freeidp's record at row creation) is **not verifiable from this tree or from HTTPS probes** —
see §7's open items and the diagnostic in §5.5.

---

## 3. Claims, roles, and the grant a new identity gets

### 3.1 What the app reads

From the verified id_token (`Claims`, `internal/auth/oidc.go:387-397`): `sub`, `iss`, `aud`,
`preferred_username`, `email`, `name`, `groups`, `exp`. Nothing else is consumed — the app does
not call `/userinfo` during login (the endpoint is configured, `internal/auth/oidc.go:78`, but
the callback path in §1.3 reads claims only).

### 3.2 Username: `preferred_username` → `email` → `sub`

`Subject.Username` (`Subject`, `internal/auth/oidc.go:819-833`; `usernameFromClaims`,
`:845-853`): first **non-blank, trimmed** of `preferred_username`, then `email`, then `sub`.
Whitespace-only counts as absent — an issuer that pads the claim names nobody. `sub` is last
because it is the one claim every id_token carries, so a subject that exists cannot map to an
empty username (F63, closed WP80 — before it the app read `email`, freeidp sends no `email` for
its e2e user, and every OIDC subject had a blank name).

### 3.3 Identity: `sub` is the stable key, never the display name

`Subject.ID` is `sub` and always `sub` (`grantSub`, `internal/auth/oidc.go:832-838`) — D2's
claim seam (M8/WP99): grants are keyed on `sub`, the one claim RFC 7519 §4.1.2 requires and the
one freeidp cannot rename underneath a user the way `preferred_username` can. The users table
row resolves by id **or** username (`internal/api/login.go:244-250`), so a merged account keeps
one row and one grant set across both credentials; the row's `Source` becomes `both` when the two
credentials meet (`internal/api/login.go:294-296`).

### 3.4 Role: the exact rule

`RoleFromGroups` (`internal/auth/oidc.go:858-865`): membership of the `groups` claim in
`freeidp.admin` **or** `admin`, case-insensitively (`strings.EqualFold`), yields **admin**;
every other authenticated OIDC identity is **read-only**. Marked *assumed* in the code — a
group→role table is the v1.1 shape. Two riders:

- **Claims propose, the stored row overrides.** On re-login the existing users-table role wins
  if valid (`internal/api/login.go:297-299`); the claim's role is a default for a first-ever
  login only (`api.md` §9's ruling, cited at `internal/api/login.go:218-224`).
- **A new identity gets**: a users-table row (upserted every login) plus a namespace grant for
  `cmux-u-<username>` — D2's convention, clock-preserving on re-login
  (`internal/api/login.go:321-340`). Default role: read-only.

### 3.5 F64 — the claim precedence is unit-verified but not e2e-verified

**F64** (`docs/FOLLOW-UPS.md:1388`, **Open**): the e2e OIDC leg's fixture user has
`preferred_username == sub == "cmxweb-e2e"` and no `email`, and the leg asserts only
`me.username === "cmxweb-e2e"`. An implementation that ignored both `preferred_username` and
`email` and returned `c.Subject` would pass the whole suite; the precedence §3.2 turns on is
invisible to it. What actually pins the precedence today is the unit test
`TestOIDCRPUsernamePrecedence` (`internal/auth/oidc_test.go:1821-1833`). **Operator consequence:**
if a renamed account or a changed `preferred_username` on the issuer side produces a surprising
display name, do not assume the e2e suite would have caught a mapping regression — it would not.
Closing F64 needs a second issuer-side fixture user whose `preferred_username` differs from
`sub` and which carries an `email`.

---

## 4. What to expect, step by step

### 4.1 A healthy `/login` (probeable)

`GET https://10.10.111.144/login` answers **302** with `content-length: 0`, an
`x-cmxweb-request-id`, and a `Location` to the issuer carrying every parameter matching a
registered value. Live output, 2026-12-29 (challenge and state are per-request):

```
HTTP/2 302
location: https://10.10.111.140/authorize?client_id=cmux-manager-web&code_challenge=Y6OHm-…&code_challenge_method=S256&redirect_uri=https%3A%2F%2F10.10.111.144%2Flogin%2Fcallback&response_type=code&scope=openid+profile+email&state=QxjQ…
```

The four things to check in that Location, in order: the `redirect_uri` is an exact member of the
registered list; the `scope` is the registered scope; `response_type=code`; `code_challenge_method=S256`.
A `/login` that answers anything other than 302 means the RP failed to build its URL or the
handler fell into `notImplemented` — read the body and the pod log.

### 4.2 What the issuer does (not probeable past the door)

`/authorize` 302s to `/signin` when a browser holds no session; `/signin` presents the form
(`consent_mode: auto`, so no consent interstitial); success produces a 302 back to the registered
`redirect_uri` with `code` + `state`. **In a real Chromium, the final commit dies here (F61)** —
the expectation for a browser walk today is that the flow does *not* complete, with a
`form-action 'self'` violation in the console and `net::ERR_ABORTED` on the callback document.
That is the finding, not a fault to chase.

### 4.3 A healthy session cookie

`cmxweb_session` (`internal/auth/session.go:13`), set by `SessionConfig.Cookie`
(`internal/auth/session.go:55-66`) from `DefaultSessionConfig` (`:43-51`):

- `HttpOnly` — unconditional; a leaked SPA bundle is not a credential;
- `Secure` — always;
- `SameSite=Lax` — **not** Strict, because the OIDC callback is a top-level navigation from
  freeidp, which Strict would drop (`internal/auth/session.go:41-42`);
- `Max-Age=43200` (12h idle) with a 7d absolute cap and refresh-on-use
  (`internal/auth/session.go:28-38, 45-46`; the live `Set-Cookie` was recorded with
  `Max-Age=43200; HttpOnly; Secure; SameSite=Lax` in `docs/deploy-log.md` §7.3).

### 4.4 What `/api/v1/me` answers after each kind of login

The credential kind is visible: an OIDC session answers `{"source":"oidc","sub":"…",…}` and a
local one a different `source` (`docs/plan.md` M3 cell records both shapes; the seed writes
`source: local` or `oidc`, `both` when merged — `internal/api/login.go:237-240, 294-296`).
Local login is `POST /api/v1/login/local` → 200 `dto.LoginResult` + cookie
(`internal/api/login.go:122-169`), rate-limited per (username, IP) with `Retry-After` on the 429
(`:133-139`).

---

## 5. Diagnosis — the probes that tell the failure modes apart

All commands below are read-only (GET, or a discovery fetch) and were run from the operator host on
**2026-12-29** against the live deployment. `deploy/freeidp-ca.pem` is the committed CA for the
self-signed issuer.

### 5.1 Is the app minting a healthy redirect?

```bash
curl -sk -D- -o /dev/null https://10.10.111.144/login
```

**Expect:** `302` + the Location of §4.1. **Distinguishes:** app-side breakage. A 501 means
`Auth.OIDC` is nil (config never built the RP); a 500 with an auth body means `BeginLogin` failed.
Verified 2026-12-29: 302, every parameter matching (§4.1).

### 5.2 Is the issuer reachable at all?

```bash
curl -sk --cacert deploy/freeidp-ca.pem https://10.10.111.140/.well-known/openid-configuration
```

**Expect 200** with `issuer: "https://10.10.111.140"` — the IP form the config pins
(`deploy/plain-yaml/10-config.yaml:70-72` says why: the discovery document reports the IP form even
over in-cluster DNS, so validating the DNS name fails every login). **Distinguishes:** connection
failure or a certificate error here is "issuer unreachable" or "CA pin wrong" — the app's client
trusts only the mounted `ca_file` (`internal/auth/oidc.go:250-259`; an unreadable pin is a
construction error, F-05, never a silent fallback). Verified 2026-12-29: 200; `issuer`,
`authorization_endpoint`, `token_endpoint`, `jwks_uri` all match the app's defaults
(`internal/auth/oidc.go:73-85`); `id_token_signing_alg_values_supported: ["ES256","RS256"]`;
`code_challenge_methods_supported: ["S256"]`.

### 5.3 Is the client registered? (client not registered vs everything else)

```bash
curl -sk --cacert deploy/freeidp-ca.pem -D- -o /dev/null \
  'https://10.10.111.140/authorize?response_type=code&client_id=cmux-manager-web&redirect_uri=https%3A%2F%2F10.10.111.144%2Flogin%2Fcallback&state=docprobe&code_challenge=Y6OHm-psECgAwJ9aMQvlTBZG2swgiQBr7sNeQjJeRxw&code_challenge_method=S256&scope=openid+profile+email'
```

**Expect:** `302` to `/signin?auth_request=…` — the issuer knows the client and accepted the
registered `redirect_uri`. **`401 {"error":"invalid_client"}` means the client is not registered**
(or the row was removed): that is the exact answer `docs/deploy-log.md` §7.2 recorded on
2026-12-20, and it is *correct behaviour*, not a bad credential — the row did not exist then.
A `400` naming the `redirect_uri` means the client exists but this origin is not in its
registered list — re-register or fix `redirect_base`. Verified 2026-12-29: **302 to
`/signin?auth_request=…`** — the client is registered and live, which also confirms
`deploy-log.md` §7.2's "freeidp does not know this client" is stale history, superseded by the
row created 2026-12-21.

### 5.4 Is the callback route itself alive?

```bash
curl -sk https://10.10.111.144/login/callback
```

**Expect `400`** `{"error":{"code":"invalid_request","message":"both code and state are required
on the callback",…}}` — the handler answering, not the gate (the route is in the open group;
`internal/api/login.go:66-72`). Verified 2026-12-29: exactly that. A 401 here instead means the
route table moved the callback behind the gate.

### 5.5 Secret mismatch — the one you cannot probe, and how to read it

The §5.3 probe proves the client is *known*; it cannot prove the pod's secret *matches* the row
(anything that proves the pairing needs a real authorization code). The mismatch signature: the
flow reaches `/token` and the exchange fails — a `confidential` row receiving the public-client
form (no credential) is rejected by freeidp (`docs/api.md` §2.2), surfacing at the callback as an
auth error whose typed envelope names `invalid_client` (F51's fix, `tokenRejectedError`,
`internal/auth/oidc.go:595`). Two things to check, neither of which writes:

1. **The pod's startup log.** If the mounted secret is the placeholder, the app logged the F22
   warning at construction (`internal/auth/oidc.go:242-248`) — the line names the field
   `auth.oidc.client_secret_file` and the file `/etc/cmxweb/auth/oidc-client-secret`, never the
   value. Its presence means the pod is presenting the public-client form against a
   `confidential` row, and every exchange will fail.
2. **The Secret itself** (operator, cluster-side): compare the `cmux-manager-web-auth` Secret's
   `oidc-client-secret` against the out-of-cluster copy whose fingerprint matched freeidp's record
   at row creation (`~/.secrets-cmux-manager-web-oidc-client-secret`; `docs/plan.md` M3 cell).
   Rotation procedure: `docs/deployment.md` §11.4.

Also check the config-key precedence while you are there: `client_secret_file` **outranks**
`client_secret_env`, both are whitespace-trimmed, and a *named-but-unreadable* file is a startup
error, not a degraded start (`oidcClientSecret`, `cmd/cmxweb/config.go:402-417`).

### 5.6 F61's browser-side abort — recognising it, and the live CSP source

Symptoms, distinct from every failure above: the issuer's `/signin` completes (303, cookie
rotates), the browser shows a `form-action 'self'` CSP violation, and the document for
`/login/callback` fails with `net::ERR_ABORTED` in 1–3 ms. The server completed; the tab did not
receive it. This is **F61** (`docs/FOLLOW-UPS.md:1405`, Open) — do not chase the app.

The quoting source is probeable. Issue a fresh `auth_request` (§5.3's command, read the
`Location`), then fetch the signin document it names and read its CSP:

```bash
# (2026-12-29 output)
content-security-policy: default-src 'none'; base-uri 'none'; frame-ancestors 'none';
  form-action 'self'; script-src 'none'; style-src 'unsafe-inline'; style-src-attr 'none';
  img-src 'self' https:; object-src 'none'; connect-src 'none'
```

`form-action 'self'` is present and the issuer's `/signin` still serves it — F61's unresolved
"which CSP quotes" question now has its first half confirmed live: the issuer's own document
carries the directive. What remains open in F61 is whether any future app-side CSP compounds it;
the harness workaround in `e2e/journeys/16-oidc-login.spec.ts` (driving the issuer hop through
`APIRequestContext`, committing the callback response as the document exactly once) is the only
thing making a browser walk possible today and must not be "simplified" back to a click.

### 5.7 Which failures look like what

| Symptom | Cause | Probe that separates it |
|---|---|---|
| `/login` 302s, browser dies at the callback with a CSP violation + `ERR_ABORTED` | **F61** | §5.6 — issuer CSP carries `form-action 'self'` |
| `/login` answers 302 but `/authorize` answers `401 invalid_client` | client not registered | §5.3 |
| `/authorize` answers `400` naming the `redirect_uri` | origin not in registered list | §5.3 + §2's `redirect_uris` |
| Callback answers an auth error naming `invalid_client` after a real code | secret mismatch (pod presents the wrong shape) | §5.5 — placeholder warning in the pod log |
| Callback answers `invalid_state` (401) | state expired (>5 min) or replayed | by design, `internal/auth/oidc.go:347-359`; retry `/login` |
| Callback answers an issuer-mismatch error | `issuer` not the IP form, or discovery moved | §5.2 |
| Login at `/` shows the 401 JSON envelope | pre-`80735d0` binary, or an XHR Accept | §5.8 |
| Connection/certificate error to the issuer | issuer down, or CA pin wrong | §5.2 |

### 5.8 The shell gate (F144's fix, verified live)

```bash
curl -sk https://10.10.111.144/                                          # XHR default: */*
curl -sk -H 'Accept: text/html,application/xhtml+xml,*/*;q=0.8' https://10.10.111.144/   # navigation
```

**Expect:** the first answers `401 {"error":{"code":"unauthenticated",…}}`; the second answers
`200` with the `index.html` shell. Verified 2026-12-29: exactly that pair. The negotiation is
`spaGate`/`shellServesAnonymous` (`internal/api/spa.go:126-182`): GET/HEAD only; `/` additionally
requires `Accept` naming `text/html`; `/assets/*` accepts any Accept; every `/api/v1/**` row
keeps the gate verbatim. If the first command ever returns 200 HTML, an API row lost its gate —
that is a security regression, not a convenience.

---

## 6. Where the secret lives, and how it is referenced

House rule, `docs/deployment.md` §8.2 (`:1769`): **"Secrets are referenced by path, never by
env."** Concretely, for the OIDC client secret:

- The **value** is a key of the `cmux-manager-web-auth` Secret (`deploy/plain-yaml/10-config.yaml:165-178`),
  mounted as a `secret:` volume at `/etc/cmxweb/auth/oidc-client-secret`, read with mode `0400`.
- The **path** is config: `auth.oidc.client_secret_file` (`deploy/plain-yaml/10-config.yaml:75`).
  The config file names the path; the binary reads the file
  (`oidcClientSecret`, `cmd/cmxweb/config.go:402-417` — file outranks env, whitespace-trimmed,
  named-but-unreadable is a startup error). `client_secret_env` exists only as the fallback for
  non-k8s runs.
- An env-borne secret would be visible in `kubectl describe pod`, in `/proc/<pid>/environ`, and in
  every crash-dump tool that reads the pod spec — the reasons §8.2 gives.
- **This document never contains the secret's value, and neither should any other.** The one value
  that may be *named* is the placeholder `REPLACE-ME`, because the shipped manifest already
  reproduces it in git and the code names it as a constant (`internal/auth/oidc.go:112`).
- Rotation: `docs/deployment.md` §11.4. The out-of-cluster copy at
  `~/.secrets-cmux-manager-web-oidc-client-secret` (mode `0660` as observed 2026-12-29) is the
  value the e2e OIDC leg presents (`e2e/server.sh:126`) and the one whose fingerprint matched
  freeidp's record at row creation (`docs/plan.md` M3 cell, 2026-12-21).

---

## 7. Verification ledger

Everything asserted above, and how. Probes ran 2026-12-29 from the operator host against
`https://10.10.111.144` / `https://10.10.111.140`, read-only (no sign-in attempted, nothing
written to the deployment — F61 is why a full walk was not run either).

| Claim | How verified |
|---|---|
| The flow's shape (§1) | **Code**: `internal/api/login.go:35-117`, `internal/auth/oidc.go:288-359, 438-460, 770-805, 819-865`; `internal/api/spa.go:126-182`; `internal/auth/session.go:13, 43-66`; `cmd/cmxweb/config.go:178-207, 402-417, 609-613` |
| `/login` 302s with a live S256 challenge, registered `redirect_uri`, registered scope (§4.1, §5.1) | **Probe** |
| XHR `/` → 401 envelope; HTML navigation `/` → 200 shell (§5.8, F144's fix live) | **Probe** + **code** (`80735d0`, `internal/api/spa.go`) |
| `/login/callback` bare → 400 `invalid_request` (§5.4) | **Probe** |
| freeidp discovery: IP-form issuer, ES256/RS256, S256-only, endpoint set matches app defaults (§5.2) | **Probe** |
| Client `cmux-manager-web` is currently registered and its `redirect_uri` accepted (§5.3) | **Probe** (302 to `/signin`, vs deploy-log §7.2's 401 on 2026-12-20) |
| The issuer's `/signin` still serves `form-action 'self'` — F61's quoting source (§5.6) | **Probe** |
| The client row's *field values* (§2's table) | **Documented record only**: `docs/deployment.md` §11.4 (database read, 2026-12-22) and `docs/plan.md` M3 (2026-12-21). **Not re-verified here** — needs freeidp admin access. The 2026-12-29 probe confirms existence and redirect acceptance, not the fields. |
| Whether the live pod mounts a rotated secret vs the placeholder (§2.2, §5.5) | **Not verifiable from here** — no cluster access in this session; the tree's manifest still shows `REPLACE-ME`. Diagnostic given (§5.5). |
| Whether a full code→session exchange succeeds today against the live pod | **Not attempted** (read-only mandate; F61). The e2e leg `16-oidc-login` runs the real walk against the live issuer with the out-of-cluster secret (`e2e/server.sh:126`) and is the repo's standing proof of the server-side chain. |
| F61, F64, F144, F22, F51, F58, F63 statuses and content | **Code/register**: `docs/FOLLOW-UPS.md:304, 331, 672, 726, 1388, 1405, 5007`; F51/F58/F63 read as **Closed**, F61/F64 read as **Open** |
| Session cookie shape (§4.3) | **Code** (`internal/auth/session.go`) + the live `Set-Cookie` recorded in `docs/deploy-log.md` §7.3 |
| New identity's grant and role rule (§3.4) | **Code**: `internal/api/login.go:294-340`, `internal/auth/oidc.go:858-865` |

### Open items this doc deliberately does not paper over

1. **F61 is open** and live — browser sign-in through freeidp does not complete (§0, §5.6).
2. **F64 is open** — the claim precedence e2e cannot see (§3.5).
3. **The row's field values are six days older than the freshest probe here** and were not
   re-read from freeidp; the plan's own history (`docs/deploy-log.md` §7.2 vs `docs/plan.md` M3)
   shows how fast this exact fact set goes stale.
4. **The pod's mounted secret is unverified** — §5.5 gives the two checks that settle it.