# WP60 — `NewOIDCRP` never calls `Validate()`, so `--auth=oidc` with an empty client id accepts any audience (F11)

**Owner:** deep-coder · **Wave:** 21 · **Base:** `main` @ `13c99a9`

## What this is

`docs/FOLLOW-UPS.md` F11, open since the register was written and marked "Not re-checked by WP54".
Verified against `13c99a9` before this package was cut.

`internal/auth/oidc.go` has two functions that should be joined and are not:

- `func (c OIDCConfig) Validate() error` at **`:86`** — requires the client id, among other things.
- `func NewOIDCRP(cfg OIDCConfig) (*OIDCRP, error)` at **`:180`** — the constructor every caller
  uses. **It never calls `Validate()`.** A grep for `Validate()` in `oidc.go` returns the definition
  at `:86` and nothing else, which is the whole finding.

The consequence is not cosmetic, because the constructor's product encodes the client id into a
guard. The audience comparison on the token-verification path is written as
`rp.cfg.ClientID != ""` — with a client id set, the token's `aud` must match it; with an empty one,
**the comparison is skipped entirely and a token minted for any audience verifies.** So
`--auth=oidc` with `--oidc-client-id` empty starts without complaint and then accepts any audience,
which is the class of misconfiguration that turns a working deploy into a permissive one while
looking healthy. `Validate()` already knows this configuration is invalid. Nothing calls it.

## The decision this package is not free to re-open

**`NewOIDCRP` calls `Validate()` and returns its error, making an invalid OIDC config a construction
error.** The reasoning, so it can be argued with rather than guessed at:

- It is the fix the entry itself names — *"`Validate` requires the client id, but `New` never calls
  `Validate`"* — so it implements a recorded judgement rather than inventing one.
- The alternative is to make the audience check unskippable — remove the `!= ""` guard so an empty
  expected audience never matches. That is stricter and it is the wrong shape: it turns every
  existing config that legitimately omits a client id into a hard failure at *request* time, and it
  leaves `Validate()` still uncalled, so the next validation rule the register adds has the same
  problem again. Fixing the constructor fixes the class.
- The project's own precedent is startup strictness: `docs/api.md` §2.1 says of `--auth` that
  *"unset or invalid is a **startup error** — the default must be a real mode, never silently
  open."* An OIDC config that cannot validate is the same category.

If you disagree, **say so in the report and argue it** — do not implement the opposite silently.
This is the package's central judgement.

## The risk you have to measure, not guess

`NewOIDCRP` is called from `cmd/cmxweb` and from tests. If any existing test constructs an
`OIDCRP` from a partial config that `Validate()` rejects, calling `Validate()` breaks it — and a
package that breaks twelve tests by adding one line has not made a fix, it has moved a problem.

So before you write the fix, **enumerate the call sites** (`grep -rn 'NewOIDCRP(' --include='*.go'`)
and after you write it, **report the count of tests that changed state**, with names. If a test has
to change, say whether it was asserting the permissive behaviour (in which case it is the bug,
pinned, and the change is correct) or whether it was building a legitimately-partial config for an
unrelated reason (in which case the fix is too broad and the report should say so). Do not edit a
test to make it pass without naming which of those two cases it is.

WP56's precedent is the pattern to follow: it changed one pre-existing assertion, said so in the
commit message and the report, and explained why the old assertion was the old contract.

## You own

- `internal/auth/oidc.go`
- `internal/auth/oidc_test.go`

## You do not touch

- **`internal/auth/auth.go`, `mode.go`, `session.go`, `local.go`, `jwks.go`, `token.go`, `routes.go`**
  and their tests. WP61 owns `routes.go` and `session.go` this wave; `auth.go` is WP58's, merged.
- **`docs/**`** — WP61 owns `docs/FOLLOW-UPS.md` this wave. Report the F11 closure wording you want
  and let the merge carry it; do not edit the register from a package that does not own it.
- **`cmd/cmxweb/config.go`** — it is where `OIDCConfig` is populated. If the right fix turns out to
  be a validation there rather than in `internal/auth`, **say so and leave it** rather than editing
  a file you do not own.
- **`e2e/**`, `web/**`, `api/**`, `deploy/**`, `Makefile`** — nothing here needs them.

## Rules that bind this package

- **`go test ./internal/auth/... -count=1` and `go test ./... -count=1` green**, both with real exit
  codes. **No `make e2e`, no `make dist-check`, no `npm ci`, no `make web`** — Go-only, and `npm ci`
  in a worktree has previously wiped the main checkout's `node_modules` through the tracked symlink.
- **`make lint` green**, with its real exit code (golangci-lint v2.16.0, `check-openapi.py`,
  `gen-licenses.py --check`).
- **The secret never reaches a log line or a test literal.** Rule 6. WP56 established the shape: name
  the field and the file, never echo a value.
- **Mutation-test your own fix and confirm each mutation applied** (grep afterwards) before believing
  the result. At minimum: revert the `Validate()` call while keeping everything else, and replace it
  with a call that swallows the error (`_ = Validate()`) — the second is a different mutation and
  catches a test that only checks the constructor returns.
- **If a premise here is wrong, say so rather than implementing it.** Every location above was opened
  against `13c99a9`.

## Definition of done

`NewOIDCRP` calls `Validate()` and propagates its error; a test asserts that an OIDC config with an
empty client id fails to construct (and was observed failing before the fix); the number of tests
whose state changed is reported with names and each one classified as "pinned the bug" or
"legitimately partial"; two mutations confirmed applied and confirmed failing;
`go test ./internal/auth/...`, `go test ./...` and `make lint` report real exit codes; nothing
outside the two owned files changed.
