# WP74 — F37: the drift report's secret fingerprint has no cache, and the cache the register names does not exist

**Owner:** deep-coder · **Wave:** 26 · **Base:** `main` @ `<set at dispatch>`
**Register:** closes **F37**. You may also create **F55** for anything you find.

## What this is

F37's own text offers two futures: *"A future fix would fingerprint secrets once per resync or cache
the fingerprint behind the drift report."* **The first of those two is not available, and the brief's
main job is to say so before you spend an hour designing toward it.**

`internal/kube/cache.go:85-90` states why in its own docblock:

> `GetSecret` reads one secret by name straight from the API. It is the one read in this file that is
> not a cache read, and the only Secret accessor there is: **ListSecrets went with it when Secrets left
> the informer set (WP32).** … it was a lister read until then, and **that informer was the one the Role
> denies.** The two resourceNames rules in `deploy/templates/00-rbac.yaml.tmpl` authorise a GET of one
> of the three named Secrets; a LIST of the collection carries an empty resource name, which a rule
> that names resourceNames never matches. So the Secrets informer LISTed Forbidden on every start,
> `Start()` never returned, and the pod sat at `/readyz` 503.

`deploy/templates/00-rbac.yaml.tmpl:84-90` repeats it from the RBAC side: the `list`/`watch` verbs on
those rules *"authorise nothing and are harmless decoration: a request that carries a name matches the
rule, but a collection LIST carries an empty resource name and matches none of them."*

So there is **no secrets resync to fingerprint against**. Re-adding a Secrets informer means granting a
namespace-wide LIST of every Secret in `ade-sandbox`, which is exactly the regression `00-rbac.yaml.tmpl:84-86`
calls **F-11**: *"the old shape listed `secrets` inside the namespace-wide read rule AND granted it
get/list/watch/patch/update unscoped — every Secret in ade-sandbox, readable raw by the projected
token"*, fixed by scoping so *"a container compromise harvests three Secrets instead of every Secret
in the namespace."* **Do not solve F37 by reopening F-11.** The brief's position: the informer option is
foreclosed, and the implementable half of the register's sentence is *cache the fingerprint behind the
drift report*. Argue that rather than inherit it — if you can name a way to get a secrets watch that
does not need a namespace-wide LIST (a field-selector-scoped informer, a second ServiceAccount with a
narrower role, a watch on the three names via individual informers), say so and cost it, because it is
the better fix if it exists.

What is left is the second option, and it has its own design question the brief will not answer for you:

1. **Cache the fingerprint, keyed by secret name, in `internal/api`.** `secretRef`
   (`internal/api/sessions.go:1173`) becomes the single memoising reader; `comparePodToTemplate:2086`
   and the REST routes all read through it. Cost: a TTL policy in the API layer for a value the kube
   layer owns, and the question of what invalidates it.
2. **Cache the whole `driftReport`, keyed by pod name.** `driftReport` (`sessions.go:290`) memoises its
   own result for a short TTL, so the WS projection and the REST route share one computation per pod per
   TTL instead of one per pod per poll per connection. Cost: it caches the *whole* report, so a drift
   change is visible up to a TTL late on both surfaces — and `comparePodToTemplate` reads pod and
   StatefulSet from the informer, which *do* invalidate promptly, so caching their comparison is the
   coarser of the two choices.
3. **Cache in `internal/kube`, not `internal/api`.** A by-name secret cache with a TTL beside
   `GetSecret` itself, so every caller in the repo benefits — `cmd/cmxweb/main.go`'s startup read, the
   audited `:reveal` handler, and the four other `GetSecret` call sites at `sessions.go:2293`, `:2298`,
   `:2454`, `:2463` — not just the drift path. Cost: `cache.go:99-104` documents that the caller
   reduces the object to a fingerprint and a byte length and that *"a handler that serialises a
   corev1.Secret has leaked every value in it"* — a cache holding `*corev1.Secret` now **retains raw
   secret bytes in process memory**, which the file's whole §12.3 argument is about. Caching the
   *fingerprint* there rather than the object is the version worth arguing for.

The brief recommends **3, caching the fingerprint and not the object** — it fixes the cost at the layer
that owns the read, it serves the four call sites that are not the drift path as well as the one F37
names, and it avoids the §12.3 retention question entirely. It also forces the honest answer to *what
invalidates a fingerprint*: a secret's `resourceVersion` changes on every write, and a by-name GET
returns it, so a cache keyed on `(name → {fingerprint, resourceVersion})` cannot detect a change without
doing the read it is avoiding. Say what your TTL is and what staleness you accept, in the docblock, not
only in the code.

## The two things the cache must not break

