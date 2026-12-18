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
set -euo pipefail

NODE="${NODE:-um760-1}"
REGISTRY="${REGISTRY:-10.10.111.134:5000}"
REPO="${REPO:-ade-sandbox/cmux-manager-web}"
TAG="${TAG:-dev}"
VERSION="${VERSION:-$(git describe --tags --always --dirty)}"
COMMIT="${COMMIT:-$(git rev-parse HEAD)}"          # full SHA, never --short (sha-check)
KANIKO_IMAGE="${KANIKO_IMAGE:-gcr.io/kaniko-project/executor:v1.24.0}"

cat <<YAML | kubectl apply -f -
apiVersion: batch/v1
kind: Job
metadata:
  name: cmxweb-kaniko-${TAG}
  namespace: ade-sandbox
spec:
  backoffLimit: 2
  ttlSecondsAfterFinished: 600
  template:
    spec:
      restartPolicy: Never
      nodeName: ${NODE}
      containers:
        - name: executor
          image: ${KANIKO_IMAGE}
          args:
            - "--dockerfile=Dockerfile"
            - "--context=dir:///workspace/src"
            - "--destination=${REGISTRY}/${REPO}:${TAG}"
            - "--label=org.opencontainers.image.revision=${COMMIT}"
            - "--label=org.opencontainers.image.version=${VERSION}"
            - "--snapshot-mode=redo"
            - "--single-snapshot"
          env:
            - {name: TARGETOS,   value: linux}
            - {name: TARGETARCH, value: amd64}
            - {name: VERSION,    value: "${VERSION}"}
            - {name: COMMIT,     value: "${COMMIT}"}
          volumeMounts:
            - {name: src, mountPath: /workspace/src, readOnly: true}
            # kaniko writes its cache and layers here; the default /cache is a volume it
            # creates itself, which needs a dynamic PV. Point it at the workspace instead.
            - {name: cache, mountPath: /cache}
      volumes:
        - name: src
          persistentVolumeClaim: {claimName: workspace-cmux-dev-0}
        - name: cache
          persistentVolumeClaim: {claimName: workspace-cmux-dev-0, subPath: kaniko-cache}
YAML
