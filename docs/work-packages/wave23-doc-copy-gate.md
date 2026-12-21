# WP68 — F32: there is a gate for templates→manifests and none for templates→docs, and the doc has already drifted

**Owner:** deep-coder · **Wave:** 23 · **Base:** `main` @ `2c45525`

## What this is

One finding, and it is a **gate** finding: the repo has a check that catches one half of a
three-file relationship and no check for the other half, and the unchecked half has drifted.

### F32 — `make render-check` grades templates→manifests; nothing grades templates→docs

The repo has two related checks and they cover different halves of the same triangle:

- **`make render-check`** (`Makefile:400`) — renders `deploy/templates/*.tmpl` through
  `scripts/render-manifests.py` and diffs the result against the committed `deploy/plain-yaml/*.yaml`.
  It grades `git status` as well as the diff, so an uncommitted render is reported as stale.
- **`make lint`** — `fmt vet lint-go openapi-check sha-check licenses-check`. **`openapi-check`
  validates `api/openapi.yaml`'s structure; it says nothing about `docs/deployment.md`.**

So `deploy/templates/10-config.yaml.tmpl` → `deploy/plain-yaml/10-config.yaml` is guarded, and
`deploy/**` → `docs/deployment.md` is not. And it has drifted, verifiably, at this commit:

```
deploy/templates/10-config.yaml.tmpl:68   redirect_base: https://10.10.111.144
deploy/plain-yaml/10-config.yaml:68       redirect_base: https://10.10.111.144
docs/deployment.md:562                    redirect_base: https://cmux-manager-web.ade-sandbox.svc
```

The doc still shows the value the orchestrator ruled *against* when the freeidp peer's client row was
being settled — the in-cluster Service DNS name — while both the template and the rendered manifest
carry the MetalLB address the app is actually served on. `docs/deployment.md:719` was already an
off-by-one in the same file, so this is the second doc defect in `deployment.md` and the first one's
fix did not add a gate either.

**The decision the brief makes for you, rather than leaving open.** F32's own text says the gate must
either *expand YAML anchors and tolerate comment drift* **or** the doc blocks must *first be rewritten
as true copies*. Those are not both available in one wave — anchor expansion is a real piece of YAML
work and `deployment.md`'s blocks are hand-annotated, so a strict comparison fails on every comment
before it reaches a single drifted value. **Chosen scope: the tolerant gate, and the drift class it is
allowed to ignore is comments and whitespace only.** Concretely:

- Parse the fenced YAML blocks in `docs/deployment.md` and compare them, as parsed YAML, against the
  corresponding rendered manifest — so indentation, key order, quoting style, and comments are not
  drift, and any *value* difference is.
- **A doc block is only checkable if it can be attributed to a manifest.** Decide and document the
  attribution rule in the script — the file's own heading text naming the manifest, or a
  `<!-- cmxweb:source deploy/plain-yaml/10-config.yaml -->` marker above each block, or the block's
  `metadata.name` matching the manifest's. Pick one, write it down in the script's docstring, and say
  in the report why. The marker costs a doc edit and is unambiguous; the heading rule needs no doc edit
  and is a guess about prose. **Recommendation: the `metadata.name`/document-content rule** — it needs
  no new syntax in the doc and it degrades honestly (a block with no `metadata.name` is reported as
  unattributable rather than silently skipped).
- **Unattributable blocks are reported, not skipped.** A gate that silently ignores half the doc blocks
  is the failure mode this whole finding is about.
- **Anchor expansion is out of scope, and say so in the report.** If `deployment.md` uses YAML anchors
  in a checked block, the script should report the block as unexpandable rather than pretend. Do not
  build an anchor resolver in the same package that discovers it's needed.

**Fix the drift itself first, in the same branch.** `docs/deployment.md:562` must become
`https://10.10.111.144` before the gate exists, or the gate ships red. That is a one-line doc fix and
it is yours — see the ownership section.

## You own

- `scripts/check-doc-copies.py` — the new gate
- `Makefile` — a `doc-copies-check` target, and its addition to `lint`'s prerequisite list
- `docs/deployment.md` — the `:562` fix, and any doc-block attribution markers your rule needs
- `docs/FOLLOW-UPS.md` — co-owner, see the allocation below. **You may close F32** and you may create
  **F43, F44, F45**.

## You do not touch

- **`deploy/**`** — you *read* `deploy/plain-yaml/*.yaml` and `deploy/templates/*.tmpl`; you do not
  edit them. WP64 owned them last wave and nobody owns them this wave. If a manifest must change for
  your gate to pass, that is a finding to report, not an edit to make.
- **`api/openapi.yaml`, `docs/api.md`** — WP65 owns both this wave.
- **`internal/**`, `cmd/**`** — WP66 owns `internal/api/ws.go`, WP67 owns `internal/kube/`.
- **`web/src/**`, `web/dist/**`, `e2e/**`** — no package owns `web/src` this wave.
- **`scripts/check-openapi.py`, `scripts/gen-licenses.py`, `scripts/render-manifests.py`** — you may
  read them for the house style of a checking script (exit codes, output shape, how `render-check`
  phrases a stale artefact) but do not edit them.

## Rules that bind this package

- **`make lint` green, real exit code — and your new target is now part of it.** Adding
  `doc-copies-check` to `lint` means every future `make lint` runs your script, so a script that
  crashes on a malformed block fails the whole gate. Handle a YAML parse error as a reported failure
  naming the file and the block, not as a traceback.
- **`make render-check` green, real exit code.** You are editing the Makefile; prove you did not
  disturb the target that already exists. It grades `git status`, so if your change alters render
  output, commit it.
- **`go test ./... -count=1` green, real exit code.**
- **No `make e2e`, no `make web`, no `make dist-check`, no `npm ci`.** Nothing here changes the bundle.
  `npm ci` in a worktree has previously wiped the main checkout's `node_modules` through the tracked
  symlink.
- **The gate must be demonstrated against a real injected drift, not only against a clean tree.**
  Temporarily change one value in one checked doc block, run the script, and show it fails naming that
  file, that block, and both values. Then restore and show it passes. **Grep to confirm the injected
  drift was actually applied before you read the result** — a failed edit that leaves the file untouched
  produces a false pass, which is the exact failure this skill has been bitten by twice.
- **Also demonstrate the attribution rule's honest failure**: take one block that *should* be checkable
  and make it unattributable (rename its `metadata.name`), and show the script reports it rather than
  skipping it.
- **If a premise here is wrong, say so rather than implementing it.** Every location above was opened
  against `2c45525`. In particular: if `docs/deployment.md:562` is not the line, or the value there is
  not what's quoted, that is the finding to report — the drift claim is the whole basis of the package.

## Definition of done

`docs/deployment.md:562` carries `https://10.10.111.144` matching the template and the manifest;
`scripts/check-doc-copies.py` exists, its attribution rule is written down in its docstring and argued
in the report, and it compares parsed YAML so comments/whitespace/key-order are not drift; a
`doc-copies-check` Makefile target exists and is wired into `lint`; the gate is demonstrated green on
the clean tree, red on an injected one-value drift (grep-confirmed) naming file, block, and both
values, and red on an unattributable block rather than skipping it; `make lint`, `make render-check`
and `go test ./...` all at exit 0 with real exit codes; F32 closure wording in the report, including
the anchor-expansion deferral stated as a deferral.
