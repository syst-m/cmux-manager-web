#!/usr/bin/env bash
# Re-run every proof in this engagement from a clean shell.
#
#   ./pen/2026-12-20-cmux-manager-web/proofs/run.sh            # all proofs
#   ./pen/2026-12-20-cmux-manager-web/proofs/run.sh -run F03   # one finding's proof
#
# The proofs are Go tests in package `proofs` that import the *real* packages under audit
# (internal/api, internal/auth, internal/collector, internal/kube) and drive them through their
# own exported surface: auth.New -> api.NewRouter -> ServeHTTP against httptest.ResponseRecorder,
# kube.NewWithClientset against a k8s.io fake clientset, collector.Config.Transport against a
# counting RoundTripper. Nothing is started, no port is opened, no deployment is touched.
#
# It runs from the repository root so `./pen/...` resolves, and passes -count=1 so Go's test cache
# cannot report a stale pass.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
root="$(cd "${here}/../../.." && pwd)"

if [ ! -f "${root}/go.mod" ]; then
	echo "run.sh: ${root} has no go.mod — expected the repo root three levels above ${here}" >&2
	exit 1
fi

cd "${root}"
echo "# repo:  $(pwd)"
echo "# branch: $(git rev-parse --abbrev-ref HEAD 2>/dev/null || echo 'not a git repo')"
echo "# go:    $(go version)"
echo "# cmd:   go test -count=1 -v ./pen/... $*"

exec go test -count=1 -v ./pen/... "$@"
