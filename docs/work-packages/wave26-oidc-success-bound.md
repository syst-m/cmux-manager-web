# WP75 — F52: the token exchange's 200 path decodes an unbounded body, and it is the last one left in the package

**Owner:** deep-coder · **Wave:** 26 · **Base:** `main` @ `<set at dispatch>`
**Register:** closes **F52**. You may also create **F56** for anything you find.
**Sibling packages this wave:** WP74 (`internal/api`, `internal/kube`) and WP76 (`web/`, `Makefile`,
`e2e/`). Neither is in `internal/auth`; the files listed under *You own* are the whole of your write set.

## What this is

`Exchange` has two response paths and only one of them is bounded. WP71 closed F51 by reading the
**non-200** body through `io.ReadAll(io.LimitReader(body, maxTokenErrorBodyBytes))`
(`internal/auth/oidc.go:521`). The **200** path, four lines above the call to that helper, still says:

```go
var tr TokenResponse
if err := json.NewDecoder(resp.Body).Decode(&tr); err != nil {
	return nil, fmt.Errorf("auth: oidc: token exchange: decode: %w", err)
}
```

WP71 left it that way deliberately and filed it instead of fixing it in passing — its merge message
records *"the success path at `:465-468` was deliberately untouched — that is F52"*, and F51's own
brief had already said so: *"if it does not [read bounded], that is a finding for F52."*

The package's own precedent for the fix is two files away: `internal/auth/jwks.go:353` does
`body, err := io.ReadAll(io.LimitReader(resp.Body, jwksMaxBytes))` and then `json.Unmarshal`s the
bytes. `jwks.go:51-54` states the reasoning — a cap sized for what a real response is, because
`io.ReadAll` on an unbounded response is *"a memory claim the package should not make about a network
peer."* The same argument applies verbatim to `/token`, and `oidc.go:476-482` already makes it for the
error path.

**The sweep is already done, so do not repeat it.** `grep -rn "resp.Body" internal/auth/*.go` returns
exactly three hits outside tests: `jwks.go:349` (bounded at `:353`), `oidc.go:456` (the `defer Close`),
and `oidc.go:463`/`:466` (the two `Exchange` paths). There is no userinfo fetch and no second token
call in the package. **F52 is the last unbounded response read in `internal/auth`** — say so in your
report rather than re-deriving it, and if you find a fourth hit, that is F56.

## The one decision this package has to make, and it is not the shape

The shape is precedent-bound: read through a `LimitReader`, then `Unmarshal`. The decision is **the
number**, and the brief refuses to hand you WP71's.

`maxTokenErrorBodyBytes` is 64 KiB and `oidc.go:476-482` justifies it as *"a two-field JSON object"* —
an error envelope. A **success** body is a different object: `TokenResponse` carries an
`access_token`, an `id_token`, and often a `refresh_token`, and the two JWT fields are base64 of a
signed payload plus a signature. A plain token is ~1 KiB; an `id_token` carrying a large group claim
set — which is exactly what this app consumes, since `RoleFromGroups` reads groups out of it — grows
without any hard ceiling in the IdP's own shape. Copying 64 KiB because the neighbouring constant is
64 KiB is the kind of number that gets shipped unexamined and turns a legitimate large token into a
login failure, which is a worse outcome than the memory claim F52 is about.

So: **pick a cap and defend it in the docblock with the reasoning, not just the value.** The brief's
position is that `jwksMaxBytes` (1 MiB) is the defensible floor for a body that can legitimately carry
three JWTs — it is the same order as the package's existing answer for a response of comparable shape,
it is two orders above a realistic token response, and it still bounds the claim to a fixed figure.
Argue for it, argue against it, or argue for a third number, but write down *why* — and if you choose
below ~256 KiB, say what you do about a group-heavy `id_token`, because that is the case that breaks.

Two secondary things the brief does force:

1. **The two paths must not drift into two idioms.** Either introduce one bounded-read helper that both
   `tokenRejectedError` and the success path call (with the cap as a parameter, since the two caps
   differ), or keep two call sites and say in the docblock why sharing is worse. What is not
   acceptable is a bounded error path and an unbounded success path described in two different styles —
   that is how F52 got filed in the first place: F51's author bounded one half and the other half
   became a separate ticket.
