#!/usr/bin/env bash
# scripts/deploy.sh — the WORKLOAD half of `make deploy`, with per-document capability detection.
#
# Why this is a script and not a Makefile recipe
# ----------------------------------------------
# The `deploy:` recipe used to be ~90 lines of inline shell with no test of any kind, which is
# the shape that let F78 (a `scripts-test:` that graded one of seven scripts) and F96 (an
# untested `go test ./...` nobody ran) hide in this repo: a check nobody executes is not a
# check. The precedent is `shell-test:` / scripts/test_kaniko_build.sh (F78), which exercises
# scripts/kaniko-build.sh against a stub `kubectl` on PATH. This script is graded the same way
# by scripts/test_deploy.sh — including the detection below, in BOTH directions, which is the
# whole reason the logic moved out of the recipe: a detection path that only ever runs against
# a real cluster is a detection path nobody has ever seen fail.
#
# What it does
# ------------
# Applies every `deploy/plain-yaml/*.yaml` in filename order (the files are numbered, so shell
# order IS docs/deployment.md §10's apply order), waits for
# `certificate/cmux-manager-web-tls` to be Ready before the workload (§10's #7 — the one hard
# dependency in that table), prints a per-file summary, and exits non-zero on failure.
#
# The exit-code contract, unchanged from F135
# -------------------------------------------
# Exit 0 means exactly one thing: **the workload converged**. Nothing else. A document the
# cluster's authorizer refuses *for this identity* is excluded and reported, never counted as a
# failure — and a real workload failure is never swallowed to make an exclusion look clean.
#
# The detection, and why it is a dry-run and not `kubectl auth can-i`
# -------------------------------------------------------------------
# Every candidate document is dry-run against the server before it is applied, and the answer
# decides what happens:
#
#   yes  -> apply it for real. A cluster-admin context gets the whole deploy — RBAC included —
#           from this one target. Nothing here is a permanent "you must use another command".
#   403  -> exclude the document and print the API's OWN answer. That message names the exact
#           permissions the document grants that this caller does not hold, which is actionable;
#           "needs cluster-admin" is not.
#   other failure -> a real failure. Validation errors, `field is immutable`, a dangling roleRef:
#           these are the workload's problem, not a principal mismatch, and they exit non-zero.
#
# **`kubectl auth can-i` cannot answer this question, and it gives a confident wrong one.**
# Measured on this cluster, 2026-12-27, as `system:serviceaccount:ade-sandbox:cmux-dev`:
#
#   $ kubectl auth can-i create clusterroles.rbac.authorization.k8s.io
#   yes                                              <-- object-level: TRUE
#
#   $ kubectl apply --dry-run=server -f deploy/plain-yaml/00-rbac.yaml
#   Error from server (Forbidden): ... is attempting to grant RBAC permissions not currently held:
#   {APIGroups:[""], Resources:["configmaps"], Verbs:["get" "list" "watch"]}
#   ...
#
# Object-level `create` really is allowed; what rejects the document is the API's
# **privilege-escalation check** on its *contents* — a role may not grant permissions the caller
# does not itself hold. `can-i` and `auth can-i --list` both answer from object-level rules only,
# so a `can-i`-based detection would conclude "this identity can apply the RBAC", proceed, and
# fail. A server dry-run is the real authorization decision, so it is the only honest test.
# Do not "simplify" this to `can-i`; scripts/test_deploy.sh grades the difference (F141).
#
# Detection is per document, not per filename
# --------------------------------------------
# There is no hardcoded skip list in this script — no `if [ "$f" = 00-rbac.yaml ]`. The reason
# the old target could name a file at all is that it *asserted* an identity could never apply it,
# which is false on a cluster-admin context and was only true by measurement on this one. Any
# document, present or future, is now excluded by the same rule: the authorizer said no.
#
# The dry-run is per FILE, deliberately not per object, and that is not an oversight:
# docs/deployment.md §10.2 records why `00-rbac.yaml` is one file (its ServiceAccount, RoleBinding,
# three ClusterRoles and two ClusterRoleBindings must move together — a partial apply leaves a
# half-changed principal set behind, which is worse than either half). So the file is the unit of
# both detection and application. What is per-document is the *answer*: kubectl's own error names
# the object that was refused, and that is what this script prints, so the operator learns which
# document in the file tripped the authorizer rather than being told "the file failed".
#
# Two things this deliberately does NOT do, because both would change live permissions silently:
#
#   - It never `replace`s an object. A `RoleBinding` whose `roleRef` has drifted (F128 residual 2)
#     fails the dry-run with `field is immutable`, which classifies as a REAL failure above and
#     exits non-zero. `roleRef` is immutable, so no apply can migrate it, and that decision
#     (`replace --force`, or delete-and-re-apply, after confirming the target ClusterRole exists)
#     is a person's — §10.2. A `replace` would have pointed the running app at a ClusterRole the
#     credentials in use cannot create, buying a green exit code by taking its permissions away.
#   - It does not barrel through the Certificate wait. §10 calls #7 a hard dependency — a
#     Deployment whose `tls` volume cannot mount produces a Pending pod — so that one step stops
#     the sequence. Every *other* file's failure is reported and the loop continues, because an
#     operator needs to know which half landed either way.
#
# DEPLOY_RBAC_REQUIRED, reconciled against detection
# ---------------------------------------------------
# Its meaning was "assume the cluster-scoped RBAC is in scope; absence is a failure instead of a
# warning" — an assertion, because detection did not exist. Detection now answers the *capability*
# half, and the flag keeps only the *policy* half, which is not the authorizer's to know:
# "this deploy is expected to leave the RBAC half converged." So:
#
#   DEPLOY_RBAC_REQUIRED=0 (default)  an excluded RBAC half is reported loudly, exit code
#                                     unaffected — the exit code is about the workload (F135).
#   DEPLOY_RBAC_REQUIRED=1            an excluded RBAC half fails the run. On a context that CAN
#                                     apply it the flag is a no-op, because there is nothing to
#                                     exclude: the file is applied and the post-state probe finds
#                                     the documents.
#
# The flag is NOT silently redefined. The combination F135 measured — `DEPLOY_RBAC_REQUIRED=1`
# under a namespace-scoped identity — still exits 1, for the same reason it did then, and
# scripts/test_deploy.sh grades that case by name. The one behaviour that does change is stated in
# the code below: under `DEPLOY_DRY_RUN=1` the post-state probe is reported but not graded,
# because nothing was written and grading prior state against a flag about *this* deploy would be
# grading a claim the target never made.
set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_DIR="${REPO_DIR:-$(cd "$SCRIPT_DIR/.." && pwd)}"

