# WP19 — four `internal/auth` findings the earlier waves reported but did not fix

Wave 6. Wave 5 closed the five headline findings in `docs/wiring-audit.md` and took coverage to 79.7%, but
WP9 and WP16 each filed follow-ups they were not allowed to fix themselves — their file ownership excluded
them. This package is the `internal/auth` half of that backlog. Four findings, all confirmed against the
code on `main`, none of them a matter of opinion.

## You own

- `internal/auth/oidc.go`, `internal/auth/oidc_test.go`
- `internal/auth/auth.go`, `internal/auth/auth_test.go`
- `internal/auth/mode.go`, `internal/auth/mode_test.go`
- `internal/auth/routes.go`, `internal/auth/routes_test.go`

## You do not touch

- `internal/auth/session.go` and `internal/auth/session_test.go` — **read-only.** WP16 changed these
  deliberately (`sessionDeadline`); a change here needs a reason, not a drive-by.
- `internal/api/**`, `internal/lease/**`, `internal/metrics/**`, `internal/store/**`, `internal/kube/**`,
  `internal/collector/**`, `internal/logx/**`, `internal/version/**`, `cmd/**` — **read-only.**
- `web/**`, `e2e/**`, `Makefile`, `go.mod`, `go.sum`, root files, `docs/**`, `api/openapi.yaml`.
- `api/response.go` and `internal/api/audit.go` are **WP20's** this wave.

## Finding 1 — `Claims.Audience` rejects every string-audience ID token

`oidc.go:246` declares `Audience []string`. So at `oidc.go:358`:

```go
var claims Claims
if err := json.Unmarshal(raw, &claims); err != nil {
    return nil, fmt.Errorf("auth: oidc: parse JWT payload: %w", err)
}
```

a token with `{"aud":"my-client"}` fails that call — `json: cannot unmarshal string into Go struct field
Claims.aud of type []string` — and the function returns on the next line. The normalisation directly below
it (362-371), whose own comment says *"aud is a string or an array (RFC 7519 §4.1.3); re-decode just that
field to cover both"*, is therefore **unreachable for the string case it was written for**: the re-decode
never runs because the first unmarshal already aborted.

The consequence is not cosmetic. RFC 7519 §4.1.3 permits a single audience as a bare string, and real IdPs
emit it — so `Verify` fails for any token from such an IdP, and the failure surfaces as a parse error rather
than as an audience mismatch. The comment describes the correct behaviour and the type declaration defeats it.

**Fix it at the type, not at the call site.** Reordering the two unmarshals would fix `decodeJWTPayload` but
leave `Claims` unconstructible from any JSON with a string `aud` — and `Claims` is exported, so any other
decoder hits the same wall. The fix is:

```go
type Audience []string

func (a *Audience) UnmarshalJSON(b []byte) error { /* string → one-element, array → decode, null → nil */ }
```

with `Claims.Audience` retyped to `Audience`, and the now-redundant probe block at 362-371 removed. Confirm
the probe block is genuinely subsumed before deleting it — if it handles a case the new method does not, say
which rather than dropping behaviour.

## Finding 2 — `New` never validates the OIDC config it accepts

`auth.go:276` `New(cfg Config)` validates the two modes (`ParseMode`, `ValidateFor`) and then constructs
`OIDC: NewOIDCRP(cfg.OIDC)` — but never calls `cfg.OIDC.Validate()`, which exists at `oidc.go:65`. So a
config with an empty issuer, or an empty client ID, or a malformed issuer URL is accepted at startup and
only fails at the first login attempt, when the operator has already deployed the binary.

Validate it in `New`, in the same position as the other startup validations, so a bad OIDC config is a
startup failure. Two things to get right: only validate when the mode actually needs OIDC (validating an
empty OIDC config under `--auth=off` or `--auth=local` would break every non-OIDC deployment), and say in the
commit which modes you gated on and how you derived that from `Mode`/`Accepts`.

## Finding 3 — a Bearer token on an open route in `ModeOff` returns 401

`auth.go:396` checks for a Bearer token *before* it switches on the mode, and `mode.go:108-126`:

```go
func (m Mode) Accepts(k CredentialKind) bool {
    if m == ModeOff {
        return k == KindNone
    }
```

makes `ModeOff.Accepts(KindToken)` false. So in `--auth=off`, a request carrying an
`Authorization: Bearer …` header gets a **401** where the mode promises anonymous access — the
`case ModeOff: return Anonymous()` at 409 is unreachable for any request that presents a token. A browser or
proxy attaching a stale `Authorization` header to `/readyz` or `/version` fails against the open group.

No test pins either reading, so this is undocumented as well as unexamined. Two defensible positions: a
stray header on a public endpoint should not break it (treat the token as ignorable under `ModeOff`), or a
token the mode cannot use is correctly an error. **Pick one, say which and why in the commit message, and pin
it with a test** — the finding is not "which is right", it is that the behaviour is currently accidental.
The two readings differ in one line, so the test is the deliverable, not the branch.

## Finding 4 — `Table.Register` has a branch that cannot be reached

`routes.go:289` `func (t Table) Register(mux *http.ServeMux, handlers map[string]http.Handler) error`. Read
it and establish the duplicate-handler branch: `internal/api/router.go` builds `out[pattern] = …` into a map,
so a duplicate pattern collapses at map-insertion and can never appear in the slice twice. Determine whether
the branch is dead code that should go, or live code that `router.go`'s map construction has silently
disabled — the two readings have different fixes and the file's own doc comment should settle which. Report
which you found; do not delete a branch you have not proven unreachable.

## The bar

Each finding needs a test that would have failed before the fix. For finding 1 that is directly provable:
write the string-`aud` test first, run it, capture the `cannot unmarshal string into Go struct field` failure
verbatim, then apply the fix and re-run. Findings 2-4 are the softer kind — a test asserting the newly-correct
behaviour plus a stated reason why the pre-fix code could not satisfy it.

## Verification

```sh
cd <worktree>
go build ./... && go vet ./... && gofmt -s -l internal/auth
go test ./internal/auth/ -count=1
go test ./internal/auth/ -count=5 -race
go test ./... -count=1
golangci-lint run ./internal/auth/...   # not `make lint-go` — that target can exit 0 silently
make cover
```

Report the coverage delta for `internal/auth` specifically, not just the total.
