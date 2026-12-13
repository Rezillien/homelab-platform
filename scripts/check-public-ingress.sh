#!/bin/sh
# Fails if a manifest uses Traefik's public entrypoint without being listed here,
# so one annotation can't publish a service by accident.
# (Kyverno) will enforce this in the cluster; this catches it at review time.
#
#   scripts/check-public-ingress.sh            every tracked YAML/chart file
#   scripts/check-public-ingress.sh FILE...    only these files
#   scripts/check-public-ingress.sh --as ORIGIN FILE
#       check FILE (say, a chart rendered with a HelmRelease's values,
#       scripts/check-releases.py) as if it were ORIGIN, the tracked file
#       whose allowlist entry decides
set -eu
cd "$(git rev-parse --show-toplevel)" || exit 2

# One repo-relative path per line. Adding a line is what publishing a service means.
allowed='platform/clusters/homelab/apps/whoami/whoami.yaml
platform/clusters/homelab/apps/infinimap/infinimap.yaml'

uses_public() {
  awk '
    { line = tolower($0); sub(/(^|[ \t])#.*/, "", line) }
    # entrypoints: public, router.entrypoints: websecure,public, entryPoints: [public]
    line ~ /entrypoints"?[ \t]*:/ {
      value = line; sub(/.*entrypoints"?[ \t]*:/, "", value)
      if (value ~ /(^|[^a-z0-9_-])public($|[^a-z0-9_-])/) found = 1
      list = (value ~ /^[ \t]*$/); next
    }
    # entryPoints:
    #   - public
    list && line ~ /^[ \t]*-/ { if (line ~ /-[ \t]*"?public"?[ \t]*$/) found = 1; next }
    { list = 0 }
    END { exit found ? 0 : 1 }
  ' "$1"
}

origin=""
if [ "${1:-}" = --as ]; then
  [ "$#" -eq 3 ] || { echo "usage: $0 --as ORIGIN FILE" >&2; exit 2; }
  origin=$2
  shift 2
fi

if [ "$#" -eq 0 ]; then
  # shellcheck disable=SC2046  # tracked paths here have no spaces
  set -- $(git ls-files 'platform/clusters/*.yaml' 'platform/clusters/*.yml' 'platform/charts/*.yaml' 'platform/charts/*.yml' 'platform/charts/*.tpl')
fi

rc=0
for f in "$@"; do
  [ -f "$f" ] || continue
  uses_public "$f" || continue
  name=${origin:-$f}
  if printf '%s\n' "$allowed" | grep -Fqx "$name"; then
    echo "  public: $name"
  else
    echo "check-public-ingress: $name uses the public entrypoint but isn't allowed" >&2
    echo "  Add it to scripts/check-public-ingress.sh only if it should be on the internet." >&2
    rc=1
  fi
done
exit "$rc"
