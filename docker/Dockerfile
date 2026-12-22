# syntax=docker/dockerfile:1
# Single image: the web UI is embedded in the Go binary, so no static files at runtime.

# glibc builder: on musl `npm ci` fails to install the rolldown binding (npm/cli#4828); throwaway stage.
FROM node:26-bookworm-slim AS web
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
# API is same-origin behind the reverse proxy.
ENV VITE_API_URL=/api/v1
RUN npm run build

FROM golang:1.27.5 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /web/dist ./internal/web/dist
# The HTTP healthcheck probe copied into app containers (internal/healthprobe).
RUN for arch in amd64 arm64; do \
      CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -trimpath -ldflags "-s -w" \
        -o internal/healthprobe/bin/healthprobe-linux-$arch ./cmd/healthprobe; \
    done
ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILD_DATE=unknown

ARG GO_TAGS="enterprise"
ARG LICENSE_KEYRING=""
# The Goma Gateway release to provision, from versions.miabi.io; empty keeps the build's fallback.
ARG GOMA_VERSION=""
ARG RUNNER_VERSION=""
RUN CGO_ENABLED=0 go build -tags "${GO_TAGS}" \
    -ldflags "-s -w -X github.com/miabi-io/miabi/internal/config.Version=${VERSION} -X github.com/miabi-io/miabi/internal/config.CommitID=${COMMIT} -X github.com/miabi-io/miabi/internal/config.BuildDate=${BUILD_DATE} -X github.com/miabi-io/miabi/internal/enterprise.embeddedKeyring=${LICENSE_KEYRING} -X github.com/miabi-io/miabi/pkg/bundled.gatewayVersion=${GOMA_VERSION} -X github.com/miabi-io/miabi/pkg/bundled.runnerVersion=${RUNNER_VERSION}" \
    -o /out/miabi ./cmd/miabi

FROM alpine:3.25
# Re-declare build args in this stage so they are in scope for the labels below.
ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILD_DATE=unknown
LABEL org.opencontainers.image.title="Miabi" \
      org.opencontainers.image.description="The open-source platform for building and operating your own cloud — API + web UI in a single binary." \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${COMMIT}" \
      org.opencontainers.image.authors="Jonas Kaninda" \
      org.opencontainers.image.vendor="miabi-io" \
      org.opencontainers.image.url="https://github.com/miabi-io/miabi" \
      org.opencontainers.image.source="https://github.com/miabi-io/miabi" \
      org.opencontainers.image.documentation="https://github.com/miabi-io/miabi#readme" \
      org.opencontainers.image.licenses="AGPL-3.0-or-later"

RUN apk add --no-cache ca-certificates tzdata \
    && addgroup -g 10001 miabi \
    && adduser -u 10001 -G miabi -s /sbin/nologin -D -H miabi \
    && mkdir -p /var/lib/miabi/logs /etc/goma/providers \
    && chown -R miabi:miabi /var/lib/miabi /etc/goma/providers
COPY --from=build /out/miabi /usr/local/bin/miabi
ENV MIABI_LOG_DIR=/var/lib/miabi/logs
EXPOSE 9000

HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
    CMD wget -q -O - http://127.0.0.1:9000/healthz >/dev/null 2>&1 || exit 1
ENTRYPOINT ["/usr/local/bin/miabi"]
CMD ["server"]