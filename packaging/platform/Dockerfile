# syntax=docker/dockerfile:1
#
# Launchpad control plane image. Build from the REPOSITORY ROOT:
#   docker build -f packaging/platform/Dockerfile -t launchpad-platform:local .
# (compose.yaml does this for you). No credentials are read or baked in; all
# configuration arrives as environment variables at run time.

# Pin by digest for reproducible production builds, e.g.
#   --build-arg GO_IMAGE=docker.io/library/golang:1.27-bookworm@sha256:<digest>
ARG GO_IMAGE=docker.io/library/golang:1.27-bookworm

FROM ${GO_IMAGE} AS build
ENV CGO_ENABLED=0 GOFLAGS=-trimpath
WORKDIR /src/platform
COPY platform/go.mod platform/go.sum ./
RUN go mod download
COPY platform/ ./
ARG LAUNCHPAD_VERSION=dev
ARG LAUNCHPAD_REVISION=unknown
# The release manifest supplies these two values; no build timestamp or
# ambient VCS state is embedded. Local source builds default to dev/unknown.
RUN { [ "$LAUNCHPAD_VERSION" = dev ] || printf '%s\n' "$LAUNCHPAD_VERSION" | grep -Eq '^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'; } && \
    { [ "$LAUNCHPAD_REVISION" = unknown ] || printf '%s\n' "$LAUNCHPAD_REVISION" | grep -Eq '^[0-9a-f]{40}$'; } && \
    go build -buildvcs=false -ldflags="-s -w -buildid= -X github.com/kkjorsvik/launchpad/platform/version.Version=${LAUNCHPAD_VERSION} -X github.com/kkjorsvik/launchpad/platform/version.Revision=${LAUNCHPAD_REVISION}" -o /out/launchpad-platform ./cmd/launchpad-platform
WORKDIR /src/helper
COPY packaging/platform/helper/ ./
RUN go build -ldflags="-s -w" -o /out/launchpad-helper .

# Test-only image used by compose.smoke.yaml. Never deploy it.
FROM ${GO_IMAGE} AS build-idp-stub
ENV CGO_ENABLED=0 GOFLAGS=-trimpath
WORKDIR /src/idp-stub
COPY packaging/platform/smoke/idp-stub/ ./
RUN go build -ldflags="-s -w" -o /out/idp-stub main.go

FROM scratch AS smoke-idp-stub
COPY --from=build-idp-stub /out/idp-stub /idp-stub
COPY --from=build /out/launchpad-helper /launchpad-helper
USER 65532:65532
ENTRYPOINT ["/idp-stub"]

# Final image: static binaries, CA roots for HTTPS calls to the identity
# provider, no shell, no package manager, non-root numeric user.
FROM scratch AS platform
ARG LAUNCHPAD_VERSION=dev
ARG LAUNCHPAD_REVISION=unknown
LABEL org.opencontainers.image.version="${LAUNCHPAD_VERSION}" org.opencontainers.image.revision="${LAUNCHPAD_REVISION}"
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/launchpad-platform /launchpad-platform
COPY --from=build /out/launchpad-helper /launchpad-helper
USER 65532:65532
ENTRYPOINT ["/launchpad-platform"]
CMD ["serve"]