DEPLOY_DIR="${DEPLOY_DIR:-$REPO_DIR/deploy/plain-yaml}"
NAMESPACE="${DEPLOY_NAMESPACE:-ade-sandbox}"
DEPLOY_DRY_RUN="${DEPLOY_DRY_RUN:-0}"
DEPLOY_RBAC_REQUIRED="${DEPLOY_RBAC_REQUIRED:-0}"
# The cluster-scoped documents 00-rbac.yaml carries. This is a POST-STATE probe list — "is the RBAC
# half converged in the cluster right now" — not a skip list, and not how capability is decided.
# Pinned by name so a rename in deploy/templates/** lands here and in the kustomizations together.
DEPLOY_CLUSTER_SCOPED="${DEPLOY_CLUSTER_SCOPED:-clusterrole/cmux-manager-web-namespaced clusterrole/cmux-manager-web-provisioner clusterrole/cmux-manager-web clusterrolebinding/cmux-manager-web clusterrolebinding/cmux-manager-web-provisioner}"
# The file after which §10's #7 wait runs. Keyed by filename because it is an ORDERING fact
# (Certificate-Ready-before-Deployment), not an authorization one — the distinction the whole
# detection design turns on.
DEPLOY_WAIT_AFTER="${DEPLOY_WAIT_AFTER:-20-service.yaml}"
DEPLOY_WAIT_TIMEOUT="${DEPLOY_WAIT_TIMEOUT:-120s}"
DEPLOY_WAIT_OBJECT="${DEPLOY_WAIT_OBJECT:-certificate/cmux-manager-web-tls}"

TMP="$(mktemp -d "${TMPDIR:-/tmp}/deploy.XXXXXX")"
trap 'rm -rf "$TMP"' EXIT

# Does this output say "the authorizer refused this caller"? That is the ONLY failure class the
# target excludes. Kept narrow on purpose: `is forbidden` is kubectl's 403 marker, and the
# "attempting to grant … permissions not currently held" / "cannot grant …" forms are the
# privilege-escalation check that `can-i` cannot see (see the header).
principal_denied() {
  grep -qiE 'Error from server \(Forbidden\)|is forbidden|attempting to grant (RBAC )?permissions not currently held|cannot grant' "$1"
}

