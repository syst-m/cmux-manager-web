# WP83 — F67: `salvagedErrorEnvelope` ends its walk early on a nested object holding a non-string value

**Owner:** deep-coder · **Wave:** 31 · **Base:** `main` @ `d0faa52`
**Worktree:** `/home/cmux/workspace/git/wp83-salvage-nested-walk` — `cd` to it on **every** command.
The primary checkout at `/home/cmux/workspace/git/cmux-manager-web` is off-limits while you run; it is
on `main` and other work lands there.
**Register:** the entry you are closing is [F67](../FOLLOW-UPS.md) — read it before you start; it is the
spec. Do **not** edit `docs/FOLLOW-UPS.md` — it is orchestrator-owned; put your register text in your
report. You need no new number: if you find something beyond F67, describe it in your report and the
orchestrator will allocate one.

## What this is

`salvagedErrorEnvelope` (`internal/auth/oidc.go`, added by WP82 in `d6b35a9`) recovers RFC 6749 §5.2's
two members from a body that failed to decode, by walking `json.Decoder.Token()` over the raw bytes.
Its docblock claims *"Nested members are skipped by a depth count, so an `error` inside a nested object
is not the top-level member."* The depth count is correct for **identifying** nesting. The bug is that
the depth-1 key/value state machine is also applied **inside** nested values, so a nested member is not
skipped — it can end the walk.

At `depth > 1`, a non-string scalar reached in key position hits:

```go
case wantKey:
    if !isStr {
        return code, desc // a scalar in key position: malformed bytes; stop salvaging
    }
```

That `return` is correct at `depth == 1` (a non-string in key position means the bytes are not an
object) and wrong at `depth > 1` (inside a nested value, where the walk should be consuming tokens until
the nested value closes, not interpreting them as keys).

Measured, by running the helper over four bodies each cut inside `error_description`:

| body | salvaged `code` |
|---|---|
| `{"error":"invalid_grant","error_description":"AA` | `invalid_grant` |
| `{"meta":{"b":"x"},"error":"invalid_grant","error_description":"AA` | `invalid_grant` |
| `{"meta":[1],"error":"invalid_grant","error_description":"AA` | `invalid_grant` |
| `{"meta":{"b":1},"error":"invalid_grant","error_description":"AA` | **empty** |

The fourth row is the defect. `meta`'s value is an object containing a number, so `1` is read in key
position, fails `isStr`, and returns — discarding an `error` member that had completed. The
string-valued nesting works only because the nested value is consumed *as a key*, which flips `wantKey`
back so the walk reaches `}` and resumes.

## The fix, and what to argue about it

The prescribed fix: **at `depth > 1`, consume tokens until the nested value closes, instead of running
the depth-1 state machine on them.** The walk should only interpret a token as a member name when it is
a direct member of the top-level object; anything deeper is content to be skipped, and it is the
delimiters that matter there.

If you disagree with that shape, say so and argue it rather than implementing past it — but note what the
fix must *not* do. Do not special-case "number in key position" (that leaves the same class of bug for
booleans, nulls, and nested arrays-of-numbers), and do not widen the `isOAuthErrorCode` allowlist or
touch `tokenRejectedError`'s four documented outcomes: F62 settled those in `c36bb79` and this package
changes only *which members the salvage returns*, not what the caller does with them.

Keep the docblock honest. The sentence *"Nested members are skipped by a depth count"* is the claim the
code did not keep; after your fix the docblock should describe what the walk actually does at each depth,
in words a reader can verify against the code.

## Tests the gate will look at

The load-bearing property is **a completed top-level member survives any nested value that precedes
it**. So:

- Add rows covering all four bodies above (the three that already work and the one that does not), so a
  future regression in any nesting shape is caught, not just the fixed one.
- Cover a nested value that is an **array of numbers** and one that is an **object with several keys of
  mixed value types** (`{"meta":{"b":1,"c":"x"},"error":"invalid_grant"`), since a fix that handles only
  one of them is the failure mode this entry is about.
- Keep the existing WP82 rows (a–k) passing unchanged. If one of their expectations must change, name
  the row and justify it in the report.

Then mutate your own work before reporting: break the fix and show which row dies naming what. Describe
the mutation precisely enough that the orchestrator can pick a different one — it will run a second
mutant of its own.

## Gates

```
cd /home/cmux/workspace/git/wp83-salvage-nested-walk && go build ./... && go vet ./...
cd /home/cmux/workspace/git/wp83-salvage-nested-walk && go test ./internal/auth/ -count=1
cd /home/cmux/workspace/git/wp83-salvage-nested-walk && go test ./... -count=1
cd /home/cmux/workspace/git/wp83-salvage-nested-walk && make -s lint
cd /home/cmux/workspace/git/wp83-salvage-nested-walk && make e2e E2E_PORT=8180
```

Read the gate **logs**, not just exit codes — a `| tail` that hides the Playwright summary has hidden a
red run here before. **A fresh worktree needs `cd web && npm ci --no-audit --no-fund` before `make e2e`
will run** (the tracked `e2e/node_modules` is a symlink to `../web/node_modules`, gitignored and
therefore absent in a new worktree), and the lockfile must come out of the run **unchanged** — report
its hash before and after.

## You own

- `internal/auth/oidc.go`
- `internal/auth/oidc_test.go`

## You do not touch

- `internal/auth/jwks.go`, `internal/auth/jwks_test.go`, `internal/auth/local.go`, `internal/auth/token.go`
- `internal/api/**`, `e2e/**`, `web/**`, `deploy/**`, `docs/**`, `Makefile`

If you need one of those edited, name the file and the exact lines in your report instead of editing it.

## Report must contain

1. The SHA on the first line, and confirmation it is committed (`git ls-remote` or `git log -1`).
2. The fix as implemented, and the paragraph on why this shape rather than a special case.
3. The test table you ended with, and which row dies under your mutation plus the exact mutation.
4. Gate outputs, read in full — not exit codes alone.
5. Anything you found beyond F67.
