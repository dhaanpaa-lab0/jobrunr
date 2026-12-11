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
# mongosh (the MongoDB Shell) runs the mongosh tool type; it comes from MongoDB's own apt repository.
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates iputils-ping traceroute iperf3 bash curl gnupg \
    && curl -fsSL https://www.mongodb.org/static/pgp/server-8.0.asc | gpg --dearmor -o /usr/share/keyrings/mongodb-server-8.0.gpg \
    && echo "deb [signed-by=/usr/share/keyrings/mongodb-server-8.0.gpg] https://repo.mongodb.org/apt/debian bookworm/mongodb-org/8.0 main" > /etc/apt/sources.list.d/mongodb-org-8.0.list \
    && apt-get update \
    && apt-get install -y --no-install-recommends mongodb-mongosh \
    && apt-get purge -y --auto-remove curl gnupg \
    && rm -rf /var/lib/apt/lists/*
EXPOSE 8089
CMD ["./jobrunr"]
