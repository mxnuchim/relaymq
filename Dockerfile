# syntax=docker/dockerfile:1
#
# The RelayMQ broker as a container image: one static binary and nothing else
# (no shell, no package manager, no CA bundle; the broker makes no outbound
# calls). About 8 MB.
#
#   docker run -p 7070:7070 -v relaymq-data:/data ghcr.io/mxnuchim/relaymq
#
# Queues persist in /data, a volume. The broker is PID 1 and runs as an
# unprivileged user (65532); `docker stop` sends SIGTERM, which drains
# requests and compacts each queue's log before it exits, as outside Docker.
#
# Built for linux/amd64 and linux/arm64 by .github/workflows/release.yml.
# The Go build runs on the builder's own platform and cross-compiles
# (CGO_ENABLED=0), so no emulation is needed for the other architecture.

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=0.0.1-dev
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o /out/relaymq ./cmd/relaymq \
 && mkdir -p /out/data

FROM scratch
COPY --from=build /out/relaymq /relaymq
# The data directory, owned by the user the broker runs as. A named volume
# mounted here starts as a copy of it, ownership included.
COPY --from=build --chown=65532:65532 /out/data /data
USER 65532:65532
ENV RELAYMQ_ADDR=:7070 \
    RELAYMQ_DATA_DIR=/data
EXPOSE 7070
VOLUME /data
# `relaymq healthcheck` asks the broker's /healthz: the image has no curl.
HEALTHCHECK --interval=10s --timeout=5s --start-period=5s --retries=3 CMD ["/relaymq", "healthcheck"]
ENTRYPOINT ["/relaymq"]

LABEL org.opencontainers.image.title="RelayMQ" \
      org.opencontainers.image.description="A lightweight, local-first message broker for background jobs, with a live UI." \
      org.opencontainers.image.source="https://github.com/mxnuchim/relaymq" \
      org.opencontainers.image.licenses="MIT"
