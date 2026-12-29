# Users, roles and permissions

Status: **current as of `282ffe2`** · Owner: cmux-manager-web · Last updated: 2026-12-29

The operator's answer to three questions: **how does a user come to exist**, **how do you add one**,
and **what does "permission" actually mean in this app**. Stack: [api](api.md) · runbook:
[deployment](deployment.md) · findings this document could not fix: [FOLLOW-UPS](FOLLOW-UPS.md).

---

## 0. Read this first

### 0.1 Which "scopes" you meant

The question "how do we add users? what attributes or scopes are needed?" has two answers, and they
live in different documents. This one covers the second.

| Reading | What it is | Where it is answered |
|---|---|---|
| **OIDC scopes and claims** | what the identity provider sends — `openid profile email`, `preferred_username`, `sub`, `groups` | [api.md §2.2](api.md) (the login flow) and [deployment.md §11.4](deployment.md) (the client registration). Not restated here. |
| **Attributes an admin assigns** | role, namespace grants, API tokens — everything settable through the app's admin surface | **this document** |

The two meet in one place and only one place: an OIDC login arrives carrying a `groups` claim, and
`internal/auth/oidc.go:858-865`'s `RoleFromGroups` maps `freeidp.admin` (or `admin`) to `admin` and
everything else to `read-only`. That mapping is the *proposal*; everything after it is here.

### 0.2 The verification rule this document follows

This repo's documentation has a documented history of asserting things that are false —
[FOLLOW-UPS](FOLLOW-UPS.md)'s **F134** is the systematic entry, and gap **G4** in
[testing/matrix.md](testing/matrix.md) described a real defect verbatim and was closed by re-scoping
rather than by fixing it. So:

- **Every factual claim carries a citation** — a `file:line` for code, a section for docs, or the
  exact probe that was run.
- **Anything I could not verify is marked `unverified`** inline, with what would verify it. A
  hedged sentence beats a confident one here.
- **§7 is the audit table**: every load-bearing claim, how it was checked, and the three places where
  the code, the SPA and the API doc *disagree* with each other. Read it if you are going to change
  this file.

---

## 1. How a user comes to exist

There are exactly two paths, and no third.

| Path | Who can use it | Needs a restart? | Audited? | Survives a restart? |
|---|---|---|---|---|
| **OIDC login** — the account is seeded on its first successful callback | anyone with a freeidp account | no | the login is; the seed itself is not | **no** on `driver: memory` (§2.4) |
| **The auth Secret** — `Secret/cmux-manager-web-auth`'s `users.yaml` | anyone with `kubectl` write access to the namespace | **yes** | no | the roster does; the grants do not |

### 1.1 OIDC login auto-provisions

`GET /login/callback` verifies the ID token, maps the claims to a subject, and calls
`r.seedUser(ctx, sub)` before it issues the session cookie — `internal/api/login.go:100`.

`seedUser` (`internal/api/login.go:232-341`) does two writes and nothing else:

1. **`Users().Upsert(row)`** — the account enters the users table. The write is an Upsert keyed on
   `id` *or* `username`, so every login re-asserts the row rather than duplicating it
   (`internal/store/memory.go:581-586`).
2. **`Namespaces().Put(grant)`** — the default grant **`cmux-u-<username>`**
   (`internal/api/login.go:321-340`).

Both writes are **best-effort**: a failure logs a warning and the login proceeds anyway
(`internal/api/login.go:316-319`, `:338-340`). An account can therefore exist in a session without
existing in the table — the seed is not a precondition for login.

The role on a first OIDC login comes from `RoleFromGroups` (`internal/auth/oidc.go:858-865`). On a
*repeat* login the stored row's role wins: `if existing.Role.Valid() { row.Role = existing.Role }`
(`internal/api/login.go:297-299`). So an admin's role write is not silently reverted by the account's
next login. `internal/api/login_test.go:507` (`TestSeedUserKeepsTheStoredRoleAcrossLogin`) pins
exactly this.

> **Unverified in the deployed shape.** The cluster at `10.10.111.144` runs `mode: both` with the
> local path as the only working credential, because the app's freeidp client credential is still the
> placeholder — `deploy/plain-yaml/10-config.yaml:44-55` says so in its own comment. I did not
> observe an OIDC login completing on this deployment, so the OIDC leg of this document is verified
> against code and tests only.

### 1.2 The auth Secret seeds local accounts

At startup `buildDeps` reads `Secret/cmux-manager-web-auth` once
(`cmd/cmxweb/main.go:268-287`) and feeds it to three consumers:

| Consumer | Reads | What it produces |
|---|---|---|
| `auth.TokenStoreFromSecretData` | `admin-token` (+ `admin-username`, `admin-role`) | the bearer-token store |
| `auth.LoadSecretData` | `users.yaml` / `users.json`, else the `admin-*` pair | the local-credential roster |
| the loop at `cmd/cmxweb/main.go:302-318` | the same resolved list | a `store.User` row per account, `ID` set to the username |

All three are best-effort: a missing or unreadable Secret logs and the server starts with the empty
default, which leaves OIDC as the only credential (`cmd/cmxweb/main.go:245-250`).

### 1.3 There is no user-create route, and no user-delete route

`internal/auth/routes.go:156-164` is the whole user surface, and every row is `RoleAdmin`:

```
GET    /api/v1/users
PUT    /api/v1/users/{id}/role
GET    /api/v1/users/{id}/tokens
POST   /api/v1/users/{id}/tokens
DELETE /api/v1/users/{id}/tokens/{tokenId}
GET    /api/v1/users/{id}/namespaces
POST   /api/v1/users/{id}/namespaces
DELETE /api/v1/users/{id}/namespaces/{namespace}
```

No `POST /api/v1/users`. No `DELETE /api/v1/users/{id}`. `api/openapi.yaml:1555` declares
`/api/v1/users` with a `get` and nothing else, and the router's `Register`
(`internal/auth/routes.go:375-393`) refuses to start if a table row and a handler disagree, so the
table is not a summary — it is the mux.

The users surface **manages, it does not provision**. `web/src/pages/Users.tsx:16-18` records the
ruling in the component's own docblock: *"there is no create route, by the user's own ruling: an
admin cannot mint an identity that has never authenticated."*

