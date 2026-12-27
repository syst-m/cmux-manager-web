#!/usr/bin/env bash
# scripts/test_deploy.sh — the stub-kubectl harness for scripts/deploy.sh.
#
# Why this suite exists
# ---------------------
# scripts/deploy.sh holds `make deploy`'s capability detection: dry-run each document against the
# server, apply what the authorizer allows, exclude what it refuses for THIS identity, and report
# the API's own answer. Detection has two directions and only one of them occurs on this box —
# a namespace-scoped identity can never reach the "yes" branch against a real cluster — so a
# detection path tested only against the live cluster is a path whose *other* half has never been
# executed. That is the lesson scripts/test_kaniko_build.sh already paid for (F78: "a check nobody
# runs"), and F96's untested `go test ./...` is the same defect one package over. So both
# directions are driven here, against a stub `kubectl` on PATH, the way kaniko-build.sh is.
#
# What the suite grades:
#
#   1. scripts/deploy.sh and this file parse (bash -n).
#   2. Detection says YES everywhere -> 00-rbac.yaml is applied FOR REAL. `make deploy` is not
#      permanently unable to do the RBAC half; a cluster-admin context gets the whole deploy from
#      one target.
#   3. Detection says NO (Forbidden) -> the document is excluded, the run still exits 0, the five
#      workload files are applied anyway, and the API's OWN message — the lines naming the
#      permissions the caller does not hold — is in the output. Requirement 3 of the brief, and
#      the reason a generic "needs cluster-admin" would be worse.
#   4. Case 3 + DEPLOY_RBAC_REQUIRED=1 -> exit 1. The flag's meaning is preserved, not silently
#      redefined: F135 measured this combination exiting 1 under a namespace-scoped identity.
#   5. Detection fails with a NON-Forbidden error (`field is immutable`) -> exit 1, because that
#      is a real failure and not a principal mismatch. This is also F128's residual 2: nothing in
#      the target `replace`s a drifted roleRef, and case 9 asserts no `replace` reaches kubectl in
#      ANY world.
#   6. The rule is content-driven, not filename-driven: a *canary* workload file the identity
#      cannot apply is excluded by the same path, with no skip list involved. This is the
#      generalisation the brief asked for — a future manifest needing another hardcoded skip is
#      the regression this case catches.
#   7. A real apply that fails for a non-permission reason (validation) exits 1 and is listed
#      under `failed:` — detection does not swallow a real workload failure.
#   8. DEPLOY_DRY_RUN=1 -> not one real apply reaches the cluster, exit 0, detection still reported.
#   9. Case 12: no file in the repo still claims `00-rbac.yaml` is never applied — the guarantee
#      that went stale in `push-local`'s hint the moment detection landed. A text gate, named as one.
#  10. The stub self-tests (case 6 of the kaniko suite, and for the same reason): it finds the
#      verb by scanning ALL arguments, it distinguishes a detection dry-run from a real apply by
#      scanning ALL arguments, and it answers `get` for the cluster-scoped probe. A $1-only stub
#      makes every case above pass by coincidence — $1 is `-n` or `apply` in every real call.
#
# Knobs (the mutation discipline this register keeps citing — a check is only real if you can make
# it fail on purpose):
#
#   DEPLOY_SCRIPT=/path  run the suite against a copy of deploy.sh (e.g. one with the detection
#                        removed or inverted) instead of scripts/deploy.sh.
#   DEPLOY_STUB_OVERRIDE=/path  use this file as the stub instead of the generated one, to prove
#                        the suite fails when the STUB regresses — the harness's own mutation
#                        target, and the reason case 10 exists.
#
# The harness runs the script under `env -i` with a minimal environment and a fixture
# deploy/ directory, so no real cluster is ever consulted and no real manifest is touched.
# Stdlib-free by design: bash + coreutils only, matching scripts-test's no-Python-manifest rule.

set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SCRIPT_UNDER_TEST="${DEPLOY_SCRIPT:-$REPO_ROOT/scripts/deploy.sh}"

TMP="$(mktemp -d "${TMPDIR:-/tmp}/deploy-test.XXXXXX")"
trap 'rm -rf "$TMP"' EXIT

