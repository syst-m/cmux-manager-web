# FOLLOW-UPS

**The register the process referred to and never wrote.** `FOLLOW-UPS` is the place a work package
tells its agent to record a finding it is not allowed to fix: the spec row that contradicts the
handler, the config key whose value is wrong, the handler you left as 501 because you ran out of
wave. Twenty-six wave packages under [`work-packages/`](work-packages/) carry that instruction, a
twenty-seventh (`merged-branches.md`) cites it, nineteen Go files cite it at twenty-five sites, and
it did not exist until **WP54**.

This file is WP54's answer. It was populated **from the citations rather than invented**: every entry
below names the `file:line` that pointed at it and quotes the sentence that recorded it. Nothing here
is a guess about what a wave might have found.

## Why it did not exist

Verified against the tree at `fbd6dbe`, in this checkout:

```
git log --all --oneline --diff-filter=A -- '*FOLLOW-UPS*'   →  docs/work-packages/wave9-followup-podruntime-vocabulary.md
                                                                docs/work-packages/wave18-follow-ups-doc.md
git log --all --oneline --diff-filter=D -- '*FOLLOW-UPS*'   →  (empty)
git ls-files | grep -i follow                                →  those same two paths
```

The only two `*FOLLOW-UPS*` paths ever added by any ref are the two wave-package files, and nothing
was ever deleted — so this is not a document that was created and lost in a merge. It is a document
the process referred to and never wrote, and the four Go docblocks the wave-18 package named plus the
twenty-one further sites WP54 found by grepping for it have been sending readers to a path that was
never there.

The same is true one level up: **no agent report was ever committed either.** `git log --all
--diff-filter=A --name-only` lists no file named for a report at all, under any wave, so when a
package says *"put the filenames in your report's FOLLOW-UPS"*, the artifact it produced lived in a
message that left no trace in the tree. That is the limit this document observes — see [Recorded by a
wave whose report is not in the tree](#recorded-by-a-wave-whose-report-is-not-in-the-tree).

## How to read an entry

Each entry carries:

- **what the follow-up is**, in the words the citing site used;
- **Pointed at by** — the `file:line` that sent the reader here, and the sentence;
- **Status** — one of five labels.

| Status | Means |
|---|---|
| **Open** | nothing in the tree says it was fixed. |
| **Closed** | the tree says so, and the entry names the evidence — a spec row that now declares the parameter, a docblock that now reads differently. |
| **Closed, description corrected** | the finding is closed **and the entry's own description turns out to have been wrong** in some respect. The correction rides along with the closure, so the next reader does not re-verify a premise that never held. |
| **Not recovered** | the citing site asserts that something was recorded here without saying what, and the text survives only in an agent report that is not in the tree. It is labelled, not reconstructed. |
| **Recorded** | a shape the code documents on purpose. No fix is owed by anyone; the entry exists so the next reader does not mistake it for a defect. F20 is this. (F17 was this on its resolution only, until WP65 closed it in wave 23.) |

WP54 **re-checked nine entries against the tree** (`fbd6dbe`) and lists those checks under [What
WP54 verified](#what-wp54-verified). The other entries carry the status their citing site itself
gives; WP54 did not independently re-derive them and does not claim to have.

---

## 1 · Configuration and collector

### F1 — `prometheus.cache` is one key in the file and two TTLs in the code

`cmd/cmxweb/config.go` parses a single `prometheus.cache` value into `collector.Config`, which has
two of them: `InstantTTL` and `RangeTTL`, because data-flow.md §5 gives an instant query a 15s life
and a range query 60s. One value therefore lands in one field and the other keeps collector's own
default — a value written for the instant form never reaches the range form.

> **Pointed at by** `cmd/cmxweb/config.go:115` — *"`cache` is one key in the file and two TTLs in
> internal/collector (instant and range), because data-flow.md §5 gives the two query forms different
> lifetimes — the gap between the file's one key and the code's two fields is recorded in FOLLOW-UPS."*
>
> and `cmd/cmxweb/config.go:420` — *"data-flow.md §5 gives a range query a longer life than an
> instant one; the file has one `cache` key, so the range TTL keeps collector's own default rather
> than inheriting a value written for the instant form. The file/code gap is in FOLLOW-UPS."*
>
> and `internal/collector/prometheus.go:49` — *"config.yaml ships a single `prometheus.cache: 30s`
> for both, which is the disagreement recorded in the WP6 FOLLOW-UPS. The field split keeps the doc's
> two TTLs expressible; SetCacheTTL is the seam main.go uses when config supplies one value for both."*

**Status: Closed**, by WP64 (wave 22). `collectorConfig` no longer hand-builds the two TTL fields:
it parses `cache` against 0 and routes the value through `SetCacheTTL` — the seam `prometheus.go:49`
documents for *"config supplies one value for both"* — so the one published key now reaches both
TTLs. An unset or zero key stays unset (parse default 0, `SetCacheTTL`'s `<=0` no-op), leaving the
pair at data-flow.md §5's 15s/60s instead of writing the instant default into the range form. The
evidence is `cmd/cmxweb/config_test.go`'s `TestPrometheusCacheSetsBothTTLs`: 30s/30s for a stated
`cache: 30s`, 15s/60s after `Normalize` for an unset key. The schema split the fix chose not to make
is deferred as **F31**.

### F2 — `kube.resync` is 30s in the manifest and 10m in the doc

data-flow.md §2 specifies a ten-minute resync — *"re-delivers known state so a missed watch event
can't strand the cache forever"*. The shipped ConfigMap says `30s`, a 20× more frequent re-list. The
runtime value comes from config either way, so `kube.DefaultResync` only applies when the key is
absent; the disagreement is in the file, not in the constant.

> **Pointed at by** `internal/kube/client.go:56` — *"deploy/plain-yaml/10-config.yaml ships
> `kube.resync: 30s`, a 20× more frequent re-list than the doc specifies; the runtime value comes
> from config either way, so this constant applies only when the key is absent. The disagreement is
> reported in the WP6 FOLLOW-UPS."*

**Status: Closed**, by WP64 (wave 22). The manifest template, the rendered `10-config.yaml` and
deployment.md §6.3's embedded copy all read `kube.resync: 10m` now; `kube.DefaultResync` was already
right, so the disagreement lived in the file alone and the file now agrees with data-flow.md §2.

### F3 — the config TOML body has a structural check and no grammar

WP28 shipped `validateTOMLContent` (`internal/api/config.go:526`, docblock at `:518`) rather than a
TOML parser, and left the full implementation behind as a dependency question. `go.mod` carries no
TOML module — the direct list is client_golang, x/crypto, x/net, yaml.v3 and the three k8s modules.
plan.md settles the *dependency* half of that: it is closed, resolved by never adding one. What
remains is the grammar.

> **Pointed at by** `docs/plan.md:405` — *"a structural check rather than a full grammar, the full
> TOML implementation left in FOLLOW-UPS as a dependency question. The dependency is closed; the
> full-grammar follow-up remains, named as a follow-up rather than a defect."*

**Status: Open** (as a named follow-up, not a defect). Re-checked: `grep -i toml go.mod` is empty.

### F4 — `QueryNamed` validates the template, so every templated named query is not allowlisted

`internal/collector`'s `Allowlist` validates a query string against a table keyed on the *unrendered*
template (`allowlist.go:149` `LookupExpr` against `:114` `Render`). `QueryNamed` renders first and
then validates, so every entry of the default set that takes a namespace or a session comes back
`ErrNotAllowlisted`, and the two session metrics routes answer **422 for a query the allowlist does
contain**. `internal/api/sessions_test.go` works around it by substituting the fixture session name
into the allowlist before handing it to the router, and says the fix belongs in the collector.

> **Pointed at by** `internal/api/sessions_test.go:393` — *"It is not `collector.DefaultAllowlist()`
> itself because of a bug in `internal/collector` (WP29's file, recorded in FOLLOW-UPS): Query
> validates the query string it is given against a table keyed on the unrendered template … so every
> templated named query … comes back ErrNotAllowlisted, and the two metrics routes answer 422 for a
> query the allowlist does contain. … the fix belongs in the collector, not in a handler that called
> the helper the stub comment named."*

**Status: Closed — description corrected**, by WP65 (wave 23). The named function no longer exists:
`grep -n 'func QueryNamed' internal/collector/*.go` returns nothing. WP46 restructured the named
path and `internal/collector/allowlist.go:196` now has `ValidateNamed(q RenderedQuery)`, which
checks membership **by name** (`a.byName[q.Name]`) and then `validateExpr(q.Expr)` — the fix the
finding asked for. `internal/collector/prometheus.go:188` and `:221` use it on the rendered path
while `:178` and `:213` keep `Validate(query)` on the raw-string path — the correct split. The
entry's own description was wrong in one respect: it described `QueryNamed` as the live path, and it
is not. **The residual:** `internal/api/sessions_test.go:389-397` — the `sessionAllowlist()` helper
still builds a hand-substituted allowlist and its comment still says the fix *"belongs in the
collector"*, which it now does. `internal/api/sessions_test.go` is not WP65's to edit; the wording
travels in WP65's report — the helper can go back to `collector.DefaultAllowlist()`, and the
comment can read past tense, as F33's did.

### F54 — `defaultConfig()`'s cache seeding contradicted the comment that justified parsing against 0

`cmd/cmxweb/config.go` (pre-WP73) carried the argument — *"an unset (or zero) key must stay unset so
SetCacheTTL's <=0 no-op leaves both fields at collector's defaults … rather than writing the instant
default into the range TTL of every unconfigured deploy"* — three lines above a `defaultConfig()` that
did exactly the forbidden thing: `c.Prometheus.Cache = collector.DefaultConfig().InstantTTL.String()`
seeded `cache: 15s`, so any run whose file omitted the key (or had no file) landed on 15s/**15s**, the
instant default written into the range TTL of every unconfigured deploy. Latent, not a field defect —
every deploy shipped the key — but a docblock that argued against a behaviour the code 240 lines below
it performed. WP73 resolved it by leaving the cache family unseeded (which the split then required
anyway, so the warning would not fire on every un-stated run).

> **Pointed at by** `cmd/cmxweb/config.go:411-414` (pre-split line numbers) against `:173`.

**Status: Closed**, by WP73 (wave 25), found during F31 and fixed within the package.

## 2 · Auth

### F5 — `/login` declared no parameter for the thing the flow is aimed by

`openapi.yaml` declared `/login` with `parameters: []` while the handler had always read a `returnTo`
query parameter and stored it verbatim in the login state: the parameter that aims the whole flow
existed in the code and not in the contract.

> **Pointed at by** `internal/api/login.go:36` — *"The destination is the path the gate redirected
> here from. openapi.yaml declares `/login` with `parameters: []` — the spec never names the parameter
> that carries it — so the handler reads `returnTo`, after `auth.LoginState`'s field, and the gap is
> in the WP6 FOLLOW-UPS."*

**Status: Closed.** Re-checked: `api/openapi.yaml:321-327` now carries a comment and a real
declaration — *"WP31/F-02: this operation declared `parameters: []` while the handler had always read a
`returnTo` query parameter … Declared here with the validation WP27's F-02 added."* Note the residue:
`internal/api/login.go:36`'s docblock still describes the pre-F-02 spec. Go files are not in WP54's
scope, so it stays and is recorded here instead.

### F6 — the three login routes are open in the table and app-group in the spec

A gated login route cannot authenticate anyone — the flow it starts is what produces the credential —
so `internal/auth.Default()` declares `/login`, `/login/callback` and `POST /api/v1/login/local`
open. The spec marked all three `app`. Wave 2 fixed two of the three and left the third as `app`,
which made the local-credential endpoint answer 401 to the only POST that can obtain a credential in
local mode; `--auth off` cannot rescue it, because `auth.ValidateFor` rejects `app=off`.

> **Pointed at by** `internal/auth/routes.go:62` — *"They are declared open here because a gated login
> page cannot authenticate anyone … The gap is reported in the WP6 FOLLOW-UPS rather than patched in
> api.md, which this wave reads only."*
>
> and `internal/api/router_test.go:148` — *"The spec marks all three login routes app-group; the table
> declares them open because a gated login route cannot authenticate anyone … Naming them here means
> fixing api.md makes this test fail loudly and the entry get deleted, rather than the disagreement
> quietly persisting in a comment."*

**Status: Closed on the spec side.** Re-checked: `api/openapi.yaml:317`, `:360` and `:399` all now
read `x-auth-group: open`, matching the table. The three `specGroupDeviations` entries at
`internal/api/router_test.go:156-159` and the docblock at `internal/auth/routes.go:62` describe the
state before that and are the ones left behind.

### F7 — api.md named no path for serving the spec itself

WP6 contract 1 says *"Serve `api.OpenAPIYAML` at the path api.md specifies"*, and §2.1's route table
held 46 API paths and none of them was the document itself. The path the code chose is the one the
repo layout implies — `/api/openapi.yaml`, the file's own name under the directory it lives in — and
it sits in the app group rather than the open one, because §2.1's open set is a closed list of six
routes and adding a seventh would edit the spec in code.

> **Pointed at by** `internal/auth/routes.go:88` — *"api.md names no such path — the gap is recorded in
> the WP6 FOLLOW-UPS — so the path here is the one the repo's own layout implies."*
>
> and `internal/api/openapi.go:13` — *"The path is therefore the one the repo layout implies … and the
> gap went to the WP6 FOLLOW-UPS. WP40 closed it: the spec now declares the route (`getOpenAPISpec`)
> and §2.1's table names it alongside the SPA shell."*

**Status: Closed**, by WP40, on the citing text's own account and corroborated by
`internal/api/router_test.go:141-149` (*"WP40 declared all three, so none is table-only any more"*).

### F8 — the local-credentials Secret has two names

`api.md` §2.3 calls it `cmux-manager-web-credentials` and marks the name assumed. The merged manifest
ships `cmux-manager-web-auth`, and `architecture.md` §3 names the same Secret under that name. The
manifest is the deployed artefact, so its name is the code's default.

> **Pointed at by** `internal/auth/local.go:23` — *"api.md §2.3 calls it
> `cmux-manager-web-credentials` and marks the name assumed; the manifest is the deployed artefact, so
> its name is the default and the doc gap goes to the WP6 FOLLOW-UPS."*

**Status: Closed**, by WP64 (wave 22). `docs/api.md` §2.3 now reads `cmux-manager-web-auth` and the
**(**assumed**)** marker is off — the manifest's name is the shipped one. `api/openapi.yaml`'s
`/api/v1/login/local` description carried the same assumed name and is corrected with it. What
still carries `cmux-manager-web-credentials` is the historical record: this entry's own citation,
the work-package files that quote it, and the comment the entry was pointed at — see **F33**.

### F9 — `Issue` seeded `expiresAt` at the absolute cap, making refresh permanently inert

`Refresh` recomputed the deadline from nothing while `Issue` seeded `expiresAt` at
`issued+Absolute`; with the cap as the seed, `exp.After(expiresAt)` is never true and the extend
guard makes Refresh inert forever, so the idle window never moves.

> **Pointed at by** `internal/auth/session_test.go:336` — *"For the slide to be observable at all,
> Issue must seed expiresAt at min(Idle, Absolute) rather than at the absolute cap: a seed at the cap
> would make the cap comparison below inert forever, and the idle window would never move — the exact
> bug WP9's FOLLOW-UPS recorded at session.go:178."*
>
> and the record that survived in the tree, at `docs/work-packages/wave5-wiring-api.md:106` —
> *"**`internal/auth/session.go` — the frozen idle window (WP9 follow-up, fixed in this commit).** …
> **The Issue-side seed change (`min(now+Idle, now+Absolute)` instead of the cap) is load-bearing and
> easy to miss.**"*

**Status: Closed**, in WP16. The second citation is the only surviving prose for this entry; it is
reproduced because the test comment points at it and it is in the tree.

### F10 — a Clear-only logout leaves the session valid server-side

`Clear` is the client-side half of a logout: `MaxAge -1` plus an epoch expiry tells the browser to
drop the cookie, and it deliberately leaves the server-side table alone. The store has no `"logout"`
method that combines both halves, which is the reason a captured cookie stays valid after a
Clear-only logout.

> **Pointed at by** `internal/auth/session_test.go:472` — *"It deliberately leaves the server-side
> table alone — the store has no 'logout' method that combines both, which the WP9 FOLLOW-UPS report
> as the reason a captured cookie stays valid server-side after a Clear-only logout."*

**Status: Closed**, in WP61. The store now carries the combined method: `SessionStore.Logout` —
`Revoke` then `Clear` — and `POST /api/v1/logout` (index row 40, api.md §2.8) calls it, so the
Clear-only logout the entry describes is a shape the app can no longer produce through its own
endpoint. Evidence: `internal/auth/session.go` (`Logout`), `internal/auth/session_test.go`
(`TestSessionStoreLogout` — each half observed failing independently under mutation), and
`internal/api/login.go` (`handleLogout`).

### F11 — the OIDC audience check is skipped when no `client_id` is set

`rp.cfg.ClientID != ""` guards the audience comparison, so with `--oidc-client-id` empty a token
minted for anyone verifies. `Validate` requires the client id, but `New` never calls `Validate` — so
`--auth=oidc` with an empty client id starts and then accepts any audience.

> **Pointed at by** `internal/auth/oidc_test.go:831` — *"Validate requires the client id, but New never
> calls Validate (see the WP9 FOLLOW-UPS), so --auth=oidc with an empty --oidc-client-id starts and
> then accepts any audience."*

**Status: Closed — description corrected**, in WP60. `NewOIDCRP` called `Validate()` nowhere:
`Validate` has always required the client id and the constructor never asked. `newOIDCRP` now does,
gated on the new `oidcEndpointsComplete` — the full endpoint set `DefaultOIDCConfig` returns, the
shape `cmd/cmxweb` assembles — so an invalid OIDC config is a construction error rather than a
permissive runtime. The gate is the measured part: ungated, the constructor breaks 143 tests across
`internal/api`, `internal/auth` and the proofs, because every consumer but `auth.go` builds its
config by hand out of two or three fields. Two caveats the register should carry, both found while
measuring. (i) The original citation grepped `Validate()` inside `oidc.go` only; `auth.go:311` has
called it since WP19 under `oidcConfigured(cfg.OIDC) && consulted`, so the deploy path `--auth=oidc`
with an empty client id was already a startup error. F11's live residual was every caller that is
not `auth.New`. (ii) `Verify`'s audience check is still gated on `rp.cfg.ClientID != ""` — the
package chose the constructor fix over making the request-time check unskippable, and that half is
deliberately left as it was.

*(WP61 re-checked caveat (i) against the tree while writing this line: `internal/auth/auth.go:310`
reads `if oidcConfigured(cfg.OIDC) && (app.Accepts(KindOIDC) || metricsMode.Accepts(KindOIDC))`,
and `:311` calls `cfg.OIDC.Validate()`.)*

### F22 — `oidc.go`'s `!= ""` guard counts the `REPLACE-ME` placeholder as a configured client secret

`Exchange` chose its client-authentication shape at two sites — `internal/auth/oidc.go:341`'s
`ClientSecret == ""` and `:352`'s `ClientSecret != ""` — and neither could tell a configured secret
from an unrotated placeholder. `docs/deployment.md:601` ships `oidc-client-secret: "REPLACE-ME"`,
the deployed secret at `ade-sandbox` decodes to exactly that string, and the non-empty placeholder
satisfied both tests: the app authenticated as a confidential client holding a value that is
definitionally not a credential.

> **Pointed at by** `internal/auth/oidc.go:329-334` — *"Client authentication rides on the request in
> one of two shapes, chosen by whether a client secret is configured … sending it twice is how a
> body/header disagreement becomes a silent `invalid_client`"* — the condition the docblock described
> as *"a client secret is configured"* was `!= ""`, which the placeholder satisfied.
>
> and `docs/work-packages/README.md:600` — *"The fix that shortens it permanently is to send the
> secret **iff one is configured**, which makes the app correct in both row states instead of
> correct-today."*

**Status: Closed**, by WP56. The two sites now call one predicate,
`OIDCConfig.hasClientSecret()` — non-empty and past the `placeholderClientSecret` constant — and
both halves move together: fixing only one site would produce the body/header disagreement the
docblock names, a request with no body `client_id` and no Authorization header. `NewOIDCRP` warns
once at construction when the secret is the placeholder (the RP does not refuse to start; the
warning names the config key and the mounted file, never the value). `TestOIDCRPExchangeClientAuth`
carries the placeholder row and asserts the public-client shape as a pair, and
`TestNewOIDCRPPlaceholderSecretWarning` pins the warning's text.

### F51 — a rejected authorisation code is reported as a server error, because the token endpoint's body is discarded

`Exchange` reads the response body only on the success path. On a non-200 it records the status code
and drops the body:

> **Pointed at by** `internal/auth/oidc.go:455-457` — *"if resp.StatusCode != http.StatusOK { return
> nil, fmt.Errorf(\"auth: oidc: token exchange: unexpected status %d\", resp.StatusCode) }"*.

So the three things RFC 6749 §5.2 puts in that body — `invalid_grant` (the code is spent, expired, or
was never issued: a **normal** outcome for a replayed or stale callback), `invalid_client` (our
credentials are wrong: a **deployment** fault needing an operator), and `server_error` (the IdP itself
is broken) — arrive at the caller as one indistinguishable untyped `fmt.Errorf`. `WriteAuthError` then
routes it through `auth.Status`/`auth.Code`, which have no type to work with and fall through to
`500 internal`, and its own `if status == http.StatusInternalServerError { message = "internal error" }`
overwrites the message — so even the status code the app *did* learn is lost to the client.

Observed on the deployed app rather than inferred: `GET /login/callback` with a valid `state` and a
bogus `code` answers `500 {"error":{"code":"internal","message":"internal error","requestId":"…"}}`,
while the same request with a wrong `state` correctly answers
`401 {"error":{"code":"invalid_state", …}}`. The state check is right; the exchange's error path is the
half that cannot tell a user error from a server one.

**Why this is worth more than a wording fix.** The wrong-secret case is the one that held M3 open for two
waves, and its symptom through this path is a generic 500 naming nothing but `internal` — an operator
facing a bad `client_secret_file` and a user facing a stale callback see the same response. The fix is
to read the body on the non-200 path, parse §5.2's `error` field, and return a typed auth error so
`auth.Status`/`auth.Code` can answer `400 invalid_grant` (and `invalid_client` distinctly) instead of
falling through. `docs/api.md` §1.3's table needs a row for it: the table covers `invalid_request` 400
for "§2.2's callback" but names no code for a code the IdP rejected.

*This prescription was superseded by WP71 and the closure below records what shipped instead of it.*
The entry asked for `400 invalid_grant` and a **new §1.3 row**; WP71 returned a constructed `*AuthError`
and let `auth.Status`/`auth.Code` route it through the row the table **already carries** —
`unauthenticated` at 401 (`docs/api.md:57`) — so no row was added and `auth.go` was not touched. The
codes are distinguished in the message rather than in a new code, which is what the entry's actual
complaint (three causes arriving as one indistinguishable error) needed. The 400-vs-401 difference is
the part the entry and the brief disagreed on; the brief's typed-error design is the newer text and is
what the code implements.

`internal/auth/oidc_test.go:857` **demonstrates the discard rather than catching it** — the row feeds a
body of `{"error":"invalid_grant"}` with a 400 and asserts only the string
`"auth: oidc: token exchange: unexpected status 400"`, so the test pins the loss instead of pinning the
`error` field. A test that asserted the parsed `invalid_grant` would fail today, which is the point.

**Status: Closed**, by WP71 (wave 25). `Exchange`'s non-200 path reads the body through
`io.LimitReader` capped at 64 KiB (`maxTokenErrorBodyBytes`; the package's precedent is `jwks.go`'s
`jwksMaxBytes`, sixteen times larger — a JWKS grows with rotation history, a §5.2 envelope is two
fields), and `tokenRejectedError` turns it into a **constructed** `*AuthError`. `auth.Status` and
`auth.Code` branch on the type (`auth.go:205` compares `ae == ErrCSRF` by pointer), so the rejection
lands on §1.3's existing `unauthenticated` 401 row: no new row is needed and `auth.go` is untouched.
The Cause carries the IdP's RFC 6749 §5.2 `error` value when it is code-shaped (`[a-z0-9_-]`, ≤64
bytes) and the `error_description` when present, under a 160-rune rune-boundary cap; a body with
nothing parseable falls back to the exact pre-F51 wording, so the new sentence appears only when there
is a fact to state. Constructed rather than sentinel like `ErrCSRF` because a sentinel's Cause is fixed
at package init and cannot say *which* OAuth error the IdP named. `TestOIDCRPExchangeRejection`
replaces the pinned-loss row at `oidc_test.go:857`: across `invalid_grant`/`invalid_client`/
`server_error` and the malformed-body cases it asserts the Status/Code pair, the surviving value, and
that no two rows share a message.

### F52 — the token exchange success path decodes the response body unbounded

`Exchange`'s 200 path (`internal/auth/oidc.go:459-461` at `94dd8ec`; `:465-468` after WP71) decodes
with `json.NewDecoder(resp.Body).Decode(&tr)`. `json.Decoder` streams, so a compromised or malicious
token endpoint answering 200 can pick the size of every string it lands on `TokenResponse` — the same
memory claim WP71 bounded on the error path (F51's brief made it a finding rather than a silent fix:
*"if it does not [read bounded], that is a finding for F52"*). `jwks.go` already reads its fetches
through `io.ReadAll(io.LimitReader(resp.Body, jwksMaxBytes))`; the fix is the same shape around the
success decode.

> **Pointed at by** `internal/auth/oidc.go:465-468` — the `var tr TokenResponse` /
> `json.NewDecoder(resp.Body).Decode(&tr)` pair, which WP71 left deliberately untouched because
> bounding it is a separate change from bounding the error path.

**Status: Closed**, by WP75 (wave 26). The 200 path reads through `io.ReadAll(io.LimitReader(...))`
capped at `maxTokenSuccessBodyBytes` (1 MiB) and `json.Unmarshal`s the bytes — `jwks.go`'s shape, not
`json.Decoder`'s. The number is deliberately not the error cap's: a success body carries up to three
JWTs whose sizes grow with the `groups` claim set this app consumes, and the two failure modes are
asymmetric — a cap too low turns a legitimate large `id_token` into a login failure, breaking the honest
case to defend against the dishonest one, while a cap too generous costs one megabyte per login. That
asymmetry, not the neighbouring constant, is what decides the size, and the docblock carries the argument
rather than the value alone.

Both response paths now call one `readBodyCapped` helper with the cap as a parameter, which closes the
two-idiom split that let this be filed beside F51 at all: F51 bounded one half in one style and the other
half stayed `json.Decoder` in another. `jwks.go:353` was not converted — not WP75's file this wave, and
its contract surfaces the read error where the helper swallows it.

`TestOIDCRPExchangeBodyCap` pins the boundary from both sides with bodies of 1048575 / 1048576 / 1048577
bytes: the two under-cap rows must decode and the over-cap row must die with the exact
`decode: unexpected end of JSON input`. The body is valid JSON **only if read whole**, so the test cannot
pass on code that forgot the cap — and the targets are literals rather than derived from the constant,
because deriving them made the cap→1 mutation die with `panic: negative Repeat count` instead of a named
failure, which is a test that follows the code under mutation and proves nothing. Three mutants were run
between author and orchestrator and each died differently: restore `Decode` (the over-cap row), cap→1
(both under-cap rows), cap→512 KiB (both under-cap rows naming `524288`). The residue is **F56**.

### F12 — the metrics example named a metric the allowlist does not serve

`SessionMetricsResponse`'s example named a series `container_cpu`, which is the PromQL metric *inside*
`session_cpu`'s query rather than an allowlist name the API speaks; the allowlist name is what the
handlers echo back. WP14 restated it as a scope item: *"an example that names a non-existent metric is
now provably wrong rather than probably wrong"*, since WP37 made `ValidateNamed` grade rendered
queries against the allowlist.

> **Pointed at by** `internal/api/sessions.go:1332` — *"openapi's SessionMetricsResponse example names
> a series 'container_cpu', which is the PromQL metric inside session_cpu's query rather than the
> allowlist name the API speaks; the allowlist name is what these handlers echo back (the doc gap is
> in FOLLOW-UPS)."*

**Status: Closed.** Re-checked: `api/openapi.yaml:2334` now reads `metric: {type: string, example:
session_cpu}` — no `container_cpu` survives anywhere under `api/`. In `docs/` the string remains only
as the raw cadvisor metric in observability.md:258 and data-flow.md:251, and in the three documents
that name the gap itself (`wave14-handler-residuals.md:64`, `wave18-follow-ups-doc.md:38`, and this
file). As with F5, the docblock at `internal/api/sessions.go:1332` still describes the old example.

### F13 — the lease-revoke body had no schema

`api.md`'s table shows the `{"reason": …}` body inline while `openapi.yaml` declared no schema for
it, so the handler's shape was read from the spec's example rather than from the spec.

> **Pointed at by** `internal/api/leases.go:143` — *"api.md's table shows the body inline but
> openapi.yaml declares no schema for it — the gap is in the WP6 FOLLOW-UPS. The shape is read from
> the spec's example, `{"reason": "…"}`."*

**Status: Closed.** Re-checked: `api/openapi.yaml:1306-1314` now declares the `requestBody` with
`required: [reason]`. The comment at `internal/api/leases.go:143` predates it and stays.

### F14 — a Secret's `addedAt` / `addedBy` are fields with no field

`api.md` §6.1's response carries `addedAt` and `addedBy` per key but names no field for either, and
the Secret's only documented field is the key material itself. They ride as the annotations
`cmux.io/added-at` and `cmux.io/added-by` — the Kubernetes convention for write metadata, and the only
place a write can put them without changing the key. A Secret without them returns the fields empty,
which is the honest answer for material the manifest created.

> **Pointed at by** `internal/api/sessions.go:1389` — *"§6.1's response carries addedAt and addedBy per
> key but names no field for them … Asking WP31 to name them in §6.1 is in FOLLOW-UPS."*

**Status: Closed**, by WP65 (wave 23). `docs/api.md` §6.1 now names the source: a sentence after
the example states that `addedAt`/`addedBy` are read from the annotations `cmux.io/added-at` and
`cmux.io/added-by` on the Secret, and that a Secret without them returns the fields empty. The JSON
example is unchanged — it was already right; what was missing was the sentence. (The docblock that
sent the reader here still says the asking *"is in FOLLOW-UPS"* in the present tense — recorded as
F34.)

### F15 — `not_implemented` has no row in api.md §1.3's code table

The scaffold's 501 body names the route so a caller can tell "not built yet" from "broken". api.md
§1.3's error-code table has no entry for it, because the spec describes the finished product and has
no concept of an unimplemented endpoint. The code was given as `not_implemented` rather than dressed
up as `internal`.

> **Pointed at by** `internal/api/response.go:324` — *"api.md §1.3's code table has no entry for it …
> The code is `not_implemented` and the gap is recorded in the WP6 FOLLOW-UPS rather than dressed up as
> `internal`."*

**Status: Closed**, in WP31. `docs/api.md:66` now carries the row —
`` `| not_implemented | 501 | Declared route with no handler body yet (the M2 scaffold marker) |` ``
— and `:68` records that `invalid_request` and `not_implemented` were missing until WP31. The status
line had stayed *Open* past the fix; WP65 flipped it.

### F16 — the SPA did not replay a gated write under `?dryRun=true`

WP38's accepted scope deviation: `internal/api/sessions.go` was on neither that package's owned list
nor its do-not-touch list, and the change was two comment lines. The `writeGate` docblock said the
client did not send the confirmation header yet, and shipping the client fix without editing that
sentence would have left the source describing a state it had just ended.

> **Pointed at by** `docs/work-packages/merged-branches.md:71` — *"The `writeGate` doc block said 'web
> /src/api/client.ts does not send it yet (recorded in FOLLOW-UPS)' and shipping the client fix
> without editing that sentence would have left the source describing a state it had just ended."*

**Status: Closed**, by WP38. Re-checked: `internal/api/sessions.go:1441` now reads *"web/src/api/
client.ts sends it (WP38): the confirmed half of a gated write replays under the …"* — the sentence
was edited, which is exactly what the deviation clause allowed.

### F56 — a body cut by the cap and a body cut on the wire produce the same decode error

WP75 closed F52 by capping the token exchange's success read at 1 MiB, and the entry it closed had
predicted this precisely: *"If you want the two distinguishable, that is a second finding, not
something to fold in silently."* It was not folded in. `readBodyCapped` swallows the read error and
returns the bytes it got, so a 3 MiB response from a lying peer and a 200 whose TCP connection died at
600 KiB both yield `auth: oidc: token exchange: decode: unexpected end of JSON input`. The exchange
behaves correctly in both cases — neither body is accepted — but the operator cannot tell "the IdP sent
something absurd" from "the network cut off mid-answer", and those want different runbooks.

**Status: Closed**, by WP79 (wave 28), `101ba82`; filed by WP75 (wave 26) while closing F52. The fix is not to widen the error string:
`readBodyCapped` discards the error `io.ReadAll` returns, and the two cases differ only in whether that
error is non-nil and whether the byte count equals the cap. Carrying either into the message is a
decision about how much of the internal read shape `Exchange`'s error contract should expose, which is
why it is an entry and not a one-line change. `jwks.go:353` has the same property and its contract is
the counter-example — it returns the read error, so it cannot be silently aligned with a helper that
swallows it.

WP79 took the first option the entry's own framing offers and made the helper return `([]byte, error)`
— verbatim the shape `jwks.go`'s `getJSON` has had, which is the contract this entry cited as the
counter-example. The rule the two call sites now share is *parse first, classify only on failure*: a
complete, parseable body is an answer whether the transport grumbled afterwards or not, so the read
error explains a failed answer and never a successful one. That is what keeps F52's
"exactly-the-cap" row green under the new contract rather than merely re-pinned.

The entry left one case unowned and the brief forced it: a read that ends **exactly at the cap with
an error**. WP79 gives it to the wire side — `readErr != nil` is checked before `len == limit` — and
the reasoning is the part worth keeping: the error is a fact about the transport and the length is
only a fact about the size, so when the two disagree the error is the one that says why the read
stopped. It also rejects *widening the message only* with a reason the entry asserted but did not
prove: with the error swallowed the call site has only `len(body)` to work with, and the
at-cap-with-error case is exactly the one length cannot classify, so the message cannot be widened
from a fact the helper threw away.

Two mutants, and they test different code. WP79's flipped `readErr != nil` to `== nil` in
`tokenRejectedError`, killing that path's two truncation rows while all four 200-path rows passed.
The orchestrator's was the shared helper itself (`return body, nil`), which sits upstream of both
call sites and so had to kill one row in each: both wire rows failed, both cap rows and all three
`TestOIDCRPExchangeBodyCap` rows survived. A call-site mutant dying and a helper mutant dying is not
the same evidence twice — the second is what proves the error is actually carried rather than merely
branched on.

### F62 — a truncated §5.2 envelope still claims a code: `tokenRejectedError` parses with an ignored error, and Go's Unmarshal is partial

`tokenRejectedError` does `_ = json.Unmarshal(raw, &ter)` and then trusts `ter.Error`.
`encoding/json` decodes a struct member by member and stops at the first error, so members that
arrived *before* a truncation stay populated. A §5.2 body cut after the `error` member has completed
— `{"error":"invalid_grant","error_description":"AAA…` with the wire dying inside the description —
leaves `ter.Error == "invalid_grant"`, `isOAuthErrorCode` says yes, and the rejection reports
`the token endpoint rejected the code: invalid_grant: AAA…` with no word about the cut.

This predates WP79 — the ignored error is F51's original code — and F56 does not cover it: F56
changed how the *fallback* speaks, and this body never reaches the fallback, because the partial
decode hands the function a code to claim. It surfaced while writing WP79's fixture, which has to cut
the wire *before* the `error` value completes precisely so the truncation note stays visible, and the
test's comment now names this entry as the reason. The fix is one clause with the same shape as the
branch F56 added: capture the Unmarshal error and prefer the truncation note whenever the read shape
says the body was cut.

**Status: Closed**, by WP82 (wave 30), `d6b35a9`, merged `c36bb79`. The precedence the branch adopted is the
brief's third door: a code is claimed only when the `error` member itself completed, a description
only when it completed, and on a cut body the truncation note rides the claim as a parenthetical — so
the non-200 path now distinguishes four outcomes (complete-with-code, complete-without, cut-with-code,
cut-without) where F56 had shipped the last two as one shape. Option A (note replaces code) was
rejected because the walk knows from the bytes that the member arrived, so it discards information the
body legitimately delivered and collapses the two cut shapes exactly where they differ; unconditional
option B was rejected because a body that *did* decode would wear a note it did not earn, and on
go1.26 the description would be empty rather than partial, making the cut-after-`error` row
indistinguishable from a whole body. The mechanism is a new `salvagedErrorEnvelope` — a
`json.Decoder.Token()` walk over the cut bytes — and it exists only because of what WP82 found while
writing the test, filed as [F66](#f66--f62s-premise-was-pre-1-26-encoding-json-gomod-s-floor-already-validates-before-it-fills): **the
behaviour this entry describes is pre-1.26 `encoding/json`, and go.mod's floor validates before it
fills**, so the silent claim F62 predicted could never have fired on any toolchain this repo builds
with. An entry can therefore be both correctly-filed and never-manifested, and the fix is still
required: it makes the source correct on decoders that do fill partially.

Original filing: filed by WP79 (wave 28) while closing F56.

### F66 — F62's premise was pre-1.26 `encoding/json`: go.mod's floor already validates before it fills

Filed by WP82 (wave 30) while closing [F62](#f62--a-truncated-52-envelope-still-claims-a-code-tokenrejectederror-parses-with-an-ignored-error-and-gos-unmarshal-is-partial).

F62's entry and WP79's fixture comment in `oidc_test.go` both assert that `encoding/json` "decodes a
struct member by member and stops at the first error, so members that arrived *before* a truncation stay
populated." That was true — until go1.26.0. `Unmarshal` now runs `checkValid` before it fills:
`/opt/go/src/encoding/json/decode.go:107`, whose own comment reads *"Avoids filling out half a data
structure before discovering a JSON syntax error."* A syntax error leaves the struct **entirely zero**.
So on any toolchain this repo builds with, a cut body arrives with `ter.Error == ""`,
`isOAuthErrorCode("")` says no, and the pre-F62 code always took the fallback — the silent claim F62
described could never fire. `go.mod:3` pins `go 1.26.0` and `Dockerfile:22` pins
`golang:1.26-alpine@sha256:ecb67f98…`, and `decode.go` is byte-identical (`md5 eefe8dbc…`) across all
three cached toolchains (go1.26.0, go1.26.9, go1.26.12) and `/opt/go`, so this holds for the whole
supported range rather than one build.

The register caught a **semantics drift, not a live bug** — and the fix was still required, because
WP82's rows fail without it on go1.26 *by restoring* the partial fill by hand rather than because the
old code emitted a claim. Two footnotes for whoever inherits it: the go1.26.0 toolchain binary refuses
to run when `GOROOT=/opt/go` overrides its own root (`compile: version "go1.26.8" does not match go
tool version "go1.26.0"`), so cross-toolchain verification has to lean on the byte-identical source
instead of running both compilers. (That host value is itself now fixed in the Makefile — see
[F75](#f75--make-handed-every-go-recipe-a-stale-goroot-so-make--s-lint-was-red-on-a-machine-that-was-fine)
— so the workaround this footnote prescribed, `env -u GOROOT`, is now what the build does on its own.)

**Status: Recorded**, by WP82 (wave 30) in its report and filed here on merge `c36bb79`. Recorded rather
than Open because there is nothing left to do: the behaviour is a property of the toolchain, the fix is
in, and the entry's job is to stop the next reader re-deriving F62 against a decoder that cannot
produce it. Verified by the orchestrator independently of the report — the `checkValid` line, the
`go.mod` floor, the Dockerfile pin and the four-way md5 agreement were each re-checked before filing.

### F67 — `salvagedErrorEnvelope` ends its walk early on a nested object holding a non-string value

Found by the orchestrator while reviewing WP82 (`d6b35a9`), after the merge — so it is a finding about
merged code, not a review note that could have been fixed in the branch.

The helper's docblock says *"Nested members are skipped by a depth count, so an `error` inside a nested
object is not the top-level member."* The depth count is right for **identifying** nesting, but the
top-level key/value state machine is also applied *inside* nested values, so a nested member is not
skipped — it can end the walk. At `depth > 1` a non-string scalar reached in key position hits
`if !isStr { return code, desc }`, which returns before the walk reaches any later top-level member:

| body (cut inside `error_description`) | salvaged `code` |
|---|---|
| `{"error":"invalid_grant","error_description":"AA` | `invalid_grant` |
| `{"meta":{"b":"x"},"error":"invalid_grant","error_description":"AA` | `invalid_grant` |
| `{"meta":[1],"error":"invalid_grant","error_description":"AA` | `invalid_grant` |
| `{"meta":{"b":1},"error":"invalid_grant","error_description":"AA` | **empty** |

The last row is the defect: `meta`'s value is an object containing a number, so `1` is read in key
position, fails the `isStr` test, and returns — discarding an `error` member that had completed. Every
other nesting shape recovers it. The string-valued case works because the nested value is consumed *as a
key*, which flips `wantKey` back and lets the walk reach `}` and resume normally.

Scope: narrow and not merge-blocking. RFC 6749 §5.2 error bodies carry exactly two members, so no
conformant issuer puts an object-typed member before `error`; the shape needs a non-standard body **and**
a cut. The fix is one clause — at `depth > 1`, consume tokens until the matching close delimiter instead
of running the depth-1 state machine — plus a row for the fourth body above, which no current test
covers.

**Status: Closed**, by WP83 (wave 31), `677ab49`, merged `8e6d0ee`. The fix makes the invariant structural
rather than patching the one literal this entry named: `if depth > 1 { continue }` before the state machine,
and `wantKey = depth == 1` in the close-delimiter branch, so a token is interpreted as a member name only
when it is a direct member of the top-level object. The brief had ruled out the two symptomatic fixes —
special-casing "number in key position", which leaves booleans, nulls and array elements as the same defect
wearing different literals, and widening `isOAuthErrorCode`, which belongs to F62's settled contract — and
the branch took neither.

**The entry understated its own class, and WP83 corrected it rather than implementing past it.** This entry
named *a number inside `meta`*; the actual class is **any non-string inside any nested value** — booleans,
nulls (which `Token()` hands over as `nil`), and a two-element numeric array `[1,2]` all died under the
pre-fix code too, because one number flips `wantKey` back and a second does not. The closure therefore
carries seven dead rows where this entry described one, and the test table names every value class so a
partial fix dies loudly instead of hiding.

**Verification the report earned by being checkable.** Its pre-fix claim was reproduced directly rather than
trusted: the branch's `oidc_test.go` was run against the base commit's `oidc.go` in a throwaway worktree and
exactly the six rows it named failed while the other eight passed — 6 FAIL / 8 PASS across all 14 sub-tests.
The author's two mutants removed the skip and narrowed it to `depth > 2` (6 rows die either way); the
orchestrator's over-broadened it to `depth > 0`, killing 13 of 14 — only `a_body_that_was_never_an_object`
survives, correctly, since it expects an empty salvage. Presence, narrowing and broadening each change the
outcome, which is what a structural fix looks like under mutation.

Original filing: filed by the orchestrator on merge `c36bb79`. Found by reading the walk against its own
docblock and confirmed by running `salvagedErrorEnvelope` over the four bodies above in a throwaway test
file, which was then removed (`git status` clean before the merge).

### F63 — an OIDC session has no username: the mapping reads `email`, freeidp sends `preferred_username`, and the SPA renders a blank name

`OIDCRP.Subject` at `oidc.go:688` sets `Username: c.Email`. `dto.User.Username` is
`json:"username,omitempty"` (`dto.go:481`), so an empty email does not merely omit the field — it
removes the username from the API's answer to "who am I". The id_token freeidp mints for
`cmxweb-e2e` carries `sub`, `preferred_username`, `name`, `given_name`, `family_name`, `locale`,
`auth_time` — and **no `email` claim at all**, which the captured fixture at
`internal/auth/jwks_test.go`'s `realFreeIDPToken` shows directly. So every OIDC login this app has
ever completed produced a subject with an empty username, and the SPA's sidebar and topbar render
nothing where a name belongs. The live answer is `{"id":"cmxweb-e2e","source":"oidc",
"sub":"cmxweb-e2e","role":"read-only"}` — the identity is in `id` and `sub` and nowhere in
`username`.

`Claims` (`oidc.go:380`) does not parse `preferred_username` at all, so the field the issuer *does*
send for exactly this purpose is available only in `Claims.Raw`. The fix is the OIDC-standard
precedence, not a special case for this issuer: `sub` is the only claim RFC 7519 §4.1.2 requires, so
the username can never legitimately be empty when the subject exists.

**Status: Closed**, by WP80 (wave 29), `f420d80`; filed by the orchestrator while verifying WP78's
merge, and *predicted* by WP78 itself as finding (c) in its report — it wrote the
`expect(me.username).toBe(USERNAME)` assertion knowing it would fail and marked it "unconfirmed
(needs the merge)". The merged run confirmed it: the leg went from 1 pass / 4 fail on the pre-WP77
base to 5 tests with exactly this one failing, `Expected: "cmxweb-e2e" / Received: undefined`. It is
the first bug the e2e framework found that the Go suite and the pre-existing tests both could not:
the unit tests mint their own claims and always populate `email`, and the local-profile legs never
touch the OIDC mapping.

The precedence the code implements is **`preferred_username` → `email` → `sub`**, and this entry's
body originally said `email` first — which was the bug's own order restated as the fix. WP80's brief
forced the ruling rather than leaving it open, and the argument that settled it is the consistency
one: `local.go:213` sets `Username: user.Username` and keeps `Email: user.Email` separate, and
`token.go:36` sets `Username: t.Owner`, so `Subject.Username` means *the account's name* in every
other credential kind and the OIDC branch was the only one putting an address there. Putting `email`
first would have kept the bug for exactly the users who have both claims and demoted
`preferred_username` to a rescue for the ones the bug already half-worked for. OIDC Core §5.1 defines
`preferred_username` as "Username or preferred identifier for the End-User" and `email` as an address;
the entry had conflated them.

`usernameFromClaims` walks the chain and trims each candidate, so a whitespace-only claim counts as
absent and the value that ships is never padding. The consequence the brief required be owned: for an
OIDC subject with both `email` and `preferred_username`, `/api/v1/me`'s `username` now changes value
from the address to the username, and a test row pins it so it cannot be silently reverted. The
comment at the old `oidc_test.go:1570` — *"the email is the username: freeidp has no separate username
claim"* — is where the bug started, and it is corrected in place rather than patched around, because
the repo's own `realFreeIDPToken` fixture refutes it.

Verified on the merged tree rather than on the branch: `go test ./... -count=1` exit 0 across 12
packages, `make -s lint` exit 0, and `make e2e E2E_PORT=8090` at **58 passed** — the first package in
this repo with a green e2e suite as its acceptance criterion, against a 57-passed baseline on the same
port where `16-oidc-login.spec.ts:268` was the only failure. Three mutants: the author's removed the
`email` leg (killing exactly the two rows whose answer is an email), and the orchestrator's removed the
`sub` leg — the one candidate the author listed as untested — killing exactly `sub_alone` and
`both_human-facing_claims_blank` with six survivors, grep-confirmed before the result was believed.

### F58 — ES256 signatures are verified in the encoding RFC 7518 forbids, so no real token has ever verified

`internal/auth/jwks.go:399` verifies an ES256 id_token with `ecdsa.VerifyASN1(ecKey, sum[:], sig)`, where
`sig` is the base64url-decoded third segment of the JWS. `VerifyASN1` parses **DER**. RFC 7518 §4.1.4
requires a JWS ES256 signature to be the base64url of the fixed-length `R||S` concatenation — 32 bytes
each for P-256, 64 total — and says so in as many words; DER is the SSH wire form, not the JWS form. The
two encodings are not interchangeable, and the branch only ever accepts the one Go's own ASN.1 marshaler
produces.

Measured against a live freeidp id_token on 2026-12-22 — obtained through the real authorization-code
flow with a hand-driven PKCE pair, not from a fixture — for the key the token names
(`alg: ES256`, `kid: aCRH0cdcyk3fK5oV`):

    signature segment: 86 base64url chars -> 64 bytes          <- the raw R||S form
    re-marshalled to SEQUENCE{r,s}: 71 bytes -> would encode to 95 chars
    VerifyASN1(raw 64-byte sig)  -> false   <- what the app does today
    VerifyASN1(DER from R||S)    -> true    <- same key, same signing input, same library

So the token carries the raw form, the app asks for DER, and the answer is `false` for every token the
issuer signs. The docblock above the `switch` cites **§3.4**, which is RSASSA-PKCS1-v1_5 — the RSA
section — for a rule that lives in §4.1.4; the RS256 branch is correct, since `rsa.VerifyPKCS1v15`
consumes exactly what `SignPKCS1v15` emits. Only the ECDSA branch is wrong.

The reason it shipped green is the fixture suite. `jwks_test.go:142`'s `ecSigner` mints its fixture
signature with `ecdsa.SignASN1` and `jwsSigned` base64url-encodes those DER bytes straight into the JWS,
so the test's token and the code's verifier share the same wrong encoding and agree with each other.
Every ES256 fixture in the package is a token no IdP would issue, and `TestOIDCRPVerifySignature`'s
`"ES256, signed by the published key"` row at `:686` passes on code that cannot log a single user in.

This is the last thing keeping M3 open. `GET /login/callback` with a real code returns 500 —
`auth: oidc: id_token signature does not verify (ES256, kid "aCRH0cdcyk3fK5oV")` — for every OIDC login,
so the deployed app serves only `mode: local` users. The fix shape is to decode the segment, require
exactly 2×32 bytes for a P-256 key, split into `r` and `s`, and verify that — `ecdsa.Verify`, or a
three-line `asn1.Marshal` back to DER in front of the existing `VerifyASN1` — and then fix `ecSigner` to
emit the raw form so the fixtures stop test-driving the bug, keeping a DER-signed row to pin which
encoding the code accepts and why.

**Status: Closed**, by WP77 (wave 27), `5e5b3b7`. The ECDSA branch now requires exactly 2 × 32 bytes
and verifies the split with `ecdsa.Verify(ecKey, sum[:], r, s)` — the strict reading of §4.1.4, with no
DER fallback — and the docblock cites §4.1.4 while saying plainly that §3.4, the citation it carried, is
the RSA section. The strict choice is argued in the docblock itself rather than just stated: a tolerant
verifier, raw first and DER on a length miss, cannot tell a conformant peer from a broken one, which is
how this survived — the app's only ES256 peers were itself and a fixture suite minting the wrong form.
The wrong-length case keeps its own error string, so a malformed segment and a bad signature are now
separate failures; sharing one message is why the measurement above had to be a hand-driven exchange
rather than a log line.

`ecSigner` mints the raw form now (`ecdsa.Sign` with `FillBytes`), and `ecSignerASN1` survives beside it
so the table can carry a DER row that pins the strict rejection instead of inheriting it. The captured
id_token is itself a fixture — `realFreeIDPToken`, byte-identical to the token this entry's measurement
came from — so the suite tests the encoding a real issuer emits instead of the one this repo invented,
which was the finding's other half. The real-document JWKS fixture went to twelve keys on re-capture; the
2026-12-20 capture had eleven.

Three mutants were run, not the usual two, and the third is the orchestrator's: the author's `VerifyASN1`
revert and an `r`/`s` swap each kill the raw-form rows, and softening the length check from `!= 64` to
`< 64` kills the DER row with its wrong-length message. The fix guards two properties and each one died
twice independently.

### F60 — the ES256 defect had a third fixture site that WP77's owned-file list did not name

WP77 owned two files, `internal/auth/jwks.go` and `internal/auth/jwks_test.go`, and the fix had to touch a
third. `pen/2026-12-20-cmux-manager-web/proofs/f01_test.go` carries its own `ecSigner`, also minting
`ecdsa.SignASN1`, so the first gate run failed two subtests in the proofs package before the omission was
noticed. The file's charter says *"fixing F-01 can update this proof"* and WP30 moved it the same way, so
updating it was right and the ownership list is what was wrong. Filed because the general form is easy to
miss: a hacker-man proof file is a fixture site for the defect it proves, so a package that fixes an
F-01-family defect has to own the proof as well, or the gate goes red on a file the brief never named.

**Status: Closed**, by WP77 (wave 27), `5e5b3b7` — filed and fixed in the same branch: the proof file
was added to WP77's owned list before its gate ran, so the second gate run is the one that passed.
Filed without a status line in `9ab05a6` and given one here, because an entry that does not state its
state is an entry the next reader has to re-derive.

## 4 · WebSocket

### F17 — keystrokes arrive as text frames and the spec puts them on binary

§13.3's table puts keystrokes on binary frames; `web/src/components/Terminal.tsx:107` sends them as
text. A server answering only the spec's half would have a terminal the SPA cannot type into, so
`wsExecInbound` accepts both — and leaves the question of which side should change open.

> **Pointed at by** `internal/api/ws.go:521` — *"§13.3's table puts keystrokes on binary frames and
> Terminal.tsx sends them as text … so the handler accepts both and the FOLLOW-UPS records which side
> should change."*

**Status: Closed**, by WP65 (wave 23) — the spec side, which is where the entry always parked the
question. §13.3's frame-protocol table now says what the two implementations agree on: keystrokes
ride **either** frame type, the server accepts both, and the mobile read-only drop names both. The
rejected alternative is recorded in §13.3 itself: making the SPA send binary would churn a working
client to match a rule the server does not enforce, and buys nothing a server accepting both does
not. `internal/api/ws.go` needed no change — `wsExecInbound` already accepts both — but its
docblock at `:518-521` still recites the old table (*"§13.3's table puts keystrokes on binary
frames"*); now recorded as F35.

### F18 — the log line's `stream` field exists because the REST projection declares it

`wsParseLogLine`'s fallback stamps an unparseable line with the server's clock and keeps its whole
text, where the REST half leaves `ts` empty. When no prefix can be read the stream is unknown, and
`"stdout"` is the documented stand-in.

> **Pointed at by** `internal/api/ws.go:802` — *"When no prefix can be read the stream is unknown, and
> 'stdout' is the documented stand-in — the field exists because the REST projection declares it (see
> the FOLLOW-UPS note)."*

**Status: Closed by WP66 (wave 23).** The fallback no longer answers `"stdout"`: when no prefix can
be read it answers `Stream: ""` — the value the REST half's `parseLogLine` gives the same case, and
the reason chosen — and keeps the clock stamp. Of the two divergences, only `ts` still differs, and
**by design**: a stream knows when a line arrived, while a tail read knows only what the line itself
carries. Evidence: `internal/api/ws.go:815` — `return dto.LogLine{Ts: nowString(), Text: text}`, with
no `Stream` field to fill — and `TestLogLineParsersAgreeOnOneLine` in `ws_test.go`, which fails by
naming the stream when the guess returns. The api.md §13 paragraph naming both divergences is WP66's
wording applied to WP65's file by the wave-23 merge. (F39 records the one limit: e2e never reaches
the fallback, so this closure rests on go-unit alone.)

### F19 — `/ws/live`'s `hello` does not advertise `drift`

`drift`'s projection is config.go's per-session drift computation, which the wave that wrote the
handler did not own, and a resource the server cannot project is better left out of `hello` than
advertised empty. The spec's own example lists it.

> **Pointed at by** `internal/api/ws.go:1042` — *"`drift` is absent: its projection is config.go's
> per-session drift computation (api.md §4.5), which this wave does not own, and a resource the server
> cannot project is better left out of `hello` than advertised empty. The spec's own example lists it,
> so the gap is recorded in the FOLLOW-UPS."*

**Status: Closed by WP66 (wave 23).** The excuse expired with `handleSessionDrift`, and
`wsLiveResources` now carries a `drift` entry between `sessions` and `audit`, so `hello` advertises
the spec example's full list. Its `items` are the REST drift DTO per pod: `handleSessionDrift`'s
body was extracted verbatim into sessions.go's `driftReport`, which both the REST route and the
projection read. The per-pod cost is stated under **F37**, and the `id` alias the diff identity
forces under **F38**. Evidence: `internal/api/ws.go:1080` and `TestWSLiveDriftSnapshot` /
`TestWSLiveHelloAndSnapshot`, which names the missing resource when the entry is removed or
mislabelled.

### F20 — the informer generation half of an ETag makes an unrelated pod look like an update

api.md §1.5 makes the informer generation half of every projection's ETag, so adding a pod moves every
session's projection and the honest diff reports it as an update beside the add. `ws_test.go` picks
the add out of the delta set by id rather than pinning the count, because pinning the count would pin
that side effect of the ETag scheme.

> **Pointed at by** `internal/api/ws_test.go:939` — *"Pinning the count would pin that side effect of
> the ETag scheme — the FOLLOW-UPS this wave files against §13.1's 'one snapshot per resource, then
> deltas' — so the test picks the add out of the set by id."*

**Status: Recorded, not defective.** The entry names the shape the test deliberately does not pin;
no fix is owed by anyone.

### F37 — the `drift` resource's cost scales with connections × pods × secret references

The `/ws/live` `drift` entry added by WP66 re-runs §4.5's comparison for every pod on every snapshot
and every 2 s poll, per connection. `ListPods` and `GetStatefulSet` are informer-cache reads, but
`comparePodToTemplate`'s fingerprinting resolves each secret reference through a direct
`GetSecret` API read — the same read the per-session REST route makes, multiplied by how many
`/ws/live` sockets are open. At the fixture's two-pod scale the cost is invisible; a five-hundred-pod
fleet with two secret references each means up to a thousand direct API reads per connection per poll.
A future fix would fingerprint secrets once per resync or cache the fingerprint behind the drift
report.

> **Pointed at by** `internal/api/ws.go:1055` — *"The cost is stated honestly: every snapshot and
> every 2 s poll re-runs the comparison for every pod, and the comparison reads one Secret per secret
> reference — the same reads the per-session REST route makes, multiplied by connections. Acceptable
> at the fixture's scale; the FOLLOW-UPS note carries what it costs at a larger one."*

**Status: Closed**, by WP74 (wave 26). The drift comparison's one-API-read-per-secret-reference is
now served by three field-selector-scoped Secret informers in `internal/kube` — one per name the Role
grants — consulted by `GetSecret` when the name is watched and synced; any other name still answers
from the by-name GET. One drift report went from **3 by-name Secret GETs to 1** (the reference outside
the watched set), counted by `internal/api/drift_secret_reads_test.go` over wire actions rather than
asserted from the report, and `ws.go:1054-1057` now records that per-connection multiplication multiplies
informer reads, not API requests.

The entry's own prescription — *"fingerprint secrets once per resync"* — turned out to rest on a false
premise, and the correction is **F55**: the informer option was never RBAC-foreclosed. The register
recorded the Role's list/watch verbs as harmless decoration and WP32 deleted the Secrets informer
because a collection LIST carries an empty resource name; that is true of an *unscoped* LIST and false
of a *name-scoped* one, which the apiserver's request-info parser authorises as the named resource. The
branch verified it against the live cluster as well as the source: with the app's own ServiceAccount
token, a LIST with `fieldSelector=metadata.name=cmux-ssh-key` answers 200 while the unscoped LIST
answers 403 and a GET of a Secret outside the resourceNames set answers 403 — so the scoped watch is
allowed and F-11's scoping is intact. No `deploy/` edit was needed; the verbs filed as decoration are
the mechanism.

Of the designs the entry and WP74's brief laid out (an API-layer fingerprint cache, whole-`driftReport`
memoisation, a by-name fingerprint cache beside `GetSecret`), the watch beats all three because it
removes the questions they exist to answer: there is no TTL to defend, because invalidation is the watch,
and the §12.3 retention debate dissolves, because retention is bounded by the RBAC template's three names
rather than by a policy chosen in the API layer. `:reveal` answers with the key as of the last watch
event, and both surfaces read the same view, so REST and the ws projection cannot disagree about a
fingerprint.

### F38 — the `drift` projection carries an `id` key the REST DTO does not

`wsIndexByID` keys every live projection by an `id` field, and `dto.DriftResponse` spells that
identity `sessionId`. The `drift` entry supplies `id` as an alias beside `sessionId` rather than
renaming a field the REST route declares — so it is the one `wsLiveResource` whose frame is not
field-for-field the REST DTO. Consumers diffing the drift frame will see both keys and must know the
alias exists. It retires by itself the day the DTO (or api.md §4.5) spells the identity `id`.

> **Pointed at by** `internal/api/ws.go:1099` — *"wsIndexByID keys a projection by `id`, and the
> drift DTO spells it sessionId; the delta's id is the pod name either way."*

**Status: Recorded, not defective** — but load-bearing: removing the alias does not fail a
count-based test, it starves `wsIndexByID` of the drift frame's identity. Filed by WP66 alongside
the entry that forced it.

### F39 — `wsParseLogLine`'s fallback never fires under e2e

Every journey's log lines come from `e2e/fake-kube-api.mjs`, which always answers the
`<RFC3339> stdout ` prefixed form — so every line the WS log socket parses has a parseable prefix,
and F18's fallback (`nowString()`, empty stream, whole text) is exercised only by go-unit. A future
regression of either divergence — the `"stdout"` guess returning, or the clock stamp being dropped —
would pass every e2e journey untouched. The fixture cannot serve unprefixed lines without also
weakening the prefixed-path journeys it exists to grade; a go-level table test is the current cover
and may be the only cover.

> **Pointed at by** `e2e/fake-kube-api.mjs:198` — ```return records.map((r) => (stamps ?
> `${r.ts} stdout ${r.text}` : r.text));``` — the one place e2e's log bytes are shaped, and it
> always shapes the parseable kind.

**Status: Closed**, by WP70 (wave 24), on the fixture's side. `syntheticLog` brackets the stamped run
with two records carrying an empty `ts` (`seq=0` and `seq=LOG_LINES+1`), and `logRecords` now
prefixes only a record that has a stamp to prefix, so an unlabelled record is served bare under
either `timestamps` value. The entry's own hedge — *"a go-level table test is the current cover and
may be the only cover"* — is disproved rather than argued: the existing 53 e2e tests still pass with
the fixture changed, and the two parsers' fallback is now reached from Playwright too.

Those records fall out of any `sinceSeconds` window — `Date.parse('')` is NaN and an undatable line
cannot be placed in a time window — which is the **stated decision** rather than an inherited side
effect. The alternative, keeping every undatable line, would model a runtime that keeps lines it
cannot date, which nothing here has evidence for. The cost is that a leg reading with `since` grades
only the stamped run, so `05-logs` reads without one.

Two assertions keep them there: a count, and the exact text
`INFO <container>: heartbeat seq=0` / `seq=25`, spelled out in the spec rather than read from the
fixture. The second is load-bearing and was found the hard way. A `logRecords` regression to
always-prefix turns those two into `" stdout INFO …"` — still an empty `ts`, so still counted as
unlabelled, and both parsers agree about that line either way, so nothing downstream of the fixture
notices. Only the answer's own text does. The first version of the assertion used
`/^\S+ (stdout|stderr) /`, which a leading space defeats, and always-prefix survived a full e2e run
under it before the literals replaced it.

## 5 · Kube client

### F21 — a well-formed YAML document that is not a kubeconfig builds silently

`RESTConfig` fails at build time for an unparseable file, but `clientcmd` tolerates a well-formed
YAML document that merely is not a kubeconfig and hands back an empty config rather than an error.

> **Pointed at by** `internal/kube/client_test.go:194` — *"An unparseable file must fail at build time
> rather than hand back a config pointing nowhere. (A well-formed YAML document that merely is not a
> kubeconfig is tolerated by clientcmd and yields an empty config rather than an error — recorded in
> the FOLLOW-UPS.)"*

**Status: Closed — description corrected**, in WP59. The guard the package specified is in:
`RESTConfig()`'s kubeconfig branch rejects the empty `Host` after `BuildConfigFromFlags` succeeds,
with an error naming the file and not its contents. But WP59 measured the premise the entry rests
on before building on it, and the premise was wrong: `BuildConfigFromFlags` cannot produce a
hostless `rest.Config` at all — 144 inputs enumerated, zero hostless — the loader either errors or
silently substitutes the in-cluster config. So the empty-`Host` result described above cannot come
from the path the citation quotes; the guard is defense in depth for a case measurement says never
fires, and the live defect sits beside it. That half is F23. Evidence: `internal/kube/client.go`
(the kubeconfig branch of `RESTConfig`) and `internal/kube/client_test.go` (the new case beside the
unparseable-file assertion). WP63 later landed the precondition that catches F23's live half
(`validateKubeconfig`, wave 22) and corrected the guard comment the entry's own quote preserves.

### F23 — a parseable kubeconfig that is not a kubeconfig silently becomes the in-cluster config

The live half of F21, split out when WP59 verified the premise. `BuildConfigFromFlags` was measured
across 144 inputs — parseable documents that are not kubeconfigs, in the shapes the loader admits —
and returned a hostless `rest.Config` for none of them: the loader either errors outright or
silently substitutes the in-cluster config. The substitution is the half that bites:
`kube.kubeconfig: <a parseable file that is not a kubeconfig>` in a pod does not hand back a config
pointing nowhere the way F21 described — it produces whatever cluster the pod's ServiceAccount
points at, and the bad file is never named anywhere. WP59's guard cannot catch it: a substituted
in-cluster config has a host and passes the empty-`Host` check.

> **Pointed at by** `docs/work-packages/wave21-kubeconfig-validation.md:24-25` — *"clientcmd finds
> no clusters, no contexts and no authinfos, and hands back a `*rest.Config` whose `Host` is the
> empty string."* — the premise the same package ordered verified (*"Check it against the library
> and the two sibling branches … say so in the report rather than implementing a check that rejects
> a working config"*); WP59 checked, found the premise false, and the measurement reaches the
> register through the wave-21 merge, the report not being in the tree.

**Status: Closed** — in WP63, wave 22. The kubeconfig branch of `RESTConfig()` now runs
`validateKubeconfig` *before* `BuildConfigFromFlags`: the same `clientcmd.LoadFromFile` parse the
builder performs, done up front — the file must name at least one cluster and its current-context
must resolve to a context naming an existing cluster — so the substitution cannot happen silently; a
parseable non-kubeconfig is rejected naming the file and never its contents. WP63 re-verified the
premise against the client-go v0.37.1 source (`merged_client_builder.go:96-127`) and re-measured ten
shapes in both environments: the substituted host appears under a fake
`KUBERNETES_SERVICE_HOST`/`PORT` and the error path under cleared ones, with a hostless config and
nil error for none of the ten. The regression test sets the two variables to a fake value rather
than clearing them — clearing them proves only the error path — and was observed failing before the
fix, naming the substituted host. WP59's `cfg.Host == ""` guard is kept as defense in depth and its
comment now carries the measured account. Evidence: `internal/kube/client.go` (`validateKubeconfig`,
the kubeconfig branch of `RESTConfig`) and `internal/kube/client_test.go`
(`TestRESTConfigCatchesTheInClusterSubstitution`).

### F28 — `validateKubeconfig`'s clusters check cannot be the reason a file is rejected

`internal/kube/client.go:118` rejects a kubeconfig when `len(cfg.Clusters) == 0`. Softening that
predicate to a never-true form (`< 0`) changes no test outcome, and the reason is structural rather
than a gap in the test: whenever `Clusters` is empty, either `CurrentContext` is empty or
unresolvable — and the context check at `:121` fires — or the context names a cluster that is absent
from the empty map, and the check at `:125` fires. The clusters check therefore never causes a
rejection on its own; its only effect is the wording of the message (*"not a kubeconfig: no clusters
defined"* rather than *"no cluster for the current context"*).

**Status: Closed, description corrected** — in WP67, wave 23. The correction is to the **ordering**,
and it is what makes the closure legible rather than a deletion.

WP67 re-derived the three inputs the entry rests on against client-go v0.37.1 before implementing
anything, running the predicate in both the order the file has and the order the entry describes.
Two things fall out:

- **The entry's prose contradicts the entry's own citations.** It puts the clusters check at `:118`
  and the context check at `:121` — the clusters check runs *first*, not last. That is still true at
  `5e7b997`, where an unrelated comment edit (`6aa0feb`, WP64) has shifted the block to `:132`, with
  the context check at `:136` and the membership check at `:139`. The prose asserts that "the
  context check at `:121` fires" for a clusterless file; the file has never had that order, and the
  package cut from the entry repeated the inversion verbatim. See F40 below, the register's own
  half of the finding.
- **So the subsumption argument survives and the ordering argument does not.** "Clusters empty"
  implies "the context check or the membership check rejects" *in either order*: an empty `Clusters`
  map makes the current context unresolvable (the nil half) or names a cluster absent from the empty
  map (the membership half). Measured over eight shapes, no input exists that only the clusters
  predicate rejects — the entry's structural claim holds whichever way the blocks are arranged. Which
  means the fix the package file recommended (*"the predicate is reachable if it moves first"*) was
  already in place, and the move was a no-op.

What survives is therefore narrower and more useful than the entry: the predicate is **redundant as
a rejection and not as a diagnostic**. It cannot be the reason a file is rejected; it is the only
check that can *say* the file names no clusters. Delete it and every clusterless document — an empty
file, a plain YAML document, an explicit `clusters: []` — is reported as a current-context problem.
WP67 kept it, which is the option that leaves the message true.

And the reason the mutation survived wave 22 was not unreachability but the shape of the assertions
that were supposed to catch it: `TestRESTConfigNamesTheBrokenFile` and
`TestRESTConfigCatchesTheInClusterSubstitution` each assert `err != nil` and that the message names
the path, for four documents apiece, and neither asserts *which predicate spoke*. `len(cfg.Clusters)
< 0` re-run at `5e7b997` still changes no outcome in either of those two tests. The new
`TestValidateKubeconfigNamesWhichCheckRejected` is the only test in the tree that dies under it —
four of its eight rows, failing at both the `RESTConfig` door and the `validateKubeconfig` door —
and the table is built so that each of the three predicates has the one row that only it rejects,
which is F28's own rule turned around and applied to the checks already in the file.

Evidence: `internal/kube/client.go` (`validateKubeconfig`; its docblock now states the ordering and
this account, so the next reader does not move the block) and `internal/kube/client_test.go`
(`TestValidateKubeconfigNamesWhichCheckRejected`). Four mutations were run and grep-confirmed:
`== 0` → `< 0` (four rows fail), the `ctx.Cluster == ""` clause dropped (one row fails), the context
check deleted outright (the no-contexts row fails and the `""` row is accepted, after which
the suite nil-derefs on one of them), and the membership check neutered (one row fails).

**Why it matters:** it is the second consecutive wave in which a package adds a check that cannot be
the discriminator — WP59's `cfg.Host == ""` guard was proven unreachable in wave 21, and WP63
replaced its premise and then added a second unreachable check beside it. A package that is asked to
add a guard should ask which input only that guard rejects.

### F40 — a package was cut against an entry's prose and not against the lines the entry cites

`docs/work-packages/wave23-kube-redundant-check.md:12-14` describes `validateKubeconfig` as checking
*"three things in order: the current-context resolves, the named cluster exists, and
`len(cfg.Clusters) == 0`"*. The file has them in the other order — clusters, context, membership —
at `5e7b997`, and it had them in that order at `8af65c3` too. The package file is not wrong about
the three checks; it is wrong about the sequence, and the sequence was the whole of the package's
recommendation: *"The predicate is reachable if it moves first"* (`:29`) and *"it costs one moved
`if` block"* (`:40`). The `if` block was already above the context resolution. A package that opened
`internal/kube/client.go` before writing would have found the move already made and briefed the test
half alone.

> **Pointed at by** `docs/FOLLOW-UPS.md:495` — *"either `CurrentContext` is empty or unresolvable —
> and the context check at `:121` fires"* — the entry the package was cut from. Its three citations
> (`:118`, `:121`, `:125`) are accurate as of `8af65c3` and place the clusters check first; its
> prose then says the context check fires first. The entry disagrees with itself, and both halves
> were taken on faith for a wave.

**Status: Closed**, by the orchestrator on 2026-12-22 — the file did owe a fix after all, and it is
made: `wave23-kube-redundant-check.md`'s description of `validateKubeconfig` now states the order the
code has (`internal/kube/client.go:134` clusters, `:138` context, `:142` membership) instead of the
order the prose asserted, and carries the note that the package's own recommendation — *"the predicate
is reachable if it moves first"* — described a move already made. The entry's own citation drift (the
off-by-one at `5e7b997`) is not restated here, because the entry is the record of it. A process entry,
in the class of F27 (a package's greps that do not reproduce) and
F33 (an entry citing a doc that has since been corrected): no file owes a fix, and the only repair
is to the register's own habit. The hazard is specific. An entry cites `file:line`; `file:line`
drifts — this one is off by one at `5e7b997` because of an unrelated comment edit at `6aa0feb` —
while the prose around a citation does not drift and can be read as an assertion about the code's
order. *How to read an entry* governs the status label and *Adding an entry* rule 3 governs the
evidence a closure names; neither says anything about the order, and F28 shows what an ungoverned
one costs: a package whose central recommendation is a no-op. Re-open the cited lines when a package
is cut from an entry.

*(Filed by [WP67](work-packages/wave23-kube-redundant-check.md), which was allocated F40–F42 and
used one. The third-unreachable-predicate hunt the package file anticipated came up empty: the
context check and the membership check each have an input only they reject — the first is
`clusters: [{name: test}]` with no contexts at all, the second a context naming a cluster the file
does not define — and the `cfg.Host == ""` guard beside them was re-measured over six shapes
(`server` absent, null, or proxy-only, in both the cleared and the fake-pod environment) and still
never yields an empty `Host`. That guard is F21's entry, not a third finding.)*

### F55 — the register's RBAC ruling on the resourceNames rules was wrong, and it cost the Secret informer

`deploy/templates/00-rbac.yaml.tmpl` calls the list/watch verbs on the three `resourceNames`-scoped
Secret rules *"authorise nothing and are harmless decoration: a request that carries a name matches the
rule, but a collection LIST carries an empty resource name and matches none of them."* `internal/kube/
cache.go` repeats it. That ruling is why WP32 deleted the Secrets informer, why F-11's fix was scoped
rather than watched, and why F37's own prescription — *"fingerprint secrets once per resync"* — looked
like the only option, since a resync needs a watch and a watch was supposed to be unauthorisable.

It is true of an **unscoped** LIST and false of a **name-scoped** one.
`apiserver/pkg/endpoints/request/requestinfo.go` (v0.31.0, `:247-251`) sets `requestInfo.Name` from the
parsed field selector whenever `RequiresExactMatch("metadata.name")` succeeds on a nameless list/watch
request; the block sits inside the `len(Name) == 0 && Verb == "get"` branch and is **not** behind the
`AuthorizeWithSelectors` feature gate. So a LIST with `fieldSelector=metadata.name=cmux-ssh-key` is
authorised as a get of `cmux-ssh-key`, and the verbs filed as decoration authorise exactly the scoped
watch WP32 gave up on. WP74 verified it against the live `ade-sandbox` API with the app's own
ServiceAccount token: scoped LIST → 200, unscoped LIST → 403, GET `cmux-ssh-key` → 200, GET a Secret
outside the resourceNames set → 403. The namespace-wide LIST the register feared is still denied; F-11's
scoping is intact.

**Status: Closed**, by the orchestrator on 2026-12-22 — the prose fix the entry prescribes, made in the
file that recorded the ruling. Two corrections to the entry's own prescription, both found by going and
looking. (1) **`docs/rbac.md` does not exist** — the entry names it as where the general rule should go,
and there is no such file anywhere in the repo (the RBAC prose lives in the template and
`docs/deployment.md`), so the rule is stated in the template comment itself, which is the file the entry
also names as the one that recorded the wrong ruling. (2) **`internal/kube/cache.go` was already
correct** — WP74's own code comment at `:89-95` states the true rule ("the apiserver's request-info
parser lifts that selector's value into the request's resource Name, so each scoped LIST and WATCH is
authorised by the very rules that grant the GETs"), so of the two files the entry says "both still say
the informer option is unavailable", only the template did. The stale sentence and the correct one were
both in the tree for six waves and only one of them was load-bearing, which is the general shape worth
remembering: a fix that lands in code leaves the prose version of the bug behind, and the prose version
is what the next reader quotes.

The original filing follows. Filed by WP74 (wave 26) alongside the F37 closure it came from. The entry is
the register's own reasoning, not a code site, and the general rule is **a resourceNames rule is not decoration if the request can name the
resource, and a field selector naming `metadata.name` does name it.**

## 6 · Web SPA

### F25 — the spec-grading rows for `/logout` need a `noCsrf` flag the EXPECT table only offered one other write

`client.test.ts`'s EXPECT rows are graded against `api/openapi.yaml` through `hasParam`
(`web/src/api/client.test.ts:95`): each row's `idem`/`dry`/`confirm` columns assert whether the
operation *declares* `Idempotency-Key`, `dryRun` and `confirm` as parameters, and the `noCsrf` flag
(`:130`) asserts the absence of a declared `X-Cmxweb`. `POST /api/v1/logout`'s description says
cookie-authenticated callers send `X-Cmxweb: 1` — but the operation declares **no `parameters:`
block at all**, the same omission `login/local` carries. So the logout row can only be written
`noCsrf: true` (`:155`), and the table's *"The one write"* comment (`:124`), which named
`POST /login/local` as the single unmarked write, had to be rewritten to name both. The package
file says nothing about the EXPECT table; the flag and the comment fix are the code's own tripwires
talking, and the register entry is that a spec which describes CSRF in prose while declaring no
parameter for it forces the row's shape.

> **Pointed at by** `web/src/api/client.test.ts:124-130` — *"A write the spec does \*not\* mark
> with `X-Cmxweb`: `POST /login/local` …"* — the comment before the correction named one route; the
> logout row made it two.

**Status: Closed**, by WP65 (wave 23). `api/openapi.yaml` now declares the parameter on the two
operations that lacked it: `POST /api/v1/login/local` and `POST /api/v1/logout` each carry a
`parameters:` block with one `$ref` to `components.parameters.XCmxweb`, so all sixteen writes now
declare it. The `XCmxweb` component's own description now says the set is complete and names
`login/local` as the one write the server never checks — the open route that establishes the cookie
the header protects. **The forced `web/src` diff:** with the parameter declared, `client.test.ts`'s
two `noCsrf: true` rows (`:148`, `:155`) stop being satisfiable as written, and `web/src/**` is not
WP65's to edit — the diff travels in WP65's report: the flag's docblock and field go, both rows
lose `, noCsrf: true`, and the grading assertion becomes `expect(hasParam(…, 'X-Cmxweb'), …)`
`.toBe(true)`. `client.test-d.ts` needs nothing — it pins `api`'s shape, which the change does not
touch.

### F26 — the package's ownership list omits the two files its own tripwires force

*"Nothing outside the owned files changed"* (`docs/work-packages/wave22-web-logout.md:132`) — but
the package also commands an `api` method (`:124`'s Definition of done: *"`web/src/api/client.ts`
exports a `logout()`"*), and `api`'s shape is pinned in two files the **You own** list (`:68-76`)
never names: `web/src/api/client.test-d.ts`, whose
`Methods = Expect<Equals<keyof Declared, keyof typeof api>>` (`:149`) is a compile error the moment
`api` gains a member — so `Declared` must gain `logout` and the per-method assertion must line up;
and `web/src/test/harness.tsx`, whose stub route table answers any unknown URL with a 404 envelope
that throws — `client.test.ts` loops `CALLS` over every method, so `'POST /api/v1/logout'` must be
one row of it. Both edits are one line each and neither is discretionary, but the ownership map and
the tripwires disagree, and a package that says *edit only these files* while grading itself on the
files it listed breaks on its own tripwires unless the tripwire files are on the list. (The same
section's *"client.ts gets a named export"* (`:36`) also read loosely: the file's convention — one
member per row of the path catalog — and `Record<keyof typeof api, …>` make `api.logout()` the
form; a standalone named export would have failed both tripwires.)

> **Pointed at by** `docs/work-packages/wave22-web-logout.md:132` — *"two mutations confirmed applied
> and confirmed failing; nothing outside the owned files changed."*

**Status: Closed**, by the orchestrator on 2026-12-22 — the two files are now on WP62's **You own**
list, with the line each one forces. Both premises re-checked rather than inherited: the package names
neither file anywhere (`grep -n 'client\.test-d\.ts\|test/harness\.tsx'` over the brief returns zero
hits), and both tripwires are where the entry says — `client.test-d.ts:149` and `harness.tsx:78`. The
general rule the entry was reaching for, stated now that it is fixed: **a** You own **list that omits a
file the package's own gate compiles against is a list that grades itself on a subset** — the fix is to
put the tripwire on the list, never to relax the tripwire. This is the fourth register entry whose whole
content is a defect in a work-package file rather than in code (with F27, F40 and F55), and the shape
repeats in all four: the brief asserts a premise, the gate disagrees, and the entry that records the
disagreement is the only artefact that survives with the truth in it.

Found by WP62, wave 22. The edit is made; the entry is the standing claim that a
package's ownership list must cover the files its own verification pins.

### F27 — two of the premise table's greps do not reproduce

The package cut against `35d5b7f` and vouches that *"Every location above was opened against
`35d5b7f`"* (`:119`). Two of the four rows in its premise table do not hold there. `:19` claims
`grep -rn 'logout\|signOut\|sign-out' web/src --include='*.ts*'` is **zero hits**; it returns two —
`web/src/App.test.tsx:7` (*"a 500 on `/api/v1/me` is an error, not a sign-out"*) and `:103` (the
test name `'a 401 on the identity read is a sign-out…'`) — both the English phrase "sign-out" in a
B1 comment and test name, never an implementation. `:22` claims
`grep -n 'export function' web/src/App.tsx` yields `App:51`, `loadOrWait:171`, `Sidebar:178`,
`Topbar:215`, `Tabbar:250`; the four latter are module-private — the grep returns exactly one line,
`App:51`. Both conclusions survive: there is no client function, no logout test, and the component
inventory was right to the line. But the table claims the greps produce those outputs, and the
commands disagree with the claims — the same shape this register already documents twice: a count
nobody re-measures decays into a claim (the Counts section below), and here a claim that was wrong
on the day it was written.

> **Pointed at by** `docs/work-packages/wave22-web-logout.md:19` — *"**zero hits.** No client
> function, no component, no test."* — and `:22` — *"`App:51`, `loadOrWait:171`, `Sidebar:178`,
> `Topbar:215`, `Tabbar:250`."*

**Status: Closed**, by the orchestrator on 2026-12-22; both premise-table rows in
`wave22-web-logout.md` are corrected in place — the logout grep now reports its two real hits and the
`export function` grep reports the one line it actually returns. The entry's *conclusion* has since been
overtaken as well, which the original did not predict: the grep returns **29** hits on today's tree, not
two, because a logout was implemented since (`web/src/App.tsx:198 async function signOut()`, calling
`api.logout()`), so "no client function, no component, no test" is now false as well as mis-measured.
That is the same lesson as F40 in a second costume — a vouched-for grep is a snapshot, and the tree
moves under it. Found by WP62, wave 22, by re-running both greps against `35d5b7f`.

### F49 — `LogRow` renders no `stream`, so F18's stream half is unobservable at e2e

`web/src/components/LogRow.tsx` renders `ts`, a level glyph derived from the text, and `text`.
Nothing reads `LogLine.stream`. Playwright therefore cannot observe the field, and F18's `stream`
half stays covered by `TestLogLineParsersAgreeOnOneLine` alone however rich the fixture gets. F39's
closure moved the `text` and `ts` halves and this is the residue: a one-line diff in `LogRow` would
expose it, but `web/src/**` was unowned in wave 24, so WP70 reported the diff rather than making it.

**Status: Closed**, by WP72 (wave 25). `web/src/components/LogRow.tsx` now carries the field on the
row as `data-stream={line.stream}`. The attribute was chosen over the two alternatives the package put
forward: a visible `stdout`/`stderr` label would be a fourth grid column in a row `design.md:299`
specifies as three, costing `web/src/styles/components.css` and an amendment to the design's own row
spec; and folding `stream` into the `logLevelOf` glyph would make the left rule mean severity *and*
provenance at once, which is a change to the level scale rather than F49's fix. The attribute sits
where the level's hook already sits — `lv-*` for the rule's colour, `data-k` on the stacked tables'
cells — so the DOM carries the fact the design does not paint, and `[data-stream="stderr"]` can paint
it later with no markup change.

The entry's own hedge — *"a one-line diff in `LogRow` would expose it, but `web/src/**` was unowned in
wave 24"* — is the whole closure: the diff is that line. `readRows` in `05-logs.spec.ts` reads the
attribute and the F18 attestation asserts it on both arms, so F18's stream half is no longer
go-unit-only. **Correction carried from WP70's report:** it says the file's `stream` grep *"hits only
three prose lines"*; against `d237cb1` the count is **two** (lines 2 and 4, both prose about the two
transports) — the same shape as the stale-grep entries above, a count nobody re-measured.

### F50 — `web/src/api/types.ts:352` types `stream: 'stdout' | 'stderr'`, admitting no empty value

The server answers `stream: ""` for a line the prefix cut cannot read (`internal/api/dto/dto.go:280-284`
declare the field with no `omitempty`), so the declared union is one value narrower than the wire.
Latent for the same reason F49 went unnoticed: nothing reads the field. It becomes live the moment
F49's rendering lands, and `'stdout' | 'stderr' | ''` is what the DTO actually answers.

**Status: Closed**, by WP72 (wave 25), with F49 — the two fixed together or not at all, as the
register's own framing required. `LogLine.stream` is now `'stdout' | 'stderr' | ''`, which is what
`dto.LogLine` answers when the prefix cut cannot read the line. The widening was checked against every
consumer: `grep -rn 'LogLine' web/src` finds `LogRow.tsx`, `types.ts`, `pages/Logs.tsx` and
`LogRow.test.tsx`, and `grep -rn '\.stream\b' web/src` finds no read but the new one — no exhaustive
`switch` and no `Record<LogLine['stream'], …>` anywhere, so nothing breaks. `make typecheck` exits 0.
The empty value is not merely legal in the type: `LogRow` renders it verbatim, `LogRow.test.tsx`
asserts `getAttribute('data-stream')` is `''` and not `null` and not `"stdout"`, and the e2e leg
asserts the unlabelled record answers `''` on both arms — the value that stopped being a guess when
WP66 pointed `wsParseLogLine`'s fallback at the REST half's answer.

### F53 — `e2e/**` is outside the type-check gate; Playwright strips types without checking them

`web/tsconfig.json:20` is the repository's only `tsconfig` — `"include": ["src", "vite.config.ts"]` —
and it is the only thing `Makefile:258`'s `typecheck` target runs (`cd web && npm run typecheck`, a
script that is itself `tsc --noEmit`, `web/package.json:14`). Nothing type-checks `e2e/`: there is no
`e2e/tsconfig.json`, `@types/node` is not installed in `web/node_modules`, and no file under `e2e/` so
much as names `tsc`. Playwright transpiles the journeys and drops their types on the floor, so a type
error in a spec is found only if the assertion happens to reach it at run time — and never if the code
path is cold.

Found by WP72 (wave 25) in the act of extending `readRows`: `stream: row.getAttribute('data-stream')` —
a `Promise<string>` assigned to a field declared `string | null` — passed `make typecheck`, passed the
commit, and surfaced only as `Expected: "" / Received: Promise {}` in the first `make e2e` run after
it. `npx tsc --noEmit` aimed at a spec does not substitute: it reports `Cannot find module
'node:crypto'` and `Cannot find name 'process'` for every `e2e/lib/**` file, which is noise large
enough to bury the one error being looked for. The repo's other self-auditing targets (`sha-check`,
`dist-check`, `doc-copies-check`) each grade an artefact; the type of `e2e/**` is the artefact none of
them grades.

> **Pointed at by** `web/tsconfig.json:20` — `"include": ["src", "vite.config.ts"]` — and
> `Makefile:257`, whose own header names the blind spot: *"## typecheck: tsc --noEmit over web/src and
> vite.config.ts"*.

**Status: Closed**, by WP76 (wave 26). The entry offered two shapes and WP76 took the first: a new
`e2e/tsconfig.json` rather than a wider `include` in `web/tsconfig.json`, wired into `make typecheck` —
which `ci.yml:159` already runs, so CI gained the check with no workflow edit. The new config matches
`web`'s on every strictness flag (`strict`, `noUnusedLocals`, `noUnusedParameters`,
`noFallthroughCasesInSwitch`, `isolatedModules`, `verbatimModuleSyntax`) and differs only where the spec
tree demands: `lib: ["ES2022"]` with no DOM lib and no `jsx`, because the specs run under node and render
nothing, and `types: ["node"]` stated rather than implied. An `e2e` config that set
`noUnusedLocals: false` would have closed this entry by deleting the question, and the brief foreclosed
it; the four errors below are `noUnusedLocals` errors and they are why.

The risk of widening a gate is what it newly grades, so it was measured before briefing and confirmed
after: **46 errors across `e2e/**`**, 42 of them the missing `@types/node` (`process`, `Buffer`,
`__dirname`, `node:fs`/`crypto`/`os`/`path`) and **four real** — three unused locals and one unused type
alias, in `01-login`, `04-machine-detail`, `08-secrets` and `10-settings`. Four deletions is the whole
cost, and the suite still reports 53 tests across 15 legs, so none of the four was used through a path
the compiler could not see. `@types/node` is pinned `^22.20.8` — the lowest Node the repo grades against
(CI's `node-version: 22`), not the latest, so the types do not describe globals Node 22 lacks.

The gate was proven on the case that found it: re-introducing the missing `await` at
`05-logs.spec.ts:103` fails `make typecheck` with `TS2322 … Type 'Promise<string | null>' is not
assignable to type 'string'`. The orchestrator's own mutation broke the **web** half instead, which is
what tests the recipe's `;`→`&&` fix — a failing web check behind a passing e2e check used to exit 0.
Two files outside the package's ownership moved with it (`docs/deployment.md`, `README.md`, one line each
describing the target being changed) and `docs/licenses/web-dependencies.txt` was regenerated because
`licenses-check` correctly went stale on the new dependency. The entry's own file list is now the second
tsconfig the repo has; the residue is **F57**.

### F65 — the e2e trace keeps a secret in every artefact the harness writes for a failing run

WP81 closed F61's secret half and found the surface was bigger than the three options it was given.
The brief asked for one of: `trace: 'off'` for the `chromium-oidc` project, dropping the redundant
password `.fill()`, or both. It measured each. Dropping the fill alone leaves the credential in the
trace through a second carrier — the `page.request.post` call params — and the object form
`{ mode: 'retain-on-failure', snapshots: false }` kills the snapshotter and the HAR tracer but not
those params, because `Tracing.onBeforeCall` writes action entries that no key in the object form
gates. The orchestrator reproduced this independently rather than taking it: the same forced-red OIDC
run, once with the project's trace `'off'` and once with `'retain-on-failure'`, gives **0 occurrences
across 0 trace.zips** and **12 occurrences across 4 trace.zips** (3 per zip) with everything else on
that branch identical. One copy is the same leak as nine, so the setting that closes every surface at
once is the string.

**Status: Recorded**, by WP81 (wave 29), `ea065f1`; the fix is shipped and what is left is the two
things the fix cannot itself fix. (i) `trace: 'off'` is now load-bearing and *quietly* revertible — if
anyone re-scopes that project back to the object form "to get a trace back", the leak returns at one
copy per API call that carries a secret, and no gate notices, because the count of a project's trace
files is not asserted anywhere. The durable version is the same one F57 asks for on the README: derive
the artifact's shape from the config instead of trusting it. (ii) The trace.zip entry split is
page-context vs APIRequestContext — `0-trace.trace` is the API context, `1-trace.trace` the page — and
nothing documents which is which, which is why a pre-fix table showed two `.trace` files with different
hit counts and read like a double-count.

Two more from the same measurement, both about gates rather than the fix. The `--list` invocation the
brief specified, `npx playwright test --list` from the repo root, reports **`Total: 0 tests`**, and
with `--config ./e2e/playwright.config.ts` added it fails with *"Playwright Test did not expect
test.describe() to be called here"* because the root `node_modules` and the `web/` copy of
`@playwright/test` both load. The working form is the Makefile's — `cd web && npx playwright test
--config ../e2e/playwright.config.ts --list` — and any future package that writes the bare root-level
gate will red-herring itself on a fresh worktree until someone finds this. And a fresh worktree needs
`cd web && npm ci` before `make e2e` will run at all: the tracked `e2e/node_modules` is a symlink to
`../web/node_modules`, which is gitignored, so it dangles in every new worktree.

### F64 — the e2e OIDC leg cannot tell `preferred_username` from `sub`, so it grades "non-empty" and nothing more

The fixture user is `cmxweb-e2e`, and for that user `preferred_username` and `sub` carry the **same
string** (`realFreeIDPToken`'s payload: `"preferred_username":"cmxweb-e2e","sub":"cmxweb-e2e"`). The
leg asserts `me.username === USERNAME` — so an implementation that ignored both `preferred_username`
and `email` and returned `c.Subject` would have produced `58 passed` on the same suite, and the
precedence the whole of F63 turned on would be invisible to it. The mirror case is the same size:
freeidp sends no `email` for this user at all, so an `email`-first implementation is equally invisible
to the e2e run. The live leg proved the key stopped being absent; only `TestOIDCRPUsernamePrecedence`'s
rows can say *which claim* produced it.

**Status: Open**, filed by WP80 (wave 29) while closing F63. The gap is e2e-owned and closing it needs
a second issuer-side fixture user whose `preferred_username` differs from its `sub` and which carries
an `email` — one account would let the leg distinguish all three legs of the chain instead of
collapsing them. Nothing in it is a regression: WP78 wrote the leg against a bug it had predicted, not
against a precedence, and it says so in its own report.

### F61 — a real Chromium cannot complete a sign-in through this issuer: the deferred form-action check aborts the cross-origin final commit

WP78's leg had to stop driving the login by clicking. `POST /signin` leaves and answers 303 — the
server side is complete and the session cookie rotates — but the request that would commit the app's
`/login/callback` response as the document is aborted with `net::ERR_ABORTED` after 1–3 ms and the
violation fires: *"Sending form data to '…/signin' violates … form-action 'self'. The request has
been blocked."*

WP78 bisected it on a byte-faithful node mirror of freeidp's own `/signin` document and a real
410-character `auth_request`, varying only the final 302's `Location`:

| final 302 `Location` | result |
|---|---|
| `/callback` (relative, same origin) | commits |
| `https://10.42.2.73/callback` (absolute, same origin) | commits |
| `https://127.0.0.1/callback` (absolute, **cross origin**) | abort + violation |

So the trigger is the **origin flip of the final commit**: the compliance check re-anchors `'self'`
to the origin of the document that is being committed, and the app is not the issuer's origin. It is
shape-driven rather than Go-specific — the mirror is not Go — and **curl never hits it**, which is
exactly why the hand-driven curl proof of the chain held for two sessions while every browser walk
died. The spec drives the issuer hop through the context's `APIRequestContext` (verified to share
the page's cookie jar in both directions) and commits the app's callback response as the document
exactly once, because `state` is single-use. That shape must not be "simplified" back to a click.

Two smaller things from the same package ride here rather than getting their own numbers. The leg is
`16-oidc-login`, not the `11-` its brief proposed — the brief said to confirm the numbering and did
not expect the set to have grown to fifteen since. And the failed-run `trace.zip` embeds the filled
password field: `test-results/` is gitignored, but anyone who uploads traces for a failing oidc run
uploads the contents of a 0600 file, which project rule 6 would rather were named and not shipped.

**Status: Open**, filed by WP78 (wave 28) in its report. The entry is the artefact — the harness
already works around it — and the open question it leaves is which CSP is the quoting source (the
issuer's own `form-action` versus any future app-side one), which WP78 isolated as not separable
from the origin-flip finding and deferred. **The trace-secret half of it is Closed**, by WP81
(wave 29), `ea065f1`, and is now tracked as its own entry — see
[F65](#f65--the-e2e-trace-keeps-a-secret-in-every-artefact-the-harness-writes-for-a-failing-run)
for what the fix measured; this entry stays Open because the CSP quoting source is still not
answered and the harness workaround is still the only thing making a browser walk possible.

### F57 — `e2e/README.md:51` advertises a run count three suites out of date

The e2e README's own header line still says *"38 tests, 12.0s warm / ~24s cold"*. The suite is **53
tests across 15 legs** — the count WP76 re-measured while closing F53, on the tree that added the second
tsconfig and deleted four unused locals without changing a single assertion. The README is the file a
reader trusts for what the suite covers, and it has been wrong since the suite grew past 38; it is the
e2e directory's instance of the defect class F40 names for the register itself, a count nobody
re-measures.

**Status: Closed**, by the orchestrator on 2026-12-22 — and the closure is itself the entry's
point. **The count had already been fixed and the register never learned**: `e076efc` (WP78, wave 27,
the e2e OIDC leg) changed that header line from `38 tests,` to `58 tests across 16 legs` as part of a
package whose register number was F61, and no entry was updated, because the fix rode along in a diff
nobody was reading for it. That is F40's class exactly — a fact corrected in a file and left stale in
the register — and it is why this session re-derives counts instead of carrying them. The remaining
half of the line was the timing pair `12.0s warm / ~24s cold`, a 38-test-era number that WP78's edit
left behind; it is now `~31s once bin/cmxweb is built`, measured at 30.4s and 32.3s on two runs this
week. The durable fix the entry asks for — derive the count from `--list` rather than typing it — is
the right one and is not done here: a duration is not derivable from any artefact, so the line now
carries the derivable count and a measured duration labelled as measured, which is the most an
unverifiable number can honestly be written as. Filed by WP76 (wave 26). WP76 owned `e2e/**` and could
have fixed it, and did not:
F53's closure is a tsconfig and four deletions, and folding an unrelated stale number into it would have
made the number unfindable in the diff. The fix is one line, and the durable fix is the same one F40
asks for — every count in a doc should be derivable from the artefact it describes, so that
`e2e/README.md`'s test count can be regenerated from `npx playwright test --list` rather than typed.

## 7 · The docs/rendered-artefact pair

The first three entries below are wave 22's own findings, recorded under the wave-22 package's
pre-allocated numbers; wave 23 appended F43–F45 (WP68) under the numbers its own package
pre-allocated; wave 24 closed F44 and F45 (WP69), the two directions the gate then grew. They are
grouped here rather than slotted into sections 1–5 because they are all about the seam between
the prose and the artefact the prose describes — the pair F1, F2 and F8 were found in.

### F78 — `make lint` runs exactly one script's test suite, so a green lint says nothing about the other shell scripts

**Status: Closed**, filed by the reviewer of WP94's branch (2026-12-23) while reviewing the F77 fix —
found while reviewing a diff, which is where the register's entries keep coming from lately. Closed
by WP98 at `f1da44b`, merged `67fbb35`.

Closed on: the sibling `shell-test:` target the fix shape allowed — joined to the `lint:` umbrella
and the `.PHONY` list the way `scripts-test:` is in both — running the new
`scripts/test_kaniko_build.sh`: `bash -n` over every `scripts/*.sh`, plus the stub-kubectl harness
the shape named. Empty and whitespace-only `NODE` → exit 1 with the `FAIL:` line on stderr;
derived and explicit `NODE` → exit 0 with `nodeName: <node>` in the manifest the stub teed off its
stdin. The stub scans all its arguments (the real invocations lead with `-n ade-sandbox`, so `$1`
is `-n`) and self-tests both that and the stdin tee, so the suite cannot pass the way the earlier
`$1`-only stub passed every guard case by coincidence. Mutation-verified in both directions: the
guard removed from a copy of the script → the two guard cases fail (exit 0, no FAIL line); the
historical `$1`-only stub restored → the guard cases pass *by coincidence again* and the
derived-NODE case plus the three stub self-tests fail. `make -s lint` exit 0, its output showing
the suite's 10 `ok` lines alongside the gen-licenses suite.

`Makefile:265`'s `scripts-test:` is one line: `python3 scripts/test_gen_licenses.py`. It is the
test suite for `scripts/gen-licenses.py` alone — WP92 added it as F70's residue (b), and its
docblock says so — and it is the only script in `scripts/` with any automated coverage. Nothing in
`make lint` executes or even parses `scripts/kaniko-build.sh`, `scripts/render-manifests.py`,
`scripts/check-openapi.py`, `scripts/check-dashboards.py`, `scripts/palette-check.sh` or
`scripts/palette-search.mjs`; those six are graded only by whatever a package happens to run by
hand.

The consequence is concrete rather than theoretical: the F77 fix added a guard to
`kaniko-build.sh`, and the only evidence that guard works is a manual mutation test an agent ran
and reported. `make -s lint` exiting 0 on that branch carries no information about the change it
is gating — which is the exact doctrine this repo already applies to `licenses-check` and
`coverage-check` (*"a check nobody fails is a check nobody runs"*) and applies to its own scripts
only for one of seven.

**Fix shape.** Extend `scripts-test:` — or add a sibling `shell-test:` joined to the `lint:`
umbrella the way `scripts-test:` is — with cases that run `kaniko-build.sh` against a stub
`kubectl` on `PATH` and assert, per case: empty `NODE` → exit 1 and the `FAIL:` line on stderr;
`NODE` set to a node name → exit 0 and a rendered `nodeName: <node>` line in the submitted
manifest. The stub-kubectl harness is the work, not the assertions; it is also reusable for the
other five scripts, which is why this is a package and not a two-line edit.

### F79 — `push-local` still gives no diagnostics for a *wrong* node, which is the symptom F77's title names

**Status: Closed**, filed by the reviewer of WP94's branch (2026-12-23). Deliberately not folded
into the fix it came from: verifying it needs a *failing* `kubectl wait`, which cannot be staged
without a real 15-minute build, and an unverified line does not belong in a branch that has just
been reviewed. Closed by WP98 at `f1da44b`, merged `67fbb35` — the next Makefile package, as the
entry asked it to ride with.

Closed on: the prescribed block is in `push-local`, braces and all (`|| { …; exit 1; }`, since
`set -eu` would otherwise exit on the bare failing `wait`), and `make -n push-local` renders it.
Verified without a real build — a stub `kubectl` on `PATH` that exits 1 for `wait` and prints
known lines for `get events`, with `apply` swallowed so `kaniko-job` never touches the cluster:
`make push-local` against it prints the `FailedAttachVolume` lines (including a planted
marker line) and dies through the recipe at `Makefile` `Error 1`, exit 1 instead of 900 seconds
of silence. The stub's `wait`/`get events` behavior is also covered by the `shell-test:` suite's
self-test cases, so the F79 diagnostic path stays graded.

F77's fix cures the **empty**-derivation case in about a second. A *wrong non-empty* node — an
operator passing `NODE=um760-1` today, or a future `$(shell)` that resolves to a node the PVC is
not attached to — still produces exactly the original symptom: `kubectl wait` times out after 900s,
the pod sits in `ContainerCreating`, and there is no build log and no event in the output, because
`Makefile:168`'s `kubectl wait` prints nothing on failure and the target never asks for events. The
`FailedAttachVolume` event that names the cause is on the pod and unreachable from the recipe.

**Fix shape.** In `push-local`, make the wait non-fatal and print events before exiting:

```make
kubectl -n ade-sandbox wait --for=condition=complete "job/$(KANIKO_JOB)" --timeout=900s \
    || { kubectl -n ade-sandbox get events --sort-by=.lastTimestamp | tail -20; exit 1; }; \
```

The `|| { …; exit 1; }` is required because the recipe runs under `set -eu`, so a bare `;` after a
failing `wait` exits before anything else runs. Scope note: this is a diagnostics improvement to a
target that already fails loudly, not a correctness fix, which is why it is filed rather than
absorbed — and why it should ride with the next `Makefile` package rather than justify one alone.

### F77 — `make push-local` pins the kaniko pod to a node the context PVC has left, and the only symptom is a 900-second timeout with no build log

**Status: Closed**, fixed by WP94 at `2a29b20`, merged `7749d97`. Filed by the orchestrator (wave
38) while cutting v0.1.6, and at filing time shipped *around* rather than fixed — the release was
built with an explicit `NODE=k8s-ctrl` override, and that override stayed necessary until WP94
landed. Deliberately not filed until the build had succeeded, because an entry filed on the
strength of a failure can be wrong about the failure, and this one had been wrong once already.

Closed on: `make -s lint` exit 0 on the merged tree (4 tests, 25.9 s) and on the branch (27.7 s);
`bash -n scripts/kaniko-build.sh` clean; the guard verified in both states — `NODE="   "` exits 1
with the FAIL line, `NODE="k8s-ctrl"` exits 0. The branch diff is exactly `Makefile` and
`scripts/kaniko-build.sh`, which is precisely the pair of live sites the census table below names,
so this is not the half-fix the entry warned about. Two of the reviewer's three findings were
defects in the *fix* rather than in the finding: an unquoted `@NODE=$(NODE)` that word-splits under
`SHELL := /bin/bash`, and a `2>/dev/null` that bought nothing since make's `$(shell)` captures
stdout only, while hiding a real kubectl error behind a generic empty-value failure.

`Makefile:64` is

```
NODE        ?= um760-1   # cmux-dev-0's node; the context PVC is ReadWriteOnce and only attached there
```

and `scripts/kaniko-build.sh:41` repeats it as `NODE="${NODE:-um760-1}"`, so fixing the Makefile
alone leaves the script's copy standing, and a package that owns only the Makefile would ship a
half-fix. `scripts/kaniko-build.sh:90` puts the value on the pod as `nodeName: ${NODE}`, and
`:128`/`:130` mount the same claim twice (`src` at `/workspace/src` readOnly, `cache` at `/cache`
subPath `kaniko-cache`) off `workspace-cmux-dev-0`.

**The census, re-derived — three counts, all three wrong in a different direction.** This entry
first said the value existed *twice*. The reviewer of the fix counted *four*. `grep -rn um760-1`
over the tree, excluding this entry's own quotation of the line, returns **six files / nine
occurrences** — and the three counts differ because each was scoped to what its author thought the
finding covered. Only two of the nine are the live value; the rest are quotes, records, and a
fixture, and conflating them is how a count decays into a claim:

| Site | What it is | Owed a change? |
|---|---|---|
| `Makefile:64` | **live** — the value make passes to the script | yes — fixed by WP94 |
| `scripts/kaniko-build.sh:41` | **live** — the script's own default | yes — fixed by WP94 |
| `docs/deployment.md:1437` | a fenced excerpt of `kaniko-build.sh`'s header | yes, and it goes stale the moment WP94 merges. `doc-copies-check` grades `deploy/plain-yaml/**` → docs and nothing else, so a script→doc excerpt is invisible to the gate and lint stays green over it |
| `deploy/kaniko-job.yaml:41` (+ its comment at `:18`) | a WP25-era manifest named `cmxweb-kaniko-v0.1.0`, not referenced by kustomize | yes — an annotation pointing at the derivation is enough; the file is a rendered artefact of a superseded tag |
| `docs/deploy-log.md:35` | historical record: "built by … `nodeName: um760-1`" for the v0.1.0 build | **no** — correct as written, and editing a record to match a later fix is how a log stops being a log |
| `docs/deployment.md:1788` | historical prose ("`cmux-dev-0` was on `um760-1`, `orca-dev-0` on `k8s-ctrl`") | **no** — same reason |
| `e2e/fixtures/kube.json:114`, `:177` | two fixture pods' `nodeName` | not this value at all — a fixture string the UI displays. Changing it is an e2e-scope edit and belongs to whichever package owns `e2e/fixtures/` |

So the fix WP94 shipped covers the two sites that matter, and the two doc/manifest copies are
deliberately left to the next package that touches those files rather than folded into a
Makefile-and-script diff — the same reasoning this entry applied to F76's docblock.

That PVC is `ReadWriteOnce` (measured: `kubectl -n ade-sandbox get pvc workspace-cmux-dev-0 -o
jsonpath='{.spec.accessModes}'` → `["ReadWriteOnce"]`) and `cmux-dev-0` now runs on `k8s-ctrl`
(`kubectl -n ade-sandbox get pod cmux-dev-0 -o jsonpath='{.spec.nodeName}'`). A pod pinned to
`um760-1` therefore cannot attach it, and the failure shape is the finding's real cost:

```
job.batch/cmxweb-kaniko-v0.1.6 created
waiting for job/cmxweb-kaniko-v0.1.6 ...
error: timed out waiting for the condition on jobs/cmxweb-kaniko-v0.1.6
make: *** [Makefile:166: push-local] Error 1
```

The job never starts a container, so there is no build log to read, and `Makefile:166` names the
`kubectl wait` invocation rather than the node — nothing in that output says "wrong node". The
answer lives in the pod's own events (`FailedAttachVolume … Volume is already used by pod(s)
cmux-dev-0`), which `make` never prints and the target never asks for. Every future release from
this workspace inherits the same 15-minute dead end.

**The fix is to derive the node, not to correct the name.** `NODE ?= k8s-ctrl` is right today and
wrong the next time the StatefulSet reschedules, and the target has no way to notice. The shape
that tracks the actual constraint is
`NODE ?= $(shell kubectl -n ade-sandbox get pod cmux-dev-0 -o jsonpath='{.spec.nodeName}')`. Two
notes for whoever takes it. The pod-derived form is the one reachable from this namespace's
ServiceAccount — `kubectl get pv` returns `Forbidden` for `system:serviceaccount:ade-sandbox:cmux-dev`,
so the PVC → PV → `nodeAffinity` route needs a permission this SA does not have, while `get pod`
does. And an empty `$(shell …)` must fail loud rather than render `nodeName: ""`, which is valid
YAML meaning "schedule anywhere" and would reintroduce the same silent failure in a new form.

**What my own command added to the confusion.** The first run was launched as
`make … > /tmp/v016-push.log 2>&1; echo "EXIT=$?"; tail -20 /tmp/v016-push.log`, so the exit code
handed back was `tail`'s, not make's — the reported result was 0 on a run that had exited 2.
[`work-packages/README.md`](work-packages/README.md) non-negotiable 10 names this exact pattern
(*"`cmd; echo EXIT=$?` and `cmd | tail` both hide failures"*) and it was reproduced on the release
path anyway. Re-running as a bare `make … > log 2>&1` is what surfaced the real error. The rule is
not weakened by being written down; it has to be followed.

### F74 — `Drawer` renders its scrim as a *sibling* of the panel, and `.dialog-scrim` (z-index 50) stacks over `.drawer` (z-index 41), so the sheet's own Close button takes no clicks

Filed by WP90 (wave 35) from the e2e suite's own first run of a new leg; merged `031d715` from PR #10.

`Drawer.tsx:41-42` renders `<div className="dialog-scrim" …>` and `<div className="drawer" …>` as
siblings of a fragment. `ConfirmDialog.tsx:58-59` does it right: `.dialog` is *nested inside* the scrim,
so the panel rides above it. In the drawer, `app.css:340` puts `.drawer` at `z-index: 41` and `app.css:349`
puts `.dialog-scrim` at `z-index: 50` — the sheet renders **under its own scrim**, which is
`position: fixed; inset: 0`. Every control inside the drawer is therefore dead to the pointer, including
the ✕ Close button, and the failure is quiet in a browser because the scrim's `onClick={onClose}` is the
same handler the ✕ calls: click the ✕, the sheet closes, everyone believes the ✕ works. The only in-tree
consumer today (`Audit.tsx:118`, WP45) wraps `EntryDetail`, which is pure presentation — nothing but the
Close button ever needed a click, so two waves of legless drawer shipped it.

**Status: Closed**, by WP91 (wave 36), `0e75662`, PR #11, merged `48c28e2`. The fix is the one-class
change the entry prescribed: `Drawer.tsx:43` now renders `className="scrim"` (z-index 40, one below
`.drawer`'s 41) instead of borrowing ConfirmDialog's `.dialog-scrim` (z-index 50), and `app.css` needed no
change at all — the 40/41 pairing it already shipped was the correct shape and simply had no user. The
brief's other option, collapsing the two classes into one with a modifier, was argued against and rejected:
`.dialog-scrim` carries `display: grid; place-items: center` *because* ConfirmDialog makes it the panel's
parent, so collapsing either strips that centring into a modifier or makes the drawer's scrim carry
centring it has no use for. The deferred ✕-button assertion at `e2e/journeys/09-audit.spec.ts:181` is
restored, and the leg now asserts all three documented close paths — ✕, scrim click, and Escape, the last
of them implemented at `Drawer.tsx:26-31` and asserted nowhere before this.

Verified by two mutants, not one. WP91's own: `.scrim` z-index 40 → 42, reproducing F74 from the CSS side,
which hung the ✕ click at 60s and left the suite at `1 failed / 60 passed` — the identical signature to the
original filing's failure text. The orchestrator's, deliberately different: strip the `onClick` off the
scrim, which tests the *other* half of the pairing (the scrim as a live close path, not the stacking order)
and killed exactly one of 294 vitest tests — `Drawer.test.tsx › the scrim sits beside the panel, not over
it — and still closes the sheet`, `expected "vi.fn()" to be called 1 times, but got 0 times`. The new
vitest test is what makes that second mutant observable, and it is not decoration: each of its four
clauses dies on a distinct regression (class reverted, panel nested inside the scrim, scrim made passive).
`e2e/COVERAGE.md` regenerated byte-identical — a class rename moves no matrix row — and `web/dist` shipped
in the same commit, which the brief's ownership list had omitted while CI's `web` job grades it by diff;
that job passes on PR #11, which is the independent check that the committed bundle matches a fresh build.

Two secondary findings came out of the same run and are recorded here rather than given their own numbers.
`e2e/journeys/09-audit.spec.ts:72-73` carries a header comment — *"EntryRow emits a second `<tr>` only when
a row is expanded, which it is not at mount"* — that the drawer refactor at `Audit.tsx:177-179` (*"No
expansion row any more: the detail lives in the page-level `<Drawer>`"*) made stale; the new leg is what
disproved it. And the lint environment on this host: `GOROOT=/opt/go` is exported in the shell profile and
mismatches the `GOTOOLCHAIN=auto` go1.27.0 toolchain, so `make -s lint`'s `licenses-check` fails for
anyone running it in a plain shell — F66's documented quirk, still live, and the fix belongs to the host
profile rather than the tree.

### F73 — `release.yml`'s push half carried F69's defect unaddressed, and the probe that closed it unmasked a second one

Filed by WP88 (wave 34) against base `928a643`; it is the residue F69 named as (a), plus the two defects
the branch found on the way. Merged as `cda75ff` (PR #7, branch tip `19fd7b2`).

F69 closed `ci.yml`'s unreachable-registry push in `d89e314` → merged `a36cbd5` and named three
residues. (a) was `release.yml`'s **identical** `push: true`, on the same `IMAGE_REPO`, from the same
`ubuntu-latest` runner. It carried the defect unaddressed, and the release path's history proves it never
worked: every `release.yml` run the repo has is `completed/failure`, and `50981400301`
(`v0.0.5-wp84apiprobe`) shows `✗ build and push` with `regenerate the license audit`, `package the
audit` and `create the GitHub Release and attach the audit` all `-`.

The probe is not a straight port, and the position it took is **a release may go green without
publishing**. In `ci.yml` the push is the job's last act; in `release.yml` it is the first of three, so a
hard failure suppresses the audit and the Release object too — the exact zero-releases state F69(c) was
backfilling. The tag exists either way, and the charged failure class was never *green* but *undisclosed*
green. The skip is therefore named three times: the step name, the job summary, and the Release body —
the third being one `ci.yml` does not make. A build failure still goes red; the probe gates the push, not
the tree.

**Two defects it turned up.** `ci.yml:402` writes `value=${reachable}` while `:406` and `:423` read
`steps.registry.outputs.reachable` — a name nothing writes, copied from the `short_sha` step at
`:336-337`. On a down registry the bug is invisible by accident (`"" != 'yes'` opens the skip step, `"" ==
'yes'` closes the push); on an up registry the push is skipped and the job prints "push skipped (registry
unreachable)" over a registry that answered. F69 could not see it because F69 verified the probe by running
the script standalone, which reads back whatever the writer wrote and so puts a writer/reader name
disagreement out of frame. Fixed separately in `11d0761`, because `ci.yml` was not WP88's file.

And `release.yml:199` was `"$(go env GOPATH)/bin" >> "$GITHUB_PATH"` — missing `echo`, so bash reads it
as a command and `bash -e` aborts with 126. It had never executed, because the push step killed the job
first every time. The probe unmasks it: the day the registry is reachable, that step is reached for the
first time and fails. `ci.yml:115` carries the correct form. Fixed in the branch as `19fd7b2`.

**Status: Closed**, by WP88 (wave 34), `1e08cee` + `19fd7b2`, PR #7, merged `cda75ff`. F69(a) by the
probe; F73's own second defect by the `echo`. Checkable as: `git diff --name-only 928a643..19fd7b2` is
`.github/workflows/release.yml` alone (+115 −8); PR #7's run `51008860746` is `success` on all seven jobs
with the image job's three registry steps `-` (the PR guard at `ci.yml:381`); and `gh workflow run
release.yml --ref wp88-release-push -f tag=v0.1.4` → run `51012239584`, `success` in 1m30s, with `push
skipped` ✓, the audit step ✓ for the first time in the repo's history, and `cmxweb-licenses.tar.gz`
(3883 B) attached to v0.1.4 while its backfilled body stayed byte-identical. Three one-line mutants grade
the change: rename the writer (`value=`) against a live registry, drop `http` from the loop against a live
HTTP listener, and delete the skip step's `if:` against a live registry — each fails a different way. The
orchestrator's own mutant was the fourth: point the `build and push` gate at
`steps.registry.outputs.reachable != 'yes'`, which publishes exactly when the registry is down and skips
when it is up.

**What F69 (and this entry's own brief) got wrong about the backfill.** Residue (c) said the
`v0.1.0`–`v0.1.4` Releases *"need the runner first"*. They did not: they are Release objects, they need
only the API. And they were never absent — all five existed as **drafts**, `created_at
2026-12-22T05:17:12Z`, invisible to `gh release list` and to `--paginate --jq length` unless `--draft` is
passed; `gh release create` over an existing draft PATCHes and publishes it in place, preserving ids
`492459773`–`492459810` and setting `published_at 08:12:57–59Z`. The old draft bodies were overwritten.
A query without `--draft` reports "no releases" for a repository whose releases are all drafts.

**Unresolved, and named rather than diagnosed:** `GET http://10.10.111.134:5000/v2/` answers **200** from
a host on the cluster net while every `manifests/<tag>` in the catalog returns **404 `MANIFEST_UNKNOWN`**
— for `cmux-manager-web` (all six of `v0.1.0`–`v0.1.4` plus a `v0.1.5` that no git tag names) and for
`ade-sandbox/cmux`, `freeidp` and `apikey-mgr` alike. So `/v2/` reachability is necessary but not
sufficient, and a future green run owes a manifest check before it can claim a publish. (The orchestrator
measured the same shape a day earlier from this workspace: `Accept:
application/vnd.oci.image.manifest.v1+json` → 200, while `<none>`, the docker v2 manifest type and the
docker manifest-list type all → 404 with `OCI manifest found, but accept header does not support OCI
manifests`. A probe that reads only the status code records "no such tag" for an image that is there.)

### F72 — a `refs/pull/N/head` branch carries its own base's tree, so WP85's gates graded wave 21, not `main`

Filed and closed by the orchestrator, from WP85's report plus a re-run in the worktree.

Origin: `docs/work-packages/wave33-dependabot-queue.md:3` — *"**Base:** `main` @ `1a889f6`"* — and
`:73-79`: *"Do not hand-copy the diff. Fetch the PR's head as a branch so the merge is *that commit*:
`git … fetch origin refs/pull/2/head:wp85-godeps` … and `de8c4b5` descends from it; if it does not,
**say so in your report rather than rebasing**, because a rebase changes the SHA and the SHA is what
makes GitHub close PR #2."*

It does not descend from it. `git merge-base --is-ancestor 1a889f6 de8c4b5` exits 1 — PR #2's base is
`35d5b7f`, wave 21. WP85 said so rather than rebasing, which is what the brief asked and what preserved
the SHA that closes PR #2.

The consequence the brief did not draw: **the fetched branch is PR #2's tree, not `main`'s.** Its
`e2e/`, `internal/`, `web/` and `Makefile` are wave 21's; only `go.mod`, `go.sum` and — by WP85's
deliberate, reported choice — `web/package-lock.json` came forward. So every gate the brief told the
agent to run graded a tree two months behind `main` in every directory the merge actually took. The
numbers prove it, counted per Playwright project:

| run | `[chromium]` | `[chromium-oidc]` | reported |
|---|---|---|---|
| WP85's worktree, `E2E_PORT=8197` | 51 | 0 | `51 passed (24.5s)` |
| merged `928a643`, `E2E_PORT=8199` | 53 | 5 | `58 passed (34.1s)` |

The `chromium-oidc` project does not exist in wave 21's `playwright.config.ts` — it arrived later, with
F61/F65's auth-profile split — and wave 21's chromium project has 51 tests where `main`'s has 53.
WP85's report quoted `51 passed (24.2s)` with no skipped count, which is why the gap read as
unexplained for a day; re-running in the worktree and counting per project is what closed it. The
branch's `go test ./...` and `make -s lint` were graded on wave-21 Go sources for the same reason, so
the only gate evidence that describes the merge is the one run on the merged tree.

The rule this writes into the package README's working rules: **a brief that tells an agent to fetch a
PR head must also say where the gates run.** Either merge `main` into the fetched branch before gating
(and accept that the branch is then no longer the PR's commit), or run the gates on the orchestrator's
test-merge. Gate evidence from a stale tree is not evidence about the merge.

**Status: Closed** — the authoritative gate is the one run on merged `928a643` (all six, read in full),
and the rule is now in [`work-packages/README.md`](work-packages/README.md).

### F71 — four places name the Go version independently of `go.mod`, and `go.mod` moved to 1.27.0

**Status: Closed**, by the orchestrator in `928a643`; filed by WP85 (wave 33) as its finding (e).

Origin: `docs/work-packages/wave33-dependabot-queue.md:87` — *"**`go.mod` / `go.sum` must end up
byte-identical to `de8c4b5`'s.** You are not allowed to tidy, re-resolve, or bump anything else while
you are there."* The same brief's "What this is" describes PR #2 as bumping *"`k8s.io/api` and
`k8s.io/apimachinery` and `k8s.io/client-go` from `0.37.1` to `0.38.0`"* and never says it also raises
the **language floor** — which is exactly what makes the bump land red. The brief forbade touching
anything else, and "anything else" included the four pins that had to move with it.

`git show main:go.mod` before the merge: `go 1.26.0`. `git show de8c4b5:go.mod`: `go 1.27.0`. Four
sites name the Go version independently of `go.mod`: `Makefile:42` (`GO_VERSION ?= 1.26.0`),
`Dockerfile:22` (`golang:1.26-alpine@sha256:ecb67f98…`), `.github/workflows/ci.yml:40`
(`GO_VERSION: "1.26.0"`), and `.github/workflows/release.yml:97` (`go-version: "1.26.0"`) — the fourth
found by grepping the tree for the old value, not named in WP85's report.

Two of the four are load-bearing, in different ways:

- `Dockerfile:22` — the official golang image runs `GOTOOLCHAIN=local`, so a 1.26 build stage refuses a
  1.27 go.mod. WP85 proved it by building it:
  `go: go.mod requires go >= 1.27.0 (running go 1.26.11; GOTOOLCHAIN=local)`. PR #2 masked the failure
  because the `image` job is `skipped` on a `pull_request` run, so nothing ever built the 1.27 go.mod
  until WP85's own `workflow_dispatch` run.
- `Makefile:42` — `lint-go` at `Makefile:173` installs golangci-lint under `GOTOOLCHAIN=go$(GO_VERSION)`,
  and a golangci-lint built with go1.26 refuses a go.mod targeting 1.27.0: *"the Go language version
  (go1.26) used to build golangci-lint is lower than the targeted Go version"*. WP85 needed
  `GO_VERSION=1.27.0 make -s lint` to get its own gate green — an env override standing in for a
  Makefile one line behind.

Closure and its proof: `928a643` moves all four to 1.27.0. The Dockerfile digest moves
`ecb67f98…` → `8a75a689…`, checked against the registry as an OCI index covering linux/amd64 and
linux/arm64, which `Dockerfile:15-16` requires and a per-platform digest would break. `make -s lint` on
the merged tree now prints `0 issues.` **with no `GO_VERSION=` override** — that is the direct proof,
because the override is exactly what WP85's branch needed. `go build ./...` and `go vet ./...` exit 0,
`go test ./... -count=1` 12 packages `ok`, `make render-check` ok, `make e2e E2E_PORT=8199`
**58 passed**.

The class: **a version string that lives in N places must change in all N in one commit.** Here N was
four and the brief named none of them. Same defect shape as `c8f5554` — v0.1.4 bumped `RELEASE_VERSION`
in the Makefile and not `docs/deployment.md`, which broke `make -s lint` with 14 findings; see the
CHANGELOG header.

Prose that states the version as a live fact moved with the pins (`Dockerfile:19`, the §3 verbatim copy
at `docs/deployment.md:174,177`, the §5.1 recap at `:298`, `:340`, `README.md:4,24`, `docs/README.md:56`,
`docs/architecture.md:17,65`, `.github/renovate.json:22`, and the three `internal/auth` comments at
`oidc.go:602`, `oidc.go:635`, `oidc_test.go:1154` that asserted "Go 1.26.0 — go.mod's floor"; the
property is a family property, not a point property, so they now say so). Left alone on purpose:
`CHANGELOG.md:119`, `docs/deploy-log.md:43`, the wave briefs, `docs/plan.md:61`, `docs/ux.md:233`,
`docs/mockups/terminal.html:30`, `pen/…/last-run.txt` — those record what was true when written,
including that the local toolchain here is still go1.26.8.

### F75 — make handed every `go` recipe a stale `GOROOT`, so `make -s lint` was red on a machine that was fine

**Status: Closed**, by WP93 (wave 37), `7106893`, PR #13, merged `d070728`.

Filed here rather than absorbed into [F66](#f66--f62-s-premise-was-pre-1-26-encoding-json-go-mod-s-floor-already-validates-before-it-fills),
whose footnote first recorded the host quirk, because F66 is `Recorded` — its job is to stop the next
reader re-deriving F62 against a decoder that cannot produce it, and closing it would say something
about `encoding/json` that this fix does not change.

The defect: this shell's profile exports `GOROOT=/opt/go` (go1.26.8) while `go.mod:3`'s floor makes
`GOTOOLCHAIN=auto` re-exec a pinned go1.27. `go` itself copes — it re-derives its root from its own
binary — but the value travels *down* through make's environment into every recipe that runs `go`,
directly or through a script that shells out to it. `go-licenses` is where it surfaced: under the
mismatch it exits 1 with a wall of `does not have module info` errors, its CSV is dropped, and
`licenses-check` grades 2 of 3 expected files. WP87 made that a loud FAIL rather than a silent shrink,
which fixed the reporting and left the host wrong — so from WP87 onward, a machine with a stale profile
variable fails a gate it should pass, and every package worked around it by typing `env -u GOROOT`
instead of fixing the Makefile. Three packages named the fix independently — WP87 in its merge
footnote, WP91, and WP92, the last of them correct that the one-line change sat outside its ownership
at the time it was written.

WP93's fix is one line plus its justification: `unexport GOROOT` after `MODULE :=`. `unexport` governs
variables that arrived from the *environment*, not only ones the makefile sets, so one line covers all
eight go-invoking recipes — including the two Python ones, which inherit the value and pass it into
`go-licenses` in their own subprocess environments. The alternative, prefixing all eight with
`env -u GOROOT`, works and is what everyone had been typing by hand; it is eight places to maintain and
eight for the next recipe to forget. The mechanism was probed rather than inferred from a green lint: a
bare `make -f probe.mk probe` prints `GOROOT=[/opt/go]` to its recipe shell and `GOROOT=[]` once the
`unexport` sits above it. CI sets no `GOROOT` at all, which makes the change a no-op there — the
property that makes it safe to land rather than a host-specific hack CI cannot see.

Verified by the orchestrator independently of the report, and the verification is the point: the bug is
invisible to anyone already typing `env -u GOROOT`, so the gate had to be the bare invocation. Base
`6ade4a6` bare `make -s lint` exits **2** at `Makefile:213: licenses-check`; branch bare exits **0**;
branch under `env -u GOROOT` exits **0**. The healthy path provably did not move — `diff` of the
branch's bare log against its `env -u GOROOT` log is one line, the test-suite timing. `make render-check`
exits 0 and the tree stays clean.

### F76 — the `## licenses:` docblock says the target "needs no toolchain", which the `go-licenses` path contradicted first

**Status: Closed**, by the orchestrator directly (wave 37), one commit after WP93's merge, in the
primary checkout rather than through a package. The global routing rule sends code changes to
`deep-coder`, but it binds when `deep-coder` *owns* the change, and with no package in flight and the
fix being four lines of `#` comment under the `## licenses:` line, a wave-38 brief, a branch, a PR and
a CI cycle was the wrong instrument — the skill's own carve-out for a change this size applies. Verified
by `make -s lint` exit 0 (`0 issues.`, `coverage-check: … (44 components).`, `Ran 4 tests … OK`) and by
`make help`, which still renders the `## licenses:` line and now shows the corrected continuation
alongside it, the same way `scripts-test:` renders its own block.

`Makefile:206`'s doc-comment for the `licenses:` target claims it needs no toolchain on the grounds that
both inputs are committed files. `scripts/gen-licenses.py` has always shelled out to `go-licenses` for
the Go half — that is the whole reason F70's sub-defect and F75's mismatch were visible through it at
all — so the claim was inaccurate before WP93 existed and remains inaccurate after it. WP93 left it
alone correctly: its own change did not make the sentence wrong, and editing it would put an unrelated
fix inside a package whose diff was one `unexport`. Filed so the next `Makefile` package folds it in
rather than re-filing it as an oversight.

### F70 — `docs/licenses/` is a committed generated artefact no Go-deps PR can ship

Filed by WP85 (wave 33) from PR #2. **Closed** by WP89 (wave 35), merged `47d4d41` from PR #9 — the bump landed in
`928a643` and the mechanism changed in two packages: WP87 made the check honest, WP89 made the audit shippable.

The entry's origin is a gate and a permission. `Makefile:212` is `licenses-check:` →
(`Makefile:208` is `licenses:`; WP87 found the `:211` this entry originally cited was stale by
one and reported it rather than working around it — make itself names `:213`, the recipe line
the failure fires on, which is the number the quoted output below carries.)
`python3 scripts/gen-licenses.py --check`, which regenerates `docs/licenses/` from `go.mod` and
`web/package-lock.json` and fails if the committed copy differs. PR #2 moved `go.mod` and shipped no
audit refresh, so its `lint` job said:

```
make: *** [Makefile:213: licenses-check] Error 1
```

and `gh pr view 2` reports `maintainerCanModify: false`, so no maintainer can add the missing commit to
dependabot's branch — and dependabot will never write one, because it only ever edits the manifests it
is bumping. **The audit is a committed generated artefact that a dependency change must ship in the
same commit, produced by a script the author of the dependency change cannot run.** That is a
structural statement about every future Go-deps PR on this repo, not a complaint about this one: the
next one is red for the same reason and unfixable in the same way.

WP85 took a position among the four its package offered — land this one by hand (done, `928a643` via
PR #6) and make the artefact self-maintaining by committing `docs/licenses/` back **from inside the
PR's own CI run onto the PR head branch** on `pull_request` events, the way `ci.yml:190` commits
`web/dist` back. That keeps `Makefile:212` as a real gate *and* makes dependabot PRs self-heal, which
is the strict improvement over the package's option (c) as written (commit-back after the merge, which
leaves the PR red until after it merges) and over (d) (stop committing the audit — `release.yml`
attaching it at release time does not substitute for a PR-time check, so the next stale audit is silent
until release day).

**Sub-defect, found while repairing.** `scripts/gen-licenses.py` silently drops
`go-licenses-report.csv` when the `go-licenses` step fails, and `--check` then passes in reduced-file
mode. Measured on this shell: `python3 -I scripts/gen-licenses.py --check` prints
`ok: docs/licenses matches the manifests (2 files)` while `env -u GOROOT python3 -I scripts/gen-licenses.py --check`
prints `(3 files)` — so on any machine whose `GOROOT` env mismatches the toolchain `GOTOOLCHAIN=auto`
re-execs (here `/opt/go` is go1.26.8), the CSV is not graded at all and the gate still says `ok`. The
generator should fail loud rather than shrink.

**The generator half is closed** by WP87 (wave 34, merged `8efc58d` from PR #8, branch tip
`330f113`). `scripts/gen-licenses.py` now names its output set in `EXPECTED_OUTPUTS` and both
modes iterate it, so `--check` cannot grade fewer files than it claims; `run_go_licenses()`
returns `(csv, reason)` and the reason is go-licenses' fatal `F1222` line rather than a bare
`None`; and an ungraded artefact prints beside the `stale:` findings under one FAIL block that
exits 1. Measured on the merged tree: `GOROOT=/opt/go python3 scripts/gen-licenses.py --check`
now prints the FAIL block and exits 1 where it previously printed `ok ... (2 files)` and exited
0, and `env -u GOROOT` still prints `ok ... (3 files)`. The healthy-case bytes are unchanged in
both modes (`git status --porcelain -- docs/licenses` empty after a write-mode run in each).
WP87's own mutation killed the exit-code half (`return 1` → `return 0`); the orchestrator's
killed the condition half (`if stale or ungraded:` → `if stale:`), which reproduces the old
`ok (3 files)`-while-broken shape inside the new code — two independent mutants dying on the
same property.

**The structural half stays open.** The commit-back that makes a dependabot PR ship its own
audit needs `.github/workflows/ci.yml` and is not yet written; WP87's brief scoped it out on
purpose, since `ci.yml` was WP86's file. WP87 also notes that `EXPECTED_OUTPUTS` has no test
harness — the property currently lives only in this package's proof and its two mutants. **That
residue is now closed too**, by WP92 (wave 36), `e6bb13a`, PR #12, merged `f9c5647` — see below.

**Status: Closed**, by WP89 (wave 35), `c3ecb17` (+ its mutation `7c57e59` and restore `84513c5`), PR #9,
merged `47d4d41`; the generator half was closed earlier by WP87 (wave 34), `330f113`, merged `8efc58d`;
the entry's remaining residue — the absent `EXPECTED_OUTPUTS` test harness — was closed by WP92
(wave 36), `e6bb13a`, PR #12, merged `f9c5647`.

**Residue (b), the missing harness, closed by WP92** (wave 36), `e6bb13a`, PR #12, merged
`f9c5647`. `scripts/test_gen_licenses.py` is new (+284) and runs the generator as a subprocess
against temp copies of the tree, in four stdlib-`unittest` cases: a missing expected output is a
failure not a shrink; the expected set is not derived from the found set; a failed `go-licenses`
call surfaces its fatal line; and the output is byte-stable across runs. Stdlib only, because the
repo has no Python dependency manifest — pytest is not invited. Joining it to the gate is the
three-hunk Makefile change (`scripts-test` in `.PHONY`, in `lint:`'s prerequisites, and the
target), in the same one-python-line shape `5f97e3d` set for `coverage-check` and
`doc-copies-check`: fail, not warn, on the precedent those two cite.

`gen-licenses.py` gains exactly one seam to make the failure paths reachable —
`GO_LICENSES = os.environ.get("CMX_GO_LICENSES") or shutil.which("go-licenses")` — so the harness
can hand the generator a deliberately broken `go-licenses` without breaking the real one. Unset,
which is CI and every developer machine, the expression reduces to what it replaced, and the
generated bytes are unchanged by its existence. Verified on the merged tree rather than taken from
the report: `env -u GOROOT make -s lint` exits 0 with `0 issues.`, `coverage-check:
e2e/COVERAGE.md is current (44 components).`, and `Ran 4 tests … OK`; `make render-check` exits 0;
and `env -u GOROOT python3 scripts/gen-licenses.py --check` prints
`ok: docs/licenses matches the manifests (3 files)` — a `--check` pass is itself the byte-identity
proof, since it regenerates and compares against the committed files, and the branch leaves
`docs/licenses/` out of its diff entirely.

Two mutants, deliberately not the same one. WP92's was `EXPECTED_OUTPUTS = tuple(files)` — the F70
bug itself, expected derived from found. The orchestrator's was `return 1` → `return 0` on the
check-failure path, which is the *warn-instead-of-fail* class rather than the *shrunk-denominator*
one, and it killed exactly the two check-mode cases with `AssertionError: 0 != 1` while the two
write-mode cases survived — correct discrimination, since the mutation sits in a path only
`--check` walks. Three tree contents in the harness were found by real failure and are
load-bearing: `go.sum` (else `go list` errors `missing go.sum entry`), `web/embed.go` + `web/dist`
(`internal/api` imports the `web` package whose `go:embed` makes the tree unresolvable), and the
root `LICENSE` (go-licenses walks up to find it).

The `GOROOT=/opt/go` host quirk both wave-36 agents named independently and neither absorbed: it
is F66's class, still live in this shell's profile, and the one-line fix is `env -u GOROOT` inside
the `licenses:` / `licenses-check:` recipes. WP92 correctly left it alone — those lines were
outside its ownership when the brief was written.

The structural half is now in `ci.yml`: the `lint` job's licences step is last in the job, grades on
`pull_request` and commits the audit back on `push` to main under the web job's
fetch/checkout/regenerate/`--force-with-lease` loop, on a disjoint branch `ci/licenses-back`, with the
lint job granted `contents: write`. Of the three positions the brief offered it took **2** and argues the
other two in the file's own comment: 3 fails because scoping a check to where it can be fixed only counts
if the *where* repairs, and without a commit-back main goes red on the same stale audit and a human fixes
it there by hand — 3 is 2 minus the only half that fixes anything; 1 fails twice, on the fork token (a
fork PR's run carries a read-only token even under `contents: write`) and independently on timing (a
token-pushed commit does not retrigger a `pull_request` workflow, so the run that writes the repair stays
red and the run that would go green is suppressed). The agent corrected its own brief's premise here
rather than leaning on it: PR #2 was same-repo (`isCrossRepository: false`), so the fork-token case is the
general case, not the filed one.

Checkable as: `git diff --name-only d8a0b8e..84513c5` is `.github/workflows/ci.yml` alone (+117 −7);
three `pull_request` runs (`51022029342`, `51023443843`, `51024876695`) are `success` on all seven jobs
and their disclosure lines were read, not their exit codes; and the push path was proven against a real
git origin in a harness — a `chore(licenses): regenerate the audit for …` commit authored by
`cmxweb-ci` landing on a bare origin's `main`. The orchestrator's mutation was its own rather than the
author's: the author inverted the trigger guard and showed the mutant is invisible to the exit code (a PR
run under the inverted guard takes the push path, finds main current, never pushes, stays green, and dies
only in the disclosure); the orchestrator replaced the PR path's `if make licenses-check; then` with
`if true; then`, which keeps the routing and removes only the grading, and confirmed by grep before
running it — the real file prints `STALE on the PR head …` and exits 1 against a stale audit, the mutant
prints `current on the PR head — graded and unchanged` and exits 0.

**Named residue, two items, neither of them the defect re-appearing.** (a) *The PR-head half is closed by
design, not fixed.* A Go-deps PR still cannot ship its own audit — position 2 accepts that deliberately:
`docs/licenses/` is correct on main and correct on the PR head only until the run that merges it, so the
state F70 called a defect survives as a *disclosed, scheduled* one. A future package that wants PR-head
correctness must reopen the position-1 argument. (b) *`EXPECTED_OUTPUTS` still has no test harness* —
WP87's own note, unremedied; the generator half's property lives only in WP87's proof and its two mutants.

### F69 — `image`'s push assumed a cluster-adjacent runner that has never existed

Filed by WP86 (wave 33) and closed by it in the same package; the orchestrator measured the failure on
the merge commit rather than reading it off the report.

`ci.yml:357-360` said, of the main-push step:

> The registry speaks plain HTTP on the cluster net. On a self-hosted runner it is configured once
> (insecure-registries / containerd registry config); the runner image here is assumed to be
> cluster-adjacent — deployment.md §5.1 publishes to it from CI on every main push.

`ci.yml:326` is `runs-on: ubuntu-latest`, and `gh api repos/syst-m/cmux-manager-web/actions/runners`
returns `total_count: 0`. **The assumption was never true, so the job has never published anything from
any main push** — which is why the defect survived: `image` `needs:` `web` and `e2e`, both of which were
red on every main push until WP84, so `image` was `skipped` and never reached the step that fails. The
first run in the repo's history where the job actually ran is `50988981523` (the run for WP84's own merge
commit `b0496f1`), and it says so:

```
buildx failed with: ERROR: failed to build: failed to solve: DeadlineExceeded:
failed to push 10.10.111.134:5000/ade-sandbox/cmux-manager-web:b0496f1:
Head "https://10.10.111.134:5000/v2/ade-sandbox/cmux-manager-web/blobs/sha256:06cfeebf…":
dial tcp 10.10.111.134:5000: i/o timeout
```

The image built; the push timed out. A GitHub-hosted runner cannot route to an RFC1918 address inside the
cluster's network, and the registry's own unreachability from *outside* the cluster is a separate, still
open condition (the `registry-ns` pod has been stuck in `ContainerCreating` since a 10Gi→120Gi PVC patch,
`resize2fs: Permission denied to resize filesystem`) — the entry is about the workflow's false premise,
not about the pod.

WP86 took the option that is correct in both registry states rather than the one that needs
infrastructure to be verifiable: `Probe the registry before the push` (`id: registry`) asks `GET /v2/`
over http then https with a 5s timeout — any HTTP answer means alive, 200 or 401, because it is a
reachability probe and not an auth check — and the push runs only when
`steps.registry.outputs.reachable == 'yes'`. Otherwise `main — push skipped (registry unreachable)`
writes the job summary naming what was not published, the consequence, and the remedy, so **a green job
that did not publish is distinguishable from one that did**. That is the same shape WP84 used for the e2e
secret, and the same reason: `continue-on-error` and an `if:` guard on the whole job muffle the signal
instead of naming it.

The three rejected options are on the record because the brief forced a position: a bare
`runs-on: [self-hosted, …]` is the right end state but with zero registered runners it makes every PR
pending forever — it breaks the PR path to fix the main path, and proves nothing on the branch; deleting
the push (the kaniko `make push-local` route at `Makefile:140` is what all five releases actually used)
removes a function rather than repairing it, retires the `:dev` tracking tag's only producer, and leaves
`release.yml`'s identical defect in place; `continue-on-error` is rejected by WP84's precedent.

**Status: Closed**, by WP86 (wave 33), `d89e314`, merged `a36cbd5`. Checkable as: `git diff --name-only
1a889f6..d89e314` is `.github/workflows/ci.yml` alone (+70 −7); PR #5's run `50992782008` is `success`
on all seven jobs; and the next `main` push's `image` job carries a job summary that says the push was
skipped. Two things the PR run could not prove and the orchestrator checked directly: that
`IMAGE_REPO` reaches the new `run:` blocks as a shell variable (it does — `env:` at `ci.yml:39` is
workflow-level, so every step inherits it), and that the probe script behaves correctly, run with
`GITHUB_OUTPUT` set against four `IMAGE_REPO` shapes — the real (down) registry → `no`, a live HTTP server
→ `yes`, a dead port → `no`, a port-less value → the `:80` fallback → `no`.

**Named residue, none of it code:** (a) `release.yml`'s push half carries the identical
unreachable-registry defect and should take the same probe or the same runner repoint; (b) when a
cluster-adjacent self-hosted runner is registered, `runs-on` is repointed in both workflows, one line
each, after which the probe passes on every push and the gate degrades into a no-op that needs no
deleting; (c) the `v0.1.0`–`v0.1.4` GitHub Releases still need backfilling, which needs the runner first
(F68's residue, unchanged). **Both halves of that sentence are false**, and [F73](#f73--releaseymls-push-half-carried-f69s-defect-unaddressed-and-the-probe-that-closed-it-unmasked-a-second-one)records why: the releases existed all along as five *drafts*, invisible to `gh release list` without
`--draft`, and a Release object needs only the API, not a runner. WP88 published them in place from
`gh release create`, which PATCHes a draft rather than duplicating it.

### F68 — CI could never go green on `main`: three defects in `.github/workflows/`, two of them claims about artefacts that do not exist

Filed by WP84 (wave 32) and closed by it in the same package; measured by the orchestrator before the
brief was written (`gh run list --workflow=ci.yml --limit 12` → the `e2e` job is `completed/failure` on
**all twelve** recent `main` pushes, without exception) and re-measured on the merge.

Three causes, all in `.github/workflows/`, and each one was a *claim* that disagreed with the artefact it
described:

1. **`ci.yml:173-180` committed the bundle back with a bare `git push`** — no lease, no fetch. The job's
   own `checkout@v5` has `fetch-depth: 0`, so its local `main` is the triggering SHA and any concurrent
   push rejects it: `! [rejected] main -> main (fetch first)` → `##[error]Process completed with exit
   code 1`. The job reported a git race as a build failure, two steps after `make dist-check` — the step
   that actually grades drift — had passed. Fixed by a bounded loop that fetches `origin/main`, checks
   out its tip, **rebuilds** `web/dist` on that tree, commits if changed, and pushes
   `--force-with-lease=refs/heads/main:<fetched-tip>`. The rebuild inside the loop is what keeps the two
   outcomes apart: a concurrent push is absorbed and the pushed bundle is the build of the *merged* tree,
   while genuine drift is still graded by `dist-check` and untouched by the loop. A bare
   `--force-with-lease` was rejected because it refuses on exactly the race it must survive and discards
   the concurrent run's output; dropping the commit-back was rejected because `ci.yml:170-172` states the
   contract it exists to keep.
2. **The `e2e` job required a secret the repository does not have.** `gh secret list` and `gh variable
   list` both return empty and `ci.yml` contained **zero** `secrets.` references, so
   `E2E_OIDC_CLIENT_SECRET_FILE` never existed and `e2e/server.sh` refused to start:
   `FAIL: E2E_AUTH=oidc but E2E_OIDC_CLIENT_SECRET_FILE=/home/runner/.secrets-… is not readable` →
   `make: *** [Makefile:365: e2e] Error 1`. The job could never have passed, so the twelve failures were
   one permanent condition, not twelve regressions. Fixed by materializing the file from
   `secrets.E2E_OIDC_CLIENT_SECRET` when set and writing an empty placeholder otherwise — the app reads
   the value lazily, so `server.sh` starts and `16-oidc-login.spec.ts`'s own guard skips the journey.
   Both branches name the field and the file and never the value (rule 6). CI now reports
   `5 skipped / 53 passed` where the secret is absent; locally, with the file present, 58 passed. An
   `if:` guard or `continue-on-error` was rejected as silent and whole-job.
3. **`release.yml` is active and tag-triggered and produced no run for the five tags cut the same day.**
   Measured with a probe matrix rather than guessed: one annotated tag fires in 3–7 s, a tag at an old
   commit fires, REST ref creation fires, a branch update plus one tag fires, two tags in one push fires
   twice — and **`git push --tags` with five produces zero runs**, the only shape that reproduces the
   incident. `git ls-remote` confirmed all five refs were delivered, so the push succeeded and the trigger
   fired nothing. Operational rule now recorded in the file's header: **one tag per push**. A second fact
   came out of the same probe: `/actions/runners` reports zero self-hosted runners and a dispatch times
   out reaching `10.10.111.134:5000` from a hosted runner, so the header's assumption that "the runner is
   assumed cluster-adjacent" was never true and the workflow cannot complete its push half as written even
   when it fires.

**Two of the five findings are defects in the brief, not the code, and both were verified before being
accepted.** The brief stated `actionlint` is in the repo's lint path — `grep -i actionlint Makefile` is
empty, it is not. And the brief said a fresh worktree needs `cd web && npm ci`, which `Makefile:246-251`
contradicts in prose the brief had not read: `web/node_modules` is a symlink in a worktree and `npm ci`
follows it and empties the primary checkout, so the Makefile skips the install under `-L`. This is the
same class as F26, F27, F40 and F55 — a work-package file whose own text is the defect — and it is the
fifth such entry.

**Status: Closed**, by WP84 (wave 32), `c9ab6b6`, merged `b0496f1`. The closure is checkable as
`gh run list --branch main`: `b0496f1` is the first `main` push whose `web` job is `success`, and the
branch runs `50985200884` and `50987077157` are the first two 7/7-green CI runs the repo has had.
Named residue, none of it code: register a cluster-adjacent self-hosted runner and repoint both
`runs-on` lines (`ci.yml`'s image job carries the same false assumption and had simply never run on
`main`, sitting behind the always-red e2e job); `gh secret set E2E_OIDC_CLIENT_SECRET`, which is the
user's action and until then CI says so out loud; and backfill the `v0.1.0`–`v0.1.4` GitHub Releases,
which needs the runner first. The second freeidp fixture user's password
(`E2E_OIDC_PASSWORD_FILE`) is the extension once the issuer is reachable from CI — see F64.

### F31 — the `prometheus.cache` schema split is deferred

F1 was fixed by routing the one published key through `SetCacheTTL` (option (c) of the wave-22
package) rather than by splitting the schema. The split — `cache_instant` / `cache_range` in the
struct, the template, the rendered ConfigMap and deployment.md — is the shape that lets a deploy
state data-flow.md §5's two TTLs as two numbers instead of trading one away.

> **Pointed at by** `docs/work-packages/wave22-doc-manifest-sync.md:41` — *"Whichever you pick,
> record the schema split as a new finding if you did not do it."*

**Status: Closed**, by WP73 (wave 25). The split landed as *additive with deprecation*:
`prometheus.cache_instant` and `prometheus.cache_range` are now the published keys, one per query form,
and the shipped config states data-flow.md §5's pair — `cache_instant: 15s`, `cache_range: 60s`.
`prometheus.cache` remains as the **deprecated legacy key**: it still sets both TTLs wherever a specific
key is absent, so every field deploy carrying `cache: 30s` upgrades without its value changing, and any
use of it logs a deprecation warning at startup — the documented end-of-life that keeps the old key from
persisting as a second permanent spelling of the same value. A **hard cut** was rejected: the schema is
the published contract and the repo itself ships the old key, so an upgraded deploy would either fail on
a required-but-absent key or silently drop the operator's number; **additive without the warning** was
rejected because it fixes the contract's ambiguity in name only — two spellings forever, no migration
path off the old one. `defaultConfig` no longer seeds the cache family (seeding `cache` would trip the
warning on every un-stated run; seeding the specific keys would mask the legacy one), so unset resolves
through the collector's own 15s/60s defaults. The rule is documented in `prometheusConfig`'s docblock
and in deployment.md §6.3. Evidence: `TestPrometheusCacheSetsBothTTLs`, revised rather than deleted —
legacy arm 30s/30s plus warning, split arm 10s/90s, mixed arms 30s/60s and 10s/30s, unset arm 15s/60s
after `Normalize` — with both mutations (range-value-into-instant-field; dropped legacy fallback)
grep-confirmed and each killing the test by name. Template, rendered plain-yaml and deployment.md's §6.3
true copy moved together; `make render-check` and `doc-copies-check` green.

The entry's own framing — *"A config-schema change is larger than a drift package … so it wants its own
wave"* — was honoured by giving it its own **package** (WP73) inside a three-package wave rather than
its own wave: the concern was package size, not wave size.

### F32 — deployment.md's embedded manifests are an abridged copy, not a copy

The doc-copy gate wave 22 deferred to wave 23 was justified by *"once this package's fixes are
merged and the two sides genuinely match"* — but the two sides do not match, and not only in the
two comments this package resolved. Diffing each embedded block of `docs/deployment.md` §6.2–§6.5
against the rendered `deploy/plain-yaml/` tree (anchor-expanded) leaves, beyond the F2 value fixed
with this package: the house label set written as a `&labels` anchor with `*labels` aliases in the
doc and expanded inline in the templates; the `freeidp-ca` ConfigMap absent from §6.3's block;
`trusted_proxies`, `admin-role` and `users.yaml` absent from the doc's config copy; `mode: oidc`
where the template says `both`; `redirect_base` on the DNS form where the template carries
`https://10.10.111.144`; the F-11 comment and `resourceNames` rules absent from §6.2's block;
`loadBalancerIP` absent from §6.5's Service; and four more comment blocks that exist on one side
only. The gate wave 23 builds must therefore either expand YAML anchors and tolerate comment
drift — in which case the comment drift this package fixed would have been invisible to it — or
the doc blocks must first be rewritten as true copies. Which of those is the cheaper half is the
wave's first decision.

> **Pointed at by** `docs/work-packages/wave22-doc-manifest-sync.md:90-94` — *"a gate added
> *before* the bytes agree will just codify whatever drift is present at the moment it lands"* —
> measured by WP64 against the tree at `2df5f52`; the two-comment scope the package set for itself
> is a subset of this inventory, and the premise that fixing those two makes the bytes agree is
> false.

**Status: Closed.** WP68 took the inventory branch of the package's fork: the §6.2–§6.5 blocks were
rewritten as byte-identical copies of the rendered manifests — which resolved the `&labels` /
`*labels` anchors, the missing documents and every value in the inventory above at once — and the
gate arrived with them. `scripts/check-doc-copies.py`, wired into `make lint` as
`doc-copies-check`, grades manifests→docs by parsed value: indentation, key order and comments are
the tolerated drift, and any value difference fails by name. No anchor *resolver* was built and
none is owed: the rewrite removed the anchors the doc carried, and one a future edit reintroduces
is reported as a named parse failure, not skipped. The inventory's `redirect_base` row now reads
`https://10.10.111.144` in the doc, matching the template and the manifest. The inventory itself
missed one class — see F43.

### F33 — `internal/auth/local.go:23` now cites an api.md that has been corrected

F8's citing site reads *"api.md §2.3 calls it `cmux-manager-web-credentials` and marks the name
assumed"*. After WP64's F8 fix that sentence is past tense: the name is no longer assumed. The
comment is not wrong so much as unfrozen — it records the state F8 was found in, the way F2's
`client.go:56` comment did — but a present-tense citation to a corrected doc reads as a claim
about the current doc.

> **Pointed at by** `internal/auth/local.go:22-23` — *"api.md §2.3 calls it
> cmux-manager-web-credentials and marks the name assumed; the manifest is the deployed artefact, so
> its name is the default."*

**Status: Closed**, in `6aa0feb` (wave 22). The past-tense wording WP64's report carried for the
files it does not own was applied by the commit literally titled `docs(kube,auth): the two comment
wordings WP64 reported for files it does not own`: `internal/auth/local.go:21-23` now reads *"api.md
§2.3 called it cmux-manager-web-credentials and marked the name assumed until WP64 closed FOLLOW-UPS
F8"*. The status line had stayed *Open* past the fix; WP65 flipped it.

---

### F59 — deployment.md still says browser login "cannot succeed", and names a bootstrap blocker that has ended

`docs/deployment.md:1706` — *"and `freeidp-admin` has never been bootstrapped here. Until that circle is
broken, login from a browser cannot succeed no matter what this repo's config says."* Both halves are
false as of 2026-12-22. The live `clients` table carries `freeidp-admin | freeidp operator bootstrap |
confidential`, created 2026-12-21, which is the bootstrap the paragraph says cannot happen, and the same
paragraph's dated flip — *"flips to `confidential` + `client_secret_basic` on 2026-12-23"* — is already
satisfied two days early by the row that also carries `cmux-manager-web | cmux manager web |
confidential`. And browser login does now reach the app: `/login` → `/authorize` → `/signin` → 303 →
`/login/callback?code=…`, where the app's own `/token` exchange succeeds and the request then fails at
F58. That is a bug, not the blocker this paragraph is describing.

F32's class again: a doc sentence asserting a fact about the world, undated, graded by nothing. The
paragraph's own shape is what let it survive — *"Creating the row is blocked on freeidp's own admin
path, not on a decision here"* reads as a permanent property when it was always a description of a state
that would end. Correcting it means dating the claim, not deleting it: the derivation is the value of
the section, and a reader needs to know which facts were true when.

**Status: Closed**, by the orchestrator, `f69c384` — the same commit that filed it, which rewrote the
paragraph with its claim dated instead of deleting it. The entry shipped without a status line and has
one now: with F58 and F60 also closed, every heading in this file states its state.

## 8 · Stale sites the wave-23 fixes exposed

Seven entries sit below. None is a defect found in the code: each is a site the tree now contradicts —
Go docblocks citing a state a later wave's own edits ended, false premises in two wave-package files,
and a test comment describing a divergence WP44 had already removed. The section's count was "three"
from WP54 through WP68 and then went stale twice over, once by WP69's F44/F45 and once by WP70's
F48; it is now derived from the headings rather than carried. Same treatment as F33: where the cited
file is not the finding package's to edit, the wording travels in that package's report for the merge
to apply.

### F34 — `sessions.go`'s secret-metadata docblock still says the asking "is in FOLLOW-UPS"

`internal/api/sessions.go:1385-1389` explains why `addedAt`/`addedBy` ride as annotations and ends
*"Asking WP31 to name them in §6.1 is in FOLLOW-UPS."* WP65 closed F14 by naming them in §6.1, so
the sentence now points the reader at the register for a question the doc it cites answers — the
same frozen state F33's `local.go` comment carried, one step earlier in the chain.

> **Pointed at by** `internal/api/sessions.go:1388` — *"Asking WP31 to name them in §6.1 is in
> FOLLOW-UPS."*

**Status: Closed**, by WP70 (wave 24). `internal/api/sessions.go:1394-1401` now reads *"Asking
WP31 to name them in §6.1 was in FOLLOW-UPS; WP65 named them there"* — past tense, kept as the
record, per F33's precedent for a comment that names the register. The entry's own two citations
were stale by the same amount and are corrected here: the docblock paragraph is `:1394-1401` and
the cited sentence `:1399-1400`; the entry said `:1385-1389` and `:1388`, which were correct at
`f65a1da` and moved when WP66's `driftReport` extraction added eleven lines above them. That is
this register's own F40 defect class — a citation that was right and went stale — recorded on the
entry it affects rather than filed as a new one.

### F35 — `ws.go`'s exec docblock still recites §13.3's old table

`internal/api/ws.go:518-521` explains why `wsExecInbound` accepts both frame types and says
*"§13.3's table puts keystrokes on binary frames … and the FOLLOW-UPS records which side should
change."* WP65 closed F17 by changing the table: it now says keystrokes ride either frame type.
The docblock cites the pre-fix table for its whole premise, and the FOLLOW-UPS question it names is
answered — both in one sentence.

> **Pointed at by** `internal/api/ws.go:518-521` — *"§13.3's table puts keystrokes on binary frames
> and Terminal.tsx sends them as text … so the handler accepts both and the FOLLOW-UPS records which
> side should change."*

**Status: Closed**, by WP70 (wave 24). `internal/api/ws.go:518-521` now states that §13.3's table
records keystrokes riding either frame type (WP65 closed F17) and that the handler accepts both
because the SPA's xterm.js binding sends text — so neither side has to change, which is the answer
the docblock's own question was asking for. The reflow takes the docblock from five lines to four,
which moves `wsParseLogLine`'s parseable-branch return from `:812` to `:811`; F48 cites both.

### F36 — the wave-23 package calls `login/local` one of "the two routes whose prose already names the header"

`docs/work-packages/wave23-spec-declarations.md:33-35` offers F25 the scoping option *"only the two
routes whose prose already names the header (`logout`, `login/local`)"*. Only one of the two holds:
the header is named in api.md §2.8's prose and in `api/openapi.yaml`'s logout description, but §2.3
and the `loginLocal` operation description name no header. `grep -n X-Cmxweb docs/api.md` places the
mentions at §1.3.1 (the unrelated request-id header), §2.5, §2.8, and the two example blocks
(§6.2's and §12.2's) — none of them in §2.3. The scoping choice survives the false premise (WP65
declared the parameter on both routes anyway, under §2.5's uniform rule), but the sentence would
send the next reader to prose that is not there.

> **Pointed at by** `docs/work-packages/wave23-spec-declarations.md:33-35` — *"If you would rather
> scope F25 to \*only\* the two routes whose prose already names the header (`logout`,
> `login/local`) so the blast radius is two rows, say so and argue it…"*

**Status: Recorded**, by WP65 (wave 23) — a premise the package itself invited checking. No edit
owed; the entry stops the next reader re-verifying it.

### F43 — the §6.4 block shipped the template's `__IMAGE__` placeholder, not the rendered image

F32's inventory was assembled value by value, and it missed the one difference that is not a value
edit. The §6.4 block's container image read `image: __IMAGE__` — the pre-render text of
`30-deployment.yaml.tmpl` — while `deploy/plain-yaml/30-deployment.yaml` carried
`10.10.111.134:5000/ade-sandbox/cmux-manager-web@sha256:33ab7e3a…`. It is not merely that the
placeholder survived: the block carried the template's own comment block above the line, through
*"`__IMAGE__` is the whole image ref (registry/repo@digest) — the contract"* and its warning about
the pre-e04fbe8 `__IMAGE_DIGEST__` mistake — the template's prose reproduced inside the doc's
block. A gate that fixed only F32's enumerated values would have shipped red on this one line; it
is the reason WP68's rewrite made the blocks byte copies rather than edited values. The template
even predicts the failure mode in its own comment: *"§11.2 states and 30-deployment.yaml.tmpl
implements"* — the contract was stated three times and honoured twice.

> **Pointed at by** `docs/deployment.md:651` at `5e7b997` — *"image: __IMAGE__"*, with the
> template's comment reproduced at `:646-650` above it.

**Status: Closed** by WP68's true-copy rewrite: the block is now a byte copy of
`deploy/plain-yaml/30-deployment.yaml` and carries the digest and `v0.1.3`, verified byte-for-byte
against the manifest by the gate.

### F44 — the §6.1 label-set snippet pins `v0.1.0`, and the gate exempts it by design

The gate grades manifest *blocks*; the label-set snippet in §6.1 carries no `apiVersion` + `kind`
document, and after WP68 it is exempt whole-block via its `<!-- cmxweb:snippet -->` marker. Its
values are therefore graded by nothing, and the snippet says
`app.kubernetes.io/version: "v0.1.0"` under its own comment *"rendered from VERSION by `make
render`"* — while every object in `deploy/plain-yaml/` carries `v0.1.3`. The snippet's comment
asserts the one property the snippet cannot have: it is hand-written, so no render reaches it. The
four §6.2–§6.5 blocks carry `v0.1.3` correctly — they are copies, and the copy gate grades them —
which makes the snippet the one version string in the doc a bump does not move.

> **Pointed at by** `docs/deployment.md:395` — *"app.kubernetes.io/version: "v0.1.0"    # rendered
> from VERSION by `make render`"*.

**Status: Closed** by WP69 (wave 24), on the durable half of the fork. The gate's marker grammar
carries an assertion: `<!-- cmxweb:snippet expect="KEY=VALUE" -->`. `scripts/check-doc-copies.py`
parses KEY and VALUE as YAML — so the expectation states a value, not a spelling — and fails
when *any* occurrence of KEY in the parsed snippet does not hold VALUE. The §6.1 line above the fence
now reads `<!-- cmxweb:snippet expect="app.kubernetes.io/version=v0.1.3" -->`, the snippet itself
carries `v0.1.3`, matching the Makefile's `RELEASE_VERSION`, and the next bump that misses this
line fails `make lint` by name. The rejected cheaper option — dropping the version line — would
have lost information: §6.1 is where the doc explains the label set, the version label is part of
that set, and the expectation is the general instrument — any future snippet quoting a rendered
value can carry the same assertion. Proven load-bearing by mutation: with the `expect=` group
dropped from the marker regex and the line reverted to `v0.1.0`, the gate goes green again; the
assertion is the only thing standing between the stale value and a passing lint.

### F45 — `40-monitoring.yaml` is embedded nowhere, and nothing grades coverage

`doc-copies-check` grades doc→manifests: every embedded block must be a true copy. It is one-way,
and one manifest is embedded nowhere. The tree carries five files under `deploy/plain-yaml/`; the
document quotes four of them, and `deploy/plain-yaml/40-monitoring.yaml` has no block anywhere in
`docs/deployment.md`. A drift inside it — a changed scrape interval, a renamed alert — fails
nothing, because the only direction the gate checks is *"does what the doc shows match the
manifest"*. A manifest the doc never shows is simply absent from the comparison. The mirror
direction — *"every rendered manifest appears in the doc at least once"* — is the coverage check
the gate does not have.

> **Pointed at by** the gate's own green-run summary at WP68's hand-off — *"doc-copies-check:
> 4 block(s) compared against the rendered manifests"* — measured against the five files under
> `deploy/plain-yaml/`.

**Status: Closed** by WP69 (wave 24), on the package's chosen scope: the check *and* the missing
section. The mirror direction now lives in the gate — every rendered manifest's
`(kind, metadata.name)` must be embedded in at least one checkable doc block, and an uncovered
pair fails `make lint` by name. `deploy/plain-yaml/40-monitoring.yaml` gained its home: a new
§6.6 of `docs/deployment.md` embeds it as a true copy under the same rule §6.2–§6.5 follow, with
the prose saying what the ServiceMonitor scrapes and why. (§6.1's two dangling "§6.7" references
to the ServiceMonitor selector now resolve — the section the doc always anticipated existed only
as a cross-reference.) The gate ships with a named exemption list — `DOC_EXEMPT` in
`check-doc-copies.py`, its rule documented in the module docstring — and the list ships
**empty**: a real section beside an empty list is a stronger claim than a populated one. The
rejected cheaper options were shipping the check alone, which is correct and red — a gate nobody
can merge — or naming `40-monitoring.yaml` in the exemption list, which freezes the very gap this
entry describes. Proven load-bearing by injection: renaming the §6.6 block's `metadata.name` in
the doc turns the gate red, naming the unembedded pair.

### F48 — `05-logs.spec.ts` documented a parser divergence WP44 had already removed, and left the
stream rows' text ungraded because of it

The journey asserted the appended rows' *count* and not their text, and the comment excused it:
*"They arrive through a different parser. The REST arm's parseLogLine cuts the `<RFC3339> <stream> `
prefix the subresource emits and puts the message in `text`; ws.go's wsParseLogLine cuts only the
timestamp, so its `text` still carries the `stdout ` token."* `internal/api/ws.go:795-797` says the
same thing in the past tense — *"Before WP44 this half cut only the timestamp"* — and the code
confirms it: `wsParseLogLine`'s parseable branch returns `dto.LogLine{Ts: rfc3339(ts), Stream:
stream, Text: msg}` (`ws.go:812`, `:811` since WP70), `msg` the message without the token, from the
same `parseLogLineParts` call the REST arm uses.

A test comment is a claim like any other, and this one cost coverage: it was the stated reason the
journey left the stream rows' content ungraded, so the two parsers' post-WP44 agreement was graded
by Go alone.

**Status: Closed**, by WP70 (wave 24), as an upgrade rather than a correction. The paragraph is
replaced with the current state and the rows are compared as **tiling** — whole copies of the log, an
exact multiple of the tail's length, reading as that log repeated. Not `===` against
`slice(lines.length, 2 * lines.length)`: the page's own reconnect (`web/src/pages/Logs.tsx:129-133`,
three seconds after the socket closes) legitimately appends another copy, and exact equality would
fail on correct behaviour. Batching is not the overshoot the old comment meant — the 250 ms pump
window decides *when* rows arrive, not *how many*. Tiling still catches a frame duplicated inside one
copy. `Text: msg` → `Text: text` kills both the Go table test and the new assertion.

Placed here rather than in section 4 or 6, where the brief put it: the entry's subject is a stale
citation, which is this section's class, and it is one of four entries WP70 closed in a single
commit — the other three (F34, F35, F39) are already placed. F39's entry in section 4 carries the
cross-reference.

---

## 9 · WP96's post-merge review (wave 39, M7)

Seven entries, all from one review, and all of them found **after** the merge they describe. WP96
(`internal/store/postgres.go` and its test pair) merged at `d0cd1a4`; the `reviewer` pass over
`git diff 3b20204..2cfee87` ran afterwards and returned these. That ordering is the reason this
section exists separately rather than as rows in section 1: the entries are not citations of
docblocks, they are a review's verdict on a diff, and the diff is already on `main`.

The severity labels are the reviewer's own. The `decision-score` route the global rules prefer for
grading was unavailable — `mcp__halogen-npu__decide` is not in the reviewer's toolset — and the
reviewer said so rather than substituting a gateway call for a measured grade. Two of the seven are
**major**; the other five are one line each.

**Why six of the seven went to WP99 rather than to their own package.** All six live in
`memory.go`, `postgres.go`, and `schema.go` — the three files WP99's wave-40 brief already lists as
its own, and the three it is editing right now. A fix folded into a pass that is already in the file
costs one commit; the same fix as its own package costs a worktree, a branch, a merge, and a second
read of 862 lines. F83 is the exception precisely because it is *not* in WP99's list:
`internal/api/probes.go` is WP101's half of wave 40 and `30-deployment.yaml.tmpl` is the render
triangle's, so fixing it now would put the main session inside a package a running agent owns. It
stays open and unassigned until wave 40 merges.

### F80 — `MemoryTerminalSessions.List` returns the same session repeated when `namespace == ""`

The inner scan that advances `i` is guarded by `namespace != ""`, so with an empty namespace `i` is
never decremented and every slot of `out` is filled with `s.sessions[len-1]`. Two sessions in the
store, `List(ctx, "", 0, "")` → `[term-b, term-b]` with `total == 2`; the Postgres driver returns
`[term-b, term-a]` for the same call, pinned at `postgres_integration_test.go:300`. With one session
it looks correct, which is the whole reason it survived.

> **Pointed at by** `internal/store/memory.go:845-852` (WP96, merged `d0cd1a4`) — the reviewer's
> finding 1 of 7, *major*: "the inner scan that advances `i` is guarded by `namespace != ""`, so with
> an empty namespace `i` is never decremented and every slot of `out` is filled with
> `s.sessions[len-1]`."

**Status: Closed**, by WP99 commit `2ed442e` (merged `5f4b98a`) — assigned to WP99 in flight. Prescribed fix: mirror
`MemoryConfigHistory.ListRevisions` (`memory.go:464-478`) — collect `matching` by iterating in
reverse with a `continue` filter, then `return matching[offset:end], total, nil` — which also removes
the O(n) inner scan. The generalisation the entry records is that every paginated memory list needs
a `namespace == ""` case pinned, because that is the shared shape of the bug.

### F81 — `terminal_sessions.name` is `UNIQUE` in the DDL and only one of the two drivers obeys it

`PostgresTerminalSessions.Put` uses `ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name`, which
cannot satisfy a `name` unique constraint. Renaming a session to a name another row holds: Postgres
raises raw `23505` with no sentinel, so a handler cannot `errors.Is` it, and memory renames in place
and returns nil. Recreating a deleted tmux session under a fresh id while the old row lives:
Postgres errors, memory stores a second row with the same name.

The same class is **latent in `users`** — `schema.go:69` makes `username` unique while
`MemoryUsers.index` (`memory.go:584`) is keyed on id only. It stops being latent the moment WP99 adds
`UsersRepository.Upsert`, which is this wave's own deliverable, so WP99 inherits it and fixes it in
the same pass.

> **Pointed at by** `internal/store/postgres.go:705-708` with `internal/store/schema.go:71` — the
> reviewer's finding 2 of 7, *major*: "`terminal_sessions.name` is `UNIQUE`, but `Put` only handles
> `ON CONFLICT (id)` — memory allows duplicate names, Postgres rejects them."

**Status: Closed**, by WP99 commit `2cb432f` (merged `5f4b98a`) — assigned to WP99 in flight. The ruling the entry records is that `schema.go:28-29`
declares the DDL to be the spec for these record types, so the resolution is that memory must refuse
the duplicate — not that the constraint should be dropped. Fix: a `byName` index beside `index` in
`MemoryUsers`, and `*pgconn.PgError` 23505 mapped to a wrapped sentinel in
`PostgresTerminalSessions.Put` the way `AppendRevision` does at `postgres.go:457-460`.

### F82 — the boot-time schema apply borrows a probe's timeout

`DefaultPingTimeout` is named and documented for `Ping`; `OpenPostgres` reuses its 2s for the schema
apply, which on a cold start includes the first TCP+TLS+auth connect. During a cnpg switchover the
connect alone exceeds 2s and the process exits naming the *schema* for a *connect* problem, with the
pool closed behind it — so the operator reads a DDL error and inspects the DDL.

> **Pointed at by** `internal/store/postgres.go:96` with `internal/store/schema.go:20-22` — the
> reviewer's finding 3 of 7, *minor*: "Two different budgets share one value: a probe's 'must not
> hang' bound and a boot-time DDL apply that includes the first TCP+TLS+auth connect."

**Status: Closed**, by WP99 commit `ee98e59` (merged `5f4b98a`) — assigned to WP99 in flight. Fix: a separate `DefaultSchemaTimeout` (10–30s) in
`schema.go`. `Open` is a boot path, not a probe, and should not inherit a probe's budget.

### F83 — `/readyz` may spend 2s pinging while the readiness probe's timeout is kubelet's 1s default

The handler's budget is longer than the probe's patience: a store ping that takes 1–2s answers 200
*after* kubelet has already recorded a timeout, and after `failureThreshold: 6` at `periodSeconds: 10`
the pod leaves the Service while the process is healthy. The second direction is worth naming:
`db.PingContext` needs a connection from a pool capped at `DefaultPoolSize = 10`, so ten concurrent
slow queries make every pod report `not_ready` over a perfectly healthy Postgres — readiness now
measures API concurrency as well as store health.

> **Pointed at by** `internal/api/probes.go:48-57` with
> `deploy/templates/30-deployment.yaml.tmpl:119-125` — the reviewer's finding 4 of 7, *minor*:
> "`/readyz` now spends up to 2s pinging, but the readiness probe's `timeoutSeconds` is unset (kubelet
> default 1s)."

**Status: Closed, by `165ad72` (main).** Fixed on the probe rather than in the handler:
`timeoutSeconds: 3` on the readiness and startup probes, so the probe's patience exceeds the
handler's own `DefaultPingTimeout` instead of racing it. The nil-guard WP96 added is correct on
its own terms (`Deps.Store` is an interface, `Memory.Ping` never derefs its receiver,
`OpenPostgres` never returns a non-nil-nil pair, so there is no typed-nil panic), and liveness at
`/healthz` is correctly untouched — a Postgres outage drains pods without restarting them. Two
things worth recording against the fix. It needed no Go change at all, so the plan's note that it
had to wait for WP101 was wrong: `internal/api/probes.go` was never the file to edit, the probe
timeout is a field on the manifest. And the finding's second half is not fixed here —
`db.PingContext` needs a connection from a pool capped at `DefaultPoolSize = 10`, so ten
concurrent slow queries still starve readiness into `not_ready` over a healthy Postgres. That
coupling (readiness measuring API concurrency as well as store health) rides to M11, where the
broker design is what has to answer it.

### F84 — `ListBySession` drops the tiebreak the `seq` columns exist to provide

`schema.go:40-43` states that the `seq` columns exist so two events in the same second must not make
"newest first" ambiguous, and four of the five list queries honour it with `ORDER BY seq DESC`
(`postgres.go:371, 489, 584, 769`). This one uses a non-unique timestamp alone, so two leases issued
in the same second come back in a planner-dependent order. Not a pair-divergence — memory's
`sort.SliceStable` over a map-derived slice is equally arbitrary on ties — so it is the determinism
gap the DDL comment promises and the query does not deliver.

> **Pointed at by** `internal/store/postgres.go:243` with `internal/store/schema.go:40-43` — the
> reviewer's finding 5 of 7, *minor*: "orders by `issued_at DESC` alone — the one list that breaks the
> `seq` ordering rule the schema states as its own rationale."

**Status: Closed**, by WP99 commit `5ddec84` (merged `5f4b98a`) — assigned to WP99 in flight. Fix: `ORDER BY issued_at DESC, seq DESC`.

### F85 — the DSN parse error prints the password

`fmt.Errorf("store: parse postgres url %q: %w", truncate(cfg.URL, 64), err)` — for
`postgres://cmxweb:<password>@host:5432/db` the first 64 characters contain the whole secret, and
this error is returned from `store.Open` → `buildDeps` → `serve` and printed at startup. The DSN comes
from a Secret reference, so the log line is the leak path. This is the same reason wave 39's `db:`
block in `10-config.yaml.tmpl` references the DSN by path instead of inlining it; the fix is the
code-side half of §8.2's "secrets are referenced by path, never by env". `Ping`'s error at
`postgres.go:133` is fine — pgx's connect error carries `host=`/`user=`, not the password.

> **Pointed at by** `internal/store/postgres.go:69` — the reviewer's finding 6 of 7, *minor*: "The
> DSN parse error embeds the password."

**Status: Closed**, by WP99 commit `de69a12` (merged `5f4b98a`) — assigned to WP99 in flight. Fix: name host and database only, or use
`cc.Host`/`cc.Database` after `ParseConfig`.

### F86 — the regex beside the `::timestamptz` cast is a shape guard, not a parse guard

`'^[0-9]{4}-[0-9]{2}-[0-9]{2}[Tt]'` accepts `2026-13-45T00:00:00Z`; the `::timestamptz` cast then
raises `22P02` and aborts the whole `List`, while memory's `matchAudit` (`memory.go:332-335`) simply
skips the row. Because the column is plain TEXT, `Append` accepts the malformed value — so one bad
insert poisons every windowed audit read afterwards, which is the failure mode `postgres.go:392-394`
claims the guard removes. The integration suite only covers `At: "yesterday-ish"`, which the regex
does reject.

> **Pointed at by** `internal/store/postgres.go:412-415` with `internal/store/memory.go:332-335` —
> the reviewer's finding 7 of 7, *minor*: "The regex beside the `::timestamptz` cast is a shape guard,
> not a parse guard."

**Status: Closed**, by WP99 commit `8e4c427` (merged `5f4b98a`) — assigned to WP99 in flight. Fix: wrap the cast in
`CASE WHEN "at" ~ '…' THEN "at"::timestamptz >= $N ELSE FALSE END`, which guarantees the cast is
evaluated only for rows that passed the test — unlike `AND`, whose evaluation order the docs do not
fix. On PG 16+, `pg_input_is_valid("at", "timestamptz")` is the exact predicate.

### The finding underneath the seven

WP96 added 408 lines to `memory.go` — three whole new repositories — and **zero tests for them**. The
entire `memory_test.go` diff touched `TestOpenDrivers` and the go.mod test, and `MemoryUsers`,
`MemoryNamespaceGrants` and `MemoryTerminalSessions` have no test references anywhere outside
`memory.go` itself. F80 is what that looks like: a bug that is invisible with one session and obvious
with two, in a function nobody called. The reviewer's verdict was *fix-then-ship* — the merge stands,
nothing here is a revert — and the correction it asks for is not only the seven fixes but the test
pair that should have existed on day one.

---

## 10 · WP101's post-merge review (wave 41, M8)

Two entries, both filed rather than fixed, and both by the same ruling: the `reviewer` pass over
`git diff 1acd332..3e7d67d` — M8's tenancy API — returned seven findings, and the review-fix pass
that followed (`wp101-review-fixes`, branch off `2345118`) fixed five of them. Two did not earn a
fix: one because the codebase already answers the same way elsewhere and a behaviour change would be
its own decision, one because the fix is not small on the files the pass owns. They sit here so the
next reader does not mistake either for an oversight. The severity labels are the reviewer's own;
both are *minor*.

### F87 — `handleUserNamespaces` declares `limit` and `cursor` and applies neither

The spec row declares both parameters — openapi.yaml's `listUserNamespaces` carries
`#/components/parameters/Limit` and `#/components/parameters/Cursor` (x-index row 41) — but the
handler never reads them: it answers `ListForSub` in full and sets `NextCursor: null` via
`dto.NamespaceListResponse`'s zero value. A client paging the grant list gets the whole set on the
first page and a null cursor, which the §1.6 pagination contract elsewhere in the API does not
promise. This is the existing `handleUserTokensList` precedent exactly — the tokens list also
filters the full `tokens.Tokens()` slice and never reads the parameters — so the divergence is not
new and is consistent across both §9.2 list routes; the ruling on WP101's review-fix pass was to
**record it here rather than change behaviour**, a page shape for the grant list being a decision
of its own, not a side effect of a review pass.

> **Pointed at by** `internal/api/users.go:262` with `api/openapi.yaml`'s `listUserNamespaces`
> parameters (x-index row 41) — the reviewer's finding 6 of 7, *minor*: "declares Limit/Cursor in
> the spec but applies neither, returning the full set with NextCursor null — matching the
> handleUserTokensList precedent."

**Status: Closed** — `c4b3dab` on `wp8788-pagination`, merged at `1f5cc17`. The ruling this entry
recorded was "both §9.2 list routes or neither", and the fix takes both: one `pageSlice(req, total)`
helper in `internal/api/users.go`, built from the existing `limit()`/`cursor()` helpers, applied to
`handleUserNamespaces` and `handleUserTokensList` alike — the sessions-list idiom, no second
pagination dialect. `api/openapi.yaml` and `dto.go` are untouched because the parameters were already
declared, so there is no spec change and no regeneration; `docs/api.md` §9.2 now states the behaviour
for both bullets. The backward-compatible half holds: no `?limit=` answers the full set with a null
cursor, exactly the pre-F87 answer. `TestUserNamespacesPagination` pins default, page+cursor, the
tail's null cursor, past-the-end, and the malformed-cursor 400; `TestUserTokensPagination` walks the
id-sorted set across pages and asserts no overlap and no gap.

Two of my three merge-verification mutations bit (the malformed cursor, and the author's own four
all bit); the survivor is **F112** — the default case seeds three grants, so a default cap of 50
passes. The guarantee is true and unprotected.

### F88 — the users list's `User.namespaces` projection is an N+1 over the grant table

`handleUsers` loops the page's rows and calls `namespacesOf` per row — one
`store.Namespaces().ListForSub` per user, per request — so a 100-row page is 1 list query plus 100
index scans of the same table. The grant rows it reads are exactly the rows
`auth.Config.Grants` reads per request and `login.go` seeds at first login, so the cost lands on
the busiest read in the package. `namespacesOf` swallows the `ListForSub` error into `nil`
("nothing granted"), which makes a transient store failure read as a user with no grants rather
than an error — the same swallow the review's finding E fixed on the write side. The fix is not
small on the files the review-fix pass owns: it needs a bulk fetch (by sub set, or a join on the
users read) on `NamespacesRepository`, so it touches both drivers in `internal/store` plus the
interface — a cross-driver repository method, not a handler edit. Filed next to F87 rather than
folded into a pass whose owned files are the API half of the table.

> **Pointed at by** `internal/api/users.go:120` with `internal/api/users.go:141` (`namespacesOf`) —
> the reviewer's finding 7 of 7, *minor*: "one ListForSub per row — an N+1 the per-request grant
> resolution next door does in one query."

**Status: Closed** — `11f4e76` on `wp8788-pagination`, merged at `1f5cc17`. `ListForSubs(ctx, subs)
(map[string][]NamespaceGrant, error)` on `store.NamespacesRepository`, both drivers: memory is one
pass under one read lock grouped by sub with each set sorted, postgres is a single
`WHERE sub = ANY($1) ORDER BY namespace` grouped on the way out, and an empty sub set never reaches
the database. `handleUsers` fills the whole page's projection from the one call; `namespacesOf`
survives for the single-row reads (`rowUserDTO`, the role write) and both share a new `grantNames`
projection. `TestUsersListGrantsComeFromOneBulkRead` counts the reads — 1 bulk, 0 per-row — because
the per-row loop and the bulk read are response-identical on a healthy store, so a call-count test is
the only shape that can see the N+1 return.

The error policy F88 asked to be decided: **degrade, don't fail**. A failed bulk read answers empty
namespaces and logs a `logx` warn carrying the error and the page size. That is the read surface's
own existing rule — the comment `namespacesOf` already carried, "one bad grant lookup must not take
the whole table down" — and what F88 objected to was the *silence*, so the fix adds the log line
rather than a 500. The swallow that made a transient failure read as "no grants" is now a loud one.

Mutation-proven on both halves (per-row revert and dropped rows each fail the call-count test). The
survivor is **F111** — the postgres `ORDER BY namespace` is pinned by no test, while the memory
driver's sort is pinned by its own, so the two drivers can diverge with a green suite.

---

### F89 — the seeded user row carries a minted id, so the user route family 404s on it

`cmd/cmxweb/main.go`'s local-user seeding built `store.User{…}` without `ID`, so `MemoryUsers.Upsert`
minted `u_<8hex>` for every Secret-seeded account — while the comment above the literal claimed "the
ids resolve from the usernames so a row keeps its identity across restarts." Consequences in any real
deployment: `GET /api/v1/me` says `"alice"`, `GET /api/v1/users` says `"u_1a2b3c4d"` for the same
account; `GET /api/v1/users/u_1a2b3c4d/tokens` returns `[]` because token owners are usernames; and
`PUT /api/v1/users/alice/role` 404s, because `userByID`'s lowercase retry is skipped when the
username is already lowercase. The suite could not see it: `internal/api/users_test.go` pins the
fixture's row id and sub to the username, so the two id shapes never diverge under test.

> **Pointed at by** `cmd/cmxweb/main.go:299` — the reviewer's finding A of 7, *blocker*, on the
> WP101 review pass over `1acd332..3e7d67d`.

**Status: Closed**, by `ded1e5a` (main) — fixed on `wp101-review-fixes` as commit `6fb776a`: the
literal sets `ID: u.Username`, which is what its own comment always claimed and what both
`handleMe` and every `internal/api` fixture assume. The fix was deliberately not made in
`userByID`, which would have left `handleMe.id` and `handleUsers[].id` disagreeing. Verified on
the merged tree and mutation-tested by the orchestrator: dropping the `ID` field fails exactly
`TestSeededRowsCarryTheUsernameAsTheirID`.

---

### F90 — `seedUser` reverts `handleUserRole`'s write on the target's next login

`login.go`'s `seedUser` built the row with `Role: store.Role(sub.Role)` — the claim-derived role for
OIDC, the Secret-declared role for local — and the preserve block copied `DisplayName`, `Email`,
`PasswordHash` and the `Source`→`both` promotion, but not `Role`. An admin demotion via
`PUT /api/v1/users/{id}/role` was therefore silently undone the next time that user logged in,
contradicting the contract the same diff edited: `docs/api.md`'s "freeidp group claims … propose a
default; the stored role overrides."

> **Pointed at by** `internal/api/login.go:237` — the reviewer's finding B of 7, *major*, on the
> WP101 review pass over `1acd332..3e7d67d`.

**Status: Closed**, by `ded1e5a` (main) — fixed on `wp101-review-fixes` as commit `2eb32c5`: the
preserve block carries `existing.Role` into `row.Role` when a row exists, so the claim is a default
only at a first-ever login. The test demotes via `PUT /users/{id}/role`, logs the user in again,
and asserts the demotion holds.

---

### F91 — `seedUser`'s preserve block misses `u_xxx`-keyed rows, and the OIDC login blanks the local hash

The preserve block resolved the row with `st.Users().Get(ctx, sub.ID)`, which only finds a row whose
id *is* the subject id. With F89's minted ids the seeded row is keyed `u_xxx` with `Sub` empty, so
the block was skipped for every local login and for every OIDC login over a Secret-seeded account.
For the OIDC case the damage compounds: `source` is `"oidc"` so the local branch does not run,
`row.PasswordHash` stays empty, and the `Upsert` collision retry then writes `""` over the stored
bcrypt hash — an account's OIDC login erases its local password. The `"both"` merge `docs/api.md`
advertises was unreachable on that path, and the `row.Source != "both"` guard was dead.

> **Pointed at by** `internal/api/login.go:251` — the reviewer's finding C of 7, *major*, on the
> WP101 review pass over `1acd332..3e7d67d`.

**Status: Closed**, by `ded1e5a` (main) — fixed on `wp101-review-fixes` as commit `6ae66ce`: the
row is resolved by both keys before it is built, and `Source`/`PasswordHash`/`Role` seed from it.
F89 and this entry are the same defect seen from two files — A makes the lookup work, C makes the
merge correct; both landed. The test keeps a local-seeded account's `PasswordHash` across an OIDC
login and asserts `source: "both"`.

---

### F92 — `?namespace=` on the sessions list is documented, absent from the spec, and inert for admins

`docs/api.md` added the `namespace` query parameter to §4.1's Params line, but `api/openapi.yaml`'s
`listSessions` parameter list carries no such component — the prose declared a parameter the spec did
not, and the spec is the authoritative copy the DTO is generated from. In code the 403 check and the
pod filter both sat inside `if scope != nil`, and `sessionScope` returns `nil` for admins, so an
admin passing `?namespace=ade-sandbox` received pods from every namespace while the documented
reading says one.

> **Pointed at by** `internal/api/sessions.go:90-111` with `api/openapi.yaml:490-495` — the
> reviewer's finding D of 7, *major*, on the WP101 review pass over `1acd332..3e7d67d`.

**Status: Closed**, by `ded1e5a` (main) — fixed on `wp101-review-fixes` as commit `ba98732`:
declared as a component on `listSessions`, `dto.go` regenerated, and the filter applied when `scope`
is nil too, so the parameter means one thing for admins and members alike.

---

### F93 — the grant PUT writes the untrimmed namespace, and swallows the re-assert read error

`handleUserNamespacePut` validated `strings.TrimSpace(body.Namespace)` but wrote the raw
`body.Namespace`, so `{"namespace": " cmux-u-bob "}` granted a namespace with the spaces intact —
the validated value and the written value were different strings. And the held-grant lookup's
`if existing, err := …; err == nil` swallowed the error: a transient `ListForSub` failure left
`grantedAt` zero and `Put` stamped a fresh clock — the exact rewrite `docs/api.md`'s "a re-assert
preserves the original `grantedAt`" promises will not happen. The sibling DELETE propagated the same
error via `WriteAuthError`, so the two write routes of the family disagreed.

> **Pointed at by** `internal/api/users.go:319` and `:327` — the reviewer's finding E of 7,
> *minor*, on the WP101 review pass over `1acd332..3e7d67d`.

**Status: Closed**, by `ded1e5a` (main) — fixed on `wp101-review-fixes` as commit `1fdfd38`:
normalised once into `ns`, used for check and write, and the read error propagates the way the
DELETE's does. Mutation-tested by the orchestrator: writing `body.Namespace` untrimmed again fails
exactly `TestUserNamespacePutTrimsTheNamespace`.

---

### F94 — `seedUser` ran above the `Sessions == nil` guard: a 501 login still wrote

At both mint paths the seeding call sat above `if r.deps.Auth.Sessions == nil { notImplemented;
return }`. A deployment with `Store` configured and `Sessions` unset answered 501 — and still upserted
the user row and wrote the grant: a mutation from a request that reported "not implemented".

> **Pointed at by** `internal/api/login.go:94` and `:148` — the reviewer's finding G of 7, *minor*,
> on the WP101 review pass over `1acd332..3e7d67d`.

**Status: Closed**, by `ded1e5a` (main) — fixed on `wp101-review-fixes` as commit `e18c99c`: the
call sits below the guard at both mints. Mutation-tested by the orchestrator: moving it back above
the guard fails exactly `TestFiftyOneLoginWritesNothing`.

> **The review pass as a set.** Seven findings — one *blocker*, three *major*, three *minor* — and
> the seventh was split into **F87** and **F88** when the fix pass filed it rather than fixed it.
> All seven merged together in `ded1e5a`, six commits on `wp101-review-fixes`, one per finding —
> the pattern WP99 used for WP96's. What none of the gates caught: build, suites, lint, and the
> package's own mutations were all green on `3e7d67d` before the review began. The suite could not
> see F89 because it pins the fixture's id shapes; could not see F90/F91 because `seedUser` had
> gained its tests one wave late; could not see F92 because the spec gate grades `dto.go` against
> `openapi.yaml`, never `api.md` against either. The register's third review-derived pass in six
> waves.

---

### F96 — the pen proof suite went red at `3e7d67d`, and `make lint` does not run it

`go test ./...` failed on `main` from the WP101 merge onward:
`TestF02_OpenRedirectAndAdminSessionFromUnsignedToken` asserted `GET /api/v1/users` with the
forged admin session = 200 and got **501 — "handler not implemented (M2 scaffold)"**. WP101 moved
`handleUsers`' read from `auth.LocalUsers` onto `store.Users().List`, and the proof harness built
its router with `api.Deps{Auth: …, Kube: …}` and **no `Store` at all** — every one of the harness's
four `api.Deps` literals carried none. With a nil Store the route answers the scaffold guard, so
the proof asserted the privilege gained reached a route that answered 501 instead of 200, and the
proof was vacuous rather than failing loudly.

It stayed invisible because **`make lint` does not include `go test ./...`** — that is the separate
`test:` target. `lint-go` runs the linter over the tree, `coverage-check` grades the component
matrix, and none of them executes the proof suite. So the one gate that catches a handler moving
under a test fixture is the one gate nobody had run since M8 started.

Two things make the entry worth keeping beyond the fix. The detection was not a failing gate: it was
a **number that moved** — the api suite ran 17.66s against the pre-wave tree's 4.7s, which sent a
bisect that found WP104's start-polling regression (F95) and then the whole-tree run that found
this. And a report's "not mine" claim needed checking against `main`, not against its own branch:
the WP106 agent verified F96 reproduced on clean `40836e9` and filed it as pre-existing, which was
true of its branch and false of the tree — it passes at `1acd332` and fails at every commit from
`3e7d67d` on.

> **Pointed at by** `go test ./...` on `94b7885` — found while gating the WP103 merge, the first
> full-tree run since M8's first package landed.

**Status: Closed** — fixed by the commit carrying this entry. `proofStore(t, cfg)` seeds the users
table the way `cmd/cmxweb`'s `buildDeps` does, one row per local user with the row id equal to the
username (F89's shape), and all four `api.Deps` literals pass it. The proof suite is green again:
`go test ./pen/... -count=1` ok, and `go test ./...` exit 0 across the whole tree. Mutated at its
own site by dropping the `Store:` — F02 fails with the same 501 and the same envelope, which is
what proves the fix load-bearing rather than incidental.

---

### F97 — the exec hub's resume grammar rejects the only token the front end has

`wsValidResumeToken` (`internal/api/ws.go:1280`) admitted one prefix: `rt_`, the live path's
per-state token. But M10's exec hub mints its session identity as `store.NewID("ts")`
(`exechub.go:311`) — the pid the exec frame carries and the `TerminalSession.id` `/api/v1/terminals`
answers. The front end's only handle to a terminal is that row id, so a reload dials
`?resume=ts_…`, and the §13.1 shape check closes it **4402 before `wsExecResolve` ever sees it**.

The requirement this broke is M10's headline — the terminal "should persist, reattach on page
reload" — and neither test layer could see it: vitest stubs the socket, and the e2e fake answers
LIST/GET/watch only with no `pods/exec` bridge at all (the wave spec's C6, whose journey 19 is the
package that would have carried it). The terminal did still reattach, **by accident**: the front
end's 4402 handling drops the token and dials bare, `byKey` hits, and the socket rejoins through the
(subject, machine) key-join. So persistence survived on a fallback while §13.1's resume protocol —
the thing M10 was built to generalize — never once engaged for exec.

> **Pointed at by** the WP107 agent's own report, which flagged its 4402 handling as an addition
> beyond the spec's three singled-out items and named the shape check as the reason; confirmed
> against `internal/api/ws.go:1280-1284` and `internal/api/exechub.go:311`.

**Status: Closed** — the commit carrying this entry. The grammar admits both ids the server can
mint, and the hub registers the row id as a second key into `byToken` so a `ts_` resume resolves
through the documented branch instead of the accident. `TestExecHubRowIdResumeIsNotRejected` guards
it, and its mutations say precisely which halves matter: restoring the one-prefix check fails the
grammar assertion, and dropping the row-id key from `remove()` fails the leak assertion. **The
registration half is the one a mutation cannot see** — unregistered, `byToken[ts_…]` misses and falls
to `byKey`, resolving to the same live session, so the key-join masks it exactly as the fallback
masked the original bug. It is hygiene: without it `byToken` accumulates dead row ids for the life
of the process. The load-bearing half is the grammar.

---

### F98 — the page's resume token names a row the hub never minted, so the resume protocol still never engages

Two independent minters write `ts_` rows for one attach. `POST /api/v1/terminals`
(`internal/api/terminals.go:77`) mints row **A** and the SPA persists **A** in `sessionStorage`
(`web/src/pages/TerminalPage.tsx:65-75`). The first `/ws/exec` attach has `wsExecResolve`
(`internal/api/exechub.go:310-325`) mint row **B** — `sess.id = store.NewID("ts")`, `byToken[B]` —
and the exec frame's `pid` is **B**. Nothing links A to B: `wsExecResolve` never looks up an
existing row, and the page's only handle is the one the hub doesn't know.

F97 fixed the grammar; this is the identity. Post-F97 the reload dials `?resume=A`, the grammar
admits it, `byToken` misses, and the socket falls to the `(subject, machine)` key-join — the same
fallback, one branch later. M10's headline ("persists across a reload via the resume token") still
runs on the fallback, and row **A is a phantom that nothing ever deletes**: no `deleteTerminal`
consumer exists in the SPA, and `terminals.go`'s own docblock forbids exactly this — *"a row
without a session and a session without a row are both lies."* Every machine the user opens a
terminal on accumulates one permanent lie, plus one hub row per shell exit.

> **Pointed at by** the WP107 post-merge review, finding 1 of 11, *major* — confirmed against
> `terminals.go:77-101`, `exechub.go:283-345`, and the absence of any `TerminalSessions().Get` in
> `exechub.go`.

**Status: Closed** — the commit on `wp107-web-fixes` carrying F98 (the merge names it). The hub is
now the sole minter: the SPA's resolve effect lists `/api/v1/terminals` for cross-tab consistency
and never POSTs; `Terminal` reports the exec frame's pid through a new `onSession` prop, and
`TerminalPage` persists *that* in sessionStorage — so the page's token is the hub's own `sess.id`,
which makes F97's `byToken` row-id registration load-bearing for the first time. The first dial
goes bare, the mount's reconnects carry the minted pid, and `POST /terminals` stays as documented
API surface the SPA simply does not call. Row A is gone as a class: nothing mints it, nothing needs
to delete it. Mutated at its own site by restoring the POST branch — the pid-persistence test in
`TerminalPage.test.tsx` fails (the POST reappears and the frame-pid contract breaks).

---

### F99 — Terminal's reconnect is close-code-blind: permanent failures retry every 3s forever

`web/src/components/Terminal.tsx:137-151` re-dials on **every** close code except the local `ended`
flag. The hub closes with 4401 (no subject), 4403 (exec denied), 4409 (the §14 session cap), 1000
after an `exec_failed` frame, and 1006 when `GetPod` 404s *before the upgrade* — every one of them
permanent from the client's side, and every one retried into the ground. There is no `onerror`
handler. A member without the exec role gets "reconnecting in 3s" against a permanent 4403,
overnight. The model file the diff cites does it right: `state/live.ts:126` — `if (ev.code === 4403)
return;`.

> **Pointed at by** the WP107 post-merge review, finding 2 of 11, *major*.

**Status: Closed** — the commit on `wp107-web-fixes` carrying F99 (the merge names it).
`onclose` now reads the code: 4401/4403/4409 print the hub's reason and stop (the
`state/live.ts` 4403 model), a 1006 whose dial never opened — `onerror` marks the failed
dial, `everOpened` says no socket of this mount ever connected — prints "the machine is
gone" once, and a 1006 after a real session is still a drop that reconnects. The
`ended`-flag behaviour is untouched. Mutated at its own site by restoring the
retry-everything close handler — the 4403 and machine-gone tests fail (the stub re-dials
and the terminal loops "reconnecting in 3s").

---

### F100 — the tear-down removes the store row on any non-throwing outcome, including an unconfirmed plan

`web/src/pages/Machines.tsx:71-90` discards the confirm leg's result: if the replay ever answers
`DryRunResponse` instead of executing (a proxy stripping `?confirm`, a server ignoring it), no
exception is thrown, the machine is still running, and the UI has removed the row and toasted
"Tore down". The grant panel's `runWrite` keeps the final result and toasts `(dry run)` when the
action never executed; this doesn't. No resync either — a machine gone but still listed, and a
second click answers `not_found`.

> **Pointed at by** the WP107 post-merge review, finding 3 of 11, *major*.

**Status: Closed** (result-keeping half) — the commit on `wp107-web-fixes` carrying F100 (the
merge names it). The teardown keeps the final leg's result: the row leaves the store only when
`!isDryRun(result)`, and a plan arm that comes back twice keeps the machine, closes the panel and
toasts "(dry run)" — the `runWrite` pattern. Mutated at its own site by discarding the second
leg's outcome (the pre-fix shape) — the F100 test fails: the machine vanishes from the fleet while
nothing executed. The resync half is F101's own entry and commit.

---

### F101 — a torn-down machine comes back: the live stream re-snapshots through the Terminating window

`live.ts:146` and `live.ts:91` replace `machinesStore.items` wholesale, and `DestroyMachine`
deletes the StatefulSet while the pod lingers in `Terminating` for seconds to minutes. Tear down →
a `listSessions` in that window → the terminating pod is back in the list → the machine returns, the
toast is gone, and "Tear down" is clickable for a second 204. The comment at `Machines.tsx:79-81`
claiming the live stream won't re-snapshot is false.

> **Pointed at by** the WP107 post-merge review, finding 4 of 11, *moderate*.

**Status: Closed** — the commit on `wp107-web-fixes` carrying F101 (the merge names it). The
teardown now resyncs the machines store after the executed delete — the grant panel's
refetch-after-write — but filters the torn-down id from the fresh list: `DestroyMachine` deletes
the StatefulSet while the pod lingers in `Terminating`, and a list in that window still lists the
machine, so refetch-and-trust blindly would restore it. The false comment ("the live stream will
not re-snapshot it") is gone, replaced by the window's honest shape and the residual it leaves
(a later live snapshot can still surface a Terminating pod until §13.1 carries a delete delta —
noted in the code, not solved here). Mutated at its own site by resyncing without the filter —
the F101 test fails: the machine returns with the toast gone.

---

### F102 — in-place navigation dials machine A's token against machine B, and the hub never checks the machine

The page does not remount when only `:name` changes; `token` is seeded once and React runs the
child's effect before the parent's, so one commit produces `/ws/exec?session=B&resume=<A's ts_>`.
And `wsExecResolve` checks `s.owner.ID == sub.ID` but **never that the session's machine matches
the requested pod** (`exechub.go:286-291`), so the token resolves to machine A's session: the socket
attaches to the wrong machine's tmux, prints "rejoined · session <A>" on B's page, and the audit row
carries A's pid under B's attach. Same subject, so not privilege — but a wrong-terminal attach and a
wrong audit row.

> **Pointed at by** the WP107 post-merge review, finding 5 of 11, *moderate*.

**Status: Closed** — the commit on `wp107-web-fixes` carrying F102 (the merge names it). Both
halves landed: `<Terminal key={name}/>` remounts the component on a machine change (`onTokenRejected`
in a `useCallback` keyed on `name`, deliberately not in the dial effect's deps), and the hub's
`byToken` branch requires `s.key == key` — the subject + machine key already computed — so a token
from another machine falls through to the `byKey` lookup for the machine actually dialed.
`TestExecHubResumeTokenDoesNotCrossMachines` is the guard: a valid token from machine A presented
on a dial for machine B must not return A's session. Mutated at its own site by dropping
`s.key == key` — the test fails with B resolving to A's session.

---

### F103 — the wizard's 403 and 409 render a single bare word

`CreateMachine.tsx:74-77` collapses the error to `errorName(e)`, which drops the server's message:
the user sees literally "forbidden" or "conflict" with no way to tell which namespace or which name.
The grant panel hands the whole `ApiError` to `ErrorPanel`. The name is also never validated
client-side, so a space or uppercase gets `validation_failed` rendered as the bare string.

> **Pointed at by** the WP107 post-merge review, finding 6 of 11, *moderate*.

**Status: Closed** — the commit on `wp107-web-fixes` carrying F103 (the merge names it). The
wizard keeps the whole `ApiError` and renders it through the grant panel's `ErrorPanel` — the
server's message beside the code — a 409 renders a link to the existing machine's detail page
(the submitted id, not whatever the field holds after the error), and the name is validated
client-side against the DNS-label grammar before the round trip. Client validation errors are
`ApiError`s with `validation_failed`, so one surface renders all of them. Mutated at its own site
by collapsing the error back to `errorName(e)` — the 403 test fails (the bare word, no message).

---

### F104 — the test comment claims a read-only exec gate exists; it does not

`Terminal.test.tsx:20-22` was rewritten to say the gate "lives in TerminalPage's wrapper as of M10".
It does not: `TerminalPage.tsx:109` renders `<Terminal>` unconditionally and never reads `me.role`.
The "locked arm" is the test file's own wrapper stub. A comment asserting a fix that wasn't made is
how the next wave concludes it's covered.

> **Pointed at by** the WP107 post-merge review, finding 7 of 11, *moderate*.

**Status: Closed** — the gate landed, the comment now matches it: the commit on `wp107-web-fixes`
carrying F104 (the merge names it). `TerminalPage` reads `me.role` from the session store and
renders a notice instead of `<Terminal>` (and the known-hosts paragraph) for read-only users —
the server already drops their keystrokes (OQ-1), so this is UX, not security, and the code says
so. `TerminalPage.test.tsx` pins the page's gate (notice, zero sockets); `Terminal.test.tsx`'s
header comment no longer claims a gate that did not exist — it names where the real one lives.

---

### F105 — `/machines/new` is a reserved segment nothing enforces

`routes.ts` and the route ranking handle it correctly, but the reservation is asserted in a comment
and enforced nowhere: `provision.go:100` validates only `dnsNameish`, which accepts `new`, and a
machine named `new` has its detail page permanently shadowed by the wizard.

> **Pointed at by** the WP107 post-merge review, finding 8 of 11, *minor*.

**Status: Closed** — the commit on `wp107-web-fixes` carrying F105 (the merge names it).
`handleSessionCreate` rejects the reserved set (`reservedSegments` beside `dnsNameish`, one entry
today: `new`) with `validation_failed`, and the wizard's client-side check rejects the same name
before the round trip. `TestProvisionCreateValidatesTheBody` grows the reserved-segment case —
drop the check and it answers 201 — and the wizard test pins the client half. `docs/api.md`'s
row-44 paragraph carries the reservation now that it is enforced.

---

### F106 — the resolve `.find` over a default-50 page mints a new phantom row per reload

`api.listTerminals()` is called with no limit and no cursor follow (`TerminalPage.tsx:65`,
`response.go:37`'s `defaultLimit = 50`). Past 50 rows — which F98 guarantees grow forever — the
`.find` can miss the machine's row and the page POSTs another, pushing the total further past the
boundary.

> **Pointed at by** the WP107 post-merge review, finding 9 of 11, *minor*.

**Status: Closed** — the commit on `wp107-web-fixes` carrying F106 (the merge names it). The
resolve follows `nextCursor` in a bounded walk (ten pages, early-out on found — one request in the
common case). The interaction with F98 is the reason this is a completeness fix and not a
leak fix: F98 removed the POST, so a missed row no longer mints a phantom — it only fails to seed
the token, and the bare dial's key-join still rejoins. The walk makes the seed itself reliable
past the 50-row default page. `TestProvision`-style guard: the page test pins both halves —
found-on-page-one costs one request, and a cursor that never settles stops at the bound.

---

### F107 — "rejoined" never appears after a reload, contradicting the file's own stated intent

`Terminal.tsx`'s `seen` is initialised inside the effect, and a reload is a fresh mount, so the first
frame always prints "attached" — while the header states the label exists so "a user sees continuity
after a reload". The pid carries the continuity correctly; the word contradicts the comment.

> **Pointed at by** the WP107 post-merge review, finding 10 of 11, *minor*.

**Status: Closed** — the commit on `wp107-web-fixes` carrying F107 (the merge names it). Seed
option chosen: `seen` initialises from the resume token, and the label fires only when the frame's
pid *is* the seed — so a reload that rejoins prints "rejoined" (the claim the file always made,
now true), while a stale token under which the hub mints a fresh session prints "attached"
instead of lying in the other direction. Two tests pin both halves.

---

### F108 — three small lies: a missing newline, an unlabelled button, and a nullable that is never null

`Terminal.tsx` lost its trailing newline. Every "Tear down" button shares one accessible name with no
machine identity. And `types.ts:641` types `socket: string | null` while the DTO's `*string` with
`omitempty` makes the key **absent** (`undefined`), never `null` — a lie in the type, unread today.

> **Pointed at by** the WP107 post-merge review, finding 11 of 11, *minor*.

**Status: Closed** — the commit on `wp107-web-fixes` carrying F108 (the merge names it): the
trailing newline is back in `Terminal.tsx`, every Tear down button carries `aria-label` naming its
machine (grid and list, pinned in the page test), and `TerminalSession.socket` is `socket?: string`
— the DTO's `*string` with `omitempty` makes the key absent, never null, and nothing reads it.

---

### F109 — the wizard lands on a name that is not a pod, so the landing page is always an ErrorPanel

`CreateMachine.tsx:128` navigates to `machineRoutes.detail(id)` with the **StatefulSet's** name — the
bare `cmux-wp108-1` the user typed. But a machine materializes as a pod named `<name>-0`, and every
read route in the spine addresses pods (`MachineDetail.tsx:91` calls `api.getSession(name)`, which
resolves `{id}` through `sessionPod`). So the landing page fetches a pod that does not exist and
renders an ErrorPanel: **the wizard's own success path ends on a failure panel**, immediately after
the toast says "Provisioned". Journey 18 already documents this in its own header
(`e2e/journeys/18-provisioning.spec.ts:26-27`) and grades the leg by the URL instead of the page,
which is the tell — the spec had to work around the bug it was testing past.

> **Pointed at by** the WP108 e2e work, which measured the landing and said so in comments rather
> than shipping a fix for a package that owns the wizard. *Important* — it is the first screen a
> user sees after the product's headline action.

**Status: Closed** — candidate **2**, in the spine. `statefulSetPod` (`internal/api/sessions.go`,
beside `ownerStatefulSet`, which it inverts) is the set → pod direction of a convention that was
already written once, and `sessionPod` tries it when the exact name misses, so every `{id}` route —
the fifteen reads, the teardown and the wizard's landing alike — now accepts the name
`POST /api/v1/sessions/{id}` itself takes. Candidate 1 was rejected because it would have left the
write/read asymmetry in place and hard-coded the ordinal at every call site instead.

The 404 discipline the entry asked to be preserved is preserved, not re-derived: the fallback reads
the pod at `<id>-0` and nothing else (no StatefulSet lookup, so it cannot report a set with no
machine), the not-found branch is the bare name's own `notFound(w, req, "session", id)` naming the id
the **caller** typed, and the scope check runs against the resolved pod's namespace unchanged — a
scoped member is 404 for the set's name and 404 for the pod's, never a 403 confirming the set exists.
`TestSessionResolvesStatefulSetName` pins all three arms; mutating the ordinal, the 404's wording and
the scope check each kills it.

docs/api.md §4.2 and openapi's `SessionID` parameter now state that either spelling resolves and the
body answers with the pod's. Journey 18's workaround comment is gone and its landing leg grades the
**page** — the heading is the pod and no `.error-panel` is on screen — which is the mutation's proof:
reverting the spine fix fails that leg at the heading, where the old URL-only leg stayed green.

---

### F110 — "empty takes the template's default" is promised in three places and enforced nowhere

The image field is promised as optional in three places that all agree with each other and none with
the code: `CreateMachine.tsx:10` and `:196` ("empty takes the template's default"), and
`api/openapi.yaml:3381` ("Container image override; empty takes the template's default"). The code
does the opposite — `internal/kube/machine.go:139-142` (`validateMachine`) rejects an empty Image:

```go
if strings.TrimSpace(req.value) == "" {
    return fmt.Errorf("kube: machine %q: %s is required", ...)
}
```

and `handleSessionCreate` (`provision.go:170`) passes `strings.TrimSpace(body.Image)` straight through
with no defaulting, so an empty image reaches validation and answers `validation_failed`. The wizard's
hint and the spec both invite the user to leave the field blank and then reject them for it.

> **Pointed at by** the WP108 e2e work, which read the promise and the validator side by side.
> *Important* — a documented default that the server rejects is worse than no default: the user has
> to reverse-engineer which of the two is wrong.

**Status: Closed** — candidate **2**, the promise made honest. The entry's own reasoning decided it:
`machinetemplates/` was checked and carries no image. Both `cmux.yaml.tmpl` and `orca.yaml.tmpl` hold
a bare `__IMAGE__` placeholder and nothing else, and no file in the repo names a machine image at
all — so candidate 1's per-template default would have been a registry reference this repo invented
and pinned in Go, an undocumented default traded for a documented one.

Four sites agree now, plus a fifth the entry did not list. `api/openapi.yaml` declares
`required: [namespace, image]` — `namespace` joins because `provision.go` already required it and the
schema never said so, and leaving it out would have swapped one disagreement for another in the block
being corrected; `internal/api/provision.go` validates the image at the boundary in §1.3's shape
(422 `validation_failed`, an issue naming `image`) rather than letting it fall through to
`validateMachine`'s unfixable "kube: machine …: Image is required", which keeps rejecting blanks as
the kube layer's own backstop; `CreateMachine.tsx`'s hint and header promise no default and its
placeholder is an example image; `web/src/api/types.ts` and `e2e/lib/fixtures.ts` stop repeating the
old sentence. `grep -rn "template's default"` now returns only historical references and one negative
assertion.

`TestProvisionCreateRequiresAnImage` pins the contract in both directions — absent, empty,
whitespace and explicit-`null` bodies answer 422 naming `image` with nothing applied or audited, and
the 201's `After["image"]` carries the caller's trimmed value and no invented one. The wizard's page
test asserts the hint promises no default and the blank never posts; `client.test-d.ts` now has to
carry an image, so a future omission fails to compile rather than 422.

**Addendum — reopened and closed again, the opposite way** (`wp-image-defaults`). The first
resolution's premise was "no image exists anywhere in the repo to default to". That premise expired:
the registry now carries the real machine images, and the ask was to make the newest one the
default. The default exists now, in one place — `internal/kube/machine.go`'s `defaultMachineImages`
(`cmux:v1.0.2`, `orca:v1.0.0`, the newest tags as of 2026-12-28, resolved tag → digest →
`config.created`, not by trusting tag names) — pinned to explicit version tags on purpose: `latest`
would silently change what "new machine" means on every push, and a registry lookup at create time
would add a network dependency and a failure mode to provisioning. Enforcement, not promise:
`machineDefaults` fills a blank `Image` before `validateMachine` runs; `provision.go` applies the
same value through the exported `DefaultMachineImage` so the dry-run's `After["image"]` carries the
image that will actually land; `CreateMachine.tsx` pre-fills the field from a mirror of the map
(`DEFAULT_IMAGES`, the comment names both sides) and follows the runtime toggle while the field
still holds the default. The F110 claims now agree: `openapi.yaml` declares `image` optional with
the default described, `types.ts`'s comment says the same, and the wizard's hint promises the
default instead of denying it. The default rides F138's typed path — `applyDocument` sets it as a
field on the StatefulSet, never as template text — and
`TestApplyMachineDefaultsTheImageToTheTemplateNewest` asserts the applied object through the fake
cluster for both templates, plus that a supplied image still wins.
`TestProvisionCreateRequiresAnImage` became `TestProvisionCreateDefaultsTheBlankImage`: absent,
empty, whitespace and explicit-null bodies now answer 201 with the per-template default in the
plan, and the wizard's pre-fill is pinned with the literal spelled out in the page test.

---

### F111 — the postgres bulk read's ordering is pinned by nothing, so the two drivers can diverge silently

F88's `ListForSubs` sorts on both drivers — memory explicitly (`sort.Slice` by namespace), postgres
via `ORDER BY namespace` in the query — and the two must agree, because the memory driver's order is
what every store-level test has ever seen. Only one side is pinned:

- `TestMemoryNamespaceGrantsListForSubs` asserts `got[0].Namespace == "alpha" && got[1].Namespace ==
  "beta"` against input seeded beta-first, so the memory sort is load-bearing.
- `TestPostgresNamespaceGrantsListForSubsContract` pins the *statement shape* — one call,
  `WHERE sub = ANY($1)`, the sub slice as the single argument — but the recording driver returns
  canned rows in a fixed order, so the test asserts the grouping of whatever order arrived. **Dropping
  `ORDER BY namespace` from the query breaks no test.**

Mutation proven: deleting the `ORDER BY` from `internal/store/postgres.go` leaves `go test
./internal/store/... ./internal/api/...` fully green. The comment in the contract test even concedes
the point — "the round-trip behind it (grouping, the UTC stamp) lives under the integration tag" —
and that integration test skips without a cluster. So on a real postgres the ordering is unverified
*and* unprotected: a future edit that drops the clause ships a users list whose `namespaces` come back
in arbitrary order on postgres and sorted order on memory, with a green suite.

> **Pointed at by** the merge verification of `wp8788-pagination`, mutation M1 of three. *Minor* —
> the code is correct today; the gap is that nothing would notice if it stopped being.

**Status: Closed** — `wp-teststrength`. Both halves, as pointed. (1) `TestPostgresNamespaceGrantsListForSubsContract`
now pins the ordering alongside `sub = ANY($1)`: the bulk query must carry `ORDER BY namespace`,
positioned after the `WHERE` it would be meaningless before. Mutation re-run — deleting the clause
from `postgres.go` — now fails exactly this assertion, and only it, quoting the clause-less query;
before the pin the same mutation left `go test ./internal/store/ ./internal/api/` fully green.
(2) `TestPostgresNamespaceGrantsRoundTrip` (integration-tagged, still skips without a cluster) now
seeds a sub in *non-alphabetical insertion order* — zeta before mike — so a postgres query without
its `ORDER BY` cannot pass by coincidence, and asserts the memory driver handed the identical seed
answers row-for-row in the same order. The text pin's honest limit: it catches a dropped or
displaced clause, not a clause postgres would reject at runtime, and it proves the statement shape,
not the database's execution — (2) is the behavioural counterpart whenever a cluster runs it.

---

### F112 — "no `?limit=` answers the whole set" is unguarded: the test set is smaller than any cap

F87's backward-compatibility claim — "no `?limit=` → full set, null cursor, exactly the pre-F87
answer" — rests on `pageSlice`'s first branch returning `0, total, nil`. The test that should pin it
seeds **three** grants:

```go
seedGrants(t, st, "bob", "ns-3", "cmux-u-bob", "ns-2") // stored order is sorted: bob, ns-2, ns-3
...
if full.TotalCount != 3 || len(full.Namespaces) != 3 || full.NextCursor != nil {
```

Mutation proven: changing that branch to `return 0, min(total, 50), nil` — a default cap, the single
most likely regression for this helper — leaves the whole suite green, because three rows fit under
fifty. The claim is true in the code and enforced nowhere. `TestUserTokensPagination` walks pages and
would catch a *broken* cursor, but its default case has the same small-seed problem.

> **Pointed at by** the merge verification of `wp8788-pagination`, mutation M2 of three. *Minor* —
> same shape as F111: correct today, unprotected tomorrow.

**Status: Closed** — `wp-teststrength`. The stronger half, as suggested: `TestUserNamespacesPagination`
now seeds 57 grants past its three-row mechanics phase — 60 total, past any plausible default cap —
and requires the no-`?limit=` answer to carry all 60 with a null `nextCursor`; the three-row
null-cursor assertion is kept. `TestUserTokensPagination` gets the same pin for the tokens half via
a 60-token second owner, which leaves tester's three-row set untouched (the list is per-owner).
Mutation re-run — `pageSlice`'s no-limit branch changed to `return 0, min(total, 50), nil` — now
fails both tests ("totalCount 60, 50 rows, nextCursor 0x…": the cap truncates the page *and* makes
the cursor non-null); before the pin the same mutation left the whole suite green. The honest limit:
the seed is 60 because the entry suggested ~60, so a default cap *above* 60 (100, say) would still
ship — 60 buys margin over every cap this repo has ever used, not a proof against every number.

---

### F113 — `coverage.py` misroutes `/machines/new`, so the wizard's journey leg is credited to the wrong page

`e2e/lib/coverage.py` is the tool that answers the question the whole e2e
framework exists to answer — which pages and components does a journey actually
reach. It misroutes the M9 wizard, in two places that agree with each other:

```python
def page_for_path(path):
    ...
    if segs[1] == "machines" and len(segs) > 2:
        if "logs" in segs[2:]:     return "Logs"
        if "terminal" in segs[2:]: return "TerminalPage"
        return "MachineDetail"          # <- /machines/new lands here
```

`/machines/new` has three segments, so `len(segs) > 2` is true, it matches
neither `logs` nor `terminal`, and it falls through to `MachineDetail`.
`spec_routes` has the same shape: a journey that opens `/machines/new` takes
the `segs[0] == "machines"` branch, finds `rest == ["new"]`, and adds
`MachineDetail`.

Two consequences, and the second is the bad one:

1. `CreateMachine` never appears as a journey-covered page, so the wizard
   reports as component-only no matter how much e2e work lands on it.
2. **`MachineDetail` gets credit for a leg it never hosted.** The failure
   direction is invisible: `coverage-check` stays green while the report
   overstates one page and understates another. A coverage tool that
   silently miscredits is worse than one that loudly fails.

> **Pointed at by** the matrix re-derivation (`wp-matrix-redrive`), which found
> it while checking a claim rather than assuming one. Verified independently:
> `page_for_path('/machines/new')` returns `MachineDetail`. *Minor* — a
> reporting defect, not a product one — but it undermines the tool the
> framework's own claims rest on.

**Status: Closed** — `wp-coverage-f113f114`. Both functions, and the test file
had to be created: `coverage.py` had none, and `scripts/test_gen_licenses.py` is
the precedent for the shape (stdlib unittest, no pytest, run from `make`).

`e2e/lib/coverage.py` now carries `MACHINE_RESERVED_PAGES = {"new":
"CreateMachine"}` — one table both mappers read — and `page_for_path` checks it
between the `logs`/`terminal` tests and the detail fallback, which is the ranking
`web/src/App.tsx`'s router applies: `/machines/new` is registered ahead of
`/machines/:name`, so the reserved segment wins the three-segment case, while
`/machines/:name/logs` still wins for the deeper match. `spec_routes`' copy of
the ranking gets the same test on `rest[0]`.

`e2e/lib/test_coverage.py` pins it, in three groups: the four shapes as a table
(`new` → `CreateMachine`, `x` → `MachineDetail`, `x/logs` → `Logs`,
`x/terminal` → `TerminalPage`, plus `/machines`, `/overview`, `/`), the same
routes read from the *spec* side so the two copies of the ranking cannot drift
apart again, and the reserved set read back out of the two other declarations.
Mutation re-run twice, both biting: deleting `page_for_path`'s reserved check
fails `page_for_path('/machines/new') misroutes` and the synthetic-segment test;
replacing `spec_routes`' reserved branch with `elif False` fails the spec-side
table and the cross-consistency test. Before the pin the first mutation left the
generator's own `--check` green.

**The gate now runs the suite.** `coverage-check`'s recipe was one line
(`coverage.py --check`), which grades COVERAGE.md against the tree that generated
it — a stale-but-self-consistent file passes that diff forever, which is why
F113 sat behind a green gate. The recipe now runs `python3
e2e/lib/test_coverage.py` first. That is a `Makefile` edit outside this entry's
own file list; it is one line plus the comment above it, and it is the only
change that makes the pin load-bearing rather than aspirational.

**Regenerated, and what moved.** `e2e/COVERAGE.md` is generated and gated, so it
was regenerated with `python3 e2e/lib/coverage.py` rather than hand-edited. Two
rows changed, and both changes are the finding's two consequences landing:

- `CreateMachine` (and `TEMPLATE_DEFAULTS` beside it) moved `vitest-only` →
  `e2e+vitest`, credited to `18-provisioning.spec.ts`. That is the page the
  wizard's leg always visited and never got credit for.
- `ConfirmDialog` **lost** its `18-provisioning.spec.ts — .btn-danger` credit,
  which it should never have had. 18 clicks `.teardown-panel .btn-danger` on the
  **Machines** list, which owns that token at `Machines.tsx:178` — it was
  credited to `ConfirmDialog` only because the misrouted `/machines/new` mounted
  `MachineDetail`, whose import closure pulls `ConfirmDialog` in. `Machines`
  keeps the credit it already had from `03-machines.spec.ts`.
- Headline: `asserted by vitest only` 2 → 0. Nothing regressed.

**The three reserved-segment lists agree today, and still are three lists.**
`internal/api/sessions.go:1131` (`reservedSegments`), `web/src/pages/CreateMachine.tsx:56`
(`RESERVED_SEGMENTS`) and the new `MACHINE_RESERVED_PAGES` all hold exactly
`{"new"}`. This entry cites `internal/api/provision.go`, which is a *reader* of
the map (`:109`), not its declaration. Three lists that must agree is still a
smell — `coverage.py` has to restate the set because it reads no other language —
so `test_coverage.py` reads the Go and web declarations as source and fails if
either drifts from the mapping. That makes a two-of-three split loud; it does not
remove the duplication. Removing it (one generated list, or a shared JSON the
three read) is a cross-language change and is **not** done here.

---

### F114 — M10's read-only exec gate is unreachable in a browser: the fixture has no read-only user

`TerminalPage.tsx:167` renders a notice for a read-only subject, and F104
closed that gate — but the gate's *live reach* was never checked, and it has
none. `e2e/fixtures/users.json` holds exactly two users, `admin`/`admin` and
`alice`/`member`. Neither is read-only, so no journey can land on the branch
the component test asserts. The result is a `△` that no leg can ever close:
the component test proves the gate works, and the e2e framework proves nothing
about it, while `coverage-check` stays green.

> **Pointed at by** the matrix re-derivation, as its new open gap **G13**.
> *Minor* — the gate is correct; the fixture simply cannot reach it.

**Status: Closed, description corrected** — `wp-coverage-f113f114`. The fix
landed; the entry's own description of where the fixture lives was wrong, so the
correction rides along.

**The description correction.** There is no `e2e/fixtures/users.json`. `ls
e2e/fixtures/` holds one file, `kube.json`, and the users list is the base64
`users.json` *key inside* the `cmux-manager-web-auth` Secret it carries — the
second of `auth.LoadSecretData`'s shapes, which takes precedence over the flat
`admin-username`/`admin-password` pair. `git log --all --oneline --
e2e/fixtures/users.json` is empty: the path was never in the tree under that
name. Anyone following the entry literally would have looked for a file, found
none, and concluded the fixture was somewhere else.

**The read-only role exists — it was never the blocker.** The entry asked for
this to be checked before assuming the fixture was the only issue, and it is
worth stating what came back: `auth.RoleReadOnly = "read-only"` has been in
`internal/auth/auth.go:29` since M3, `ParseRole` accepts it, `Role.Rank()`
orders it below `member`, `internal/auth/local.go` reads it from a users row,
`internal/auth/routes.go:101` puts `/api/v1/me` behind it, and
`internal/api/ws_test.go:1201` already asserts the read-only subject's refused
subscriptions against it. api.md §2.6's 403-with-`requiredRole` exists because
the role exists. The gap really was one row in one file.

**What landed.**

- `e2e/fixtures/kube.json` — `carol` / `read-only` appended to the Secret's
  `users.json` key (bcrypt at the cost and `$2a$` prefix `auth.HashPassword`
  produces, so `POST /api/v1/login/local` verifies it against the real binary),
  and a top-level `.readOnly` block beside `.member` carrying the same
  `cmux-u-<username>` grant the rule gives every local login.
- `e2e/lib/fixtures.ts` — the block exported as `readOnly`, plus `fixtureAccounts`
  (one table of every account, its password and its role), `fixtureRole()` and
  `passwordFor()`. Four guards, all throwing at import: the block is usable, its
  role is literally `read-only` (a block that drifted to `member` would otherwise
  assert a member sees a read-only notice, which is a different claim that
  happens to pass), its grants match the `cmux-u-<username>` rule, its username
  is not another account's — and both non-admin accounts have a row in the
  Secret, because the failure mode of a block without one is a bare 401 that
  names nothing.
- `e2e/lib/session.ts` — `logIn` and `open` take an optional `username`, so 20
  reaches its page through the same path (and the same screenshot hook) every
  other leg does. `fixtureRole` moved out of session.ts into the fixtures table:
  its old two-way shape answered `member.role` for *any* username that was not
  the admin, so a leg signing in as carol would have asserted `member` and
  failed on a fixture that was correct.
- `e2e/journeys/20-terminal-readonly.spec.ts` — the new leg. It asserts four
  things, in an order that makes each one non-vacuous: the notice renders
  (`.empty h3`, `Terminal needs a member or admin role`); **no** `/ws/exec`
  socket was opened and `.xterm-rows` never mounted (the socket count is only a
  claim *after* the notice, since a page that never loaded would also have
  opened nothing); the server refuses the dial anyway — `GET /api/v1/ws/exec`
  answers 403 `forbidden`, which is the route's own `RoleMember` gate at
  `auth/routes.go:173`, and 403 rather than 404 is the discriminating pair
  because the machine *is* outside carol's grant set; and an admin on the same
  URL gets no notice and a mounted terminal, so the first assertion is not
  compatible with "the terminal page never renders for anyone".

**Mutations, three, all of which bit.** (1) Removing carol's row from the
Secret's `users.json` key: the leg cannot load, and the fixtures guard names the
missing row — *"carol has a top-level block but no row in the
cmux-manager-web-auth Secret's users.json key"*. Coarse by design, and worth
saying so: it fails every spec that imports `fixtures.ts`, because a fixture that
cannot authenticate is not a per-leg failure. (2) `auth/routes.go:173`'s
`RoleMember` lowered to `RoleReadOnly` so the dial is no longer refused: the leg
fails at the refusal with `Expected: 403, Received: 400` — the handler's
"not a websocket upgrade" — rather than at a parse error three frames away,
which is why the leg reads the raw response instead of going through `callApi`.
(3) The leg signing in as `member` instead of `readOnly`: it fails at the
identity assertion with `Expected: "carol", Received: "alice"`, so the leg is
keyed on the role and not merely on "some non-admin account".

**What was touched beyond the entry's own file list**, since the entry named one
file that does not exist: `e2e/lib/fixtures.ts` and `e2e/lib/session.ts` (both
shared by all nineteen existing legs — the changes are additive, and
`make e2e` runs all of them), `e2e/README.md`'s fixture line, which said "the
two local accounts", and `e2e/fixtures/kube.json` itself. No new Playwright
project was needed: 20 runs under the existing `chromium` project against the
local-profile server.

**Not done.** `docs/testing/matrix.md`'s G13 row and the `△` this finding is
recorded against are not in this change's file list and were not touched — the
matrix still reads as if the gate is unreachable. F64's *second freeidp* fixture
user is untouched and stays external infrastructure: this carol is a local file
and exercises a role, not the OIDC mint.

---

### F115 — the teardown's ordinal-strip fallback can name a *different* machine and destroy it

**This is a regression introduced by `fd8eb9d`, and it must be fixed before any dogfood roll.**
Before that merge, `handleSessionDelete` passed `pod.Name` to `DestroyMachine`, which never matched a
real object, so the path could only no-op. The fix resolves the owner first — and the resolver it
reaches for is unsafe to feed the one call that deletes by prefix.

`ownerStatefulSet` (`internal/api/sessions.go:2090`) returns the ownerReference name **only** for
`Kind == "StatefulSet"`. The ordinal-strip below it runs for *any* pod whose name ends in
`-<digits>`, whatever owns it. `DestroyMachine` (`internal/kube/machine.go:443-478`) then deletes
StatefulSet `<base>`, Services `<base>` and `<base>-headless`, and every PVC prefixed `<base>-data-`,
tolerating NotFound throughout — and never touches the pod it was asked about.

**Concrete failure.** A user in their own scratch namespace — the wizard's target namespace is
user-writable — runs `kubectl create cronjob backup …`. The pod is `backup-1766553600`. `ListPods`
(`internal/kube/cache.go:60-70`) has no label selector and `sessionPod` (`internal/api/sessions.go:162`)
is a bare `GetPod`, so it appears as a session in the machine list.
`DELETE /api/v1/sessions/backup-1766553600?confirm=true` resolves owner `backup` and destroys Service
`backup`, `backup-headless`, any `backup-data-*` PVC and any StatefulSet `backup` — an unrelated
machine — answers 204, and the pod that was addressed is still running. The same shape applies to an
indexed Job pod (`build-1`) and to a ReplicaSet pod whose suffix happens to be all digits.

The strip fallback is *fine* where it came from — drift, rollout, scale — because a wrong name there
answers 404/422 on an object nobody owns. It should not feed the one call that deletes by prefix.

Separately, the fix's own comment overclaims: a bare pod with no ownerReference and no numeric suffix
goes down the `pod.Name` branch, and `DestroyMachine` deletes no pod at all. That branch is still a
204 that tears nothing down — the original bug, narrowed rather than closed.

> **Pointed at by** the post-merge review of `fd8eb9d`, finding 1 of 5, *major*. Verified against the
> tree, not taken on report.

**Status: Closed** — shape 1, trust only the ownerReference, on branch `wp-teardown-f115`.
`handleSessionDelete` now resolves through `controllerStatefulSet` (`internal/api/sessions.go`), the
strict sibling of `ownerStatefulSet` that reads nothing but the pod's controller ownerReference:
a StatefulSet-owned pod tears the machine down (`DestroyMachine` with the set's name), and every
other pod — ownerless, CronJob-owned, ReplicaSet-owned — is deleted itself via
`kube.Client.DeletePod`, the same call restart uses. Shape 2 was rejected: verifying with
`GetStatefulSet` first still hands `DestroyMachine` a strip-derived prefix for any pod that *does*
name an existing set it does not own, and the tolerance for a missing set is what lets the prefix
delete through anyway. The guard is `TestProvisionDeleteTargetsTheRealMachine`
(`internal/api/provision_test.go`), which asserts the *value* handed to `DestroyMachine` across the
four shapes — including the CronJob case — and that the bare-pod branch actually deletes the
addressed pod. Mutation-checked: reverting to the strip leaves the CronJob case failing with
`DestroyMachine calls = [[ade-sandbox backup]], want none`. The two shapes considered were:

1. **Trust only the ownerReference for the destroy.** If the pod's owner is a StatefulSet, tear the
   machine down; otherwise delete the pod itself (`internal/kube/write.go:66` already has `DeletePod`).
   This closes both halves — the wrong-destroy and the still-no-op bare pod. **(chosen)**
2. **Keep the strip but verify first.** `GetStatefulSet(owner)` before `DestroyMachine`; on NotFound,
   fall back to `DeletePod`. Note that `DestroyMachine` tolerating NotFound on the StatefulSet is
   *precisely* what makes it unsafe here — it still deletes the Services and the PVC prefix.

Either way the acceptance criterion includes the missing Go guard: `TestProvisionDeleteGateAndTrail`
(`internal/api/provision_test.go:299`) discards the fake applier and asserts only 204 and the audit
rows. Reverting `provision.go:229-233` to `pod.Name` leaves the whole Go suite green — only journey 18
catches it. The test must assert the *value* handed to `DestroyMachine` (`fakeMachineApplier.destroyed`
is already recorded at `provision_test.go:61`), with a case for a real StatefulSet ownerReference, a
case for a bare pod, and — the case that matters — a case for a pod whose name ends in digits but
whose owner is not a StatefulSet.

---

### F116 — `context.WithoutCancel` made the sessions persist *and* immortal, and the subject's two exec slots never come back

The second Go fix in `fd8eb9d` is right about the coupling and incomplete about the lifetime. Before
it, the exec stream was created under the request context, so a session died with its socket. Now the
stream outlives the request — and **nothing the manager owns ends it.**

Traced ends of a session in `internal/api/exechub.go`:

- `pump()` (:194) ends only on a `Stdout` read error, then calls `remove()` + `release()` (:221) — no
  timer, no attachment-count condition.
- `abort()` (:178) is the failed-dial path only.
- `detach()` (:99) unseats one viewer and returns; it never ends anything.
- `remove()` (:266) is reachable only from those two.
- `ExecStream.Close()` — the one method that cancels the context `ExecStream` wraps at
  `internal/kube/write.go:506` — is **never called**. `s.stream` is used for `Stdin`, `Resize`,
  `Stdout`, `Wait`, and nothing else.

So a session with zero attached sockets survives until the shell exits, the pod dies, or the process
restarts. The fix's comment bounds it by "the shell exits or the Kubernetes side dies", but
`tmux new-session -A` keeps the server and its shell alive with zero clients **by design** — and the
SPDY stream the fix keeps open is the only thing holding that client attached, so nothing ever ends it.

**Concrete failure.** `wsExecLimit = 2` (`ws.go:113`), taken at creation (`exechub.go:348`) and
released only by `abort`/`pump`. Alice opens two terminals and closes the browser. Both stay in
`byKey`/`byToken` for the pod's lifetime. Every later `/ws/exec` for her — *including on a different
machine* — hits `ws.go:387` and closes 4409 "the per-subject limit of 2 concurrent exec sessions is
reached", with the SPA reconnecting every three seconds against a slot that will never free. There is
no UI recovery: `deleteTerminal` exists at `web/src/api/client.ts:516` and no page calls it. Per
subject the cost is a permanently blocked pump goroutine, two `io.Pipe`s and a long-lived SPDY stream.

> **Pointed at by** the post-merge review of `fd8eb9d`, finding 2 of 5, *major*. The review's framing
> is the one to hold onto: this diff trades "the terminal never persisted" for "the terminal never
> ends" — the same diff, wearing the same shape.

**Status: Closed** — `ab1b153` on `wp-exec-reaper`, merged at HEAD. The hub mints a context it owns after the §14 slot is taken, `detach()` arms a countdown when the fan empties and `attach()` cancels it, and the reaper ends the session by `stream.Close()` outside the lock so the pump runs its ordinary end path and the slot returns. The idle window is five minutes, `wsLogsIdleAfter`'s value and mutability both deliberate. The guard that mattered was a fake, not a test: the old fake executor ignored context cancellation, which is exactly why nothing caught this — making its hold gate select on `ctx.Done()` turned the whole reconnect family into real guards for the first time. Two related items were fixed (`defer conn.Close()` in `handleWSExec` and `handleWSLive`) and one corrected: **this entry was wrong about `handleWSLogs`**, which already closes on every one of its return paths and was never sharing the shape. The residual is stated by the agent rather than buried — the reaper returns the manager's slot and goroutine, not the pod's memory; an idle-reaped tmux session keeps its shell until the pod dies, and killing it on reap would destroy a shell a user is merely not looking at.

The original direction, retained:

Give the hub a context it owns and reaps:

1. `wsExecResolve` creates `ctx, cancel := context.WithCancel(context.Background())`, keeps `cancel`
   on the session, and passes `ctx` to `ExecStream` instead of `context.WithoutCancel(req.Context())`.
2. `detach()` starts an idle timer when `attached` becomes empty; on expiry it calls `stream.Close()`
   and `cancel()`, which drives the pump through its normal end path (`remove()`, `release()`, the
   exit frame) so the §14 slot returns. `attach()` cancels the timer.
3. The in-repo precedent for the window is `wsLogsIdleAfter = 5 * time.Minute` (`ws.go:127`). A reload
   is seconds, so any window in that range preserves the persistence journey — but the window must be
   long enough that journey 19's reload does not reap the session it is testing.

The acceptance criterion is the Go guard the fix does not have: the fake executor currently ignores
context cancellation, which is *why* no test caught this. A fake that honours it — dial with a
cancellable ctx, cancel after attach, assert the session is still in `wsExecHub.snapshot()` and the
slot still held, then close the stream and assert the slot returns. Journey 19 grades "the session
outlives the socket" and nothing about the session ever ending; its `beforeEach` exists precisely
because the hub leaks two sessions per subject, which is the suite writing the leak down as a fixture
rather than asserting it away.

Two related lies in the same area, both turned from lags into lies by this fix: `LastSeenAt` is
written once at `exechub.go:331` and never touched again, and no path deletes the `ts_` row when a
session ends, so `/api/v1/terminals` cannot distinguish live from dead — and it is the only registry a
user has of what is holding their slots. And the exec handler never closes its own socket
(`ws.go:470-491`): after the read loop it detaches, audits and returns, nothing calls `c.closeCode` or
`conn.Close()`, and the connection is hijacked so net/http will not close it either. Pre-existing,
but with sessions persisting, reload-and-reconnect is the normal path now, so it accumulates per
reload instead of per abandoned tab. `handleWSLogs` and the live handler share the shape.

---

### F117 — the teardown's reversibility line and audit Target name a machine that does not exist

`handleSessionDelete`'s plan says reversal is "provisioned again by POST
`/api/v1/sessions/<pod.Name>` — the same identity returns when the PVC survived". But POST creates a
StatefulSet named `{id}`, so re-provisioning `cmux-dev-0` mints StatefulSet `cmux-dev-0` and pod
`cmux-dev-0-0` — a *different* machine under a *different* id. The handler now knows the real machine
name in `owner`; the plan's `Reversibility` line, and the audit row's `Target`, should say what is
actually torn down and what actually restores it.

> **Pointed at by** the post-merge review of `fd8eb9d`, finding 4 of 5, *minor*.

**Status: Closed** — folded into F115's fix on branch `wp-teardown-f115`, as this entry asked. The
handler now resolves the owner before building the plan, so the executed audit row's `Target` is the
StatefulSet that went down (the pod's own name for a bare pod), and the plan's `Reversibility` line
offers `POST /api/v1/sessions/<set>` — the name that restores *that* machine — and says plainly that
re-provisioning under the pod's name would mint a different one. The dry-run half is pinned by
`TestProvisionDeletePlanNamesTheRealMachine`, the audit half by
`TestProvisionDeleteTargetsTheRealMachine`'s StatefulSet case.

---

### F118 — the create's conflict probe never learned the ordinal, so re-provisioning re-applies instead of answering 409

F109 made the read spine accept a StatefulSet's name, which exposes the asymmetry on the write side.
`handleSessionCreate`'s conflict probe (`internal/api/provision.go:138`) still calls
`r.deps.Kube.GetPod(name)` directly — the bare name the caller posted. So `POST /api/v1/sessions/cmux-wp108-1`
when the machine already exists as pod `cmux-wp108-1-0` finds no pod, concludes there is no conflict,
and **re-applies the machine bundle** instead of answering 409.

The route's own contract says the opposite: *"a create is idempotent at the URL, not at the cluster"*.
That sentence is now false in the one direction F109 opened. Reads accept the set's name; writes do
not, and the difference is silent — a repeat POST is a 201 and a re-apply, not a 409.

> **Pointed at by** the wizard-correctness package, which found it while closing F109 and correctly
> left it out of a package scoped to the landing page. *Minor* — **pre-existing, not introduced by
> F109** (the probe never knew the ordinal) — but F109 is what makes it visible.

**Status: Closed** — the probe now checks both spellings, the bare name then
`statefulSetPod(name)`, the same two steps `sessionPod` walks on the read side; the scope check runs
against whichever pod answered, exactly as before. F115 went first, as this entry ordered. The test
obligation is `TestProvisionCreateConflictResolvesTheSetSpelling`
(`internal/api/provision_test.go`): POST of `cmux-wp108-1` against the existing pod `cmux-wp108-1-0`
answers 409 naming the pod, with nothing applied. Mutation-checked: removing the second spelling
turns it back into a 201 and a re-apply.

---

### F119 — `internal/lease` implements a schema no consumer can read, and the file has never been written by anything

The M11 spec walk found the milestone's load-bearing claim is true and also the thing that makes it
unbuildable as specified.

**The lease API exists and is wired.** `internal/lease` is a complete issuer — schema, state machine,
`Issue`/`Revoke`/`Rotate`/`ResolveToken`/`Expire` — wired at `cmd/cmxweb/main.go:232` to `st.Leases()`,
with four routes at `internal/api/router.go:318-324`.

**The lease file has never been written by anything.** `internal/lease/lease.go:297` (`MarshalFile`) and
`:50` (`PathInPod`) have **zero callers outside the package**. `internal/api/leases.go:25` says so out
loud — "the write path the spec describes … is internal/lease's and M3's problem, not this file's" —
and M3 did not do it either. The dry-run plan at `leases.go:66` still advertises *"the pod's
`~/.cmux/lease.json` is written with a new token"* as a side effect of an action that writes nothing.

**And the schema it would write is not the schema the daemon reads.** `cmuxd-remote` — confirmed
byte-identical to the one in the deployed machine image — reads:

```go
struct { Protocol string `json:"protocol"`; Version int `json:"version"`;
         RelayID  string `json:"relay_id"`; Nonce   string `json:"nonce"` }
```

**Zero field overlap** with `internal/lease.Lease`'s `{v, leaseId, sessionId, sessionUid, token,
tokenHash, port, issuedAt, expiresAt, previousTokenHash, previousExpiresAt, state}`. The divergence
is documented in two places that contradict each other: `docs/plan.md` §5.2 recorded the *observed*
struct correctly and said the authority for `protocol`/`version` must be pinned; `docs/api.md` §8.1
then specified a different, **invented** schema — and `internal/lease` implemented that one. Nobody
reconciled the two. So "M6 built the lease API" describes an API whose output no consumer in the
architecture can read.

Two runtime facts the probe settled, both useful: the daemon does **not** validate the lease at
startup (it starts fine with a missing file and answers `1008 invalid auth` on the first frame when
none is presented), so write-after-boot is viable; and auth is a **nonce challenge in the first
frame**, not an HTTP header — the upgrade succeeds and the auth is frame-level. The grammar of that
exchange is not recoverable from strings and is undocumented.

> **Pointed at by** the M11 spec walk, which probed the live binary rather than reading the docs.
> *Major* — it is the milestone's premise.

**Status: Open** — the M11 spec's option B is the recommended path: **contract first, milestone
deferred.** The first step is a probe test (`internal/lease/observed_test.go`) that reads the observed
struct and asserts the document this package marshals carries exactly those fields, skipping when the
binary is absent so CI stays green. It fails loudly today, and that red test is the evidence every
later edit rests on. Do **not** build a fake WS-PTY daemon to "prove" the integration: its auth
grammar would be reverse-engineered from the same strings, so the test would grade a guess against a
guess — the F64 class this register exists to catch.

---

### F120 — F109's spine fix reaches `sessionPod` only; eight direct `GetPod` sites still bypass it

F109 taught the read spine to resolve a StatefulSet name to its pod. `statefulSetPod` patched
`sessionPod` and nothing else. These call `r.deps.Kube.GetPod(sessionID)` directly and take the bare
name:

- `internal/api/leases.go:39` — `handleLeaseIssue`
- `internal/api/ws.go:353`, `:569`, `:617`, `:744` — the four WS handlers
- `internal/api/terminals.go:59` — `POST /api/v1/terminals`

So a machine the wizard just provisioned as `cmux-wp108-1` **cannot be leased, terminalled, or
websocketed by the name the wizard gave it** — only by the materialized `cmux-wp108-1-0`. F109 fixed
the page that navigates; it did not fix the API family that the page's next action calls.

> **Pointed at by** the M11 spec walk, as a consequence of F109's merge. *Minor* — the pod name works,
> and the UI lists pods — but the set name is now accepted by reads and refused by eight other paths,
> which is the same asymmetry F109 was filed to remove.

**Status: Closed, description corrected** — the entry's cheaper option, and the count in its title was
wrong in two ways worth recording before the fix is read.

*The count.* There are **six** `GetPod` sites, not eight, and only **two** of the four `ws.go` ones
are handlers. `handleWSLive` never called `GetPod` at all — it streams from the informer cache and
takes no machine name — so the entry's "the four WS handlers" is `handleWSExec`, `handleWSLogs`, and
two helpers behind the logs handler: `serveWSLogs`'s per-pass re-read and `wsLogEndReason`'s UID
comparison. The line numbers had also drifted under the exec-reaper and exec-order merges, so the four are
named by function rather than by line: `handleWSExec`, `handleWSLogs`, `serveWSLogs` and
`wsLogEndReason`.

*The shape.* `resolvePod` (`internal/api/sessions.go`, beside `sessionPod`) is the resolution
extracted, and it is the "one helper they all call" the entry asked for rather than a third copy:
`sessionPod` and the create's conflict probe (F118) were each carrying their own of the two steps, and
both now call it. It **returns the error instead of writing a response**, which is the answer to the
entry's design question. `sessionPod` cannot serve these callers: it takes `(w, req)`, reads
`pathParam(req, "id")` rather than a query parameter, writes its own 404, and runs the by-id scope
check — so calling it from a lease issue or a socket upgrade would have *added* a scope ruling those
routes never had and changed the status a client sees. Each caller keeps its own miss branch and its
own wording (a pre-upgrade 404, `notFound`, `validation_failed`), and each still names the string the
caller typed, so the by-id ruling is untouched: the fallback reads `<name>-0` and nothing else, so it
cannot confirm a machine exists.

Two consequences the entry did not anticipate, both of which would have made the fix a half-fix:

- **`/ws/logs` resolves once but re-reads on every pass.** `serveWSLogs`'s loop called
  `GetPod(session)` with the name off the query string. Left alone it would have looked up a
  StatefulSet that is not a pod, missed, and ended a healthy socket with `pod_replaced`;
  `wsLogEndReason` had the same shape and would have reported a replacement that never happened at the
  end of every clean stream. Both now read the resolved pod. `TestWSLogsResolvesTheSetSpelling` is
  what catches it: reverting the re-read turns the lines frame into an end frame.
- **The lease is stored under `pod.Name`, not the `{id}` the caller typed.** `internal/lease` pins
  `SessionID` as *"the pod name the lease was issued for"* and `ListBySession` is keyed on it, so a row
  stored under the set's name would have been unreachable from the pod spelling every read of the
  machine uses. Same reason the `ts_` row records the resolved pod: `DELETE /terminals/{id}` execs the
  tmux kill with `Pod: row.Machine`, and an exec against a StatefulSet name reaches no pod.

**Does the UI send the set name today? No.** Every page reaches these endpoints through `detail.id`
(`MachineDetail.tsx:167,170`), and `detail.id` is `pod.Name` — the server's own projection of the
resolved pod (`sessionSummary`, `internal/api/sessions.go`). The wizard's success path navigates to
the set's name, the landing page resolves it, and every link onward carries the pod. So the set name
reaches these paths from a hand-typed URL or a direct API client only, which is why no e2e leg can
exercise the fix and none was added. The fix is API symmetry, not a user-visible repair.

Mutations, each confirmed applied by grep before reading the failure: reverting the lease's call site
kills `TestLeaseIssueResolvesTheSetSpelling` at a 404; reverting the terminal register's kills
`TestTerminalsCreateResolvesTheSetSpelling` at 422 and the explicit-namespace leg at the row's
`machine`; reverting both socket handlers' kills the two dial tests at the handshake; reverting only
the logs re-read turns the lines frame into `pod_replaced`; reverting `wsLogEndReason` alone gives
`pod_replaced` where `log_truncated` belongs; storing the lease under the typed `{id}` fails both its
assertions, including the "the row is unreachable from the pod spelling" one. And neutering
`resolvePod`'s second lookup — one mutation at the shared helper — kills all ten, F120's seven plus
F109's `TestSessionResolvesStatefulSetName` and F118's `TestProvisionCreateConflictResolvesTheSetSpelling`,
which is the evidence the extraction lost neither.

---

### F121 — the plan's two-replica tripwire is false, and the real failure is silent

`docs/plan.md`'s M11 row says that at two replicas "resume tokens stop being portable across pods and
every reconnect landing on the wrong replica gets a `4402`". **False.** `wsValidResumeToken`
(`ws.go:1289`) is a prefix *shape* check, replica-independent. An unknown-but-well-formed token on
`/ws/live` yields a fresh state with `resynced: true` (`ws.go:1271-1277`); on `/ws/exec` it falls
through to the key-join and then **creates a new session** (`exechub.go:298-310`). 4402 fires only on
*malformed* tokens.

The real two-replica failure is a **silently lost terminal** — the reconnect lands on a replica that
has never seen the session, resyncs to a fresh state, and the user's history is gone with no error.
That is a worse tripwire than the loud close the plan describes, because nothing tells you it
happened.

The row also calls `wsLiveRegistry` "a package-level map". Incomplete: `wsExecHub` (`exechub.go:241`,
`byKey` + `byToken`) is the one that matters for terminals, and `wsStreams` (`ws.go:280`) holds §14's
per-subject counters. Three process-level maps, not one.

> **Pointed at by** the M11 spec walk. *Minor* — a planning claim, not a code defect — but it is the
> stated reason M11 would re-expand, and the reason is wrong.

**Status: Closed** — the row is corrected in `docs/plan.md`, in the M11 row and in D4's, both inline
with the correction attributed rather than silently rewritten. The M11 row now states that
`wsValidResumeToken` is a prefix *shape* check, replica-independent, that 4402 fires only on malformed
tokens, and that the real two-replica failure is a **silently lost terminal** — a worse tripwire than
the loud close the row described. D4's Deployment→StatefulSet claim is corrected in the same pass: M10
persisted a registry *row* in Postgres, not a recording on a manager volume, and the app still owns no
volume, so the premise was stale as well as a category error. The honest statement the entry asked for
is now on the page: the failure is silent, and the fix is sticky routing or external state, not a
manifest change.

---

### F122 — the e2e fake spawns every exec on the host, so a lease-write would write into the test runner's home directory

`e2e/fake-kube-api.mjs`'s `serveExecBridge` (`:1184`) spawns every exec on the **host** via
`script -qec`. A lease-write exec (`sh -c 'cat > ~/.cmux/lease.json'`) would run for real and write
into the *test runner's* home directory — on every developer's box and on CI.

> **Pointed at by** the M11 spec walk, as a hazard for any M11 work. *Minor* today — nothing writes a
> lease — but it is a landmine directly in the path of F119's step 4.

**Status: Open** — the fake must pattern-match the lease-write command and capture the payload into
its in-memory store instead of executing it. Roughly fifteen lines beside the existing
`newSession`/`killSession` regexes at `:1191-1193`. Fold into whichever package builds the writer.

---

### F123 — the exec frame can arrive after the output frames: a pre-existing ordering race the reaper's merge surfaced

`handleWSExec` attaches the socket at `internal/api/ws.go:457` and writes the `exec` frame — the one
carrying `Pid`, which is what the page persists (F98) and what journey 19 asserts — at `:471`. Between
those two lines the pump is already running and can write output frames to this socket. `wsConn`'s
mutex serialises the *writes*, so frames never interleave corruptly, but nothing guarantees the exec
frame is **first**.

Observed as a flake on the merged tree, roughly one run in five under `-race`:

```
ws_test.go:813: frame is 2 (x\n), want a text frame
```

`TestWSExecCapturedArgv` reads the first frame expecting the `exec` JSON frame and sometimes gets the
fixture's scripted output instead. `TestWSExecFailedSessionAuditsAnError` flaked in the same batch.
Both fail at 0.00s — an assertion, not a timeout — and `-v` happens to mask it, because the extra
output changes the interleaving.

**This is pre-existing, not introduced by the reaper.** `git diff 4279715 a442354 -- internal/api/ws.go`
shows the reaper added only the `reapedNow()` guard; the attach-before-write ordering is untouched.
The agent reported `-race` clean on its branch, which is consistent with a ~1-in-5 flake and one run.

Why it matters beyond the flake: the client reads `Pid` off the exec frame to persist the session
identity, so a terminal that renders output before the client knows which session it is watching is
the same shape as F98 — the page acting on an identity it has not been given yet. Journey 19 asserts
pid equality across a reload and could flake for the same reason the Go test does.

> **Pointed at by** the post-merge verification of `wp-exec-reaper`. `go test ./internal/api
> -count=1 -race` exited 0, 1, 1 across three runs with no `DATA RACE` in any of them — so this is a
> **flaky test over a real ordering gap**, not a data race. *Important* — a flake in the exec hub is
> the suite teaching you to ignore red.

**Status: Closed** — `599e790` on `wp-exec-order`, merged at `0577bc8`. The premise was checked and it was
**false**: output is *not* queued until attach, so moving the write would have silently dropped the first
bytes — a worse bug than the one being fixed. The fix is a gate instead. The seat starts unprimed, every
session-side frame queues behind it, and `prime()` opens the gate once the exec frame is on the wire,
at which point the queue drains in order. Queuing rather than moving is what makes the ordering a
guarantee rather than a probability.

Verified with the repeated runs this defect demands, because `-v` masks it:

| tree | `TestWSExecCapturedArgv\|TestWSExecFailedSessionAuditsAnError -count=20 -race` |
|---|---|
| `main` | 1 failure in 20 |
| branch | **0 failures in 20** |

Journey 19 now grades the ordering rather than only the pid. The original direction, retained:

The fix is probably one line moved, but verify the premise first: `ws.go:335`'s
comment claims `kube.ExecStream` *owns the queue* until the exec is attached, and if that is true then
writing the exec frame before `attach()` loses nothing and the ordering becomes guaranteed. If output
is **not** queued until attach, moving the write would drop the first bytes and the fix is a channel
or a handshake instead — so establish which before editing.

Two things the fix must do beyond the move: make the Go test assert the ordering as a contract (the
first frame is `exec`, always, for N runs) rather than reading whatever arrives; and check whether
`Terminal.tsx` needs a guard for output-before-exec in case the fix lands on the channel side. Note
`-v` masking the flake — do not use a verbose run as evidence that it is fixed; use `-count=10`.

---

### F124 — `TestWSLiveResumeRules` writes a hard-coded token into a package-global map, so it can only pass once per process

`go test ./internal/api -count=20 -race` fails **19 times in 20** on `main`. The first run passes; every
subsequent one fails the same assertion:

```
ws_test.go:1372: an unknown-but-valid resume token is not flagged resynced
```

The cause is test-side, not product-side. `wsLiveRegistry` (`internal/api/ws.go:1304`) is a
package-global map, and the test asserts that a well-formed token the registry *never issued* comes back
`resynced: true` — using a hard-coded `rt_deadbeef`. The same test then asserts the opposite property a
few lines later ("the second lookup finds the state the first registered"), which **registers**
`rt_deadbeef` in the global map. Nothing removes it. On the second `-count` iteration the token is no
longer unknown, so `resynced` is false and the assertion fails.

Two consequences, and the second is the one that matters:

1. `-count=N` — a standard CI and debugging technique — is unusable for `internal/api`. Anything that
   reaches for it gets a wall of unrelated failures and learns to distrust them.
2. It is a trap for the next test. Anyone adding a case that reuses a resume token inherits a failure
   whose message points at resume semantics, not at test isolation.

The product behaviour is defensible: a process-global resume registry is the design, and F121 already
records that there are three of them (`wsLiveRegistry`, `wsExecHub`, `wsStreams`). What is missing is
a test that resets what it dirties.

> **Pointed at by** the post-merge verification of `wp-exec-order`, which ran `-count=20` to measure an
> ordering flake and found this dominating the result instead. Baselined against `main` to establish it
> is pre-existing and not the branch's. *Minor* — but it silently degrades a verification command.

**Status: Closed** — the entry's stronger option, and it needed no production change.

`isolation_test.go` carries `snapshotWSRegistries` / `restore` / `isolateWSRegistries`: the three
maps F121 named (`wsLiveRegistry`, `wsExecHub`, `wsStreams`), copied one mutex at a time and put back
when the test ends. No reset hook in `ws.go` or `exechub.go` — the three globals are package-level and
their fields are unexported, and a test in package `api` can read and write both directly, so a hook
would be production code carrying a test-only contract and a test forgetting to call it. The snapshot
takes **copies** of the maps, and `restore` replaces the *contents* of the map objects rather than
swapping in new ones, so a goroutine still holding a reference keeps writing to the map the registry
actually is. It restores the **pre-test** state rather than clearing to empty, which is what makes it
safe to call from a test that arrives expecting state an earlier one left behind.

`TestWSLiveResumeRules` calls it, and the hard-coded `rt_deadbeef` stays: randomising the token was
the weaker option, and the entry is right that a hard-coded token is not the defect — the leak is.

| `go test ./internal/api -count=20 -race` | failures in 20 |
|---|---|
| `main` at `f0a0f56` | **19** — every iteration but the first, all the same assertion |
| after | **0** |

One further note on the baseline: that run also carried a single `TestWSLivePollDiff` failure. It did
not recur — not in a second full `-count=20 -race` run, nor in twenty focused runs with and without
`-race` — and it is informer-cache timing inside `awaitCache`, not a registry leak, so it is recorded
here rather than chased. F123's discipline applies: one red run under a loaded suite is not a result.

Mutations, each confirmed applied by grep before reading the failure: removing
`isolateWSRegistries(t)` from `TestWSLiveResumeRules` restores the baseline exactly — **19 failures
in 20**. Making `restore` a no-op fails all three of the helper's own legs, so it is the helper doing
the work and not the call site's placement. The three legs each reproduce one leak inside a single
test — register, restore, register again — because a `t.Cleanup` runs after the assertion that would
observe it, which is why they call `restore` directly instead of through the helper.

**One part of the suggested fix was not applied, deliberately.** The helper is opt-in per test rather
than wired into `newWSFixture`. A blanket restore would also *hide* two defect classes this package's
tests exist to catch: a `release()` a socket never ran, and a session a test resolved and never
ended. Those should fail the test that caused them. The trap is closed by the helper's documented
trigger — a test that calls `wsLiveResume`, `wsExecResolve` or `wsAcquireStream` directly isolates
first — not by removing the signal.

---

### F125 — the lease *list* resolves neither spelling, so a lease issued at the set's name is unreachable from it

F120 taught the lease *issue* path to resolve the set's name to its pod and store the row under the
pod. `handleLeaseList` was left calling `Issuer.List(ctx, pathParam(req, "id"))` with no pod read at
all, so it lists by whatever string the caller typed. A lease issued as `cmux-wp108-1` is stored under
`cmux-wp108-1-0`, and listing at `cmux-wp108-1` finds nothing.

The fix is not as simple as adding a `GetPod`, and that is why it was left out of F120 rather than
rushed: resolving would add a **seventh** `GetPod` site, and it would 404 the *list* for a machine that
no longer exists — a list endpoint answering 404 for an absent collection is a behaviour change beyond
name resolution, and the caller cannot tell "no leases" from "no such machine".

> **Pointed at by** the F120 package, which found it while routing the other lease path and correctly
> scoped it out. *Minor* — the UI lists leases through the pod spelling — but the two lease routes now
> disagree about what a session id names, which is the asymmetry F120 existed to remove.

**Status: Closed** — `e0b9603` on `wp-lease-list-join`, and the semantics decision is
**option 1: resolve, and answer an empty list when the machine is absent**. `handleLeaseList` now walks
the same `resolvePod` the issue path walks and lists under the resolved pod, whichever spelling the
caller typed — the two lease routes agree again about what a session id names. The absent machine gets
200 with an empty collection, not a 404: a list that 404s for an absent collection conflates "no
leases" with "no such machine", and 404ing would also regress every caller that lists a stale id
against today's empty answer. Not `sessionPod` — this route never had a by-id scope check, and the
issue handler's own comment already argues why adding one here is a behaviour change beyond the
finding. A non-not-found error from the resolution still reaches the caller through the same envelope.
The F119 note stands: the rows the list returns still carry a schema the daemon cannot read — that is
F119's to close, unchanged by this. Mutated twice at its own site: listing by the caller's typed
string fails `TestLeaseListResolvesTheSetSpelling` (the stored row goes unreachable from the set's
name), and turning the miss into an error fails `TestLeaseListAbsentMachineIsAnEmptyList` (500 where
the list must stay a list).

---

### F126 — the terminal page joins on the name the URL carried, while the row records the pod the server resolved

`web/src/pages/TerminalPage.tsx:93` does `list.items?.find(t => t.machine === name)`. F120 made the
`ts_` row record the **resolved pod** (`row.machine`), and F109 made the read spine accept the
StatefulSet's name — so a machine reached by the URL `/machines/cmux-dev` now resolves to pod
`cmux-dev-0` on the server, while the page's `name` is still the set's name from the route. The join
misses: the terminal exists, the row exists, and the page cannot find it.

F120's package flagged this and could not fix it — `web/src` was outside its ownership. It is not
reachable through the UI today, because every page passes `detail.id`, which is the server's own
projection of the resolved pod. It becomes reachable the moment anything navigates or links by the set
name, which is exactly what F109 made possible.

> **Pointed at by** the F120 package as an interaction it could not own. *Minor* today, *important* the
> moment a set-name link exists — the failure is a silently missing terminal, not an error.

**Status: Closed** — `53f87f5` on `wp-lease-list-join`, and the entry's cheaper fix is the one that
shipped: the page reads the resolved identity off the machine, not off the route. The join is now on
`connect`'s `sessionId` — the server's own projection of the resolved pod, so a set-name URL and its
pod's rows meet — and the walk re-runs once that answer lands. The connect state is keyed on the
machine it was asked for, so an in-place navigation between two machines can never join on the machine
just left (the stale-conn trap the entry's F98 framing implies). The dial and the sessionStorage key
keep the route's string: `/ws/exec` resolves both spellings server-side (F120), and the storage key is
purely local — consistency matters more than spelling. Mutated twice at its own site: joining back on
`t.machine === name` fails the new F126 test, and dropping `machine` from the resolve effect's deps
fails the same test (the walk never re-runs after the resolved identity lands).

---

### F127 — a second `make push-local` with the same TAG always fails, and the error dumps the whole pod spec

`KANIKO_JOB := cmxweb-kaniko-$(TAG)` and `TAG ?= dev`, so the Job name is fixed unless the caller
overrides it. A Kubernetes Job's `spec.template` is **immutable**, so submitting a second Job under the
same name with different `--build-arg` values is rejected:

```
The Job "cmxweb-kaniko-dev" is invalid: spec.template: Invalid value: {...entire pod spec...}: field is immutable
make: *** [Makefile:191: kaniko-job] Error 1
```

Hit during the 2026-12-26 dogfood roll: the first build went at `a2823c3`, PR 14 landed, and the
rebuild from `d5f3f91` could not reuse the name because its `VERSION`/`COMMIT` build args — and
therefore its pod template — differ.

Three things make this worse than a one-line inconvenience:

1. **The error is enormous and names nothing.** It serialises the entire pod spec to report that one
   field is immutable, and never mentions the Job that is already there. The actionable line is the last
   four words of a several-thousand-character message.
2. **Nothing in the repo anticipates it.** `scripts/kaniko-build.sh` does not delete a stale Job, and
   neither `docs/deployment.md` nor `docs/deploy-log.md` records the constraint — the v0.1.0 run used
   `TAG=v0.1.0`, so it never collided, and the `dev` default has only ever been used once.
3. **It is easy to misread as success.** Piping the target through `tail` masks the exit code: the
   failing run reported `exit 0` because the pipeline's status was `tail`'s. A build that pushed
   nothing looked like a build that did.

> **Pointed at by** the dogfood roll itself, which needed a second build when a PR landed mid-flight.
> *Minor* — a workaround exists (`TAG=$(git rev-parse --short HEAD)`) and is what the roll used — but it
> is a workaround nobody documented, found by being blocked.

**Status: Closed** — `c1ddfc3` on `wp-deploy-gates`, and **both** shapes, because they cover
different collisions and neither covers the other. Shape 2 is the default now, with one deviation
from the entry's text: `TAG ?= $(shell git describe --tags --always --dirty)` rather than
`git rev-parse --short HEAD`. The describe form carries the release version as well as the
commit, so the Job name answers "what built this" and not only "when"; and `make sha-check` greps
`scripts/*.sh` for `rev-parse --short` and fails on it, so the entry's literal would have put the
script on the wrong side of a gate whose reasoning is sound even where its grep is blunt. Rather
than route around the grep, `scripts/kaniko-build.sh` derives its own default from `VERSION` —
one derivation of the same fact, the Job name and the `--build-arg VERSION=` cannot disagree, and
there is nothing left to object to. `--dirty` is kept for the same reason it is in `VERSION`: a
build off a dirty tree gets a name of its own instead of colliding with the clean one.
`make -n push-local` resolves to `job/cmxweb-kaniko-v0.1.6-167-g05fcb76`.

Shape 1 is the guard for what a moving name does not reach: a deliberate re-run under one explicit
release tag (`make push-local TAG=v0.1.6`), and a rebuild whose context changed in a way `git
describe` cannot see — untracked files, which `--snapshot-mode=redo` does build from.

The delete is not unconditional, and that is the part worth reading. A **finished** Job of the
name is deleted before the new one is submitted; a **running** one is refused, named, and left
alone, with the wait command printed. Deleting a build in flight and then reporting success for a
build that never finished is the misreading this entry's third complaint recorded, so the guard
exists to prevent the fix from committing it. `scripts/test_kaniko_build.sh` grades all three
worlds (`STUB_JOB_STATE=missing|stale|running`) and is mutation-checked: with the running-Job
refusal deleted from a copy of the script, the `running` case fails because the script deletes
the in-flight Job and applies anyway.

The runbook now states the constraint (`docs/deployment.md` §11.1, step 1, and §9.1's script copy
is unchanged history), and `make push-local` runs under `set -euo pipefail` so the digest parse
inside it cannot be masked by `sed`/`tail` exiting 0 — the half of the piped-target complaint the
recipe owns. An operator piping the *target* through `tail` is still their shell's doing; the
target says so in its comment.

Residual, stated rather than buried: the kaniko route no longer produces `:dev`, because the
default tag is now a commit. `make image` (buildx) still does, every manifest pins a digest, and
nothing resolves an image by that tag — but `:dev` is no longer the dogfood tag, and a reader
looking for it there will not find it.

---

### F128 — `make deploy` cannot apply RBAC: `roleRef` is immutable, and the target's own comment says it never worked

The deploy target pipes the kustomize build into `kubectl apply`:

```
kubectl kustomize deploy/kustomize --load-restrictor=LoadRestrictionsNone | kubectl apply -n ade-sandbox -f -
```

On the 2026-12-26 dogfood roll it failed on two RBAC resources:

```
RoleBinding.rbac.authorization.k8s.io "cmux-manager-web" is invalid: roleRef: Invalid value:
  {"APIGroup":"rbac.authorization.k8s.io","Kind":"ClusterRole","Name":"cmux-manager-web-namespaced"}:
  field is immutable
Error from server (NotFound): error when creating "STDIN": clusterrolebindings.rbac.authorization.k8s.io
  "cmux-manager-web" not found
```

A `RoleBinding`'s `roleRef` cannot change once created, so any `apply` that carries it fails — and
because the input is `STDIN`, the resource name in the error is the manifest's, not something an
operator can grep for. The Makefile's own comment above the target concedes the history: *"The command
as written here had never succeeded: WP25's deploy-log records applying the plain-yaml files one by one
with `-f`, and `make deploy` was never the route that deployed it."* So this is a known-broken target
that is still the documented one.

The roll worked anyway — `kubectl apply` applies resources in order and the Deployment landed before
RBAC was reached, so the image moved and the pod rolled. **That is luck, not design**: a change that
touched RBAC and nothing else would have applied nothing and reported a failure, and an operator could
not tell from the exit code which half landed.

> **Pointed at by** the dogfood roll, which used `make deploy` as documented. *Important* — the
> documented deploy route does not deploy, and its failure mode hides what did.

**Status: Closed** — `0aefefc` on `wp-deploy-gates`, **shape 1**, and shape 2 is rejected on
evidence rather than taste. `make deploy` now applies the six rendered files one at a time in
§10's order, waits for `certificate/cmux-manager-web-tls` to be Ready before the workload, prints
which files landed and which did not, and exits non-zero if any failed. The piped kustomize form is
gone, and with it the two things it could not do: name the file in its errors instead of `STDIN`,
and express §10's ordering at all — a single `apply -f -` submits every object at once, so the
Certificate-before-Deployment constraint was not merely unexpressed, it was unexpressible. The
object set is unchanged and that is measured, not assumed: the base kustomization's only transform
is `namespace: ade-sandbox`, which every object already carries, and
`kubectl kustomize deploy/kustomize --load-restrictor=LoadRestrictionsNone` yields the same 17
(kind, name, namespace) tuples as the six files. `make kustomize` still validates that build.

Shape 2 — compare the `roleRef`, `replace` when the subjects differ — would have made the target
exit 0 on the 2026-12-26 cluster by taking the running app's permissions away. The live
`RoleBinding cmux-manager-web` points at `Role/cmux-manager-web`; the manifest points at
`ClusterRole/cmux-manager-web-namespaced`, which **does not exist in the cluster** and cannot be
created by the credentials on the build host. A replace would have repointed the deployment at a
nonexistent ClusterRole. The target reports the conflict and prints the command that would migrate
it, and leaves the decision to a person.

Verified without touching the cluster, via `make deploy DEPLOY_DRY_RUN=1` (`--dry-run=server` on
every apply): five files apply, `00-rbac.yaml` fails, the Certificate wait reports `condition met`,
the summary names both lists, and the target exits 1.

**Two residuals this entry does not cover, both found while closing it.** Neither is a Makefile
defect and neither is fixed here:

1. The cluster-scoped half of `00-rbac.yaml` (three ClusterRoles, two ClusterRoleBindings) is
   **absent from the cluster**, and the build host's kubeconfig authenticates as
   `system:serviceaccount:ade-sandbox:cmux-dev`, which the API rejects with "attempting to grant
   RBAC permissions not currently held". So `make deploy` will report that file failed and exit
   non-zero on this box until an operator with cluster-admin applies it. The
   `clusterrolebindings … not found` errors quoted above are a *cascade* of that rejection, not
   independent failures — a binding whose `roleRef` names a ClusterRole that was never created
   reports NotFound — which the entry's quotation presented as two problems.
2. The drifted `roleRef` itself. The live binding is older than the manifest that replaced it, and
   nothing in the repo records when or why. Migrating it is a permissions decision, not a code
   change.

> **Residual 1, updated 2026-12-27** (`wp-deploy-sa`, F135): the target now reflects the split
> residual 1 describes. `make deploy` applies the five workload files and exits 0 when the
> workload converges; `00-rbac.yaml` moved to a new `make deploy-rbac` target for the
> cluster-admin operator, and `make deploy` probes for the cluster-scoped documents and prints a
> WARNING naming them on every run until they exist. The exit code is no longer unusable in a
> script — it means *workload converged*, and the RBAC gap stays visible by being printed. The
> drifted `roleRef` (residual 2) is untouched: `make deploy-rbac` still fails on it under a
> namespace-scoped identity and leaves the migration to a person.

---

### F129 — the render → render-check → verify sequence has three traps, and each one silently reverts or fails for a reason the error does not name

The dogfood roll hit all three in one pass. They are separate defects with one shape: **the sequence
that looks like "render, check, deploy" is not that sequence.**

**1. `render-check` depends on `render`, so running it without the same env vars silently reverts the
change.** `render-check: render` re-renders with `CMXW_IMAGE_DIGEST`'s *default* — the v0.1.6 digest —
so a `make render` with a new digest followed by a bare `make render-check` overwrites the new render
with the old one. The following commit then finds nothing to stage and reports "no changes added". I hit
this and the commit silently did nothing. Both targets must be given the same
`CMXW_IMAGE`/`CMXW_IMAGE_DIGEST`/`CMXW_LB_IP`.

**2. `render-check` compares against *committed* state, so it must run after the commit.** Its check is
`test -n "$(git status --porcelain -- deploy/plain-yaml)"` — it fails if the render is uncommitted. So
the order is render → **commit** → render-check, which is the opposite of what the names suggest.

**3. `make verify` compares the binary's `git describe` against the manifest's `RELEASE_VERSION`, and a
dogfood roll can never satisfy both.** The binary carries `VERSION ?= $(shell git describe --tags
--always)`, which on this tree is `v0.1.6-158-gd5f3f91`; `CMXW_VERSION` defaults to `RELEASE_VERSION`,
`v0.1.6`. For a release the two coincide because the tag is cut from the tree. For a dogfood roll they
do not, and `verify` fails with `cmxweb_build_info reports version=v0.1.6-158-gd5f3f91, manifest says
v0.1.6`. Rendering `CMXW_VERSION` as the *current* `git describe` does not fix it either — the describe
moves every time you commit the render, so it is always one commit stale. The manifest must be rendered
with the version the **binary** carries, read back from the running pod.

> **Pointed at by** the dogfood roll, which hit all three in sequence. *Important* — trap 1 loses work
> silently and trap 3 makes the final gate fail for a reason that reads like a versioning mistake.

**Status: Closed** — `1460c73` (traps 1 and 2) and `4e1550e` (trap 3) on `wp-deploy-gates`. All
three, and trap 1's fix is stronger than the entry's first option.

**1 — the silent revert.** Passing the inputs through was not enough, because the trap is not that
the inputs go missing: it is that a *bare* `render-check` re-renders with the defaults and then
finds a clean tree, so it prints `ok` and the commit that follows stages nothing. A false pass is
worse than a failure — the gate pronounced the tree consistent a moment after deleting the work it
was grading. So the render is now only allowed to overwrite a tree that agrees with it: if
`deploy/plain-yaml` is dirty on entry it is snapshotted, and if the render *rewrote* anything the
snapshot goes back and the target fails naming the inputs it would have used. Only content
differences count, so an untracked stray reaches the committed-state check instead of tripping the
guard. Verified both ways: a dirty tree rendered with a different digest fails and comes back
byte-identical; an untracked stray does not trip the guard and reaches the order message.

The entry's alternative — "fail loudly when the digest is at its default while a render was just
made differently" — needs a way to tell a default from a passed value, and `$(origin …)` would
give it, but it would still let the render run before the verdict. The snapshot guard needs no
such distinction and protects a hand edit as well as a roll's render.

**The default digest was the live form of this trap, and the entry did not name it.**
`CMXW_IMAGE_DIGEST`'s documented job is "the value that makes a default render reproduce the
committed manifest"; the roll (`007577f`) moved `30-deployment.yaml` to `sha256:607007e3…` and left
the line on the v0.1.6 release digest, so a bare `make render` rewrote the Deployment back to the
release image, `render-check` failed on its own overwrite, and CI's `manifests` job — which runs
bare `make render-check` — was red on a tree whose other gates were green. The default now carries
the rolled digest, `sha256:` prefix included: the template substitutes `__IMAGE_DIGEST__` into a
comment as well as the image ref, only the ref is normalized, and the golden was rendered with the
prefix, so a bare-hex default reproduces every line except that one. The wart underneath is the
template's — a comment slot that renders a value makes the golden depend on the *spelling* of an
input — and fixing it means editing `deploy/templates/**`, a re-render-everything change. Filed,
not forced.

**2 — the order.** Now stated in `render-check`'s comment, in its failure message, in
`make push-local`'s closing hint, and in `docs/deployment.md` §11.1, which is rewritten around the
real sequence (build → render → commit → render-check → deploy → verify) and no longer tells the
operator to `make render CMXW_IMAGE=<repo>@sha256:…` — a form that fails outright now that
`CMXW_IMAGE_DIGEST` has a non-empty default, since `render-manifests.py` rejects an `@`-bearing
image plus a digest.

**3 — the version.** The entry's option 2, as recommended: `vX.Y.Z-<commits>-g<sha>` satisfies a
manifest reading `vX.Y.Z`. Releases stay strict, a dogfood roll verifies clean, and no moving
string enters a golden file. Mutation-checked eight ways against the live pod — `v0.2.0`,
`v0.1.6-158`, `v0.1.6-dirty`, `v0.1.60-1-gabcdef0` (a longer tag that merely starts with the
manifest's string), `v0.1.6-158-gXYZ9999` (non-hex) and `v0.1.6-158-gd5f3f91-dirty` all fail with
rc=2; `v0.1.6-158-gd5f3f91` and bare `v0.1.6` pass. Deleting the tolerance makes the real dogfood
case fail, so it is load-bearing. The battery also caught a bug in the fix itself: the restructured
`case` had lost its `exit 1`, so a failing comparison printed FAIL and exited 0.

**The interaction with F127 is closed from the other side.** A dogfood roll no longer needs a
commit-scoped TAG by hand (it is the default), no hand-read version for the manifest (verify
accepts describe's shape), and no per-file apply (`make deploy` does it and reports which half
landed). §11.1 says all of it.

Residual not fixed here: `docs/plan.md`'s v0.1.6 row still asserts that `Makefile:103` pins the
v0.1.6 release digest. That sentence is stale as of this change and plan.md is not in scope to
edit.

---

### F130 — `TestWSLivePollDiff` is an intermittent `-race` flake, and it makes `-count=20 -race` unusable as a gate

F124 made `internal/api` `-count`-safe: the three process-level registries are snapshotted and restored
per test, and `go test ./internal/api -count=20 -race` went from **19 failures in 20** to **0**. That
was measured and it held — but the command is still not a reliable gate, because a *second* flake lives
in the package.

`TestWSLivePollDiff` fails intermittently under `-race`. Two independent measurements disagree about
how often:

| who | runs | result |
|---|---|---|
| the F125/F126 package | 5 | 3 FAIL, 2 ok |
| the post-merge verification | 1 | 0 failures |
| F124's own verification | 2 | 0 failures both |

So the rate is somewhere between 0 and 60% and depends on machine load — which is worse than a fixed
rate, because a green run proves nothing.

**The signature** (from the agent that chased it): the first poll reports `drift add sess-one` where
`sessions update sess-one` is expected, and the update arrives late on the second poll. That is the
informer generation not having propagated to the projection's ETag by the time `awaitCache` releases —
the same *shape* as F123's ordering race, in the logs path rather than the exec path.

**It is pre-existing.** The agent verified it by stashing its own changes and running the base tree:
`go test ./internal/api -run TestWSLivePollDiff -count=10 -race` failed about 2 runs in 4 with the
Go tree identical to `a2823c3`. So it is not F124's doing and not the F125/F126 package's.

> **Pointed at by** the F125/F126 package, which reported it rather than papering over it, and
> confirmed by the post-merge verification's clean run — the disagreement between the two is itself the
> finding. *Important* — a gate that is green sometimes and red other times is worse than no gate: it
> teaches you to re-run until green, which is how a real regression gets waved through.

**Status: Closed** — `fe6cfee` on `wp-pollfix`, and it needed no production change.

The entry's second shape, with one correction the first shape forces. Waiting for the *frame* cannot
close this test on its own: the delta set a poll produces is identical whether the last informer
increment is still queued or already applied — an update delta appears the moment the generation moves
past the baseline, and nothing in the frames says whether another increment is pending — so the second
poll's "owes nothing" assertion would still race. What distinguishes the two states is the counter
itself, so the test waits on it: `awaitGeneration(t, fixture.router, 2)` after `awaitCache`, the same
bounded-poll shape `awaitCache` and `awaitAudit` already use. The `2` is the scenario's own arithmetic
— one increment per informer delta: the fixture's initial list adds sess-one, the test's create adds
sess-two, every other informer lists empty — and the comment at the call site carries it, so a future
fixture change has to move both numbers together. Every assertion is unchanged: add, update, seq order,
ring replay, empty second poll.

Measured, because a green run of an intermittent flake proves nothing:

| when | command | failing iterations |
|---|---|---|
| baseline, unfixed tree | `-run TestWSLivePollDiff -count=30 -race`, 12 invocations (10 failed) | 14 / 360 |
| fixed | same, 12 invocations | 0 / 360 |
| mutation — barrier commented back out | same, 4 invocations | 8 / 120 |

The mutation row is the load-bearing one: removing the barrier restores the failure at a measurable
rate, so the barrier is what closes the race and the test still measures the drift-detection contract.
The mechanism, for the record: `processDeltas` puts the object in the indexer — what `awaitCache`
polls — and only then hands the delta to the event handler on the listener goroutine, which is what
bumps the generation the projected ETag carries (api.md §1.5). `awaitCache` releasing means the delta
was *stored*, not *delivered*; under `-race` the gap widens enough that the first poll projects
sess-one with the generation the snapshot baselined, the update is missing, and the late increment
makes the second poll non-empty — the signature this entry recorded, plus a ring-count failure the
recorded signature did not name.

Note the interaction with F124: that entry's claim is that the package is `-count`-safe, which is true
of the *registry isolation* it fixed and not of the package as a whole. The two are different defects
with the same symptom, and F124's fix should not be read as closing this one.

---

### F131 — lease rows written before F120 are unreachable from the list, which now resolves to the pod only

F120 made `handleLeaseIssue` store its row under the **resolved pod** name, and F125 made
`handleLeaseList` list under the pod only. A lease row written *before* either change — stored under
the StatefulSet's name, because that is what the caller typed — is therefore invisible to the list.

The F125 package found this and judged it out of scope, correctly: reaching those rows means
double-listing under both spellings and merging the result, which is more than a name-resolution fix.
It is a small population (only leases issued before the change) but the failure is silent — the lease
exists in the store and the list does not show it.

> **Pointed at by** the F125/F126 package, as a consequence of its own fix. *Minor* — a bounded set of
> pre-change rows on a cluster that has not been dogfooding long.

**Status: Closed** — `58324cd` on `wp-lease-legacy`, shape 1: list under both spellings and merge,
deduplicating on the lease id. `handleLeaseList` still reads the resolved pod first (F125's rows),
then — when the pod's set name is derivable via `ownerStatefulSet`, the same ownerReference-or-
ordinal rule the read spine uses — also lists under the set's name, and merges the two newest-first.
Not shape 2: the entry's own note is the argument — the daemon cannot read the schema at all (F119),
so renaming a key on an unreadable document fixes nothing a consumer sees. Not shape 3: the failure
is silent, and the fix is one extra indexed read.

The dedup rule, and why it is a tiebreak rather than a merge decision: the lease id is a random
per-lease handle (`lease.NewID`, 8 hex of `crypto/rand`), not a function of the machine, and both
stores key rows on the id alone (`MemoryLeases.byID`, Postgres' primary key) — a row's spelling is
its `session_id` field, and one id lives under exactly one spelling. A `Put` of an existing id
replaces the row; it cannot fork it across two spellings. So the two lists are provably disjoint
today, two rows under two spellings are two *different* leases, and the merge shows both — each DTO
carrying its stored `sessionId`, which is how the response says which row is the legacy one. The
rule if an id ever did arrive from both lists (a future in-place rekey): the pod-spelling row wins,
being the spelling every current write uses.

The population claim, **half** verified: under the deployed configuration (`db.driver: memory`) the memory store is an in-process map, so the restart that shipped F120's code is the restart that wiped the pre-F120 rows — that half is verified, and the reviewer confirmed no *new* set-name rows can be produced either, since the single production `IssueRequest{}` site always writes `pod.Name`. The postgres half is **not** verified and is not: `git log -S postgres` over `deploy/plain-yaml/10-config.yaml` and `deploy/templates/10-config.yaml.tmpl` shows the driver has never been anything but `memory` in this repo's history, so no postgres lease rows ever existed either. The correct claim is that the population is empty in every configuration this repo has shipped, and that the fix is forward insurance for the postgres flip rather than a repair of live data. The sentence this replaces advertised itself as verified while half of it was an assumption.

Mutated at its own site: dropping the set's-name read fails
`TestLeaseListShowsALegacyRowStoredUnderTheSetSpelling` and
`TestLeaseListWithBothSpellingsShowsBothLeasesOnce`; dropping the pod's-name read fails
`TestLeaseListStillShowsTheRowIssuedUnderThePodSpelling`; replacing the merge with a
legacy-overwrite fails the both-spellings test. Disabling the id dedup alone fails nothing — the
expected result for a tiebreak the stores make unreachable.

The F119 interaction stands: the rows the merged list returns still carry the schema the daemon
cannot read, unchanged by this fix.

---

### F132 — `leases.session_id` has no index, so `ListBySession` is a sequential scan on a table that only grows

The F131 review caught this and it is the one finding in that review worth acting on immediately,
because the cost is **pre-existing** — F131 doubled it rather than introduced it.

`internal/store/schema.go:110-111` creates only two secondary indexes on the leases table —
`token_hash` and `previous_token_hash`. But `PostgresLeases.ListBySession` queries
`WHERE session_id = $1 ORDER BY issued_at DESC, seq DESC` (`internal/store/postgres.go:251-253`),
which is a **sequential scan**, not an indexed read. And the table only grows: the sweep flips state
and nothing calls `Delete`, so every lease ever issued stays.

F131 made this worse by listing under two spellings, so a lease-list request now performs the scan
**twice**. The memory path has the same shape — `MemoryLeases.ListBySession` is an O(n) map scan under
`RLock` (`internal/store/memory.go:160-171`), now taken twice.

The register entry that closed F131 justified the cost as "one extra indexed read". **That sentence is
wrong** and should not be left standing: there is no such index.

> **Pointed at by** the F131 post-merge review, finding 1. *Minor* today — the deployed driver is
> memory and the table is small — but it is a latent cost on the one driver where the fix has any
> effect, and it grows without bound.

**Status: Closed** (branch `wp-lease-index`, fa66c8b) — the index shipped, which makes the
tradeoff F131's entry claims to have made actually true. `CREATE INDEX IF NOT EXISTS
leases_session_id_idx ON leases (session_id)` joins the other two leases indexes in `Schema`, in
the same idempotent-statement shape as `namespace_grants_sub_idx` (no migration row; there is no
migration story in this repo — the DDL is a Go const re-applied on every start, which is why a new
index needs no ledger entry). Plain `(session_id)`, not composite `(session_id, issued_at DESC,
seq DESC)`: the equality predicate is the selector and one session's rows are few, so the
composite's ordering win is noise the write side pays for on every issue/rotate/sweep. Pinned
twice: the untagged `TestSchemaDeclaresLeasesSessionIndex` (DDL line + the query's `WHERE
session_id = $1`; deleting the line fails it — mutated) and `TestLeasesSessionIDIndex` in
`postgres_integration_test.go` (drop + re-apply + `pg_indexes` probe + EXPLAIN under
`enable_seqscan=off`, mirroring the grants test) — the latter is **skipped without
`$CMXW_TEST_DSN`**, so the real-database half is written but not yet proven against a live
cluster. The memory path is deliberately unchanged: the deployed driver's O(n) scan is over an
in-process map of a handful of leases, and a by-session index structure would be the same
unbounded-growth fix for a cost the review graded Minor.

---

### F133 — three things in the F131 change that are untested, unreachable, or able to fail the request

From the same review. None is a correctness defect — the verdict was **ship** — but all three are
things the next person to copy this pattern would inherit.

**1. The re-sort is untested, and no existing test *can* reach it.** `mergeLeaseSpellings`' only
contribution beyond concatenation is `sort.SliceStable`. In every scenario the three tests can
construct, the input is already descending: `seedLegacyLease` stamps `IssuedAt` from `time.Now()` at
seed time and the POST issues afterwards, so the pod row is always newer and the pod list is read
first. **Deleting `sort.SliceStable` fails nothing.** A direct unit test with a legacy row carrying a
*later* `IssuedAt` than the pod row is ~6 lines, and it is the only way the "keeps §8.2's list
contract across the two spellings" claim is verified rather than asserted.

**2. The dedup guard is provably unreachable, and allocated on every request.** The reasoning holds —
`lease.NewID()` mints a random per-lease handle, both stores key rows on the ID alone, and
`session_id` is a column never a key — so the two lists are disjoint and the `seen` map can never
fire. The comment justifies keeping it against "a future in-place rekey", which is *the one case
F131's own entry rules out*. Keep it if you like, but make the claim true with a unit test (duplicate
id → one row, pod spelling wins) rather than carrying dead code described as a rule no test
exercises.

**3. A server-derived key can now fail the request with a 500.** `writeLeaseError` maps anything that
is not `ErrNotFound` through `WriteAuthError`. If the second `List` fails — plausibly a context
deadline, since it starts later and per F132 is a full scan — a request that would have answered 200
with complete-for-current-rows data now answers 500. The pod rows are already in hand and valid; the
failure is on a key the server invented, not one the caller asked about.

> **Pointed at by** the F131 post-merge review, findings 2, 3 and 4. *Minor*.

**Status: Closed** (branch `wp-lease-index`, 30aada3) — all three, in the shapes the
entry itself recommended:

1. `TestMergeLeaseSpellingsSortsAcrossTheTwoInputs` in `name_spine_test.go` constructs the one
   input shape the handler tests cannot — a legacy row with a *later* `IssuedAt` than the pod row —
   and asserts it lands first. Mutated: inverting the merge's comparator to ascending fails it.
   (Deleting `sort.SliceStable` outright cannot be the mutation here: the `sort` import goes unused
   and the package stops compiling — a broken build, not a test result.)
2. The dedup guard is **kept, with the claim made true**: `TestMergeLeaseSpellingsDeduplicatesOnID-
   WithThePodRowWinning` feeds the merge one id in both lists directly and asserts one row survives
   with the pod spelling and its payload. Mutated: removing the guard (and its now-unused `seen`
   declaration, or the build breaks) fails it. The allocation stays — one small map per lease-list
   request on a route that already does two issuer reads — and the function's comment now points at
   the test instead of resting on prose.
3. The decision on the second read's failure is **keep failing, with the reason recorded in the
   handler** — the opposite of degrading, and the index is why: pre-F132 the plausible failure was
   a deadline on a sequential scan, and with `leases_session_id_idx` both reads are indexed probes,
   so a failure now means real infrastructure trouble that usually dooms more than this read.
   Degrading would also need a signal the response cannot carry — the DTO and openapi.yaml have no
   "partial" field — so a 200 would silently hide the legacy rows, reintroducing F131's exact
   defect by our own hand. The 500 is not silent: `WriteAuthError`'s F-10 sink keeps the full error
   under the request id, and the caller can retry.

---

### F134 — the entire Postgres layer is verified by tests that never run, and the cluster-integration home is a placeholder that advertises tests nobody wrote

The "text-only guarantee" pattern recurred three times this session — F111 (postgres ordering pinned
by nothing), the `COVERAGE.md` misroute, and a commented-out `CREATE INDEX` passing a `strings.Contains`
pin. This is the systematic sweep for the rest, and it found two things worth naming.

**1. Nine Postgres round-trip tests exist and CI runs none of them.**
`internal/store/postgres_integration_test.go` carries `//go:build integration` and skips without
`$CMXW_TEST_DSN`:

```
TestPostgresLeasesRoundTrip      TestPostgresUsersRoundTrip
TestPostgresNamespaceGrants…     TestPostgresTerminalSessionsRoundTrip
TestPostgresAuditRoundTrip       TestPostgresAuditQueryWindows
TestPostgresConfigHistory…       TestNamespaceGrantsSubIndex
TestLeasesSessionIDIndex
```

`.github/workflows/` contains **no** `tags integration` step and no `CMXW_TEST_DSN`. So every one of
those nine skips on every CI run, on every machine without a DSN, forever. That is the whole
explanation for the coverage number the matrix reports for `internal/store` — 52%, against a package
whose *other* driver is well covered. The untagged half pins statement *shape* at the driver seam;
the behavioural half — that a row written comes back, that the index exists, that ordering holds — is
written and never executed.

**2. `test/integration_test.go` is a placeholder that names tests nobody wrote.**
Two tests, both skipping without a kubeconfig (`TestRouterAgainstACluster`, `TestSessionListAgainstACluster`).
Its own docblock says: *"M3 has one place to add the tests that only make sense against real objects —
informer sync against a populated namespace, a pod delete round-trip, a log stream."* **None of those
three were ever added.** The file reads as coverage and is a promise.

> **Pointed at by** the systematic sweep the user asked for after the pattern recurred three times.
> *Important* — not because either file is broken, but because both are the shape this register keeps
> catching: a guarantee that exists as text, guarded by a condition that is never true in the run that
> matters.

**Status: Open** — the two halves have different costs and the second is the cheaper:

1. **Give CI a Postgres.** A `services:` block with a postgres container and `CMXW_TEST_DSN` set makes
   all nine run on every push. This is the one that closes a real coverage hole — the store's postgres
   driver has never been behaviourally tested anywhere automated. It also retroactively strengthens
   F111's and F132's pins, which currently rest on text because their behavioural counterparts skip.
2. **Either write the three named tests or delete the promise.** `test/integration_test.go`'s docblock
   advertises informer sync, a pod delete round-trip and a log stream against a real cluster. Either
   they get written (they need a cluster, so likely a kind or an envtest in CI, or they stay manual and
   the docblock says so plainly) or the docblock stops implying they exist.

Note the interaction with F132's and F111's entries: both record that a postgres guarantee is pinned
only by text "until a cluster runs it". This entry is the reason no cluster ever will.
### F135 — `make deploy`'s exit code cannot be used in a script: a perfectly successful workload roll always exits 1

F128's residual 1, promoted from a footnote to the defect. F128 closed by making `make deploy`
honest — per-file applies, named failures, non-zero exit — and recorded, as a residual, that
`00-rbac.yaml`'s cluster-scoped half (three ClusterRoles, two ClusterRoleBindings) is absent from
the cluster and the build host's identity (`system:serviceaccount:ade-sandbox:cmux-dev`,
namespace-scoped) cannot create them: the API rejects every ClusterRole in the file with
"attempting to grant RBAC permissions not currently held", and the `clusterrolebindings … not
found` errors are a cascade of that rejection. The consequence F128 did not draw: with the file in
the loop, **every roll exits 1**, including a roll where the workload converged perfectly — so the
exit code carries no information a script or CI gate can rely on, and the two failure modes on the
table were both unacceptable: an always-red target, or `|| true` over an operator's step.

> **Pointed at by** the `wp-deploy-sa` task: "the exit code cannot be used as a pass/fail signal
> in a script or CI, because a perfectly successful workload roll always exits 1." Verified
> against the live cluster 2026-12-27 — `make deploy DEPLOY_DRY_RUN=1` reproduced the F128 shape
> exactly (five files apply, `00-rbac.yaml` fails, exit 1) before any change was made.

**Status: Closed** — `wp-deploy-sa`, **shape 1 (the documented split), plus option 2's visibility
rule**, option 3's detection kept as a *report* rather than as behaviour. The two-principal model
is now what the targets execute, and `docs/deployment.md` §10.1's table says who runs what with
which identity:

- `make deploy` — the **workload** half: the five workload files, one at a time in §10's order,
  the Certificate wait and the per-file summary kept from F128. Its exit code means exactly one
  thing: **the workload converged**. It does not apply `00-rbac.yaml` at all — not even its
  namespace-scoped ServiceAccount, because a partial file would leave a half-changed principal
  set behind — and it probes `DEPLOY_CLUSTER_SCOPED`'s five objects and prints a WARNING naming
  the absent ones and `make deploy-rbac` on every run until they exist. The warning does not flip
  the exit code; the gap stays loud by being printed, not by being folded into a number.
  `DEPLOY_RBAC_REQUIRED=1` (a cluster-admin context) turns the warning into a failure.
- `make deploy-rbac` — the **RBAC** half, the operator's step: one whole-file apply, non-zero on
  failure, run as cluster-admin. `DEPLOY_DRY_RUN=1` still proves the identity, because a
  server-side dry-run of a ClusterRole create is itself an authorization check.

Exit-code proof, all against the live cluster (also in `docs/deploy-log.md` §10.2):
`make deploy` exit **0** on convergence (dry-run and real; the real run left the pod at 0 restarts
and 6h53m uptime); exit **1** with `DEPLOY_RBAC_REQUIRED=1` while the documents are absent; exit
**1** on a deliberately broken extra manifest (`99-failproof.yaml`, removed after);
`make deploy-rbac DEPLOY_DRY_RUN=1` exit **1** under the namespace-scoped identity, printing the
identity in use and reproducing the F128 error shape verbatim. A target that always exits 0 would
be worse than F128's; this one exits 0 only when the workload converged and says, every time,
that the RBAC half is somebody else's job.

Two residuals this entry does not close, deliberately:

1. **The drifted `RoleBinding` (F128's residual 2)** — the live binding points at
   `Role/cmux-manager-web`, the manifest at `ClusterRole/cmux-manager-web-namespaced`, which does
   not exist in the cluster. `make deploy-rbac` fails on it with `field is immutable` under a
   namespace-scoped identity and would fail the same way for a cluster-admin who has not first
   created the ClusterRole; the migration (`replace --force` or delete-and-re-apply, after
   confirming the target ClusterRole exists) remains a person's decision, per §10.2.
2. **The auth Secret reports `configured` on every apply** — `10-config.yaml`'s
   `secret/cmux-manager-web-auth` applied as `configured` rather than `unchanged` in every run
   observed on this cluster (2026-12-26 and 2026-12-27), so the workload summary will always
   carry one `configured` line. Cosmetic for the exit code — the file applied — but it is the
   kind of permanent noise that trains an operator to ignore the summary, and it is not this
   entry's to fix. (Not the `last-applied-configuration` annotation churn WP25's first pass saw:
   those objects have been applied since, and only this Secret still reports `configured`.)
### F136 — the audit list's three filter columns have no index either; the index audit that closed F132 stopped one table short

The corrected index audit that ran after the original "six queries on `id`, two on `username`"
retraction cleared `config_revisions.target` as the one genuine gap — but the audit walk stopped at
`config_revisions` and never checked `audit_log`, the fastest-growing table in the schema.

`PostgresAudit.List` runs `auditWhere` (`internal/store/postgres.go:415-424`), which binds
`session = $N`, `action = $N` and `actor = $N` for the audit viewer's filters, plus a
`CASE … "at"::timestamptz` window (`:425-430`). Every filtered request pays the bind twice — the
`COUNT(*)` at `:370` and the page at `:381` — and the `audit_log` table (`internal/store/schema.go:141`)
has no secondary index at all: `seq`'s PRIMARY KEY and `id`'s UNIQUE are its only keys, so every
filtered read is a **sequential scan** on the table that grows with every logged request.

Two of the three are indexable as-is; the third is not cheaply:

- `session`, `action`, `actor` — plain btree equality indexes would serve them, but this is the
  write-hottest table in the schema: every additional index is paid on **every** audit append, and
  the unfiltered list (`ws.go`'s live tail, `AuditQuery{Limit: …}` with no filters) never touches
  them and would keep planning off the PK's seq order regardless. That tradeoff is a judgment call
  about which filters the deployed UI actually uses, and it was not made here — the entry stays
  Open rather than shipping three indexes on faith.
- The `"at"` window is **not** indexable in this shape: `"at"::timestamptz` is not IMMUTABLE
  (the cast resolves against the session TimeZone), so no plain or expression btree can serve it,
  and F7's CASE guard deliberately evaluates the regex per row. A fix here is a column change
  (store timestamptz properly), which is the `//go:embed migrations/*.sql` conversion's first
  customer, not this file's.

The memory driver's `matchAudit` has the same O(n) shape as `MemoryLeases.ListBySession` behind
F132 — deliberately unfixed there for the same reason (in-process slice, Minor cost, no index
structure to add without redesigning the driver).

For the record, what the same audit **did** fix on branch `wp-store-indexes`, where the corrected
analysis had one error of its own: it cleared "namespace" because `namespace_grants` carries
`UNIQUE (namespace, sub)` — a different table. The namespace filter that actually runs per request
is `PostgresTerminalSessions.List`'s `WHERE namespace = $1` (`internal/store/postgres.go:879`)
against a table whose only keys are `id` and `name` UNIQUE. Both `config_revisions.target`
(`postgres.go:488`) and `terminal_sessions.namespace` shipped composite `(col, seq)` indexes —
composite rather than F132's plain `(col)` because a target's revision history and a namespace's
session list accumulate for the life of the table, so the backward index walk beats gather-and-
top-N-sort as the OFFSET grows — pinned at the const level by uncommented-DDL-line assertions
(stronger than F132's `strings.Contains`, which passes on a commented-out line) and at the
integration level by drop + re-apply + `pg_indexes` + EXPLAIN probes that skip without
`$CMXW_TEST_DSN`.

> **Pointed at by** the post-F132 index audit — this entry's own citing sites are
> `postgres.go:417/420/423` and `schema.go:141`, quoted above. *Minor* today — the deployed
> driver is memory and the audit table is small — but it is the same latent unbounded cost F132
> filed, on the faster-growing table.

**Status: Open** — the three equality indexes are a write-tradeoff judgment this branch did not
make, and the `"at"` window needs a schema change, not an index.

---

### F137 — the exec and logs WebSockets had no namespace-scope check at all, while every REST session route did

Filed by the 2026-12-27 security review and confirmed independently before the fix shipped.

`sessionScope` appeared **zero** times in `internal/api/ws.go` and `internal/api/exechub.go`, and
`git log -S sessionScope` on both files was empty: the check had never existed on either path. All
seventeen REST session routes resolve through `sessionPod` (`internal/api/sessions.go:178`), which
enforces the caller's grant set and answers 404 on a namespace outside it. The two WebSocket
handlers called `resolvePod` — the *unscoped* half of the same helper — and went straight to the
cluster.

**The failure.** A member whose grant set was `{"team-a"}` dialling
`GET /api/v1/ws/exec?session=<pod-name-in-team-b>` passed `RoleMember`'s role gate, resolved out of
the informer cache regardless of namespace, and was attached to `pods/exec` with `tty=true`: a root
shell in another tenant's machine. The same shape on `/ws/logs` (`RoleReadOnly`) let any
authenticated caller read any watched namespace's logs.

**Why the comment made it survivable.** `ws.go:355` read *"the scope ruling stays where it was, in
the hub, and is not added here"* — a comment asserting a control that had never existed on either
file. This is the register's recurring defect class (F111's postgres ordering pinned by nothing, the
`COVERAGE.md` misroute, the commented-out `CREATE INDEX` passing a `strings.Contains` pin, F134's
CI that never runs): prose that reads as a guarantee is not a guarantee, and here it was the reason
the gap was not noticed. The comment is now replaced with one stating the control that exists and
recording that the old one described a check that was never there.

**The fix.** `wsSessionPod` is the socket-side twin of `sessionPod`: resolve, apply `sessionScope`,
and answer the same three branches — 404 for an unknown name, the §1.3 envelope for a resolver
error, and *the same 404* for a pod outside the grant set, so "absent" and "not yours" are one shape
and the socket path is no enumeration oracle. It runs **before** the upgrade, because once 101 is on
the wire there is no status code left to answer with and the only remaining channels are a close code
(which `live.ts` branches on) and the audit log. It is not `sessionPod` itself and cannot be:
`sessionPod` takes its identifier from `pathParam(req, "id")`, while these handlers carry theirs in
`?session=`, and reuse would have meant forging a path parameter.

Admins cannot be locked out — `sessionScope` returns nil for them before it reads Namespaces — and
the test asserts it.

**Status: Closed**, merged `149372f` (`wp-ws-scope`). Verified by mutation on the merged tree rather
than on the report: neutralizing the scope branch (`false && !scope[...]`) fails both
`TestWSExecScopeRuling` and `TestWSLogsScopeRuling` with `the cross-namespace dial upgraded (101)`,
and the build stays green under the mutation, so the failure is a test result and not a broken build.

---

### F138 — the machine bundle's `image` was substituted into YAML as text, and a commented-out PoC hid the weaponized form

Filed by the 2026-12-27 security review; the fix's own verification found something worse than the
review's proof of concept.

`handleSessionCreate` validated `name` against `dnsNameish`, `template` against `{cmux, orca}` and
`namespace` against the caller's grant set, but checked `image` **only for being non-empty** — and
`internal/kube/machine.go` substituted it as raw text into the template, which places it as an
unquoted scalar. A member of `team-a` posting an image carrying a newline widened the scalar and
`securityContext` became a sibling key of `image` inside the container. Nothing in `deploy/` sets a
Pod Security Admission label on managed namespaces (see F140), so a privileged container plus a
`hostPath` mount is node root and from there the cluster. `POST /api/v1/sessions/{id}` is
`RoleMember`.

**The finding that matters more than the fix.** The reviewer's verbatim payload is *accidentally*
blocked on the unfixed tree: **both machine templates carry `__IMAGE__` in their header comment**, so
the payload also injects there and mints a garbage leading document (`kind: ""`) that `applyDocument`
rejects. A PoC failing closed reads as "not exploitable". The **laundered** variant — giving the
comment copy a valid `apiVersion`/`kind`/`metadata.name`, keys `corev1.Container` ignores — applies
cleanly and yields an attacker `Service/evil-svc` *plus* the machine's StatefulSet with
`securityContext.privileged: true`. That laundered form is the test's primary case now. The
`---` second-document form is fail-closed *by template position* (a mid-document `---` strands the
template tail and fails the decode) — position luck, not a guarantee.

**The fix removes the class rather than the instance.** `renderMachine` substitutes a fixed sentinel
(`machine-image.invalid`, RFC 2606 — unresolvable, so a lost field-set fails closed by failing to
pull rather than running something unintended) for `__IMAGE__`, and `applyDocument` sets the real
image as a *field* on the typed `appsv1.StatefulSet`. The caller's value never becomes YAML text at
any point. Boundary validation is added on top, not instead, because the other placeholders are
still text-substituted and the seam needs its own contract: `ociImageRef` on the image, DNS-1123 on
the namespace, `safeScalar` (`^[A-Za-z0-9._-]+$`) on every remaining text-substituted value in
`validateMachine`.

`__NAMESPACE__` needed the same treatment and got it — it was the one channel unvalidated for admins,
whose grant set is nil-scoped. F110's required-image rule and the blank rejection are untouched, and
the scalar gates run after the required-field and membership checks so the existing error ordering
survives.

**Status: Closed**, merged `e1b77ae` (`wp-provision-image`). Three mutations, each grep-confirmed:
reverting the sentinel to `spec.Image` fails the render test; deleting the typed-assignment loop
leaks `machine-image.invalid` onto the applied object; deleting the boundary check returns 201 on
all three payloads.

---

### F139 — `/terminals` leaked the fleet index and let any member delete any member's terminal

Two findings in one route, filed by the 2026-12-27 security review.

**(a)** `GET /api/v1/terminals` computed `scope` and then never applied it to the rows when
`?namespace=` was empty — `if scope != nil && nsParam != "" && !scope[nsParam]` guards only the
explicit-parameter case, and `TerminalSessions().List` takes no owner or namespace filter, so the
filter had to live in the handler. `handleSessions` already did exactly that filter; this route did
not. A member granted `team-a` calling the route with no parameters received every `ts_` row in the
cluster — machine name, namespace, **owner username**, tmux session name and socket. A fleet-wide
inventory of who is running what across every tenant, from a `RoleMember` credential.

**(b)** `terminalRow` checked `scope[row.Namespace]` and nothing else, so a member granted `team-a`
could `GET` and `DELETE` another owner's row. DELETE runs `terminalKillCommand` — `tmux -L cmux-<owner>
kill-session -t <name>` on the pod — then removes the row: the victim's shell and its 20,000-line
scrollback die, and they are left with no row by which to name the session for a delete of their own.

**The authorization model the review called contradictory is settled as both, layered.** The exec
hub's per-user socket isolation (`-L cmux-<appuser>`) was the correct primitive and the REST path now
agrees with it: the namespace grant set decides which namespaces a member may address at all,
ownership decides which rows within them, and admins bind neither. A `ts_` row names a tmux server
and DELETE execs against it, so the row's capability belongs to its owner alone. Both denials answer
one 404 shape, so the enumeration-oracle ruling holds. `listTerminalsScoped` now intersects the
grant set the way `handleSessions` does; `terminalRow` checks owner alongside namespace.

**Status: Closed**, merged `e175ff3` (`wp-authz-lifecycle`). Independently re-verified on the branch:
`if scope[row.Namespace]` → `if true` fails `TestTerminalsListMemberSeesOnlyGrantedNamespaces` with
the leak named in the message, build green under the mutation. The agent's eight mutations killed
seven; the eighth — removing `sub.Role != auth.RoleAdmin` from `terminalRow` — is **structurally
unkillable**, because `sessionScope` returns nil for admins so the branch is never entered. The
clause is retained as defense-in-depth and the entry says so rather than claiming a test for it.

---

### F140 — residue from the 2026-12-27 security review: four things the fixes did not close

Filed while verifying the F137–F139 merges. None is a regression the fixes introduced; each is a
boundary the sanctioned fix deliberately stopped at, recorded here so it is not mistaken for an
oversight.

1. ~~**`/ws/live` projects pods unscoped**~~ — **CLOSED at `7d4e6f2`** (`wp-wslive-scope`), and it was the same missing-scope shape as F137, a second instance. The `sessions` and `drift` live resources called `ListPods()` with no filter, so a read-only member received every watched namespace's pod summaries where the REST list intersects the grant set. Scope is now threaded through the resource closure as a `*wsLiveState` field (the closures fire from the two-second poll, long after any request exists), `sessionScopeFor` is `sessionScope`'s ruling over a resolved subject so there is one ruling rather than two, and `drift` filters identically because a live resource broader than its REST twin is the one direction never allowed. **Filtering at the projection *is* the subscription filter here** — `wsLivePoll` re-runs the closure and diffs against the filtered index, so an out-of-scope pod emits no delta at all; `TestWSLiveScopeStreamIsFiltered` pins the stream and not merely the snapshot, because filtering the initial list while leaving the stream open would be a half-fix. Verified by mutation: `wsScopedInScope` → `return true` fails all three tests and names the leak. The remaining three items below are unchanged.
   It was left out of the critical deliberately: the closures take `(r, ctx)` and carry no request,
   so threading the caller's scope is a behaviour change that deserved its own review rather than a
   bolt-on to a deployed critical. That review is what closed it. Info-level throughout — no
   data-plane access, but a cross-tenant inventory of what machines exist.
2. **F5's residual window.** `adopt` now arms the idle countdown, but a panic *inside* the
   `ExecStream` dial — between `wsExecResolve`'s registration and `adopt` — still leaves a
   registered session with no stream, no timer, and its §14 slot held. Closing it needs a reaper
   change (deregister and release when `stream == nil`) plus a `sync.Once` guard on `close(s.ready)`,
   since a reaper could fire during a multi-minute dial and race `adopt`'s close. That is reap
   semantics beyond the finding's sanctioned fix.
3. **No Pod Security Admission label on managed namespaces.** `EnsureNamespace` stamps no
   `pod-security.kubernetes.io/enforce`, so F138's privileged-container escape had no second line of
   defence behind it. Stamping one is a cluster policy decision for the cluster owner, not a code
   decision, which is why it was filed rather than made.
4. **Two accumulation and cost notes.** `listTerminalsScoped` pages the whole table in memory and
   ignores `?cursor=`, identical to `handleSessions`' existing behaviour — correct for authz, expensive
   at fleet scale. And `markTerminalSeen` plus the reaper leave `ts_` rows for *ended* sessions
   forever, so a long-lived fleet accumulates rows of dead terminals in `/api/v1/terminals`; with
   F139(a) fixed those are at least scoped per member, but the retention is a state-modeling product
   question, not an authorization one.

**Status: Open, narrowed** — item 1 closed at `7d4e6f2`; items
2–4 are deliberate boundaries, recorded rather than deferred silently.

---

### F141 — `kubectl auth can-i` answers a different question than the one it is asked, confidently

The finding that shaped F142's implementation, filed separately because the trap outlives the fix and
because the next person will reach for the same primitive. Asked whether this identity may apply the
cluster-scoped half of `00-rbac.yaml`, the natural detection primitive returns **yes**:

```console
$ kubectl auth can-i create clusterroles.rbac.authorization.k8s.io
Warning: resource 'clusterroles' is not namespace scoped in group 'rbac.authorization.k8s.io'

yes
$ kubectl auth can-i --list | grep clusterrole
[clusterroles.batch/…]  … create, update, patch …
```

and the authoritative answer to the same question is **no**:

```console
$ kubectl apply --dry-run=server -f deploy/plain-yaml/00-rbac.yaml
Error from server (Forbidden): … clusterroles.rbac.authorization.k8s.io "cmux-manager-web-namespaced"
is forbidden: user "system:serviceaccount:ade-sandbox:cmux-dev" … is attempting to grant RBAC
permissions not currently held:
{APIGroups:[""], Resources:["configmaps"], Verbs:["get" "list" "watch"]}
{APIGroups:[""], Resources:["pods/exec"], Verbs:["create"]}
…
```

Both are correct about their own question. `can-i` and `--list` answer from **object-level rules**:
this identity may create a ClusterRole. The API additionally enforces a
**privilege-escalation check on the contents** of what is being created — a role may not grant
permissions the caller does not itself hold — and no object-level verb query can express that,
because the answer depends on the document, not on the resource. A `can-i`-based detection would
therefore conclude "this identity can apply the RBAC", proceed, and fail at the moment it mattered.

The general form, which is why this gets its own entry: **the primitive that looks like it answers
the question answers a neighbouring one, and its output carries no hint that it did.** That is this
register's recurring text-only-guarantee class with the confidence dial turned up — a wrong answer
that arrives formatted as an authoritative one is more expensive than a missing answer, because
nobody re-checks it. `scripts/deploy.sh`'s header says this in as many words, next to the measured
output, because a comment is the only place the next reader will look; `scripts/test_deploy.sh`
grades both worlds so the substitution is a red test rather than a plausible simplification.

> **Pointed at by** the `wp-deploy-detect` task: *"I measured this on the live cluster, and the
> obvious detection primitive gives the wrong answer… `can-i` cannot see that. A server dry-run
> can, because it is the real authorization decision."* Re-measured independently on this cluster
> 2026-12-27 before any change was made, both commands and both answers above.

**Status: Closed** — `wp-deploy-detect`, by document rather than by fix: there was no defect in the
tree to repair, only a trap in the tooling. The finding is recorded where the next implementation
will read it (`scripts/deploy.sh`'s header and the `deploy:` recipe's docblock), it is reproduced
in `docs/deployment.md` §10 and `docs/deploy-log.md` §10.4 with the measured output, and
`scripts/test_deploy.sh` fails if the detection is ever swapped for `can-i`. No code change is owed;
the entry exists so that "we already measured this" does not have to be measured again, and so that
a future author who reaches for `can-i` to ask about a document's *contents* finds the answer here
first.

---

### F142 — `make deploy` asserted a principal instead of asking the cluster, and skipped a document by filename

F135 closed by splitting `make deploy` into two principals, and it closed *here*: the workload half
converges, the RBAC half is reported. But the split it shipped is a hardcode wearing a docblock.
`Makefile`'s `deploy:` recipe carried

```sh
if [ "$$f" = "deploy/plain-yaml/00-rbac.yaml" ]; then
    echo "==> skipping $$f — cluster-scoped RBAC, the operator's step: 'make deploy-rbac'";
```

— a **filename comparison** — and the recipe's comment asserted the conclusion: *"the target now
says so instead of pretending it can … Creating ClusterRoles needs cluster-admin, and the build
host runs as `system:serviceaccount:ade-sandbox:cmux-dev`"*. That is a measurement about this
cluster's credentials written into the target as if it were a property of the target. On the
operator's laptop, or on any context that genuinely can apply the RBAC, `make deploy` still skipped
the file and still printed "run `make deploy-rbac`" — a target permanently unable to do half the
deploy it was told to do, with a comment explaining why that is correct.

The consequence is the shape this register keeps meeting: **a text-only guarantee.** The target
described its own behaviour honestly and the description was true on one machine. Nothing in the
tree asked the cluster anything, so nothing could be wrong when the world changed — which is also
why nothing was ever tested.

> **Pointed at by** the `wp-deploy-detect` task, quoting the user: *"we should roll things out with
> haste. Like the kaniko builds, when running in k8s (as you are) certain things should be
> excluded - make deploy should detect and behave appropriately."* And the task's own note on what
> was already true: *"`00-rbac.yaml` is skipped by a filename comparison, and the target asserts
> that this identity can never apply it. On a cluster-admin context … `make deploy` would still
> skip and warn."*

**Status: Closed** — `wp-deploy-detect`. The assertion is now a question, and the logic moved out of
the recipe into a script with a test, because the interesting half of the change is a branch this
box's identity can never take for real.

- `scripts/deploy.sh` (new) dry-runs **every** candidate document against the server before
  applying it and lets the answer decide: allowed → applied for real, so a cluster-admin context
  gets the whole deploy from one target; `Forbidden`/403 → excluded, and kubectl's own message
  printed, whose `{APIGroups: … Verbs: …}` lines name the permissions the document grants that this
  caller does not hold; anything else → a real failure, exit non-zero. There is **no skip list and
  no filename comparison** anywhere in it, so a future manifest this identity cannot apply is
  handled by the same rule instead of needing a second hardcoded case.
- The dry-run is per *file*, deliberately not per object: §10.2's whole-file rule stands (a partial
  `00-rbac.yaml` leaves a half-changed principal set behind), so the file is the unit of both
  detection and application. What is per-document is the answer — kubectl's error names the object
  it refused, and that is what gets printed.
- `scripts/test_deploy.sh` (new) grades it against a stub `kubectl` on PATH — `make deploy-test`,
  joined to the `lint` umbrella and `.PHONY` the way `shell-test:` and `scripts-test:` are, since
  F96's lesson is that a check nobody runs is how this class survives. **Both directions** are
  driven: the stub's "allowed" world makes the target apply `00-rbac.yaml` for real, and its
  "Forbidden" world makes it exclude and report. 19 cases, all green.
- The exit-code contract is unchanged: exit 0 means *workload converged*. An excluded document is
  not a failure; a real failure is never laundered into an exclusion.
- The drifted-`roleRef` rule (F128 residual 2) is kept and graded: `field is immutable` classifies
  as a real failure, and no world in the suite reaches `kubectl replace`.
- **Why the test is a server dry-run and not `kubectl auth can-i`** — the finding that fixed the
  implementation's shape, and the one that outlives it, is **F141**. Object-level `can-i` answers
  `yes` for exactly this document while the API rejects it for privilege escalation, so a
  `can-i`-based detection would proceed and fail. The measured output is in F141, in
  `docs/deployment.md` §10 and in `docs/deploy-log.md` §10.4.

Mutation-tested, each mutation grep-confirmed on the copy before the run: forcing detection to
"always allowed" (the `can-i` world) fails 4 cases; inverting the `Forbidden` classification fails
5; excluding every detection failure fails exactly the immutable-`roleRef` case that owns it; and
reinstating the old filename skip fails 6, including the case that grades "allowed → applied". A
fifth mutation replaces the *stub* with the historical `$1`-only shape via `DEPLOY_STUB_OVERRIDE`
and fails 10 — the harness is not exempt from the rule either.

`DEPLOY_RBAC_REQUIRED` was reconciled rather than deleted, and the reasoning is in the recipe:
detection answers capability, the flag keeps the policy half ("this deploy is expected to leave the
RBAC half converged"), which is not the authorizer's to know. F135's measured combination — the
flag set under a namespace-scoped identity — still exits 1, and the suite grades it by name. The
one behaviour that changes is stated in the script and in §10: under `DEPLOY_DRY_RUN=1` the
post-state probe reports but does not grade, because nothing was written.

One residual this entry does not close: `make deploy-rbac` is still a hardcoded whole-file apply with
no detection. That is deliberate — its job is to *be* the principal and fail loudly when the
identity cannot, and a target that quietly excludes its own reason for existing would prove
nothing. It is recorded here so the asymmetry reads as a decision rather than an oversight.

---

### F143 — a Makefile recipe whose output nothing ran, and a hint that printed its own `echo`

F142's own rewrite introduced this. `wp-deploy-detect` turned `push-local`'s closing hint into a
four-`echo` continuation and left the second and third `echo`s ending in a bare `\` instead of
`; \`. A Makefile continuation is **line-folding**, not a statement boundary, so the shell folded
those two into the `echo` above and `echo` became an *argument* of it. The hint an operator reads
at the end of a build — the interface between "the build finished" and "here are the next three
commands", §11.1's short route — printed:

```
  make deploy && make verify   (exit 0 = workload converged)
                                whether 00-rbac.yaml also lands depends on what the echo                                 authorizer says for the identity in use; where this echo                                 identity is refused, 'make deploy-rbac' is the step
```

`make -s lint` was green on that tree. So were both shell suites, 34 cases between them.

The class is F78's — **a check nobody runs** — wearing a shape this register had not met: the
unrun thing is a *Makefile recipe*, not a script. `scripts/test_deploy.sh` and
`scripts/test_kaniko_build.sh` both stub `kubectl` around `scripts/*.sh`; neither ever executed a
Makefile recipe, and `push-local`'s hint is Makefile-internal `echo` prose. The one gate that does
look at the hint's text — F142's case 19, the pin on that stale RBAC guarantee, which this entry
does not quote verbatim because quoting it trips the pin — is a **source-text** gate, and the text
it graded was fine. The output was not.

**Status: Closed** — `wp-roll-fix`, 2026-12-27.

- Two `;`, and a paragraph in `push-local`'s docblock stating the rule: every continuing line of a
  recipe ends `;`, not `\` alone.
- `scripts/test_push_local_hint.sh` (new), `make push-local-test`, joined to the `lint` umbrella and
  `.PHONY` the way `scripts-test:`, `shell-test:` and `deploy-test:` are. It runs the **real**
  `make push-local` against a stub `kubectl` on PATH — `get pod`, `get job/…`, `apply -f -`,
  `wait`, `logs` — with `VERSION`/`TAG`/`COMMIT`/`NODE`/`CMXW_IMAGE` pinned, so nothing touches a
  cluster, a network or git, and the expected output can be written literally.
- It grades the captured **stdout**: exit 0, the Job reached `apply` with the pinned `nodeName` (so
  the harness cannot pass on a make that never ran the recipe), the digest on its own line, the
  hint as eight separate lines byte for byte in order, and no standalone `echo` token anywhere in
  the output.
- **Why the gate is not a source-text grep**, which is the part worth keeping: `echo "a" \` and
  `echo "a"; \` are one character apart in source and a whole folded line apart in output, so a
  source gate has to reimplement make's continuation rules to say anything and then it is a second,
  weaker implementation of the thing being graded. It is also satisfied by the fix and by nothing
  else — it cannot tell whether the recipe still runs, still parses the digest, or still reaches
  the hint. The precedent for grading the artefact rather than its generator's source is
  `coverage-check`'s docblock: a wrong generator produces a stale-but-self-consistent artefact that
  passes a diff forever.
- Mutation-tested, each mutation grep-confirmed on the copy before the run: restoring the original
  two bare `\` endings fails 2 cases; removing the `;` from the hint's *first* line instead fails
  the same 2, which is why all eight lines are asserted and not only the tail three; and swapping
  in the historical `$1`-only stub (`PUSHLOCAL_STUB_OVERRIDE`) fails 4.

**Residual, open.** The gate grades `push-local`'s hint and nothing else in the `Makefile`. Every
other recipe with a continuation is in the same position — `deploy`, `render-check`, `verify` and
the rest fold the same way, and a missing `;` in any of them is invisible to every gate in the tree.
A general answer needs the stub-`kubectl` harness to grow per-target worlds (a `verify` recipe needs
a cluster with a running workload, a `render-check` needs a committed tree), which is a larger
change than this roll could carry; what is closed here is the precedent and the one target whose
output an operator reads before every roll. The cheaper half that is *not* done: `bash -n` parses
every `scripts/*.sh` but nothing parses the Makefile's recipes for continuation hygiene — `make -n`
over all phony targets would at least prove each recipe assembles, though it would not have caught
this one either, since the folded form is valid shell. Recorded rather than forced.

---

### F144 — the login form is unreachable in every gated profile, and the shipped auth mode is started by no test at all

Two defects, one cause, found because a user opened the live URL and got raw JSON.

**(a) The product defect.** `internal/auth/routes.go:88` puts `/` in `GroupApp`, and
`Table.Lookup`'s second pass resolves every unclaimed deep link to that same row, so the entire SPA
shell is gated. An unauthenticated browser at `/` receives the 401 envelope instead of `index.html`.
`internal/api/login.go:36`'s `handleLogin` 302s to the issuer unconditionally whenever
`Auth.OIDC != nil`, so no server path hands a browser the local form. `web/src/App.tsx:118` —
`onLogin = location.pathname === '/login' || session.status === 'anon'` — **already renders `<Login />`
for an anonymous session**; the client is built for exactly this case and the server never lets it
load. There is no `Accept` content-negotiation branch anywhere in `internal/auth` or `internal/api`.

The deployed configuration makes it worse rather than better: `auth.mode: both` with
`local_enabled: true`, whose manifest comment calls local auth *"the bootstrap floor: works when
freeidp is down"*. That floor is unreachable whenever OIDC is configured — always, here. Combined
with **F61** (a real Chromium cannot complete a sign-in through this issuer), a browser has **no path
in at all**.

**(b) The test defect, which is the reason (a) survived.** The suite never exercises the login form in
a *gated* configuration. The two legs that exercise it (`14-login-form`, `15-logout`) run against
`off` by absolute URL, and `off` is a test-only mode: the form renders there because there is no auth
to redirect through. So the suite tests the local form in the one profile where the defect cannot
appear.

> **Corrected after the fix landed — the original wording overstated this.** It claimed `auth.mode:
> both` was "started by nothing" as though that were itself the gap. `cmd/cmxweb`'s `defaultConfig`
> fills the OIDC endpoint set on **every** profile, so the harness's `local` profile already
> reproduces the deployed shape — gate on, local enabled, OIDC configured — and `handleLogin` 302s and
> `/` gates there exactly as on the shipped pod. `both` differs from `local` only in that OIDC
> *sessions* are accepted, which no local-form leg exercises; a fourth profile would add a port, a
> fourth Makefile probe and a `webServer` entry to grade a difference the legs do not touch. The real
> defect is the one above — the form was never driven in a gated profile — not the absence of a
> profile literally named `both`. Recorded because the stronger claim was in the register first.

**(c) The suite then pinned the defect as the contract.** `01-login.spec.ts:31-38`'s first test is
named *"an anonymous GET / is the 401 envelope the docs promise, not the SPA"* and asserts
`GET /` → 401 `unauthenticated`, with the comment *"If `/` ever moves to the open group, this fails
and the matrix's G4 row has to be rewritten."* `16-oidc-login.spec.ts:261-264` asserts the same on
the oidc profile. A fix therefore breaks two green tests, which is precisely how a defect gets
entrenched.

**(d) And the gaps register had already named it, then closed it.** `docs/testing/matrix.md:330`'s
**G4** reads, verbatim: *"The login **form** is unreachable in a browser in every auth mode except
`off`: `internal/auth` serves the OIDC redirect for a logged-out browser, so Playwright cannot fill
the form."* That is this bug, described precisely, **status: closed** — closed on the grounds that
WP55 wrote a leg exercising the form on the `off` profile, which re-scopes "reachable" to "reachable
where there is no auth". The entry hands the remainder to nobody (*"the fix is `internal/auth`'s to
make"*) and §5 declares **"0 gaps are open."** The register diagnosed its own failure mode — §5's own
prose records a prior cycle of *"filed open, closed by the packages the register pointed at, and stale
in the file that filed them before anyone marked it"* — and repeated it.

**Status: Open** — (a) is being fixed on `wp-login-reach`; (b), (c) and (d) are the durable half and
are what this entry exists for. A fix to (a) alone leaves a suite that cannot see the next instance of
this class.

---

### F145 — the e2e coverage grader measures selector presence, not behaviour, and has no configuration axis

`e2e/COVERAGE.md` reports **47 components found, 47 asserted by e2e, 0 asserted by nothing**. It is
wrong, and its own Method section explains why: *"A spec asserts a component when one of three evidence
kinds hits inside the component's body: a `.class-token` selector, an `aria-label`/`placeholder`/
`title` literal, or a JSX text node, matched against the spec's string literals."*

That is evidence a **string appears**, not that a journey mounts a component, interacts with it, and
observes a consequence. `e2e/lib/coverage.py` contains no reference to `click`, `fill(`, `press(` or
`locator(` — the word "interaction" does not appear in the file. Measured consequences:

- **False negatives that hide real evidence.** `spec_class_tokens`' guard at `coverage.py:312`
  (`(?&lt;![\w$.?!])\.`) does not recognise a selector written as `tag.token`, so the twenty such
  selectors in the suite are invisible — `aside.sidebar` (14 files), `table.table` (6), `button.btn`
  (3) among them. `04:189`'s `svg.spark` is exactly this, which is why `Sparkline`'s only real
  assertion is uncounted.
- **Evidence it never reads.** `coverage.py:379` scans `e2e/journeys/*.spec.ts` only. `e2e/lib/session.ts`
  is never scanned, so `session.ts:190` — `expect(page.locator('aside.sidebar')).toBeVisible()`, which
  16 of 20 legs make on the shell — is invisible, and `Sidebar` is credited on the brand text
  `"cmxweb"` instead.
- **Credit on unrelated text.** `Sparkline` is credited to `04` on the substring `"Trend"`, which
  matches a *card heading*; `ConfigAndKeys` — twelve handlers, three API writes — is credited on one
  hit against its own page heading.
- **No configuration axis.** The grader cannot express "this spec runs against the `off` server", so a
  component covered only where its defect cannot appear reads as covered. This is F144's cause.
- **No skip blindness.** A spec file counts as evidence regardless of whether its tests skipped.

The audit that produced this entry also found **three claims in `docs/testing/matrix.md` that are false
on today's tree**: `:212` says `08` produces a toast (it asserts `.toast-msg` has count **0** — the
reveal endpoint answers 200, so no test anywhere asserts a toast renders); `:337`'s G11 says
`TypeToConfirm` has *"four call sites, four legs"* when `07`'s two gates stop at `toBeEnabled()` and
never submit; and `:359`'s *"0 gaps are open"*.

**The predicted gap list is the acceptance bar for the rewrite.** The audit enumerated 17 gaps it
expects an upgraded grader to report — login unreachable on every gated profile; `both` unstarted;
`Sidebar`/`Tabbar` navigation never clicked; `Toasts` never rendered; `ConfigAndKeys`' three writes
never submitted; `MachineDetail` Pause and Rollout confirmed writes never executed and Restart's
consequence vacuous (`13:319-327` asserts the state label is *unchanged*, which passes whether or not
the pod restarted); `TypeToConfirm` 2 of 4 call sites gate-only; the `Logs` container picker
unreachable on single-container fixtures; `App`'s error branch never rendered; `NamespaceGrantPanel`'s
member read-only arm never rendered; the `oidc` profile mounting 2 of 12 pages; and visual encoding —
colour classes, bar width, path geometry, `aria-valuenow` — unasserted in e2e for `StatusDot`,
`Chip`, `LogRow`, `Meter` and `Sparkline`. **A rewrite reporting 47/47 or "0 gaps" has not been
upgraded; one reporting fewer than ~12 of those 17 has inherited a blind spot rather than closed it.**

**Status: Open** — the grader upgrade and the 17 gaps are a package of their own. Filing the prediction
separately is deliberate: it is the only checkable statement in the entry, and it is what stops the
rewrite from reporting a clean number and calling it done.

---
### F146 — the reachability record has no provenance, so `--reach` can grade a tree that has since changed

`e2e/lib/coverage.py --reach` prints the observed reachability matrix by reading
`e2e/test-results/reachability.json` — a **per-run artifact** written by
`00-reachability-probe.spec.ts`, and gitignored. It carries no commit SHA, no build
stamp and no tree hash.

I found this by trying to verify the grader rather than by reading it. I reverted
`isShellRow` in `internal/api/spa.go` to `return false` — the pre-fix behaviour that
made the login form unreachable — and ran `--reach`. It printed:

```
OK: every started profile hands an anonymous browser the login card
```

and exited 0, on a tree where the form was unreachable. The cause is benign: `--reach`
grades the *last recorded run*, and I had regressed the source without re-running the
probe. My test was invalid. But the weakness is not benign in general — `make e2e`
followed by an edit to `spa.go` followed by `coverage.py --reach` yields a confident
verdict about code that no longer exists.

**That is this register's recurring defect in a new costume.** F132's pin passed on a
commented-out `CREATE INDEX` because `strings.Contains` cannot tell prose from DDL;
F129's digest default claimed to reproduce manifests it could not reproduce; F134's CI
never ran the tests it advertised. Here a check reads a stale artefact and reports
green, and nothing in the artefact says how old it is or what it observed.

**The real gate is sound, and this is not a claim that it is not.** Leg 00's own
assertions run inside `make e2e` against a freshly started server, and I proved that
bidirectionally: with `isShellRow` reverted, leg 00 failed on `local` and `oidc` and
passed only on `off` — the correct shape, since `off` renders the form regardless of
the gate — and after restoring, all three passed. The probe observes; it does not
infer. What is missing is only the binding between an observation and the tree it
observed.

**Status: Open** — the fix is small and worth doing: stamp the record with
`git rev-parse HEAD` plus a dirty flag at write time, and have `--reach` refuse to
print a verdict (or print it marked STALE) when the stamp disagrees with the working
tree. Separately, the 32 gaps in `e2e/COVERAGE.md` are the substantive backlog this
grader produced; they are tracked there rather than duplicated here, and the register
entry that matters is the one that keeps the numbers honest.

---
### F147 — the coverage grader's component terminator does not handle `} as const;`, so its count moves on unrelated edits

`e2e/lib/coverage.py:98`:

```python
END_RE = re.compile(r"^(?:\}|\};|\);|\)\s*;)\s*$", re.M)
```

It matches `}`, `};`, `);` and `) ;`. It does **not** match TypeScript's
`} as const;`, which is how `web/src/pages/CreateMachine.tsx` terminates
`TEMPLATE_DEFAULTS` on `main`. `split_components` uses `END_RE` to find where a
top-level declaration ends (`:109`, `:839`), so a declaration closed with
`} as const;` never terminates and the scan runs on into whatever follows.

**The symptom, observed rather than reasoned:** `wp-image-defaults` added a plain
object const (`DEFAULT_IMAGES`, terminated with a plain `};`) to that same file
and made no other change to it, and the grader's headline moved
**47 → 46 components found**. Nothing was added to the tree and nothing was
removed. A count that moves when an unrelated const is inserted nearby is not
counting components.

**A correction to the report that produced this.** `wp-image-defaults` attributed
the change to *"the lost row is `TEMPLATE_DEFAULTS`"* and said its own `};` line
"correctly terminated it". Neither half holds up: `TEMPLATE_DEFAULTS` is **not** a
row in `e2e/COVERAGE.md` (I grepped it — it is absent), and the branch did not
touch its terminator (`} as const;` is unchanged in the diff). The agent's
observation that something was wrong is right; its explanation of what was wrong is
not, and recording that distinction matters because the explanation would send the
next person to fix a row that does not exist.

The agent also did the right thing in *not* reshaping the source to satisfy the
regex — the temptation was there and resisted. The fix belongs in `END_RE` and in
requiring a declaration to be JSX-bearing before it counts as a component, which
the Method section already claims but the code does not enforce: a plain object
const is not a component by the definition the file itself states.

**Status: Open** — small fix, but it invalidates any coverage number produced before
it, which is the reason it is filed rather than fixed in passing. Every "components
found" figure in this register's history, including the 47 that shipped behind the
login defect, was produced by a terminator that cannot see half of TypeScript's
object-literal spellings.

---
### F148 — `make e2e` produces false failures when run concurrently in worktrees, and that masquerades as product flakiness

`wp-terminal-tabs` reported that leg 19's exec bridge failed **~75% of runs on its branch
and ~50% on the base commit**, measured across eight runs each in a scratch worktree,
and concluded it was "environmental, not a regression from this change". The conclusion
was right and the cause was not identified: **the environment was my own parallelism.**

I run work packages concurrently, and each one runs `make e2e` in its own worktree. Three
agents in flight means three Playwright runs, each starting **three** servers
(`E2E_PORT`, `E2E_OFF_PORT`, `E2E_PORT+1`, `E2E_OIDC_PORT`, `E2E_PORT+2`), each driving a
real Chromium against a real PTY through `e2e/fake-kube-api.mjs`'s SPDY bridge. On one box
that is nine browsers and nine server trees contending for CPU, and a PTY pump that misses
its window reports exactly what the agent saw: the exec socket open, the attach child
running, **zero bytes reaching the socket**.

**Measured on a quiet box, it does not reproduce.** I ran `make e2e` four times back to
back on `main` with spaced ports and reaping between runs: **4/4 green, 79 passed each**.
Leg 19 in isolation: **5/5 green**. The flake appeared only while three agents were
simultaneously running suites.

> **Corrected — this entry must not be read as "there was no bug".** `main` was green
> when I measured, and the concurrent-run contention was real. But `wp-terminal-tabs`
> subsequently reproduced leg 19's failure on a **quiet box, fresh server, leaks
> cleared**, and root-caused it as a genuine regression from its own change: putting
> the per-tab `pid` state back into `Terminal`'s dial-effect dependencies made every
> first attach re-dial and reopen the socket the exec frame had just announced. `main`
> carries the rule against that in a comment — `onSession` is "deliberately not
> `setToken`" — and the change undid it. Fixed at `d535872` by latching the token at
> mount.
>
> So both explanations were true of different things, and conflating them would have
> hidden a real regression behind an environmental excuse. F148 is about the
> *measurement* being unreliable under load; the branch had an actual defect.

Two of my own measurement attempts along the way were invalid and are recorded because both
were my error, not the harness's:

1. My first pass classified any run with no summary line as "failed", which caught **port
   collisions** rather than flakiness — and `E2E_PORT` derives two further ports, so
   requesting 8451 occupies 8451/8452/**8453** and a subsequent request for 8452 collides
   with the run before it. The derivation is documented in the Makefile's `e2e:` block; I
   scripted without reading it.
2. I then ran leg 19 in isolation and treated that as exoneration, which it was not: the
   claim was about the *full* suite under load.

**Why this is a filing and not just a note.** A suite that fails intermittently under the
conditions the team actually works in is not a gate, and the failure mode here is the worst
one: it looks like a product defect, so the response is to chase `internal/api`'s exec path
when nothing is wrong with it. That is the same shape as F134 (CI never runs the tests it
advertises) and F147 (a count that moves on an unrelated edit) — a check whose verdict does
not track the thing it claims to measure.

**Status: Open** — the fix is procedural and mechanical, not a code change: either serialise
e2e across worktrees (a lock on the port range or a single-runner queue), or make the port
ranges disjoint per worktree so concurrent runs cannot contend on CPU-bound PTY timing, and
record in the `e2e:` block that concurrent runs in sibling worktrees are not supported. Until
then, "N passed" from a suite run alongside other agents' runs should be read as weak
evidence.

---
### F149 — the deployed manager watches exactly one namespace, so a grant to any other namespace does nothing

`cmd/cmxweb/config.go:66-72` defines the managed set: `kube.namespace` (singular) and
`kube.namespaces` (list). `kube.Config.Normalize` folds the singular value in first, so an unset
list **degenerates the set to the single pre-WP104 namespace** — the comment at `:69` says so
explicitly.

The live ConfigMap carries only:

```yaml
kube:
  namespace: ade-sandbox
  resync:    10m
```

No `namespaces` list, and no `CMXW_KUBE_NAMESPACES` env in the manifest either. So the manager
watches `ade-sandbox` and nothing else.

**The consequence is not an error — it is a silently empty result.** A namespace grant is a
statement about *authorization*: it says a member may address machines in that namespace. Whether
the manager can *see* machines there is a separate question answered by the informer watch set. Grant
`team-a` to a member today and that member's `/api/v1/sessions` returns an empty list, not a 403 and
not a warning, because the manager has no pods for `team-a` in its cache. `sessionScope` is doing its
job; there is simply nothing to scope over.

That combination is the worst available shape: the UI invites you to grant a namespace, the grant
succeeds, the API agrees, and the user sees nothing. An operator would reasonably conclude the grant
mechanism is broken.

**What enabling a namespace actually requires — three steps, and the second is blocked.**

1. Add it to `kube.namespaces` in `deploy/templates/10-config.yaml.tmpl`, re-render, apply.
2. The manager needs RBAC to watch pods, statefulsets, services and PVCs **in that namespace** — the
   cluster-scoped `ClusterRole/cmux-manager-web-namespaced` and friends from `00-rbac.yaml`, which
   are **absent from the cluster** and can only be created by a cluster-admin (`make deploy-rbac`,
   F135/F141/F142). Until that lands, step 1 would give the manager a watch set it cannot read.
3. Grant the namespace to the users who should see it.

`EnsureNamespace` (`internal/kube/machine.go:465`) creates the namespace and its `RoleBinding` on
first machine provision, so the namespace object itself is not the obstacle — the *watch* is. Note
F140 item 3: it stamps no `pod-security.kubernetes.io/enforce` label, so a newly enabled namespace
would have no PSA policy.

**Status: Open** — step 2 is the cluster owner's action, and steps 1 and 3 are pointless until it is
done. The documentable part is the procedure, and the fix worth making is that a grant to an
unwatched namespace should say so rather than returning an empty list that reads as a broken grant.

---
### F150 — a role write does not change what an account may do until it logs in again, and two places tell the admin it does

Found while verifying `docs/users.md`. **High**: the admin surface shipped today
(`282ffe2`, `wp-users-rbac`) changes a permission it tells the operator has already
taken effect.

**What the code does.** The subject a gate checks is a **login-time snapshot**.
`SessionStore.lookupKind` (`internal/auth/session.go:149-169`) reads the in-memory
session map and returns `sess.subject` — it never consults the store. The same holds
for bearer credentials (`internal/auth/token.go:35-43`). I enumerated every non-test
`Store.Users()` consumer: `internal/api/users.go` (List/Get/SetRole — the admin
surface's own reads and writes) and `internal/api/login.go` (`:246-248` reading the
stored role **at login**, `:301-305` seeding/upserting). Nothing in the authentication
path resolves a role from the store per request.

So `PUT /api/v1/users/{id}/role` writes a row that **nothing reads until that user's
next login**.

**What two places say instead.** Both are wrong, and one of them is in the confirmation
the admin must accept before the write happens:

- `internal/api/users.go:243`, the audit entry's `SideEffects`: *"the account's
  permissions change on its next request (roles resolve per request, §2.3)"*.
- `web/src/pages/Users.tsx:207`, the confirm dialog body: *"Roles resolve per request
  (§2.3): the change takes effect on the account's next request, grants included."*

The "grants included" clause is what makes it worse rather than merely wrong: **grants
really are per-request** (`internal/auth/auth.go:467-484` resolves the grant set from the
store on every call), and the copy conflates the two mechanisms into one sentence where
the half that is true covers up the half that is not. An admin who demotes an admin and
is told it applies "on the next request" will believe the privilege is gone. It is not,
until that account signs in again.

**This is the register's recurring defect class in a new instance**: prose asserting a
guarantee the code does not provide. F134 is the systematic entry, `ws.go:355` claimed a
scope ruling that never existed, F129's digest pin claimed to reproduce manifests it
could not, and `docs/testing/matrix.md` carried three false claims. Here it is in code
shipped the same day, and **no test pins either behaviour** — there is no assertion that
a role change takes effect, in either direction, so nothing would catch the code changing
to match the copy or the copy staying wrong.

**Why it is not merely a doc bug.** The alternative fix is to make the claim true —
resolve the role from the store per request, the way grants already are. That is a real
change with a real cost (an extra read on the auth path, and a decision about what a
revoked role does to a session already holding one), and it is the better UX. Until that
decision is made, the copy is a lie.

**Status: Open** — the decision is which way to go. Cheap and honest: correct both
strings to say the change takes effect on the subject's next login, and say so in the
confirm dialog before the write. Better: resolve roles per request like grants, which
makes the existing copy true and removes the class. Either way, add the test that pins
whichever semantics is chosen, because today neither is pinned.

---
### F151 — Settings reports the metrics proxy unreachable when it is healthy, because it queries an expression the allowlist does not carry

Found while verifying `docs/ui.md`. The user-facing symptom is a false alarm on a
working system: the Settings page renders "metrics proxy: unreachable" plus an error
panel regardless of Prometheus's health.

`web/src/pages/Settings.tsx:29` queries `prometheus_build_info`. The collector's
allowlist carries `build_info` → `cmxweb_build_info` (`internal/collector/queries.go:185-186`),
and the allowlist lookup is an **exact match** (`LookupExpr`/`Validate`), so there is no
prefix or substring rescue. The query is refused with **422**, the page's error arm
fires, and the label it renders says "unreachable" — which is a claim about the proxy
that the 422 does not support. The proxy may be perfectly healthy; the page cannot tell,
because it never asked an expression it is allowed to ask.

Two things make this worth more than a wrong label:

- **It is the shape that trains distrust.** An operator who sees "unreachable" and finds
  Prometheus fine learns to ignore the next "unreachable". That is how a real outage gets
  missed.
- **It is the same class as F134 and F147** — a check whose verdict does not track the
  thing it claims to measure. Here the check is a UI panel; the mismatch is between the
  expression it sends and the set the gate accepts, with nothing asserting the two agree.

**Status: Open** — the fix is small (query `cmxweb_build_info`, or add the expression to
the allowlist, depending on which the page actually wants) but the durable part is the
missing assertion: nothing in the suite checks that an expression a page sends is one the
collector will serve it.

---
## Recorded by a wave whose report is not in the tree

Everything above is recoverable because a site in the tree states the finding. This section is the
other half, and it is where this document's honesty is load-bearing.

Twenty-six wave packages under `docs/work-packages/` instruct their agent to write findings into
`FOLLOW-UPS`. Each instruction is in the tree; **what any of them produced is not**, because the
reports were never committed. A handful name what would have been recorded, and each is quoted here
so the next reader knows the shape of the hole rather than reading silence as "nothing was found":

| Instruction site | What it asked to be recorded there |
|---|---|
| `wave11-api-readpath.md:104` | *"list in `FOLLOW-UPS` exactly which handlers you left as 501"* — the list of remaining 501s |
| `wave13-allowlist-render.md:70` | a real collector failure still surfacing as 422 *"that is a second defect — record it in FOLLOW-UPS rather than silently expanding scope"* |
| `wave11-contract.md:51` | where code and spec disagree and intent is unknown: *"list it in `FOLLOW-UPS` rather than guessing"* — the delta list |
| `wave5-wiring-api.md:44` | a mutation that appends no audit event: *"List it in `FOLLOW-UPS`; do not add the audit record as a drive-by"* |
| `wave8-me-endpoint.md:42` | a needed dependency: *"that is a FOLLOW-UPS item, not an edit"* |
| `wave4-kube-metrics-tests.md:15` | *"If a test cannot pass without a source change, name the exact lines in `FOLLOW-UPS` and ask"* |
| `wave4-e2e-framework.md:31` | a harness change needed for Playwright: *"put it in `e2e/` and say so in `FOLLOW-UPS`"* |
| `wave9-ui-options.md:80` | *"put the exact filenames you referenced in your report's `FOLLOW-UPS`"* — the pending artifact paths |
| `wave1-web-app.md:74` | coding the typed client against api.md because WP4's file was not visible: *"note it in FOLLOW-UPS"* |
| `wave9-go-correctness.md:44`, `wave13-ws-reachability.md:36`, `wave9-e2e-second-stab.md:48` | the generic form: work around the file you do not own and record it |

None of these is an entry in this file. They are the reason the file needed writing, and they are the
set from which entries can be back-filled **only** if a future wave recovers a report. The rule this
document follows: *label it, do not reconstruct it.*

The full set of instruction sites, for completeness — `grep -rl FOLLOW-UPS docs/work-packages` minus
`README.md` and minus `merged-branches.md`, the one file that cites rather than instructs:
`wave1-mockups`, `wave1-deploy`, `wave1-apicontract`, `wave1-web-app`, `wave2-go-skeleton`, `wave4-auth-tests`,
`wave4-component-tests-a`, `wave4-component-tests-b`, `wave4-collector-lease-store-logx-tests`,
`wave4-dto-version-tests`, `wave4-kube-metrics-tests`, `wave4-e2e-framework`, `wave5-wiring-api`,
`wave5-lease-sweep`, `wave7-web-fixes`, `wave8-me-endpoint`, `wave9-go-correctness`,
`wave9-ui-options`, `wave9-e2e-second-stab`, `wave11-api-readpath`, `wave11-ws-kube`,
`wave11-contract`, `wave13-ws-reachability`, `wave13-ws-error-shape`, `wave13-allowlist-render`, and
`wave18-follow-ups-doc` itself — plus `work-packages/README.md`, which carries the rule.

## Counts, and where the package file's counts were low

WP54 re-derived two counts the wave-18 package file states, and both are undercounts:

| Claim | In the package file | Measured at `fbd6dbe` |
|---|---|---|
| wave package files carrying the instruction | *"Twelve wave package files carry the instruction"* | **26 instruct**; a twenty-seventh file, `merged-branches.md`, cites it instead (F16). `work-packages/README.md`, which carries the rule, makes 28 files under `docs/work-packages/` match `grep -l FOLLOW-UPS` |
| Go docblocks that send a reader here | *"four Go docblocks send a reader to it"* — `cmd/cmxweb/config.go:115`, `:420`, `internal/api/login.go:36`, `internal/api/sessions.go:1332` | **25 sites across 19 files** |
| docs files citing it | two: `docs/plan.md:405`, `merged-branches.md:71` | **two** — the only two outside Go and `docs/work-packages/` |

The package's *seed set* of six is correct as far as it goes; every one of the six is real and every
one became an entry above. The correction is to the census, not the seed. It matters for the same
reason the `Lines` column in [`README.md`](README.md) mattered: a count nobody re-measures decays
into a claim.

## What WP54 verified

Nine entries were re-checked against the tree at `fbd6dbe` rather than taken on the citing site's
word. Each check is a command a reader can re-run:

| Entry | Check | Result |
|---|---|---|
| F1 | `sed -n 80p deploy/plain-yaml/10-config.yaml` | `cache: 30s` — still the only cache key. **Open** |
| F2 | `sed -n 39p deploy/plain-yaml/10-config.yaml` | `resync: 30s` — still 20× the doc. **Open** |
| F3 | `grep -i toml go.mod` | no match. **Open** as a follow-up |
| F5 | `sed -n '317,327p' api/openapi.yaml` | `x-auth-group: open`, plus the F-02 comment and a declared `returnTo` parameter. **Closed** |
| F6 | `grep -n x-auth-group api/openapi.yaml` at `:317`, `:360`, `:399` | all three login routes now `open`. **Closed** on the spec side |
| F8 | `sed -n '145p;247p' …` | manifest `cmux-manager-web-auth`, api.md still `cmux-manager-web-credentials`. **Open** |
| F12 | `grep -n container_cpu api/ docs/` | `api/openapi.yaml:2334` reads `example: session_cpu`; `container_cpu` survives only as the raw cadvisor metric in the two prose docs. **Closed** |
| F13 | `sed -n '1306,1314p' api/openapi.yaml` | `requestBody` with `required: [reason]`. **Closed** |
| F16 | `sed -n 1441p internal/api/sessions.go` | *"web/src/api/client.ts sends it (WP38)"*. **Closed** |

**F7** (`/api/openapi.yaml`'s path) is the exception: WP54 did not re-derive it, and rests on the
citing text's own statement that WP40 closed it, corroborated by `internal/api/router_test.go:141-149`.

The remaining entries — F4, F9, F10, F11, F14, F15, F17, F18, F19, F20, F21 — carry the status their
citing site gives. F9's closure is stated by `docs/work-packages/wave5-wiring-api.md`, which is the
record that survived in the tree; the rest were not independently re-derived and are not claimed to
have been.

*(Appended after wave 21: three of these — F10, F11 and F21 — are now closed by WP61, WP60 and
WP59 respectively. The WP54 sentence above is left as written; each entry's own status line carries
the closure and its evidence.)*

*(Appended after wave 23: four more — F4, F14, F15 and F17, all listed above — are now closed by
WP65; F4 as a description correction. Again the WP54 sentence is left as written.)*

*(Appended after wave 23: WP66 re-derived F18 and F19 against the tree at `5e7b997` — one commit
above the `2c45525` the entries were opened against, the two differing only in package documents —
and closed both, each with the evidence named on its own entry. The file also gained F37, F38 and
F39, the allocations wave 23's package file pre-authorized for WP66.)*

## Adding an entry

1. **It cites its origin.** A follow-up with no `file:line` and no quoted sentence is an unverified
   claim. The format every entry above uses — the citing site, then the sentence — is the format the
   repo already applies to itself.
2. **Label rather than reconstruct.** If the only copy of the finding is a report that is not in the
   tree, it goes in [the section above](#recorded-by-a-wave-whose-report-is-not-in-the-tree) as a
   named instruction site. A confident invention reads better and is worth less.
3. **Close with evidence.** A `Closed` entry names what closed it — a spec row, a commit's note, a
   docblock that now reads differently — so the next reader can check the closure instead of
   taking it on faith.
4. **Do not rewrite the citing site to match.** The Go docblocks at `login.go:36`,
   `sessions.go:1332` and `leases.go:143` are all now stale in the direction this file documents.
   Creating the document is what makes their citations resolve; editing them is a code change wearing
   a documentation fix.

*Created by [WP54](work-packages/wave18-follow-ups-doc.md), branch `wp54-follow-ups-doc`, base
`main` @ `fbd6dbe`.*