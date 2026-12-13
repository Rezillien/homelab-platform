# gps-tracker-server

`gps-tracker-server` (the current v1 backend) as a k3s Deployment, mirroring
`docker-compose.yml`'s `backend` service — same env vars, same `/healthz`
check, same SQLite-file-on-a-volume persistence model. Part of the k3s rollout.

## Image

CI builds `apps/gps-tracker/server/Dockerfile` (`--target server`) and pushes it
to `ghcr.io/rezillien/homelab-platform/gps-tracker-server`. `image.tag` has no default: set a
CI tag, quoted. From a private registry, the namespace needs a pull Secret.

## Why this doesn't use Postgres/Redis

The k3s rollout's plan listed Postgres and Redis alongside this
service, but the *current* backend (per `docker-compose.yml`) persists to
two SQLite files (`HISTORY_DB_PATH`, `GAME_DB_PATH`) on a mounted volume and
has no Redis dependency at all — Postgres/Redis are the v2 architecture's
target, not what today's image actually speaks. This chart matches the
image that actually exists: SQLite-on-a-PVC,
same as docker-compose.

## Install

Flux deploys it. By hand:

```bash
helm install gps-tracker-server . \
  --namespace gps-tracker --create-namespace \
  --set-string image.tag=<ci tag> \
  --set auth.existingSecret=gps-tracker-server-credentials
```

Credentials live in a sops-encrypted Secret, `platform/clusters/homelab/apps/gps-tracker/server-credentials.secret.yaml`. Read or change a value with `sops edit platform/clusters/homelab/apps/gps-tracker/server-credentials.secret.yaml`. Flux applies it and passes `auth.existingSecret` through the HelmRelease. Never pass a secret with `--set`.
For a manual install, apply it first with
`sops -d <file> | kubectl apply -f -`. The admin login password is its
`admin-password` value.

## Values worth reviewing

| Key | Purpose |
| --- | --- |
| `image.tag` | required: a CI tag, `src-<tree>` |
| `imagePullSecrets` | `gitlab-registry` (sops, `scripts/gen-registry-pull-secret.sh`) |
| `config.mqttBrokerURL` | defaults to `charts/gps-tracker-mosquitto`'s in-cluster Service DNS name |
| `auth.adminPassword` / `auth.sessionSecret` | legacy plaintext path for throwaway local installs only. In the cluster, use `auth.existingSecret` |
| `auth.existingSecret` | `gps-tracker-server-credentials` (sops). Needs all five keys `admin-password`, `session-secret`, `mqtt-username`, `mqtt-password`, `ingest-token`; empty values are fine for the MQTT ones while MQTT is anonymous |
| `auth.mqttUsername` / `auth.mqttPassword` / `auth.ingestToken` | leave blank for the anonymous-MQTT, LAN-only setup the k3s rollout targets |
| `persistence.storageClassName` | leave `""` for the cluster default (`local-path`) |

## Notes / limitations

- Single replica, `Recreate` strategy, `ReadWriteOnce` PVC — same pattern as
  the other charts here.
- No `Ingress` in this chart — see `charts/gps-tracker-frontend/`, which fronts
  this service the same way `docker-compose.yml`'s `frontend` container
  does today.
