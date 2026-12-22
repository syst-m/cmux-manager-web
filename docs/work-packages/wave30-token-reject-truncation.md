# WP82 — F62: a truncated §5.2 envelope still claims a code

**Owner:** deep-coder · **Wave:** 30 · **Base:** `main` @ `2e4625c`
**Worktree:** `/home/cmux/workspace/git/wp82-token-reject-truncation` — `cd` to it on **every**
command. The primary checkout at `/home/cmux/workspace/git/cmux-manager-web` is off-limits while you
run; it is on `main` and other work lands there.
**Register:** you may create **F66** for anything you find. Do not edit `docs/FOLLOW-UPS.md` —
orchestrator-owned; put your register text in your report. The entry you are closing is
[F62](../FOLLOW-UPS.md) — read it before you start; it is the spec.

## What this is

F62 is one clause wide and it is not a formatting complaint. `tokenRejectedError` builds the non-200
token-exchange error, and its decode step is:

```go
_ = json.Unmarshal(raw, &ter)
```

`encoding/json` decodes a struct member by member and stops at the first error, so members that
arrived *before* a truncation stay populated. A §5.2 body cut after the `error` member has completed —
`{"error":"invalid_grant","error_description":"AAA…` with the wire dying inside the description —
leaves `ter.Error == "invalid_grant"`, `isOAuthErrorCode` says yes, and the rejection reports
`the token endpoint rejected the code: invalid_grant: AAA…` with **no word about the cut**. The
envelope is not a valid answer and the function reports it as one.

The reason this is a separate entry from F56 is in F56's own closure. F56 (WP79) changed how the
*fallback* speaks — a body past the cap and a body cut on the wire now produce different messages —
and this body never reaches the fallback's truncation wording, because the partial decode hands the
function a code to claim and the claimed-code branch wins. So the fix is not in the fallback's string;
it is in the *precedence* between "I decoded a code" and "I know this read was cut".

## The decision the brief forces

WP79's `readBodyCapped` now returns `([]byte, error)` (that was F56's chosen signature) and both call
sites distinguish three read shapes: parsed-OK, capped-at-limit, short-read-with-error. So
`tokenRejectedError` **already knows** whether the body it was handed was cut. Use that; do not
re-derive it from the bytes.

The decision you have to make and write down is what a *cut* body that still yielded a valid code
should report. The options are not equivalent and the entry does not pick:

- **The truncation note replaces the code.** A cut body is not an answer, so the rejection stops
  claiming `invalid_grant` at all and says only what the read shape supports. Cleanest epistemically.
  Costs the operator the one piece of information the partial decode legitimately recovered — the
  `error` member *did* arrive complete, and `invalid_grant` vs `invalid_client` is the difference
  between "the code is bad" and "the client secret is bad", which is the whole reason F51 built this
  function.
- **The code is kept and the truncation note is appended.** `invalid_grant: AAA… (body truncated at
  N bytes)` — the code stays, the reader learns the envelope is incomplete, and the description they
  see is known-partial. Costs: you are now emitting a composite message whose two halves come from
  two different proofs, and every future reader has to know which half is authoritative.
- **Something narrower.** If you can name a rule that is not either of the above — for instance, keep
  the code only when the *error member itself* completed, which is knowable from the bytes you have —
  say so and argue it.

Whichever you take, the function must end up able to distinguish **four** outcomes on a non-200 body,
not three: a well-formed envelope, a well-formed-but-rejected envelope with a code, a cut envelope
that yielded a code, and a cut envelope that yielded nothing. F56 shipped the last two as one shape
for the fallback path; F62 is the case where the *code* path and the *cut* shape collide.

## What you must not break

- **`tokenRejectedError`'s docblock at `oidc.go:530-548`.** It enumerates three shapes and pins the
  wording of each, including the "unexpected status %d" fallback that exists so the lossy case keeps
  the pre-F51 wording. If you add a fourth outcome you extend that enumeration in place; you do not
  silently re-word the three it already settled.
- **`isOAuthErrorCode`'s allowlist.** The set of codes it accepts is a contract with `api.md` §1.3 and
  F51's closure. You are changing when a code may be *claimed*, not which codes exist.
