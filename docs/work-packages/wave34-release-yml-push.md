# WP88 — `release.yml` publishes on a tag whose image push has never been proven, and four releases have no GitHub Release

**Owner:** deep-coder · **Wave:** 34 · **Base:** `main` @ `928a643`
**Worktree:** `/home/cmux/workspace/git/wp88-release-push` — `cd` to it on **every** command. The
primary checkout at `/home/cmux/workspace/git/cmux-manager-web` is off-limits while you run; it is on
`main` and other work lands there.
**Register:** you may create **F73**. Do not edit `docs/FOLLOW-UPS.md` — orchestrator-owned; put your
register text in your report. Read **F69** first (closed by WP86, merged `a36cbd5`): its title names
three residues and (c) is yours — *"the `v0.1.0`–`v0.1.4` GitHub Release backfill"*. F71 is also closed
and its subject — the four Go pins — is now `1.27.0` in this file, so read the current `release.yml`
rather than the one quoted in F69's body.

## What this is

`.github/workflows/release.yml` is the tag-triggered half of the release mechanism. WP84 settled its
shape (`release: [published]`, tag from `github.event.release.tag_name`, explicit checkout ref) and
F69 closed the half WP86 fixed in `ci.yml`. Two things remain and neither is a duplicate of the other.

**1 — the push half has no reachability probe.** WP86's fix to `ci.yml` (option 2 in its brief, the
`curl -m 5 …/v2/` probe with a loud job-summary line when the registry is unreachable) exists only in
`ci.yml`. `release.yml` publishes the tagged image to `10.10.111.134:5000` the same way, from a
GitHub-hosted runner that is not cluster-adjacent, and it will fail the same i/o timeout. The
`v0.1.5` release is currently blocked on exactly that registry being down. So the release path has the
same defect WP86 fixed on the main path, unaddressed.

The argument is *not* a straight port. `ci.yml`'s main-push job and `release.yml`'s tag job make
different promises. A main push that skips its push still publishes nothing anyone was promised; a
**release** whose job goes green without publishing the image is a green tag with no artefact behind it,
which is the exact class of failure this repo has been charged with (the half-done `v0.1.4` release
commit `c8f5554`, and F68's `continue-on-error` rejection). Decide and write down whether a release may
go green without publishing, and if not, what the probe is *for* — the two positions are "probe and fail
loudly, because a release that cannot publish is not a release" and "probe and skip with a summary line,
because the release already exists the moment the tag does and a red job cannot un-tag it". Argue one.

**2 — F69's residue (c): the `v0.1.0`–`v0.1.4` GitHub Release backfill.** Four tags exist in the repo
(`v0.1.0`, `v0.1.1`, `v0.1.2`, `v0.1.3`, `v0.1.4` — five) and the CHANGELOG has a section per release,
but the GitHub Releases page has releases only from the `release.yml` mechanism onward. The older tags
have no release object, so the repo's history is invisible on the GitHub UI and `release.yml`'s own
`release: [published]` trigger has nothing to have fired for them. Backfill them from the CHANGELOG
sections. **Releases are deletable**, so creating them is reversible — but name each created release's
URL in your report so it can be audited or removed, and do not delete anything you did not create.

## What to build

Two deliverables, and say clearly which one your branch actually proves:

1. **`release.yml`** — the probe (or your argued alternative) on the publish step. The file is yours
   alone this wave; `ci.yml` is settled and WP87 owns `scripts/`.
2. **The backfill** — the five GitHub Releases, each body sourced from that version's `CHANGELOG.md`
   section, each tagged with the existing tag. Report the URLs.

If the two conflict — e.g. creating a `v0.1.4` release now fires `release.yml`'s `release: [published]`
and starts a run for a file you are currently editing — say so in the report and sequence it: which do
you do first, and what does the other one's run do.

## What you must not break

- **`ci.yml`** — WP86 owns it and it is settled (`d89e314` → `a36cbd5`). Do not edit it. If the probe
  should be shared between the two files (a composite action in `.github/actions/`), say so in your
  report rather than creating one; a shared action is a new seam and the orchestrator decides.
- **`Makefile:140` (`push-local`), `Makefile:31` (`IMAGE_REPO`), `Makefile:42` (`GO_VERSION`)** — not
  yours. Name lines if they need to change.
- **`CHANGELOG.md`** — read it, do not edit it. The `[Unreleased]` section is owned by whoever cuts the
  next release; the v0.1.5 cut is the orchestrator's.
- **The existing tags.** Do not move, re-create, or delete a tag. Do not force-push.
- **`docs/**`** — orchestrator-owned this wave.
- **`internal/**`, `web/**`, `e2e/**`, `deploy/**`, `api/**`** — a workflow-only package.
- **Secrets.** Name the field and the file, never the value. The registry needs no credential (plain
  HTTP, insecure-registries) — if your probe needs one, say so rather than inventing one.

## Gates

```
cd /home/cmux/workspace/git/wp88-release-push && go build ./... && go vet ./...
cd /home/cmux/workspace/git/wp88-release-push && go test ./... -count=1
cd /home/cmux/workspace/git/wp88-release-push && make -s lint
cd /home/cmux/workspace/git/wp88-release-push && make render-check
cd /home/cmux/workspace/git/wp88-release-push && make e2e E2E_PORT=8202
```

Read the output, not the exit code — `make -s lint` must print `0 issues.` and the e2e run must report
its Playwright summary line (`N passed`). The canonical number on `main` is **58 passed** (53
`[chromium]` + 5 `[chromium-oidc]`). **A fresh worktree needs the `web/node_modules` symlink before
`make e2e`** — `Makefile:246-251` documents the convention; do not run `npm ci` and do not let
`web/package-lock.json` change.

Plus the CI-side proof: push the branch and report `gh run list --workflow=ci.yml` for it, per job with
conclusions. A branch push runs `ci.yml`'s PR path, not `release.yml` — so state plainly that your
branch's green run proves nothing about `release.yml`, and describe how the release path will be proven
(the next real tag, or a `workflow_dispatch` if the file has one, or the v0.1.5 cut).

## You own

- `.github/workflows/release.yml`
- the GitHub Releases for `v0.1.0`–`v0.1.4` (via `gh release create`, not a file)

## You do not touch

- `.github/workflows/ci.yml`, `Makefile`, `scripts/gen-licenses.py`, `docs/**`, `CHANGELOG.md`,
  `internal/**`, `web/**`, `e2e/**`, `deploy/**`, `api/**`, `go.mod`, `go.sum`, `web/package-lock.json`

If you need one of those edited, name the file and the exact lines in your report instead of editing it.

## Report must contain

1. The SHA on the first line.
2. The `release.yml` diff, and the position you took on "may a release go green without publishing" —
   with the argument against the other position.
3. The five created (or already-existing) release URLs, each mapped to its CHANGELOG section.
4. Whether creating those releases triggered `release.yml` runs, and what those runs did.
5. Gate outputs, read in full — not exit codes alone.
6. Which half of the release path your branch's green run actually exercised, and how the other half
   will be proven.
7. The mutation you applied to your own workflow change and what it proved.
8. Your F73 entry text.

If an instruction in this package is wrong, say so and explain why rather than implementing it.
