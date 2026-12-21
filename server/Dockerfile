FROM --platform=$BUILDPLATFORM node:22-alpine AS web-builder
WORKDIR /src
COPY web/package*.json ./web/
RUN cd web && npm ci
COPY web ./web
COPY server/internal/messages/catalog.json ./server/internal/messages/catalog.json
RUN mkdir -p server/internal/webui/dist && cd web && npm run build

FROM --platform=$BUILDPLATFORM golang:1.24-alpine AS go-builder
ARG TARGETOS=linux
ARG TARGETARCH=amd64
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /src/server
COPY server/go.mod server/go.sum* ./
RUN go mod download
COPY server ./
COPY --from=web-builder /src/server/internal/webui/dist ./internal/webui/dist
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -ldflags="-s -w" -o /out/xdesk-server ./cmd/xdesk-server

FROM alpine:3.20
RUN adduser -D -u 10001 xdesk && mkdir -p /app/data && chown -R xdesk:xdesk /app
WORKDIR /app
COPY --from=go-builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=go-builder /usr/share/zoneinfo /usr/share/zoneinfo
COPY --from=go-builder --chown=xdesk:xdesk /out/xdesk-server /app/xdesk-server
USER xdesk
VOLUME ["/app/data"]
EXPOSE 8080/tcp 8080/udp 49152-49252/udp
ENV XDESK_ADDR=":8080"
ENV XDESK_DB_PATH="/app/data/xdesk.db"
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD wget -qO- http://127.0.0.1:8080/api/health >/dev/null || exit 1
ENTRYPOINT ["/app/xdesk-server"]
