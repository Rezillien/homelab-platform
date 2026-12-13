#!/bin/sh
# helm lint and helm template | kubeconform -strict, for every chart under
# platform/charts, once per ci/*-values.yaml (or once with the defaults).
set -u
export PATH="$HOME/.local/bin:$PATH"
rc=0
out=$(mktemp)
trap 'rm -f "$out"' EXIT
for c in platform/charts/*/; do
  c=${c%/}
  set --
  for v in "$c"/ci/*-values.yaml; do [ -e "$v" ] && set -- "$@" "$v"; done
  [ $# -gt 0 ] || set -- ""
  for v in "$@"; do
    label="$c${v:+ with $(basename "$v")}"
    args=${v:+-f $v}
    # shellcheck disable=SC2086 # $args is "" or "-f <file>"
    if ! helm lint --quiet "$c" $args >/dev/null; then
      echo "::error file=$c/Chart.yaml::helm lint failed: $label"; rc=1; continue
    fi
    # Rendered first, so a failed render can't pass as an empty document.
    # shellcheck disable=SC2086
    if ! helm template check "$c" $args >"$out"; then
      echo "::error file=$c/Chart.yaml::helm template failed: $label"; rc=1; continue
    fi
    # AgentViewPolicy has no public schema; envtest checks it against its CRD.
    if kubeconform -strict -summary -skip AgentViewPolicy "$out"; then
      echo "ok  $label"
    else
      echo "::error file=$c/Chart.yaml::schema check failed: $label"; rc=1
    fi
  done
done
# The chart's CRD is a copy of the generated one.
cmp apps/agentview/config/crd/bases/agentview.homelab.dev_agentviewpolicies.yaml \
  platform/charts/agentview/crds/agentview.homelab.dev_agentviewpolicies.yaml ||
  { echo "::error::platform/charts/agentview/crds is stale: run make -C apps/agentview manifests"; rc=1; }
exit $rc