- **`AuthError`'s type contract.** `auth.Status` and `auth.Code` branch on the type, not the string.
  If your change alters which status/code a cut body maps to, say which row of `api.md` §1.3 that is
  and why.
- **The cap values.** `maxTokenErrorBodyBytes` (64 KiB) and `maxTokenSuccessBodyBytes` (1 MiB) are
  defended in place (F52 argued the 1 MiB number in public at `:495-499`). This package changes what a
  cut body *reports*, not what it accepts.
- **WP79's existing test table.** Its rows are the F56 proof. Extend the table; do not re-shape rows
  that already pass to fit your new wording, and if a row's *expectation* must change, say which row
  and why in the report.

## The fixture comment you have to deal with

WP79 left a comment in `oidc_test.go` naming F62 as the reason one fixture cuts the wire *before* the
`error` value completes — deliberately, so the truncation note stays visible. Once you fix F62, that
comment's justification changes: the cut-after-`error` case it avoided is now a case the code handles
rather than one it gets wrong. Read it, decide whether the fixture should now be split into the two
cut positions (before the value completes, and after), and say what you did. Leaving a comment that
describes a bug that no longer exists is the failure mode this repo has already been charged with twice.

## Tests the gate will look at

The load-bearing property is **precedence**, so a test that only asserts "the message changed" proves
nothing. You need, for the non-200 path, rows that separate:

| read shape | decode result | must report |
|---|---|---|
| complete body, valid envelope | ok | the code, no truncation note |
| complete body, no `error` member | ok | the unexpected-status fallback wording |
| cut body, `error` member complete | error | **your chosen treatment of a claimed code on a cut body** |
| cut body, `error` member incomplete | error | no code claimed |
| at-cap body, valid envelope | capped | the cap wording |
| at-cap body, partial envelope | capped | the cap wording |

The two "cut" rows must produce **different** messages from each other and from the complete-body row,
for input bytes that differ only in where the wire ended. Make the cut-after-`error` fixture one whose
parse succeeds only if read whole, so a test cannot pass on code that ignores the read error.

Then mutate your own work before reporting: break the precedence and show which row dies naming what.
Describe your mutation precisely enough that the orchestrator can pick a different one — it will run a
second mutant of its own.

## Gates

```
cd /home/cmux/workspace/git/wp82-token-reject-truncation && go build ./... && go vet ./...
cd /home/cmux/workspace/git/wp82-token-reject-truncation && go test ./internal/auth/ -count=1
cd /home/cmux/workspace/git/wp82-token-reject-truncation && go test ./... -count=1
cd /home/cmux/workspace/git/wp82-token-reject-truncation && make -s lint
cd /home/cmux/workspace/git/wp82-token-reject-truncation && make e2e E2E_PORT=8160
```

`E2E_PORT=8160` — wave 29's ports (8130/8140) are free now, but take 8160 anyway so a re-run cannot
collide with anything the orchestrator has open. The e2e run is a signal, not your deliverable: the
login journey drives the exchange you are editing, so a red e2e run on a green unit suite is a finding
you must explain, not ignore. **A fresh worktree needs `cd web && npm ci --no-audit --no-fund` before
`make e2e` will run** — the tracked `e2e/node_modules` is a symlink to `../web/node_modules`, which is
gitignored and therefore absent in a new worktree (this is F65's second finding; the lockfile must come
out of the run unchanged).

## You own

- `internal/auth/oidc.go`
- `internal/auth/oidc_test.go`

## You do not touch

- `internal/auth/jwks.go`, `internal/auth/jwks_test.go` — WP77's shape is settled and its read contract
  is F56's counter-example.
- `internal/auth/local.go`, `internal/auth/token.go` — the other credential kinds, whose `Subject`
  shape WP80 just settled.
- `internal/api/**`, `e2e/**`, `web/**`, `deploy/**`, `docs/**`, `Makefile`

If you need one of those edited, name the file and the exact lines in your report instead of editing it.

## Report must contain

1. The SHA on the first line.
2. The decision you took on the cut-body-with-a-code case, and the paragraph rejecting the others.
3. Every message string the non-200 path can now emit, with which row produces it.
4. What you did with the fixture comment described above.
5. The test table and which row dies under your mutation, plus the exact mutation.
6. Gate outputs, read in full — not exit codes alone.
7. Anything you found beyond F62, as an F66 entry in your report.
