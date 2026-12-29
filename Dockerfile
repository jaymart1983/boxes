# syntax=docker/dockerfile:1
# Multi-stage hardened Go + SvelteKit 5 + ffmpeg container for Boxes (homelab-ops/platform).

ARG GO_IMAGE=golang:1.26-bookworm
ARG NODE_IMAGE=node:22-bookworm-slim
ARG DBMATE_IMAGE=ghcr.io/amacneil/dbmate:latest
ARG RUNTIME_IMAGE=debian:bookworm-slim

FROM ${DBMATE_IMAGE} AS dbmate

# Stage 1: build the static SvelteKit 5 PWA
FROM ${NODE_IMAGE} AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
COPY web/vendor ./vendor
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

# Stage 2: compile standalone Go binary with embedded SvelteKit 5 build
FROM ${GO_IMAGE} AS go-build
WORKDIR /src
COPY go.mod go.sum webembed.go ./
COPY vendor/ ./vendor/
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY --from=web /src/web/build ./web/build
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -mod=vendor -trimpath -ldflags="-s -w" -o /out/boxes ./cmd/boxes

# Stage 3: minimal non-root runtime with ffmpeg + dbmate + curl (healthcheck)
FROM ${RUNTIME_IMAGE} AS runtime
ARG APP_COMMIT=""
RUN apt-get update && apt-get install -y --no-install-recommends \
        ca-certificates \
        curl \
        ffmpeg \
    && rm -rf /var/lib/apt/lists/* \
    && groupadd --gid 10001 app \
    && useradd --uid 10001 --gid 10001 --home-dir /nonexistent --shell /usr/sbin/nologin app

WORKDIR /opt/boxes
COPY --from=dbmate /usr/local/bin/dbmate /usr/local/bin/dbmate
COPY --from=go-build /out/boxes /usr/local/bin/boxes
COPY db/migrations ./db/migrations

RUN mkdir -p /data/media && chown -R 10001:10001 /data /opt/boxes

USER 10001:10001
ENV APP_SLUG=boxes \
    APP_NAME=Boxes \
    APP_COMMIT=${APP_COMMIT} \
    APP_LISTEN_ADDR=:8080 \
    MEDIA_DIR=/data/media

EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=15s --retries=3 \
    CMD curl -fsS http://127.0.0.1:8080/healthz || exit 1

ENTRYPOINT ["/usr/local/bin/boxes"]
