#!/bin/sh
# The release's files: every chart packaged at the release version, and a
# self-contained GPS tracker bundle: a pull-only compose file pinned to the
# version (no build contexts, no simulator), the broker config at the path
# compose mounts, and the Makefile that writes .env. yq is on the runners.
set -eu
version=$1 out=$2
mkdir -p "$out"
for c in platform/charts/*/; do
  helm package "$c" --version "${version#v}" --destination "$out" >/dev/null
done
bundle=$(mktemp -d)/gps-tracker
mkdir -p "$bundle/mosquitto"
yq 'del(.services[].build) | del(.services.simulator)' apps/gps-tracker/docker-compose.yml \
  > "$bundle/compose.tmp"
sed "s/:-latest}/:-$version}/" "$bundle/compose.tmp" > "$bundle/docker-compose.yml"
rm "$bundle/compose.tmp"
sed '/^build:/,/^$/d; s/^\.PHONY: start build stop logs/.PHONY: start stop logs/' \
  apps/gps-tracker/Makefile > "$bundle/Makefile"
cat > "$bundle/README.md" <<README
# GPS tracker $version

Backend, MQTT broker and live map, from the released images.

    make start    # backend :8080, map :8081, MQTT :1883, loopback only
    make stop

\`make start\` writes .env with a random admin password the first time; log
in to /admin on the map with it. Set INGEST_TOKEN in .env before trackers
post over HTTP from the LAN, and read mosquitto/mosquitto.conf before
exposing the broker: it is anonymous. Source and docs:
https://github.com/Rezillien/homelab-platform/tree/$version/apps/gps-tracker
README
cp apps/gps-tracker/mosquitto/mosquitto.conf "$bundle/mosquitto/"
tar -czf "$out/gps-tracker-$version.tar.gz" -C "$(dirname "$bundle")" gps-tracker
ls -1 "$out"
