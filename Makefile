# cmux-manager-web — build entrypoints.
#
# Every target here is the local mirror of a step in .github/workflows/ci.yml: CI never
# runs a command this file lacks (docs/deployment.md §4), and a red CI run reproduces on
# a laptop with the same make invocation. §4's target table is the contract; the `## `
# docblock lines below are what `make help` lists.
#
# Cross-package inputs. Three of this repo's packages are being written in parallel
# worktrees: api/** + go.mod (WP4), web/** (WP5), deploy/** (WP3). Targets whose inputs
# live there must exist before those packages land, and they follow one rule: an absent
# input fails the target loudly, naming the file and the owning package. Never a silent
# pass — a green gate over an absent check proves only that nothing checked it.

SHELL := /bin/bash
MODULE := github.com/syst-m/cmux-manager-web

# A stale host GOROOT, unexported once for every recipe (WP93 — F66's class).
#
# This shell exports GOROOT=/opt/go, which is go1.26.8, while go.mod's `go 1.27.0`
# makes GOTOOLCHAIN=auto re-exec a pinned go1.27 toolchain. `go` itself copes — it
# re-derives GOROOT from where its own binary lives and switches — but the mismatch
# travels *down* through make's environment into every recipe that runs go, directly
# or through a script that shells out to it: build, vet, test, cover, tidy-check,
# lint-go, and the two Python ones (licenses, licenses-check) whose subprocess
# environment carries it into go-licenses, plus scripts-test, which spawns the
# generator. go-licenses is the one that showed it: under a mismatched GOROOT it
# exits 1 with a wall of `does not have module info` errors and its CSV is dropped,
# so `licenses-check` graded 2 of 3 expected files and `make lint` was red on a
# machine that was otherwise fine. Named independently by WP87 (whose merge carried
# the `env -u GOROOT` footnote), WP91 and WP92 — the last of them right that the
# one-line fix was outside its ownership at the time.
#
# `unexport` is GNU make's, and it applies to a variable that arrived in make's
# *environment*, not only to one this file sets, so one line here is the whole fix:
# no recipe inherits the value. `env -u GOROOT` prefixed on each recipe would work
# too, but it is eight places to maintain and eight places for the next recipe to
# forget. Nothing is left homeless by the removal: go derives its GOROOT from the
# binary's own location. CI sets no GOROOT at all, which makes this a no-op there —
# the property that makes it safe to land rather than a host-specific hack.
unexport GOROOT

# The ldflags pair. These two values feed the binary, the Dockerfile's OCI labels,
# /api/v1/version and cmxweb_build_info — the same values the kaniko Job injects via the
# VERSION/COMMIT build args (deployment.md §3). Wave 2's cmd/cmxweb/main.go and
# internal/version must read exactly these variable paths:
#   github.com/syst-m/cmux-manager-web/internal/version.Version
#   github.com/syst-m/cmux-manager-web/internal/version.Commit
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  ?= $(shell git rev-parse HEAD 2>/dev/null || echo unknown)
# Full SHA, never --short: a 7-character stamp is trivially copied from an older build
# and hard to trace back. `make sha-check` keeps scripts/ from reintroducing the
# short form, and the CI build job pins the binary's stamp to $GITHUB_SHA.
LDFLAGS := -s -w -X $(MODULE)/internal/version.Version=$(VERSION) \
           -X $(MODULE)/internal/version.Commit=$(COMMIT)

IMAGE_REPO ?= 10.10.111.134:5000/ade-sandbox/cmux-manager-web
PLATFORMS  ?= linux/amd64,linux/arm64
BUILDER    ?=
BUILDKIT   := $(if $(BUILDER),--builder $(BUILDER),)

# kaniko path (§9.1): the cluster's own build, from inside the sandbox pod.
#
# TAG defaults to what the tree *is*, not `dev` (F127). A Job's `spec.template` is **immutable**
# and the Job is named `cmxweb-kaniko-$(TAG)`, so a fixed default name collides the moment a
# second build needs different `--build-arg` values: the API rejects it by serialising the entire
# pod spec to report that one field (`field is immutable`, several thousand characters) and never
# names the Job that is already there. `dev` collided on every rebuild — the 2026-12-26 roll had
# to work around it with a commit-scoped TAG. Making that the default means the name changes with
# the tree, so a stale Job can never collide, and the Job name now says what it built, which `dev`
# never did.
#
# The form is `git describe`, the same command VERSION above uses, and not
# `git rev-parse --short HEAD` as the entry suggested. Two reasons, and the second is the one that
# decided it:
#
#   it carries the release version as well as the commit — `v0.1.6-167-g05fcb76` answers "what
#   built this" from the Job name alone, where a bare short SHA answers only "when";
#   `make sha-check` greps scripts/*.sh for `rev-parse --short` and fails on it, because a short
#   SHA is not a valid *version stamp*. That is right about a stamp and blunt about a name, but
#   the honest answer is not to route around a grep: scripts/kaniko-build.sh now derives its own
#   default from VERSION rather than computing a second short SHA, so there is nothing left for
#   the gate to object to and the Job name and the build args cannot disagree about what the build
#   is. `--dirty` is kept for the same reason it is in VERSION: a build off a dirty tree gets a
#   name of its own instead of colliding with the clean one.
#
# `make push-local TAG=v0.1.1` is still the runbook form for a release, and a *deliberate* re-run
# under one tag is idempotent: scripts/kaniko-build.sh deletes a finished Job of the same name
# before submitting (and refuses to touch one that is still running).
#
# Consequence worth stating rather than discovering: the kaniko route no longer produces `:dev`.
# `make image` (buildx) still does, and every manifest pins a digest, so nothing resolves an image
# by that tag — but a reader looking for `:dev` as the dogfood tag will not find it here.
TAG         ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
NODE        ?= $(shell kubectl -n ade-sandbox get pod cmux-dev-0 -o jsonpath='{.spec.nodeName}')
# NODE derived, not named (F77): the kaniko pod must attach the RWO context PVC, which only
# attaches where cmux-dev-0 runs — a hardcoded name goes stale on every reschedule. `?=` keeps it
# overridable; the lazily-expanded shell call keeps `make help`/`make lint` free of kubectl.
# stderr deliberately un-suppressed: make's $(shell) captures stdout only and ignores the exit
# status, so a real kubectl error (Forbidden, connection refused) stays visible instead of
# degrading into the script's generic empty-NODE failure.
KANIKO_JOB  := cmxweb-kaniko-$(TAG)

GO_VERSION            ?= 1.27.0
# The pin is a contract with .golangci.yml's schema, not a free version number. That file
# opens with `version: "2"`, which a v1 binary refuses outright — "you are using a
# configuration file for golangci-lint v2 with golangci-lint v1" — so this line and
# ci.yml's GOLANGCI_LINT_VERSION have to cross the v1→v2 boundary in the same breath the
# config does. PR #3 moved ci.yml and the config to v2.16.0 and left this at v1.64.8, which
# is the state that made `make lint` fail locally while CI was green.
# v2 moves the module path too: `github.com/golangci/golangci-lint` is the v1 module and
# `@v2.16.0` there reports "invalid version: go.mod has post-v2 module path", so the install
# needs the `/v2` suffix — see the lint-go recipe.
GOLANGCI_LINT_VERSION ?= v2.16.0
GO_LICENSES_VERSION   ?= v1.6.0

