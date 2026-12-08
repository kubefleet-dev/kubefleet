# syntax=docker/dockerfile:1
# Build the refreshtoken binary.
#
# The builder stage always runs on the build host's own platform
# (--platform=$BUILDPLATFORM) and cross-compiles for each target platform, so
# the Go toolchain never executes under QEMU. Only the final distroless stage
# is per-target, and it runs no commands.
FROM --platform=$BUILDPLATFORM mcr.microsoft.com/oss/go/microsoft/golang:1.26.11-1 AS builder

WORKDIR /workspace
# Copy the Go Modules manifests
COPY go.mod go.mod
COPY go.sum go.sum
# cache deps before building and copying source so that we don't need to re-download as much
# and so that source changes don't invalidate our downloaded layer
RUN go mod download

# The module download above is declared before the target-specific ARGs so
# that BuildKit shares its layer across every target platform of one build.
# TARGETOS and TARGETARCH are populated automatically by BuildKit for each
# platform being built, so a single multi-platform `docker buildx build`
# produces a correctly built binary per architecture.
ARG TARGETOS
ARG TARGETARCH

# Copy the go source
COPY cmd/authtoken/main.go main.go
COPY pkg/authtoken pkg/authtoken
# writefile is a dependency of pkg/authtoken for secure file creation (0600 permissions)
COPY pkg/utils/writefile pkg/utils/writefile

# Build a static binary that uses the Go standard library cryptography.
#
# The Microsoft build of Go defaults to the systemcrypto backend, which loads
# OpenSSL from the runtime image and panics during initialization on a node
# whose kernel is in FIPS mode (/proc/sys/crypto/fips_enabled is 1) unless that
# OpenSSL has a FIPS provider. The distroless images ship none, so the agents
# crash-looped on FIPS-enabled nodes. MS_GO_NOSYSTEMCRYPTO=1 is the documented
# switch that disables the backend. A binary built without the backend never
# reads the kernel FIPS flag. CGO_ENABLED=0 then needs no C toolchain, and no
# libc or libcrypto in the runtime image.
#
# Keep MS_GO_NOSYSTEMCRYPTO=1 when bumping the toolchain. With Go 1.26 the
# build fails without it. From Go 1.27 on, CGO_ENABLED=0 alone selects a
# cgo-less OpenSSL backend, so the build would pass and the binary would then
# panic at startup, as the distroless static image has no libcrypto.
#
# These images are not FIPS 140 compliant. See
# https://github.com/microsoft/go/blob/microsoft/main/eng/doc/fips/README.md
#
# Running one with GODEBUG=fips140=on or GOFIPS=1 panics at startup with "FIPS
# mode requested ... but no supported crypto backend is enabled". This is the
# toolchain's own check (src/crypto/internal/backend/nobackend.go in the
# Microsoft build of Go 1.26); the README above does not cover this case.
RUN echo "Building refreshtoken with GOOS=${TARGETOS} GOARCH=${TARGETARCH}" && \
    CGO_ENABLED=0 MS_GO_NOSYSTEMCRYPTO=1 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -o refreshtoken .

# Use distroless as minimal base image to package the refreshtoken binary.
# The pinned digest must reference a multi-arch image index so BuildKit can
# resolve the matching base layer for each target architecture.
# Refer to https://github.com/GoogleContainerTools/distroless for more details
FROM gcr.io/distroless/static:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
WORKDIR /
COPY --link --from=builder /workspace/refreshtoken .
USER 65532:65532

ENTRYPOINT ["/refreshtoken"]
