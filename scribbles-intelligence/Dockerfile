# syntax=docker/dockerfile:1
FROM golang:1.26-alpine AS build

WORKDIR /src
RUN apk add --no-cache ca-certificates git

COPY go.mod go.sum ./
RUN go mod download

COPY cmd ./cmd
COPY config ./config
COPY internal ./internal
RUN CGO_ENABLED=0 GOOS=linux go build -buildvcs=false -trimpath \
    -ldflags="-s -w" -o /out/intelligence ./cmd/intelligence

FROM alpine:3.22
LABEL org.opencontainers.image.title="Scribbles Intelligence" \
      org.opencontainers.image.description="Training report service for Scribbles Cloud: metrics, analysis, LLM narration and Telegram"

RUN apk add --no-cache ca-certificates tzdata wget \
    && addgroup -S -g 10001 intelligence \
    && adduser -S -D -H -u 10001 -G intelligence intelligence \
    && mkdir -p /data \
    && chown intelligence:intelligence /data

WORKDIR /app
COPY --from=build /out/intelligence /usr/local/bin/intelligence

USER intelligence
ENV INTELLIGENCE_DB_PATH=/data/intelligence.db \
    HTTP_ADDR=:8090 \
    TIMEZONE=UTC

EXPOSE 8090
VOLUME ["/data"]

HEALTHCHECK --interval=30s --timeout=5s --start-period=15s --retries=5 \
    CMD wget -qO- http://127.0.0.1:8090/healthz || exit 1

ENTRYPOINT ["intelligence"]