# render inputs (deployment.md §4 render/render-check, §11.1 roll runbook).
#
# The manifests' version label is deliberately NOT $(VERSION). `make build` stamps the
# binary with the git SHA, which is right for a binary and wrong for a golden file: an
# image tag or label that changes on every commit makes render-check unpassable by
# construction (render → the SHA moved → the file you just wrote differs from the one you
# committed → re-render → move again). The docs use a release version for the label and a
# digest for the image, so render inputs take the release version and `make build` keeps
# the SHA. This separates the two roles wave-1's WP2 had on one variable.
RELEASE_VERSION ?= v0.1.6
CMXW_VERSION      ?= $(RELEASE_VERSION)
# No `:$(RELEASE_VERSION)` here on purpose. render-manifests.py:14-17 documents that when a
# digest is given the reference is `repo@sha256:…` — the roll-runbook form — and the committed
# 30-deployment.yaml follows it. Appending the tag as well renders `repo:v0.1.0@sha256:…`,
# which is valid syntax but is not the documented form and not the golden, so a default render
# could not reproduce the committed file. The release version still rides on the manifest's
# version label via CMXW_VERSION; the image ref is pinned by digest alone.
CMXW_IMAGE        ?= $(IMAGE_REPO)
# 64-hex, sha256: prefix optional; empty → tag-space ref. Empty was not a workable default
# once WP25 pushed a real image: the committed 30-deployment.yaml pins the digest form, so a
# default render produced the tag form and render-check failed on it. WP25 had to pass the
# digest on the command line to prove its own render, which is the same class of defect as
# the LB IP below — a golden file whose inputs the Makefile does not carry.
#
# The rule this value obeys is the LB IP's, stated there: **the default is whatever makes a
# bare `make render` reproduce the committed manifests.** It had drifted from that rule. The
# 2026-12-26 dogfood roll (007577f) moved deploy/plain-yaml/30-deployment.yaml to the
# 607007e3… image and left this line on the v0.1.6 release digest, 8c7a9a61… — so a bare
# render rewrote the Deployment back to the release image, `render-check` then failed on its
# own overwrite, and CI's `manifests` job (which runs bare `make render-check`) was red on a
# tree whose other gates were all green. That is F129's first trap in its live form: the
# default was not the tree's identity, so the default *reverted* the tree.
#
# Two details about the value, both load-bearing for byte-equality:
#
#   The `sha256:` prefix is kept because the golden was rendered with it. 30-deployment.yaml's
#   template substitutes `__IMAGE_DIGEST__` into a *comment* as well as into the image ref, and
#   render-manifests.py normalizes the ref (prefix stripped) but substitutes the comment slot
#   raw. The roll passes the digest the way `make push-local` prints it — with the prefix — so
#   the committed comment reads `sha256:1b4ec2cc…`, and a bare-hex default reproduces every line
#   except that one. The prefix is therefore not cosmetic here. (The wart underneath is the
#   template's: a comment slot that renders a value means the golden depends on the *spelling*
#   of an input. Fixing it means editing deploy/templates/**, which is a re-render-everything
#   change and out of scope here — filed rather than forced.)
#
#   The value below is the 2026-12-27 login-reach roll's digest (`wp-login-reach` off `f3af747`,
#   `c7b3ef38…`) — the image carrying the anonymous-browser shell fix (F144), on top of the hint
#   gate, `wp-deploy-detect` and the F137/F138/F139 security fixes. Moved in the same commit as the
#   manifests, which is §10.2's rule and the one the bbc497d roll broke: it moved the manifests past
#   the old default (`012dfa2d…`) without moving this line, and a bare `make render-check` and
#   `doc-copies-check` were both red on that tree for four commits before `wp-deploy-sa` synced
#   them. **A roll that moves the digest moves this default in the same commit.**
#
#   The v0.1.6 release digest is not lost by moving this: it stays where a release record
#   belongs — docs/plan.md's v0.1.6 row, docs/deploy-log.md, and the `v0.1.6` tag. What this
#   line is for is reproducing the golden files, and a pin that disagrees with the files it is
#   supposed to reproduce is not a pin, it is a trap. Note docs/plan.md's v0.1.6 row still says
#   `Makefile:103` pins this digest; that sentence is now stale and plan.md is not mine to edit.
CMXW_IMAGE_DIGEST ?= sha256:c7b3ef38d19fb0f13f5162558c70d41415a3df77b31f85920ee633a8179660b2
# §6.5's Certificate SAN — the manager's own address from pool serv-net, not cmux-dev's
# LB (10.10.111.139, a different Service). Wave-1's WP2 defaulted this to .139 and WP25 moved
# it to .143, which is not ours either; MetalLB assigned this Service .144 and left the cert's
# SAN (.143) disagreeing with the address the Service actually carries. .144 is what the live
# Service reports and what its cert now SANs, so it is the value that makes a default render
# reproduce the committed manifest. An address in a manifest survives neither a pool change nor
# a renumber — the wart 20-service.yaml's own header calls out, now written down in the log.
CMXW_LB_IP        ?= 10.10.111.144
# Longer than the aligned names above, so it gets its own line rather than breaking the
# column. Public material committed in-repo (10-config.yaml.tmpl's __FREEIDP_CA_PEM__
# slot); §11.2 lists the seeding path as undecided and vendoring the PEM is one answer.
CMXW_FREEIDP_CA_FILE ?= deploy/freeidp-ca.pem

# first-paint-check budget: gzipped bytes of the first-paint set (index.html + assets).
# The number is set here; the design doc names the gate, not the figure.
#
# 300 is measured, not invented: web/dist is 796,949 raw / 286,488 gzipped bytes as of
# the WP5 merge (279.8 KB), and 300 KB is that plus ~7%. The wave-1 placeholder was 350
# — written before web/dist existed, so it was 25% looser than the thing it gates and
# would have passed a 64 KB regression without noticing. Re-measure and lower it when
# the bundle shrinks; raise it deliberately when it grows, in the PR that grows it.
FIRST_PAINT_MAX_KB ?= 300

TOKENS := web/src/styles/tokens.css

.PHONY: all build test cover vet lint fmt lint-go openapi openapi-check tidy-check sha-check \
        licenses licenses-check coverage-check doc-copies-check scripts-test shell-test deploy-test push-local-test web typecheck dist-check palette-check first-paint-check e2e \
        e2e-shots \
        image push-local kaniko-job render render-check rules-check kustomize deploy deploy-rbac verify \
        clean help

all: build

## help: list targets
help:
	@grep -E '^## ' $(MAKEFILE_LIST) | sed 's/## /  /'

# ---- build ------------------------------------------------------------------------

## build: compile bin/cmxweb with the version ldflags; cgo off so it stays static for distroless
build:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/cmxweb ./cmd/cmxweb

## image: multi-arch build + push to $(IMAGE_REPO); needs a daemon and registry credentials
image:
	docker buildx build $(BUILDKIT) --platform $(PLATFORMS) \
		--build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) \
		-t $(IMAGE_REPO):$(shell git rev-parse --short HEAD 2>/dev/null || echo dev) \
		-t $(IMAGE_REPO):dev \
		--push .

