# WP92 — F70's named residue (b): `EXPECTED_OUTPUTS` is load-bearing and has no test of its own

**Owner:** deep-coder · **Wave:** 36 · **Base:** `main` @ `d476720`
**Worktree:** `/home/cmux/workspace/git/wp92-licenses-test-harness` — `cd` to it on **every** command.
The primary checkout at `/home/cmux/workspace/git/cmux-manager-web` is off-limits while you run; it is on
`main` and other work lands there.
**Register:** you **close F70's residue (b)**. F70 itself is already Closed (by WP89, wave 35, merged
`47d4d41`), so you are not filing or closing a number — read F70, take its residue (b) verbatim as your
spec, and put the register text you want recorded in your report. `docs/FOLLOW-UPS.md` and
`CHANGELOG.md` are orchestrator-owned. **Do not create a new F-number.**

## What this is

F70's body names two residues and says of the second, verbatim:

> (b) *`EXPECTED_OUTPUTS` still has no test harness* — WP87's own note, unremedied; the generator half's
> property lives only in WP87's proof and its two mutants.

Read that sentence for what it is. `scripts/gen-licenses.py`'s `EXPECTED_OUTPUTS` is the list that makes a
**missing** licence artefact a failure instead of a silent shrink — the fix for F72's `51 passed` class of
problem on the licence side. WP87 proved it by hand, twice, with two mutants, and then deleted the
proofs. So the property is now guarded by nothing reproducible: the next person to refactor
`gen-licenses.py` can delete `EXPECTED_OUTPUTS`, or make it derived from whatever the scan happened to
find (which is exactly the bug), and no automated test will notice. The same is true of WP87's second fix
— a failed `go-licenses` call must print its fatal line rather than returning a bare `None`.

So this package is **the test suite that replaces the deleted proofs**. Not a refactor of the generator,
not a rewrite of the licence audit: a test file that pins the two properties WP87 established, so that
they survive the next edit to that file.

## What to build

- `scripts/test_gen_licenses.py` — a `unittest` suite (stdlib only; do not add a pytest dependency to a
  repo that has no Python dependency manifest). At minimum it must cover:
  1. **A missing expected output is a failure, not a shrink.** Given a manifest set where one entry's
     artefact is absent, `--check` exits nonzero and *names the missing file*. Assert on the message, not
     just the exit code — "exits 1" is a claim, "names `LICENSE.<dep>`" is a proof.
  2. **The expected set is not derived from the found set.** A test that builds a scan result with fewer
     outputs than `EXPECTED_OUTPUTS` and shows the check still fails. This is the mutation-proof one: if a
     future refactor makes the expected list a function of what was found, this test is what catches it.
  3. **A failed `go-licenses` call surfaces its error line.** Given a call that returns nonzero with a
     fatal message, the script's output contains that message rather than a bare `None`/empty result.
     If this needs the `go-licenses` invocation to be injectable (a function parameter, an env var, a
     module-level seam), make it injectable — that is a legitimate refactor of `gen-licenses.py` and it is
     in your file — but the refactor must not change the generator's output bytes.
  4. **`--check` is byte-stable on an unchanged tree.** Run the generator twice into two temp dirs and
     assert the outputs are identical. (WP90 hit exactly this class on the other generated artefact:
     `e2e/lib/coverage.py` was non-deterministic until a sort was added. A generated file that is graded
     by diff must first be proven deterministic, and nobody has proven it for this one.)
- `Makefile` — a `scripts-test:` target running that suite, added to the `lint:` umbrella and to
  `.PHONY`, the same shape as `coverage-check:` was added in `5f97e3d`. Cite the precedent, don't
  re-litigate fail-vs-warn.

## What you must not break

- **`scripts/gen-licenses.py`'s output.** `docs/licenses/` is a committed generated artefact graded by
  diff (`Makefile:212` `licenses-check:`). If your refactor changes a single byte of its output, every
  downstream `make licenses-check` goes red and CI's commit-back (`ci.yml`, WP89's, merged `47d4d41`) will
  start producing churn commits. **Prove byte-identity**: run the generator on your branch and diff its
  `docs/licenses/` output against `main`'s, and put that diff (empty, or the reason it isn't) in your
  report.