**Why that was chosen, stated honestly.** An identity in this app is a *credential claim* — a `sub`
from an IdP, or a bcrypt hash from the Secret. A row conjured by an admin through the API would have
neither: `LocalUsers` structurally refuses to index an account with no password hash
(`internal/auth/local.go:83-88`), so an API-created account could not log in, and `users.yaml`
requires a hash you would have to invent. The app's admin role therefore reaches only accounts whose
existence someone else has already established.

**The tension, named rather than smoothed over.** The Secret route (§2) *does* mint an identity that
has never authenticated — a `users.yaml` entry with a hash can log in immediately. It does not
contradict the ruling so much as sit outside it: that route needs cluster write access to the
namespace and a pod restart, which is a different and much heavier privilege than the app's `admin`
role, and it produces no audit row. Both statements are true; which one you care about depends on
whether "an admin" means *a person holding the `admin` role in this app* or *a person with `kubectl`
on the namespace*. This document treats the former as the subject and the latter as the escape hatch.

---

## 2. Adding a local user

### 2.1 The Secret's key layout

`Secret/cmux-manager-web-auth` in namespace `ade-sandbox`, six keys. Verified against the live
Secret by listing **key names and value lengths only** (no value was printed):

```
$ kubectl -n ade-sandbox get secret cmux-manager-web-auth -o json   # keys and lengths, no values
admin-password       10 bytes
admin-role            5 bytes   ("admin")
admin-token           0 bytes   (empty — bearer auth disabled, see §3.3)
admin-username        5 bytes   ("admin")
oidc-client-secret   10 bytes
users.yaml          295 bytes
```

| Key | Read by | Notes |
|---|---|---|
| `users.yaml` | `auth.LoadSecretData` — `internal/auth/local.go:153-159` | **Read first.** A YAML list of local accounts. The only key that describes more than one identity. |
| `users.json` | `internal/auth/local.go:160-166` | Same shape, JSON. Second priority. The e2e fixture uses it (`docs/FOLLOW-UPS.md:3426`). |
| `admin-username` | `internal/auth/local.go:167`, `internal/auth/token.go:147` | The flat-pair fallback's username, and the bearer token's owner. |
| `admin-password` | `internal/auth/local.go:168` | Flat-pair fallback only — see §2.4 for why this is a trap. |
| `admin-role` | `internal/auth/local.go:177`, `internal/auth/token.go:152` | **An unset value means `read-only`, not `admin`** (`internal/auth/local.go:173-183`, FOLLOW-UPS F-06). The manifest sets it explicitly. |
| `oidc-client-secret` | the OIDC relying party | Not a user attribute. [deployment.md §11.4](deployment.md). |
| `admin-token` | `internal/auth/token.go:141-146` | Optional bearer token. **Empty is a supported state, not an error.** |

Priority is strict and early-returning: if `users.yaml` is present the `admin-username` /
`admin-password` pair is **never read** (`internal/auth/local.go:153-159` returns before `:167`).

### 2.2 Adding an account

Edit the `users.yaml` key. The per-entry shape is `auth.LocalUser`
(`internal/auth/local.go:48-54`):

| Field | YAML key | Required | Notes |
|---|---|---|---|
| Username | `username` | yes | case-insensitive on lookup (`internal/auth/local.go:112`); an empty one is skipped, not an error |
| Display name | `display_name` | no | shown in the SPA's account table |
| Email | `email` | no | free text; not an identity |
| Role | `role` | yes | `read-only` \| `member` \| `admin`. `SetUsers` rejects an empty or unknown role (`internal/auth/local.go:124-129`) |
| Password hash | `password_hash` | yes to be able to log in | **bcrypt**, `$2a$`/`$2b$`, cost 10 — `bcrypt.DefaultCost` at `internal/auth/local.go:231` |

An entry with no `password_hash` is **skipped, not accepted as a password-less account**
(`internal/auth/local.go:83-88`): it never enters the index, so it can never authenticate and never
appears on `GET /api/v1/users`. That is the deliberate shape of "an account that accepts any
password is not a thing this app has".

Then:

```bash
kubectl -n ade-sandbox apply -f <the manifest carrying the new users.yaml>
kubectl -n ade-sandbox rollout restart deploy/cmux-manager-web
```

The restart is not cosmetic. The roster is read **once at startup** into `LocalUsers`
(`cmd/cmxweb/main.go:278-283` → `auth.New` → `internal/auth/auth.go:353`), and
`LocalUsers.SetUsers` — the runtime-replacement seam — **has no production caller**
(`internal/auth/local.go:116-139`; a grep for `SetUsers` outside tests returns nothing).
[deployment.md §11.3](deployment.md) states the same rule for the credential case: *"the app reads
it once at startup into memory."*

### 2.3 Generating the bcrypt hash

There is **no CLI command for this** — `cmd/cmxweb/` ships `serve` and config handling only, and
`auth.HashPassword` (`internal/auth/local.go:230-236`) is exported for callers, not wired to a
subcommand (verified: `grep -rn "HashPassword" cmd/` returns nothing). Any bcrypt implementation
produces a hash the app will accept, provided the cost is 10 and the prefix is `$2a$`/`$2b$` —
`bcrypt.CompareHashAndPassword` (`internal/auth/local.go:215`) accepts all of them.

> **Unverified:** I did not run a hash generator against the deployed binary. The claim above is
> read from `internal/auth/local.go:215` and `:231`, not observed.

### 2.4 The rotation trap: `users.yaml` beats `admin-password`

**`docs/deployment.md` §11.3's rotation procedure patches `admin-password` and nothing else.** While
`users.yaml` is present in the same Secret — and the shipped manifest carries it at
`deploy/plain-yaml/10-config.yaml:181`, and `docs/deploy-log.md:77` records that manifest as what
was applied — `auth.LoadSecretData` returns at `internal/auth/local.go:158` and never reaches the
`admin-password` read at `:168`.

So on the shipped shape, **rotating `admin-password` rotates a key the app does not read.** The
admin's actual password is the `password_hash` inside `users.yaml`. The manifest's own comment
(`deploy/plain-yaml/10-config.yaml:159-161`) says the admin hash *is* the hash of the placeholder,
so nothing is leaked by that — but the procedure does not do what it claims.

