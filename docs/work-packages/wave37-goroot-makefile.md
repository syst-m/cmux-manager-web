# WP93 — make the Makefile immune to a stale host `GOROOT` (F66's class, named twice, owned by nobody)

**Wave 37.** Base: `6ee75a0`. Owner: **`Makefile` only.** e2e port: n/a (no `web/src` change, so no
bundle and no Playwright run — see *Verification*).

## The defect

This shell's profile exports `GOROOT=/opt/go`, which points at go1.26.8 while the repo's
`GOTOOLCHAIN=auto` re-execs a pinned go1.27 toolchain. The two disagree, and every recipe that runs
`go` inherits the wrong value through make's environment. The symptom is not a build failure — it is
a *silent downgrade of a check*: `python3 scripts/gen-licenses.py --check` prints
`ok: docs/licenses matches the manifests (2 files)` where the same command with the variable removed
prints `(3 files)`, because `go-licenses` fails, its CSV is dropped, and the pre-WP87 generator
graded a shrunk denominator. WP87 made that loud (`EXPECTED_OUTPUTS`), so today the same mismatch is
a hard **FAIL** on a machine that is otherwise fine — which is the correct outcome for a broken host
and the wrong outcome for a working one.

This is recorded as **F66's class** and it has now been named independently by three packages:
WP87 (whose merge carries the `env -u GOROOT` footnote), WP91, and WP92 — the last of which wrote,
correctly, that the one-line fix was outside its ownership at the time. It is now inside it: WP92 is
merged, its branch is deleted, and `Makefile` has no in-flight owner.

## What to change

Every recipe whose body runs `go`, directly or through a script that shells out to it. From
`Makefile` at `6ee75a0` those are:

| Recipe | Line | How it reaches `go` |
|---|---|---|
| `build:` | 120 | `CGO_ENABLED=0 go build …` |
| `vet:` | 161 | `go vet ./...` |
| `test:` | 179 | `go test ./... -count=1` |
| `cover:` | 185 | `go test ./internal/... …` |
| `tidy-check:` | 192 | `go mod tidy` |
| `licenses:` | 209 | `python3 scripts/gen-licenses.py` → `shutil.which("go-licenses")` → execs `go` |
| `licenses-check:` | 213 | same, via `--check` |
| `scripts-test:` | 232 | `python3 scripts/test_gen_licenses.py` → runs the generator as a subprocess |

Two shapes, and the brief's position is that the first is right — argue it or replace it, don't
implement the second without saying why the first failed:

1. **`unexport GOROOT`**, once, near the top of the file. GNU make's `unexport` applies to variables
   that arrived from the *environment*, not only ones the makefile sets, so one line stops every
   recipe above from inheriting it — including the two Python recipes, which inherit it and then pass
   it down to `go-licenses` and `go` in their own subprocess environments.
2. **`env -u GOROOT` prefixed on all eight recipe lines.** Works, but eight places to maintain and
   eight places for the next recipe to forget.

Prefer 1 unless it demonstrably fails. `go` derives its own `GOROOT` from the location of the binary,
so removing the inherited value does not leave the toolchain homeless; and CI sets no `GOROOT` at all,
which makes the change a no-op there — that is what makes it safe to land rather than a host-specific
hack that CI cannot see.

## Constraints

- **`Makefile` only.** Do not touch `scripts/gen-licenses.py` — WP92 just landed its
  `CMX_GO_LICENSES` seam and the file is byte-graded downstream through `docs/licenses/`.
- Do not change any recipe's *behaviour* beyond the environment it runs in. No new gates, no
  reordering of `lint:`'s prerequisites, no reformatting of untouched targets.
- The `##` doc-comment above each target is the convention `5f97e3d` set and `make help` renders; if
  a touched target's comment becomes inaccurate, fix the comment in the same commit.

## Verification (the acceptance test, and it is the whole point)

The bug is invisible to anyone who already runs `env -u GOROOT make -s lint`, which is what every
package since WP87 has been doing. So the gate must be run **without** the prefix:

1. `make -s lint` in a plain shell — this session's shell has `GOROOT=/opt/go` exported, so a bare
   `make -s lint` is the failing case today. Record its exit code and the tail.
2. Confirm the same command's exit code and output are **unchanged** between base `6ee75a0` and the
   branch, in a shell where `GOROOT` is *not* set (`env -u GOROOT make -s lint`) — the change must not
   alter the healthy path, and the way to prove that is to run the healthy path both ways.
3. `make render-check` — must stay green and must not dirty the tree.
4. `make scripts-test` — must stay green.
5. `web/dist` is untouched (no `web/src` change), and `docs/licenses/` must not move: check
   `git status --porcelain -- docs/licenses` is empty after a write-mode `make licenses` on the branch.

If step 1 still fails on the branch, the fix is incomplete and the report must say which recipe still
inherits a bad `GOROOT` — that is a real result, not a failure to report.

## Report

First line: the SHA the merge will use. Then the diff stat, the two `make -s lint` invocations (bare
and `env -u GOROOT`) with their exit codes on both base and branch, and which of the two shapes was
taken and why.
