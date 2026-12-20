# WP32 — the Secrets informer is the thing RBAC now denies, and it is dead code

**Wave:** 12 (runs in parallel with WP28 — the file sets are disjoint, see *You do not touch*).
**Base:** `f69a817`.
**Branch:** `wp32-secrets-informer`.
**Owner:** one deep-coder. **Size:** ~1h. **Risk:** low — this package deletes code.

## The finding, and how it was found

The v0.1.1 deploy to `ade-sandbox` (image
`sha256:83a989d1ff2aa5b8f1ec38ca945422688fdbf65365dad455bb874bd7c2265095`, built from `f2a387f`)
produced a pod that never became ready. `make deploy` applied all 12 resources; the new
ReplicaSet's pod is `Running 0/1` with a restart and `Container cmxweb failed startup probe`. Its
log is unambiguous:

```
E1220 14:48:34.732127 1 reflector.go:227] "Failed to watch" err="failed to list *v1.Secret:
  secrets is forbidden: User \"system:serviceaccount:ade-sandbox:cmux-manager-web\"
  cannot list resource \"secrets\" in API group \"\" in the namespace \"ade-sandbox\""
…
cmxweb: kube: informer secrets did not sync: failed to sync all caches: *v1.Secret:
  terminated signal received
```

`Start()` waits for **every** informer to sync (`internal/kube/client.go:329`, and `AllSynced` is
documented as "503 until every informer reports HasSynced()", not "until the first one does"), so
one denied informer kills the process. The old v0.1.0 pod is still `1/1 Running` — its informer
synced under the *old* Role and an established watch is never re-authorised — which is why the
site is up and why this is the first deploy since WP27 to fail.

**The Role is right and the informer is wrong.** The live Role (and
`deploy/templates/00-rbac.yaml.tmpl:105-112`) grants Secrets through two `resourceNames`-scoped
rules:

```yaml
- {apiGroups: [""], resources: [secrets], resourceNames: [cmux-manager-web-auth],                verbs: [get, list, watch]}
- {apiGroups: [""], resources: [secrets], resourceNames: [cmux-ssh-key, cmux-ssh-host-key],      verbs: [get, list, watch, patch, update]}
```

A collection LIST carries an empty resource name, and a rule that names `resourceNames` only
matches a request whose name is in that list — so `list` on the collection is denied no matter how
many verbs those rules carry. The `list`/`watch` verbs on a name-scoped rule are decoration: they
authorise nothing. The template's own comment at `:86-88` states the false premise outright —
*"the read verbs stay because the manager's Secrets informer (internal/kube/cache.go) fills its
cache with a list/watch and **both shapes answer it under their name restriction**"* — and that is
the sentence this package deletes. They do not.

WP27's F-11 remediation therefore shipped a Role that the binary it ships beside cannot use, and
nothing caught it because no test deploys, and the e2e fake-kube-api is not RBAC-gated.

## The decision, and what was rejected

**Drop Secrets from the informer set. `GetSecret` becomes a live, by-name clientset GET.**

Why this and not the alternatives:

- **`ListSecrets()` has zero callers.** `grep -rn "ListSecrets()" --include=*.go` outside
  `internal/kube/cache.go` and its own test returns nothing. The informer exists to populate a
  cache that nothing reads. The two real consumers are both by-name:
  `cmd/cmxweb/main.go:261` (reads the local-auth secret at startup) and
  `internal/api/sessions.go:498` (the audited `:reveal` handler). Both call `GetSecret(name)`,
  which is exactly what the Role grants.
- **Widening the Role instead** — adding an unscoped `secrets: [list, watch]` — is the one-line
  fix, and it re-opens the exact finding F-11 closed. A namespace-wide `list` on Secrets hands the
  pod's token the raw values of every Secret in `ade-sandbox`: the dev pods' `anthropic_api_key`,
  GitLab tokens, kubeconfigs. F-11's remediation text is *"a container compromise harvests three
  Secrets instead of every Secret in the namespace."* Reverting a pen-test finding to satisfy a
  startup probe is the wrong trade, and it would need its own decision-log entry to undo it.
- **A field-selector informer** (`NewFilteredSharedInformerFactory` with
  `fieldSelector=metadata.name=…`) does not help: RBAC inspects the request's resource name, not
  its selectors, so a filtered LIST still has an empty name and is still denied. It also can't
  express three names in one informer.
- **The cost model agrees.** `internal/kube/informers.go:39-42` argues that adding an informer is
  "one more LIST, one more WATCH, one more copy of every object in memory". Removing one that
  serves no reader is the cheapest kind of fix.

## You own

- `internal/kube/informers.go` — `Informers` construction, `validateInformers`, `informerSet`,
  and the "seven"/"the set is closed" comment block at `:37-43`.
- `internal/kube/client.go` — the `Informers` struct (`:141-149`), `Synced()` (`:157-166`),
  `AllSynced`'s doc, and every "seven informers" claim in this file (`:138`, `:152-153`, `:186`,
  `:209`, `:300`).
