# syntax=docker/dockerfile:1.7
ARG GO_IMAGE=golang:1.26-bookworm
ARG RUNTIME_IMAGE=debian:bookworm-slim
ARG XRAY_IMAGE=ghcr.io/xtls/xray-core:26.9.9
FROM ${XRAY_IMAGE} AS xray

FROM --platform=$BUILDPLATFORM ${GO_IMAGE} AS builder
WORKDIR /src
ENV CGO_ENABLED=0 GOTOOLCHAIN=local
ARG GOPROXY=https://proxy.golang.org,direct
ENV GOPROXY=${GOPROXY}

COPY go.mod go.sum ./
RUN --mount=type=cache,id=tunoryx-go-mod,target=/go/pkg/mod,sharing=locked \
    go mod download

COPY scripts/install-font.sh ./scripts/install-font.sh
COPY cmd/ ./cmd/
RUN --mount=type=cache,id=tunoryx-vazirmatn-v33.003,target=/var/cache/tunoryx-font,sharing=locked \
    set -eu; \
    for name in vazirmatn.woff2 vazirmatn-OFL.txt; do \
        if [ ! -s "cmd/tunoryx/web/$name" ] && [ -s "/var/cache/tunoryx-font/$name" ]; then \
            cp "/var/cache/tunoryx-font/$name" "cmd/tunoryx/web/$name"; \
        fi; \
    done; \
    sh scripts/install-font.sh; \
    cp cmd/tunoryx/web/vazirmatn.woff2 cmd/tunoryx/web/vazirmatn-OFL.txt /var/cache/tunoryx-font/

COPY internal/ ./internal/
ARG TARGETOS
ARG TARGETARCH
RUN --mount=type=cache,id=tunoryx-go-mod,target=/go/pkg/mod,sharing=locked \
    --mount=type=cache,id=tunoryx-go-build,target=/root/.cache/go-build,sharing=locked \
    GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -buildvcs=false -trimpath -tags with_utls -ldflags='-s -w' -o /out/tunoryx ./cmd/tunoryx

FROM ${RUNTIME_IMAGE} AS runtime
COPY --from=xray /usr/local/bin/xray /usr/local/bin/xray
WORKDIR /app
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates libsqlite3-0 \
    && rm -rf /var/lib/apt/lists/* \
    && install -d -m 0700 -o 65532 -g 65532 /app/data

COPY --from=builder --chmod=0755 /out/tunoryx /usr/local/bin/tunoryx
COPY configs/ ./configs/
COPY licenses/ ./licenses/
COPY --from=builder /src/cmd/tunoryx/web/vazirmatn-OFL.txt ./licenses/vazirmatn-OFL.txt

ENV HOME=/app/data \
    DASHBOARD_HOST=127.0.0.1 \
    DASHBOARD_PORT=9090
USER 65532:65532
EXPOSE 7890/tcp 9090/tcp
STOPSIGNAL SIGTERM
ENTRYPOINT ["/usr/local/bin/tunoryx"]
CMD ["serve"]