2. **Decide what a truncated-but-valid body does, and name it.** `io.ReadAll(io.LimitReader(...))` on a
   body larger than the cap yields truncated bytes, so `json.Unmarshal` fails and the exchange returns
   `auth: oidc: token exchange: decode: unexpected end of JSON input`. That is the correct outcome — a
   body past the cap is not an answer — but it is *indistinguishable in the message* from a body that
   was simply cut off on the wire. If you want the two distinguishable, that is a second finding, not
   something to fold in silently.

## What you must not break

- **`TestOIDCRPExchange` (`oidc_test.go:627`) is the success-path contract** and it must pass
  unmodified: it asserts the POST form field by field *and* `TokenResponse` decoded field by field
  against a 96-byte body. Any cap above 96 bytes satisfies it, which is precisely why it proves nothing
  about the cap and why you need a second test.
- **`TestOIDCRPExchangeFailures` (`:859`) and `TestOIDCRPExchangeRejection` (`:919`)** are WP71's. The
  rejection test's nine rows all exercise the non-200 path; if your refactor of the shared read changes
  any of their asserted messages, the change is a regression — those strings were pinned on purpose.
- **`TestOIDCRPExchangeClientAuth` (`:706`)** reads the request side. Untouched by this package.
- Do not change `TokenResponse`'s field set or JSON tags. The `web/src/api/types.ts` mirror of it is
  not yours this wave (WP76 owns `web/`).

## Tests to write — and the one that makes the fix provable

A cap that is never exercised is decoration, and the obvious test (serve a big body, assert the
exchange fails) does not prove the cap did it — an unbounded `Decode` of the same body succeeds, so you
need a body that is **valid JSON only if read whole**. The design the brief prescribes:

- Build a body of the form `{"access_token":"at-1","extra":"<padding>"}` where the padding is `N`
  bytes of `A`. Choose `N` so the full body is, say, `cap + 1000` bytes.
- **With the cap in place**, the read yields `cap` bytes — the string is cut mid-value, so
  `json.Unmarshal` errors and `Exchange` returns the `decode:` error.
- **Without the cap** the body is valid JSON and `Exchange` returns `nil` error. That is the mutation
  case, and it is the whole point: the test cannot pass on code that forgot the cap.
- Assert the error string, not just `err != nil`, so a future rewording is a deliberate act.

Add it as a table row set rather than one case — the brief suggests three paddings (cap−1, cap,
cap+1) so the boundary itself is pinned and an off-by-one in the `LimitReader` argument is caught.
`cap−1` must **succeed** (the body fits), which is the assertion that stops a future author from
"fixing" this by lowering the cap to zero.

Then the two mutations you must run yourself, in the report, with the failure text quoted:
1. drop the `LimitReader` (restore `json.NewDecoder(resp.Body).Decode`) → the `cap+1` row fails;
2. change the cap to `1` → the `cap−1` row fails. A single mutation is one data point; the brief's
   orchestrator will run a third one of its own choosing.

## Gates

From your worktree, with the absolute path in every command:

```
cd <worktree> && go build ./... && go vet ./... && go test ./... -count=1
cd <worktree> && make lint
```

`make lint` includes `openapi-check`, `sha-check`, `licenses-check` and `doc-copies-check`. This
package changes no manifest and no doc copy, so all four should be no-ops — if `sha-check` or
`doc-copies-check` moves, something in your diff is bigger than the two files you own, and that is
worth catching before the merge. `make typecheck`/`e2e` are not yours (WP76 owns the `Makefile` this
wave); run them only if you want a signal, and note that `make e2e` needs `E2E_PORT` — see the
README's port table.

## You own

- `internal/auth/oidc.go`
- `internal/auth/oidc_test.go`

## You do not touch

- `internal/auth/jwks.go` — its cap is the precedent you cite, not a file you edit.
- `internal/auth/auth.go` — `Status`/`Code` map a `*AuthError` to 401/`unauthenticated` by pointer
  comparison (`auth.go:205`); WP71 verified that. A `decode:` failure is a plain `fmt.Errorf`, not an
  `AuthError`, and stays that way.
- `internal/api/**`, `internal/kube/**` (WP74), `web/**`, `Makefile`, `e2e/**` (WP76).
- `docs/FOLLOW-UPS.md` — the orchestrator owns the register. Put your register text in your report.

## Report must contain

1. The cap you chose and the paragraph justifying it, quoted from the docblock you wrote.
2. Whether you introduced a shared bounded-read helper, and the reason if you did not.
3. The three padding rows and what each asserted.
4. Both mutations, with the failure text each produced and the `git status` that proves they were
   reverted.
5. Register text for closing F52 (one paragraph, in the register's voice) and, if you found anything,
   the F56 entry.
