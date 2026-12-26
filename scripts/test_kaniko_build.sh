#!/usr/bin/env bash
# scripts/test_kaniko_build.sh — the stub-kubectl harness for scripts/kaniko-build.sh.
#
# WP98, wave 39. F78, the entry this suite exists for:
#
#   Makefile's `scripts-test:` is one line — the gen-licenses.py suite — and it is
#   the only script in scripts/ with any automated coverage. So `make -s lint`
#   exiting 0 carries no information about a change to kaniko-build.sh, which is
#   exactly what WP94 (the F77 fix) shipped. The F77 guard's only evidence was a
#   manual mutation test an agent ran and reported.
#
# `make shell-test` runs this; `make -s lint` includes it alongside scripts-test.
#
# What the suite grades:
#
#   1. Every scripts/*.sh parses (bash -n). F78's complaint was that lint neither
#      executes nor even *parses* kaniko-build.sh; this makes the parse graded —
#      cheap, and it names the offending file. It is not, on its own, a test.
#   2. Empty NODE  → exit 1 and the `FAIL: NODE resolved empty` line on stderr.
#   3. Whitespace-only NODE (`NODE="  "`) → same: the guard strips whitespace
#      before testing, and this case is what keeps the strip from regressing.
#   4. NODE unset, stub's jsonpath returns a node → exit 0, the submitted manifest
#      carries `nodeName: <node>`, and the stub records that it *was* consulted.
#   5. NODE set explicitly → exit 0, the manifest carries the explicit node, and the
#      stub records it was *never* consulted for the node (the ${NODE:-…}
#      short-circuit), even though the stub would answer a different one.
#   6. The stub self-tests: scanning ALL arguments — not just $1 — and teeing its
#      stdin to the capture file.
#   7. F127's stale-Job guard, in its three worlds (STUB_JOB_STATE): a *finished* Job
#      of the same name is deleted before the new one is submitted; a *running* one
#      makes the script exit 1 naming the Job, with no delete and no apply; and no Job
#      at all means neither call happens. Case 7b is the one that matters — it is the
#      mutation target for the guard, and it is what stops a re-run from killing a build
#      in flight and then reporting success for it.
#
# Why case 6 is load-bearing. The real invocations are `kubectl -n ade-sandbox get
# pod …` and `kubectl apply -f -`, so $1 is `-n` or `apply`. An earlier harness's
# stub tested `"$1" = "get"`: every guard case then saw *empty* output from the
# stub — derivation and empty-override were indistinguishable — and both earlier
# guard tests passed by coincidence. Case 6 is the standing answer: invoke the stub
# the way the script does and require it to answer `k8s-ctrl`. A $1-only stub prints
# nothing here and this case fails, even though cases 2–5 could still pass on it.
#
# Why the stub tees stdin. kaniko-build.sh:84 is `cat <<YAML | kubectl apply -f -`
# — the manifest goes to the stub's stdin, it is not printed — so the stub writes
# what it reads to $STUB_CAPTURE. Without that the nodeName assertions have nothing
# to read, which is how the target once got "verified" by running it twice and
# creating two real Jobs.
#
# Two knobs, both for the mutation discipline this register keeps citing (a check
# is only real if you can make it fail on purpose):
#
#   WP98_SCRIPT=/path  run the suite against a copy of kaniko-build.sh (e.g. one
#                      with the guard removed) instead of scripts/kaniko-build.sh.
#   WP98_STUB_OVERRIDE=/path  use this file as the stub instead of the generated
#                      one (e.g. the historical $1-only stub), to prove the tests
#                      fail when the *stub* regresses.
#
# The harness runs the script under `env -i` with a minimal environment: the stub
# directory first on PATH, CONTEXT pinned to the pod-side PVC root (so the repo-path
# derivation branch can't decide the case), VERSION/COMMIT pinned (so git never runs,
# and a mutated copy outside the repo behaves identically). Stdlib-free by design:
# bash + coreutils only, no pytest, matching scripts-test's no-Python-manifest rule.

set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SCRIPT_UNDER_TEST="${WP98_SCRIPT:-$REPO_ROOT/scripts/kaniko-build.sh}"

TMP="$(mktemp -d "${TMPDIR:-/tmp}/wp98-shell-test.XXXXXX")"
trap 'rm -rf "$TMP"' EXIT

# ---- the stub ------------------------------------------------------------------------

