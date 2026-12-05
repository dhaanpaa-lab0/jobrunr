# Docker Build Instructions for Job Runner (jobrunr)

This document provides instructions for building and using the Docker image for jobrunr, which supports both arm64 and amd64 architectures.

## Prerequisites

- Docker installed on your system
- Docker Buildx enabled (included in Docker Desktop and recent Docker Engine versions)

## Building the Docker Image

### Using justfile (Recommended)

The project includes justfile commands for building Docker images:

```bash
# Build a single-architecture image
task docker-build

# Build a multi-architecture image (arm64 and amd64)
task docker-build-multi

# Build and push a multi-architecture image to a registry
task docker-build-push TAG=myregistry.com/myuser/jobrunr:latest
```

### Manual Docker Commands

#### Single Architecture Build

To build for your current architecture:

```bash
docker build -t jobrunr:latest .
```

#### Multi-Architecture Build

To build for both arm64 and amd64 architectures:

1. Create and use a new builder instance with multi-architecture support:

```bash
docker buildx create --name mybuilder --use
docker buildx inspect --bootstrap
```

2. Build and push the multi-architecture image:

```bash
docker buildx build --platform linux/amd64,linux/arm64 -t yourusername/jobrunr:latest --push .
```

Replace `yourusername` with your Docker Hub username or your container registry path.

## Running the Docker Image

```bash
docker run -p 8089:8089 jobrunr:latest
```

The application will be accessible at http://localhost:8089

## Configuration

The container runs `./jobrunr` (the `serve` command) from `/app`. Settings follow
the same precedence as in the main [README](README.md#configuration): flags,
then `JOBRUNR_*` environment variables, then a config file, then defaults.
`.env` and `jobrunr.*` files are not copied into the image, so supply settings at
runtime.

### Environment variables

```bash
docker run -p 8089:8089 -e JOBRUNR_BRAND="Acme Ops" jobrunr:latest
# or from a file (docker reads it; the app does not need it inside the image)
docker run -p 8089:8089 --env-file .env jobrunr:latest
```

| Variable | Default | Description |
|---|---|---|
| `JOBRUNR_BRAND` | `Job Runner` | Product name in the UI |
| `JOBRUNR_PORT` | `8089` | Listen port (if you change it, also change the `-p` mapping) |
| `JOBRUNR_WORKERS` | `4` | Jobs that may run at once |
| `JOBRUNR_RETENTION_DAYS` | `30` | Days to keep finished jobs; `0` keeps everything |

### Config file

Mount a config file (see `jobrunr.example.yaml`) at `/app/jobrunr.yaml`, where it
is found automatically, or anywhere else and point at it with `--config`:

```bash
docker run -p 8089:8089 -v $(pwd)/jobrunr.yaml:/app/jobrunr.yaml:ro jobrunr:latest
docker run -p 8089:8089 -v $(pwd)/prod.yaml:/etc/jobrunr.yaml:ro jobrunr:latest ./jobrunr --config /etc/jobrunr.yaml
```

### Flags and other commands

Arguments after the image name replace the default command, so include `./jobrunr`:

```bash
docker run -p 9000:9000 jobrunr:latest ./jobrunr --port 9000 --workers 8
# show the effective configuration inside the container
docker run --rm -e JOBRUNR_WORKERS=2 jobrunr:latest ./jobrunr config
```

### docker compose

```yaml
services:
  jobrunr:
    image: jobrunr:latest
    ports: ["8089:8089"]
    environment:
      JOBRUNR_BRAND: Acme Ops
      JOBRUNR_WORKERS: "4"
    volumes:
      - ./tools:/app/tools
      - jobrunr-data:/app/data
      - jobrunr-output:/app/output
volumes:
  jobrunr-data:
  jobrunr-output:
```

## Persistent data

To keep tools, job data (including scheduled jobs) and saved CSV results across container restarts, mount volumes:

```bash
docker run -p 8089:8089 -v /path/to/tools:/app/tools -v jobrunr-data:/app/data -v jobrunr-output:/app/output jobrunr:latest
```

`/app/output` holds the CSV files of SQL/MongoDB tools that have `csv: true`; mount a
host directory there to pick them up outside the container.

## Building with GitHub Actions

You can also set up GitHub Actions to automatically build and publish multi-architecture Docker images. Here's a sample workflow:

```yaml
name: Build and Push Docker Image

on:
  push:
    branches: [ main ]
  pull_request:
    branches: [ main ]

jobs:
  build:
    runs-on: ubuntu-latest
    steps:
      - name: Checkout code
        uses: actions/checkout@v3

      - name: Set up QEMU
        uses: docker/setup-qemu-action@v2

      - name: Set up Docker Buildx
        uses: docker/setup-buildx-action@v2

      - name: Login to DockerHub
        uses: docker/login-action@v2
        with:
          username: ${{ secrets.DOCKERHUB_USERNAME }}
          password: ${{ secrets.DOCKERHUB_TOKEN }}

      - name: Build and push
        uses: docker/build-push-action@v4
        with:
          context: .
          platforms: linux/amd64,linux/arm64
          push: true
          tags: yourusername/jobrunr:latest
```