## push-local: publish from inside the sandbox via the kaniko Job (§9.1).
# TAG=... VERSION=... override; waits for the Job and prints the pushed digest —
# the value `make render` consumes in the roll runbook (§11.1).
#
# The digest regex used to accept only whitespace before `sha256:`, and kaniko never writes it
# that way: its push line is `Pushed <registry>/<repo>@sha256:<hex>`, with the digest joined to
# the repository name by an `@`. So the sed matched nothing and the target died with
# `FAIL: no digest parsed from job/... logs` on a build that had in fact pushed cleanly — the
# v0.1.1 run produced the image and then exited 2. `@` is now an accepted delimiter alongside
# whitespace, which is the only form the log line has ever had.
#
# F79: a failing wait must not exit silently. `kubectl wait` prints nothing on failure, so a wrong
# NODE used to cost the full 900s and yield no build log and no event, while the FailedAttachVolume
# event that names the cause sat on the pod unreachable from the recipe. The event dump rides on
# `|| { …; exit 1; }` — the braces are load-bearing because the recipe runs under set -eu: a bare
# `;` after a failing wait exits the shell before anything else in the line runs.
#
# `pipefail` because of F127's third complaint: a build that pushed nothing must not read as a
# build that did. The 2026-12-26 roll reported `exit 0` on a failed build because the target was
# piped through `tail`, and a pipeline's status is its last stage's. This recipe cannot stop an
# operator piping *it*, so it does the half it owns: the digest parse inside is a three-stage
# pipeline, and under plain `set -e` a failing `kubectl logs` is masked by `sed` and `tail`
# exiting 0. The `test ${#DIGEST}` guard catches that case, but `pipefail` makes the recipe state
# the rule rather than rely on a downstream length check. Run the target unpiped, or with
# `set -o pipefail` in your own shell.
#
# **Every line of this recipe that continues must end `;`, not just `\`.** The continuation is
# line-folding for the shell, not a statement boundary: `wp-deploy-detect`'s rewrite of the
# closing hint (cb16cdc, merged 3abf143) left two of the four `echo`s ending in a bare `\`, so
# make folded them into the *previous* command and `echo` became an argument of it. The hint an
# operator reads at the end of a build printed two literal `echo` tokens and runs of stray
# whitespace. `make -s lint` was green on that tree, and both shell suites were green too,
# because neither of them ever ran this target — the hint is Makefile-internal `echo` prose and
# the suites stub kubectl around scripts/*.sh. So the output is graded, not the source:
# `push-local-test:` (scripts/test_push_local_hint.sh) runs the recipe against a stub kubectl and
# asserts the eight hint lines come out as eight lines with no `echo` token in any of them.
# A source-text gate would be the weaker version of that — it is what test_deploy.sh's case 12
# is, and it did not catch this.
push-local: kaniko-job
	@set -euo pipefail; \
	echo "waiting for job/$(KANIKO_JOB) ..."; \
	kubectl -n ade-sandbox wait --for=condition=complete "job/$(KANIKO_JOB)" --timeout=900s \
	    || { kubectl -n ade-sandbox get events --sort-by=.lastTimestamp | tail -20; exit 1; }; \
	DIGEST=$$(kubectl -n ade-sandbox logs "job/$(KANIKO_JOB)" \
	          | sed -n 's/.*[[:space:]@]\(sha256:[0-9a-f]\{64\}\).*/\1/p' | tail -1); \
	test $${#DIGEST} -eq 71 || { echo "FAIL: no digest parsed from job/$(KANIKO_JOB) logs"; exit 1; }; \
	echo "$$DIGEST"; \
	echo "next, in this order — render-check grades against COMMITTED state, so it runs last:"; \
	echo "  make render CMXW_IMAGE=$(CMXW_IMAGE) CMXW_IMAGE_DIGEST=$$DIGEST"; \
	echo "  git add -A && git commit"; \
	echo "  make render-check CMXW_IMAGE=$(CMXW_IMAGE) CMXW_IMAGE_DIGEST=$$DIGEST"; \
	echo "  make deploy && make verify   (exit 0 = workload converged)"; \
	echo "                                whether 00-rbac.yaml also lands depends on what the"; \
	echo "                                authorizer says for the identity in use; where this"; \
	echo "                                identity is refused, 'make deploy-rbac' is the step"

## kaniko-job: render + submit just the kaniko Job object; push-local calls it
kaniko-job:
	@test -f Dockerfile || { echo "FAIL: ./Dockerfile missing"; exit 1; }
	@NODE='$(NODE)' KANIKO_IMAGE=gcr.io/kaniko-project/executor:v1.24.0 \
		TAG=$(TAG) VERSION=$(VERSION) COMMIT=$(COMMIT) \
		./scripts/kaniko-build.sh

# ---- go -------------------------------------------------------------------------

## vet: go vet ./...
vet:
	go vet ./...

## lint: gofmt + go vet + the pinned golangci-lint + the doc/manifest gates
## (doc-copies-check joins the list in wave 23: render-check grades templates→manifests,
## doc-copies-check grades manifests→docs, and lint now runs both halves)
lint: fmt vet lint-go openapi-check dto-check sha-check licenses-check coverage-check doc-copies-check scripts-test shell-test deploy-test push-local-test

fmt:
	@out=$$(gofmt -s -l . 2>/dev/null); \
	[ -z "$$out" ] || { echo "FAIL: gofmt -s wants changes:"; echo "$$out"; exit 1; }

lint-go:
	@GOTOOLCHAIN=go$(GO_VERSION) go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)
	@$$($(shell go env GOPATH 2>/dev/null || echo $$HOME/go)/bin/golangci-lint --version >/dev/null 2>&1; \
	  echo "$$(go env GOPATH 2>/dev/null || echo $$HOME/go)/bin/golangci-lint") run ./...

## test: go test ./... -count=1
test:
	go test ./... -count=1

## cover: coverage report against the 70% gate on internal/...
cover:
	@test -d internal || { echo "FAIL: internal/ is absent — wave 2 owns cmd/** and internal/**"; exit 1; }
	@mkdir -p dist
	@go test ./internal/... -count=1 -coverprofile=dist/coverage.out >/dev/null
	@total=$$(go tool cover -func=dist/coverage.out | awk '/^total:/ {gsub("%","",$$3); print $$3}'); \
	echo "total coverage: $$total% (gate 70%)"; \
	awk -v t="$$total" 'BEGIN { exit (t+0 >= 70 ? 0 : 1) }' || \
		{ echo "FAIL: coverage $$total% is below the 70% gate"; exit 1; }

## tidy-check: fail if go.mod changes under go mod tidy (go.mod is WP4's this wave)
tidy-check:
	@test -f go.mod || { echo "FAIL: go.mod missing — the apicontract package (WP4) owns it this wave"; exit 1; }
	@mkdir -p dist && cp go.mod dist/go.mod.before; \
	go mod tidy; \
	if [ "$$(cat go.mod)" != "$$(cat dist/go.mod.before)" ]; then \
		echo "FAIL: go.mod changed after go mod tidy"; cp dist/go.mod.before go.mod; exit 1; fi

## sha-check: fail if any scripts/*.sh stamps a version with `git rev-parse --short`
sha-check:
	@if grep -rn --include='*.sh' 'rev-parse --short' scripts/ ; then \
		echo "FAIL: a script uses git rev-parse --short — a short SHA is not a valid version stamp"; exit 1; fi

## licenses: regenerate the dependency manifest — go.mod + web/package-lock.json.
# Deterministic output (no timestamps): that is what makes licenses-check a diff gate
# instead of a report you run by hand. Writes docs/licenses/ (the house location the
# sibling repo fixed). "Committed inputs" is not the same as "no toolchain", and an
# earlier revision of this comment claimed it was: the Go half shells out to
# go-licenses, resolved on PATH or overridden via CMX_GO_LICENSES (WP92's injection
# seam), so this target needs the toolchain F75's stale host GOROOT was breaking — and
# since WP87 a failing go-licenses is a loud FAIL naming the ungraded artefact, not the
# silent two-of-three shrink F70's sub-defect was.
licenses:
	python3 scripts/gen-licenses.py

## licenses-check: the gate half — regenerate and diff against the committed files
licenses-check:
	python3 scripts/gen-licenses.py --check

## coverage-check: the e2e coverage matrix is current, and the generator is right (WP90, F113).
## Same doctrine as licenses-check two lines above: a generated artefact that is
## committed must be graded by diff, not by a report someone runs by hand — a check
## nobody fails is a check nobody runs, which is exactly how F72's `51 passed` read
## as unexplained for a day. Deterministic and byte-stable on an unchanged tree.
##
## F113 added the first line's sibling and the reason it is here rather than in a
## target of its own: the diff grades COVERAGE.md against the tree that generated
## it, and a *wrong* generator produces a stale-but-self-consistent file that
## passes that diff forever. F113's misroute — `/machines/new` credited to
## MachineDetail — sat behind a green coverage-check the whole time. So the
## generator's own suite runs first: e2e/lib/test_coverage.py pins the route→page
## mapping the diff cannot see, and it is the only thing in the tree that would
## have caught F113. Stdlib unittest, no pytest, the scripts-test: precedent.
coverage-check:
	python3 e2e/lib/test_coverage.py
	python3 e2e/lib/coverage.py --check

## scripts-test: the gen-licenses.py property suite (WP92 — F70's residue (b)).
## The same shape coverage-check took in 5f97e3d: one python3 line, joined to the
## lint umbrella at the lint line above and to the .PHONY list — fail, not warn,
## on the precedent those two lines cite rather than re-litigating it. Stdlib
## unittest only: the repo has no Python dependency manifest, so pytest is not
## invited. The suite grades the two properties WP87 proved by hand — a missing
## expected output fails --check and names its file, and the expected set never
## derives from the found set — plus go-licenses' fatal line surfacing and the
## byte-stability of the diff-graded artefact.
scripts-test:
	python3 scripts/test_gen_licenses.py

