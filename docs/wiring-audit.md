# Wiring audit — exported Go functions that exist but are never called

Added in Wave 4, alongside the test packages. It exists because the two bugs this project has already
shipped and fixed were both found by *reading*, not by testing: `POST /api/v1/login/local` was gated so
it was unreachable in every auth mode (`3ef5c9b`), and `auth.TokenStoreFromSecretData` existed with no
caller, which left `--auth=token` authenticating nobody in any deploy (`5142de1`). Both are the same
shape — **code that is correct, complete, and never invoked.** A test suite is the durable fix; this
audit is the immediate one, and it is the part of "ensure the codepaths are properly wired up" that a
test suite cannot answer on its own.

## Method

Every exported `func` in `internal/` and `cmd/` (190 unique names, test files excluded from the
definitions), counted for call sites — `.Name(`, `pkg.Name(` or bare `Name(` — across all production
sources, minus the definitions themselves. A name with no call site is then classified by reading its
doc comment, because that is where this codebase records an intentional deferral and stays silent about
an accident.

**47 exported functions have zero call sites.** Most are not bugs. The findings are the remainder.

## Findings — spec'd behaviour whose implementation exists and is never invoked

Ranked by what they cost a user, not by how interesting they are.

**1. The three WebSocket endpoints answer 501, while the SPA ships a terminal and a live log view.**
`internal/api/ws.go:13` — "All three answer 501 in M2." The web side is built: `web/src/components/Terminal.tsx`
on `@xterm/xterm` + `@xterm/addon-fit`, a `TerminalPage`, and a `Logs` page. So the terminal and streaming
logs are **UI-complete and server-absent** — the largest single reason the console is not yet usable
end-to-end, and the reason `kube.Exec`, `kube.PodLogs`' streaming path and `lease.Issuer.ResolveToken`
(documented as answering the WS-PTY handshake's auth question) have no caller. Everything else in this
list is smaller than this.

**2. `metrics.IncAction` is never called — contract 4's per-action counter is unwired.**
`internal/metrics/registry.go` documents it as "counts a completed mutation; `action` matches the audit
event's action field exactly". `ObserveHTTP` is called from `api/middleware.go:161` and `IncAuthEvent`
from `auth/auth.go:477`, so requests and auth events are counted — but a mutation is written to the audit
log and never counted. Any dashboard or alert on the action series reads zero forever.

**3. `auth.SessionStore.Refresh` is never called — api.md §2.5's refresh-on-use does not happen.**
Documented as "applies refresh-on-use (api.md §2.5): the idle window slides forward on every accepted
[r request]". `api/login.go` calls `Sessions.Issue` (twice, the two login paths) and nothing calls
`Refresh`. So a session ends at its original idle deadline no matter how actively it is used — an
actively-used session still logs the user out on a fixed timer.

**4. `lease.Issuer.Expire` is never scheduled — so `StateExpired` is never reached in a running server.**
`lease/lease.go:76` is explicit: StateExpired is "Set by the expiry sweep, **not inferred at read time**".
`issuer.go:364` implements the sweep and nothing calls it — no goroutine, no ticker, no per-request
sweep. A state the model says is only ever set by a sweep that never runs is a state that never happens.

**5. `api/response.go:76` builds ETags from content only; api.md §1.5 requires generation + content.**
`response.go:22` quotes the spec — a weak ETag "built from the informer generation + content hash" — and
`kube/client.go:266` `Generation()` is documented as "the first half of an ETag (api.md §1.5)". The
implementation is `tag := weakETag(body)`: the content half only. The file's own comment says a handler
that computes its own ETag "gets that wrong" — and this is the one place it is computed differently from
the documented rule. Lower severity than 1–4 (304 caching still works) but it is a spec divergence in the
shared writer, not in a caller.

## Not findings — the three categories that account for the other 42

- **Interface satisfaction (3)** — `collector/prometheus.go`'s `MarshalJSON`, `UnmarshalJSON`, `Unwrap`.
  Called through `json.Marshaler`/`json.Unmarshaler`/`errors.Unwrap`, so there is no textual call site.
  A grep-based audit cannot see these; they are false positives by construction.
- **Documented future-milestone owners** — the `internal/kube/write.go` cluster (`PatchSecret`,
  `DeletePod`, `RolloutStatefulSet`, `PatchConfigMap`, `ConfigMapDataPatch`, `SecretStringDataPatch`,
  `StatefulSetReplicasPatch`) is named in `api/config.go:163` as the path "**M3 owns**", and
  `auth/oidc.go`'s `Client` says it exists "so M3's exchange and userinfo calls reuse the CA pin".
  `auth/local.go`'s `HashPassword`/`SetUsers` and `lease.NewWithToken` are provisioning/v1.1/test seams.
  These are built ahead of their callers on purpose, and say so — which is exactly what distinguishes
  them from the `TokenStoreFromSecretData` bug, which said nothing.
- **Accessors and single-word aliases** — `api/router.go:Deps()`, `kube/client.go:Clientset()`,
  `kube/client.go:Informers()`, `collector/prometheus.go:Config()`, `auth/routes.go:GroupFor()`,
  `auth/mode.go:MustParseMode()`, `auth/local.go:LoadSecret()`, `collector/allowlist.go:Names()`,
  `collector/prometheus.go:SetCacheTTL()`, `api/middleware.go:RequestID()`. Public surface kept for
  completeness. One is worth a second look: `MustParseMode` documents itself as "the flag-wiring form…
  which is what main.go wants", and `cmd/cmxweb/config.go` parses the flag a different way.

`SessionStore.Clear` is **not** a finding: `docs/api.md:189` states "a 401 is an error state, not a
logout", and the spec has no logout endpoint — so an uncalled cookie-clear is spec-consistent.

## What happens to this list

Findings 2–5 are small, well-scoped fixes and each one needs a test that would have failed before it —
which is the same requirement the Wave 4 test packages carry. They are Wave 5 work, sequenced after the
Wave 4 branches merge so the fixes land inside tests that can prove them. Finding 1 is not a fix; it is
the M2 WebSocket implementation, and it is the largest remaining piece of the milestone.