# ---- the fixture --------------------------------------------------------------------------
# The repo's rendered manifests, copied, plus one canary the real tree does not have. Copying
# (not symlinking, not pointing DEPLOY_DIR at the repo) means a bug in deploy.sh cannot write to
# deploy/plain-yaml/**, which is rendered output owned by `make render`.
FIX="$TMP/deploy"
mkdir -p "$FIX"
cp "$REPO_ROOT"/deploy/plain-yaml/*.yaml "$FIX/"
cat > "$FIX/60-canary.yaml" <<'YAML'
apiVersion: v1
kind: ConfigMap
metadata:
  name: cmux-manager-web-canary
  namespace: ade-sandbox
data:
  note: "a workload file the deploy identity may or may not be allowed to apply"
YAML

# ---- the stub ---------------------------------------------------------------------------

STUB_DIR="$TMP/bin"
mkdir -p "$STUB_DIR"
# DEPLOY_STUB_OVERRIDE=/path — run the suite against a hand-written stub instead of the generated
# one, the way the kaniko suite's WP98_STUB_OVERRIDE does. Its only use is proving the harness
# cannot pass on a bad stub: pointed at a $1-only stub, case 10 below fails, because deploy.sh's
# Certificate wait is `kubectl -n <ns> wait …` and a stub that reads only $1 sees `-n` as the verb
# and answers nothing. The knob exists so that failure is reproducible rather than a claim.
if [ -n "${DEPLOY_STUB_OVERRIDE:-}" ]; then
  cp "$DEPLOY_STUB_OVERRIDE" "$STUB_DIR/kubectl"
  chmod +x "$STUB_DIR/kubectl"
else
cat > "$STUB_DIR/kubectl" <<'STUB'
#!/usr/bin/env bash
# Stub kubectl, written by scripts/test_deploy.sh.
#
# The authorizer's answer for a refused document, verbatim in shape from the live cluster
# (2026-12-27): a Forbidden line, then the privilege-escalation detail naming the permissions the
# caller does not hold. Held in a variable rather than inlined into ${VAR:-default} — a multi-line
# default with escaped quotes inside a parameter expansion is a quoting trap, and the trap makes
# the stub fail on EVERY call, which reads as "deploy.sh is broken" rather than "the stub is".
DENY_MSG_DEFAULT='Error from server (Forbidden): error when creating "00-rbac.yaml": clusterroles.rbac.authorization.k8s.io "cmux-manager-web-namespaced" is forbidden: user "system:serviceaccount:ade-sandbox:cmux-dev" (groups=["system:serviceaccounts"]) is attempting to grant RBAC permissions not currently held:
{APIGroups:[""], Resources:["configmaps"], Verbs:["get" "list" "watch"]}
{APIGroups:[""], Resources:["pods/exec"], Verbs:["create"]}'
#
# Finds the verb by scanning ALL arguments: every real invocation here leads with `-n
# ade-sandbox`, so $1 is `-n` and $2 is a namespace VALUE — a $1-only stub sees no verb at all
# and answers nothing, which is how the earlier kaniko harness's guard tests passed by
# coincidence. Same lesson, second script.
verb=""
for a in "$@"; do
  case "$a" in
    get|apply|wait|delete|auth) verb="$a"; break ;;
  esac
done
sub=""
prev=""
for a in "$@"; do
  [ "$prev" = "$verb" ] && { sub="$a"; break; }
  prev="$a"
done

# The -f argument's value, and whether this is a --dry-run call — both by scanning all arguments.
file=""
prev=""
for a in "$@"; do
  [ "$prev" = "-f" ] && { file="$a"; break; }
  prev="$a"
done
dry=""
for a in "$@"; do
  case "$a" in --dry-run*) dry="yes" ;; esac
done

base="$(basename "${file:-none}")"
printf '%s\n' "$*" >> "$STUB_CALLLOG"

# Does a glob list (space-separated) match this file?
denied() {
  local pat
  for pat in $1; do
    # shellcheck disable=SC2053
    case "$base" in $pat) return 0 ;; esac
  done
  return 1
}

case "$verb" in
  auth)
    case "$sub" in
      whoami)
        printf 'ATTRIBUTE                                           VALUE\n'
        printf 'Username                                            %s\n' "${STUB_USER:-system:serviceaccount:ade-sandbox:cmux-dev}"
        ;;
      *) printf 'stub: unhandled auth %s\n' "$sub" >&2 ;;
    esac
    ;;
  apply)
    if [ -n "$dry" ]; then
      # ---- the detection call. What the authorizer would say about this document.
      # ${VAR-default}, NOT ${VAR:-default}: STUB_DETECT_DENY= (empty) is the harness's
      # "the authorizer allows everything" world — the cluster-admin context. With `:-` the empty
      # override would fall through to the default glob and that world would be unreachable.
      if denied "${STUB_DETECT_DENY-*00-rbac.yaml}"; then
        printf '%s\n' "${STUB_DENY_MSG:-$DENY_MSG_DEFAULT}" >&2
        exit 1
      fi
      printf '%s unchanged (server dry run)\n' "$base"
      exit 0
    fi
    # ---- the real apply. Only ever reached when detection said yes.
    if [ -n "${STUB_REAL_DENY:-}" ] && denied "$STUB_REAL_DENY"; then
      printf '%s\n' "${STUB_REAL_MSG:-error: object is invalid}" >&2
      exit 1
    fi
    printf '%s\n' "$base" >> "$STUB_REALLOG"
    printf '%s unchanged\n' "$base"
    exit 0
    ;;
  wait)
    printf '%s condition met\n' "$sub"
    exit "${STUB_WAIT_RC:-0}"
    ;;
  get)
    # The post-state probe. STUB_RBAC_PRESENT=1 makes the cluster-scoped documents exist.
    if [ "${STUB_RBAC_PRESENT:-0}" = "1" ]; then exit 0; fi
    exit 1
    ;;
  *)
    printf 'stub: unhandled verb %s\n' "$verb" >&2
    ;;
esac
STUB
fi
chmod +x "$STUB_DIR/kubectl"

# ---- tiny assertion framework -----------------------------------------------------------

PASS=0
FAIL=0
ok()  { PASS=$((PASS + 1)); printf 'ok   %s\n' "$1"; }
bad() { FAIL=$((FAIL + 1)); printf 'FAIL %s\n       %s\n' "$1" "$2"; }

CALLLOG="$TMP/calllog"
REALLOG="$TMP/reallog"
OUT="$TMP/out"
ERR="$TMP/err"

# run_deploy [KEY=VALUE ...]
# Runs scripts/deploy.sh under a stripped environment with the stub first on PATH. Sets RC.
run_deploy() {
  local -a envs=(
    env -i
    PATH="$STUB_DIR:/usr/bin:/bin"
    DEPLOY_DIR="$FIX"
    STUB_CALLLOG="$CALLLOG"
    STUB_REALLOG="$REALLOG"
  )
  envs+=("$@")
  : > "$CALLLOG"
  : > "$REALLOG"
  RC=0
  "${envs[@]}" bash "$SCRIPT_UNDER_TEST" > "$OUT" 2>&1 || RC=$?
}

n_real() { grep -c . "$REALLOG" 2>/dev/null || true; }

# The fixture holds the six rendered files plus the canary. Counts are derived from it so the
# assertions below say "every file but the excluded one" rather than a number that quietly goes
# stale the next time a manifest is added to deploy/plain-yaml/.
N_FILES="$(ls -1 "$FIX"/*.yaml | wc -l)"
N_WORKLOAD=$((N_FILES - 1))

# ---- 1. the scripts parse ---------------------------------------------------------------

for f in "$REPO_ROOT/scripts/deploy.sh" "$REPO_ROOT/scripts/test_deploy.sh"; do
  name="$(basename "$f")"
  if err="$(bash -n "$f" 2>&1)"; then
    ok "bash -n scripts/$name"
  else
    bad "bash -n scripts/$name" "$err"
  fi
done

# ---- 2. detection says yes -> the RBAC half IS applied ------------------------------------
# The direction this box can never reach for real: a cluster-admin context. If the target still
# skipped 00-rbac.yaml by filename, this case fails.
# STUB_DETECT_DENY= (empty) is the cluster-admin world: the authorizer allows every document,
# including 00-rbac.yaml. That is the direction this box can never produce for real.
run_deploy STUB_DETECT_DENY=
if [ "$RC" -eq 0 ] \
   && grep -qx '00-rbac.yaml' "$REALLOG" \
   && [ "$(n_real)" -eq "$N_FILES" ]; then
  ok "detection yes: 00-rbac.yaml applied for real, all $N_FILES files, exit 0"
else
  bad "detection yes: 00-rbac.yaml applied for real, all $N_FILES files, exit 0" \
      "rc=$RC; real applies: $(tr '\n' ' ' < "$REALLOG"); tail: $(tail -n 2 "$OUT" | tr '\n' '|')"
fi

# ---- 3. detection says Forbidden -> excluded, reported, exit 0 ----------------------------
# The live case. Three things must hold at once: the exit code is about the workload (0), the API's
# own answer is in the output (the permission lines, not a generic "needs cluster-admin"), and
# the excluded file was NOT applied.
run_deploy
if [ "$RC" -eq 0 ] \
   && ! grep -qx '00-rbac.yaml' "$REALLOG" \
   && [ "$(n_real)" -eq "$N_WORKLOAD" ] \
   && grep -q '^excluded: .*00-rbac.yaml' "$OUT" \
   && grep -qF 'Resources:["configmaps"]' "$OUT" \
   && grep -qF 'Error from server (Forbidden)' "$OUT"; then
  ok "detection no: excluded, API's own answer surfaced, the other $N_WORKLOAD files applied, exit 0"
else
  bad "detection no: excluded, API's own answer surfaced, the other $N_WORKLOAD files applied, exit 0" \
      "rc=$RC; real applies: $(tr '\n' ' ' < "$REALLOG"); \
       excluded line: $(grep '^excluded:' "$OUT"); \
       permission lines present: $(grep -c 'Resources:' "$OUT")"
fi

# ---- 4. the same world with DEPLOY_RBAC_REQUIRED=1 -> exit 1 ----------------------------
# F135's measured combination, preserved rather than redefined.
run_deploy DEPLOY_RBAC_REQUIRED=1
if [ "$RC" -eq 1 ] && grep -q '^FAIL: DEPLOY_RBAC_REQUIRED=1' "$OUT"; then
  ok "DEPLOY_RBAC_REQUIRED=1 + an excluded document: exit 1 (F135's meaning preserved)"
else
  bad "DEPLOY_RBAC_REQUIRED=1 + an excluded document: exit 1 (F135's meaning preserved)" \
      "rc=$RC; tail: $(tail -n 3 "$OUT" | tr '\n' '|')"
fi

# ---- 5. a NON-Forbidden detection failure is a failure, not an exclusion -----------------
# `field is immutable` is the drifted-roleRef world (F128 residual 2). It must exit 1 and must NOT
# be laundered into the excluded list.
run_deploy STUB_DENY_MSG='error: unable to recognize "00-rbac.yaml": rolebindings "cmux-manager-web" is invalid: roleRef: Required value: field is immutable'
if [ "$RC" -eq 1 ] \
   && grep -q '^excluded: *none' "$OUT" \
   && grep -q '^failed: .*00-rbac.yaml' "$OUT" \
   && grep -q 'field is immutable' "$OUT"; then
  ok "immutable-field detection failure: exit 1, listed under failed, NOT excluded"
else
  bad "immutable-field detection failure: exit 1, listed under failed, NOT excluded" \
      "rc=$RC; excluded: $(grep '^excluded:' "$OUT"); failed: $(grep '^failed:' "$OUT")"
fi

# ---- 6. the rule is content-driven, not filename-driven ----------------------------------
# A workload file the identity cannot apply is excluded by the SAME path — no skip list, and no
# other file's fate changes. This is the case that fails if the detection regresses back to
# `if [ "$f" = 00-rbac.yaml ]`.
run_deploy STUB_DETECT_DENY='*60-canary.yaml'
if [ "$RC" -eq 0 ] \
   && grep -qx '00-rbac.yaml' "$REALLOG" \
   && ! grep -qx '60-canary.yaml' "$REALLOG" \
   && [ "$(n_real)" -eq "$N_WORKLOAD" ] \
   && grep -q '^excluded: .*60-canary.yaml' "$OUT"; then
  ok "generalisation: an unapplied workload file is excluded by content, RBAC still applied"
else
  bad "generalisation: an unapplied workload file is excluded by content, RBAC still applied" \
      "rc=$RC; real applies: $(tr '\n' ' ' < "$REALLOG"); excluded: $(grep '^excluded:' "$OUT")"
fi

# ---- 7. a real apply that fails for a non-permission reason exits 1 ----------------------
# Detection said yes; the cluster then refused the real apply. Not swallowed.
run_deploy STUB_REAL_DENY='*30-deployment.yaml' \
           STUB_REAL_MSG='error: deployment "cmux-manager-web" is invalid: spec.template: Required value'
if [ "$RC" -eq 1 ] && grep -q '^failed: .*30-deployment.yaml' "$OUT" && ! grep -q '^ok: ' "$OUT"; then
  ok "a real apply failure exits 1, is listed under failed, and prints no ok line"
else
  bad "a real apply failure exits 1, is listed under failed, and no ok: line is printed" \
      "rc=$RC; failed: $(grep '^failed:' "$OUT"); ok line: $(grep -c '^ok: ' "$OUT")"
fi

# ---- 8. DEPLOY_DRY_RUN=1 writes nothing --------------------------------------------------
run_deploy DEPLOY_DRY_RUN=1
if [ "$RC" -eq 0 ] && [ ! -s "$REALLOG" ] \
   && [ "$(grep -c 'dry-run=server' "$CALLLOG")" -eq "$N_FILES" ]; then
  ok "DEPLOY_DRY_RUN=1: $N_FILES detections, zero real applies, exit 0"
else
  bad "DEPLOY_DRY_RUN=1: $N_FILES detections, zero real applies, exit 0" \
      "rc=$RC; real log bytes: $(wc -c < "$REALLOG"); detections: $(grep -c 'dry-run=server' "$CALLLOG")"
fi

# ---- 8b. a dry run never fails on PRIOR state -------------------------------------------
# The one behaviour that changed against F135, stated so it is graded rather than implied: under a
# dry run nothing is written, so the post-state probe reports the cluster's prior state and the
# flag does not grade it. An excluded document still fails (case 4).
run_deploy DEPLOY_DRY_RUN=1 DEPLOY_RBAC_REQUIRED=1
if [ "$RC" -eq 1 ] && grep -q '^excluded:' "$OUT"; then
  ok "dry run + DEPLOY_RBAC_REQUIRED=1: still exit 1 when detection excluded the document"
else
  bad "dry run + DEPLOY_RBAC_REQUIRED=1: still exit 1 when detection excluded the document" \
      "rc=$RC; tail: $(tail -n 3 "$OUT" | tr '\n' '|')"
fi

# ---- 9. nothing in any world reaches `kubectl replace` ------------------------------------
# F128 residual 2 / §10.2: a drifted roleRef is a person's decision. Run every world above once
# more through a fresh log and assert no replace was attempted. (The calllogs above already cover
# every case; this re-runs the two that could plausibly reach for one.)
run_deploy
replace_world="$(basename "$0"): default"
if grep -qw 'replace' "$CALLLOG"; then
  bad "no kubectl replace in the $replace_world world" "$(grep replace "$CALLLOG")"
else
  ok "no kubectl replace in the $replace_world world"
fi
run_deploy STUB_DENY_MSG='error: rolebinding is invalid: roleRef: field is immutable'
if grep -qw 'replace' "$CALLLOG"; then
  bad "no kubectl replace in the drifted-roleRef world" "$(grep replace "$CALLLOG")"
else
  ok "no kubectl replace in the drifted-roleRef world"
fi
run_deploy STUB_RBAC_PRESENT=1
if grep -qw 'replace' "$CALLLOG"; then
  bad "no kubectl replace in the converged-RBAC world" "$(grep replace "$CALLLOG")"
else
  ok "no kubectl replace in the converged-RBAC world"
fi

# ---- 10. the Certificate wait still stops the sequence ---------------------------------
# §10's #7 is a hard dependency; detection must not have disturbed it.
run_deploy STUB_WAIT_RC=1
if [ "$RC" -eq 1 ] && grep -q 'stopped at the Certificate wait' "$OUT"; then
  ok "Certificate wait failure still stops the sequence (exit 1)"
else
  bad "Certificate wait failure still stops the sequence (exit 1)" \
      "rc=$RC; tail: $(tail -n 3 "$OUT" | tr '\n' '|')"
fi

# ---- 11. stub self-tests ---------------------------------------------------------------
# The kaniko suite's case 6, and for the same reason: these assertions are what stop the harness
# passing on a stub that answers nothing. Invoked exactly the way deploy.sh invokes it.

# 11a. the verb is found by scanning ALL arguments — $1 is `-n`.
STUB_CALLLOG="$CALLLOG"; : > "$REALLOG"
if STUB_CALLLOG="$CALLLOG" STUB_REALLOG="$REALLOG" \
     "$STUB_DIR/kubectl" -n ade-sandbox apply --dry-run=server -f "$FIX/10-config.yaml" \
   > "$TMP/stub-out" 2>&1; then
  ok "stub self-test: -n … apply --dry-run=server … is recognised as a dry-run apply"
else
  bad "stub self-test: -n … apply --dry-run=server … is recognised as a dry-run apply" \
      "stub said: $(cat "$TMP/stub-out")"
fi

# 11b. a dry-run call is not confused with a real one: the real log stays empty.
if [ ! -s "$REALLOG" ]; then
  ok "stub self-test: a detection dry-run records no real apply"
else
  bad "stub self-test: a detection dry-run records no real apply" \
      "real log: $(tr '\n' ' ' < "$REALLOG")"
fi

# 11c. a denied detection prints the authorizer's message and exits non-zero.
if STUB_CALLLOG="$CALLLOG" STUB_REALLOG="$REALLOG" \
     "$STUB_DIR/kubectl" -n ade-sandbox apply --dry-run=server -f "$FIX/00-rbac.yaml" \
   > "$TMP/stub-err" 2>&1; then
  bad "stub self-test: a denied document exits non-zero" "the stub allowed 00-rbac.yaml"
elif grep -q 'attempting to grant RBAC permissions not currently held' "$TMP/stub-err"; then
  ok "stub self-test: a denied document exits non-zero with the authorizer's own message"
else
  bad "stub self-test: a denied document exits non-zero with the authorizer's own message" \
      "$(cat "$TMP/stub-err")"
fi

# 11d. the post-state probe answers `get` for the cluster-scoped documents — absent by default,
# present when the stub is told the RBAC half converged. Both, because a stub that always answers
# one way makes the WARNING block and the converged path indistinguishable.
STUB_CALLLOG="$CALLLOG"
rc_absent=0
"$STUB_DIR/kubectl" get clusterrole/cmux-manager-web >/dev/null 2>&1 || rc_absent=$?
rc_present=0
STUB_RBAC_PRESENT=1 "$STUB_DIR/kubectl" get clusterrole/cmux-manager-web >/dev/null 2>&1 || rc_present=$?
if [ "$rc_absent" -ne 0 ] && [ "$rc_present" -eq 0 ]; then
  ok "stub self-test: get reports the cluster-scoped documents absent by default, present on request"
else
  bad "stub self-test: get reports the cluster-scoped documents absent by default, present on request" \
      "absent rc=$rc_absent, present rc=$rc_present — the WARNING block and the converged path \
       would be the same world"
fi

# ---- 12. no prose anywhere claims `00-rbac.yaml` is never applied -------------------------
# A TEXT gate, and labelled as one: it grades nothing about behaviour. It exists because the claim
# went stale once already. `push-local`'s closing hint read "a workload-only deploy exits 0;
# 00-rbac.yaml is never applied here" — true when it was written, false the moment detection landed,
# because a context whose dry-run succeeds DOES get the file applied (case 2 above grades exactly
# that). A stale guarantee in a comment or an echo is the same defect as a stale guarantee in a
# spec row: nothing enforces it, and the next reader trusts it. This pins the one phrase so it
# cannot come back; it is not a general proof that no prose is stale, and it does not pretend to be.
# --exclude=test_deploy.sh: this file has to name the phrase in order to pin it, so an
# unfiltered grep matches its own assertion and grades the harness stale. That is the first version
# of this check, and it failed on a clean tree — recorded here because "the gate is red on a tree
# that is fine" is the failure mode this whole suite exists to catch in others.
stale="$(grep -rn --exclude=test_deploy.sh '00-rbac.yaml is never applied' \
          "$REPO_ROOT/Makefile" "$REPO_ROOT/scripts" "$REPO_ROOT/docs" 2>/dev/null || true)"
if [ -z "$stale" ]; then
  ok "no stale '00-rbac.yaml is never applied' guarantee in Makefile/scripts/docs"
else
  bad "no stale '00-rbac.yaml is never applied' guarantee in Makefile/scripts/docs" "$stale"
fi

# ---- summary -----------------------------------------------------------------------------

printf '\nshell-test: %d passed, %d failed (script under test: %s)\n' \
  "$PASS" "$FAIL" "$SCRIPT_UNDER_TEST"
[ "$FAIL" -eq 0 ] || exit 1