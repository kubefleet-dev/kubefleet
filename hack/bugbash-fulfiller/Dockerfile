FROM mcr.microsoft.com/oss/go/microsoft/golang:1.26.11-1 AS builder
WORKDIR /workspace
COPY go.mod go.sum ./
RUN go mod download
COPY apis/ apis/
COPY pkg/ pkg/
COPY hack/bugbash-fulfiller/ hack/bugbash-fulfiller/
RUN CGO_ENABLED=1 GOOS=linux GOARCH=amd64 GOEXPERIMENT=systemcrypto go build -o fulfiller ./hack/bugbash-fulfiller/
FROM gcr.io/distroless/base:nonroot
COPY --from=builder /workspace/fulfiller /fulfiller
USER 65532:65532
ENTRYPOINT ["/fulfiller"]
