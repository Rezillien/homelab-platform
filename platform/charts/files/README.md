# files

Samba file share for personal files. The full build,
including adding the disk, is in the runbook.

## What it deploys

- Samba (`dockurr/samba:4.23.10`), one replica, with a single account
  (`user.name`, uid/gid 1000). The password comes from a Secret, mounted
  where the image looks for it (`/run/secrets/pass`).
- `smb.conf` as a ConfigMap: SMB3 only, no guest or anonymous access, no
  NetBIOS, symlink following off, and macOS/iOS compatibility on.
- A PVC pre-bound to the static `files` PV
  (`platform/clusters/homelab/infra/storage/local-files.yaml`). That PV is the
  dedicated files disk on `worker-1`. The PVC is kept on uninstall and
  the PV is `Retain`.
- A `LoadBalancer` Service on tcp/445. k3s ServiceLB publishes it on the
  node IPs.
- NetworkPolicies: default deny (Samba needs no egress), then tcp/445
  only from `networkPolicy.allowedCIDRs` and this Service's ServiceLB pods.
  Other pods can't reach the share.

Pod Security: the namespace must be **baseline**. smbd runs as root and
switches to the logged-in user per connection.

## Install

Through Flux: `platform/clusters/homelab/apps/files/helmrelease.yaml`.
It needs `infra/storage` applied first and the files disk mounted on the
node (runbook step 1).

```bash
helm lint charts/files
helm template files charts/files -n files
```

## Values worth reviewing

| Key | Purpose |
| --- | --- |
| `user.name` / `uid` / `gid` | the Samba account and the owner of files on disk |
| `auth.existingSecret` / `passwordKey` | Secret with the Samba password (no `:` or line breaks) |
| `share.name` / `readOnly` | share name clients see |
| `persistence.volumeName` | the static PV to bind (`files`) |
| `networkPolicy.allowedCIDRs` | who may connect on 445 |

## Notes / limitations

- Which source IP Samba sees depends on how ServiceLB forwards: the HOME
  client, a node IP, or the svclb pod. The policy allows all three. Check
  which one applies (runbook verification) and narrow
  `allowedCIDRs` to match.
- The release name must stay `files`. The PV's `claimRef` names
  `files/files-data`.
- No Windows "Previous versions". Restore from the ZFS snapshots or the
  vzdump of VM 101 instead (runbook).
