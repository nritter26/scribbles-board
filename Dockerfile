# syntax=docker/dockerfile:1
FROM golang:1.26-alpine AS build

WORKDIR /src
RUN apk add --no-cache ca-certificates git

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -buildvcs=false -trimpath \
    -ldflags="-s -w" -o /out/board ./cmd/board

FROM alpine:3.22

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

# --- one-shot Garage bootstrap -------------------------------------------
# The official Garage image is distroless; this target adds a shell and the
# init script while copying the exact same Garage CLI binary.
FROM dxflrs/garage:v2.6.0 AS garage-bin

FROM alpine:3.22 AS garage-init
RUN apk add --no-cache ca-certificates && mkdir -p /var/lib/garage/meta
COPY --from=garage-bin /garage /usr/local/bin/garage
COPY docker/garage-init.sh /usr/local/bin/garage-init.sh
RUN chmod 0755 /usr/local/bin/garage /usr/local/bin/garage-init.sh
ENTRYPOINT ["/bin/sh", "/usr/local/bin/garage-init.sh"]
