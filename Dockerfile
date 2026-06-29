# syntax=docker/dockerfile:1

# Build stage: compile a static binary (CGO disabled, modernc.org/sqlite is pure Go).
FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/server ./cmd/server

# Runtime stage: small Alpine image, non-root, with a writable /data volume.
FROM alpine:3.21
RUN apk add --no-cache wget \
    && adduser -D -u 10001 app \
    && mkdir -p /data && chown app /data
WORKDIR /app
COPY --from=build /out/server /app/server
COPY html /app/html
USER app
EXPOSE 8080
ENV ADDR=:8080 \
    DB_PATH=/data/aliment.db \
    STATIC_DIR=/app/html
VOLUME ["/data"]
ENTRYPOINT ["/app/server"]