- **§12.3's redaction rule.** `secretRef` returns `dto.SecretRef` — name, fingerprint, byte length, and
  since WP65 the `addedAt`/`addedBy` pair from the annotations (`sessions.go:1394-1400`). A cache that
  stores the DTO is fine; a cache that stores the `*corev1.Secret` holds raw key material. If you cache
  the DTO, say which fields you cache and confirm none of them is a value.
- **The `:reveal` handler's audit semantics.** `sessions.go:2293`/`:2298` read the Secret to serve the
  audited reveal. A reveal that answers from a cache is answering from a value read at an earlier time —
  which is either fine (the fingerprint is what is audited, not the bytes) or a real change (the reveal
  promises the *current* key). Read that handler and say which, rather than letting a cache change an
  audited contract by accident.

## You own

- `internal/api/sessions.go` — `secretRef`, `comparePodToTemplate`, `driftReport` and the four other
  `GetSecret` call sites, and nothing else in the file
- `internal/api/ws.go` — only the `wsLiveResources` `drift` entry's docblock at `:1054-1056`, which
  states the cost F37 is about and must be updated to state what it costs *after* the fix
- `internal/kube/cache.go` — if you take option 3: the fingerprint cache beside `GetSecret`, nothing else
- `internal/api/*_test.go`, `internal/kube/*_test.go` — tests for what you add
- **`docs/FOLLOW-UPS.md` is the orchestrator's this wave.** Put your F37 closure wording in your report.

## You do not touch

- **`deploy/**`** — you read `00-rbac.yaml.tmpl` to establish the RBAC constraint; you do not edit it.
  If closing F37 needs an RBAC change, that is a finding to report, not an edit to make.
- **`docs/deployment.md`, `docs/api.md`, `api/openapi.yaml`, `Makefile`, `web/**`, `e2e/**`,
  `cmd/**`** — not yours. If the fingerprint cache changes a documented response shape, report it.
- **`internal/auth/**`** — not yours this wave.

## Rules that bind this package

- **The Go gate, real exit codes**: `go build ./...`, `go vet ./...`, `go test ./... -count=1`,
  `make -s lint`.
- **`make e2e`, and you are allocated `E2E_PORT=8192`** (which also claims 8193 — `Makefile:311`
  derives the off-profile server's port as `E2E_PORT + 1`). Probe both with
  `curl -s -o /dev/null --max-time 1 http://127.0.0.1:<port>/`; a non-zero exit means free (exit 7).
  **Baseline is 53 tests across 15 legs.** Run it **twice** and report both counts.
- **No `make web`, no `make dist-check`, no `npm ci`.** Nothing here changes the bundle. In a fresh
  worktree `web/node_modules` does not exist (it is gitignored) while `e2e/node_modules` is a tracked
  symlink pointing at it, so `npx playwright` will fail; fix it with
  `ln -s /home/cmux/workspace/git/cmux-manager-web/web/node_modules <worktree>/web/node_modules` and
  **never run `npm ci` in a worktree.**
- **Mutation-test your own work, and make your mutation different from the package's own.** The
  load-bearing property is *the cache is consulted and the API read is skipped on a hit*. The strongest
  mutation is to make the cache read always miss (return `ok = false` unconditionally) and confirm the
  test that counts `GetSecret` calls dies naming the count — a cache whose hit path no test observes is
  decoration. Second mutation, for the correctness half: cache the fingerprint but serve it for the
  **wrong name** (key the map on a constant) and confirm the drift/secret-ref tests die naming the
  mismatched secret. **Grep to confirm each mutation applied before you read the result.**
- **Prove the cost claim, don't restate it.** Add a test that counts `GetSecret` calls across one drift
  report for a pod with N secret references, run it before and after your change, and put both numbers
  in the report. F37's whole claim is a count; a fix with no count on it is a fix nobody can re-check.
- **If a premise here is wrong, say so rather than implementing it.** Every location above was opened
  against the base commit by the orchestrator — including the RBAC quote, which is the finding that
  forecloses the register's first option. If `cache.go:85` does not read as quoted, or the RBAC rules
  are not the two at `:122` and `:126`, that is the thing to report.

## Definition of done

One of the three cache designs implemented and *argued* (with the rejected two named and the rejected
register option — the secrets informer — named and explained as RBAC-foreclosed); `internal/api/sessions.go`'s
secret reads go through it; `ws.go:1054-1056`'s cost statement rewritten to describe the post-fix cost
rather than the pre-fix one; a test that counts `GetSecret` calls, with the before/after numbers in the
report; the §12.3 retention question answered explicitly (what is stored, and that no raw value is
stored); the `:reveal` audit semantics read and ruled on; `go build`, `go vet`, `go test ./... -count=1`,
`make -s lint` at real exit 0; `make e2e E2E_PORT=8192` green twice with counts against the 53 baseline;
two mutations each grep-confirmed applied and each failing with a message naming the defect; F37 closure
wording in the report including the rejected design options.
