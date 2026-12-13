#!/bin/sh
# Tests for files/fetch-model.sh with a stub curl (run by `make check helm`):
# a model change keeps the old model until the new one is downloaded and
# verified.
set -u
here=$(cd "$(dirname "$0")" && pwd)
fail=0
t=$(mktemp -d)
trap 'rm -rf "$t"' EXIT
mkdir -p "$t/bin" "$t/models"
# curl stub: writes $CURL_BODY to the -o file, or fails when CURL_FAIL=1.
cat > "$t/bin/curl" <<'STUB'
#!/bin/sh
[ "${CURL_FAIL:-0}" = 1 ] && exit 22
while [ $# -gt 0 ]; do [ "$1" = -o ] && { printf '%s' "$CURL_BODY" > "$2"; exit 0; }; shift; done
exit 2
STUB
chmod +x "$t/bin/curl"
export PATH="$t/bin:$PATH" MODELS_DIR="$t/models" URL=https://example.invalid/m

sum() { printf '%s' "$1" | sha256sum | cut -d' ' -f1; }
fetch() { # file body [CURL_FAIL] [sha]: runs the script, prints its exit code
  FILE=$1 CURL_BODY=$2 CURL_FAIL=${3:-0} SHA256=${4:-$(sum "$2")} sh -ec "$(cat "$here/fetch-model.sh")" >/dev/null 2>&1
  echo $?
}
check() { # name condition...
  name=$1; shift
  if "$@"; then echo "ok   $name"; else echo "FAIL $name"; fail=1; fi
}

check "first download" [ "$(fetch old.gguf OLD)" = 0 ]
check "  the model is there" [ -f "$t/models/old.gguf" ]
check "a failed download fails the init" [ "$(fetch new.gguf NEW 1)" != 0 ]
check "  the old model stays" [ -f "$t/models/old.gguf" ]
check "a bad checksum fails the init" [ "$(fetch new.gguf NEW 0 0000)" != 0 ]
check "  the old model stays, the bad file goes" [ -f "$t/models/old.gguf" ] && [ ! -e "$t/models/new.gguf.part" ]
check "a verified new model" [ "$(fetch new.gguf NEW)" = 0 ]
check "  replaces the old one" [ -f "$t/models/new.gguf" ] && [ ! -e "$t/models/old.gguf" ] && [ ! -e "$t/models/old.gguf.sha256" ]
check "  the CUDA cache stays" [ -d "$t/models/cuda-cache" ]
check "an unchanged model is not downloaded again" [ "$(fetch new.gguf NEW 1)" = 0 ]
exit $fail
