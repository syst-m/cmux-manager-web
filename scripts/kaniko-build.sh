#!/usr/bin/env bash
# scripts/kaniko-build.sh — build and push cmxweb from inside the sandbox.
#
# Why a Job and not a CLI: nothing in the pod can build an image (§9.1), and kaniko is the only
# build tool in this cluster that needs neither a daemon nor a privileged node agent. The Job
# talks to 10.10.111.134:5000 directly over plain HTTP.
#
# --snapshot-mode=redo is required when the build context comes off the RWO workspace PVC: the
# default `fs` mode reads the whole tree into memory, and the workspace is tens of gigabytes.
#
# The pod is pinned to cmux-dev-0's node because the context lives on a ReadWriteOnce PVC that
# is only attached there. That pin is a BUILD constraint; it must not appear in the runtime
# Deployment (§6.4 has no nodeSelector).
#
# Two field placements this script used to get wrong, both learned the hard way at WP25's first
# deploy and recorded in that commit before being fixed here:
#
#   subPath belongs on the volumeMount, not on the volumes[].persistentVolumeClaim source.
#   There it is `strict decoding error: unknown field
#   "spec.template.spec.volumes[1].persistentVolumeClaim.subPath"` and kubectl never creates the
#   Job, so `make push-local` died before it reached the build.
#
#   --context has to name the repo *as the pod sees it*, not the PVC root. The PVC
#   workspace-cmux-dev-0 is this host's /home/cmux/workspace and the pod mounts it at
#   /workspace/src, so a checkout at /home/cmux/workspace/git/cmux-manager-web is
#   /workspace/src/git/cmux-manager-web on the pod. `dir:///workspace/src` points at the PVC
#   root, which has no Dockerfile. It is now derived from the repo's own path — a hardcoded
#   worktree path expires the moment that worktree is deleted, which is exactly what happened to
#   deploy/kaniko-job.yaml's `…/.claude/worktrees/wp25`.
#
#   --insecure / --insecure-pull: 10.10.111.134:5000 is plain HTTP. Without these kaniko attempts
#   an HTTPS handshake that never answers ("server gave HTTP response to HTTPS client"), and
#   --skip-tls-verify does not help.
#
#   resources 4Gi: a three-stage Dockerfile OOM-kills at the 2Gi default.
#
#   backoffLimit 0, not 2: a build Job that retries silently leaves it ambiguous which attempt
#   produced the artifact the next render will pin.
set -euo pipefail

# Derived from the pod that owns the RWO context PVC (F77), not hardcoded: the pin is only
# correct on the node cmux-dev-0 runs on, and that moves on every reschedule. The `|| true`
# keeps `set -e` from killing the script inside the substitution before the guard can speak.
NODE="${NODE:-$(kubectl -n ade-sandbox get pod cmux-dev-0 -o jsonpath='{.spec.nodeName}' || true)}"
# nodeName: "" is valid YAML meaning "schedule anywhere" — which would silently reintroduce the
# very failure the derivation fixes. An empty result must fail loud here, not on the pod — and
# so must a whitespace-only one: `NODE="  " make push-local` (an env override — make strips
# spaces only from command-line assignments) once slipped through a bare [ -z "$NODE" ] and
# rendered a null nodeName. Strip whitespace before testing.
if [ -z "${NODE//[[:space:]]/}" ]; then
  echo "FAIL: NODE resolved empty from 'kubectl -n ade-sandbox get pod cmux-dev-0 -o jsonpath={.spec.nodeName}'." >&2
  echo "      The kaniko pod must run where the ReadWriteOnce context PVC is attached —" >&2
  echo "      cmux-dev-0's node. Pass NODE=<node> to override." >&2
  exit 1
fi
REGISTRY="${REGISTRY:-10.10.111.134:5000}"
REPO="${REPO:-ade-sandbox/cmux-manager-web}"
VERSION="${VERSION:-$(git describe --tags --always --dirty)}"
# Not `dev` (F127): the Job is named after the build, so a second build under a stale name cannot
# collide with it. VERSION is computed first and TAG derives from it, on purpose — the Job name and
# the `--build-arg VERSION=` below then cannot disagree about what this build is, and there is no
# second short-SHA derivation in this script for `make sha-check` to object to. (F127's entry
# suggested a separate short-SHA command for the name; sha-check greps this directory for that
# command, and its reasoning — a short SHA is not a valid version stamp — is sound even where the
# grep is blunt about a *name*. Deriving the name from VERSION answers the gate instead of evading
# it, and leaves one derivation of one fact.) The Makefile passes TAG explicitly, so this default
# is for a standalone run and matches what `make` would have sent.
TAG="${TAG:-${VERSION}}"
COMMIT="${COMMIT:-$(git rev-parse HEAD)}"          # full SHA, never --short (sha-check)
KANIKO_IMAGE="${KANIKO_IMAGE:-gcr.io/kaniko-project/executor:v1.24.0}"

# The PVC's two addresses: on this host, and on a pod that mounts it. Deriving the context from
# the repo's own path is what makes this work from main, from a worktree, or from any checkout
# that lives on the volume, and it fails loudly when the repo is somewhere the Job cannot see.
PVC_LOCAL="${PVC_LOCAL:-/home/cmux/workspace}"
PVC_POD="${PVC_POD:-/workspace/src}"
REPO_DIR="${REPO_DIR:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}"

if [ -n "${CONTEXT:-}" ]; then
  CONTEXT_POD="$CONTEXT"
elif [ "$REPO_DIR" = "$PVC_LOCAL" ]; then
  CONTEXT_POD="$PVC_POD"
