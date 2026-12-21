#!/usr/bin/env bash
# e2e/server.sh — the server harness: build the real binary, run it against fixtures, hand Playwright
# a URL that is known to answer.
#
# Why the binary and not `vite preview`: web/dist is embedded by web/embed.go and served by cmd/cmxweb,
# and that pairing is the artifact the product ships (docs/deployment.md §2, §5.2). `vite preview`
# serves the same files from a Node server that is not the thing under test, so it cannot catch an
# asset path the Go handler resolves wrongly, a bundle the embed drops, or a fetch that works against
# vite's dev proxy and not against the real router. Running bin/cmxweb is what makes this layer catch
# what vitest+jsdom structurally cannot.
#
# Contract with the caller (both `make e2e` and Playwright's webServer):
#   - prints `SERVING <url>` once /readyz answers 200, then blocks serving forever;
#   - exits non-zero, with the captured logs, if the build fails, the fake API fails to start, or
#     /readyz never answers. It never exits 0 while not serving, and never serves while not ready —
#     a framework that reports green when nothing ran is worse than no framework.
#   - kills every process it started on every exit path, and kills it *completely* (see cleanup);
#   - records every pid it started in the scratch dir's `server.pid`, one per line. The record is
#     the owner mark e2e/lib/reap.sh reads: the trap only fires on signals a handler can receive,
#     and Playwright's webServer teardown does not always let it fire — so what a killed run left
#     behind is reaped by its **record**, by whoever calls the reaper. `make e2e` does, before and
#     after the run (see the e2e: target).
#
# Env:
#   E2E_PORT        the HTTP port cmxweb listens on (default 8090; must be free)
#   E2E_AUTH        the app group's auth mode for this instance — the profile (default `local`).
#                   `local` is the suite's original profile: the app group is gated and the legs log
#                   in through the API. `off` is the second profile WP50 added (matrix G4): the app
#                   group serves the SPA unauthenticated, which is the only mode in which the login
#                   *form* is fillable in a browser — the SPA's loadSession renders it on a 401 from
#                   /api/v1/me, and off is the only mode that answers 401 to an anonymous read while
#                   still serving `/`. Any value api.md §2.1 names (oidc|local|token|both|off|none)
#                   is accepted; the two the harness is built around are local and off.
#                   playwright.config.ts starts one instance per profile on its own port, so a run
#                   has both.
#   E2E_REUSE_BIN=1 skip `make build` and use the bin/cmxweb already on disk
#   E2E_KEEP_LOGS=1 keep the scratch dir instead of removing it (logs are printed either way). A
#       kept dir of a live run is spared by the reaper's pid check; of a dead run it is reaped.
#   E2E_CHECK_ONLY=1 run the leftover check (§0: this checkout's processes *and* every scratch dir
#       on the box) and exit — start nothing, build nothing. Report-only: killing under
#       --check-only would turn a question into an action.
#   E2E_KILL_LEAKED=0 report the leftover processes of *this* checkout instead of killing them
#       (default 1 — see §0; `make e2e` always builds its own server, so anything from this
#       checkout that outlived a finished run is a leak)

set -euo pipefail
# Monitor mode, and it is the leak fix, not a cosmetic flag.
#
# `set -m` puts every background job this script starts in its **own process group**, whose PGID is
# the job's PID — so `kill -- -"$pid"` reaches the whole tree under that job, not just the job.
# Without it, `kill "$pid"` signals one process and leaves its children behind: `node
# fake-kube-api.mjs` has none to speak of, but `bin/cmxweb serve` forks, and a `make build` that was
# interrupted mid-compile leaves its compiler. WP12's deleted worktree proved the cost of the old
# version: four processes (the `bash -c` wrapper, server.sh, node, cmxweb) were still running a day
# after the merge, because killing a parent shell never signals what it spawned.
#
# Why `trap … EXIT` alone could never be the answer, even with INT and TERM already trapped (WP12 had
# all three): a trap is a signal handler, and **SIGKILL is not deliverable to a handler** — the
# process is gone before it runs. So a harness that SIGKILLs the command it started (which is what
# killing a background task or removing a worktree does) executes no cleanup no matter how well the
# trap is written. The only fix that survives that is one the *caller* can perform: signal the group.
# `set -m` makes every child's group addressable by the PID the script already records, so
# `kill -- -<pid>` from the trap — or from anything that knows the recorded PID — takes the whole
# tree with it. The side effect is two job-control lines per run on stderr (`[1] 12345`, `[1]+
# Terminated`); the script's own log is on stderr too, and they read as part of it.
set -m

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
PORT="${E2E_PORT:-8090}"
# The profile knob (see the Env block above), and it follows the env-var-driven-mode pattern §0
# already sets with E2E_CHECK_ONLY / E2E_KILL_LEAKED rather than inventing a second convention.
# Validated here, not left to the binary: an unknown mode is a startup error either way (auth.
# ParseMode's closed set), but a check at the harness names the env var that was wrong instead of
# quoting a Go error out of a log file.
AUTH="${E2E_AUTH:-local}"
case "$AUTH" in
  oidc | local | token | both | off | none) ;;
  *) printf '\ne2e/server: FAIL: E2E_AUTH=%s — want oidc|local|token|both|off|none (api.md §2.1)\n' "$AUTH" >&2
     exit 1 ;;
