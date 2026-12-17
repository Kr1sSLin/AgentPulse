# syntax=docker/dockerfile:1

FROM --platform=$BUILDPLATFORM node:22-alpine AS web-builder
WORKDIR /src
COPY shared/ ./shared/
COPY web/package.json web/package-lock.json* ./web/
WORKDIR /src/web
RUN npm install --no-audit --no-fund
COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.24-alpine AS go-builder
ARG TARGETOS
ARG TARGETARCH

WORKDIR /src
COPY server/go.mod server/go.sum ./server/
WORKDIR /src/server
RUN go mod download

COPY server/ ./
COPY --from=web-builder /src/web/dist ./internal/webdist/dist
RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-amd64} \
    go build -trimpath -ldflags="-s -w" -o /out/agentpulse-server ./cmd/agentpulse-server

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY --from=go-builder /out/agentpulse-server /usr/local/bin/agentpulse-server

VOLUME ["/data"]
EXPOSE 8080

ENV AGENTPULSE_ADDR=:8080 \
    AGENTPULSE_DATA_DIR=/data

HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 \
  CMD wget -qO- http://127.0.0.1:8080/healthz || exit 1

ENTRYPOINT ["/usr/local/bin/agentpulse-server"]