- `internal/kube/cache.go` — delete `ListSecrets()` (`:77-85`) and `secrets()` (`:159-161`);
  rewrite `GetSecret` (`:87-90`) to go through the clientset.
- `internal/kube/cache_test.go` — the `ListSecrets` case at `:86` and whatever the table around it
  asserts.
- `deploy/templates/00-rbac.yaml.tmpl` — the comment at `:84-90` (the false premise) and the two
  Secrets rules at `:105-112`.
- `docs/data-flow.md` — §2's informer-set contract, and §3's "Secrets informer" source row.
- `deploy/plain-yaml/00-rbac.yaml` — regenerate from the template; do not hand-edit it apart from
  what the generator produces.

## You do not touch

- **Anything under `internal/api/`** — WP28 owns all of it this wave except `ws.go`. The
  `internal/api/sessions.go:498` call site needs no change: keep `GetSecret`'s signature
  `(name string) (*corev1.Secret, error)` byte-for-byte so that file compiles untouched.
- `internal/api/middleware.go` — the `Unwrap()` fix is a separate wave-12 item (see README
  decision log) and it is WP28's file.
- `docs/work-packages/README.md` and `merged-branches.md` — the orchestrator's, and WP28's merge
  will edit them concurrently.
- `Makefile`, `scripts/` — the release commit owns them.
- `e2e/fake-kube-api.mjs` — it already answers
  `GET /api/v1/namespaces/<ns>/<resource>/<name>` (its header documents it), so a live `Get`
  against the fake works without an edit. If you find that it does not, say so in your report
  rather than editing it.

## Tasks

1. Remove `Secrets` from `Informers`, `validateInformers`, `informerSet`, and `Synced()`. The
   informer set becomes six. Update every "seven" in the files you own to six, and rewrite the
   `Informers` doc so it says *why* Secrets left the set rather than silently dropping the word —
   the next reader needs the reason, not just the count.
2. Rewrite `GetSecret` as a live call:
   `c.clientset.CoreV1().Secrets(c.cfg.Namespace).Get(ctx, name, metav1.GetOptions{})`. Use a
   context with a timeout consistent with whatever the other clientset read in this package uses
   (check `write.go`); do not invent a new timeout convention. Keep the return type — the caller at
   `internal/api/sessions.go:498` must not change.
3. Delete `ListSecrets()` and `secrets()`, and move the doc comment that explains the redaction
   rule (`data-flow.md` §2's "raw bytes never enter the response struct") onto `GetSecret`, where
   it still applies.
4. Add a test that **fails if `GetSecret` reads from a cache instead of the API**: build a Client
   with a fake clientset containing a Secret, then delete the object from the tracker *after* the
   client is constructed and assert `GetSecret` still returns it — or the inverse. A test that only
   asserts "the fake has a secret and GetSecret returns it" proves nothing, because a fake clientset
   answers `Get` the same way whether or not an informer exists.
5. Fix the RBAC template comment. The two rules keep their verbs as-is (the `list`/`watch` verbs
   are harmless and costless even though they authorise nothing) — the comment must say so instead
   of claiming they serve the informer.
6. Regenerate `deploy/plain-yaml/00-rbac.yaml` from the template via the repo's own generator
   (`make kustomize` validates the render; check how the plain-yaml files are produced before
   hand-editing).

## Gates

`go build ./...`, `go vet ./...`, `go test ./internal/kube/... -count=1`, `go test ./... -count=1`,
`make cover`, `make lint` (the full target, not `lint-go`), `make kustomize`. Report each with its
exit code captured separately — `cmd; echo EXIT=$?` on a piped command reports the pipe's status,
which is how a failing `make lint-go` was read as green once already.

## Hands forward

- `kube.Informers` has six fields; `Synced()` returns six keys; `cmxweb_cache_objects` (whose label
  is `resource`, per `docs/observability.md:72`) loses the `resource="secrets"` series. Checked:
  `deploy/grafana/cmux-manager-sessions.json` does not query that metric at all (zero occurrences of
  `cmxweb_cache_objects`), and observability.md §1.2's row describes the metric generically rather
  than enumerating resources, so neither needs an edit. The consumers are the metric itself and
  `/readyz`'s body — both come from `Synced()`, which you are changing.
- `kube.Client.GetSecret` is now a network call, not a cache read. `internal/api/sessions.go:498`
  is the only read-path caller and it already handles the error; the reveal endpoint's latency
  changes from a map lookup to an API round-trip on an admin-only, audited route.
- The deploy is blocked on this merge: v0.1.1's pod cannot become ready, so the Deployment is one
  pod-death away from having no ready endpoint.

## If an instruction here is wrong

Say so and explain why rather than implementing it. In particular: if you find a caller of
`ListSecrets()` that this package's grep missed, or if `internal/api` turns out to need a Secrets
*list* for a route WP28 is building right now, stop and report it — that would change the decision
from "drop the informer" to "the Role needs an unscoped list", which is a different package.
