#!/bin/sh
# kubeconform into ~/.local/bin, checked against a pinned sha256.
set -eu
version=0.7.0
sum=c31518ddd122663b3f3aa874cfe8178cb0988de944f29c74a0b9260920d115d3
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
curl -fsSL -o "$tmp/k.tgz" \
  "https://github.com/yannh/kubeconform/releases/download/v$version/kubeconform-linux-amd64.tar.gz"
echo "$sum  $tmp/k.tgz" | sha256sum -c -
mkdir -p "$HOME/.local/bin"
tar -xzf "$tmp/k.tgz" -C "$HOME/.local/bin" kubeconform
echo "$HOME/.local/bin" >> "${GITHUB_PATH:-/dev/null}"
