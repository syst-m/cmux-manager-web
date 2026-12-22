# WP84 — CI has never been green on `main`: three defects in `.github/workflows/`

**Owner:** deep-coder · **Wave:** 32 · **Base:** `main` @ `7ff3211`
**Worktree:** `/home/cmux/workspace/git/wp84-ci-red-jobs` — `cd` to it on **every** command. The
primary checkout at `/home/cmux/workspace/git/cmux-manager-web` is off-limits while you run; it is
on `main` and other work lands there.
**Register:** you may create **F68** for anything you find. Do not edit `docs/FOLLOW-UPS.md` —
orchestrator-owned; put your register text in your report.

## What this is

The orchestrator measured this on 2026-12-22 rather than reading it off a badge. Every claim below
is reproducible with the command quoted next to it.

`gh run list --workflow=ci.yml --limit 12` → the `e2e` job is `completed/failure` on **all twelve**
recent `main` pushes, without exception. The `web` job fails on the pushes where a second push
landed during the run. `build`, `test`, `lint` and `manifests` pass. So the repo's CI has been red
on `main` for as long as the last twelve commits have existed, while the local gate
(`go test ./...`, `make -s lint`, `make e2e`) is green on the same commits. Three separate causes,
one file each at most, and all of them are in `.github/workflows/`.

### 1. The `web` job's commit-back push races and the job goes red for a reason unrelated to code

`.github/workflows/ci.yml:173-180`:

```yaml
- name: commit the bundle back
  if: github.ref == 'refs/heads/main'
  run: |
    git config user.name  "cmxweb-ci"
    git config user.email "cmxweb-ci@users.noreply.github.com"
    git add web/dist
    git diff --cached --quiet || git commit -m "chore(web): rebuild dist for ${GITHUB_SHA}"
    git push
```

`git push` with no lease and no fetch. The job's own `actions/checkout@v5` has `fetch-depth: 0`, so
its local `main` is the triggering SHA; if anything else pushes to `main` while the job runs —
another merge, or another CI run's own commit-back — the push is rejected non-fast-forward, the
step exits 1, and the job is red. The observed log line is:

```
To https://github.com/syst-m/cmux-manager-web
 ! [rejected]        main -> main (fetch first)
##[error]Process completed with exit code 1.
```

Nothing about the bundle drifted — `make dist-check` passed two steps earlier, which is the step
that grades drift. So the job is reporting a git race as a build failure.

Decide and write down which of these you take, and argue it:

- **Fetch, rebase the one generated commit onto the new `origin/main`, push again, retry a bounded
  number of times.** Correct, and it keeps §5.2's guarantee (the shipped bundle is provably the
  bundle this commit's `web/src` produces) only if you re-run the build after the rebase — rebasing
  `web/dist` onto a tree whose `web/src` moved means the dist you are pushing was built from the
  other tree's sources, not the merged result.
- **`git push --force-with-lease`.** Refuses when `origin/main` moved since the fetch, which is the
  safety you want, but on a *generated* artifact force-pushing over a concurrent commit-back
  discards the other run's output rather than integrating it.
- **Stop committing back at all** and have the `image` job build `web/dist` from source. This is
  the honest fix if the commit-back contract in §5.2 is no longer wanted, and the one you should
  reject or accept explicitly rather than by accident — the comment at `ci.yml:170-172` states the
  reason the commit-back exists.

Whatever you choose, the property to preserve is: **a concurrent push must not turn the job red,
and a genuine bundle drift must still turn it red.** Those two must not collapse into one outcome.

### 2. The `e2e` job requires a secret the repository does not have

`gh secret list` and `gh variable list` on `syst-m/cmux-manager-web` both return **empty** — zero
secrets, zero variables — and `grep -n 'secrets\.' .github/workflows/ci.yml` returns **no matches**:
the workflow injects nothing. But `make e2e` runs the suite with `E2E_AUTH=oidc`, and
`e2e/server.sh` refuses to start without the freeidp client secret file. Observed:

```
[WebServer] e2e/server: FAIL: E2E_AUTH=oidc but E2E_OIDC_CLIENT_SECRET_FILE=/home/runner/.secrets-cmux-manager-web-oidc-client-secret is not readable —
[WebServer] e2e/server: FAIL: the freeidp client secret file must exist and be readable (mode 0600)
Error: Process from config.webServer was not able to start. Exit code: 1
make: *** [Makefile:365: e2e] Error 1
```

So the job has **never** been able to pass on a hosted runner, and the twelve failures above are
not twelve regressions — they are one permanent condition. The Playwright suite is tested locally
and against the deployed app (58 tests pass at `E2E_PORT=8190` on merged `8e6d0ee`) and not in CI.

The constraint that shapes the fix: **you cannot add a GitHub secret.** Writing one needs the user
(`gh secret set`), and the secret's value is the single-read OIDC client secret whose
out-of-cluster copy is `/home/cmux/.secrets-cmux-manager-web-oidc-client-secret` — project rule 6
says a placeholder warning must name the field and the file and never echo a value, so do not put
the value anywhere in the workflow file, in a log, or in your report. Options:

