# Must be declared before the first FROM to be usable in a later FROM's
# --platform=. Empty (host default) unless the build sets --platform.
ARG TARGETPLATFORM

# Builder always runs as the host's own architecture (native, no emulation)
# even when cross-building for a different --platform target; TARGETARCH
# feeds the Go cross-compile instead, which is what actually needs to match
# the target.
FROM --platform=$BUILDPLATFORM golang:1.25-alpine AS builder
ARG TARGETOS=linux
ARG TARGETARCH
WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

COPY cmd/ cmd/
COPY internal/ internal/
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -o /out/server ./cmd/server
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -o /out/simulate ./cmd/simulate

# Optional target: the fake-tracker traffic generator, for demos without
# real hardware. Selected in compose via `build.target: simulate`.
FROM alpine:3.21 AS simulate
RUN adduser -D -u 10001 app
WORKDIR /app
COPY --from=builder /out/simulate .
USER app
ENTRYPOINT ["./simulate"]

# Default target (last stage wins when no --target is given): the
# ingest/query server.
#
# No RUN here (unlike the simulate stage) on purpose: this stage
# is built for the deploy target's architecture, and a numeric USER with no
# RUN steps lets it build cross-arch without needing qemu on the build host.
# /data is always a mounted volume (PVC in k8s, named volume in compose) that
# overlays whatever's baked into the image, so no adduser/mkdir/chown needed
# — Kubernetes/compose own that directory's real ownership at mount time.
#
# --platform=${TARGETPLATFORM} here (rather than relying on the top-level
# `podman build --platform` flag alone) because without an explicit
# per-stage platform, this podman/buildah setup silently pulled the host's
# native-arch base layers instead of the requested target — verified by
# extracting the layer and checking the actual ELF header, not just
# `podman inspect`'s (unreliable here) architecture field.
FROM --platform=${TARGETPLATFORM} alpine:3.21 AS server
WORKDIR /app
COPY --from=builder /out/server .
USER 10001:10001
EXPOSE 8080
ENTRYPOINT ["./server"]
