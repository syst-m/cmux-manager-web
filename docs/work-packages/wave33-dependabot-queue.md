# WP85 — the dependabot Go-deps bump, and the licence audit it cannot ship

**Owner:** deep-coder · **Wave:** 33 · **Base:** `main` @ `1a889f6`
**Worktree:** `/home/cmux/workspace/git/wp85-godeps-licenses` — `cd` to it on **every** command. The
primary checkout at `/home/cmux/workspace/git/cmux-manager-web` is off-limits while you run; it is on
`main` and other work lands there.
**Register:** you may create **F70** for anything you find. Do not edit `docs/FOLLOW-UPS.md` —
orchestrator-owned; put your register text in your report.

## What this is

`syst-m/cmux-manager-web` has two open dependabot PRs. **PR #1** (the actions group, six bumps) was
verified green and merged by the orchestrator at `1a889f6` — that one needed nothing from you. **PR
#2** (`dependabot/go_modules/minor-and-patch-9387ef63bb`, head `de8c4b5`) bumps `k8s.io/api` and
`k8s.io/apimachinery` and `k8s.io/client-go` from `0.37.1` to `0.38.0`, and it is **red on `lint`
while every other job on it is green**:

```
build  SUCCESS   lint  FAILURE   test  SUCCESS
web    SUCCESS   e2e   SUCCESS   manifests  SUCCESS   image  SKIPPED
```

The failure is one line, from `gh run view --job 156750166459 --log`:

```
make: *** [Makefile:211: licenses-check] Error 1
```

`Makefile:211` is `licenses-check:` → `python3 scripts/gen-licenses.py --check`, which regenerates
`docs/licenses/` from the two committed inputs (`go.mod`, `web/package-lock.json`) and fails if the
committed copy differs. PR #2 moves `go.mod` and ships no audit refresh, so the audit is stale and the
job is red. Nothing about the Go code is broken by the bump — `build`, `test` and `e2e` all pass on
exactly that `go.mod`, which is the evidence that the dependency set is safe.

## The part that is not a one-liner

**Dependabot cannot fix this, and neither can a maintainer as the repo is configured.** PR #2 reports
`maintainerCanModify: false`, so nobody but dependabot can add a commit to its branch — and dependabot
only ever edits the manifests it is bumping, never `docs/licenses/`. So the audit is a **committed
generated artefact that a dependency change must ship in the same commit, produced by a script the
author of the dependency change cannot run.** That is a structural statement about every future Go-deps
PR on this repo, not a complaint about this one. (WP84 filed the sibling finding for CI's three red jobs
as F68; this is a different defect in a different mechanism and it is yours to file as **F70** if you
conclude it, in your report — the orchestrator owns the register file.)

So the package has two halves and the second is the deliverable:

1. **Land the bump.** Get `de8c4b5`'s dependency set onto `main` *with* a regenerated audit, and get the
   green-the-gate proof on the merged result.
2. **Say how the next one is supposed to work.** The options are not equivalent; argue one:
   - **Merge PR #2 as-is, red.** `main` is not protected (`gh api …/branches/main/protection` → 404), so
     a red merge is mechanically possible. It puts a stale audit on `main` and moves the failure from
     "the PR is red" to "main is red", which is the trade this repo has already been charged with.
   - **Land the bump ourselves** — fetch the PR's head commit, add the regenerated audit on top, merge
     that into `main`. GitHub closes PR #2 as *merged* when its head commit lands in the base branch by
     any route, so nothing is orphaned. Correct for this PR; does nothing about the next one.
   - **Make the audit self-maintaining** — CI regenerates and commits it back the way `ci.yml:190`
     already commits `web/dist` back. Fixes `main` permanently; still leaves a PR red until its own CI
     has run, because the commit-back happens after the merge.
   - **Stop committing the audit at all** and generate it in CI as a job artefact / release asset —
     which is what `.github/workflows/release.yml` already attaches at release time, so the committed
     copy may be duplicating something that is produced on demand anyway.

   Take a position in your report. You own `docs/licenses/**` and the manifests; you do **not** own
   `Makefile` or `.github/workflows/`, so anything those need gets named by file and line in your
   report, not edited.

