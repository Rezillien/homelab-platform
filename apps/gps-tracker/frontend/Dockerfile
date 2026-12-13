# Must be declared before the first FROM to be usable in a later FROM's
# --platform=. Empty (host default) unless the build sets --platform.
ARG TARGETPLATFORM

# Builder always runs as the host's own architecture (native, no emulation)
# even when cross-building for a different --platform target — the output
# here is arch-independent static assets, so only the final nginx stage
# needs to match the deploy target.
FROM --platform=$BUILDPLATFORM node:22-alpine AS builder
WORKDIR /app
COPY package*.json ./
RUN npm ci
COPY . .
RUN npm run build

# --platform=${TARGETPLATFORM} here (rather than relying on the top-level
# `podman build --platform` flag alone) because without an explicit
# per-stage platform, this podman/buildah setup silently pulled the host's
# native-arch base layers instead of the requested target — verified by
# extracting the layer and checking the actual ELF header, not just
# `podman inspect`'s (unreliable here) architecture field.
#
# nginx-unprivileged runs as uid 101 and listens on 8080, so the pod passes
# the gps-tracker namespace's restricted Pod Security.
FROM --platform=${TARGETPLATFORM} nginxinc/nginx-unprivileged:1.30.5-alpine
COPY --from=builder /app/dist /usr/share/nginx/html
COPY nginx.conf /etc/nginx/conf.d/default.conf
EXPOSE 8080
