# gps-tracker-postgres

Single-instance Postgres for the gps-tracker app stack's v2 data model
(`docs/gps-tracker.md`, "Postgres (replaces
SQLite)"). Part of the k3s rollout.

## Storage: local-path for now

Uses the cluster's default StorageClass (`local-path` on this k3s cluster)
by leaving `persistence.storageClassName` empty. This is the long-term
design, not a stopgap (see `docs/platform.md`,
"Backups"): `local-path` volumes are pinned to the node that provisioned
them, so a planned change pins Postgres to the single k3s node (whose disk is a ZFS mirror on
the Proxmox host) and adds PBS VM backups plus a nightly `pg_dump`. The
earlier TrueNAS iSCSI plan is superseded. Until a planned change
lands, treat this instance's data as disposable, not authoritative.

## Install

Credentials live in a sops-encrypted Secret, `platform/clusters/homelab/apps/gps-tracker/postgres-credentials.secret.yaml`. Read or change a value with `sops edit platform/clusters/homelab/apps/gps-tracker/postgres-credentials.secret.yaml`. Flux applies it and passes `auth.existingSecret` through the HelmRelease. Never pass a secret with `--set`.

Manual install, with the Secret already applied:

```bash
sops -d platform/clusters/homelab/apps/gps-tracker/postgres-credentials.secret.yaml | kubectl apply -f -
helm install gps-tracker-postgres . \
  --namespace gps-tracker \
  --set auth.existingSecret=gps-tracker-postgres-credentials
```

## Values worth reviewing

| Key | Purpose |
| --- | --- |
| `auth.username` / `auth.database` | Postgres role and database created on first boot |
| `auth.existingSecret` | the sops-encrypted Secret, `gps-tracker-postgres-credentials` (key name from `auth.existingSecretPasswordKey`) |
| `auth.password` | legacy plaintext path for throwaway local installs only. Don't use it in the cluster |
| `persistence.storageClassName` | leave `""` for the cluster default (`local-path`); stays `local-path`, pinned to the single k3s node |

## Notes / limitations

- Single replica, `Recreate` strategy, `ReadWriteOnce` PVC — same pattern as
  `charts/claude-agent`. Not currently consumed by any deployed app: the v1
  backend (see `charts/gps-tracker-server/`) still runs on SQLite files, not
  Postgres — for the follow-up that reconciles this once real
  app images exist.
- No backup/restore mechanism yet; out of scope.
