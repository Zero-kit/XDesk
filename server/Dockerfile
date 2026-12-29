FROM --platform=$BUILDPLATFORM node:22-alpine AS web-builder
WORKDIR /src
ARG XDESK_REVISION=""
COPY web/package*.json ./web/
RUN --mount=type=cache,target=/root/.npm cd web && npm ci
COPY web/index.html web/tsconfig*.json web/vite.config.ts web/tailwind.config.js web/postcss.config.js ./web/
COPY web/src ./web/src
COPY web/public ./web/public
COPY config/release-history.json ./config/release-history.json
COPY server/internal/messages/catalog.json ./server/internal/messages/catalog.json
RUN mkdir -p server/internal/webui/dist && cd web && npm run build

FROM --platform=$BUILDPLATFORM golang:1.26.12-alpine AS go-builder
ARG TARGETOS
ARG TARGETARCH
ARG TARGETPLATFORM
ARG XDESK_REVISION=""
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /src/server
COPY server/go.mod server/go.sum* ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY server ./
COPY --from=web-builder /src/server/internal/webui/dist ./internal/webui/dist
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
  set -eu; \
  case "$XDESK_REVISION" in *[!0-9a-f]*) exit 1;; esac; \
  CGO_ENABLED=0 GOOS="$TARGETOS" GOARCH="$TARGETARCH" go build -ldflags="-s -w -X main.revision=$XDESK_REVISION" -o /out/xdesk-server ./cmd/xdesk-server; \
  target=${TARGETPLATFORM#*/}; \
  build_info=$(go version -m /out/xdesk-server); \
  if ! printf '%s\n' "$build_info" | grep -Fxq "$(printf '\tbuild\tGOOS=%s' "${TARGETPLATFORM%%/*}")" \
    || ! printf '%s\n' "$build_info" | grep -Fxq "$(printf '\tbuild\tGOARCH=%s' "${target%%/*}")"; then \
    printf 'xdesk-server does not match image platform %s\n%s\n' "$TARGETPLATFORM" "$build_info" >&2; \
    exit 1; \
  fi

FROM alpine:3.20
RUN adduser -D -H -u 10001 xdesk && mkdir -p /app/data && chown xdesk:xdesk /app/data
WORKDIR /app
COPY --from=go-builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=go-builder /usr/share/zoneinfo /usr/share/zoneinfo
COPY --from=go-builder --chown=0:0 --chmod=0555 /out/xdesk-server /app/xdesk-server
USER xdesk
VOLUME ["/app/data"]
EXPOSE 8080/tcp 8080/udp 49152-49252/udp
ENV XDESK_ADDR=":8080"
ENV XDESK_DB_PATH="/app/data/xdesk.db"
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD ["/app/xdesk-server", "-healthcheck"]
ENTRYPOINT ["/app/xdesk-server"]
