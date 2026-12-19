# syntax=docker/dockerfile:1
# Multi-stage hardened container for Moving Management (FastAPI + SvelteKit PWA + MCP + ffmpeg + cloudflared).

ARG PYTHON_IMAGE=python:3.12-slim-bookworm
ARG NODE_IMAGE=node:22-bookworm-slim
ARG UV_IMAGE=ghcr.io/astral-sh/uv:0.13.9
ARG CLOUDFLARED_IMAGE=cloudflare/cloudflared:latest
ARG DBMATE_IMAGE=ghcr.io/amacneil/dbmate:latest

FROM ${UV_IMAGE} AS uv
FROM ${CLOUDFLARED_IMAGE} AS cloudflared
FROM ${DBMATE_IMAGE} AS dbmate

# Stage 1: build the static SvelteKit PWA
FROM ${NODE_IMAGE} AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

# Stage 2: install Python dependencies with uv
FROM ${PYTHON_IMAGE} AS python-deps
COPY --from=uv /uv /usr/local/bin/uv
ENV UV_COMPILE_BYTECODE=1 UV_LINK_MODE=copy UV_PYTHON_DOWNLOADS=never UV_PROJECT_ENVIRONMENT=/opt/venv
WORKDIR /src
COPY pyproject.toml uv.lock ./
RUN uv sync --locked --no-dev --no-install-project
COPY moving/ ./moving/
RUN uv sync --locked --no-dev --no-editable

# Stage 3: minimal non-root runtime
FROM ${PYTHON_IMAGE} AS app
ENV PATH=/opt/venv/bin:$PATH PYTHONDONTWRITEBYTECODE=1 PYTHONUNBUFFERED=1 WEB_DIR=/opt/moving/web MEDIA_DIR=/data/media
RUN groupadd --system --gid 10001 moving \
    && useradd --system --uid 10001 --gid moving --no-create-home --shell /usr/sbin/nologin moving \
    && apt-get update \
    && apt-get install -y --no-install-recommends ffmpeg ca-certificates \
    && rm -rf /var/lib/apt/lists/* \
    && mkdir -p /data/media /opt/moving \
    && chown -R moving:moving /data/media /opt/moving

COPY --from=python-deps /opt/venv /opt/venv
COPY --from=web /src/web/build /opt/moving/web
COPY --from=cloudflared /usr/local/bin/cloudflared /usr/local/bin/cloudflared
COPY --from=dbmate /usr/local/bin/dbmate /usr/local/bin/dbmate
COPY db/migrations /opt/moving/db/migrations
COPY ops /opt/moving/ops
RUN chmod +x /opt/moving/ops/app-entry.sh /opt/moving/ops/deploy.sh /opt/moving/ops/backup.sh

USER moving:moving
EXPOSE 8000
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
    CMD ["python", "-c", "import urllib.request as u; u.urlopen('http://127.0.0.1:8000/healthz', timeout=4)"]
CMD ["/opt/moving/ops/app-entry.sh"]
