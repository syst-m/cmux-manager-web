# WP58 — `authenticate()` answers `ModeOff` before the session lookup, so an off-group session cookie authenticates nothing

**Owner:** deep-coder · **Wave:** 20 · **Base:** `main` @ `2e9a45e`

## What this is

Found by WP55 while writing the G4 login-form leg, reported from a file it does not own, and
confirmed against `2e9a45e` before this package was cut.

`internal/auth/auth.go:444`'s `authenticate()` resolves a subject under one mode. Its structure is:

```go
// :448 — bearer first, but skipped under ModeOff (the WP19 finding-3 rule)
if tok := bearerToken(r); tok != "" && mode != ModeOff { … return sub, nil }

switch mode {
case ModeOff:
    return Anonymous(), nil            // :458-459 — returns BEFORE any session lookup
case ModeToken:
    return Subject{}, ErrUnauthenticated
case ModeOIDC, ModeBoth:
    if sub, ok := a.Sessions.Lookup(r); ok { … return sub, nil }     // :465
    …
case ModeLocal:
    if sub, ok := a.Sessions.LookupLocal(r); ok { … return sub, nil } // :477
```

`case ModeOff` returns `Anonymous()` unconditionally, so the session lookups at `:465` and `:477`
are unreachable under off mode. The consequence, which WP55 proved with curl against both e2e
servers: **on the off profile the cookie `POST /api/v1/login/local` mints never authenticates a
second request.** `/api/v1/me` 401s even with a valid cookie in the jar, `loadSession()` cannot
restore a session across a reload, and the shell survives only on the `authed` status the login
response set client-side. The login form works; the login does not.

## Where the bug came from, and the fix it must not regress

This is not a careless line — it is a correct fix that generalised one step too far, and the package
has to preserve the correct half.

`auth.go:436-443`'s docblock states the rule the bearer guard implements:

> *"ModeOff is the one exception, and it is the WP19 finding-3 rule: a stray Authorization header on
> an open route (/healthz, /readyz, /login…) must not re-open the gate. ModeOff's contract is 'the
> only value that lets an unauthenticated request through', so the header is ignored and the request
> resolves anonymously — a stale proxy header or a client that always sends its token must not 401
> the login page."*

`auth_test.go:810` (`TestBearerTokenOnAnOffGroupIsIgnored`) guards exactly that, and its comment
records the bug it fixed: checking bearer before the mode switch meant a stray header on an open
route 401'd. **That rule is about the `Authorization` header.** A session cookie the app itself just
minted is not a stray proxy header — it is the credential the off profile exists to obtain. Ignoring
it is a different decision that got made by adjacency.

## The decision this package is not free to re-open

**Under `ModeOff`, ignore a bearer token but honour a session: consult `Sessions.Lookup` and
`Sessions.LookupLocal`, and return `Anonymous()` only when neither has one.**

```go
case ModeOff:
    // WP19 finding 3 ignores the bearer *header* here — see the docblock — but a session the app
    // minted itself is not a stray header. Off mode means "no credential required", not
    // "credentials discarded": honour one when it is present, else resolve anonymously.
    if sub, ok := a.Sessions.Lookup(r); ok {
        if err := csrf(r, sub); err != nil { return Subject{}, err }
        a.event(KindOIDC, "success")
        return sub, nil
    }
    if sub, ok := a.Sessions.LookupLocal(r); ok {
        if err := csrf(r, sub); err != nil { return Subject{}, err }
        a.event(KindLocal, "success")
        return sub, nil
    }
    return Anonymous(), nil
```

The reasoning, so it can be argued with rather than guessed at:

- `GroupOpen` is `ModeOff` in **every** profile (`auth.go:300`: `GroupOpen: ModeOff,
  GroupMetrics: metricsMode, GroupApp: app`). So this branch is not off-profile-only — it is what
  `/login` and `/login/callback` resolve to under `local`, `oidc` and `both` too. Honouring a real
  session there is correct in all four profiles, not just the e2e one.
- It cannot turn a working request into a failing one. Both lookups are `(sub, ok)` two-value forms,
  so an expired or revoked cookie yields `ok == false` and falls through to `Anonymous()` — the
  current behaviour — rather than returning an error.
- It keeps `ModeOff`'s documented contract intact. `mode.go:112-116` defines the mode by which
  credentials it *accepts* ("A nil/zero credential is accepted only by ModeOff"); an anonymous
  subject is still always available, which is what makes 401-vs-403 decidable per api.md §2.6.

