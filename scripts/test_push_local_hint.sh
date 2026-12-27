#!/usr/bin/env bash
# scripts/test_push_local_hint.sh — runs `make push-local`'s recipe against a stub kubectl and
# grades the OUTPUT, in particular the closing hint an operator reads after a build.
#
# `make push-local-test`; joined to `make -s lint` the way scripts-test:, shell-test: and
# deploy-test: are — fail, not warn.
#
# ---- why this suite exists, in one paragraph ----------------------------------------------
#
# cb16cdc (`wp-deploy-detect`'s rewrite of the hint) left the second and third `echo` of the
# four-line hint ending in a bare `\` instead of `; \`. Make's continuation is line-folding, not
# a statement boundary, so the shell folded those two into the echo above them and `echo` became
# an *argument* of it. The hint printed:
#
#     make deploy && make verify   (exit 0 = workload converged)
#                                   whether 00-rbac.yaml also lands depends on what the echo   authorizer says …
#
# — two literal `echo` tokens and runs of stray whitespace, in the one place an operator reads to
# learn what to do next. `make -s lint` was green on that tree: test_deploy.sh and
# test_kaniko_build.sh both stub kubectl *around scripts/*.sh*, and neither of them ever
# executed a Makefile recipe. The prose existed in the tree and nothing ran it.
#
# ---- why the gate grades output and not source -------------------------------------------
#
# The obvious fix is a grep over the Makefile for `echo "…" \` lines missing their `;`. That is
# the weaker gate, and this repo already paid for knowing it: test_deploy.sh's case 12 is exactly
# such a source-text gate (it pins a stale phrase in prose) and it was green throughout. Two
# reasons it would not have caught this and does not:
#
#   1. The defect is not in the text, it is in what the text *evaluates to*. `echo "a" \` and
#      `echo "a"; \` are one character apart in source and a whole folded line apart in output.
#      A source gate has to model make's continuation rules to say anything, and then it is a
#      second, weaker implementation of the thing being graded.
#   2. A source gate is satisfied by the fix and by nothing else — it cannot tell whether the
#      recipe still runs at all, still prints the digest, or still reaches the hint. This suite
#      runs the recipe and looks at the result.
#
# The precedent for the shape is `coverage-check`'s docblock: a *wrong generator* produces a
# stale-but-self-consistent artefact that passes a diff forever, which is why the generator's
# own suite runs first. Same lesson here in its deploy-target form — grade the artefact
# (the captured stdout), not the source that produced it.
#
# ---- what is exercised --------------------------------------------------------------------
#
# The real `make push-local`, not a copy of its echo lines. `push-local` depends on `kaniko-job`,
# which runs scripts/kaniko-build.sh, which needs a cluster; so PATH is pointed at a stub kubectl
# that answers every call the recipe and the script make:
#
#   get pod cmux-dev-0 -o jsonpath=…   → a node name (kaniko-build.sh's F77 derivation)
#   get job/<name>                     → NotFound, so no delete path is taken
#   apply -f -                         → the Job YAML is captured off stdin, then accepted
#   wait --for=condition=complete      → success
#   logs job/<name>                    → a kaniko push line carrying a fixed 64-hex digest
#
# VERSION/TAG/COMMIT/NODE/CMXW_IMAGE are pinned on the make command line, so the Job name, the
# node, the image ref and the digest in the hint are all known constants and the expected output
# can be written out literally. Nothing touches the network, a cluster, or the git history.
#
# Two knobs, both for the mutation discipline this register keeps citing (a check is only real if
# you can make it fail on purpose):
#
#   PUSHLOCAL_MAKEFILE=/path  run `make -f /path push-local` instead of the repo's Makefile —
#                              point it at a copy with a `;` deleted to prove the suite is red on
#                              the unfixed tree.
#   PUSHLOCAL_STUB_OVERRIDE=/path  use this file as the stub kubectl instead of the generated
#                              one (the historical $1-only stub), to prove the harness cannot
#                              pass on a stub that answers nothing.
#
# Stdlib-free by design: bash + coreutils only, matching scripts-test's no-Python rule and the
# other two shell suites.

set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
MAKEFILE_UNDER_TEST="${PUSHLOCAL_MAKEFILE:-$REPO_ROOT/Makefile}"

TMP="$(mktemp -d "${TMPDIR:-/tmp}/push-local-hint-test.XXXXXX")"
trap 'rm -rf "$TMP"' EXIT