## shell-test: the shell-script suite (WP98 — F78). scripts/test_kaniko_build.sh.
## F78: scripts-test grades exactly one script of seven, so `make -s lint` exiting 0
## said nothing about a change to kaniko-build.sh — which is exactly what WP94 shipped.
## This target parses every scripts/*.sh and runs kaniko-build.sh against a stub kubectl
## on PATH: empty/whitespace NODE must exit 1 with the FAIL line, a resolved NODE must
## exit 0 with `nodeName: <node>` in the manifest the stub captured off stdin. The stub
## scans all its arguments (not just $1) and tees stdin; it self-tests both, so the
## suite can't pass the way the earlier $1-only stub passed every guard case by
## coincidence. Joined to the lint umbrella and the .PHONY list the way scripts-test:
## is in both — fail, not warn. The stub is reusable for the other five scripts.
shell-test:
	bash scripts/test_kaniko_build.sh

## deploy-test: the stub-kubectl suite for scripts/deploy.sh — `make deploy`'s capability detection.
## F142. The detection has two directions and only ONE of them can occur against this box's
## cluster: a namespace-scoped identity never reaches the "the authorizer allows this" branch, so a
## path tested only against the live cluster is a path whose other half has never executed. That
## is F78's complaint ("a check nobody runs") and F96's untested `go test ./...`, one package over.
#
# This suite drives scripts/deploy.sh against a stub kubectl on PATH — the precedent shell-test:
# set with test_kaniko_build.sh, including its two paid-for lessons: the stub finds the verb by
# scanning ALL arguments ($1 is `-n` in every real call here, so a $1-only stub makes every case
# pass by coincidence), and it self-tests that, so the suite cannot pass on a stub that answers
# nothing. What is graded, in both directions: detection yes -> 00-rbac.yaml IS applied for real;
# detection Forbidden -> the document is excluded, the API's OWN message (the permissions the
# caller does not hold) is printed, the run still exits 0; DEPLOY_RBAC_REQUIRED=1 -> exit 1, so
# F135's flag keeps its meaning; a NON-Forbidden detection failure (`field is immutable`, F128
# residual 2) -> exit 1 and no `kubectl replace` in any world; a canary workload file the identity
# cannot apply -> excluded by content, which is the case that fails if the skip list comes back; a
# real apply that fails -> exit 1, never swallowed; DEPLOY_DRY_RUN=1 -> zero real applies; and the
# Certificate wait still stops the sequence. Joined to the lint umbrella and the .PHONY list the
# same way scripts-test: and shell-test: are — fail, not warn.
deploy-test:
	bash scripts/test_deploy.sh

## push-local-test: runs `make push-local`'s recipe against a stub kubectl and grades its OUTPUT.
## F143. `wp-deploy-detect`'s rewrite of push-local's closing hint (cb16cdc, merged 3abf143) left
## two of its four `echo`s ending in a bare `\`, so make folded them into the echo above and the
## hint an operator reads after a build printed two literal `echo` tokens. `make -s lint` was green
## on that tree: test_deploy.sh and test_kaniko_build.sh both stub kubectl around scripts/*.sh and
## neither ever ran a Makefile recipe. So this one runs the recipe — stub kubectl on PATH, NODE and
## CMXW_IMAGE pinned, a fixed digest off the stub's log line — and asserts the eight hint lines
## come out as eight lines with no `echo` token in any of them.
#
# Output, not source text. A grep for `echo "…" \` lines missing their `;` is the weaker gate and
# this repo already knows it: test_deploy.sh's case 12 is exactly that shape and was green
# throughout. The defect is not in the text but in what the text evaluates to, and a source gate
# cannot tell whether the recipe still runs at all. The precedent for grading the artefact rather
# than its generator's source is coverage-check's docblock — a wrong generator produces a
# stale-but-self-consistent artefact that passes a diff forever. Joined to the lint umbrella and
# the .PHONY list the same way scripts-test:, shell-test: and deploy-test: are — fail, not warn.
#
# PUSHLOCAL_MAKEFILE=/path runs a copy of the Makefile instead of this one (the mutation knob), and
# PUSHLOCAL_STUB_OVERRIDE=/path swaps the stub (to prove the harness cannot pass on a stub that
# answers nothing). Nothing here touches a cluster, a network, or git.
push-local-test:
	bash scripts/test_push_local_hint.sh

## openapi: regenerate api/openapi.yaml from its inputs.
# No generator exists in wave 1: WP4 authors the document by hand against docs/api.md,
# and the route-table generator lands with wave 2 (cmd/**, internal/**). The target
# fails loudly rather than pretending there is nothing to do.
openapi:
	@test -d api || { echo "FAIL: api/ missing — the apicontract package (WP4) owns it this wave"; exit 1; }
	@echo "openapi: no generator yet — api/openapi.yaml is hand-authored against docs/api.md (WP4)."
	@echo "The generator (route table + annotations → openapi.yaml) lands in wave 2."
	@exit 1

## openapi-check: validate the committed document — duplicate keys, dangling $refs,
## missing operationIds. scripts/check-openapi.py; `make lint` and the CI lint job call it.
openapi-check:
	python3 scripts/check-openapi.py

## dto-check: internal/api/dto/dto.go is GENERATED from api/openapi.yaml by
## internal/api/dto/generate.py and must never be hand-edited — but until now nothing in
## `make lint` ran the generator's own --check, so drift between the spec and the Go types
## was caught only by dtoTypeTable in spec_contract_test.go, which enumerates type NAMES
## and not their fields (docs/wiring-audit.md:84 records the gap). openapi-check grades the
## spec; this grades the artifact the spec is compiled into — the pair is what makes the
## contract gate whole. No `-I` on purpose: PyYAML lives in the account's user
## site-packages and `-I` excludes it, which is a rule for downloaded files, not repo scripts.
dto-check:
	python3 internal/api/dto/generate.py --check

## doc-copies-check: docs/deployment.md's embedded manifest blocks are verbatim copies of
## the rendered deploy/plain-yaml/*.yaml. Each ```yaml block is compared **as parsed YAML**
## against the manifest it attributes to by the (kind, metadata.name) of its documents — so
## comments and whitespace drift freely and any value difference fails. Blocks carrying no
## manifest documents are snippets and need a `<!-- cmxweb:snippet -->` marker above the
## fence; unattributable or unmarked blocks are reported, never skipped.
## scripts/check-doc-copies.py; `make lint` calls it. render-check owns the other half of
## the triangle (templates→manifests); this owns manifests→docs.
doc-copies-check:
	python3 scripts/check-doc-copies.py

# ---- web ------------------------------------------------------------------------

## web: npm ci + tsc --noEmit + vite build into web/dist (web/** is WP5's this wave)
web:
	@test -d web || { echo "FAIL: web/ missing — the web-app package (WP5) owns it this wave"; exit 1; }
	# `npm ci` deletes node_modules before reinstalling, and in a git worktree `web/node_modules` is a
	# *symlink* to the primary checkout's install — so npm ci follows it and empties the checkout that
	# is not even being built (this has happened: a worktree's dist-check took 94 packages out from
	# under the main checkout). Skip the install when the link is there; the linked install resolves.
	if [ -L web/node_modules ]; then \
		echo "web: web/node_modules is a symlink (worktree) — skipping npm ci, building against the linked install"; \
		cd web && npm run build; \
	else \
		cd web && npm ci --no-audit --no-fund && npm run build; \
	fi

## typecheck: tsc --noEmit over web/src + vite.config.ts, then over e2e/** under e2e/tsconfig.json.
# Two configs on purpose: e2e/ is graded by its own tsconfig rather than a wider `include` in
# web/tsconfig.json, because the specs render nothing (no jsx, no DOM lib — they run under
# node) and each config should stay honest about the tree it describes. The strictness flags
# match web/ — noUnusedLocals and friends included — so this is the gate that catches an
# un-awaited Playwright promise assigned to a `string | null` field (the WP72 bug F53 filed).
typecheck:
	@test -d web || { echo "FAIL: web/ missing — the web-app package (WP5) owns it this wave"; exit 1; }
	@test -d e2e || { echo "FAIL: e2e/ missing — the e2e package (WP12) owns it this wave"; exit 1; }
	@echo "typecheck: web/ (web/tsconfig.json)" && \
	cd web && npm run typecheck && \
	echo "typecheck: e2e/ (e2e/tsconfig.json)" && \
	cd "$(CURDIR)/e2e" && npx tsc -p tsconfig.json

