# homelab-platform

[![CI](https://github.com/Rezillien/homelab-platform/actions/workflows/ci.yml/badge.svg)](https://github.com/Rezillien/homelab-platform/actions/workflows/ci.yml)
[![Release](https://github.com/Rezillien/homelab-platform/actions/workflows/release.yml/badge.svg)](https://github.com/Rezillien/homelab-platform/actions/workflows/release.yml)
[![Latest release](https://img.shields.io/github/v/release/Rezillien/homelab-platform?sort=semver)](https://github.com/Rezillien/homelab-platform/releases/latest)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

A small, production-style Kubernetes platform and the apps that run on it:
GitOps with Flux, sops-encrypted secrets, default-deny networking, a public
edge reached through a dial-out tunnel, and guard rails that let any tool
propose a change but none apply it.

| | What | Where |
|---|---|---|
| 🗺️ | **Infinimap**: an endless shared map a small language model fills in, live at [map.kazior.dev](https://map.kazior.dev) | [`apps/infinimap`](apps/infinimap/) · [docs](docs/infinimap.md) |
| 🔭 | **AgentView**: a Kubernetes operator and MCP server that gives AI coding tools a read-only, policy-filtered view of a cluster | [`apps/agentview`](apps/agentview/) · [docs](docs/agentview.md) |
| 📍 | **GPS tracker**: ESP32 trackers, a Go backend and a live map | [`apps/gps-tracker`](apps/gps-tracker/) · [docs](docs/gps-tracker.md) |
| 🧱 | **The platform**: Helm charts and the Flux tree for k3s | [`platform/`](platform/) · [docs](docs/platform.md) |
| 🛡️ | **Guard rails**: who can change what, and the checks that hold it | [docs](docs/guardrails.md) |
| 🌐 | **kazior.dev**: the static portfolio site (SvelteKit) | [`apps/portfolio`](apps/portfolio/) |

## Architecture

```mermaid
flowchart LR
    V["Visitors"] -- HTTPS --> EDGE["Edge VM<br/>Traefik · TLS · CrowdSec"]
    subgraph home["Home network: default drop, no port forwards"]
        direction TB
        K3S["k3s on Proxmox<br/>Flux · apps · GPU model server"]
        DEV["Dev box<br/>coding tools"]
    end
    K3S -- "WireGuard, dialled out" --> EDGE
    DEV -- "branch, merge request" --> GIT["git"]
    GIT -- "reviewed merge to main" --> K3S
    DEV -. "read-only, via AgentView" .-> K3S
```

- **Everything is in git.** Flux pulls `main` with a read-only key; a merge
  is the deploy. Images are tagged by their source, never a moving `latest`.
- **Nothing is public by accident.** No port forwards at home; a public
  route needs a namespace labelled for it and an allowlist entry, and CI
  fails on a public entrypoint anywhere else.
- **No credential can change everything.** The dev box, where I work with
  Claude Code and Codex, can push a branch and read the cluster through
  AgentView. Merging, deploying, the router, the cloud and DNS each need
  something it doesn't have. A shell guard and RBAC keep it that way.

More in [docs/](docs/).

## Use it

Images for `linux/amd64` and `linux/arm64`, with SBOM and provenance, are
published with every release:

```sh
docker pull ghcr.io/rezillien/homelab-platform/infinimap:latest
docker pull ghcr.io/rezillien/homelab-platform/agentview:latest
```

Helm charts are attached to each [release](https://github.com/Rezillien/homelab-platform/releases)
and pushed as OCI artifacts. Each chart's `values.yaml` and README say
what it needs (an image tag, an ingress host, Secrets):

```sh
helm install agentview oci://ghcr.io/rezillien/homelab-platform/charts/agentview \
  --version <x.y.z> --set image.tag=v<x.y.z> -f my-values.yaml
```

The GPS tracker runs on one machine with Docker or Podman, from a clone or
from the `gps-tracker-vX.Y.Z.tar.gz` bundle attached to each release:

```sh
cd apps/gps-tracker && make start
```

## Layout

| Path | What |
|---|---|
| [`apps/`](apps/) | the apps, each with its own README, Dockerfile and tests |
| [`platform/charts/`](platform/charts/) | Helm charts; `ci/*-values.yaml` is what CI renders with |
| [`platform/clusters/homelab/`](platform/clusters/homelab/) | what Flux applies: cluster infra, its config, CI and one directory per app. Secrets are `*.example.yaml` here |
| [`docs/`](docs/) | how it's built |
| [`.github/`](.github/) | checks, versioning, images and releases ([how](docs/ci-and-releases.md)) |
| [`.claude/`](.claude/), [`AGENTS.md`](AGENTS.md), [`CLAUDE.md`](CLAUDE.md) | the rules and process for coding assistants, and the shell guard |
| [`scripts/`](scripts/), [`.githooks/`](.githooks/) | the plaintext-secret and public-ingress checks, and the pre-commit hook |

## How this repository is made

It's a curated export of a private monorepo, which stays the source of
truth. Each snapshot arrives as one pull request, scanned before it's
pushed (gitleaks, encrypted values, public addresses, e-mail addresses), and
every merge is a release. Issues and ideas are welcome; code changes land
in the private repo first and come back here with the next snapshot.

## License

[MIT](LICENSE).