# ---- the constants the recipe will print --------------------------------------------------

STUB_NODE="hint-test-node"
STUB_IMAGE="10.10.111.134:5000/ade-sandbox/cmux-manager-web"
STUB_TAG="wp-hint-test"
STUB_COMMIT="0000000000000000000000000000000000000000"
STUB_DIGEST="sha256:1b4ec2cca6e51df2d7ad57884ac2c340dfbcc9bd5701df4c73a5af0e4c7931ca"

# ---- the stub -----------------------------------------------------------------------------

STUB_DIR="$TMP/bin"
mkdir -p "$STUB_DIR"
if [ -n "${PUSHLOCAL_STUB_OVERRIDE:-}" ]; then
  cp "$PUSHLOCAL_STUB_OVERRIDE" "$STUB_DIR/kubectl"
  chmod +x "$STUB_DIR/kubectl"
else
cat > "$STUB_DIR/kubectl" <<'STUB'
#!/usr/bin/env bash
# Stub kubectl, written by scripts/test_push_local_hint.sh.
#
# Finds the verb by scanning ALL arguments — $1 is `-n` in every call the recipe and
# kaniko-build.sh make, so a $1-only stub answers nothing and every case below passes by
# coincidence. This is the same lesson the kaniko suite's case 6 and deploy.sh's case 10 pay
# for; the third suite to repeat it.
verb=""
for a in "$@"; do
  case "$a" in
    get|apply|wait|delete|logs|auth) verb="$a"; break ;;
  esac
done
sub=""
prev=""
for a in "$@"; do
  [ "$prev" = "$verb" ] && { sub="$a"; break; }
  prev="$a"
done
printf '%s\n' "$*" >> "${STUB_CALLLOG:-/dev/null}"

case "$verb" in
  get)
    case "$sub" in
      pod)  printf '%s\n' "${STUB_NODE:-hint-test-node}" ;;
      job*) printf 'Error from server (NotFound): jobs.batch "%s" not found\n' "${sub#job/}" >&2
            exit 1 ;;
      events) : ;;
      *) printf 'stub: unhandled get %s\n' "$sub" >&2; exit 1 ;;
    esac
    ;;
  apply)
    # kaniko-build.sh pipes the Job YAML in on stdin; capture it so the harness can prove the
    # recipe really ran the build path rather than skipping it.
    cat > "${STUB_CAPTURE:-/dev/null}"
    printf 'job.batch/hint-test created\n'
    ;;
  wait)  : ;;
  logs)  printf '  [0003.21] INFO pushing to registry\n'
         printf 'Pushed %s@%s: wp-hint-test\n' "10.10.111.134:5000/ade-sandbox/cmux-manager-web" \
                "sha256:1b4ec2cca6e51df2d7ad57884ac2c340dfbcc9bd5701df4c73a5af0e4c7931ca" ;;
  *) printf 'stub: unhandled %s\n' "$verb" >&2; exit 1 ;;
esac
STUB
fi
chmod +x "$STUB_DIR/kubectl"

CALLLOG="$TMP/kubectl-calls"
CAPTURE="$TMP/kaniko-job.yaml"
: > "$CALLLOG"

# ---- run the recipe ----------------------------------------------------------------------

OUT="$TMP/push-local.out"
RC=0
PATH="$STUB_DIR:$PATH" STUB_CALLLOG="$CALLLOG" STUB_CAPTURE="$CAPTURE" STUB_NODE="$STUB_NODE" \
  make -s -f "$MAKEFILE_UNDER_TEST" push-local \
       VERSION="$STUB_TAG" TAG="$STUB_TAG" COMMIT="$STUB_COMMIT" \
       NODE="$STUB_NODE" CMXW_IMAGE="$STUB_IMAGE" \
  > "$OUT" 2>&1 || RC=$?

# ---- assertions ---------------------------------------------------------------------------

PASS=0
FAIL=0
ok()  { PASS=$((PASS + 1)); printf 'ok   %s\n' "$1"; }
bad() { FAIL=$((FAIL + 1)); printf 'FAIL %s\n       %s\n' "$1" "$2"; }

tail3() { tail -n 3 "$OUT" | tr '\n' '|'; }

# 1. the target itself succeeds. Everything below is meaningless if it did not.
if [ "$RC" -eq 0 ]; then
  ok "make push-local exits 0 under the stub kubectl"
else
  bad "make push-local exits 0 under the stub kubectl" "rc=$RC; tail: $(tail3)"
fi