## How to land it (the route that closes the PR properly)

Do not hand-copy the diff. Fetch the PR's head as a branch so the merge is *that commit*:

```
git -C /home/cmux/workspace/git/cmux-manager-web fetch origin refs/pull/2/head:wp85-godeps
```

then create your worktree from `wp85-godeps` (`git worktree add
/home/cmux/workspace/git/wp85-godeps-licenses wp85-godeps`) — the brief's base is `main` @ `1a889f6`, and
`de8c4b5` descends from it; if it does not, **say so in your report rather than rebasing**, because a
rebase changes the SHA and the SHA is what makes GitHub close PR #2.

On that branch run `python3 scripts/gen-licenses.py` (no `--check`), commit the `docs/licenses/` output,
and run the gates below. Report the diff of `docs/licenses/` — which rows the bump added or removed — not
just "regenerated".

## What you must not break

- **`go.mod` / `go.sum` must end up byte-identical to `de8c4b5`'s.** You are not allowed to tidy,
  re-resolve, or bump anything else while you are there. Verify with
  `git diff de8c4b5 -- go.mod go.sum` → empty. This is the seam: an agent that "fixes" the manifests
  while landing a dependency PR is how a reviewed bump becomes an unreviewed one.
- **`web/package-lock.json`** — untouched, and it is one of the two audit inputs, so a change there
  would show up in your audit diff and be attributed to you.
- **The rest of `docs/`.** `docs/licenses/` only. `docs/deployment.md` carries embedded manifest copies
  that `scripts/check-doc-copies.py` grades; that is `manifests`' job, not yours, and it is green.
- **Secrets.** Never echo the OIDC client secret or the freeidp password into a log, a commit, or your
  report — name the field and the file, never the value.

## Gates

```
cd /home/cmux/workspace/git/wp85-godeps-licenses && go build ./... && go vet ./...
cd /home/cmux/workspace/git/wp85-godeps-licenses && go test ./... -count=1
cd /home/cmux/workspace/git/wp85-godeps-licenses && make -s lint
cd /home/cmux/workspace/git/wp85-godeps-licenses && make render-check
cd /home/cmux/workspace/git/wp85-godeps-licenses && make e2e E2E_PORT=8197
```

Read the output, not the exit code: `make -s lint` must print `0 issues.` and the e2e run must report its
Playwright summary line (`N passed`), not just exit 0. **A fresh worktree needs the `web/node_modules`
symlink before `make e2e`** — `Makefile:246-251` documents the convention (in a worktree the Makefile
symlinks it to the primary checkout's install and skips `npm ci` under `-L`); do not run `npm ci` and do
not let `web/package-lock.json` change.

Plus the CI-side proof: push the branch and report `gh run list --workflow=ci.yml` for it, per job with
conclusions. The branch's `lint` job going green is the direct proof that the audit was the only failure.

## You own

- `go.mod`
- `go.sum`
- `docs/licenses/**`

## You do not touch

- `Makefile` — `Makefile:209` (`licenses:`) and `:211` (`licenses-check:`) are the mechanism; if the fix
  belongs there, name the lines in your report.
- `.github/workflows/**` — WP86 owns `ci.yml` in this wave; `release.yml` attaches the audit at release
  time and is settled.
- `internal/**`, `web/**`, `e2e/**`, `deploy/**`, `api/**`, and every other path under `docs/**`

If you need one of those edited, name the file and the exact lines in your report instead of editing it.

## Report must contain

1. The SHA on the first line.
2. `git diff de8c4b5 -- go.mod go.sum` → empty, proven.
3. The `docs/licenses/` diff the regeneration produced — which dependencies appeared/disappeared/changed
   licence strings — summarised, with the file count.
4. Your position on the four options for the audit's future, with the argument, and what you filed as
   F70.
5. Gate outputs, read in full — not exit codes alone.
6. `gh run list` for your own branch, per job.
7. Whether GitHub closed PR #2 when the commit landed, and if not, what you did about it.

If an instruction in this package is wrong, say so and explain why rather than implementing it.