esac
BIN="$ROOT/bin/cmxweb"
HOST="127.0.0.1"
BASE_URL="http://${HOST}:${PORT}"

log() { printf 'e2e/server: %s\n' "$*" >&2; }
fail() {
  printf '\ne2e/server: FAIL: %s\n' "$*" >&2
  # The logs are the diagnosis, so a failure that does not print them costs a whole extra run to
  # reproduce. Print both, then the scratch path if it is being kept.
  for f in "$SCRATCH/cmxweb.log" "$SCRATCH/fake-api.log"; do
    [ -n "${SCRATCH:-}" ] && [ -f "$f" ] || continue
    printf '\n----- %s (last 60 lines) -----\n' "$f" >&2
    tail -60 "$f" >&2 || true
  done
  exit 1
}

# ——— 0. the leftover check —————————————————————————————————————————————————————————————
# Every process this script starts is recorded in PIDS_TO_KILL and killed by its trap — for the run
# that is running now. It says nothing about a server left behind by a run that *died*, and WP12
# produced exactly that: four processes from a deleted worktree, still listening, found in `ps` a day
# later because nothing in the suite ever looked. So the suite looks on every start — and now also
# after every run, from the `make e2e` target's postflight.
#
# Both ends run the same script: **e2e/lib/reap.sh**, which owns the whole question. Its header
# carries the design; in short, it reaps in two halves:
#
#   - processes — this checkout's leftover `cmxweb serve` and `fake-kube-api.mjs`, matched on argv
#     *tokens* against this ROOT. The scoping history is WP43's: `pgrep -f` matches the whole
#     command line, so the first version of this check matched every checkout's server and every
#     recipe shell whose argv quoted the pattern — and killed the very wrapper that invoked it
#     (`make: *** [e2e] Terminated`, after every test had passed). A path prefix is not identity:
#     `$cmux-manager-web/bin/cmxweb` must not read as a match for
#     `$cmux-manager-web-wp43-e2e-logs/bin/cmxweb`, and a mention must not read as an exec. A
#     process from another checkout is not yours to kill; it is never matched.
#   - scratch directories — every `/tmp/cmxweb-e2e.*` on the box, judged by the `server.pid` this
#     script writes below, not by age: any recorded pid still alive means a live run (another
#     checkout's included — liveness is not scoped by tree, so a live run is never collateral),
#     and a dead record means the dir belongs to a dead run.
#
# The old inline version of the process check needed a `self=$$$$` guard against the recipe's own
# shell because it ran `pgrep` inside the recipe. The reaper does not: it is a separate process,
# and the token match cannot be fooled by a wrapper quoting the pattern anyway. Killing is the
# default now that `make e2e` always builds its own server; `E2E_KILL_LEAKED=0` restores
# report-only for the case where a warm server is the *intended* state — Playwright's
# `reuseExistingServer` fast path — and `E2E_CHECK_ONLY=1` always reports only, since a check that
# answers a question should not also act on it.
#
# WP50's second profile uses that convention deliberately: playwright.config.ts starts a second
# instance of this script (E2E_AUTH=off, its own E2E_PORT) and gives it E2E_KILL_LEAKED=0, because
# a check run while the local-profile server is live *by design* would otherwise reap its sibling —
# the token match cannot tell the two instances apart, and it should not have to.
if [ ! -f "$ROOT/e2e/lib/reap.sh" ]; then
  log "e2e/lib/reap.sh not found under $ROOT — wrong checkout?"
  exit 1
fi
REAP_MODE=kill
[ "${E2E_CHECK_ONLY:-0}" = "1" ] && REAP_MODE=report
[ "${E2E_KILL_LEAKED:-1}" = "0" ] && REAP_MODE=report
bash "$ROOT/e2e/lib/reap.sh" "$ROOT" "$REAP_MODE"
if [ "${E2E_CHECK_ONLY:-0}" = "1" ]; then
  exit 0
fi