**Reported to the register owner rather than filed here** — `docs/FOLLOW-UPS.md` is not mine to edit.
See the report accompanying this document.

### 2.5 The deployed admin password is an unrotated placeholder

The live `admin-password` is 10 bytes — the length of the literal placeholder string the manifest
publishes at `deploy/plain-yaml/10-config.yaml:177` — and `POST /api/v1/login/local` with that
username and that value answers `200 {"username":"admin","role":"admin"}` against
`https://10.10.111.144` (probe run 2026-12-29; the value is not reproduced here because the manifest
and [deployment.md §6](deployment.md) already publish it).

`oidc-client-secret` is the same 10 bytes. FOLLOW-UPS **F22** closed the *code* half of the OIDC
case (`internal/auth/oidc.go`'s `hasClientSecret()` now treats the placeholder as absent), but
nothing in the register tracks "the deployed credential is still the published placeholder".

**Also reported rather than filed** — same reason.

### 2.6 Removing a local account

Delete the entry, apply, restart. What actually happens:

- **Login stops working immediately** — the roster is rebuilt from the Secret at startup
  (`cmd/cmxweb/main.go:278-283`), so the account is not in the index.
- **The users-table row is not deleted.** `store.UsersRepository` has no `Delete` method
  (`internal/store/memory.go:570-587` — `List`, `Get`, `GetByUsername`, `SetRole`, `Upsert`, and
  nothing else), so there is no code path that removes a user row.
- On `driver: memory` that is invisible: the whole store is rebuilt on restart, so the stale row
  disappears with it. On `driver: postgres` it would not — the account would keep appearing in
  `GET /api/v1/users` with its role and grant set intact while being unable to log in. **This is a
  future-driver consequence, not a current one**; the shipped driver is `memory`
  (`deploy/plain-yaml/10-config.yaml:101`).

### 2.7 What a restart does to everything an admin assigned

The shipped store driver is **`memory`** (`deploy/plain-yaml/10-config.yaml:101`; `store.Open`
returns `NewMemoryWithConfig` for every non-postgres driver, `internal/store/store.go:169-174`).

| Thing | After a pod restart |
|---|---|
| Accounts from `users.yaml` | **restored** — re-Upserted at startup (`cmd/cmxweb/main.go:302-318`) |
| Accounts that arrived by OIDC login | **gone**, until that person logs in again |
| Role writes through `PUT …/role` | **gone** — the row is re-seeded from the Secret's role |
| Namespace grants through `POST …/namespaces` | **gone** |
| The default `cmux-u-<username>` grant | **gone**, and restored on the account's next login (`internal/api/login.go:332`) |
| API tokens minted through `POST …/tokens` | **gone** — `MemoryTokenStore` is in-process (`internal/auth/token.go:102-105`) |
| The `admin-token` from the Secret | **restored** — re-read at startup (`cmd/cmxweb/main.go:269-270`) |

Everything an administrator assigns through the app is **volatile on the shipped driver**. Only the
Secret survives. This is the v1/v1.1 cut (Postgres "arrives in v1.1", [api.md §1.8](api.md)), not a
bug — but an operator who grants a namespace and forgets to write it down will lose it on the next
rollout, and the app will not tell them.

---

## 3. What an admin can assign

Three things. All three routes are `RoleAdmin` (`internal/auth/routes.go:156-164`) and all three are
audited.

### 3.1 Role — `PUT /api/v1/users/{id}/role`

Body: `{"role": "read-only" | "member" | "admin", "message": "…"}`. The message feeds the audit
entry's `Extra` (`internal/api/users.go:254-260`). An unknown role is `validation_failed`, because
the handler parses with the same `auth.ParseRole` the Secret is read with
(`internal/api/users.go:224-228`) — a typo cannot become the most permissive role by way of an
unvalidated string field.

The audit action is `users.<id>.role` — `auditActionForPath` drops `{…}` wildcard segments and joins
the rest (`internal/api/audit.go:273-286`), and the request path carries the real id. Pinned at
`internal/api/users_test.go:536`.

#### The effect question — and the answer the app's own copy gets wrong

**A role write does not change what an already-signed-in account may do.** The subject a route gate
checks is a snapshot:

- Cookie sessions: `resolveSubject` returns `a.Sessions.Lookup(r)` (`internal/auth/auth.go:518-530`,
  `:549-553`), which returns `sess.subject` — the `Subject` captured at `Issue` time
  (`internal/auth/session.go:110-129`, `:149-169`). Nothing re-reads the users table.
- Bearer tokens: `MemoryTokenStore.Lookup` returns `rec.Subject()`, whose `Role` is the token
  record's own (`internal/auth/token.go:35-43`, `:172-194`).

And no code in the authentication path reads the users table at all. Every non-test consumer of
`Store.Users()` is a display or a seed: `internal/api/login.go:246,248,301,305` (the seed),
`internal/api/users.go:107,250,264` (the list and the write), `cmd/cmxweb/main.go:315` (the
startup seed). **None of them is in `authenticate`.**

So `PUT …/role` changes the stored row — which `GET /api/v1/users` and `GET /api/v1/me` display —
and that is all it changes on its own. The account's *effective* role comes from its credential: the
Secret's `role` for a local account, the IdP's `groups` claim for an OIDC one.

> **This contradicts three places in the tree, and I am reporting the disagreement rather than
> picking a winner:**
>
> 1. `internal/api/users.go:243`'s dry-run side effect: *"the account's permissions change on its
>    next request (roles resolve per request, §2.3)"* — true of **grants**, not of roles.
> 2. `web/src/pages/Users.tsx:207`: *"the change takes effect on the account's next request, grants
>    included"* — same.
> 3. [api.md §2.7](api.md): *"In v1 roles resolve per request from the Secret / freeidp group
>    claim"* — accurate about the *source*, misleading about the *timing*, since the source is read
>    at login and snapshotted.
>
> **How this was verified:** by reading `resolveSubject`
> (`internal/auth/auth.go:499-562`), `SessionStore.lookupKind` (`internal/auth/session.go:149-169`),
> `TokenRecord.Subject` (`internal/auth/token.go:35-43`) and grepping every consumer of
> `Store.Users()`. **No test in the tree pins the in-flight-session behaviour either way** — a grep
> for a session-cookie role assertion returns nothing — so this is a reading, not an observation.
> It is the kind of claim this repo has been burned by, which is why the method is spelled out.

**What an operator should conclude:** to change what someone may *do*, change the credential — the
`role` in `users.yaml` plus a restart, or the IdP's group membership. Use `PUT …/role` to record and
display the intended role. If you need the two to agree, they must be set to the same value.

There is also **no guard against removing your own admin role**, and no "last admin" check — a grep
for any such guard across `internal/` and `web/src/` returns nothing. An admin who demotes the only
admin has to fix it from the Secret. **Unverified beyond absence:** I did not find a check, which is
not the same as proving none can fire elsewhere.

### 3.2 Namespace grants — `GET`/`POST`/`DELETE …/namespaces`

The grant is the real access control in this app (§4). Three routes, all `RoleAdmin`:

| Route | Effect | Response |
|---|---|---|
| `GET /api/v1/users/{id}/namespaces` | read the set | `{"namespaces":[…], "nextCursor":null, "totalCount":N}`; honours `?limit=`/`?cursor=` |
| `POST /api/v1/users/{id}/namespaces` | grant one | `{"namespace": "cmux-u-bob", "message": "…"}` → the grant as the store holds it |
| `DELETE /api/v1/users/{id}/namespaces/{namespace}` | revoke one | `204`, no body |

Details worth knowing (`internal/api/users.go:326-507`):

- **The namespace is trimmed once** and every later step quotes that one value (`:394`), so
  `" cmux-u-bob "` cannot land as a grant no scope check ever names.
- **Re-asserting a held grant preserves its `grantedAt`** (`:404-414`) — the clock is history, not a
  refresh marker.
- An unknown `{id}` or `{namespace}` is **404** (`:338`, `:483`).
- The audit action is `users.<id>.namespaces`; the DELETE handler trims the trailing segment before
  deriving it (`:474`), so all three routes share one action name. Pinned at
  `internal/api/users_test.go:843`.

#### Grants resolve per request — this one *is* true

`authenticate` reads the grant set from the store on **every** authenticated request
(`internal/auth/auth.go:467-484`), through the `GrantSource` `cmd/cmxweb/main.go:328-338` closes over
`st.Namespaces().ListForSub`. `SessionStore.Issue` snapshots a `Subject` that carries **no** grant
field, so nothing is cached: a grant added mid-session works on the next request, and a revoked grant
is dead the moment it is revoked. There is no in-process cache and no invalidation to reason about
(`internal/auth/auth.go:457-466` states the rule; `internal/auth/auth.go:104-111` on the `Subject`
field).

The asymmetry with roles is the whole point of §3.1: **grants are live, roles are not.**

#### The confirmation dance — and where it does *not* apply

The brief for this document assumed a bare `DELETE` answers 428 and the replay carries
`?confirm=true`. **It does not, for any route in this document.**

`writeGate` (`internal/api/sessions.go:1588-1617`) has three arms: `?dryRun=true` answers the plan;
`confirmRequired && !?confirm=true` answers **428 `dry_run_required`**; otherwise the write executes.
`confirmRequired` is `false` at **every** call site in the users surface —
`internal/api/users.go:246,422,493,619,671` — and also at the lease writes, the provisioning POST,
the terminal writes, the config PUTs, and `PUT …/owner` (`internal/api/owners.go:109`).

Only **three** call sites pass `true`:

| Route | Where |
|---|---|
| `POST /api/v1/sessions/{id}/scale` | `internal/api/sessions.go:690` |
| `POST /api/v1/sessions/{id}/keys/host:regenerate` | `internal/api/sessions.go:871` |
| `DELETE /api/v1/sessions/{id}` (machine teardown) | `internal/api/provision.go:299` |

That is OQ-3's flagged set — §4.7's scale and host-key regeneration, plus the teardown. So for the
user surface: **`?dryRun=true` is honoured and optional; `?confirm=true` is not required and a bare
call executes.** [api.md §9.2](api.md) already says this correctly ("the two write routes honour the
`?dryRun` plan shape of §1.7") and says nothing about a 428, which is the right amount of silence.

The SPA still runs the two-step dance for the role write (`web/src/pages/Users.tsx:94-125`): a
`?dryRun=true` probe under one `Idempotency-Key`, the server-computed plan into a `ConfirmDialog`,
then the replay under the same key carrying `?confirm=true`. That is §1.7's client discipline, not a
server requirement — and the `?confirm=true` on the replay is harmless, because a gate that does not
require confirmation ignores it.

### 3.3 API tokens

| Route | Effect |
|---|---|
| `GET /api/v1/users/{id}/tokens` | metadata only — id, owner, role, name, created, last used, expiry |
| `POST /api/v1/users/{id}/tokens` | mint; **the cleartext is in this one response and nowhere else** |
| `DELETE /api/v1/users/{id}/tokens/{tokenId}` | revoke; `204` |

- **Prefix.** `TokenPrefix = "cmxweb_"` (`internal/auth/token.go:18`), followed by 32 random bytes,
  base64url without padding (`internal/auth/token.go:62-68`). The prefix is what lets a secret
  scanner tell this app's tokens from any other bearer value.
- **Stored hashed.** SHA-256 of the raw value (`internal/auth/token.go:73-76`); the raw value is
  never in the record (`TokenRecord`, `internal/auth/token.go:22-31`), and `apiTokenDTO` has no
  value field that could leak it (`internal/api/users.go:740-750`).
- **Shown once.** `handleUserTokensCreate` answers `201` with `dto.TokenCreateResult{ApiToken,
  Token}` (`internal/api/users.go:648`); the list and the whoami read project the hash-side view
  only (`internal/api/users.go:539-570`). The SPA renders the reveal with a "copy it now" hint and
  no re-reveal route (`web/src/pages/Users.tsx:362-374`).
- **Revocation is final.** `Revoke` deletes the record on the memory driver
  (`internal/auth/token.go:196-200`); a revoked token cannot be un-revoked. The SPA guards it behind
  type-the-id confirmation (`web/src/pages/Users.tsx:419-427`).
- **Role inheritance reads the Secret, not the table.** A token with no `role` in the body inherits
  from `r.deps.Auth.Local.Get(owner)` (`internal/api/users.go:587-601`) — the local roster. An
  **OIDC-only account has no row there**, so minting a token for one without an explicit `role` is
  `400 invalid_request: role is required: no account "…" to inherit one from`.
- **The UI's "wider never" is not enforced.** `web/src/pages/Users.tsx:438` labels the role select
  *"Role (narrower than the owner's is allowed, wider never)"*, and [api.md §9.2](api.md) says the
  same — but `handleUserTokensCreate` accepts any role the body carries without comparing it to the
  owner's (`internal/api/users.go:587-601`). An admin can mint an `admin` token for a `read-only`
  account. The caller is already an admin, so this is not a privilege escalation, but the label
  over-promises. **Reported, not filed.**

#### `admin-token` empty is a supported state

`TokenStoreFromSecretData` returns an **empty store** when `admin-token` is empty
(`internal/auth/token.go:141-146`) — not an error, not a refusal to start. `MemoryTokenStore.Lookup`
rejects an empty raw value with `ErrUnauthenticated` (`internal/auth/token.go:172-176`), so the app
never accepts `Authorization: Bearer ` against a zero-length token — the manifest says exactly this
at `deploy/plain-yaml/10-config.yaml:146-148`.

**Verified live:** the deployed Secret's `admin-token` is 0 bytes, and `GET /api/v1/users` answers
`tokenCount: 0` for both accounts (probe 2026-12-29). If it were non-empty it would seed one record
owned by `admin-username` (`internal/auth/token.go:159-164`) and the count would be 1.

Also note: an **unset `admin-role` means `read-only`** on the token side too
(`internal/auth/token.go:151-158`, same F-06 rule), and the manifest sets it explicitly.

### 3.4 What an admin *cannot* assign

| Thing | Why not |
|---|---|
| A new identity | no `POST /api/v1/users` (§1.3) |
| Deleting an account | no `DELETE /api/v1/users/{id}`; the repository has no `Delete` (§2.6) |
| **Access to a specific machine** | **there is no machine-level ACL.** See §4.4. |
| Per-endpoint permissions | the model is three roles × a namespace set. There is no policy engine, no custom role, no per-route grant. |
| Quotas, resource limits, ownership-based rules | the `cmux.io/owner` stamp is metadata. See §4.5. |

---

## 4. What "permission" means here

Two independent axes, and nothing else.

### 4.1 Axis one: the role

Three values, ordered (`internal/auth/auth.go:27-34`, `Rank()` at `:38-49`):

```
read-only (1)  ⊂  member (2)  ⊂  admin (3)
```

An empty role ranks 0, so an unclassified subject satisfies only endpoints whose row carries no role
(probes, `/metrics`, the login entry points, the SPA shell). A route gate is
`sub.RequireRole(route.Role)` (`internal/auth/auth.go:426`), and a shortfall is a **403 carrying
`details.requiredRole`**, not a generic auth failure ([api.md §2.6](api.md)).

**Derived from the route table, not from the docblock.** `internal/auth/auth.go:32` says admin "may
also write config, manage users and tokens, reveal secrets, and read audit" — that list is
**incomplete**. Read off `internal/auth/routes.go:99-181`, what each role actually reaches:

| | read-only | member adds | admin adds |
|---|---|---|---|
| **Whoami / session** | `/me`, `/logout`, `/version` | — | — |
| **Reads** | `/sessions` (+ all fifteen sub-reads: events, containers, stats, metrics, connect, drift, config, logs, keys, owner), `/config/env`, `/config/files`, `/query`, `/query_range`, `/ws/live`, `/ws/logs` | — | — |
| **Mutates a machine** | — | `restart`, `rollout`, `scale`, `PUT …/keys/authorized`, `POST /sessions/{id}` (provision), `DELETE /sessions/{id}` (teardown), the four `/terminals` routes, `/ws/exec` | — |
| **Administra** | — | — | `PUT …/owner`, `POST …/keys/host:regenerate`, `POST …/secrets/{key}:reveal`, `/config/history` (+ diff), `PUT /config/env/{key}`, `PUT /config/files/{name}`, the four `/leases` routes, all eight `/users` routes, `/audit` |

Two consequences of that table worth naming:

- **`exec` is on the member side.** `pods/exec` is a write-equivalent permission — it runs arbitrary
  commands in a peer pod — so the terminal is a *member* capability even though it feels like a read
  ([api.md §9.1](api.md) argues this at length).
- **Leases are admin-only.** Four routes at `internal/auth/routes.go:150-153`. A lease is a
  time-boxed, machine-bound credential (`internal/api/leases.go:29-45`, bound to a pod UID with a
  TTL) — it is the closest thing this app has to a machine-scoped grant, and it is **not** a user
  attribute: it belongs to the machine, not to a person.

### 4.2 Axis two: the namespace grant set

`Subject.Namespaces` (`internal/auth/auth.go:104-111`) is the set of Kubernetes namespaces the caller
may reach. `sessionScope` (`internal/api/sessions.go:64-87`) turns it into the ruling:

```go
func (r *Router) sessionScopeFor(sub auth.Subject) map[string]bool {
	if !sub.Authenticated() || sub.Role == auth.RoleAdmin {
		return nil            // nil IS the "unscoped" answer
	}
	set := make(map[string]bool, len(sub.Namespaces))
	for _, ns := range sub.Namespaces {
		set[ns] = true
	}
	return set
}
```

**A non-nil set means "scoped", and the set is the only thing in it.** A machine in a namespace
outside the set is invisible: filtered out of the list (`internal/api/sessions.go:128-130`) and
404 by id (`internal/api/sessions.go:205-208`). The same ruling covers the WebSocket streams
(`internal/api/ws.go:365-379`) and the terminal register (`internal/api/terminals.go:86,148,309`).

Provisioning uses it too: `POST /api/v1/sessions/{id}` answers **403 `forbidden`** when the body's
namespace is outside the caller's set (`internal/api/provision.go:176-181`) — a 403, not a 404,
because the caller chose the namespace and the server is refusing an input, not hiding a resource.

#### The default grant names a namespace that holds nothing

Every login seeds `cmux-u-<username>` (`internal/api/login.go:323`). On this deployment the managed
namespace set is **`ade-sandbox` and nothing else** — `CMXW_KUBE_NAMESPACES: "ade-sandbox"` at
`deploy/plain-yaml/30-deployment.yaml:96-97` — and every machine the API lists lives there (probe:
`GET /api/v1/sessions` answered only `ade-sandbox` pods, 2026-12-29).

**So a member who has only their default grant sees zero machines.** The live `friend` account is
exactly this shape: `{"username":"friend","role":"member","namespaces":null}` from
`GET /api/v1/users` — a listed member with an empty grant set, who can log in and see nothing.

To make a non-admin useful, an admin must grant the namespace the machines actually live in:

```
POST /api/v1/users/<id>/namespaces   {"namespace": "ade-sandbox"}
```

The e2e fixture encodes the *other* convention — "the pod namespace an account's sessions live in is
that same name" (`e2e/lib/fixtures.ts:228-234`) — where a member's machines do live in
`cmux-u-<member>`. Both conventions are real; **the deployed cluster follows neither**, because its
machines predate the tenancy model and all sit in `ade-sandbox`. Do not assume a user's machines are
in their own namespace here.

### 4.3 Admins are unscoped

`sessionScopeFor` returns `nil` for an admin **before it reads the grant set**
(`internal/api/sessions.go:79-81`). An admin sees every machine in every watched namespace regardless
of their grants, and `?namespace=` on the list is a plain filter for them rather than a scoped one
(`internal/api/sessions.go:109-130`; the WP101 review's D, which moved the parameter out of the
scope branch). The SPA states this on the machine page: *"every admin — unscoped, sessionScope
returns nil for admins"* (`web/src/pages/MachineDetail.tsx:511-516`).

A consequence: **revoking every grant from an admin changes nothing about their reach.** Their grants
are irrelevant by construction.

### 4.4 There is no machine-level access control

Stated plainly, because the absence is a design decision and not an omission:

> **The namespace-grant set is the single permission model. There is no per-machine ACL, no
> machine-owner check, and no second access rule of any kind.**

Verified three ways:

1. `internal/api/owners.go:8-12` — the file that added the machine-owner surface says of itself:
   *"the namespace-grant set stays the single permission model — `sessionScope` is the access ruling
   and it fails closed — so this file adds **no second ACL**."*
2. `sessionScope` / `sessionScopeFor` is the only scope function in the tree; every session,
   WebSocket and terminal handler calls it and nothing else (`internal/api/sessions.go:64-87`,
   `internal/api/ws.go:379`, `internal/api/terminals.go:86,148,309`, `internal/api/provision.go:176`).
3. `grep -rn "cmux.io/owner" --include=*.go internal/` returns only the stamp's writer
   (`internal/kube/machine.go:58,319`), the read/write pair (`internal/api/owners.go`), and comments.
   **No authorisation decision reads it.**

**A member with a grant to `team-a` can reach every machine in `team-a`.** That is the model. If you
need two people separated inside one namespace, this app cannot express it today — the options are
separate namespaces, or separate roles.

### 4.5 The `cmux.io/owner` stamp is metadata

The stamp is written onto the rendered StatefulSet at create time — `stamp()` at
`internal/kube/machine.go:307-319`, the constant at `:58` — and defaults to the provisioning
caller's username when the body carries none (`internal/api/provision.go:182-187`).

Two routes read and write it:

| Route | Role | What it does |
|---|---|---|
| `GET /api/v1/sessions/{id}/owner` | read-only | the stamp off the machine's StatefulSet; `{"owner": null}` when the set carries none |
| `PUT /api/v1/sessions/{id}/owner` | admin | a strategic-merge patch of one annotation |

`internal/api/owners.go:103-106` puts it in the plan's own side effects: *"the
`cmux.io/owner` annotation on statefulset … is rewritten"* and *"nothing restarts — the stamp is
metadata, and the grant set (§9.2) is unchanged: **reassignment moves the label, not the access
ruling**."*

**Ownership is recorded and displayed, never enforced.** Reassigning a machine to someone else
changes who the label names and nothing else about who can reach it.

### 4.6 404, not 403 — the enumeration ruling

The by-id surface deliberately answers **404 `not_found` "no such session"** for a machine the
caller has no grant to, rather than 403
(`internal/api/sessions.go:171-174`, applied at `:205-208`).

The reasoning, from the same docblock: *the list route is the only surface allowed to say "not yours"
— it can already enumerate the set — while a denial on a `{id}` route would confirm the pod exists
and leak which namespaces hold sessions.* A 403 would let a caller walk the cluster through denials.

The split is therefore:

| Surface | Outside the grant set | Why |
|---|---|---|
| `GET /api/v1/sessions` | the machine is **absent from the list** | the list is already scoped |
| `GET /api/v1/sessions?namespace=<outside>` | **403 `forbidden`** | the caller named a namespace; the server refuses an input |
| any `/api/v1/sessions/{id}/…` | **404 `not_found`** | a denial here would confirm existence |
| `POST /api/v1/sessions/{id}` into an ungranted namespace | **403 `forbidden`** | same as the list: an input, not a lookup |

`?namespace=` is a 403 **only for the scoped population** — for an admin it is a plain filter
(`internal/api/sessions.go:109-113`).

---

## 5. Diagnosis: "not in the grant set" vs "no such machine"

**They are the same 404, and that is the point.** You cannot distinguish them from a `{id}` response,
because the server will not tell you which one you hit.

What an operator can do:

1. **Ask the list, as an admin.** `GET /api/v1/sessions` unscoped answers what exists. If the machine
   is not there, it does not exist; if it is, the caller's problem is scope.
2. **Ask the grant set.** `GET /api/v1/users/{id}/namespaces` as an admin answers the set the
   account holds. Compare it to the machine's `namespace` field (which the *list* carries even
   though the detail route will not answer for a scoped caller).
3. **Read `GET /api/v1/me` as the account itself.** It answers `namespaces` — the caller's own grant
   set, resolved on that very request (`internal/api/users.go:52-74`). A member debugging their own
   empty machine list should start here: `namespaces: null` means "you hold nothing", which is
   distinguishable from `[]` and from "the fleet is empty".
4. **Use the reachability card.** On a machine page, an admin sees *"Machine access"* — the owner
   stamp plus every account whose grant set names this machine's namespace, with the admins listed
   separately as unscoped (`web/src/pages/MachineDetail.tsx:354-370`, `:501-523`). It is derived from
   the admin-only user list, so it never issues for a member (`:115-117`).

**Do not try to disambiguate by timing, error text or status.** The 404 body is
`notFound(w, req, "session", id)` in both branches (`internal/api/sessions.go:199` and `:206`) —
literally the same call with the same arguments. There is nothing to read.

One naming wrinkle that is *not* a scope problem: `{id}` accepts either spelling of a machine — the
StatefulSet's name or the ordinal-0 pod it materialises (`resolvePod`, `internal/api/sessions.go:191-210`,
added by F109). `cmux-dev-0` and `cmux-dev` both resolve. A 404 for one and a 200 for the other
would be a routing surprise, not a permission one.

