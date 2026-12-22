# WP79 — F56: a body cut by the cap and a body cut on the wire produce the same decode error

**Owner:** deep-coder · **Wave:** 28 · **Base:** `main` @ `eabd9fb`
**Register:** you may create **F62** for anything you find. Do not edit `docs/FOLLOW-UPS.md` —
orchestrator-owned; put your register text in your report. The entry you are closing is
[F56](../FOLLOW-UPS.md) — read it before you start; it is the spec.

## What this is

`internal/auth/oidc.go:514` is the package's single bounded-read helper:

```go
func readBodyCapped(r io.Reader, limit int64) []byte {
	body, _ := io.ReadAll(io.LimitReader(r, limit))
	return body
}
```

Two call sites, both of which need a cap and neither of which can say *why* the read stopped:

- `oidc.go:466` — the 200 path. `json.Unmarshal(readBodyCapped(resp.Body, maxTokenSuccessBodyBytes), &tr)`
  and on failure `fmt.Errorf("auth: oidc: token exchange: decode: %w", err)`.
- `oidc.go:555` — `tokenRejectedError`, the non-200 path, capped at `maxTokenErrorBodyBytes`.

The swallowed `_` is deliberate and its docblock at `:508-513` says so: a body past the cap is not an
answer on either path, so returning the truncated bytes and letting the parse fail is correct
behaviour. F56's complaint is not the behaviour, it is the **operator-visible message**. A 3 MiB
response from a peer that lied about its size and a 200 whose TCP connection died at 600 KiB both
produce `auth: oidc: token exchange: decode: unexpected end of JSON input`. Those two want different
runbooks — one is "your IdP is broken", the other is "the network to it is broken" — and the current
error cannot tell them apart.

The entry names the discriminator and it is the whole task: **the two cases differ only in whether
`io.ReadAll`'s error is non-nil, and whether the byte count equals the cap.** A capped read returns
`len(body) == limit` with `err == nil` (LimitReader ends cleanly at the limit); a wire failure returns
`len(body) < limit` with `err != nil`. A read that ends exactly at the cap *with* an error is the third
case and you must decide which side it belongs on and say why.

## The decision the brief forces

F56 says the fix is *not* to widen the error string, and names the reason: `jwks.go:353` has the same
shape and **its contract is the counter-example — it returns the read error**, so a helper that
swallows it cannot be silently aligned with one that does not. So you are choosing how much of the
internal read shape `Exchange`'s error contract exposes, and you have to write the choice down:

- **Return the error too.** Change the helper to `([]byte, error)` and let both call sites decide what
  to do with it. Aligns the two paths' *shape* with `jwks.go:353` without forcing their *wording* to
  match, and it is the only version where a future caller can choose. Costs: the helper stops being
  one-expression-at-the-call-site, and both call sites gain a branch they currently don't have.
- **Keep `[]byte` and encode the distinction in the value.** Return a small struct or a sentinel the
  callers format. Keeps the call sites one-liners and makes the three cases explicit types.
- **Widen the message only.** Rejected by the entry, and you should say why you agree or disagree
  rather than inheriting it.

Whichever you pick, the two call sites must end up able to emit **three distinguishable outcomes** on
a malformed body: parsed-OK, capped-at-limit, and short-read-with-error. Not two.

## What you must not break

- **`Exchange`'s existing error strings for the cases that already have good ones.** `oidc.go:466`'s
  `decode: %w`, `:470`'s `empty access_token`, and everything `tokenRejectedError` builds (its
  docblock at `:530-548` enumerates three shapes and pins the wording of each, including the
  "unexpected status %d" fallback that exists so the lossy case keeps the pre-F51 wording). F56 is
  about the *truncation* cases; do not re-word the ones the register already settled.
- **The cap values themselves.** `maxTokenErrorBodyBytes` (64 KiB) and `maxTokenSuccessBodyBytes`
  (1 MiB) are both defended in place — F52's closure argued the 1 MiB number in public and the
  argument is at `:495-499`. This package changes what a capped read *reports*, not what it accepts.
- **`jwks.go`'s read contract.** You are not allowed to align it by editing it. Its contract is the
  counter-example and it stays as it is.
- **The `AuthError` type contract.** `auth.Status` and `auth.Code` branch on the *type*, not the
  string (`:534-538` says so). If you make the 200-path truncation a typed error, say which
  status/code it maps to and why that is the right row of `api.md` §1.3.

## Tests the gate will look at

A test that only asserts "the message changed" proves nothing. The load-bearing property is
**discrimination**, so the table needs, for each of the two call sites, a body that parses, a body
that is truncated *by the cap*, and a body that is truncated *by the wire* — six rows minimum, and
the two truncation rows must produce **different** messages for the same input bytes. Make the
wire-truncated fixture one whose parse succeeds only if read whole (a JSON object closed at the end),
so a test cannot pass on code that forgot to look at the error at all.

Then mutate your own work before reporting: break one of the three branches and show which row dies
naming what. The orchestrator will run a second mutant of its own, so describe your mutation
precisely enough that it can pick a different one.

## Gates

```
cd /home/cmux/workspace/git/wp79-oidc-read-error-shape && go build ./... && go vet ./...
cd /home/cmux/workspace/git/wp79-oidc-read-error-shape && go test ./internal/auth/ -count=1
cd /home/cmux/workspace/git/wp79-oidc-read-error-shape && make -s lint
cd /home/cmux/workspace/git/wp79-oidc-read-error-shape && make e2e E2E_PORT=8120
```

`E2E_PORT=8120` — wave 27's WP78 holds 8110/8111/8112 and this package must not collide with it. The
e2e run is a signal, not your deliverable: the login journey drives the exchange you are editing, so a
red e2e run on a green unit suite is a finding you must explain, not ignore.

## You own

- `internal/auth/oidc.go`
- `internal/auth/oidc_test.go`

## You do not touch

- `internal/auth/jwks.go`, `internal/auth/jwks_test.go` — their read contract is this finding's
  counter-example and WP77's shape is settled.
- `e2e/**`, `Makefile` — live in a sibling worktree (WP78) that is open right now. Do not read that
  worktree as a source of truth about the suite; run the gate from your own.
- `web/**`, `deploy/**`, `api/**`, `docs/**`

## Report must contain

1. The SHA on the first line.
2. The decision you took on the helper's signature, and the paragraph rejecting the other options.
3. The three outcomes each call site can now emit, with the exact message strings.
4. The test table and which row dies under your mutation.
5. Gate outputs, read in full — not exit codes alone.
6. Anything you found beyond F56, as an F62 entry in your report (the register is orchestrator-owned).
