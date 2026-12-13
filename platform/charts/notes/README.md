# notes

Single-node CouchDB as the server for Obsidian's Self-hosted LiveSync
plugin. The full build, including the devices, is in
the runbook.

## What it deploys

- CouchDB (`couchdb:3.5.3`), one replica with `Recreate`, running as the
  image's `couchdb` user under the **restricted** Pod Security level. Data
  goes on a `local-path` PVC on `worker-1`. The PVC is kept on uninstall.
- LiveSync's CouchDB settings (single node, auth required, CORS for the
  Obsidian apps, large request and document limits) as a ConfigMap mounted
  into `local.d/`.
- A post-install/post-upgrade hook Job. It creates the LiveSync user and
  database and gives that user rights on the database only. It's
  idempotent.
- An Ingress on Traefik's **`websecure` entrypoint only**, so it's
  LAN-only. The chart refuses to render with
  `ingress.entrypoints=public`.
- NetworkPolicies: default deny, then ingress controller → CouchDB, setup
  Job → CouchDB, and DNS.

## Install

Through Flux: `platform/clusters/homelab/apps/notes/helmrelease.yaml`.
The namespace (with its Pod Security labels) and the sops-encrypted
`couchdb-credentials` Secret live next to it. There's no plaintext password
value; the Secret is required.

For a local render check:

```bash
helm lint charts/notes
helm template notes charts/notes -n notes
```

## Values worth reviewing

| Key | Purpose |
| --- | --- |
| `auth.existingSecret` | Secret holding the admin and LiveSync credentials (key names under `auth.*Key`) |
| `database` | database the plugin syncs into (`obsidian`) |
| `ingress.host` | `notes.home.example.com`: public DNS resolves it to the LAN address, so it only answers on HOME |
| `ingress.entrypoints` | `websecure`. Never `public` for this chart |
| `persistence.*` | `local-path`, 10Gi (not enforced by local-path) |
| `couchdb.corsOrigins` | Obsidian desktop and mobile origins |

## Notes / limitations

- The LiveSync password must be hex (or at least have no `"` or `\`),
  because the setup Job builds JSON with it unescaped.
- The setup Job never changes an existing user's password. To rotate it,
  change it in Fauxton (`https://notes.home.example.com/_utils`, logged in
  as admin) and in the Secret, then update each device's LiveSync settings.
- Probes are TCP checks: with `require_valid_user` on, `/_up` needs a login.
- LiveSync's end-to-end encryption is set on the devices, not here. With
  it on, this database only holds ciphertext.
