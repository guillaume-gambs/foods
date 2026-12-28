# syntax=docker/dockerfile:1

# Build stage: runs on the machine that builds, and cross-compiles a static binary
# for the target (CGO disabled, modernc.org/sqlite is pure Go).
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
ARG TARGETOS TARGETARCH TARGETVARIANT
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN mkdir -p /out/data && CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH GOARM=${TARGETVARIANT#v} \
    go build -trimpath -ldflags="-s -w" -o /out/server ./cmd/server

# Runtime stage: small Alpine image, non-root, with a writable /data volume. It has
# no RUN: that would need an ARM emulator to build the image of the Pi on a PC.
FROM alpine:3.24
WORKDIR /app
COPY --from=build /out/server /app/server
COPY --from=build --chown=10001:10001 /out/data /data
COPY html /app/html
USER 10001:10001
EXPOSE 8080
ENV ADDR=:8080 \
    DB_PATH=/data/aliment.db \
    STATIC_DIR=/app/html
VOLUME ["/data"]
ENTRYPOINT ["/app/server"]
