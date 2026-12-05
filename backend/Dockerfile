# syntax=docker/dockerfile:1

FROM node:22-bookworm-slim AS dashboard
WORKDIR /dashboard
COPY app/package.json app/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY app/ ./
RUN npm run build

FROM golang:1.26-bookworm AS build
WORKDIR /src
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/vanid ./cmd/vanid

# Piper is the local TTS engine. The low-quality English voices are intentional:
# they keep inference fast while being much more natural than formant TTS.
FROM debian:bookworm-slim AS tts
ARG TARGETARCH
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates curl tar gzip \
    && rm -rf /var/lib/apt/lists/*
RUN set -eux; \
    case "${TARGETARCH:-amd64}" in \
      amd64) archive="piper_linux_x86_64.tar.gz" ;; \
      arm64) archive="piper_linux_aarch64.tar.gz" ;; \
      arm)   archive="piper_linux_armv7l.tar.gz" ;; \
      *) echo "unsupported TARGETARCH: ${TARGETARCH}" >&2; exit 1 ;; \
    esac; \
    curl -fsSL --retry 3 -o /tmp/piper.tar.gz \
      "https://github.com/rhasspy/piper/releases/download/2023.11.14-2/${archive}"; \
    tar -xzf /tmp/piper.tar.gz -C /opt; \
    rm -f /tmp/piper.tar.gz; \
    mkdir -p /opt/piper/models; \
    base="https://huggingface.co/rhasspy/piper-voices/resolve/main/en/en_US"; \
    curl -fsSL --retry 3 -o /opt/piper/models/en_US-ryan-low.onnx \
      "$base/ryan/low/en_US-ryan-low.onnx"; \
    curl -fsSL --retry 3 -o /opt/piper/models/en_US-ryan-low.onnx.json \
      "$base/ryan/low/en_US-ryan-low.onnx.json"; \
    curl -fsSL --retry 3 -o /opt/piper/models/en_US-lessac-low.onnx \
      "$base/lessac/low/en_US-lessac-low.onnx"; \
    curl -fsSL --retry 3 -o /opt/piper/models/en_US-lessac-low.onnx.json \
      "$base/lessac/low/en_US-lessac-low.onnx.json"

FROM debian:bookworm-slim AS runtime
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates tzdata libstdc++6 libgomp1 \
    && rm -rf /var/lib/apt/lists/*
WORKDIR /app
COPY --from=tts /opt/piper /opt/piper
COPY --from=build /out/vanid /usr/local/bin/vanid
COPY --from=dashboard /dashboard/dist /app/web
ENV VANI_ADDR=:8080 \
    VANI_DATA_DIR=/data \
    VANI_WEB_DIR=/app/web \
    LD_LIBRARY_PATH=/opt/piper \
    VANI_PIPER_BIN=/opt/piper/piper \
    VANI_PIPER_DATA=/opt/piper/espeak-ng-data \
    VANI_TTS_MODEL_MAN=/opt/piper/models/en_US-ryan-low.onnx \
    VANI_TTS_MODEL_WOMAN=/opt/piper/models/en_US-lessac-low.onnx \
    VANI_TTS_CACHE_DIR=/data/tts-cache
VOLUME ["/data"]
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/vanid"]
