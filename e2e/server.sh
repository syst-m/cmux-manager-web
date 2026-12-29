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
#                   group itself serves unauthenticated. Historically off was *the* profile on which
#                   the login *form* was fillable in a browser — until wp-login-reach's spaGate made
#                   every mode's `/` answer an anonymous HTML navigation with the shell, so the form
#                   is fillable everywhere now (leg 21 fills it on `local`, leg 14 still grades off).
#                   `oidc` is the third WP78 added: the app group is gated like
#                   local, but its users come from the real issuer — this is the profile 16-oidc-login
#                   walks through the live authorization-code flow. Any value api.md §2.1 names
#                   (oidc|local|token|both|off|none) is accepted; the three the harness is built
#                   around are local, off, and oidc. playwright.config.ts starts one instance per
#                   profile on its own port, so a run has all three.
#   E2E_OIDC_ISSUER      the issuer the oidc profile authenticates against (default
#                   `https://10.10.111.140`, the deployment's freeidp). Only read when E2E_AUTH=oidc;
#                   e2e/lib/topology.ts defaults it identically so the spec grades the same issuer
#                   the server talks to.
#   E2E_OIDC_REDIRECT_BASE the redirect base written into auth.oidc.redirect_base for the oidc
#       profile (default `https://10.10.111.144`). freeidp validates redirect_uri against the
#       client's registered URIs and the registered pair admits no loopback, so the app is addressed
#       at the LB origin and the spec rewrites the final hop back to the local port (see the spec).
#   E2E_OIDC_CLIENT_SECRET_FILE the file holding the client secret for auth.oidc.client_secret_file
#       (default `$HOME/.secrets-cmux-manager-web-oidc-client-secret`, mode 0600 — the file outranks
#       the env alternative in cmd/cmxweb/config.go's resolution). Validated readable at startup
#       when E2E_AUTH=oidc; the secret itself is never echoed — only the path.
#   E2E_AUTH=oidc also publishes a pointer — `${TMPDIR:-/tmp}/cmxweb-e2e-oidc-scratch`, holding the
#       scratch dir's path — so any process that knows the profile can find its app log.
#       16-oidc-login.spec.ts reads cmxweb.log through the pointer and names the F58 cutter line
#       in the leg's own failure text. Fixed name, one oidc instance per box at a time; best
#       effort in both directions — a stale pointer degrades the spec's log lookup and nothing
#       more, and the next oidc start overwrites it.
#   E2E_REUSE_BIN=1 skip `make build` and use the bin/cmxweb already on disk
#   CMXW_KUBE_NAMESPACES the managed namespace set the harness runs with (default: the fixture's
#       namespace plus its scratchNamespace — WP108's journey 18 provisions into the scratch one,
#       and the informers fan one factory per member of the set). e2e/fake-kube-api.mjs reads the
#       same variable, so the fake answers LIST/WATCH for exactly the set the app watches; the
#       scratch namespace's name is read from e2e/fixtures/kube.json rather than restated here.
#       Note the suite also needs `tmux` on PATH: the fake's pods/exec bridge attaches a host tmux
#       under a PTY (see the bridge's block in fake-kube-api.mjs).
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

# The managed namespace set (WP108). The scratch name is read from the fixture file so the harness,
# the fake and the specs all follow one value; a CMXW_KUBE_NAMESPACES in the environment wins for a
# run that wants a different set.
if [ -z "${CMXW_KUBE_NAMESPACES:-}" ]; then
  SCRATCH_NS="$(sed -n 's/.*"scratchNamespace"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$ROOT/e2e/fixtures/kube.json" 2>/dev/null | head -1)"
  CMXW_KUBE_NAMESPACES="ade-sandbox${SCRATCH_NS:+,$SCRATCH_NS}"
fi
export CMXW_KUBE_NAMESPACES
case "$AUTH" in
  oidc | local | token | both | off | none) ;;
  *) printf '\ne2e/server: FAIL: E2E_AUTH=%s — want oidc|local|token|both|off|none (api.md §2.1)\n' "$AUTH" >&2
     exit 1 ;;
esac

# The oidc profile's issuer block (WP78). Defaults mirror e2e/lib/topology.ts's, computed once per
# end — the harness's standing convention for the port defaults too. The three knobs are read
# unconditionally and only *used* when E2E_AUTH=oidc, so a stray E2E_OIDC_* on a local run changes
# nothing.
OIDC_ISSUER="${E2E_OIDC_ISSUER:-https://10.10.111.140}"
OIDC_CLIENT_ID="${E2E_OIDC_CLIENT_ID:-cmux-manager-web}"
OIDC_REDIRECT_BASE="${E2E_OIDC_REDIRECT_BASE:-https://10.10.111.144}"
OIDC_CLIENT_SECRET_FILE="${E2E_OIDC_CLIENT_SECRET_FILE:-$HOME/.secrets-cmux-manager-web-oidc-client-secret}"

