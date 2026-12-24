# syntax=docker/dockerfile:1.7@sha256:a57df69d0ea827fb7266491f2813635de6f17269be881f696fbfdf2d83dda33e
#
# Multi-stage build for the single cmxweb binary.
#
# The build stage is pinned to --platform=$BUILDPLATFORM and Go itself cross-compiles to
# $TARGETARCH, so no QEMU emulation is involved in either direction. That is what lets the
# same `docker buildx build --platform linux/amd64,linux/arm64` publish from an arm64 dev
# machine, and it is why the cluster's kaniko path (§9) can build amd64 on an x86_64 node
# without a second builder: the cross-compile is the normal path here, not the fallback.
#
# Digest status — pinned; Renovate owns the refreshes. All three digests below are OCI *index*
# digests: each covers linux/amd64 and linux/arm64, so a per-platform digest would resolve on
# one target and 404 on the other. .github/renovate.json sets pinDigests: true and its
# dockerfile manager matches ^Dockerfile$ (plus a regex manager for the deploy/ manifests), so
# digest refreshes arrive as scheduled PRs and CI re-runs the whole gate set on each. The golang
# build stage floats within 1.x by rule — a 2.x bump is a Go toolchain decision, not a digest
# refresh. This was originally a TODO(M2) to "re-resolve at M2 and then hand to Renovate"; M2
# closed and the hand-off is the renovate.json above, so the marker is resolved.
#
#   syntax frontend   1.7                       shared with pgsql-insights
#   build stage       golang:1.27-alpine        shared — same Go 1.27 pin
#   runtime           distroless/static:nonroot shared — same base

FROM --platform=$BUILDPLATFORM golang:1.27-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
ARG COMMIT=unknown

WORKDIR /src

# Module files first, so the dependency layer caches independently of the source.
COPY go.mod go.sum* ./
RUN go mod download

COPY cmd/ ./cmd/
COPY internal/ ./internal/
# api/ is a Go package, not only a spec directory: api/embed.go embeds openapi.yaml and
# internal/api imports it. A host `go build ./...` cannot catch its absence — the host tree
# always has api/ — so this COPY line is the only place the dependency can be broken, and
# building an image is the only check that finds it.
COPY api/ ./api/
# Same for web/: web/embed.go declares `//go:embed all:dist`, and web/dist is committed.
# Omitting this directory fails the build with "pattern all:dist: no matching files found".
# No node toolchain is needed in this stage because the bundle is a committed artifact.
COPY web/ ./web/
# And again for machinetemplates/ (WP104): the M9 embed package — a top-level Go package
# carrying the mirror of deploy/machine-templates/ that internal/kube/machine.go renders.
# go:embed cannot cross `..`, and .dockerignore excludes deploy/ from this context, so the
# mirror is the payload. Omitting it fails the build on the import in internal/kube.
COPY machinetemplates/ ./machinetemplates/

# The ldflags-injected Version/Commit are the same values `make build` injects locally, and
# they surface in cmxweb_build_info, /api/v1/version, and the OCI labels below. CGO off — the
# binary must stay static so it runs on distroless with no libc.
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath \
      -ldflags "-s -w -X github.com/syst-m/cmux-manager-web/internal/version.Version=${VERSION} -X github.com/syst-m/cmux-manager-web/internal/version.Commit=${COMMIT}" \
      -o /out/cmxweb ./cmd/cmxweb

# Distroless static: no shell, no package manager, no libc. The consequences are load-bearing
# elsewhere in this repo and are stated so they are not rediscovered:
#   - probes must be httpGet, never exec (§6.4) — there is no shell to run one;
#   - the uid is a fixed 65532, so runAsNonRoot works and no fsGroup is needed;
#   - a stray `sh -c` in a crash-loop gives you no diagnostics, which is why the entrypoint
#     logs its config resolution at startup into the container log.
FROM gcr.io/distroless/static:nonroot@sha256:aafe993665bf6200db38a02c11a9351e782a84b6a45e7f33b6695638c88e3931
ARG TARGETARCH
LABEL org.opencontainers.image.title="cmxweb" \
      org.opencontainers.image.description="Management web UI for the ade-sandbox cmux/orca development sessions" \
      org.opencontainers.image.source="https://github.com/syst-m/cmux-manager-web" \
      org.opencontainers.image.revision="${COMMIT}" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.licenses="Apache-2.0"

COPY --from=build /out/cmxweb /usr/local/bin/cmxweb

USER 65532:65532
EXPOSE 8080 8443

ENTRYPOINT ["/usr/local/bin/cmxweb"]
CMD ["serve"]
