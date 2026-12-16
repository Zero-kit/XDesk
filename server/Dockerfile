FROM node:22-alpine AS web-builder
WORKDIR /src
COPY web/package*.json ./web/
RUN cd web && npm ci
COPY web ./web
RUN mkdir -p server/internal/webui/dist && cd web && npm run build

FROM golang:1.23-alpine AS go-builder
WORKDIR /src/server
COPY server/go.mod server/go.sum* ./
RUN go mod download
COPY server ./
COPY --from=web-builder /src/server/internal/webui/dist ./internal/webui/dist
RUN CGO_ENABLED=0 go build -ldflags="-s -w" -o /out/xdesk-server ./cmd/xdesk-server

FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY --from=go-builder /out/xdesk-server /app/xdesk-server
VOLUME ["/app/data"]
EXPOSE 8080/tcp 8080/udp 49152-49252/udp
ENV XDESK_ADDR=":8080"
ENV XDESK_DB_PATH="/app/data/xdesk.db"
ENTRYPOINT ["/app/xdesk-server"]
