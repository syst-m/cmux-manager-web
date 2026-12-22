# WP86 — `image` is now the only red job on `main`, and its push has never worked

**Owner:** deep-coder · **Wave:** 33 · **Base:** `main` @ `1a889f6`
**Worktree:** `/home/cmux/workspace/git/wp86-image-job-push` — `cd` to it on **every** command. The
primary checkout at `/home/cmux/workspace/git/cmux-manager-web` is off-limits while you run; it is on
`main` and other work lands there.
**Register:** you may create **F69** for this. Do not edit `docs/FOLLOW-UPS.md` — orchestrator-owned;
put your register text in your report. F68 (WP84, merged `b0496f1`) named this finding as its own
named residue — *"register a cluster-adjacent self-hosted runner and repoint both `runs-on` lines"* —
and left it unfixed because it looked like infrastructure. It is not only infrastructure; read the
four options below before assuming the runner is the answer.

## What this is

WP84 made `web` and `e2e` green on `main` for the first time (verified on run `50988981523`, the run for
the merge commit `b0496f1`: `build`, `lint`, `test`, `web`, `manifests`, `e2e` all `success`). That
unblocked the seventh job, which had been **`skipped`** on every main push before it because it
`needs:` the two red jobs — and the first time it actually ran, it failed:

```
image  main — build and push
##[error]buildx failed with: ERROR: failed to build: failed to solve: DeadlineExceeded:
failed to push 10.10.111.134:5000/ade-sandbox/cmux-manager-web:b0496f1: failed to do request:
Head "https://10.10.111.134:5000/v2/ade-sandbox/cmux-manager-web/blobs/sha256:06cfeebf…":
dial tcp 10.10.111.134:5000: i/o timeout
```

The image **built**; the **push** timed out. The two runs after it (`50990484070` for `b5ef4fc`,
`50991170283` for `1a889f6`) are in flight now and will fail the same way. So `image` is the only red
job on `main`, and it is red for a reason the file itself states wrongly.

`ci.yml:357-360` says:

> The registry speaks plain HTTP on the cluster net. On a self-hosted runner it is configured once
> (insecure-registries / containerd registry config); the runner image here is assumed to be
> cluster-adjacent — deployment.md §5.1 publishes to it from CI on every main push.

`ci.yml:326` is `runs-on: ubuntu-latest`. A GitHub-hosted Ubuntu runner is not cluster-adjacent to
`10.10.111.134`, an RFC1918 address inside their k8s cluster's network — hence the i/o timeout. The
sentence's own escape hatch ("on a self-hosted runner it is configured once") describes a runner that
does not exist: `gh api repos/syst-m/cmux-manager-web/actions/runners` returns zero self-hosted runners,
which WP84 measured and recorded in F68. **The assumption is not stale, it was never true**, and the job
has therefore never published anything from `main` in the repo's history.

## The four options — take a position and argue it

1. **`runs-on: [self-hosted, …]`.** The end state the comment implies. Correct, and unverifiable until
   someone registers a runner — which is the user's infrastructure, not a file edit. If you take this
   alone, `image` stays red on every main push until the runner appears, and you cannot prove your own
   change on your branch (a branch push runs the PR path, which never pushes).
2. **Make the push conditional on the registry being reachable.** Probe it (`curl -m 5 …/v2/` or a TCP
   open) and skip the push with a loud job-summary line when it is not, the way WP84's
   `materialize the oidc client secret file` step (`ci.yml:271-287`) names the field and the file and
   states plainly when the real thing is absent. Verifiable now, honest about what it is, and it degrades
   to a real push the moment a runner or a routable registry appears. Cost: a job that can go green
   without publishing, which is the failure mode this repo has been charged with more than once — so the
   skip must be visible in the job summary, not only in a log line.
3. **Stop publishing from CI at all.** `make push-local` (`Makefile:140`) already builds and publishes via
   `scripts/kaniko-build.sh` from inside the cluster, and that is the route **every one of the five
   releases so far actually used** — v0.1.0–v0.1.4 are all kaniko builds, and `release.yml` publishes on
   tag. If CI's main-push image job duplicates a path the repo has outgrown, deleting the push is the
   honest fix and the job collapses to what the PR path already does (`ci.yml:343-351`, build to an OCI
   tarball, no push).