## dist-check: rebuild the SPA and fail if web/dist changed — the golden test on the bundle.
# Runs *before* the CI commit-back step (§5.2): a PR that edited web/src without
# rebuilding fails loudly here instead of silently shipping a stale bundle.
dist-check:
	@test -d web/dist || { echo "FAIL: web/dist missing — the web-app package (WP5) owns it this wave"; exit 1; }
	# Same rule as `web:` above: npm ci is what keeps this build comparable to CI's, so it still runs
	# whenever node_modules is a real directory or missing — only the worktree symlink skips it.
	@if [ -L web/node_modules ]; then \
		echo "dist-check: web/node_modules is a symlink (worktree) — skipping npm ci, building against the linked install"; \
	else \
		(cd web && npm ci --no-audit --no-fund >/dev/null) || exit 1; \
	fi
	@cd web && npm run build >/dev/null
	@test -z "$$(git status --porcelain -- web/dist)" || { \
		echo "FAIL: web/dist drifted after a rebuild — run 'make web' and commit the result"; \
		git status --porcelain -- web/dist | head -20; exit 1; }

## palette-check: validate the chart palettes in web/src/styles/tokens.css, light and dark.
# Six checks: hue order and documented-value membership run natively (design.md §2.4);
# lightness band, chroma floor, CVD separation and contrast are computed by
# scripts/validate_palette.js. Exit non-zero on any FAIL.
palette-check:
	./scripts/palette-check.sh $(TOKENS)

## first-paint-check: assert the built bundle's first-paint byte budget.
# The first-paint set is index.html plus everything under web/dist — the bytes a
# browser must fetch before first paint. Gated on the gzipped total.
first-paint-check:
	@test -d web/dist || { echo "FAIL: web/dist missing — the web-app package (WP5) owns it this wave"; exit 1; }
	@raw=$$(find web/dist -type f -print0 | xargs -0 cat | wc -c); \
	gz=$$(find web/dist -type f -print0 | xargs -0 cat | gzip -9 -c | wc -c); \
	echo "first-paint set: $$raw raw / $$gz gzipped bytes"; \
	awk -v g="$$gz" -v m="$(FIRST_PAINT_MAX_KB)" 'BEGIN { exit (g <= m*1024 ? 0 : 1) }' || { \
		echo "FAIL: $$gz gzipped bytes exceeds the $(FIRST_PAINT_MAX_KB) KB budget"; exit 1; }

# ---- e2e -------------------------------------------------------------------------

## e2e: run the Playwright journeys (e2e/) against the real bin/cmxweb (e2e/** is WP12's this wave).
# Four preflight checks, one per thing that can make the suite pass without testing anything:
#   1. e2e/ and its config — the package itself. Without them `playwright test` reports 0 tests and 0
#      failures, which reads as green, and a green run over an absent suite is the failure mode this
#      target exists to refuse (the Makefile's own header rule: never a silent pass).
#   2. @playwright/test resolvable from web/ — the runner. Checked with require.resolve rather than by
#      reading package.json, so a declared-but-not-installed dependency fails too.
#   3. the Chromium binary the config's chromium project launches — printed through
#      chromium.executablePath() and then tested, so the message names the exact path Playwright would
#      have used. A missing browser is the classic "installed the package, forgot the browser" state.
#   4. the port — and since WP50 the *two* ports, and since WP78 the *three*. playwright decides
#      whether to reuse a server *before* it runs server.sh, so a server already on the port is
#      adopted unbuilt and the run grades whatever binary is resident while still printing a pass
#      count (see e2e/playwright.config.ts's reuseExistingServer comment — three greens have been
#      retracted for exactly that). The run brings up three servers (the local profile on E2E_PORT,
#      the off profile on E2E_OFF_PORT, the oidc profile on E2E_OIDC_PORT), so the probe is a
#      function run against all three, and each names itself when it is busy. The target reaps
#      its own checkout's leftovers first — e2e/lib/reap.sh, described below — so a sibling worktree's
#      server is never collateral and the probe below sees the truth. One rule inside the probe,
#      learned by shipping a broken version:
#        - the probe reads curl's own answer and defaults it with `${code:-000}` rather than appending
#          `|| echo 000`. `-w '%{http_code}'` already prints `000` on a refused connection *and* exits
#          non-zero, so the `||` branch ran too and produced `000000`, which made every free port look
#          occupied and burned all ten retries before failing.
#      If a port still answers after that, the target refuses rather than proceeding: a server owned by
#      another checkout is not the binary under test, and E2E_PORT / E2E_OFF_PORT / E2E_OIDC_PORT are
#      how two runs get their ports. The off port defaults to E2E_PORT + 1 and the oidc port to
#      E2E_PORT + 2 (the same derivation e2e/lib/topology.ts makes) and are exported explicitly before
#      the Playwright invocation, so the probe and the config can never disagree about which port
#      which profile owns. Occupancy is probed with curl because
#      this box has no `ss`, `lsof`, or `fuser` — a missing `ss` reads as "no sockets" and has already
#      fooled one run into thinking a port was free.
#
# The reaping at both ends is one script with one owner: e2e/lib/reap.sh (WP47). It kills this
# checkout's leftover `cmxweb serve` and `fake-kube-api.mjs` processes — matched on argv *tokens*,
# not substrings, so a wrapper shell that merely quotes the pattern cannot be fooled — and it
# sweeps the /tmp/cmxweb-e2e.* directories, judged by the server.pid record each run writes: any
# recorded pid still alive means a live run (another checkout's included — liveness is not scoped
# by tree), and a dead record means the dir belongs to a dead run. The preflight is the old story:
# leftovers must die before the port probe, or the probe refuses a port its own tree is holding.
# The postflight is the new one, and it is where the accumulation actually was: Playwright's
# webServer teardown kills server.sh without its children, the EXIT trap never fires — a trap is a
# signal handler — and every run leaked 1 fake-kube-api + 1 cmxweb + 1 scratch dir; measured on
# 2026-12-21, that mechanism had left 68 directories on this box. The reaper is silent when there
# is nothing to reap, so a clean run does not narrate its own cleanliness.
#
# The old preflight loop carried a `self=$$$$` guard so the recipe would not kill the recipe's own
# shell: `pgrep -f` matches the wrapper's argv, which is the whole recipe, and `self=$$` in a
# recipe is a literal dollar, not the pid — `$$$$` is what reaches the shell as `$$`. The guard
# retires with the loop: the killer is now a separate process whose argv is just the helper's
# path, and the token match protects even a process whose argv *does* quote the pattern. Both
# lessons stay on the record where the failure was paid for — this comment, and the §0 header of
# e2e/server.sh.
e2e:
	@test -d e2e || { echo "FAIL: e2e/ is absent — the e2e framework (WP12) owns it"; exit 1; }
	@test -f e2e/playwright.config.ts || { echo "FAIL: e2e/playwright.config.ts missing — the e2e framework (WP12) owns it"; exit 1; }
	@cd web && node -e "require.resolve('@playwright/test/package.json')" >/dev/null 2>&1 || { \
		echo "FAIL: @playwright/test does not resolve from web/ — run 'cd web && npm install'"; exit 1; }
	@bin=$$(cd web && node -e "process.stdout.write(require('@playwright/test').chromium.executablePath())" 2>/dev/null); \
	if [ -z "$$bin" ]; then \
		echo "FAIL: Playwright resolved no Chromium path — run 'cd web && npx playwright install chromium'"; exit 1; \
	fi; \
	test -x "$$bin" || { echo "FAIL: no Chromium for Playwright at $$bin — run 'cd web && npx playwright install chromium'"; exit 1; }; \
	echo "e2e: chromium $$bin"; \
	bash "$(CURDIR)/e2e/lib/reap.sh" "$(CURDIR)" kill; \
	probe_free() { \
		p=$$1; i=0; code=000; \
		while [ $$i -lt 10 ]; do \
			code=$$(curl -s -o /dev/null -w '%{http_code}' --max-time 2 "http://127.0.0.1:$$p/healthz" 2>/dev/null); \
			code=$${code:-000}; \
			[ "$$code" = 000 ] && break; i=$$((i+1)); sleep 1; \
		done; \
		[ "$$code" = 000 ] || return 1; \
		echo "e2e: port $$p free"; \
	}; \
	port=$${E2E_PORT:-8090}; \
	offport=$${E2E_OFF_PORT:-$$(($${port}+1))}; \
	oidcport=$${E2E_OIDC_PORT:-$$(($${port}+2))}; \
	if ! probe_free "$$port"; then \
		echo "FAIL: port $$port still answers HTTP $$code after this checkout's own e2e servers were stopped —"; \
		echo "FAIL: that server belongs to another checkout, and playwright would reuse it unbuilt."; \
		echo "FAIL: re-run with E2E_PORT=<a free port> so the run builds and starts its own binary."; exit 1; \
	fi; \
	if ! probe_free "$$offport"; then \
		echo "FAIL: port $$offport (E2E_OFF_PORT, the off-profile server) still answers HTTP $$code —"; \
		echo "FAIL: same story as $$port, one port up. Re-run with E2E_OFF_PORT=<a free port>."; exit 1; \
	fi; \
	if ! probe_free "$$oidcport"; then \
		echo "FAIL: port $$oidcport (E2E_OIDC_PORT, the oidc-profile server) still answers HTTP $$code —"; \
		echo "FAIL: same story as $$port, two ports up. Re-run with E2E_OIDC_PORT=<a free port>."; exit 1; \
	fi; \
	E2E_OFF_PORT=$$offport; E2E_OIDC_PORT=$$oidcport; export E2E_OFF_PORT E2E_OIDC_PORT; \
	cd web && E2E_REUSE=0 npx playwright test --config ../e2e/playwright.config.ts; rc=$$?; \
	bash "$(CURDIR)/e2e/lib/reap.sh" "$(CURDIR)" kill || true; \
	exit $$rc

