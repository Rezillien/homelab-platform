# gps-tracker-redis

Redis for the gps-tracker app stack's v2 live-state + pub/sub layer
(`docs/gps-tracker.md`, "Redis (live state)"). Part
of the plan's k3s rollout.

## Why no persistence

Per the v2 architecture doc, everything this Redis instance holds is
rebuildable live state (session TTLs, `session:{id}:events` pub/sub
channels) — not the durable data Postgres is for. No PVC, no backup: a pod
restart is an expected, harmless event here.

## Why no auth by default

The Service is `ClusterIP`, reachable only from other pods in the same
namespace — same LAN-only trust model the infra doc applies to MQTT. Set
`auth.enabled: true` (with a password or `existingSecret`) before this is
ever reachable from outside the cluster network.

## Install

```bash
helm install gps-tracker-redis . --namespace gps-tracker --create-namespace
```

With auth enabled. Credentials live in a sops-encrypted Secret, `platform/clusters/homelab/apps/gps-tracker/redis-credentials.secret.yaml`. Read or change a value with `sops edit platform/clusters/homelab/apps/gps-tracker/redis-credentials.secret.yaml`. Flux applies it and passes `auth.existingSecret` through the HelmRelease. Never pass a secret with `--set`.

```bash
sops -d platform/clusters/homelab/apps/gps-tracker/redis-credentials.secret.yaml | kubectl apply -f -
helm install gps-tracker-redis . \
  --namespace gps-tracker \
  --set auth.enabled=true \
  --set auth.existingSecret=gps-tracker-redis-credentials
```

## Values worth reviewing

| Key | Purpose |
| --- | --- |
| `auth.enabled` | off by default (cluster-internal only); turn on before broadening exposure |
| `auth.password` / `auth.existingSecret` | same pattern as `charts/gps-tracker-postgres` |

## Notes / limitations

- Not currently consumed by any deployed app — the v1 backend
  (`charts/gps-tracker-server/`) doesn't use Redis yet. See.
