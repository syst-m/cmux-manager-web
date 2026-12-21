# WP71 — F51: a rejected authorisation code is reported as a server error, because the token endpoint's body is discarded

**Owner:** deep-coder · **Wave:** 25 · **Base:** `main` @ `94dd8ec`
**Register:** closes **F51**. You may also create **F52** for anything you find.

## What this is

`internal/auth/oidc.go:456-457` is two lines that cost M3 two waves:

```go
if resp.StatusCode != http.StatusOK {
    return nil, fmt.Errorf("auth: oidc: token exchange: unexpected status %d", resp.StatusCode)
}
```

The body is read only on the success path (`:459-461` decodes it into `TokenResponse`). So every
non-200 the token endpoint answers becomes the same bare `fmt.Errorf`, and the OAuth error body the
IdP actually sent — `{"error":"invalid_grant","error_description":"..."}` — is thrown away.

Two consequences, and the register records both:

1. **`invalid_grant`, `invalid_client` and `server_error` collapse into one string.** They are three
   different answers with three different causes and the caller cannot tell them apart.
2. **A bare `fmt.Errorf` is not an `*AuthError`, so `auth.Status` maps it to 500.**
   `internal/auth/auth.go:196-213` returns `http.StatusInternalServerError` for anything that is not a
   `*RouteError`, `*PermissionError`, or `*AuthError`; `Code` (`:216-231`) returns `"internal"`. And
   `internal/api/response.go`'s `WriteAuthError` replaces the message with the literal
   `"internal error"` for every 500 — so the client is not even allowed to see the string that was
   built.

That is not theoretical. A valid state with a bogus code answers
`500 {"error":{"code":"internal","message":"internal error","requestId":"req_34d89213"}}`, while a
wrong state answers `401 {"error":{"code":"unauthenticated",...}}`. The wrong-code case is the one that
held M3 open for two waves, and it was diagnosed as a server fault because the response said so.

`internal/auth/oidc_test.go:857` pins the loss rather than catching it:

```go
{"400 from the IdP", `{"error":"invalid_grant"}`, http.StatusBadRequest, "auth: oidc: token exchange: unexpected status 400"},
```

The test asserts the *status code appears in the message*. It never asserts the IdP's `error` value
survives, so a fix that reads the body changes that expectation — and the change is the proof.

## The work

**Read the body on the error path and turn it into a typed auth error.** The shape already exists in
the package: `AuthError{Cause: string}` (`auth.go:153-157`, `Error() = "auth: " + Cause`), with
`ErrUnauthenticated` (`auth.go:169`) as the sentinel for 401 / `unauthenticated` and `ErrCSRF`
(`auth.go:173`) as the precedent for a *named* cause that `Status`/`Code` special-case.

Decide, and argue in the report, between:

- **a sentinel** (`var ErrTokenRejected = &AuthError{Cause: "..."}`) — matches `ErrCSRF`'s pattern and
  `errors.Is` works by cause (`auth.go:160-163`), but a sentinel cannot carry *which* OAuth error the
  IdP named, which is the whole point of the finding; and
- **a constructed `*AuthError`** carrying the IdP's `error` value in `Cause` — carries the fact, and
  `Status` still returns 401 and `Code` still returns `unauthenticated` because both branch on the type
  rather than the string.

The second is what the finding needs; say why in the report rather than inheriting it.

**Bound the read.** The body comes from a network peer. `io.ReadAll` on an unbounded response is a
memory claim the package should not make casually — use `io.LimitReader` and say what limit and why.
Check whether the success path (`:459-461`) has the same property; if it does not, that is a finding
for F52, not something to fix silently in the passing path.

**Decide what the message may say.** `docs/api.md` §1.3's rule is that `details` is redacted
server-side and *"an error echoing a rejected PUT body must echo the fingerprint, not the value
(§12.3)"*. The OAuth `error` value (`invalid_grant`) is a machine code and safe. The
`error_description` is free prose from the IdP and may name a client, a redirect URI, or a
user identifier. Say which you surface and why; do not paste an unbounded IdP string into a response
body because the type let you.

