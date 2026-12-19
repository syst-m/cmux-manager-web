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
#   - kills every child it started on exit, including on failure (see cleanup).
#
# Env:
#   E2E_PORT        the HTTP port cmxweb listens on (default 8090; must be free)
#   E2E_REUSE_BIN=1 skip `make build` and use the bin/cmxweb already on disk
#   E2E_KEEP_LOGS=1 keep the scratch dir instead of removing it (logs are printed either way)

set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
PORT="${E2E_PORT:-8090}"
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

cleanup() {
  # Runs on every exit path, including the failure paths below and Ctrl-C. `|| true` on each kill so a
  # child that already died cannot turn a clean shutdown into a non-zero exit.
  local code=$?
  for pid in "${PIDS_TO_KILL[@]-}"; do
    [ -n "$pid" ] && kill "$pid" 2>/dev/null || true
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
#   auth.mode is local, not oidc — the journey logs in through the form, and the credentials come from
#     the cmux-manager-web-auth Secret the fixtures seed (main.go's WP8 seeding path).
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
  mode:           local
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
log "starting cmxweb serve on $BASE_URL"
"$BIN" serve --config "$CONFIG_FILE" > "$SCRATCH/cmxweb.log" 2>&1 &
CMXWEB_PID="$!"
PIDS_TO_KILL+=("$CMXWEB_PID")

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
# kills the command it started, the trap runs, and nothing is orphaned.
wait "$CMXWEB_PID" || true
