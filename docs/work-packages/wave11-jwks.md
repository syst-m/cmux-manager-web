# WP30 — F-01's remaining M3 half: real JWKS signature verification in `internal/auth`

**Owner:** deep-coder (strong) · **Wave:** 11 · **Base:** `main` @ `9718174`
**Spec:** `pen/2026-12-20-cmux-manager-web/report.md` F-01, and the doc comment you are replacing at
`internal/auth/oidc.go:336-344`.

## What is already done and what is left

WP27 shipped F-01's **interim** fix. `Verify` (`oidc.go:345`) now rejects `alg: none` and empty
signatures, requires `alg` ∈ `{RS256, ES256}`, and makes `iss` and `exp` mandatory claims instead of
conditionally checked ones. Its own doc comment states the residual in the first person:

> *The audit's F-01 interim: the signature is not yet verified against the JWKS — M3 adds the key
> fetch — … Until the JWKS fetch lands, a correctly shaped token with a wrong-but-allowlisted-alg
> signature still passes; that residual is F-01's M3 half and is named in the WP27 report.*

That sentence is your package. A well-formed RS256 token with a garbage signature still passes today,
and `plan.md` lists JWKS verification as an M3 deliverable.

## You own

- `internal/auth/**` — `oidc.go`, `token.go`, `local.go`, `auth.go`, `routes.go` and every
  `_test.go` beside them
- `pen/2026-12-20-cmux-manager-web/proofs/f01_test.go` — the F-01 proof. **Update it to assert the
  verified behaviour**; do not delete it. The interim's assertions (alg allowlist, empty signature,
  mandatory `iss`/`exp`) must all survive as sub-tests — they are the WP27 work, and a proof that
  silently drops its earlier cases is how a fix regresses unnoticed. Add the case the interim could
  not have: a correctly-shaped RS256 token whose signature does not match the key must now be
  **rejected**.
- `pen/2026-12-20-cmux-manager-web/proofs/last-run.txt` — re-capture it from your run.
- `pen/2026-12-20-cmux-manager-web/proofs/harness_test.go` — **added to this list at merge time.**
  WP30 edited it (19 lines) without being told to, disclosed it as an ownership exception, and was
  right to: `run.sh` runs every proof and this package's DoD requires `PROOFS_OK`, so once an
  unsigned token stopped verifying, F-02's proof — which chained one — could not stay as written.
  No other wave-11 brief claims the file. The brief's original list was short one file, not the
  agent's discipline short one line.

## You do not touch

`internal/api/**` (WP28 owns it this wave), `internal/kube/**` and `go.mod`/`go.sum` (WP29),
`api/openapi.yaml` and `docs/api.md` (WP31), `web/**`, `e2e/**`, `Makefile`, `.github/**`, `docs/**`,
`pen/**` other than the two files above, root files.

**`go.mod` is the constraint to think about first.** The module has no JWT library — not as a direct
require and not in the indirect graph either (`grep -rn golang-jwt go.mod go.sum` returns nothing),
and `oidc.go` hand-rolls JWT decoding with `encoding/base64` + `encoding/json`. So you have two
options and the choice is yours to make and justify in the report:

- **stdlib only** — verify RS256 with `crypto/rsa` (`VerifyPKCS1v15`) and ES256 with `crypto/ecdsa`
  (`VerifyASN1`), parse the JWK into `*rsa.PublicKey` / `*ecdsa.PublicKey`. No dependency, consistent
  with how this package already decodes tokens, and it keeps you off WP29's manifest seam entirely.
- **`github.com/golang-jwt/jwt/v5`** — the conventional choice, but it is a `go.mod` change and
  `go.mod` belongs to WP29 this wave. If you want it, **say so in your report and do not edit
  `go.mod`** — the manifest owner adds it.

Default to stdlib unless you find a concrete reason not to.

## The work

1. **JWKS fetch.** Fetch the issuer's JWKS (the discovery document's `jwks_uri`, or the configured
   URL), with caching and a refresh policy — keys rotate, so a key you have never seen must trigger a
   refresh, and that refresh must be rate-limited so an attacker minting unknown-`kid` tokens cannot
   make you hammer the issuer. State the policy you chose (TTL + the unknown-kid refresh cooldown) in
   your report.
2. **Verify the signature** against the keyed JWK for the token's `kid`, for the allowlisted algs
   only. A `kid` that isn't in the JWKS is an error, not a fallback to "assume it's fine".
3. **Keep every interim check intact** — the alg allowlist, the empty-signature rejection, the
   mandatory `iss`/`exp`, the issuer match. The signature check *adds* to them; it does not replace
   the manual decode path.
4. **Update the doc comment at `oidc.go:336-344`** so it no longer describes an interim that has
   shipped. A comment that documents a superseded state is how the next reader re-introduces the bug.
5. **`f01_test.go`** — flip the "garbage signature accepted" rows to rejected, keep the interim rows,
   add the unknown-`kid` case. Re-capture `last-run.txt`.

## Definition of done

```sh
cd <your worktree>                      # absolute path, every command
go build ./... && go vet ./... && gofmt -s -l .
golangci-lint run ./...
go test ./... -count=1
bash pen/2026-12-20-cmux-manager-web/proofs/run.sh && echo PROOFS_OK
make cover                              # must stay >= 70%
make e2e                                # all specs; capture the real exit code
```

`make e2e` is on this list because the e2e suite logs in through the local path and the auth package
is load-bearing for every one of the 38 specs — and because of the specific WP27 lesson: F-05's fix
here turned an unreadable CA bundle into a hard error and broke every off-pod run, which is only
visible if you actually run the e2e suite on your branch. Capture the real exit code
(`make e2e > /tmp/e2e.log 2>&1; echo EXIT=$?`), and kill any `cmxweb` already on the port first
(`pkill -f '[c]mxweb'`) — `reuseExistingServer: !process.env.CI` means a local run will test someone
else's stale binary and tell you it passed.

**Verify your own test before you claim it.** For the load-bearing assertion — the one that rejects a
bad signature — mutate the code it guards *differently than you wrote it*: e.g. make the verification
return `nil` unconditionally instead of deleting the call, and confirm the test fails with a message
naming the defect. Confirm the mutation applied (grep for it) before believing the run.

Commit on your branch ending `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.

**You may refuse an instruction.** If freeidp signs with an algorithm outside `{RS256, ES256}`, if
the discovery document at the configured issuer has no `jwks_uri`, or if verifying against the real
freeidp JWKS reveals that the interim's allowlist is wrong, report it with the evidence rather than
widening the allowlist to make your test pass.
