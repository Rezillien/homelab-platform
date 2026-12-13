# The platform

A small Kubernetes platform at home, run the way I'd run one at work:
everything in git, nothing public by accident, and no single credential
that can change everything.

## Pieces

| Piece | What |
|---|---|
| Compute | k3s on two Proxmox VMs; the worker has a GPU for the language model |
| Delivery | Flux applies `platform/clusters/homelab/` and renders the charts in `platform/charts/` (in production from the private source repository this tree is exported from) |
| Secrets | sops + age in git; Flux decrypts in the cluster. Here they appear as `*.example.yaml` |
| Ingress | Traefik with two entrypoints: `websecure` (LAN only) and `public` (reached only through the edge) |
| Certificates | cert-manager, Let's Encrypt with DNS-01 |
| Edge | a small cloud VM: Traefik, TLS, CrowdSec and rate limits, and a WireGuard server |
| Observability | kube-prometheus-stack with SLO alerts, and an external probe on the edge |
| CI | a GitLab runner in its own namespace, isolated from the cluster API and the LAN |

## Network zones

```mermaid
flowchart LR
    V["Visitors"] -- HTTPS --> EDGE["Edge VM<br/>Traefik · TLS · CrowdSec"]
    subgraph home["Home: default drop, no port forwards"]
        direction TB
        CL["Cluster zone<br/>k3s · Flux · apps"]
        DEV["Dev zone<br/>dev box, coding tools"]
        MG["Management zone<br/>hypervisor · infra runner"]
        HO["Home zone<br/>admin PC"]
    end
    CL -- "WireGuard, dialled out" --> EDGE
```

- The home router has **no port forwards**. The cluster dials out to the
  edge over WireGuard, so public traffic reaches it only through the tunnel
  and only on the `public` entrypoint.
- Neither the cluster zone nor the dev zone can open connections to the
  home or management zones. The cluster's egress is limited to HTTP(S),
  NTP and the tunnel.
- The edge is replaceable: only the VM and its firewall are
  provider-specific; everything on it is configuration management, and DNS
  is separate.

## Inside the cluster

- Every app namespace starts with a **default-deny NetworkPolicy** (in and
  out) and Pod Security levels; allow rules are explicit, per app
  (`platform/clusters/homelab/infra/namespaces/`).
- A namespace may have public routes only if it is labelled for it (its
  NetworkPolicies allow the tunnel in), and CI fails on a public entrypoint
  in any manifest that isn't on the allowlist
  (`scripts/check-public-ingress.sh`).
- Flux applies four Kustomizations: cluster infrastructure first, then its
  configuration, CI and the apps, which each depend on it. Charts come from
  the same repository, so a chart change and the release that uses it land
  in one merge.
- Secrets appear here as `*.example.yaml` with `REPLACE_ME` values. To run
  this tree, replace each with a real Secret encrypted with your own age
  key (`.sops.yaml`).

## From a commit to production

1. Work happens on a topic branch, by me or by a tool I run.
2. The merge request runs every check: Go build, vet and tests, the
   frontend builds, Helm render with schema validation, a `kustomize build`
   of everything Flux applies, yamllint, shellcheck, the plaintext-secret
   check, gitleaks and the public-ingress allowlist.
3. I review and merge. Flux pulls `main` with a **read-only** key. Images
   are tagged by a hash of their source, so merging the change is the
   deploy, and nothing follows a moving `latest`.
4. Software on the edge VM deploys from `main` only, when I start a manual
   job on a protected runner in the management zone.
5. The router, the switch and the hypervisor are changed by hand.

## Apps on it

| App | Namespace | Exposure |
|---|---|---|
| [Infinimap](infinimap.md) | `infinimap` | public |
| llama-server, the model behind Infinimap | `ai` | internal |
| [AgentView](agentview.md) | `agentview` | LAN |
| [GPS tracker](gps-tracker.md) | `gps-tracker` | LAN |
| notes (CouchDB for Obsidian sync) and files (Samba) | `notes`, `files` | LAN |
| the portfolio site, dev copy | `dev` | LAN |