## e2e-shots: the same run with E2E_SHOTS=1, refreshing the committed images in e2e/artifacts/.
# `make e2e` writes nothing git tracks (test-results/ and playwright-report/ are ignored), so the
# suite's own output is a pass count. This target is the one that produces the pictures: every page the
# journeys visit, at 1440px and 390px, written by e2e/lib/screenshots.ts. It is a separate target rather
# than a side effect of `make e2e` because the pages print relative times ("5m ago"), so the PNGs move
# between runs — capturing on every run would leave the tree permanently dirty, and a permanently dirty
# tree is how `git status --porcelain` stops meaning anything. Commit the result deliberately.
e2e-shots:
	@E2E_SHOTS=1 $(MAKE) --no-print-directory e2e

# ---- deploy ---------------------------------------------------------------------

## render: deploy/templates/*.yaml.tmpl → deploy/plain-yaml/*.yaml, substituting
## __VERSION__ / __IMAGE__ / __IMAGE_DIGEST__ / __LB_IP__ / __FREEIDP_CA_PEM__
## (deploy/** is WP3's this wave)
render:
	@test -d deploy/templates || { echo "FAIL: deploy/templates missing — the deploy package (WP3) owns it this wave"; exit 1; }
	CMXW_VERSION=$(CMXW_VERSION) CMXW_IMAGE=$(CMXW_IMAGE) \
	CMXW_IMAGE_DIGEST=$(CMXW_IMAGE_DIGEST) CMXW_LB_IP=$(CMXW_LB_IP) \
	CMXW_FREEIDP_CA_FILE=$(CMXW_FREEIDP_CA_FILE) \
		python3 scripts/render-manifests.py

## render-check: the golden test — a fresh render must reproduce the committed manifests.
# Catches a template edit committed without re-rendering: a Deployment pinned to last
# release's digest while CHANGELOG.md claims a new one.
#
# **The order is render → commit → render-check**, not render → render-check → commit (F129
# trap 2). The comparison below is `git status`, which grades the render against *committed*
# state, so an uncommitted render reads as staleness. docs/deploy-log.md §10 item 3 records it
# from the roll; this is where the Makefile says it, and §11.1's runbook now says it too.
#
# The other half is why this target renders at all, and the trap that rendering used to cause
# (F129 trap 1). It used to be `render-check: render`, so a bare `make render-check` re-rendered
# with CMXW_IMAGE_DIGEST's *default*. When the working tree held a render made with different
# inputs — a roll's, mid-flight — that re-render silently overwrote it with the default's,
# `git status` came back clean, the target printed "ok", and the following `git add -A && git
# commit` staged nothing. A false pass, which is worse than a failure: the gate pronounced the
# tree consistent a moment after deleting the work it was grading.
#
# So the render is only allowed to overwrite a tree that agrees with it. If deploy/plain-yaml is
# dirty on entry, snapshot it, render, and put the snapshot back — failing and naming the inputs
# — if the render *rewrote* anything. Two details that keep the guard from crying wolf:
#
#   only content differences count. `diff -rq` also reports "Only in …" for a file the snapshot
#   has and the render does not, and an untracked stray in deploy/plain-yaml is not something a
#   render destroyed; it is something the committed-state check below reports as untracked.
#   Filtering to "Files … differ" means the guard fires on a rewrite and on nothing else.
#
#   a clean tree needs no snapshot. There the committed-state check is the whole grading, and it
#   is the one that catches a genuinely stale manifest — a template edited without re-rendering.
render-check:
	@set -eu; \
	dirty=$$(git status --porcelain -- deploy/plain-yaml); \
	snap=""; \
	if [ -n "$$dirty" ]; then \
		snap=$$(mktemp -d "$${TMPDIR:-/tmp}/cmxweb-render-check.XXXXXX"); \
		cp -a deploy/plain-yaml "$$snap/plain-yaml"; \
	fi; \
	$(MAKE) --no-print-directory render; \
	rewritten=0; \
	if [ -n "$$snap" ]; then \
		rewritten=$$(diff -rq "$$snap/plain-yaml" deploy/plain-yaml 2>&1 \
		              | grep -c '^Files .* differ$$' || true); \
	fi; \
	if [ "$$rewritten" -gt 0 ]; then \
		cp -a "$$snap/plain-yaml/." deploy/plain-yaml/; \
		echo "FAIL: this render does not reproduce what is in deploy/plain-yaml — $$rewritten"; \
		echo "      file(s) would have been overwritten. The working tree has been restored."; \
		echo "      Two ways to be here: the tree holds render output made with *different*"; \
		echo "      inputs (a roll's, mid-flight), or a hand edit that 'make render' overwrites."; \
		echo "      Either way, do not let this target decide for you — pass the inputs to both"; \
		echo "      targets, or commit first. This invocation would render:"; \
		echo "        CMXW_VERSION=$(CMXW_VERSION) CMXW_IMAGE=$(CMXW_IMAGE)"; \
		echo "        CMXW_IMAGE_DIGEST=$(CMXW_IMAGE_DIGEST) CMXW_LB_IP=$(CMXW_LB_IP)"; \
		echo "        uncommitted on entry: $$(echo "$$dirty" | head -3 | tr '\n' ' ')"; \
		rm -rf "$$snap"; \
		exit 1; \
	fi; \
	[ -z "$$snap" ] || rm -rf "$$snap"; \
	if [ -n "$$(git status --porcelain -- deploy/plain-yaml)" ]; then \
		echo "FAIL: deploy/plain-yaml is stale or untracked — run 'make render' and commit"; \
		echo "      (the order is render → commit → render-check; this target grades against HEAD)"; \
		git status --porcelain -- deploy/plain-yaml | head -20; exit 1; \
	fi; \
	echo "ok: deploy/plain-yaml matches the templates"

