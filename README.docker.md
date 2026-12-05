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

## Environment Variables

The Docker image doesn't currently use any environment variables, but you can mount volumes for persistent data if needed:

```bash
docker run -p 8089:8089 -v /path/to/tools:/app/tools jobrunr:latest
```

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
