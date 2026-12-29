# The default image is only the offline Argus control plane. It has no shell,
# Git, credentials, Docker client or published ports. See docs/isolation.md.
ARG GO_IMAGE=golang:1.26.10-bookworm@sha256:5de7c99eb78ca5e515a4c340235d0955ec5964a5071c492c15503d7c267da473
ARG SOURCE=build
ARG ARGUS_VERSION=dev
FROM ${GO_IMAGE} AS build
ARG ARGUS_VERSION
WORKDIR /src
COPY go.mod ./
COPY cmd/reviewer ./cmd/reviewer
COPY internal ./internal
RUN --network=none CGO_ENABLED=0 GOTOOLCHAIN=local go build -buildvcs=false \
    -trimpath -ldflags="-s -w -buildid= -X main.version=${ARGUS_VERSION}" -o /out/reviewer ./cmd/reviewer

# The networkless packaging script supplies a temporary build context containing
# exactly one locally compiled Go binary. The regular source build skips this stage.
FROM scratch AS offline
COPY reviewer /out/reviewer

FROM ${SOURCE} AS binary
FROM scratch
ARG ARGUS_VERSION
COPY --from=binary --chmod=0555 /out/reviewer /reviewer
LABEL io.anemos.argus.image="admin-v1" org.opencontainers.image.revision="${ARGUS_VERSION}"
USER 65532:65532
ENTRYPOINT ["/reviewer"]