# apply_doc <file> <extra-flags...>
# Runs one apply, tees kubectl's output so the operator sees it live AND the script can classify
# it afterwards. Leaves the combined output in $TMP/kubectl-out and the exit code in $RC.
#
# NOTE the verb is scanned from ALL arguments by the stub harness the same way the real kubectl
# sees it — this script's calls lead with `-n <namespace>`, so $1 is never the verb anywhere in
# this repo's kubectl plumbing.
apply_doc() {
  local file="$1"; shift
  RC=0
  kubectl apply -n "$NAMESPACE" "$@" -f "$file" > "$TMP/kubectl-out" 2>&1 || RC=$?
  cat "$TMP/kubectl-out"
}

# record <listname> <file> — appends the file to a space-separated summary list, rendered
# repo-relative when it is under the repo (so the summary reads `deploy/plain-yaml/00-rbac.yaml`,
# as it always has) and as-is otherwise.
record() {
  local var="$1" f="$2" shown
  shown="${f#"$REPO_DIR"/}"
  eval "$var=\"\${$var:+\${$var} }\$shown\""
}

echo "==> deploy: $DEPLOY_DIR (namespace $NAMESPACE)"
identity="$(kubectl auth whoami 2>/dev/null | sed -n 's/^Username[[:space:]]\{1,\}\([^ ]*\).*/\1/p')"
[ -n "$identity" ] && echo "    identity in use: $identity"
[ "$DEPLOY_DRY_RUN" = "1" ] && echo "    DEPLOY_DRY_RUN=1 — nothing will be written"

