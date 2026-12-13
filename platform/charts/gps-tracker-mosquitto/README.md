# gps-tracker-mosquitto

MQTT broker for tracker hardware ingest (LoRa T-Beam/Cardputer publish
position updates here), matching this repo's existing
`mosquitto/mosquitto.conf` (anonymous) and `mosquitto/mosquitto.prod.conf`
(password-file auth) shapes. Part of the k3s rollout.

## Anonymous by default

`auth.allowAnonymous: true` matches `mosquitto/mosquitto.conf` and this
task's LAN-only scope (no public exposure yet — see
`docs/gps-tracker.md`, "Hardware ingest": MQTT
stays LAN-only, never routed through `edge`). Flip to `false` and supply
`auth.existingPasswdSecret` before this broker is ever reachable beyond the
home LAN/venue network, mirroring `mosquitto.prod.conf`.

## Install

```bash
helm install gps-tracker-mosquitto . --namespace gps-tracker --create-namespace
```

With password-file auth, the passwd file goes in a sops-encrypted Secret.
Create it once anonymous MQTT is switched off:

```bash
mosquitto_passwd -c passwd tracker-hw
kubectl create secret generic gps-tracker-mosquitto-passwd -n gps-tracker \
  --from-file=passwd --dry-run=client -o yaml \
  > platform/clusters/homelab/apps/gps-tracker/mosquitto-passwd.secret.yaml
sops -e -i platform/clusters/homelab/apps/gps-tracker/mosquitto-passwd.secret.yaml
shred -u passwd
```

Flux applies it. For a manual install:

```bash
helm install gps-tracker-mosquitto . \
  --namespace gps-tracker \
  --set auth.allowAnonymous=false \
  --set auth.existingPasswdSecret=gps-tracker-mosquitto-passwd
```

## Values worth reviewing

| Key | Purpose |
| --- | --- |
| `auth.allowAnonymous` | `true` (LAN-only default) or `false` + `auth.existingPasswdSecret` |
| `persistence.enabled` | off by default, matching `mosquitto.conf`'s `persistence false` |

## Notes / limitations

- No persistence by default — retained messages/sessions don't survive a
  pod restart, same as the current docker-compose deployment.