4. **`continue-on-error: true` on the job.** Rejected by precedent — WP84 rejected the same shape for the
   e2e job's secret (`if:` guard / `continue-on-error`) as silent and whole-job. Say why you agree or
   disagree rather than inheriting it.

Two constraints that narrow it: the fix must be **verifiable on your own branch** (options 1 and 3 are;
option 2 is; a bare `runs-on` repoint is not), and it must **not** require the registry to be up to be
correct — the registry is currently down for an unrelated reason (its pod in `registry-ns` is stuck in
`ContainerCreating` after a 10Gi→120Gi PVC patch, `resize2fs: Permission denied to resize filesystem`),
so do not try to make a push succeed and do not block on it.

A composite is allowed and probably right: name which combination you ship and what the *sequence* is
(what is true the day your change merges, and what changes when a runner is registered).

## What you must not break

- **The six green jobs.** `build`, `lint`, `test`, `web`, `manifests`, `e2e` are green on `main` as of
  `1a889f6`. Your change is to the `image` job and must not touch the others' steps. In particular do
  not disturb the commit-back loop at `ci.yml:190` (WP84's fix) or the secret-materialization step at
  `ci.yml:271-287`.
- **The PR path** (`ci.yml:343-355`) — it is the half that works today and the half your branch's own CI
  run will exercise.
- **`.github/workflows/release.yml`** — WP84 settled it (`release: [published]`, tag from
  `github.event.release.tag_name`, explicit checkout ref). If your answer changes how releases find the
  image, say so in your report; do not edit it.
- **`Makefile:140` (`push-local`) and `Makefile:31` (`IMAGE_REPO ?= 10.10.111.134:5000/ade-sandbox/cmux-manager-web`)**
  — not yours. Name lines if they need to change.
- **Secrets.** Name the field and the file, never the value.

## Gates

```
cd /home/cmux/workspace/git/wp86-image-job-push && go build ./... && go vet ./...
cd /home/cmux/workspace/git/wp86-image-job-push && go test ./... -count=1
cd /home/cmux/workspace/git/wp86-image-job-push && make -s lint
cd /home/cmux/workspace/git/wp86-image-job-push && make render-check
cd /home/cmux/workspace/git/wp86-image-job-push && make e2e E2E_PORT=8198
```

Read the output, not the exit code — `make -s lint` must print `0 issues.` and the e2e run must report
its Playwright summary line (`N passed`). **A fresh worktree needs the `web/node_modules` symlink before
`make e2e`** — `Makefile:246-251` documents the convention (symlink to the primary checkout's install,
`npm ci` skipped under `-L`); do not run `npm ci` and do not let `web/package-lock.json` change.

Plus the CI-side proof, which is the deliverable for the same reason it was for WP84: push the branch and
report `gh run list --workflow=ci.yml` for it, per job with conclusions. Your branch runs the PR path, so
a green `image` there proves the build half still works; it cannot prove the push half, and your report
must say which half its green actually covers.

## You own

- `.github/workflows/ci.yml`

## You do not touch

- `.github/workflows/release.yml`, `Makefile`, and everything under `internal/`, `web/`, `e2e/`,
  `deploy/`, `api/`, `docs/` — including `docs/work-packages/` (the orchestrator writes the briefs).
- `go.mod` / `go.sum` / `docs/licenses/` — WP85 owns those in this wave.

If you need one of those edited, name the file and the exact lines in your report instead of editing it.

## Report must contain

1. The SHA on the first line.
2. The option (or composite) you shipped, the ones you rejected, and the argument — including what
   changes when a self-hosted runner is eventually registered.
3. The exact diff, and proof it touches only `ci.yml`.
4. Which half of the `image` job your branch's green run actually exercised, and how the other half will
   be proven.
5. Gate outputs, read in full — not exit codes alone.
6. `gh run list` for your own branch, per job.
7. Your F69 entry text.

If an instruction in this package is wrong, say so and explain why rather than implementing it.
