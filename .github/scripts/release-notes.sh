#!/bin/sh
# Release notes: what changed since the previous tag, by area, and the
# images with their digests. $1 previous tag (may be empty), $2 commit,
# $3 directory of per-image summary lines.
set -eu
previous=$1 sha=$2 summary=$3
range=${previous:+$previous..}$sha
echo "## Changed"
echo
if [ -n "$previous" ]; then
  git diff --name-only "$range" | awk -F/ '
    $1 == "apps" || $1 == "platform" { print $1 "/" $2; next }
    { print $1 }' | sort | uniq -c | sort -rn |
    while read -r n area; do echo "- \`$area\` ($n files)"; done
else
  echo "- First release."
fi
echo
echo "## Images"
echo
echo "Multi-arch (linux/amd64, linux/arm64), with SBOM and provenance attestations."
echo
echo "| Image | Tag | Digest |"
echo "|---|---|---|"
cat "$summary"/*.md 2>/dev/null || true
echo
echo "## Charts"
echo
echo "Attached below, and at \`oci://ghcr.io/$(echo "$GITHUB_REPOSITORY" | tr '[:upper:]' '[:lower:]')/charts\`."