STUB_DIR="$TMP/bin"
mkdir -p "$STUB_DIR"
if [ -n "${WP98_STUB_OVERRIDE:-}" ]; then
  cp "$WP98_STUB_OVERRIDE" "$STUB_DIR/kubectl"
else
  cat > "$STUB_DIR/kubectl" <<'STUB'
#!/usr/bin/env bash
# Stub kubectl, written by scripts/test_kaniko_build.sh.
#
# Finds the verb by scanning ALL arguments against the set of verbs this stub
# knows: the real invocations lead with `-n ade-sandbox`, so $1 is `-n` and $2 is
# the namespace's *value* — neither is the verb. (The bug this exists to dodge: a
# $1-only stub saw empty output for every guard case, and the guard tests passed
# on it.)
verb=""
for a in "$@"; do
  case "$a" in
    get|apply|wait|logs|delete|create) verb="$a"; break ;;
  esac
done
sub=""
prev=""
for a in "$@"; do
  [ "$prev" = "$verb" ] && { sub="$a"; break; }
  prev="$a"
done

printf '%s\n' "$*" >> "$STUB_CALLLOG"

case "$verb" in
  apply)
    # kaniko-build.sh pipes the manifest in on stdin; tee it so the harness
    # has the submitted manifest to assert against.
    tee "$STUB_CAPTURE" > /dev/null
    ;;
  delete)
    # F127's stale-Job delete. Exiting 0 is the whole contract; the generic
    # calllog line above is what the assertions read.
    exit 0
    ;;
  wait)
    # The F79 diagnostic path: the Makefile's push-local runs this under set -eu
    # and dumps events when it fails. Driven end-to-end ad hoc against `make
    # push-local`; the hook lives here so the stub covers it, not silently.
    exit "${STUB_WAIT_RC:-0}"
    ;;
  get)
    case "$sub" in
      pod)    printf '%s' "${STUB_NODE:-}" ;;
      events) printf '%s\n' "${STUB_EVENTS:-}" ;;
      job|job/*)
        # F127's guard asks the same question twice: `get job/<name>` for
        # existence, and the same call with -o jsonpath={.status.active} for
        # "is a build in flight". The `job/*` arm is not decoration — the script
        # quotes the resource as one argument, so $sub arrives as the whole
        # `job/cmxweb-kaniko-x` string, and a `job)`-only arm falls through to
        # "unhandled" and exits 0, which reads as "the Job exists" in every world.
        # STUB_JOB_STATE picks the world:
        #   missing — no Job by that name (the default; exit 1 is "not found")
        #   stale   — a finished Job: exists, status.active empty
        #   running — status.active=1, so the script must refuse
        case "${STUB_JOB_STATE:-missing}" in
          missing) exit 1 ;;
          stale)   printf '%s' "" ;;
          running) printf '%s' "1" ;;
          *)       printf 'stub: unknown STUB_JOB_STATE=%s\n' "$STUB_JOB_STATE" >&2; exit 1 ;;
        esac
        ;;
      *)      printf 'stub: unhandled get %s\n' "$sub" >&2 ;;
    esac
    ;;
  *)
    printf 'stub: unhandled verb %s\n' "$verb" >&2
    ;;
esac
STUB
fi
chmod +x "$STUB_DIR/kubectl"

# ---- tiny assertion framework ---------------------------------------------------------

PASS=0
FAIL=0
ok()  { PASS=$((PASS + 1)); printf 'ok   %s\n' "$1"; }
bad() { FAIL=$((FAIL + 1)); printf 'FAIL %s\n       %s\n' "$1" "$2"; }

MANIFEST="$TMP/manifest.yaml"
CALLLOG="$TMP/calllog"

# run_kaniko <node|__unset__> <stub-node>
# Runs the script under test with the stub first on PATH. NODE is the environment
# override (empty string means unset); stub-node is what the stub answers with for
# `-o jsonpath={.spec.nodeName}`. Sets RC, and leaves OUT/ERR/MANIFEST/CALLLOG as files.
run_kaniko() {
  local node="${1-__unset__}" stub_node="$2"
  : > "$MANIFEST"
  : > "$CALLLOG"
  local -a envs=(
    env -i
    PATH="$STUB_DIR:/usr/bin:/bin"
    CONTEXT=/workspace/src
    # TAG pinned so the Job name is a known string for the F127 cases to assert
    # against; without it the script's own commit-scoped default would run git in
    # whatever directory the harness was started from.
    TAG=v98-test
    VERSION=v98.0.0-test
    COMMIT="$(printf '%040d' 998)"
    STUB_CAPTURE="$MANIFEST"
    STUB_CALLLOG="$CALLLOG"
    STUB_NODE="$stub_node"
    STUB_JOB_STATE="${STUB_JOB_STATE:-missing}"
  )
  [ "$node" = "__unset__" ] || envs+=(NODE="$node")
  RC=0
  "${envs[@]}" bash "$SCRIPT_UNDER_TEST" > "$TMP/out" 2> "$TMP/err" || RC=$?
}

# ---- 1. every scripts/*.sh parses ------------------------------------------------------

for f in "$REPO_ROOT"/scripts/*.sh; do
  name="$(basename "$f")"
  if err="$(bash -n "$f" 2>&1)"; then
    ok "bash -n scripts/$name"
  else
    bad "bash -n scripts/$name" "$err"
  fi
done

# ---- 2. empty NODE -----------------------------------------------------------------------

run_kaniko __unset__ ""
if [ "$RC" -eq 1 ] && grep -q '^FAIL: NODE resolved empty' "$TMP/err"; then
  ok "empty NODE: exit 1 and the FAIL line on stderr"
else
  bad "empty NODE: exit 1 and the FAIL line on stderr" \
      "rc=$RC; stderr tail: $(tail -n 1 "$TMP/err" 2>/dev/null)"
fi

# ---- 3. whitespace-only NODE --------------------------------------------------------------

run_kaniko "   " ""
if [ "$RC" -eq 1 ] && grep -q '^FAIL: NODE resolved empty' "$TMP/err"; then
  ok "whitespace NODE: exit 1 and the FAIL line on stderr"
else
  bad "whitespace NODE: exit 1 and the FAIL line on stderr" \
      "rc=$RC; stderr tail: $(tail -n 1 "$TMP/err" 2>/dev/null)"
fi

# ---- 4. derived NODE (stub answers a node) ------------------------------------------------

run_kaniko __unset__ "k8s-ctrl"
if [ "$RC" -eq 0 ] \
   && grep -q '^      nodeName: k8s-ctrl$' "$MANIFEST" \
   && grep -q 'get pod cmux-dev-0' "$CALLLOG"; then
  ok "derived NODE: exit 0, nodeName: k8s-ctrl in the manifest, stub consulted"
else
  bad "derived NODE: exit 0, nodeName: k8s-ctrl in the manifest, stub consulted" \
      "rc=$RC; manifest has $(grep -c 'nodeName:' "$MANIFEST") nodeName line(s); \
       calllog $(grep -c 'get pod' "$CALLLOG") get-pod call(s)"
fi

# ---- 5. explicit NODE (stub would answer a different one) -----------------------------------

run_kaniko "k8s-ctrl" "other-node"
if [ "$RC" -eq 0 ] \
   && grep -q '^      nodeName: k8s-ctrl$' "$MANIFEST" \
   && ! grep -q 'get pod' "$CALLLOG"; then
  ok "explicit NODE: exit 0, nodeName: k8s-ctrl, stub never consulted for the node"
else
  bad "explicit NODE: exit 0, nodeName: k8s-ctrl, stub never consulted for the node" \
      "rc=$RC; manifest nodeName: $(grep 'nodeName:' "$MANIFEST" | head -1); \
       calllog $(grep -c 'get pod' "$CALLLOG") get-pod call(s)"
fi

# ---- 6a. stub self-test: it scans all arguments, not just $1 ------------------------------

if stub_out="$(STUB_NODE=k8s-ctrl STUB_CAPTURE=/dev/null STUB_CALLLOG="$TMP/calllog2" \
      "$STUB_DIR/kubectl" -n ade-sandbox get pod cmux-dev-0 \
      -o jsonpath='{.spec.nodeName}')" && [ "$stub_out" = "k8s-ctrl" ]; then
  ok "stub self-test: -n … get pod … answers with the node (not just \$1)"
else
  bad "stub self-test: -n … get pod … answers with the node (not just \$1)" \
      "stub returned '${stub_out-}' — a \$1-only stub returns empty here, and every \
       guard case above passes on it by coincidence"
fi

# ---- 6b. stub self-test: it tees stdin -----------------------------------------------------

printf 'nodeName: probe-stdin\n' > "$TMP/probe-in"
if STUB_CAPTURE="$TMP/probe-out" STUB_CALLLOG="$TMP/calllog" \
     "$STUB_DIR/kubectl" apply -f - < "$TMP/probe-in" \
   && grep -q 'nodeName: probe-stdin' "$TMP/probe-out" 2>/dev/null; then
  ok "stub self-test: apply tees stdin to the capture file"
else
  bad "stub self-test: apply tees stdin to the capture file" \
      "the manifest piped to kubectl went nowhere — the nodeName assertions \
       would have nothing to read"
fi

# ---- 6c. stub hooks the F79 diagnostics need: wait + get events ----------------------------

RC=0
STUB_WAIT_RC=1 STUB_CAPTURE=/dev/null STUB_CALLLOG="$TMP/calllog" \
  "$STUB_DIR/kubectl" -n ade-sandbox wait --for=condition=complete job/x --timeout=1s || RC=$?
STUB_EVENTS="probe-event" STUB_CAPTURE=/dev/null STUB_CALLLOG="$TMP/calllog" \
  "$STUB_DIR/kubectl" -n ade-sandbox get events --sort-by=.lastTimestamp > "$TMP/events-out" 2>&1
if [ "$RC" -eq 1 ] && grep -q '^probe-event$' "$TMP/events-out"; then
  ok "stub self-test: wait exits STUB_WAIT_RC; get events prints STUB_EVENTS"
else
  bad "stub self-test: wait exits STUB_WAIT_RC; get events prints STUB_EVENTS" \
      "wait rc=$RC, events output: $(head -n 1 "$TMP/events-out") — the F79 harness \
       (and make push-local's diagnostic path) cannot be staged against this stub"
fi

# ---- 7. F127's stale-Job guard --------------------------------------------------------------

# The Job name is fixed by the TAG run_kaniko pins, so every assertion below can name it.
JOB_NAME="cmxweb-kaniko-v98-test"

# 7a. a *finished* Job of the same name is deleted, and the new one is submitted anyway.
STUB_JOB_STATE=stale
run_kaniko "k8s-ctrl" "k8s-ctrl"
if [ "$RC" -eq 0 ] \
   && grep -q "^      nodeName: k8s-ctrl\$" "$MANIFEST" \
   && grep -q "delete job/${JOB_NAME}" "$CALLLOG" \
   && grep -q "get job/${JOB_NAME}" "$CALLLOG"; then
  ok "stale Job: deleted before submit, manifest still applied"
else
  bad "stale Job: deleted before submit, manifest still applied" \
      "rc=$RC; manifest nodeName lines=$(grep -c 'nodeName:' "$MANIFEST"); \
       calllog=$(tr '\n' '|' < "$CALLLOG")"
fi

# 7b. a *running* Job is refused: exit 1, the Job named on stderr, and neither a delete
#     nor an apply. This is the mutation target — drop the guard and this case fails,
#     because the script would delete a build in flight and report success for it.
STUB_JOB_STATE=running
run_kaniko "k8s-ctrl" "k8s-ctrl"
if [ "$RC" -eq 1 ] \
   && grep -q "^FAIL: job/${JOB_NAME} .* still running" "$TMP/err" \
   && ! grep -q "delete job" "$CALLLOG" \
   && ! grep -q "apply" "$CALLLOG"; then
  ok "running Job: exit 1 naming it, no delete, no apply"
else
  bad "running Job: exit 1 naming it, no delete, no apply" \
      "rc=$RC; stderr=$(tail -n 1 "$TMP/err"); calllog=$(tr '\n' '|' < "$CALLLOG")"
fi

# 7c. no Job at all: the name is consulted and nothing is deleted.
STUB_JOB_STATE=missing
run_kaniko "k8s-ctrl" "k8s-ctrl"
if [ "$RC" -eq 0 ] \
   && grep -q "get job/${JOB_NAME}" "$CALLLOG" \
   && ! grep -q "delete job" "$CALLLOG"; then
  ok "absent Job: consulted, nothing deleted, manifest applied"
else
  bad "absent Job: consulted, nothing deleted, manifest applied" \
      "rc=$RC; calllog=$(tr '\n' '|' < "$CALLLOG")"
fi
unset STUB_JOB_STATE

# ---- summary ------------------------------------------------------------------------------

printf '\nshell-test: %d passed, %d failed (script under test: %s)\n' \
  "$PASS" "$FAIL" "$SCRIPT_UNDER_TEST"
[ "$FAIL" -eq 0 ] || exit 1