- **Gate the job on the secret's presence** — an `if:` on a step or job that skips the oidc profile
  when the file is absent, and prints what it skipped, so CI says "oidc e2e not run here" instead of
  failing. Honest, and CI goes green.
- **Split the run by auth profile in CI** — the Playwright config is already split by auth profile,
  not engine, so CI can run `--project` for the local-auth profile only and leave `oidc` to the
  local and deployed runs. Costs: CI stops covering the login journey it was written to cover.
- **Add the secret and let the job run it.** The best outcome, and it is the user's action, not
  yours. If you take this you still need the job to work when the secret is absent, because a
  fork without the secret would go red for the same reason.

Say which you take and why, and make the failure mode *loud* rather than silent either way — a job
that skips its only real test and reports success is the failure mode this repo has already been
charged with more than once.

### 3. `release.yml` is active and tag-triggered, and produced no run for five tags

`.github/workflows/release.yml:19-21` is `on: push: tags: ["v*"]`, `gh workflow list` shows it
`active` (id 461241193), and five tags (`v0.1.0`–`v0.1.4`, all annotated, all pushed 2026-12-22)
produced **no run** — `gh run list --workflow=release.yml --limit 5` is empty, checked twice.

Diagnose it; do not guess. Things worth ruling in or out before changing anything: whether the file
parses as a workflow GitHub will accept (`actionlint` is in the repo's own lint path), whether a
`job.`-level `if:` gates every job on something a tag push does not satisfy, whether the file
exists in the tree of the tag that was pushed, and whether the runs appear late. If the answer is
that the workflow needs a change, the change is yours to make; if the answer is that it cannot run
on a hosted runner at all (the file's own header at `:13-15` says "the runner is assumed
cluster-adjacent", and `10.10.111.134:5000` is not reachable from a hosted runner), say so and say
what should happen instead.

Context you should know: the registry is currently down for an unrelated reason — its pod in
`registry-ns` has been stuck in `ContainerCreating` since 2026-12-22T02:58Z with
`resize2fs: Permission denied to resize filesystem` after the PVC was patched 10Gi→120Gi, so
`10.10.111.134:5000` refuses on every port. Do not try to fix that and do not block on it; it is
not this package's problem and it is not in this repo.

## What you must not break

- **`.github/workflows/ci.yml`'s job set and the local gate.** `build`, `test`, `lint`, `manifests`
  pass today; your changes must not turn a passing job red. Run `make -s lint`,
  `make render-check`, `go test ./... -count=1` and `make e2e E2E_PORT=8195` in your worktree and
  read the output, not just the exit code.
- **The `web` job's §5.2 contract** (`ci.yml:170-172`): the image job builds from whatever is
  committed, so the shipped bundle is provably the bundle the commit's `web/src` produces. If your
  fix weakens that, say how much and why.
- **`web/package-lock.json` and `web/node_modules`.** A fresh worktree needs
  `cd web && npm ci --no-audit --no-fund` before `make e2e` will run — the tracked
  `e2e/node_modules` is a symlink to `../web/node_modules`, which is gitignored and therefore
  absent in a new worktree. The lockfile must come out of your run unchanged.
- **Secrets.** Never echo the client secret or the freeidp password into a log, a commit, or your
  report. Name the field and the file, never the value.

## Gates

```
cd /home/cmux/workspace/git/wp84-ci-red-jobs && go build ./... && go vet ./...
cd /home/cmux/workspace/git/wp84-ci-red-jobs && go test ./... -count=1
cd /home/cmux/workspace/git/wp84-ci-red-jobs && make -s lint
cd /home/cmux/workspace/git/wp84-ci-red-jobs && make render-check
cd /home/cmux/workspace/git/wp84-ci-red-jobs && make e2e E2E_PORT=8195
```

Plus the CI-side gate, which is the deliverable: push your branch, and report what
`gh run list --workflow=ci.yml` shows for it — per job, with conclusions. A green `web` and `e2e`
on your own branch is the proof; a green local suite alone is not, because both defects are
invisible locally.

## You own

- `.github/workflows/ci.yml`
- `.github/workflows/release.yml`

## You do not touch

- `Makefile` — if `make e2e`'s `E2E_OIDC_CLIENT_SECRET_FILE` default or the `e2e` target at
  `Makefile:365` must change, name the exact lines in your report instead of editing it.
- `e2e/**`, `web/**`, `internal/**`, `deploy/**`, `docs/**` — put any register text in your report.

If you need one of those edited, name the file and the exact lines in your report instead of
editing it.

## Report must contain

1. The SHA on the first line.
2. Per finding: the fix, the option you rejected and why, and the command that proves it.
3. For the `web` job: how a concurrent push and a genuine drift now produce *different* outcomes.
4. For the `e2e` job: what CI runs now, what it no longer runs, and where that is stated in the
   output — not just in your report.
5. For `release.yml`: the diagnosis, with the evidence, and whether the five existing tags need to
   be re-pushed or the workflow needs a change.
6. Gate outputs, read in full — not exit codes alone.
7. The `gh run list` output for your own branch, per job.
8. Anything you found beyond the three, as an F68 entry in your report.

If an instruction in this package is wrong, say so and explain why rather than implementing it.