**Verify rather than assume the corollary:** this package expects **no change to `mode.go`'s
`Accepts()`**. `Accepts` has exactly two non-test callers — `auth.go:310` (OIDC config validation)
and the removed `!mode.Accepts(KindToken)` spelling `:442` names — and neither is on the path this
fix touches. Confirm that by reading both call sites, and if you disagree, **say so in the report and
argue it** rather than editing `mode.go` silently. This is the package's central judgement after the
one above.

## The tests that prove it

- **A Go test in `auth_test.go`** — the one that would have failed before this commit: a ModeOff
  request carrying a valid local session cookie resolves to *that subject*, not `Anonymous()`. Assert
  the identity (the subject's name/role from the fixture), not merely `err == nil`, or the test passes
  for the anonymous case too. Add the OIDC-session twin if the fixture makes one reachable.
- **Keep `TestBearerTokenOnAnOffGroupIsIgnored` green and unmodified.** It is the regression guard
  for the fix this package is completing. If it fails, the new branch is consulting bearer when it
  should not — do not edit that test to make it pass.
- **`e2e/journeys/14-login-form.spec.ts`'s fourth test flips.** It currently pins the 401 on purpose:
  its header says the defect *"is an `internal/auth` defect this package may **report but not fix**
  … so the last test names the hole on the record … the assertion a future fix flips."* This is that
  fix, so the test now asserts the session actually authenticates: `OFF_BASE_URL + '/api/v1/me'` with
  the minted cookie returns the subject. Update the header comment in the same commit — it documents
  the hole, and leaving the prose describing a bug the file no longer has is how a comment becomes a
  lie. Keep the note about *why* the leg avoids `lib/session`'s helpers.

## You own

- `internal/auth/auth.go`
- `internal/auth/auth_test.go`
- `e2e/journeys/14-login-form.spec.ts`

## You do not touch

- **`internal/auth/mode.go`** — see the corollary above. Read it, report on it, do not edit it unless
  you can show `Accepts()` is genuinely on the path.
- **`internal/auth/`'s other files** — `oidc.go` (WP56 just landed the placeholder fix there),
  `jwks.go`, `local.go`, `routes.go`, `session.go`, `token.go` and their tests.
- **`e2e/journeys/`'s other thirteen specs** — WP55 owns the directory's other contents. If a leg
  breaks, it is your job to say why in the report; a fix in a file you do not not own is a finding,
  not a licence.
- **`internal/kube/**` and `docs/deployment.md`** — WP57 owns them this wave.
- **`web/**`, `api/**`, `deploy/**`, `Makefile`** — nothing here should need them.

## Rules that bind this package

- **The full gate, with real exit codes**: `go test ./internal/auth/... -count=1`, then
  `go test ./... -count=1`, `make lint`, and `make e2e`. **You are allocated `E2E_PORT=8162`**, which
  since WP50 also claims 8163 (`Makefile:311` derives the off-profile server's port as
  `E2E_PORT + 1`). Probe both with `curl -s -o /dev/null --max-time 1 http://127.0.0.1:<port>/`.
- **Run `make e2e` twice, not once.** This change alters the branch every request to `/login` takes in
  every profile, so one green run on a leg you just edited is weak evidence. Capture logs to files and
  read them — `make e2e | tail` reports success on a failed run.
- **No `npm ci`, no `make web`, no `make dist-check`** — nothing here touches `web/`.
- **Mutation-test your own fix and confirm each mutation applied** (grep afterwards) before believing
  the result. At minimum: revert the local-session lookup while keeping the OIDC one, and revert the
  whole branch to `return Anonymous(), nil`. Each must fail a named test.
- **If a premise here is wrong, say so rather than implementing it.** Every location above was opened
  against `2e9a45e`.

## Definition of done

`authenticate()`'s `ModeOff` branch consults both session stores before falling back to
`Anonymous()`; `TestBearerTokenOnAnOffGroupIsIgnored` is untouched and still green; a new
`auth_test.go` test asserts a ModeOff request with a valid cookie resolves to that subject by
identity; `14-login-form.spec.ts`'s fourth test and its header comment are updated to the fixed
behaviour; `go test ./internal/auth/...`, `go test ./...`, `make lint` all report exit 0 and
`make e2e` is green twice on `E2E_PORT=8162`; two mutations confirmed applied and confirmed failing;
nothing outside the three owned files changed.
