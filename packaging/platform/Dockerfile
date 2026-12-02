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
RUN go build -ldflags="-s -w" -o /out/launchpad-platform ./cmd/launchpad-platform
WORKDIR /src/helper
COPY packaging/platform/helper/ ./
RUN go build -ldflags="-s -w" -o /out/launchpad-helper main.go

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
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/launchpad-platform /launchpad-platform
COPY --from=build /out/launchpad-helper /launchpad-helper
USER 65532:65532
ENTRYPOINT ["/launchpad-platform"]
CMD ["serve"]