# 2. the stub really answered: the Job went to `apply` on stdin, and it carries the node. NODE is
#    pinned on the command line (hermetic, and it keeps the stub's `get pod` out of the equation),
#    so what is graded here is that the build path ran and its manifest reached the stub — without
#    this the suite could "pass" on a make that never ran the recipe, which is the standing answer
#    to the stub-that-answers-nothing failure the kaniko and deploy suites both document.
if grep -q 'nodeName: '"$STUB_NODE" "$CAPTURE" 2>/dev/null \
   && grep -q 'apply -f -' "$CALLLOG" 2>/dev/null; then
  ok "the stub was exercised: kaniko Job captured off stdin with nodeName $STUB_NODE"
else
  bad "the stub was exercised: kaniko Job captured off stdin with nodeName $STUB_NODE" \
      "captured: $(cat "$CAPTURE" 2>/dev/null | tr '\n' '|' | head -c 300); calls: $(tr '\n' '|' < "$CALLLOG")"
fi

# 3. the digest is parsed off the stub's log line and printed on its own — the runbook's input.
if grep -qxF "$STUB_DIGEST" "$OUT"; then
  ok "the job's digest is parsed and printed on its own line"
else
  bad "the job's digest is parsed and printed on its own line" "output: $(tail3)"
fi

# 4. THE gate. The hint is eight lines; it must come out as eight lines, byte for byte, in order.
#    Written out literally rather than derived from the Makefile: deriving it would mean parsing
#    the recipe, which is the source-text gate this suite exists to not be.
cat > "$TMP/hint.expected" <<EOF
next, in this order — render-check grades against COMMITTED state, so it runs last:
  make render CMXW_IMAGE=$STUB_IMAGE CMXW_IMAGE_DIGEST=$STUB_DIGEST
  git add -A && git commit
  make render-check CMXW_IMAGE=$STUB_IMAGE CMXW_IMAGE_DIGEST=$STUB_DIGEST
  make deploy && make verify   (exit 0 = workload converged)
                                whether 00-rbac.yaml also lands depends on what the
                                authorizer says for the identity in use; where this
                                identity is refused, 'make deploy-rbac' is the step
EOF

# The last eight lines of the run ARE the hint, so count and order are both graded — a folded
# continuation is seven lines, and a hint that lost a line entirely is caught the same way.
tail -n 8 "$OUT" > "$TMP/hint.actual"
if diff -u "$TMP/hint.expected" "$TMP/hint.actual" > "$TMP/hint.diff"; then
  ok "the closing hint is eight separate lines, in order, byte for byte"
else
  bad "the closing hint is eight separate lines, in order, byte for byte" \
      "$(head -n 20 "$TMP/hint.diff" | tr '\n' '|')"
fi

# 5. The general half of the assertion: no `echo` token anywhere in the output. This is what
#    catches a fold this suite did not predict — any recipe line whose `;` went missing turns its
#    own `echo` into an argument of the line above, and `echo` then appears mid-line in stdout.
#    The other suites cannot see this at all because they never run a Makefile recipe.
# grep's exit status is 1 for "no match", which is the pass here — so the status is discarded
# (`|| true`), not folded into the condition the way an earlier draft did. Under `set -e` a bare
# `if grep …` is fine, but assigning it in a condition is how the first draft of this check
# reported a clean run as a failure.
echo_token="$(grep -nE '(^|[[:space:]])echo([[:space:]]|$)' "$OUT" || true)"
if [ -z "$echo_token" ]; then
  ok "no folded \`echo\` token in the target's output"
else
  bad "no folded \`echo\` token in the target's output" "$(printf '%s' "$echo_token" | tr '\n' '|')"
fi

# 6. The hint's four steps name the targets the repo actually has. Cheap, and it is the one part
#    of the hint that a typo would make an operator run something that does not exist.
missing=""
for t in render render-check deploy verify deploy-rbac; do
  grep -qE "^${t}:" "$MAKEFILE_UNDER_TEST" || missing="$missing $t"
done
if [ -z "$missing" ]; then
  ok "every target the hint names exists in the Makefile"
else
  bad "every target the hint names exists in the Makefile" "no rule for:$missing"
fi

# ---- summary -----------------------------------------------------------------------------

printf '\npush-local-test: %d passed, %d failed (makefile under test: %s)\n' \
  "$PASS" "$FAIL" "$MAKEFILE_UNDER_TEST"
[ "$FAIL" -eq 0 ] || exit 1