## rules-check: promtool check rules over the rendered PrometheusRule.
# The CRD envelope is not what promtool parses, so spec.groups is extracted first.
## PROMTOOL=... uses a local binary; otherwise PROMTOOL_IMAGE runs it via docker.
PROMTOOL       ?=
PROMTOOL_IMAGE ?= docker.io/prom/prometheus:v2.55.1
rules-check:
	@test -d deploy/plain-yaml || { echo "FAIL: deploy/plain-yaml missing — the deploy package (WP3) owns it this wave"; exit 1; }
	@set -eu; \
	rule=$$(grep -l 'kind: PrometheusRule' deploy/plain-yaml/*.yaml | head -1); \
	test -n "$$rule" || { echo "FAIL: no rendered PrometheusRule in deploy/plain-yaml"; exit 1; }; \
	out=/tmp/cmxweb-rules-$$.yaml; \
	python3 -c "import yaml,sys; \
	 d=next(x for x in yaml.safe_load_all(open(sys.argv[1])) if x and x.get('kind')=='PrometheusRule'); \
	 open(sys.argv[2],'w').write(yaml.safe_dump({'groups': d['spec']['groups']}, sort_keys=False))" \
		"$$rule" "$$out"; \
	if [ -n "$(PROMTOOL)" ]; then $(PROMTOOL) check rules "$$out"; \
	else docker run --rm --entrypoint=/bin/promtool -v "$$out":/rules.yaml:ro $(PROMTOOL_IMAGE) \
		check rules /rules.yaml; fi; \
	rm -f "$$out"

## kustomize: build the overlay over the rendered plain-yaml
kustomize:
	@test -d deploy/kustomize || { echo "FAIL: deploy/kustomize missing — the deploy package (WP3) owns it this wave"; exit 1; }
	kubectl kustomize deploy/kustomize --load-restrictor=LoadRestrictionsNone > /dev/null

## deploy: apply the manifests into ade-sandbox, one file at a time, in §10's order, with
## per-document capability detection. Exits 0 only when the workload converged.
##
## The logic lives in scripts/deploy.sh and is graded by scripts/test_deploy.sh (`make
## deploy-test`, joined to `make -s lint` the way scripts-test: and shell-test: are). It used to
## be a ~90-line inline recipe with no test, which is the shape that hid F78 and F96.
#
# The exit-code contract, unchanged from F135. Exit 0 means exactly one thing: **the workload
# converged**. A document the cluster's authorizer refuses *for this identity* is excluded and
# reported, never counted as a failure — and a real workload failure is never swallowed to make an
# exclusion look clean.
#
# The detection (F142). Every candidate document is dry-run against the server before it is
# applied, and the answer decides:
#
#   yes           -> apply it for real. A cluster-admin context gets the WHOLE deploy — RBAC
#                    included — from this one target. Nothing here is a permanent "use another
#                    command": the old target skipped 00-rbac.yaml by FILENAME and asserted this
#                    identity could never apply it, which is a fact about this cluster, not about
#                    the target, and it was wrong on the operator's laptop.
#   403 / Forbidden -> exclude the document and print the API's OWN answer. Those lines name the
#                    exact permissions the document grants that this caller does not hold, which
#                    is actionable; "needs cluster-admin" is not.
#   any other failure -> a real failure, exit non-zero. Validation errors, `field is immutable`, a
#                    dangling roleRef: the workload's problem, not a principal mismatch.
#
# Detection is per document and NOT by filename: there is no skip list in scripts/deploy.sh. Any
# document, present or future, is excluded by the same rule — the authorizer said no — so a
# manifest this identity cannot apply never needs another hardcoded case. (The dry-run is per FILE,
# deliberately not per object: deployment.md §10.2 records why 00-rbac.yaml is one file — its
# ServiceAccount, RoleBinding, ClusterRoles and ClusterRoleBindings must move together, and a
# partial apply leaves a half-changed principal set behind. What is per-document is the ANSWER:
# kubectl's own error names the object it refused, and that is what gets printed.)
#
# **The detection is a dry-run and not `kubectl auth can-i`, and that is a measured finding, not a
# style choice.** On this cluster, 2026-12-27, as system:serviceaccount:ade-sandbox:cmux-dev:
#
#   kubectl auth can-i create clusterroles.rbac.authorization.k8s.io   ->  yes
#   kubectl apply --dry-run=server -f deploy/plain-yaml/00-rbac.yaml   ->  Forbidden
#
# Object-level `create` really is allowed. What rejects the document is the API's
# privilege-escalation check on its CONTENTS — a role may not grant permissions the caller does not
# itself hold — and `can-i` answers from object-level rules only, so a can-i-based detection would
# conclude "this identity can apply the RBAC", proceed, and fail. A server dry-run is the real
# authorization decision. scripts/test_deploy.sh grades both directions precisely so the next
# person who reaches for `can-i` finds a red test instead of a confident wrong answer (F141).
#
# DEPLOY_RBAC_REQUIRED, reconciled against detection. It used to assert "assume the cluster-scoped
# RBAC is in scope" because nothing could ask the cluster. Detection now answers the CAPABILITY
# half; the flag keeps only the POLICY half, which is not the authorizer's to know — "this deploy
# is expected to leave the RBAC half converged":
#
#   0 (default)   an excluded RBAC half is reported loudly; the exit code is unaffected, because
#                 the exit code is about the workload (F135).
#   1             an excluded RBAC half fails the run. On a context that CAN apply it the flag is
#                 a no-op, because there is nothing to exclude: the file is applied.
#
# The flag is not silently redefined: the combination F135 measured — DEPLOY_RBAC_REQUIRED=1 under
# a namespace-scoped identity — still exits 1, and scripts/test_deploy.sh grades that case by name.
# The one change is stated in the script: under DEPLOY_DRY_RUN=1 the post-state probe is reported
# but not graded, because nothing was written and grading the cluster's PRIOR state against a flag
# about *this* deploy would grade a claim the target never made.
#
# Two things this deliberately does NOT do, because both would change live permissions silently:
#
#   - It never `replace`s an object. A RoleBinding whose `roleRef` has drifted (F128 residual 2)
#     fails the dry-run with `field is immutable`, which classifies as a real failure and exits
#     non-zero. `roleRef` is immutable, so no apply can migrate it, and the decision (replace
#     --force, or delete-and-re-apply, once the target ClusterRole provably exists) is a person's
#     — §10.2. Auto-replacing would have pointed the running app at a ClusterRole these
#     credentials cannot create, buying a green exit code by taking its permissions away.
#   - It does not barrel through the Certificate wait. §10 calls #7 a hard dependency — a
#     Deployment whose `tls` volume cannot mount produces a Pending pod — so that one step stops
#     the sequence. Every *other* file's failure is reported and the loop continues, because an
#     operator needs to know which half landed either way.
#
# DEPLOY_DRY_RUN=1 makes the detection call the deploy call: every file is dry-run once and
# nothing is written, so the loop, the wait and the summary are all exercised for real.
#
# `make deploy-rbac` is unchanged and still the operator's route for the RBAC half. It is not
# detection-driven on purpose: its job is to BE the principal, apply the whole file, and fail
# loudly when the identity cannot — a target that quietly excludes its own reason for existing
# would prove nothing.
DEPLOY_DRY_RUN ?= 0
# DEPLOY_RBAC_REQUIRED=1 — this deploy is expected to leave the RBAC half converged: a document
# the authorizer excluded fails the run instead of being reported. See the block above for why the
# flag survives detection rather than being replaced by it.
DEPLOY_RBAC_REQUIRED ?= 0
# The cluster-scoped documents 00-rbac.yaml carries. This is a POST-STATE probe list — "is the RBAC
# half converged in the cluster right now" — NOT a skip list, and not how capability is decided.
# Pinned by name here so the probe cannot silently pass on a file whose contents change shape; a
# rename in deploy/templates/** must land here and in the kustomizations in the same commit.
DEPLOY_CLUSTER_SCOPED ?= clusterrole/cmux-manager-web-namespaced clusterrole/cmux-manager-web-provisioner clusterrole/cmux-manager-web clusterrolebinding/cmux-manager-web clusterrolebinding/cmux-manager-web-provisioner
deploy:
	@test -d deploy/plain-yaml || { echo "FAIL: deploy/plain-yaml missing — run 'make render'"; exit 1; }
	@DEPLOY_DRY_RUN="$(DEPLOY_DRY_RUN)" \
	 DEPLOY_RBAC_REQUIRED="$(DEPLOY_RBAC_REQUIRED)" \
	 DEPLOY_CLUSTER_SCOPED="$(DEPLOY_CLUSTER_SCOPED)" \
	 DEPLOY_DIR=deploy/plain-yaml \
	 bash scripts/deploy.sh
	@# DEPLOY_DIR is passed RELATIVE on purpose. F128's first complaint about the piped form was
	@# that kubectl's errors named `STDIN` instead of the file, and the fix bought errors that read
	@# `error when creating "deploy/plain-yaml/00-rbac.yaml"` — greppable, and a path an operator can
	@# copy into a re-apply. The script defaults DEPLOY_DIR to an absolute path so a standalone
	@# `bash scripts/deploy.sh` works from any cwd, and an absolute path here would have put
	@# /home/cmux/workspace/git/… back into every Forbidden line. make runs recipes from the repo
	@# root, so the relative form resolves, and the summary keeps reading the same as it always did.

## deploy-rbac: apply deploy/plain-yaml/00-rbac.yaml in full — the OPERATOR step, cluster-admin only.
## Not run by `make deploy`, and fails loudly here when the identity cannot.
#
# The other principal of the split documented above (F135). 00-rbac.yaml carries the manager's
# ServiceAccount and every cluster-scoped document (three ClusterRoles, two ClusterRoleBindings);
# creating those needs cluster-admin, so this file belongs to the operator's kubeconfig, not the
# build host's. The whole file goes in one apply — including the ServiceAccount — because a
# partial file would leave a half-changed principal set behind, and `roleRef` immutability means a
# RoleBinding whose reference drifted cannot be migrated by apply at all: if the apply below fails
# on `field is immutable`, that is F128's residual 2, and the migration (replace the binding or
# delete and re-apply) is a person's decision, printed by kubectl, not this target's to make.
#
# A dry run is available the same way `deploy` takes one: DEPLOY_DRY_RUN=1. Under it this target
# still proves the identity: the server-side dry-run of a ClusterRole create is itself an
# authorization check, so a namespace-scoped identity gets the same
# "attempting to grant RBAC permissions not currently held" rejection it would get for real —
# which is the evidence the split exists, produced on demand.
deploy-rbac:
	@test -f deploy/plain-yaml/00-rbac.yaml || { echo "FAIL: deploy/plain-yaml/00-rbac.yaml missing — run 'make render'"; exit 1; }
	@set -uo pipefail; \
	flags=""; \
	if [ "$(DEPLOY_DRY_RUN)" = "1" ]; then flags="--dry-run=server"; fi; \
	echo "==> kubectl apply -n ade-sandbox $$flags -f deploy/plain-yaml/00-rbac.yaml"; \
	echo "    identity in use: $$(kubectl auth whoami 2>/dev/null | sed -n 's/^Username[[:space:]]*//p' || echo unknown)"; \
	if kubectl apply -n ade-sandbox $$flags -f deploy/plain-yaml/00-rbac.yaml; then \
		echo "ok: 00-rbac.yaml applied (dry-run: nothing was written)"; \
	else \
		echo "FAIL: 00-rbac.yaml did not apply — kubectl's output above names the object."; \
		echo "      Cluster-scoped RBAC needs cluster-admin. If the error is 'attempting to grant"; \
		echo "      RBAC permissions not currently held' or 'field is immutable', this is the"; \
		echo "      operator's step, not a workload bug (deployment.md §10, F135)."; \
		exit 1; \
	fi

## verify: the end-of-pipeline gate — the rendered Deployment pins a digest, the running
## cmxweb_build_info matches the rendered version/commit, and the Grafana dashboard JSON parses.
#
# Two defects, both found by running it against the v0.1.2 deploy rather than reading it:
#
#   the dashboard check was an inline `python3 - <<'PY'` whose body sat on the following recipe
#   lines. Make runs each recipe line in its own shell, so the heredoc had no body, python read
#   empty stdin and exited 0, and `import glob, json, sys` then ran as a *shell command* —
#   `import: command not found`, Error 127, and the target died before the checks below it. The
#   body is now scripts/check-dashboards.py, the way the repo's other two content checks are.
#
#   the build_info check port-forwarded `svc/cmxweb 18080`, and both halves of that argument are
#   wrong. No Service is called `cmxweb` — the overlay renders `cmux-manager-web` (80,443) and
#   `cmux-manager-web-metrics` (8080) — and a bare `18080` in a port-forward means *remote* port
#   18080, which neither Service exposes, so kubectl exits "Service … does not have a service port
#   18080" before it binds anything. Under `set -eu` that aborts the recipe, so this half never
#   ran either. It now forwards `18080:8080` on the metrics Service, whose 8080 target is the
#   plain-HTTP listener the curl on the next line expects.
#
# The version comparison accepts a `git describe` suffix (F129 trap 3). A binary is stamped with
# `VERSION ?= $(shell git describe --tags --always --dirty)`, so on a tree past the tag it reads
# `v0.1.6-158-gd5f3f91`, while the manifest's `app.kubernetes.io/version` carries the *release*
# version, `v0.1.6` — deliberately, because rendering the describe into the manifests trades this
# gate for `doc-copies-check`, whose hand-maintained copies in docs/deployment.md document the
# release, and the describe moves on every commit anyway so it is always one commit stale. For a
# release the two coincide, because the tag is cut from the tree; for a dogfood roll they cannot.
#
# So the rule is: **`vX.Y.Z-<commits>-g<sha>` satisfies a manifest reading `vX.Y.Z`.** That keeps
# releases strict — an exact match is still required — and makes a roll verify clean without
# rendering a moving string into a golden file. It is a tolerance for *describe's shape*, not for
# version drift: a different version, a `-dirty` build, or a suffix that is not `<commits>-g<hex>`
# all still fail, and the failure message says so rather than leaving the operator to guess which
# of the two strings is wrong.
verify:
	@test -d deploy || { echo "FAIL: deploy/ missing — the deploy package (WP3) owns it this wave"; exit 1; }
	@python3 scripts/check-dashboards.py
	@set -eu; \
	dep=$$(grep -l 'kind: Deployment' deploy/plain-yaml/*.yaml | head -1); \
	img=$$(awk '/image: /{print $$2; exit}' "$$dep"); \
	case "$$img" in *@sha256:*) echo "ok: $$dep pins by digest";; \
		*) echo "FAIL: $$dep carries no digest — 'make render CMXW_IMAGE=... CMXW_IMAGE_DIGEST=...'"; exit 1;; esac; \
	ver=$$(awk '/app.kubernetes.io\/version:/{gsub(/"/,""); print $$2; exit}' "$$dep"); \
	pid=$$(kubectl -n ade-sandbox port-forward svc/cmux-manager-web-metrics 18080:8080 >/dev/null 2>&1 & echo $$!); \
	sleep 3; \
	curl -fsS http://127.0.0.1:18080/metrics | grep -m1 '^cmxweb_build_info' | tee /tmp/cmxweb-bi.txt; \
	kill $$pid 2>/dev/null || true; \
	got=$$(sed -n 's/.*version="\([^"]*\)".*/\1/p' /tmp/cmxweb-bi.txt); \
	match=none; \
	if [ "$$got" = "$$ver" ]; then match=exact; \
	elif [ "$${got#$${ver}-}" != "$$got" ] && \
	     printf '%s' "$${got#$${ver}-}" | grep -Eq '^[0-9]+-g[0-9a-f]{7,}$$'; then \
		match=suffix; \
	fi; \
	case "$$match" in \
		exact) \
			echo "ok: cmxweb_build_info version $$got == $$dep's app.kubernetes.io/version";; \
		suffix) \
			echo "ok: cmxweb_build_info version $$got is $$ver plus a -<commits>-g<sha> suffix"; \
			echo "    ($${got#$${ver}-} past the tag): a dogfood roll's binary carries git describe"; \
			echo "    while the manifest carries the release version, and both name the same tree.";; \
		*) \
			echo "FAIL: cmxweb_build_info reports version=$$got, manifest says $$ver"; \
			echo "      the only difference this tolerates is git describe's suffix: a binary"; \
			echo "      stamped \"$$ver-<commits>-g<sha>\" satisfies a manifest reading \"$$ver\""; \
			echo "      (\"$$ver-158-gd5f3f91\" matches \"$$ver\"). Everything else fails here —"; \
			echo "      a different version, a '-dirty' build, or a suffix that is not"; \
			echo "      <commits>-g<hex> — because a release must match exactly, and a roll's"; \
			echo "      binary must still be a commit the tag counts from. See F129 trap 3."; \
			exit 1;; \
	esac

# ---- clean -----------------------------------------------------------------------

## clean: remove bin/ and dist/ (deploy/plain-yaml is committed golden output — a
## rendered copy is recreated byte-identically by `make render`; only the build scratch goes)
clean:
	rm -rf bin dist