# WP27 — remediate the 2026-12-20 offensive-security audit (F-01 … F-12)

**Owner:** deep-coder (strong) · **Wave:** 10 · **Base:** `main` @ `8ae17c2`
**Source of the contract:** `pen/2026-12-20-cmux-manager-web/report.md` §5 (the remediation
table). Read it before you start — this file is a routing document, the report is the spec.

## Why this is one package and not three

The audit's proofs are a seam. Every proof in `pen/.../proofs/` asserts the **vulnerable**
behaviour, so fixing a finding turns its own proof red — a fixer must therefore own and update
the proof for whatever it fixes. `internal/auth/local.go` is edited by two findings (F-03's
`RecordFailure` cap and F-06's role default), `internal/api/response.go` by two more (F-09's
duplicate constant, F-10's generic 500 message), and `internal/auth/oidc.go` by two (F-01, F-05).
Splitting that across agents means splitting one file three ways for no gain, because the work is
mostly one-line changes and the merge is where the risk lives. So: one owner, one branch, one gate
run. This is the seam case — integration does not parallelise.

## You own

- `internal/auth/**` — `oidc.go`, `token.go`, `local.go`, `auth.go` and their `_test.go` files
- `internal/api/**` — `login.go`, `middleware.go`, `response.go`, `sessions.go`, `query.go`,
  `audit.go`, `routes.go`, `ws.go`, `leases.go`, `users.go` and their `_test.go` files
- `internal/collector/**` — `prometheus.go`, `cache.go`, `query.go` and their `_test.go` files
- `internal/store/memory.go` + `memory_test.go`
- `deploy/templates/00-rbac.yaml.tmpl`, `deploy/templates/10-config.yaml.tmpl`,
  `deploy/templates/plain-yaml/10-config.yaml`, and the rendered `deploy/00-rbac.yaml`,
  `deploy/10-config.yaml`
- `pen/2026-12-20-cmux-manager-web/proofs/**` — `harness_test.go`, `f01_test.go`,
  `f05_f06_test.go`, `run.sh`, `last-run.txt`, `fuzz/runtimeofsegment.tsv`
- `go.mod` + `go.sum` — **granted for one reason**: F-09's fix names
  `golang.org/x/net/http/httpguts`, and `golang.org/x/net v0.65.0` is currently an `// indirect`
  requirement (`go.mod:52`). Importing it directly means promoting it to a direct require, which is
  a go.mod edit. Normally go.mod is a seam you would not touch mid-wave; you are the only package
  this wave, so there is nothing to collide with. Do not add any *other* dependency — if a fix
  seems to want one, report it instead.

## You do not touch

`web/**` including `web/dist/**`, `e2e/**`, `Makefile`, `docs/**`, `cmd/**`, `api/openapi.yaml`,
`internal/kube/**`, `internal/metrics/**`, `internal/logx/**`, `internal/lease/**`, root files, and
every other file under `docs/work-packages/`.

Two of these need calling out, because the fixes want to reach them:

- **`internal/kube/write.go:258`** (F-07's missing exec audit row) is in `internal/kube/**`, which
  you do not own. **Report it rather than editing it** — the kube package has its own contract and
  its own tests, and adding an audit row to `Client.Exec` is a kube-layer change. The `ws/exec`
  handler is a 501 today, so nothing is reachable through it yet.
- **`api/openapi.yaml`** — if F-02's `returnTo` validation or F-09's header cap changes a documented
  contract, record it in your report instead of editing the spec. The spec is a seam with its own
  checker (`scripts/check-openapi.py`).

## The work, in the report's own order

For each item: implement the fix the report prescribes, then **update that finding's proof to
assert the fixed behaviour.** The proofs are not decoration and must not be deleted — a proof that
now asserts the secure behaviour is what stops the regression. Where the report says a row "flips",
flip it; where it says to add an assertion, add it. Keep every existing sub-test that still applies.

1. **F-03** — `internal/api/login.go:140` `clientIP`: trust `X-Forwarded-For` only when the peer
   address is inside a configured trusted-proxy CIDR set. Add `trustedProxies []string` to
   `auth.Config` and `api.Deps`; **default empty = never trust XFF** (this is the safe default and
   it is what makes the deployed single-pod case correct). Also cap the `attempts` map — evict
   expired keys globally in `local.go:258-266`. Proof: `TestF03_XFFDefeatsLoginRateLimit` — the
   report says all four sub-tests already encode correct behaviour and the 12-with-XFF case is the
   one failing today; after your fix all four must pass.
2. **F-02** — validate `returnTo` at `login.go:36` before storing it: accept only a path starting
   with exactly one `/` (reject `//x`, `http://`, `https://`, `\`), prefer a match against
   `auth.Default()`'s path set, else fall back to `/`. Proof: change `TestF02`'s `Location`
   expectation to `/` for the absolute-URL case and **keep a relative-path case passing**.
3. **F-01** — the interim fix, not the full JWKS fetch: reject `alg: none` and empty signatures,
   require `alg` to be in an allowlist (`RS256`, `ES256`), and make `iss` and `exp` **mandatory**
   claims instead of conditionally checked (`oidc.go:340`, `:348`). This closes the omit-the-claim
   holes without the key fetch; say in your report that full JWKS verification remains open, since
   the doc comment at `oidc.go:329-334` promises it for M3. Proof: `f01_test.go` — the report says
   every "garbage signature accepted" row flips to rejected. **You own `f01_test.go`** (it was
   split out of `harness_test.go` at `8ae17c2` precisely so you could edit it).
4. **F-05** — give `NewOIDCRP` an `(*OIDCRP, error)` return and propagate `caPool`'s error; have
   `auth.New` (`auth.go:278`) surface it. The doc comment at `oidc.go:117-119` already promises
   this behaviour, so the code is contradicting its own comment — fix the code, not the comment.
   Update every caller. Proof: `f05_f06_test.go`'s two error-case sub-tests flip to asserting the
   error.
5. **F-04** — `io.ReadAll(io.LimitReader(resp.Body, maxUpstreamBytes))` with a documented cap
   (8 MiB), and an entry cap + LRU in `collector/cache.go`'s `put` so cache size is bounded
   independently of query cardinality. Proof: `TestF04_UnboundedUpstreamRead` — add the
   over-the-cap-returns-error assertion and the N+1-keys-evicts-LRU assertion the report names.
6. **F-06** — default to least privilege: `role := RoleReadOnly` at `token.go:147` and
   `local.go:168`, requiring an explicit `admin-role: admin` to mint an admin token. Add the key to
   `10-config.yaml.tmpl:140-141` and `plain-yaml/10-config.yaml:149-150` so the intent is in git,
   and re-render. Proof: `TestF06_APITokenRoleDefaultsToAdmin`'s first sub-test flips from
   `RoleAdmin` to `RoleReadOnly`.
   **Watch the blast radius:** flipping this default can turn `internal/api` tests that mint a
   token without `admin-role` from admin to read-only, which changes their expected statuses.
   Those test files are yours, so fix them — but fix them by setting the role the test intends, not
   by weakening the assertion.
7. **F-07** — make auditing structural: have `Table.Register` (`routes.go:292`) require an `Audit`
   field on every write-method row (or wrap the handler so the router writes the audit row and the
   handler supplies only the event). Add the router-level test the report describes — walk
   `auth.Default()`, one request per write row against a `MemoryAudit`, assert ≥1 event per row.
   The `kube/write.go:258` half is **not yours** (see above) — report it.
8. **F-08** — cap the audit ring (~10 000 events, drop-oldest) in `store/memory.go:232-246`, and
   make `List` build from the page window instead of `make([]logx.AuditEvent, 0, len(a.events))`
   at `:256`. Add the store test the report names.
9. **F-10** — `WriteAuthError` (`response.go:196-200`): pass `err.Error()` only for auth-class
   errors, use a generic `"internal error"` + request id for the 500 branch; stop embedding the
   upstream URL in the client-facing string. Add the test asserting a 500 body's `message` contains
   no `http://`/`https://`.
10. **F-09** — cap the echoed request id (64 chars), reject values failing
    `httpguts.ValidHeaderFieldValue` instead of echoing them, log `request_id` in `withAccessLog`
    (`middleware.go:124-140`) so the header does what its doc says, and collapse the duplicate
    constants (`response.go:41` vs `session.go:20`) into one. Proof: add the ≤64-byte assertion.
11. **F-11** — narrow the Role with `resourceNames` on the `secrets` rule for the auth Secret this
    pod actually reads, or split a second Role for the reveal path. **The cross-namespace question
    is unverified from this box** (the kubectl context here is namespace-scoped to `ade-sandbox`, so
    `kubectl auth can-i` at cluster scope returns `Forbidden`) — make the template change, re-render,
    and say in your report that the `auth can i` verification the report asks for could not be run here.
12. **F-12** — URL-encode or validate `pod.Name` and `Status.PodIP` in `podConnect`
    (`sessions.go:373`, `:378`); make the manager exclusion prefix-aware so `cmux-manager-web-2` is
    excluded too; decide whether `CMUX-x` should be case-folded or deliberately rejected and record
    the decision in `fuzz/runtimeofsegment.tsv`. Proof: `TestF12_RuntimeClassifierCorpus` — each fix
    flips a documented row.

## Definition of done

```sh
cd <your worktree>                      # absolute path, every command
go build ./... && go vet ./... && gofmt -s -l .
golangci-lint run ./...                 # run directly; `make lint-go` can exit 0 on failure
go test ./... -count=1                  # all 12 packages, including pen/.../proofs
bash pen/2026-12-20-cmux-manager-web/proofs/run.sh && echo PROOFS_OK
make cover                              # must stay >= 70%; it was 84.8% at 8ae17c2
make render-check                       # you changed deploy templates; re-render and pass it
make e2e                                # must stay 38 passed
```

Re-capture `proofs/last-run.txt` from the run above (that file is the audit's record of its own
proofs, and it goes stale the moment a proof changes).

Commit on your branch ending `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.

**You may refuse an instruction.** If a prescribed fix is wrong — if F-06's default flip breaks
something the report didn't anticipate, if F-02's path set in `auth.Default()` doesn't actually
contain the paths the SPA links to, if F-01's `RS256`/`ES256` allowlist excludes what freeidp
actually signs with — say so and cite the evidence rather than implementing it. Several findings in
this repo's history came from implementing an instruction that was subtly wrong.
