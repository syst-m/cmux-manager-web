# WP31 — record the contract deltas WP27 left unrecorded (`api/openapi.yaml` + `docs/api.md`)

**Owner:** deep-coder (strong) · **Wave:** 11 · **Base:** `main` @ `9718174`

## Why this is a package and not a two-line fix

WP27 remediated F-01 … F-12 in code and explicitly declined to touch the spec, recording the reason
in its brief: *"`api/openapi.yaml` — if F-02's `returnTo` validation or F-09's header cap changes a
documented contract, record it in your report instead of editing the spec. The spec is a seam with
its own checker (`scripts/check-openapi.py`)."* It reported the deltas; nobody has recorded them
since. A spec that documents behaviour the code no longer has is the thing the next agent implements
back in.

Two known deltas, plus the reconciliation work M4 needs anyway.

## You own

- `api/openapi.yaml` — you are this wave's spec owner. `api/embed.go` is yours too if it needs a
  change; nothing else under `api/` exists.
- `docs/api.md` — the prose contract. Keep it consistent with the spec you just edited; the two are
  read together and `docs/api.md` is what the handlers' doc comments cite by section number
  (`api.md §4.3`, `§13.2`, `§12.3` …), so **renumbering a section strands every citation in
  `internal/api`**. Add subsections, do not renumber existing ones.

## You do not touch

Everything. Specifically: `internal/**` (WP28 owns `internal/api`, WP29 owns `internal/kube` +
`go.mod`, WP30 owns `internal/auth`), `web/**` including `web/dist/**`, `e2e/**`, `Makefile`,
`.github/**`, `docs/**` other than `docs/api.md`, `pen/**`, root files, and every file under
`docs/work-packages/`.

## The work

1. **F-02's `returnTo`.** The login redirect declares `parameters: []`, but since WP27's F-02 fix the
   endpoint accepts and validates a `returnTo` query parameter (accept only a path starting with
   exactly one `/`; reject `//x`, `http://`, `https://`, `\`; prefer a match against
   `auth.Default()`'s path set, else fall back to `/`). Read `internal/api/login.go` to get the
   *actual* current behaviour — the report describes the prescribed fix, the code is what shipped —
   and declare the parameter with its validation rules documented.
2. **F-09's request-id cap.** The echoed `X-Request-Id` is now capped at 64 bytes and values failing
   `httpguts.ValidHeaderFieldValue` are rejected rather than echoed. Document the header and the cap
   where the spec documents response headers.
3. **Reconcile declared-vs-actual for the endpoints WP27 changed.** WP27 touched
   `internal/api/{login,middleware,response,response_test,router,sessions,audit}.go`. *(This list
   was wrong when this package was first written and WP31 corrected it: it named
   `internal/api/routes.go`, which does not exist — the file is `router.go` — and named four files
   `01fd25c` never touched (`query.go`, `ws.go`, `leases.go`, `users.go`). WP31 scoped from
   `git show --stat 01fd25c` instead of from this list and reported the discrepancy rather than
   working around it silently.)* Diff what those handlers now return against what the spec declares
   for their paths and record the deltas. Where the code and the spec disagree and you cannot tell which is intended, **list it in
   `FOLLOW-UPS` rather than guessing** — a wrong contract is worse than a flagged gap, and this
   package's whole value is that it is trustworthy.
4. **Do not change response schemas for endpoints WP28 or WP29 are implementing this wave.** They are
   writing those bodies right now in their own worktrees, so their shapes are in flux and your
   snapshot of them will be stale by merge time. Scope this reconciliation to the endpoints that are
   already implemented and stable; list the in-flight ones in `FOLLOW-UPS` for wave 12.

## Definition of done

```sh
cd <your worktree>                      # absolute path, every command
python3 scripts/check-openapi.py        # the spec's own checker — this is the gate that matters
make lint                               # runs check-openapi.py AND gen-licenses.py --check
```

Run `scripts/check-openapi.py` directly and read its output, and run `make lint` rather than
`make lint-go` — `make lint-go` wraps golangci-lint in a nested `$(shell …)` that can exit 0 while
lint failed, and `make lint` is the broader target CI actually uses. Capture the real exit code
(`make lint > /tmp/lint.log 2>&1; echo EXIT=$?`); a pipe's exit code is the pipe's.

You change no Go code, so `go build`/`go test`/`make e2e` cannot regress from your work — but if
`check-openapi.py` fails, fix the spec rather than the checker. The checker is a seam too and it is
not yours.

Commit on your branch ending `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.

**You may refuse an instruction.** If `docs/api.md` and `api/openapi.yaml` contradict each other in a
way that isn't one of the two known deltas, that is a finding, not something to smooth over — report
which document you believe and why.
