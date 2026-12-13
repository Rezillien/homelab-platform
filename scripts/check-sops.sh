#!/bin/sh
# Fails if a secret under platform/clusters/ could be committed in plaintext.
#
#   scripts/check-sops.sh --staged   files staged for commit (pre-commit hook)
#   scripts/check-sops.sh --all      every tracked file (CI)
#
# Rules, for files under platform/clusters/ (templates named *.example.yaml are skipped):
#   1. A *.secret.yaml must carry sops metadata (a top-level "sops:" with a
#      MAC), and every value under data/stringData must be ENC[...] or "".
#   2. Any other file with "kind: Secret" is rejected: name it *.secret.yaml
#      so .sops.yaml encrypts it.
# And for edge-infra/**/*.sops.yaml (Ansible secrets): sops metadata
# with a MAC, and every value outside the sops: block is ENC[...].
# Plain POSIX sh + awk + git, so it runs on a bare alpine image in CI.
set -eu

mode="${1:---staged}"
case "$mode" in
  --staged) list() { git diff --cached --name-only --diff-filter=ACMR; }
            show() { git show ":$1"; } ;;
  --all)    list() { git ls-files; }
            show() { cat "$1"; } ;;
  *) echo "usage: $0 [--staged|--all]" >&2; exit 2 ;;
esac

fail=0
for f in $(list | grep -E '^(platform/clusters/.*\.ya?ml|edge-infra/.*\.sops\.ya?ml)$' || true); do
  case "$f" in *.example.yaml|*.example.yml) continue ;; esac
  content=$(show "$f")

  case "$f" in
    edge-infra/*)
      if ! printf '%s\n' "$content" | grep -q '^sops:' ||
         ! printf '%s\n' "$content" | grep -q '^ *mac: ENC\['; then
        echo "check-sops: $f is not sops-encrypted (run: sops -e -i $f)" >&2
        fail=1; continue
      fi
      bad=$(printf '%s\n' "$content" | awk '
        /^sops:/   { insops = 1; next }
        /^[^ #]/   { insops = 0 }
        insops || /^ *(#|$)/ { next }
        /^ *[^ #][^:]*: *[^ ]/ {
          v = $0; sub(/^ *[^:]+: */, "", v)
          if (v !~ /^ENC\[/) { k = $0; sub(/:.*/, "", k); sub(/^ +/, "", k); print "  line " NR ": " k }
        }')
      if [ -n "$bad" ]; then
        echo "check-sops: $f has plaintext values:" >&2
        printf '%s\n' "$bad" >&2
        fail=1
      fi
      ;;
    *.secret.yaml|*.secret.yml)
      if ! printf '%s\n' "$content" | grep -q '^sops:' ||
         ! printf '%s\n' "$content" | grep -q '^ *mac: ENC\['; then
        echo "check-sops: $f is not sops-encrypted (run: sops -e -i $f)" >&2
        fail=1; continue
      fi
      # Every key: value under data/stringData must be encrypted or empty.
      # Only key names are printed, never values.
      bad=$(printf '%s\n' "$content" | awk -v sq="''" '
        /^(data|stringData):/ { inblock = 1; next }
        /^[^ #]/              { inblock = 0 }
        inblock && /^ +[^ #][^:]*:/ {
          k = $0; sub(/:.*/, "", k); sub(/^ +/, "", k)
          v = $0; sub(/^ +[^:]+: */, "", v)
          if (v != "\"\"" && v != sq && v !~ /^ENC\[/) print "  line " NR ": " k
        }')
      if [ -n "$bad" ]; then
        echo "check-sops: $f has plaintext values:" >&2
        printf '%s\n' "$bad" >&2
        fail=1
      fi
      ;;
    *)
      if printf '%s\n' "$content" | grep -qE '^kind: *Secret *$'; then
        echo "check-sops: $f defines a Secret; rename it to *.secret.yaml and encrypt it" >&2
        fail=1
      fi
      ;;
  esac
done

[ "$fail" -eq 0 ] || { echo "check-sops: refusing / .sops.yaml" >&2; exit 1; }