landed=""; excluded=""; failed=""; stopped=""
shopt -s nullglob
files=("$DEPLOY_DIR"/*.yaml)
if [ ${#files[@]} -eq 0 ]; then
  echo "FAIL: no *.yaml in $DEPLOY_DIR — run 'make render'" >&2
  exit 1
fi

for f in "${files[@]}"; do
  base="$(basename "$f")"

  # ---- detect ------------------------------------------------------------------
  # The server dry-run of the real document IS the authorization decision. Under DEPLOY_DRY_RUN=1
  # it doubles as the deploy itself, so the same call serves both and nothing is written twice.
  echo "==> detecting: $base (kubectl apply --dry-run=server)"
  RC=0
  kubectl apply -n "$NAMESPACE" --dry-run=server -f "$f" > "$TMP/kubectl-out" 2>&1 || RC=$?
  cat "$TMP/kubectl-out"

  if [ "$RC" -ne 0 ] && ! principal_denied "$TMP/kubectl-out"; then
    # Not a principal mismatch: validation, immutability, a dangling roleRef, a webhook. The
    # workload's problem. Recorded as failed and the loop continues, so the summary still says
    # which half landed. A `roleRef` drift lands here (`field is immutable`) and MUST — nothing in
    # this target migrates one (§10.2, F128 residual 2).
    record failed "$f"
    echo "FAIL: $base cannot be applied by this identity and the API did not say why in terms of"
    echo "      permissions — this is a real failure, not an excluded document. See above."
    continue
  fi

  if [ "$RC" -ne 0 ]; then
    record excluded "$f"
    echo "==> EXCLUDED $base — the authorizer refused it for THIS identity; not applied, not"
    echo "    counted against the workload. The API's own answer is above; the lines naming"
    echo "    {APIGroups: … Resources: … Verbs: …} are the permissions the document grants that"
    echo "    this caller does not hold — that is what has to change, or another principal run"
    echo "    this file ('make deploy-rbac' for the RBAC half)."
    echo "    (Decided by the dry-run above, NOT by 'kubectl auth can-i', which answers from"
    echo "     object-level rules only and says 'yes' for exactly this document.)"
  elif [ "$DEPLOY_DRY_RUN" = "1" ]; then
    record landed "$f"
  else
    # ---- apply for real -------------------------------------------------------
    echo "==> kubectl apply -n $NAMESPACE $f"
    apply_doc "$f"
    if [ "$RC" -eq 0 ]; then
      record landed "$f"
    elif principal_denied "$TMP/kubectl-out"; then
      # The dry-run passed and the real apply did not (an admission webhook, or a permission that
      # moved between the two calls). Same rule as the detection: exclude, don't fail, report.
      record excluded "$f"
      echo "==> EXCLUDED $base — the dry-run passed but the real apply was refused for this"
      echo "    identity. Nothing was written; the API's own answer is above."
    else
      record failed "$f"
      echo "FAIL: $base did not apply (kubectl exit $RC) — kubectl's output above names the object"
    fi
  fi

  # ---- §10's #7 wait ----------------------------------------------------------
  # Runs whenever the sequence reaches this file, whether or not it landed: the Certificate is
  # applied inside 20-service.yaml but may already exist, and the constraint this protects —
  # Certificate-Ready before the Deployment — is not this file's outcome to waive.
  case "$base" in
    "$DEPLOY_WAIT_AFTER")
      echo "==> waiting for $DEPLOY_WAIT_OBJECT Ready (deployment.md §10's #7)"
      if ! kubectl -n "$NAMESPACE" wait --for=condition=Ready "$DEPLOY_WAIT_OBJECT" \
              --timeout="$DEPLOY_WAIT_TIMEOUT"; then
        echo "FAIL: $DEPLOY_WAIT_OBJECT is not Ready within $DEPLOY_WAIT_TIMEOUT."
        echo "      §10's #7 is a hard dependency — the Deployment's tls volume cannot"
        echo "      mount until it is — so the sequence stops before the workload."
        stopped="yes"
        break
      fi
      ;;
  esac
done

echo "---"
echo "applied:  ${landed:- none}"
echo "excluded: ${excluded:- none}"
echo "failed:   ${failed:- none}"

# ---- post-state probe: is the RBAC half converged? -----------------------------------------
# A report, not the detection. It answers a different question from the dry-run: not "could this
# identity apply it" but "is it there now". F135's rule — the gap stays loud by being printed on
# every run until it is closed, not by being folded into the exit code.
rbac_missing=""
for o in $DEPLOY_CLUSTER_SCOPED; do
  if ! kubectl get "$o" >/dev/null 2>&1; then rbac_missing="$rbac_missing $o"; fi
done

if [ -n "$rbac_missing" ]; then
  echo "WARNING: the cluster-scoped RBAC documents are ABSENT from the cluster:"
  echo "  ${rbac_missing# }"
  if [ -n "$excluded" ]; then
    echo "  The document(s) excluded above are why: the authorizer refused them for this"
    echo "  identity, and kubectl's own message above names the permissions that are missing."
  else
    echo "  00-rbac.yaml's cluster-scoped half needs credentials that may grant them — the"
    echo "  build host's identity is rejected with 'attempting to grant RBAC permissions not"
    echo "  currently held'. This deploy does not pretend it did: run 'make deploy-rbac' as the"
    echo "  cluster-admin operator."
  fi
  echo "  (DEPLOY_RBAC_REQUIRED=1 turns this warning into a failure.)"
fi

# ---- the exit-code contract ---------------------------------------------------------------
# 1. Stopped at the Certificate wait: the manifests after it never ran.
if [ -n "$stopped" ]; then
  echo "FAIL: stopped at the Certificate wait — the manifests after it were not applied"
  exit 1
fi
# 2. A real workload failure. Detection never routes a non-403 failure here in reverse: an
#    excluded document is not a failure, and a failure is never an exclusion.
if [ -n "$failed" ]; then
  echo "FAIL: the workload did not converge — fix the files above and re-run 'make deploy'"
  exit 1
fi
# 3. The flag's policy half: "this deploy is expected to leave the RBAC half converged".
#    Under a dry run the probe measures the cluster's PRIOR state, so it is reported and not
#    graded; an EXCLUDED document still fails, because that is the case the flag was written for
#    (F135 measured `DEPLOY_RBAC_REQUIRED=1` exiting 1 under a namespace-scoped identity).
if [ "$DEPLOY_RBAC_REQUIRED" = "1" ]; then
  if [ -n "$excluded" ]; then
    echo "FAIL: DEPLOY_RBAC_REQUIRED=1 but the authorizer excluded documents from this deploy"
    exit 1
  fi
  if [ "$DEPLOY_DRY_RUN" != "1" ] && [ -n "$rbac_missing" ]; then
    echo "FAIL: DEPLOY_RBAC_REQUIRED=1 but the cluster-scoped RBAC documents are absent"
    exit 1
  fi
fi

echo "ok: workload converged (every workload manifest applied)"
if [ -n "$excluded" ]; then
  echo "note: the document(s) listed as excluded above were refused by the authorizer for THIS"
  echo "      identity — a different principal's step, not a workload failure."
fi
if [ -n "$rbac_missing" ]; then
  echo "note: the RBAC half is NOT converged — see the warning above; 'make deploy-rbac'"
fi