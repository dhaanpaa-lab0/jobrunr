# Multi-architecture Dockerfile for jobrunr
# Supports both arm64 and amd64 architectures

# Stage 1: Build the frontend
FROM node:20-alpine AS frontend-builder
WORKDIR /app
COPY web/package.json web/package-lock.json* ./web/
RUN cd web && npm install
COPY web ./web/
RUN cd web && npm run build

# Stage 2: Build the Go application
FROM golang:1.24.3-alpine AS backend-builder
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=frontend-builder /app/web/dist ./web/dist
# Build for the target architecture (will be determined at build time)
RUN go build -o jobrunr

# Stage 3: Create the final image
FROM alpine:latest
WORKDIR /app
COPY --from=backend-builder /app/jobrunr .
COPY --from=backend-builder /app/tools ./tools
RUN apk add --no-cache iputils traceroute iperf3
EXPOSE 8089
CMD ["./jobrunr"]