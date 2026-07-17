# Build from repo root:
#   docker build -f approval-gate/api/Dockerfile -t <registry>/approval-gate-api:<tag> .
FROM golang:1.25 AS builder
ARG TARGETOS
ARG TARGETARCH

WORKDIR /workspace/api
COPY approval-gate/api/go.mod approval-gate/api/go.sum ./
RUN go mod download
COPY approval-gate/api/ ./
RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-amd64} go build -a -o /out/approval-gate-api .

FROM gcr.io/distroless/static:nonroot
WORKDIR /
COPY --from=builder /out/approval-gate-api /approval-gate-api
USER 65532:65532
EXPOSE 8090
ENTRYPOINT ["/approval-gate-api"]