---

## 6. The admin surface in the SPA

**Settings → Accounts**, admin-only. Not a routed page: `web/src/pages/Settings.tsx:93` mounts
`<UsersAdmin />` behind `me?.role === 'admin'`, below the grid and outside `.detail-grid`, because
two e2e journeys pin the Settings grid's headings and the route table feeds the command palette
(`web/src/pages/Users.tsx:9-16`). The component guards a second time and answers "Administrators
only" if ever mounted directly (`web/src/pages/Users.tsx:131-141`), so a member's Settings issues no
admin read at all.

What it does:

| Card | What it is |
|---|---|
| **Accounts (n)** | the table from `GET /api/v1/users`: username, source, role, token count, grant count, a **Manage** button. An empty state that says identities appear on sign-in or from the Secret (`:151-155`), and a footer repeating *"there is no create here by design"* (`:187-192`). |
| **Identity** | id, source, `sub`, role — and a role selector behind a `ConfirmDialog` showing the server-computed plan (`:246-269`). |
| **Namespace grants** | `NamespaceGrantPanel`, the *same* component Settings mounts for the visitor's own grants. Never a second grant UI (`:3-7`). |
| **API tokens** | the metadata list, an issuance form whose answer reveals the cleartext once, and a revoke guarded by type-the-token-id (`:295-311`, `:360-374`). |

