# Multi-architecture Dockerfile for jobrunr
# Supports both arm64 and amd64 architectures.
# Debian (glibc) based: the DuckDB driver needs CGO and prebuilt glibc libraries.

# Stage 1: Build the Go application (templ templates are generated first)
FROM golang:1.26.3-bookworm AS builder
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go tool templ generate
# Build natively for the target architecture (CGO is required for DuckDB)
RUN CGO_ENABLED=1 go build -o jobrunr

# Stage 2: Create the final image
FROM debian:bookworm-slim
WORKDIR /app
COPY --from=builder /app/jobrunr .
COPY --from=builder /app/tools ./tools
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates iputils-ping traceroute iperf3 bash \
    && rm -rf /var/lib/apt/lists/*
EXPOSE 8089
CMD ["./jobrunr"]
