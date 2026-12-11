# syntax=docker/dockerfile:1
FROM golang:1.26-alpine AS build

WORKDIR /src
RUN apk add --no-cache ca-certificates git

COPY go.mod go.sum ./
RUN go mod download

# Copy only the Go sources and migrations. The reference API in scribs/ and
# deployment secrets never enter the build stage.
COPY cmd ./cmd
COPY internal ./internal
COPY migrations ./migrations
RUN CGO_ENABLED=0 GOOS=linux go build -buildvcs=false -trimpath \
    -ldflags="-s -w" -o /out/board ./cmd/board

FROM alpine:3.22
LABEL org.opencontainers.image.title="Scribbles Board" \
      org.opencontainers.image.description="Self-hosted kanban board with a Scribbles operations console, MLflow, Loki and notifications"

RUN apk add --no-cache ca-certificates tzdata \
    && addgroup -S -g 10001 board \
    && adduser -S -D -H -u 10001 -G board board \
    && mkdir -p /data \
    && chown board:board /data

WORKDIR /app
COPY --from=build /out/board /usr/local/bin/board

USER board
ENV BOARD_ADDR=:8080 \
    BOARD_MODE=ai \
    BOARD_DB_PATH=/data/board.db \
    BOARD_DATA_DIR=/data \
    HOOK_LISTEN=:8181

EXPOSE 8080 8181
VOLUME ["/data"]

HEALTHCHECK --interval=30s --timeout=5s --start-period=15s --retries=5 \
    CMD wget -qO- http://127.0.0.1:8080/healthz || exit 1

ENTRYPOINT ["board"]