# The extra auth.oidc keys the profile adds: redirect_base (the registered LB origin the issuer
# accepts, see the Env block), ca_file (the issuer's CA — deploy/freeidp-ca.pem, the same file the
# manifest embeds, so the harness does not invent a second trust path), and client_secret_file.
# Checked here, not left to the binary: an unreadable secret file is a startup failure either way
# (oidcClientSecret reads it lazily and the login dies at the first callback), but a check at the
# harness names the env var that was wrong before a single test runs — the same reasoning as the
# E2E_AUTH validation above. Only the path is ever echoed, never the secret behind it.
OIDC_EXTRA=""
if [ "$AUTH" = "oidc" ]; then
  [ -r "$OIDC_CLIENT_SECRET_FILE" ] || {
    printf '\ne2e/server: FAIL: E2E_AUTH=oidc but E2E_OIDC_CLIENT_SECRET_FILE=%s is not readable —\n' \
      "$OIDC_CLIENT_SECRET_FILE" >&2
    printf 'e2e/server: FAIL: the freeidp client secret file must exist and be readable (mode 0600)\n' >&2
    exit 1
  }
  OIDC_EXTRA="    redirect_base:  ${OIDC_REDIRECT_BASE}
    ca_file:          ${ROOT}/deploy/freeidp-ca.pem
    client_secret_file: ${OIDC_CLIENT_SECRET_FILE}"
fi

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
# the token match cannot tell the two instances apart, and it should not have to. WP78's third
# profile (E2E_AUTH=oidc) joins the same convention: the entries start sequentially, so by the time
# either the off or the oidc instance runs §0, the servers before it are live siblings, and both
# run report-only. "Leaked" for this checkout now means *outlived a finished run* — which is
# exactly what the Makefile's postflight reap judges, and unchanged for the crash-restart case: an
# entry that dies and is restarted re-runs §0 in kill mode and its siblings are collateral, the
# same rare loud failure either of the two entries already had.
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

# The oidc profile publishes its scratch dir at a fixed pointer (see the Env block above): the spec
# running against this instance reads cmxweb.log through it and names the F58 cutter line in its
# own failure text. Best effort — a failed write costs the spec its log lookup and nothing more,
# so the `|| true` is deliberate.
if [ "$AUTH" = "oidc" ]; then
  printf '%s\n' "$SCRATCH" >"${TMPDIR:-/tmp}/cmxweb-e2e-oidc-scratch" 2>/dev/null || true
fi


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
#   auth.mode is `$E2E_AUTH` (default local), and the manifest's oidc stops being the only value —
#     the legs log in through the API, and the credentials come from the cmux-manager-web-auth
#     Secret the fixtures seed (main.go's WP8 seeding path). WP50 made it a knob because the second
#     profile is auth.mode: off: the app group serves the SPA unauthenticated and the login *form*
#     becomes fillable in a browser (matrix G4). WP78 made the third profile auth.mode: oidc — the
#     mode the manifest itself names — and then the auth block stops being one line's worth of
#     difference: the oidc profile additionally writes redirect_base, ca_file, and
#     client_secret_file below (the `$OIDC_EXTRA` block assembled at the top of the script), and
#     issuer/client_id become env-parameterised so a run can point the profile at another issuer.
#     Everything else in the block is identical between profiles — same fixtures, same lease dir
#     shape, same seeded Secret.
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
    issuer:       ${OIDC_ISSUER}
    client_id:    ${OIDC_CLIENT_ID}
${OIDC_EXTRA}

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

# The fake kube's URL, published at a fixed pointer for the specs that read the fake's store
# directly (26-session-patch-lands: the app's own routes never expose spec.replicas or the
# annotations, so a PATCH leg's read-back is the fake's store and nothing else). Same shape
# and same best-effort contract as the oidc scratch pointer above: a failed write costs the
# spec its read-back and nothing more.
#
# ONLY the local profile writes it. The three webServer entries start sequentially and share the
# path, so an ungated write means the LAST starter (oidc, E2E_PORT+2) wins — and the spec's port
# guard (BASE_URL's port, i.e. the local server's) then rejects the pointer and every read-back
# assertion skips vacuously. A pointer the guard will refuse is worse than no pointer: the leg
# looks green having asserted nothing. The gate also renews the pointer on the reuse path —
# reuseExistingServer=1 skips the start, but this line runs only on a start, so a stale pointer
# from an earlier run on another port survives; the spec's port guard is still the backstop.
if [ "$AUTH" = "local" ]; then
  printf '%s\n%s\n' "$PORT" "$KUBE_URL" >"${TMPDIR:-/tmp}/cmxweb-e2e-kube-url" 2>/dev/null || true
fi

# ——— 4. block —————————————————————————————————————————————————————————————————————————
# `wait` keeps the script alive exactly as long as the server is, so a caller that backgrounds this
# script can kill it and take the server with it. Playwright's webServer relies on exactly this: it
# sends SIGTERM to the command it started, the INT/TERM trap runs cleanup, and cleanup kills each
# recorded job's whole process group — which is the part that used to leak.
wait "$CMXWEB_PID" || true
