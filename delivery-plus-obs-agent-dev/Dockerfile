# syntax=docker/dockerfile:1
FROM golang:1.22-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/obs-agent ./cmd/agent

# Static binary, no shell, no package manager.
# The image runs as root on purpose: Docker's log files are root-owned (0640).
# Compose drops every capability, mounts the log directory read-only and uses a
# read-only root filesystem, so root inside the container is heavily restricted.
FROM gcr.io/distroless/static-debian12
COPY --from=build /out/obs-agent /obs-agent
ENTRYPOINT ["/obs-agent"]