elif [[ "$REPO_DIR" == "$PVC_LOCAL"/* ]]; then
  CONTEXT_POD="${PVC_POD}/${REPO_DIR#"$PVC_LOCAL"/}"
else
  echo "FAIL: repo is at $REPO_DIR, which is not under the build PVC $PVC_LOCAL." >&2
  echo "      The kaniko Job can only read that volume; pass CONTEXT=<pod path> to override." >&2
  exit 1
fi

# `make push-local` parses the digest out of this Job's logs, so the Job name has to be knowable
# from the tag alone — which is why KANIKO_JOB in the Makefile is cmxweb-kaniko-$(TAG).
JOB="cmxweb-kaniko-${TAG}"

# Free the name before submitting it (F127). A Job's `spec.template` is **immutable**, so a second
# Job under a name that is already taken is rejected — and the rejection serialises the entire pod
# spec to report that one field, never naming the Job that is in the way:
#
#   The Job "cmxweb-kaniko-dev" is invalid: spec.template: Invalid value: {...}: field is immutable
#
# The Makefile's TAG now defaults to the commit, so the name moves with the tree and the common
# rebuild cannot collide. This covers the two cases a moving name does not: a deliberate re-run
# under one release tag (`make push-local TAG=v0.1.6`), and a rebuild of the *same* commit from a
# dirty tree, where VERSION carries `-dirty`, the build args differ, and the template differs with
# them.
#
# A finished Job is deleted so the name is free. A **running** one is not: deleting it would kill a
# build in flight and then report success for a build that never finished — the exact misreading
# F127 records, where a piped target reported exit 0 on a build that pushed nothing. That case
# fails here instead, naming the Job and the way to wait for it.
if kubectl -n ade-sandbox get "job/${JOB}" >/dev/null 2>&1; then
  active="$(kubectl -n ade-sandbox get "job/${JOB}" -o jsonpath='{.status.active}' 2>/dev/null || true)"
  # A non-numeric or empty status.active means "no active pods" as far as this guard is concerned;
  # validating it here keeps `[ -gt ]` from printing its own error into the message below.
  case "${active}" in ''|*[!0-9]*) active="" ;; esac
  if [ -n "${active}" ] && [ "${active}" -gt 0 ]; then
    echo "FAIL: job/${JOB} in ade-sandbox is still running (status.active=${active})." >&2
    echo "      Its spec.template is immutable, so this build cannot reuse the name." >&2
    echo "      Wait for it — kubectl -n ade-sandbox wait --for=condition=complete job/${JOB}" >&2
    echo "      — or pass a different TAG. Deleting a running Job would report success for a" >&2
    echo "      build that never finished." >&2
    exit 1
  fi
  echo "deleting finished job/${JOB}: spec.template is immutable, so the name has to be free"
  kubectl -n ade-sandbox delete "job/${JOB}" --ignore-not-found --wait=true \
    || { echo "FAIL: could not delete job/${JOB}; cannot submit a Job under a taken name" >&2; exit 1; }
fi

cat <<YAML | kubectl apply -f -
apiVersion: batch/v1
kind: Job
metadata:
  name: cmxweb-kaniko-${TAG}
  namespace: ade-sandbox
  labels:
    app.kubernetes.io/part-of: ade-sandbox
    app.kubernetes.io/name: cmux-manager-web
spec:
  backoffLimit: 0
  activeDeadlineSeconds: 1800
  ttlSecondsAfterFinished: 600
  template:
    metadata:
      labels:
        app.kubernetes.io/part-of: ade-sandbox
        app.kubernetes.io/name: cmux-manager-web
    spec:
      restartPolicy: Never
      nodeName: ${NODE}
      containers:
        - name: executor
          image: ${KANIKO_IMAGE}
          args:
            - "--dockerfile=Dockerfile"
            - "--context=dir://${CONTEXT_POD}"
            - "--destination=${REGISTRY}/${REPO}:${TAG}"
            - "--build-arg=VERSION=${VERSION}"
            - "--build-arg=COMMIT=${COMMIT}"
            - "--label=org.opencontainers.image.revision=${COMMIT}"
            - "--label=org.opencontainers.image.version=${VERSION}"
            - "--insecure"
            - "--insecure-pull"
            # cache=false: a cache-enabled push uploads the ~150 MB golang-stage layer to the
            # registry's cache repo before pushing the ~35 MB image, so the cache costs four times
            # the artifact. The registry PVC has since grown from 39.3G to 120Gi, so this is now
            # a cost choice rather than a capacity one — flip it to true if rebuild time starts
            # to matter more than the extra upload.
            - "--cache=false"
            - "--snapshot-mode=redo"
            - "--single-snapshot"
          env:
            - {name: TARGETOS,   value: linux}
            - {name: TARGETARCH, value: amd64}
            - {name: VERSION,    value: "${VERSION}"}
            - {name: COMMIT,     value: "${COMMIT}"}
          resources:
            requests: {cpu: 500m, memory: 1Gi}
            limits:   {cpu: "2",  memory: 4Gi}
          volumeMounts:
            - {name: src,   mountPath: /workspace/src, readOnly: true}
            # kaniko writes its cache and layers here; the default /cache is a volume it
            # creates itself, which needs a dynamic PV. Point it at the workspace instead —
            # and put subPath here, where the API accepts it, not on the PVC source.
            - {name: cache, mountPath: /cache, subPath: kaniko-cache}
      volumes:
        - name: src
          persistentVolumeClaim: {claimName: workspace-cmux-dev-0}
        - name: cache
          persistentVolumeClaim: {claimName: workspace-cmux-dev-0}
YAML