# ——— 1. the binary ————————————————————————————————————————————————————————————————
# The embed is compiled in, so a stale bin/cmxweb tests a stale app. Build unless told to reuse.
if [ ! -d "$ROOT/cmd/cmxweb" ]; then
  log "no cmd/cmxweb under $ROOT — wrong checkout?"
  exit 1
fi
if [ "${E2E_REUSE_BIN:-0}" = "1" ]; then
  [ -x "$BIN" ] || fail "E2E_REUSE_BIN=1 but $BIN is not executable"
  log "reusing $BIN ($("$BIN" version 2>/dev/null || echo 'unknown'))"
else
  log "building $BIN"
  # Capture, don't inherit: a build failure must print the compiler's own words, not just exit 2.
  if ! BUILD_OUT="$(make -C "$ROOT" build 2>&1)"; then
    printf '\n----- make build -----\n%s\n' "$BUILD_OUT" >&2
    fail "make build failed — nothing to run"
  fi
  [ -x "$BIN" ] || fail "make build succeeded but $BIN is not executable"
  log "built $BIN ($("$BIN" version 2>/dev/null || echo 'unknown'))"
fi

# ——— 2. the fixture-backed cluster ——————————————————————————————————————————————————
# kube.Client.Start() blocks until every informer syncs, and an informer syncs only if its LIST
# succeeds. e2e/fake-kube-api.mjs answers those LISTs from e2e/fixtures/kube.json, which is the same
# file the specs read to know what the pages should show.
SCRATCH="$(mktemp -d "${TMPDIR:-/tmp}/cmxweb-e2e.XXXXXX")" || { echo "e2e/server: mktemp failed" >&2; exit 1; }
[ "${E2E_KEEP_LOGS:-0}" = "1" ] && log "scratch dir: $SCRATCH"

# The owner record e2e/lib/reap.sh reads (see the header's contract note). One pid per line,
# appended as each process starts: this shell's first, then the fake API's, then the server's.
# Any line still alive means the run is alive and the dir must not be swept; every line dead
# means the dir belongs to a dead run and is stale. The trap deletes the dir on the paths it can
# be told about — this record is what the paths it cannot be told about (SIGKILL) leave behind.
: > "$SCRATCH/server.pid"
printf '%s\n' "$$" >>"$SCRATCH/server.pid"

kill_job() {
  # Kill one recorded job *and everything under it*. `set -m` gave it a process group whose PGID is
  # its PID, so `kill -- -PID` signals the group; the plain `kill PID` is the fallback for a shell
  # where job control is unavailable (and for a job that already died, which is why both are `|| true`
  # — a dead child must not turn a clean shutdown into a non-zero exit).
  local pid="$1"
  kill -- "-$pid" 2>/dev/null || kill "$pid" 2>/dev/null || true
}

cleanup() {
  # Runs on every exit path the shell can be told about: normal exit, `exit 1` from fail(), Ctrl-C
  # (INT) and SIGTERM. SIGKILL is the one signal that reaches no handler — see the header's §0.
  local code=$?
  trap '' EXIT INT TERM            # one-shot: the kills below must not re-enter this function
  for pid in "${PIDS_TO_KILL[@]-}"; do
    [ -n "$pid" ] && kill_job "$pid"
  done
  wait 2>/dev/null || true
  if [ "${E2E_KEEP_LOGS:-0}" != "1" ]; then
    rm -rf "$SCRATCH" 2>/dev/null || true
  fi
  exit $code
}
trap cleanup EXIT INT TERM
PIDS_TO_KILL=()

node "$ROOT/e2e/fake-kube-api.mjs" 0 "$ROOT/e2e/fixtures/kube.json" \
  > "$SCRATCH/fake-api.log" 2>&1 &
PIDS_TO_KILL+=("$!")
printf '%s\n' "$!" >>"$SCRATCH/server.pid"

# Poll for the READY line rather than sleeping a fixed amount: the port is ephemeral, so the URL is
# only knowable from the process's own output, and a fixed sleep is either slow or racy.
KUBE_URL=""
for _ in $(seq 1 200); do
  KUBE_URL="$(sed -n 's/^READY //p' "$SCRATCH/fake-api.log" 2>/dev/null | head -1)"
  [ -n "$KUBE_URL" ] && break
  sleep 0.1
done
[ -n "$KUBE_URL" ] || fail "fake kube API printed no READY line on port 0"
log "fake kube API at $KUBE_URL (fixtures: e2e/fixtures/kube.json)"

# The kubeconfig cmd/cmxweb reads. cmd/cmxweb/config.go's chain is flags > env > file > defaults, and
# CMXW_KUBE_KUBECONFIG is the env name the manifest's own env block uses.
KUBECONFIG_FILE="$SCRATCH/kubeconfig.yaml"
cat > "$KUBECONFIG_FILE" <<EOF
apiVersion: v1
kind: Config
preferences: {}
clusters:
- name: e2e
  cluster:
    server: ${KUBE_URL}
