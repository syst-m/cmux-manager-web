# WP9 — `internal/auth` tests: the security-critical package with zero test files

Wave 4. `internal/auth` is 2,051 lines of authentication code and has **no test file at all** — not a
low percentage, a literal zero. It is also the package where two shipped bugs were found by reading
rather than by tests (the `POST /api/v1/login/local` gate, and the `TokenStoreFromSecretData` function
that had no caller). Both were bugs a test would have caught. This package is the highest-value test
work in the repo.

## You own

- `internal/auth/*_test.go` — every test file you create, in that directory only.

## You do not touch

- Any non-test `.go` file under `internal/auth/`. **You are read-only on the implementation.** If you
  find a bug, write the test that proves it and report it; if the test cannot pass without changing the
  implementation, say so in `FOLLOW-UPS` rather than editing the source. The one exception is a source
  change you and your report both name explicitly.
- `internal/api/**` (WP6's, merged — `router_test.go` already covers the route table's spec parity).
- `cmd/cmxweb/main_test.go` (merged), `web/**`, root files, `go.mod`, `go.sum`, `docs/**`.

## What to test — properties, not line count

Do not chase coverage numbers. Test the properties that break silently:

1. **Token hashing and lookup** — `NewToken` shape/prefix, `HashToken` determinism and that two
   different tokens hash differently, `MemoryTokenStore.Add/Lookup/Revoke`, the revoked and expired
   paths both returning `ErrUnauthenticated` (not a distinguishable error, per the doc comment), and
   that `Lookup` rejects the empty string.
2. **`TokenStoreFromSecretData`** — the `admin-token`/`admin-username`/`admin-role` triple, the
   `admin` default role, an unparseable role returning an error, and the documented
   "empty admin-token yields an empty store — the disabled bearer path, not an error".
3. **Modes and the route table** — `ParseMode` accepting/rejecting the documented set, `ValidateFor`
   rejecting `app=off` and rejecting `off` for groups that require a credential, `MuxPattern`/`muxPath`
   for the two documented grammar translations (`{name}:verb` → `{name}`, and `/*` → `/`), and
   `matchPath`'s exact/wildcard/subtree rules including the `len(pattern) > 1` guard that stops the
   SPA-shell `/` row from matching `/api/v1/version`.
4. **`Table.Register`** — the two failure modes it exists to prevent: a row with no handler, and one
   pattern registered twice with *different* handlers. Also that two rows sharing one pattern with the
   *same* handler is accepted.
5. **Local credentials** — `LoadSecretData`'s two accepted shapes (flat `admin-username`/`admin-password`
   pair, and `users.yaml`/`users.json`), `Authenticate` success and failure, and the
   `AllowAttempt`/`RecordFailure` rate-limit window (this is the anti-brute-force path; test the window
   boundary, not just the happy path).
6. **Middleware / `SubjectFrom`** — that a request through the gate carries the subject the credential
   names, and that the open group answers with no credential at all.

## Verification — run it, report the real output

```sh
cd <worktree>
go build ./... && go vet ./... && gofmt -s -l internal/auth   # must be clean/silent
go test ./internal/auth/ -count=1 -v                          # every test you wrote
go test ./... -count=1                                        # nothing else may break
golangci-lint run ./internal/auth/...                         # 0 findings
go test ./internal/auth/ -count=1 -cover                      # report the number
```

Then **mutation-test your own work** (the skill's rule — a passing test is evidence only if it would
have failed): pick at least three of the properties above, break the implementation each one guards
(soften a comparison, invert a guard, delete a wiring line), confirm the test fails *with a message
naming the defect*, and restore the file byte-identical. Confirm each mutation applied before believing
the result. Report which three you broke and what each failure said.
