# Build from repo root:
#   docker build -f approval-gate/plugin/Dockerfile -t <registry>/approval-plugin:<tag> .
FROM golang:1.25 AS builder
ARG TARGETOS
ARG TARGETARCH

WORKDIR /workspace/plugin
COPY approval-gate/plugin/go.mod approval-gate/plugin/go.sum ./
RUN go mod download
COPY approval-gate/plugin/ ./
RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-amd64} go build -a -o /out/plugin ./cmd/

FROM quay.io/argoprojlabs/argocd-ephemeral-access-plugin:v1.2.0

WORKDIR /workspace
COPY --from=builder --chmod=500 --chown=65532 /out/plugin .
USER 65532