The machine page's **Machine access** card is the read-only half of the same data: the owner stamp
with an admin-only reassignment form, plus the reachability derivation
(`web/src/pages/MachineDetail.tsx:354-370`).

---

## 7. Verification table

Every load-bearing claim, and how it was checked. `code` = read at the cited line; `probe` = an
HTTP call or `kubectl` read against the live deployment, all read-only; `test` = an existing test
that pins it.

| # | Claim | Method |
|---|---|---|
| 1 | No `POST /users`, no `DELETE /users/{id}`; eight user routes, all `RoleAdmin` | code — `internal/auth/routes.go:156-164`; `api/openapi.yaml:1555` |
| 2 | `Register` refuses to start on a table/handler disagreement, so the table is the mux | code — `internal/auth/routes.go:375-393` |
| 3 | OIDC callback seeds the row and the default grant before issuing the session | code — `internal/api/login.go:100`, `:232-341` |
| 4 | The default grant is `cmux-u-<username>` | code — `internal/api/login.go:323`; `internal/api/login_test.go:490` |
| 5 | A stored role survives the account's next login | test — `internal/api/login_test.go:507-547` |
| 6 | `users.yaml` / `users.json` beat the `admin-*` pair, with an early return | code — `internal/auth/local.go:153-166` |
| 7 | An entry with no `password_hash` is skipped, not accepted | code — `internal/auth/local.go:83-88` |
| 8 | An empty or unknown role in the roster is rejected | code — `internal/auth/local.go:124-129` |
| 9 | The roster is read once at startup; `SetUsers` has no production caller | code + grep — `cmd/cmxweb/main.go:278-283`, `internal/auth/local.go:116-139` |
| 10 | The live Secret has the six keys, `admin-token` is 0 bytes, `users.yaml` is present | probe — `kubectl get secret … -o json`, keys and lengths only |
| 11 | The deployed `admin-password` is the published placeholder and works | probe — `POST /api/v1/login/local` → `200 {"username":"admin","role":"admin"}` |
| 12 | Patching `admin-password` alone cannot rotate the admin credential | code + probe — claim 6's early return, plus claim 10's `users.yaml` present |
| 13 | The store driver is `memory`; every admin-assigned thing is volatile | code — `deploy/plain-yaml/10-config.yaml:101`, `internal/store/store.go:169-174` |
| 14 | `UsersRepository` has no `Delete` | code — `internal/store/memory.go:570-587` |
| 15 | Grants resolve per request; nothing caches them | code — `internal/auth/auth.go:467-484`, `cmd/cmxweb/main.go:328-338`, `internal/auth/session.go:110-129` |
| 16 | **Roles do not** resolve per request for a cookie session or a token | code + grep — `internal/auth/auth.go:499-562`, `internal/auth/session.go:149-169`, `internal/auth/token.go:35-43`; every `Store.Users()` consumer enumerated. **No test pins it either way.** |
| 17 | No 428 on any user route; only scale, host-key regeneration and machine teardown are confirm-gated | code — `internal/api/sessions.go:1588-1617`; every `writeGate` call site enumerated, `confirmRequired` read at each |
| 18 | Token prefix `cmxweb_`, 32 bytes base64url, stored as SHA-256 | code — `internal/auth/token.go:18`, `:62-68`, `:73-76` |
| 19 | Cleartext appears once, at creation | code — `internal/api/users.go:648`, `:740-750` |
| 20 | Empty `admin-token` is the disabled bearer path, not an error | code + probe — `internal/auth/token.go:141-146`; `tokenCount: 0` from `GET /api/v1/users` |
| 21 | Token role inheritance reads the local roster, so OIDC-only accounts get a 400 | code — `internal/api/users.go:587-601` |
| 22 | The SPA's "wider never" token-role claim is not enforced server-side | code — `web/src/pages/Users.tsx:438` vs `internal/api/users.go:587-601` |
| 23 | `sessionScope` is nil for admins and anonymous callers | code — `internal/api/sessions.go:78-87` |
| 24 | The only managed namespace is `ade-sandbox` | code + probe — `deploy/plain-yaml/30-deployment.yaml:96-97`; `GET /api/v1/sessions` listed only `ade-sandbox` pods |
| 25 | A listed member with no grants can log in and see nothing | probe — `friend` answered `namespaces: null` from `GET /api/v1/users` |
| 26 | No per-machine ACL exists | code + grep — `internal/api/owners.go:8-12`; `cmux.io/owner` appears in no authorisation decision |
| 27 | The owner stamp is metadata; reassignment does not change access | code — `internal/kube/machine.go:307-319`; `internal/api/owners.go:103-106` |
| 28 | By-id denial is 404, list denial is absence, `?namespace=` outside the set is 403 | code — `internal/api/sessions.go:109-113`, `:171-174`, `:205-208` |
| 29 | `UsersAdmin` is a Settings section, admin-only, not a route | code — `web/src/pages/Settings.tsx:93`; `web/src/pages/Users.tsx:9-16` |
| 30 | The audit action for the user routes is `users.<id>.role` / `users.<id>.namespaces` | code + test — `internal/api/audit.go:273-286`; `internal/api/users_test.go:536`, `:843` |
| 31 | Local login is rate-limited 5 per 15 minutes per (username, IP), not configurable | code — `internal/auth/local.go:39-45`, `:244-263`; `cmd/cmxweb/config.go:443-444` takes the defaults |
| 32 | The role table's docblock is an incomplete list of what admin may do | code — `internal/auth/auth.go:32` vs `internal/auth/routes.go:99-181` |

