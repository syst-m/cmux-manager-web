# WP80 — F63: an OIDC session has no username, because the mapping reads `email` and freeidp sends `preferred_username`

**Owner:** deep-coder · **Wave:** 29 · **Base:** `main` @ `0d18576`
**Worktree:** `/home/cmux/workspace/git/wp80-oidc-username-mapping` (branch `wp80-oidc-username-mapping`)
**Register:** you may create **F64** for anything you find. Do not edit `docs/FOLLOW-UPS.md` —
orchestrator-owned; put your register text in your report. The entry you are closing is
[F63](../FOLLOW-UPS.md) — read it first, it is the spec.

## What this is

`internal/auth/oidc.go:686` is the whole bug, in one line:

```go
func (rp *OIDCRP) Subject(c *Claims) Subject {
	return Subject{
		ID:          c.Subject,
		Username:    c.Email,          // <-- here
		DisplayName: c.Name,
		Email:       c.Email,
		...
```

`Claims` (`oidc.go:380`) parses `sub`, `iss`, `aud`, `email`, `name`, `groups`, `exp` — and **not
`preferred_username`**, the one claim OIDC Core §5.1 defines as *"Username or preferred identifier for
the End-User"*. So the username the app reports is whatever the issuer put in `email`.

freeidp does not send `email` for the e2e user. The captured token in `internal/auth/jwks_test.go`'s
`realFreeIDPToken` — byte-identical to the one the live `/token` exchange returned, which is the
fixture WP77 added — carries `at_hash, aud, auth_time, azp, exp, family_name, given_name, iat, iss,
locale, name, preferred_username, sub` and no `email`. So `Subject.Username` is `""`, and
`dto.User.Username` is `json:"username,omitempty"` (`dto.go:481`), which means the key is **absent**
from `/api/v1/me` rather than present-and-empty. The live answer is
`{"id":"cmxweb-e2e","source":"oidc","sub":"cmxweb-e2e","role":"read-only"}`. `web/src/App.tsx:247-248`
renders `initials(me?.username ?? '??')` and `me?.username ?? '—'`, so every OIDC user sees `??` and
an em-dash where their own name belongs, and `web/src/api/types.ts:535` declares `username: string`
required — TypeScript never flags the missing key because the SPA's own type says it is always there.

This is the e2e framework's first catch. `e2e/journeys/16-oidc-login.spec.ts:276` asserts
`expect(me.username).toBe(USERNAME)` with `USERNAME = 'cmxweb-e2e'` and is **the only red test on
main**: `Expected: "cmxweb-e2e" / Received: undefined`. WP78 wrote it knowing it would fail and
flagged it as its report's finding (c); this package is the fix it predicted.

## The ruling the brief forces — and you may argue with it

**Use the precedence `preferred_username` → `email` → `sub`.** Not `email` first. The reasoning, so
you can attack the right thing:

- `Subject.Username` means *the account's name* everywhere else in this package.
  `internal/auth/local.go:213` sets `Username: user.Username` and keeps `Email: user.Email` as a
  separate field; `internal/auth/token.go:36` sets `Username: t.Owner`. Neither puts an email address
  in `Username`. The OIDC branch is the only one that does, and it does it because `Claims` had
  nothing better to put there.
- The existing test says so out loud, and the comment is where the bug started. `oidc_test.go:1570`:
  `Username: "alice@example", // the email is the username: freeidp has no separate username claim`.
  That rationale is **false** — freeidp sends `preferred_username`, in the fixture sitting in the
  sibling test file. Update that assertion and its comment; do not patch around it and leave the
  wrong sentence in the file.
- `email` first would keep the bug for exactly the users who have both claims: their `username` would
  stay an email address and `preferred_username` would only ever rescue the users who lack one. That
  is a fallback dressed as a fix.

Consequence you must own and test: for an OIDC subject with **both** `email` and
`preferred_username`, `/api/v1/me`'s `username` changes value (from the address to the username).
That is the intended correction, not a regression, and there must be a test row that pins it so the
next person cannot silently revert it.

If you disagree, say so in the report with the argument — do not implement `email`-first quietly and
do not implement it loudly without naming that you are overriding the brief.

## Constraints

- **`Subject.Email` and `Subject.DisplayName` keep their current sources** (`c.Email`, `c.Name`). This
  package changes where `Username` comes from and adds one claim field. It does not merge the two
  human-facing fields or start filling DisplayName from `given_name`/`family_name`.
- **`dto.User`'s `omitempty` tags stay as they are.** Dropping `omitempty` from `username` is the
  tempting one-line alternative and it is wrong here: it would make the local and token paths keep
  shipping the same value twice and would change every DTO in the API for an auth-package bug. With
  the precedence in place the field is populated for every credential kind, so the tag stops biting —
  and say why in the report rather than leaving the reader to infer it.
- **`jwks.go` / `jwks_test.go` are read-only for you.** You may *reference* `realFreeIDPToken` from
  `oidc_test.go` (same package, no edit needed) — prefer that over re-typing the claims, since the
  point of WP77's fixture was to be the thing the tests run against. If referencing it needs a helper
  you cannot reach without editing `jwks_test.go`, mirror the claims in a literal and cite the fixture
  in the comment.
- **`internal/api/**`, `e2e/**`, `web/**`, `Makefile`, `deploy/**`, `docs/**` are not yours.** The
  e2e assertion goes green because of your Go change; you do not edit the spec to make it pass.

## Tests the gate will look at

`TestOIDCRPSubject` becomes a table over the precedence, at minimum:

| claims | expected `Username` |
|---|---|
| `preferred_username` + `email` + `sub` all set | the `preferred_username` |
| `email` + `sub`, no `preferred_username` | the `email` |
| `preferred_username` + `sub`, no `email` | the `preferred_username` ← **the freeidp case, the one that is red today** |
| `sub` only | the `sub` |
| the captured `realFreeIDPToken` claims | `"cmxweb-e2e"` |
| whitespace-only `preferred_username` with an `email` present | the `email` (decide and document whether blank counts as absent — it should) |

Two of those rows must die from one mutation and the rest must survive; that is what makes the table
load-bearing rather than decorative.

## Gates

```
cd /home/cmux/workspace/git/wp80-oidc-username-mapping && go build ./... && go vet ./...
cd /home/cmux/workspace/git/wp80-oidc-username-mapping && go test ./... -count=1
cd /home/cmux/workspace/git/wp80-oidc-username-mapping && make -s lint
cd /home/cmux/workspace/git/wp80-oidc-username-mapping && make e2e E2E_PORT=8130
```

`E2E_PORT=8130` — wave 27's packages held 8110/8111/8112 and 8120; do not collide.

**This time the e2e run is the deliverable, not a signal.** `npx playwright test --list` on main
reports **58 tests in 16 files** and main runs **57 passed / 1 failed**. Your package is the first one
in this repo's history with a green e2e suite as its acceptance criterion: the brief is done when the
run is **58/58**, with `16-oidc-login.spec.ts:276` among the passing. A green `go test` with that
still red means you fixed the Go and not the bug.

## Report must contain

1. The SHA on the first line.
2. The exact diff of `Subject()` and the new `Claims` field.
3. Your position on the precedence ruling — accept or argue, with the argument.
4. The before/after `/api/v1/me` body for the OIDC subject (from the e2e run's own output, not from
   your reading of the code).
5. Gate outputs, read in full — not exit codes alone. Include the playwright summary line.
6. Your mutation, described precisely enough that the orchestrator can pick a different one.
7. Anything you found beyond F63, as an F64 entry in your report.