- **`.github/workflows/ci.yml`** — WP89's, merged `47d4d41`. It calls `python3 scripts/gen-licenses.py`
  directly on the main-push path and `make licenses-check` on the PR path. Do not edit it; if your change
  means the workflow should also run your new test, say so in your report and name the step.
- **`e2e/**`** — WP91 owns `e2e/journeys/09-audit.spec.ts` and `e2e/COVERAGE.md` right now. Don't touch
  anything under `e2e/`.
- **`web/**`, `internal/**`, `deploy/**`, `api/**`, `go.mod`, `go.sum`, `web/package-lock.json`** — a
  Python-and-Makefile-only package.
- **`docs/**`, `CHANGELOG.md`** — orchestrator-owned.
- **Secrets.** Nothing here should read one. If a test needs the freeidp password, it doesn't — don't
  plumb it in.

## Gates

```
cd /home/cmux/workspace/git/wp92-licenses-test-harness && go build ./... && go vet ./...
cd /home/cmux/workspace/git/wp92-licenses-test-harness && go test ./... -count=1
cd /home/cmux/workspace/git/wp92-licenses-test-harness && make -s lint
cd /home/cmux/workspace/git/wp92-licenses-test-harness && make render-check
cd /home/cmux/workspace/git/wp92-licenses-test-harness && make scripts-test
cd /home/cmux/workspace/git/wp92-licenses-test-harness && make e2e E2E_PORT=8402
```

Read the output, not the exit code: `make -s lint` must print `0 issues.` **and** the
`coverage-check: e2e/COVERAGE.md is current (N components).` line, and your new `make scripts-test` must
print its unittest summary (`Ran N tests … OK`) — paste it, don't report an exit code. The canonical
Playwright count on `d476720` is **61 passed** (56 `[chromium]` + 5 `[chromium-oidc]`); with the OIDC
secret absent, `5 skipped / 56 passed`. Redirect the e2e output to a file and grep the summary line.
**Do not run `npm ci`** in a worktree (`Makefile:246-251`) and don't let `web/package-lock.json` change.

**Port 8402 is yours** — wave 36's other package (WP91) runs on 8401.

Then mutate your own work before reporting, and name a mutation the orchestrator will not simply repeat.
The obvious one is emptying `EXPECTED_OUTPUTS` — don't do that one. Instead: make the expected set a
function of the found set (the exact regression the test exists to catch), or make the missing-file branch
`print` and `return 0` instead of exiting nonzero, or make the generator's output ordering depend on
`os.listdir` without a sort. Confirm it applied (grep for the mutated text) before reporting the result,
and restore it after.

## You own

- `scripts/test_gen_licenses.py` (new)
- `scripts/gen-licenses.py` (only for the injectability refactor above, output-byte-identical)
- `Makefile` (the `scripts-test:` target, the `lint:` umbrella line, the `.PHONY` line)

## You do not touch

- `.github/workflows/**`, `docs/**`, `CHANGELOG.md`, `e2e/**`, `web/**`, `internal/**`, `deploy/**`,
  `api/**`, `go.mod`, `go.sum`, `web/package-lock.json`

If you need one of those edited, name the file and the exact lines in your report instead of editing it.

## Report must contain

1. The SHA on the first line.
2. The test file, and for each of the four required cases: what it asserts and the failure message it
   produces when the property is broken (not just that it passes).
3. The `gen-licenses.py` diff — and the proof its `docs/licenses/` output is byte-identical to `main`'s.
4. The `Makefile` diff.
5. All gate outputs, read in full — not exit codes alone.
6. The mutation you applied, proof it applied, which tests died, and their messages.
7. The register text you want recorded against F70's residue (b).

If an instruction in this package is wrong, say so and explain why rather than implementing it.