contexts:
- name: e2e
  context:
    cluster: e2e
    namespace: ade-sandbox
current-context: e2e
EOF

# The config file, in deploy/plain-yaml/10-config.yaml's shape (cmd/cmxweb/config.go's `config` struct
# is that file's field set, so a key it lacks is a key nobody reads). Four deliberate differences from
# the manifest, each one a consequence of running outside the pod:
#   kube.kubeconfig names the file above. This is not optional: kube.Config.RESTConfig() reads
#     kubeconfig → api → in-cluster, in that order, and any machine that is itself inside a cluster (a
#     CI runner, a devcontainer, this repo's own pod) has KUBERNETES_SERVICE_HOST set, so omitting the
#     key silently points the informers at *that* cluster. The first run of this harness did exactly
#     that — it synced against the pod's own API server, found no cmux-manager-web-auth, and served an
#     empty dashboard while the fixtures sat unread.
#   listen.https is empty — the manifest mounts a cert pair at /etc/cmxweb/tls and a run outside the
#     pod has none; leaving it set would make runServers warn and, with http also unset, fail outright.
#   auth.mode is `$E2E_AUTH` (default local), not the manifest's oidc — the legs log in through the
#     API, and the credentials come from the cmux-manager-web-auth Secret the fixtures seed (main.go's
#     WP8 seeding path). WP50 made it a knob because the second profile is auth.mode: off: the app
#     group serves the SPA unauthenticated and the login *form* becomes fillable in a browser
#     (matrix G4). Everything else in the block is identical between profiles — same fixtures, same
#     lease dir shape, same seeded Secret — so the only difference between the two servers a run
#     brings up is the one line that varies.
#   lease.dir is inside the scratch dir — the manifest's /var/lib/cmxweb/leases exists in the image,
#     not on every host, and a test run should not write outside the directory it was given.
CONFIG_FILE="$SCRATCH/config.yaml"
cat > "$CONFIG_FILE" <<EOF
listen:
  http:  "${HOST}:${PORT}"
  https: ""

kube:
  namespace:  ade-sandbox
  resync:     30s
  kubeconfig: ${KUBECONFIG_FILE}

auth:
  mode:           ${AUTH}
  metrics:        none
  local_enabled:  true
  local:
    secret_name:  cmux-manager-web-auth
  oidc:
    issuer:       https://10.10.111.140
    client_id:    cmux-manager-web

prometheus:
  base_url: http://127.0.0.1:9090
  timeout:  5s
  cache:    30s

log:
  level:  info
  format: json
  audit:  true

lease:
  dir:  ${SCRATCH}/leases
  ttl:  12h
EOF

# ——— 3. start it and wait for /readyz ——————————————————————————————————————————————————
# main.go starts the informers *before* opening the listener, so a listening socket already implies a
# synced cache. Polling /readyz anyway is the cheap version of the same guarantee and it is the check
# the brief asks for: it is what separates "the port opened" from "the app would answer you".
log "starting cmxweb serve on $BASE_URL (auth: $AUTH)"
"$BIN" serve --config "$CONFIG_FILE" > "$SCRATCH/cmxweb.log" 2>&1 &
CMXWEB_PID="$!"
PIDS_TO_KILL+=("$CMXWEB_PID")
printf '%s\n' "$CMXWEB_PID" >>"$SCRATCH/server.pid"

READY=""
for _ in $(seq 1 300); do
  if ! kill -0 "$CMXWEB_PID" 2>/dev/null; then
    fail "cmxweb exited during startup (see its log below)"
  fi
  CODE="$(curl -s -o /dev/null -w '%{http_code}' "$BASE_URL/readyz" 2>/dev/null || echo 000)"
  if [ "$CODE" = "200" ]; then READY=1; break; fi
  sleep 0.2
done
[ -n "$READY" ] || fail "/readyz never returned 200 on $BASE_URL (last code $CODE)"

# The line Playwright's webServer and `make e2e` both look for.
printf 'SERVING %s\n' "$BASE_URL" >&2
log "ready — /healthz 200, /readyz 200, serving the embedded web/dist"

# ——— 4. block —————————————————————————————————————————————————————————————————————————
# `wait` keeps the script alive exactly as long as the server is, so a caller that backgrounds this
# script can kill it and take the server with it. Playwright's webServer relies on exactly this: it
# sends SIGTERM to the command it started, the INT/TERM trap runs cleanup, and cleanup kills each
# recorded job's whole process group — which is the part that used to leak.
wait "$CMXWEB_PID" || true