**Check whether §1.3 needs a new row.** It probably does not: the table already carries
`unauthenticated` at 401 (`docs/api.md:57`), and the fix makes the exchange *use* a code the spec
already declares rather than adding one. If you conclude a row is needed, add it and say why the
existing one does not cover it. If not, say that — a brief that asks for a row and a package that
proves one is unnecessary is a better outcome than a package that adds a redundant row.

**Fix the test, and make it assert the new property.** `oidc_test.go:857`'s row must change. Add
coverage that would have caught the original defect: a table over the IdP's error bodies
(`invalid_grant`, `invalid_client`, `server_error`, a 400 with no JSON body at all, a 200 with a
malformed body) asserting the resulting `auth.Status`/`auth.Code` pair *and* the surviving
`error` value, so the three codes stop collapsing.

## You own

- `internal/auth/oidc.go`, `internal/auth/oidc_test.go` — the exchange and its tests
- `docs/api.md` — only if §1.3 genuinely needs a row; see above
- **`docs/FOLLOW-UPS.md` is the orchestrator's this wave.** Put your F51 closure wording in your
  report; the orchestrator applies it at merge. All three wave-25 packages report instead of editing.

## You do not touch

- **`internal/api/login.go`** — the caller. `handleLoginCallback` (`:55-80`) already routes every
  `Exchange` error through `WriteAuthError`, so a typed error needs no caller change. If you think it
  does, report it; do not edit it.
- **`internal/api/**`, `internal/collector/**`, `web/**`, `e2e/**`, `deploy/**`, `Makefile`,
  `api/openapi.yaml`, `docs/deployment.md`** — owned by other packages this wave or not yours.
- **`internal/auth/auth.go`** — `Status` and `Code` are the mapping table. A constructed
  `*AuthError` needs no change there. If you must edit it, quote the exact lines in your report.

## Rules that bind this package

- **The full Go gate, real exit codes**: `go build ./...`, `go vet ./...`, `go test ./... -count=1`,
  `make -s lint`. Capture to files and read them — `$?` after a pipe is the pipe's status.
- **`make e2e`, allocated `E2E_PORT=8186`** (which since WP50 also claims 8187 — `Makefile:311`
  derives the off-profile server's port as `E2E_PORT + 1`). Probe both with
  `curl -s -o /dev/null --max-time 1 http://127.0.0.1:<port>/`; a non-zero exit means free (exit 7).
  `ss`/`lsof`/`fuser`/`bc` do not exist on this box and `pgrep -f` self-matches the invoking shell's
  argv. **Baseline is 53 tests across 15 legs.** Run it **twice** and report both counts.
- **No `make web`, no `make dist-check`, no `npm ci`.** Nothing here changes the bundle.
- **Mutation-test your own work, and make your mutation different from whatever the package's own
  mutation is.** The load-bearing property is *the body is read on the error path*. A mutation that
  only deletes the read is the obvious one; prefer a narrower one — make the parse succeed but discard
  the `error` field (so the body is read and the fact is still lost), and confirm the new test dies
  naming the missing value. **Grep to confirm each mutation applied before you read the result.**
- **If a premise here is wrong, say so rather than implementing it.** Every location above was opened
  against `94dd8ec` by the orchestrator. If `oidc.go:456-457` does not read as quoted, or
  `auth.go:196` does not map a bare error to 500, that is the thing to report.

## Definition of done

`internal/auth/oidc.go`'s non-200 path reads a bounded body and returns a typed auth error carrying
the IdP's `error` value; `oidc_test.go:857`'s pinned-loss row is replaced by a table that asserts the
`Status`/`Code` pair and the surviving value across the three OAuth error codes plus the
malformed-body cases; a report stating the sentinel-vs-constructed choice and the
`error_description` surfacing rule, and whether §1.3 needed a row; `go build`, `go vet`,
`go test ./... -count=1`, `make -s lint` at real exit 0; `make e2e E2E_PORT=8186` green twice with
counts against the 53 baseline; one mutation grep-confirmed applied and confirmed failing with a
message naming the defect; F51 closure wording in the report.
