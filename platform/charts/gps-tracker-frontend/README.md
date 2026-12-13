# gps-tracker-frontend

`gps-tracker-frontend` as a k3s Deployment + Service + `Ingress`, picked up
by k3s's already-running Traefik — no new ingress controller needed, per
`docs/gps-tracker.md`'s "Why Traefik, not
ingress-nginx". Part of the k3s rollout.

## Image

CI builds `apps/gps-tracker/frontend/Dockerfile` and pushes it to
`ghcr.io/rezillien/homelab-platform/gps-tracker-frontend`. `image.tag` has no default: set a
CI tag, quoted. From a private registry, the namespace needs a pull Secret.

## Routing: LAN-only, no host yet

`ingress.host` defaults to `""` (no host restriction — matches every
request to Traefik on the k3s node's IP), per the plan's scope: "Confirm
the app is reachable at some `http://10.20.88.183/...` path ... no public
DNS or firewall change yet."+ (the `edge` VM / public DNS phase)
is what eventually points a real hostname (`tracker.example.com` or similar)
here — set `ingress.host` once that lands, don't invent a hostname now.

## What this chart does *not* know

The actual frontend image's `nginx.conf` (or whatever serves it) is what
decides how requests to `/api`, `/ws`, etc. get proxied to
`gps-tracker-server` — see `backend.serviceName`/`backend.servicePort` in
`values.yaml` for the in-cluster address it should target, mirroring how
`docker-compose.yml`'s frontend container already reaches `backend:8080` by
container name today. This chart can't verify that routing is correct since
the image (and its `nginx.prod.conf`) isn't recoverable from this repo
either — verify it once a planned change unblocks a real image.

## Install

Flux deploys it. By hand:

```bash
helm install gps-tracker-frontend . \
  --namespace gps-tracker --create-namespace \
  --set-string image.tag=<ci tag>
```

## Values worth reviewing

| Key | Purpose |
| --- | --- |
| `image.tag` | required: a CI tag, `src-<tree>` |
| `imagePullSecrets` | `gitlab-registry` (sops, `scripts/gen-registry-pull-secret.sh`) |
| `ingress.host` | leave `""` for LAN-only, no-hostname routing until the `edge`/DNS phase lands |
| `ingress.ingressClassName` | `traefik` — k3s's bundled default, already running |