### 7.1 Things I could not verify, and how they are marked

| Claim | Status in this document |
|---|---|
| The OIDC path end-to-end on the live cluster | **unverified** — §1.1. The manifest's own comment says the local path is the only working credential there; I did not observe an OIDC login complete. |
| That a bcrypt hash from an external tool works against the deployed binary | **unverified** — §2.3. Read from `internal/auth/local.go:215,231`, not observed. |
| The in-flight-session role behaviour (claim 16) | **verified by reading, not by observation** — §3.1. No test pins it; the method is spelled out because it contradicts the app's own copy. |
| Whether freeidp sends a `groups` claim at all | **unverified** — the deployed config requests `scopes: ["openid","profile","email"]` (`deploy/plain-yaml/10-config.yaml:71`), which omits the `freeidp.admin` scope the code default would request (`internal/auth/oidc.go:81`). If no `groups` claim arrives, every OIDC user is `read-only`. Not settled here. |
| Whether an OIDC-only account's users-table row survives a restart | follows from claim 13 (`driver: memory`) but was not observed. |

### 7.2 Disagreements found, reported not resolved

This document reports; it does not fix. The register owner owns `docs/FOLLOW-UPS.md`, and the code
and SPA files are owned by other agents this wave.

| # | What | Where | Severity as I read it |
|---|---|---|---|
| A | **A role write does not change authorisation.** Three places assert it does. | `internal/api/users.go:243`, `web/src/pages/Users.tsx:207`, [api.md §2.7](api.md) | High — an operator following the app's own copy will believe a demotion took effect when it has not. |
| B | **The admin credential is the published placeholder, and the rotation runbook rotates a key the app never reads** while `users.yaml` is present. | `docs/deployment.md` §11.3 vs `internal/auth/local.go:153-159`; live Secret per claim 10 | High for the rotation procedure, low for the placeholder itself (the manifest publishes it deliberately). |
| C | **A member's default grant names a namespace that holds no machines**, so a fresh member sees nothing until an admin grants `ade-sandbox`. | `internal/api/login.go:323` vs `deploy/plain-yaml/30-deployment.yaml:96-97`; live `friend` per claim 25 | Medium — it is a documentation and onboarding gap more than a defect, but it is the first thing a new admin will hit. |
| D | **Everything an admin assigns is lost on restart** under `driver: memory`, with no warning. | claim 13 | Medium — known v1 shape, but nothing in the app tells the operator. |
| E | **The token-role "narrower never" rule is enforced by the UI's label and no code.** | `web/src/pages/Users.tsx:438`, [api.md §9.2](api.md) vs `internal/api/users.go:587-601` | Low — the caller is already an admin. |
| F | **`auth.go:32`'s docblock is an incomplete list of the admin role's reach** — it omits leases, host-key regeneration and machine reassignment. | `internal/auth/auth.go:32` | Low — the route table is the source and §4.1 derives from it. |
| G | **No "last admin" guard** — an admin can demote or revoke the only admin. | absence, §3.1 | Low to medium; unverified beyond absence. |

---

## 8. Cross-references

| Want | Read |
|---|---|
| The OIDC flow, scopes, the client registration | [api.md §2.2](api.md), [deployment.md §11.4](deployment.md) |
| The local-credential login, its rate limit | [api.md §2.3](api.md), [api.md §14](api.md) |
| Bearer tokens as a credential kind | [api.md §2.4](api.md) |
| 401 vs 403, the error envelope | [api.md §2.6](api.md), [api.md §1.3](api.md) |
| `?dryRun` / `Idempotency-Key` / `?confirm` | [api.md §1.7](api.md) |
| The route-group table and its roles | [api.md §2.1](api.md) |
| Every endpoint's role, one row at a time | [api.md §3](api.md) — the endpoint index |
| Session scoping on the list route | [api.md §4.1](api.md) |
| The admin Secret's manifests | [deployment.md §6](deployment.md), `deploy/plain-yaml/10-config.yaml` |
| Rotating credentials | [deployment.md §11.3](deployment.md) — **with caveat B above** |
| The findings register | [FOLLOW-UPS.md](FOLLOW-UPS.md) |
| Which of this is covered by an e2e journey | [testing/matrix.md](testing/matrix.md), [COVERAGE](../e2e/COVERAGE.md) |