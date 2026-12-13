#!/bin/sh
# Prints version=vX.Y.Z, previous=<last tag or empty> and skip=true|false
# for the commit $1. Minor bump by default; the merged pull request's label
# semver:major or semver:patch changes it. Without any v* tag yet, the first
# is v0.1.0. A commit that already carries a v* tag is skipped.
set -eu
sha=$1
if [ -n "$(git tag --points-at "$sha" --list 'v*')" ]; then
  echo "::notice::$sha is already released as $(git tag --points-at "$sha" --list 'v*')" >&2
  echo "skip=true"
  exit 0
fi
previous=$(git describe --tags --abbrev=0 --match 'v[0-9]*.[0-9]*.[0-9]*' "$sha" 2>/dev/null || true)
# A failed lookup fails the release rather than guessing a minor bump.
labels=$(gh api "repos/$GITHUB_REPOSITORY/commits/$sha/pulls" --jq '.[0].labels[]?.name')
if printf '%s\n' "$labels" | grep -qx 'semver:major'; then bump="major"
elif printf '%s\n' "$labels" | grep -qx 'semver:patch'; then bump="patch"
else bump="minor"
fi
if [ -z "$previous" ]; then
  next=v0.1.0
else
  IFS=. read -r major minor patch <<VERSION
${previous#v}
VERSION
  case $bump in
    major) next="v$((major + 1)).0.0" ;;
    minor) next="v$major.$((minor + 1)).0" ;;
    patch) next="v$major.$minor.$((patch + 1))" ;;
  esac
fi
if git rev-parse -q --verify "refs/tags/$next" >/dev/null; then
  echo "::error::$next already exists" >&2
  exit 1
fi
echo "::notice::$bump bump: ${previous:-none} -> $next" >&2
echo "version=$next"
echo "previous=$previous"
echo "skip=false"
