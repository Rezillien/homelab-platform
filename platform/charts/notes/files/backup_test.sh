#!/bin/sh
# Tests for files/backup.sh and files/ping.sh with stub restic and curl
# (run by `make check helm`): the success ping needs a snapshot from this run.
set -u
here=$(cd "$(dirname "$0")" && pwd)
fail=0
t=$(mktemp -d)
trap 'rm -rf "$t"' EXIT
mkdir -p "$t/bin" "$t/secret" "$t/dump"
# restic stub: $RESTIC_BACKUP=fail makes `backup` fail.
cat > "$t/bin/restic" <<'STUB'
#!/bin/sh
echo "restic $*" >> "$CALLS"
case "$1" in
  backup) [ "${RESTIC_BACKUP:-ok}" = fail ] && exit 1
          echo '{"message_type":"status","percent_done":1}'
          echo '{"message_type":"summary","snapshot_id":"0123abcd"}' ;;
esac
STUB
cat > "$t/bin/curl" <<'STUB'
#!/bin/sh
echo "curl $*" >> "$CALLS"
STUB
chmod +x "$t/bin/restic" "$t/bin/curl"
export PATH="$t/bin:$PATH" SECRET_DIR="$t/secret" DUMP_DIR="$t/dump" BACKUP_HOST=notes CALLS="$t/calls"

# run NAME REPO HC [RESTIC_BACKUP] WANT_BACKUP_RC WANT_PING_RC WANT_PINGED
run() {
  name=$1 repo=$2 hc=$3 mode=$4 want_b=$5 want_p=$6 want_pinged=$7
  rm -rf "$t/state" "$t/calls"; mkdir "$t/state"; : > "$t/calls"
  echo "$repo" > "$t/secret/restic-repository"
  echo "$hc" > "$t/secret/healthchecks-curlrc"
  STATE_DIR="$t/state" TMPDIR="$t" RESTIC_BACKUP=$mode sh "$here/backup.sh" >/dev/null 2>&1; b=$?
  # The pod runs ping only when the init containers succeeded.
  p=skipped
  if [ "$b" = 0 ]; then STATE_DIR="$t/state" sh "$here/ping.sh" >/dev/null 2>&1; p=$?; fi
  pinged=no; grep -q '^curl' "$t/calls" && pinged=yes
  if [ "$b" != "$want_b" ] || [ "$p" != "$want_p" ] || [ "$pinged" != "$want_pinged" ]; then
    echo "FAIL $name: backup rc $b (want $want_b), ping rc $p (want $want_p), pinged $pinged (want $want_pinged)"
    fail=1
  else
    echo "ok   $name"
  fi
}

run "nothing configured: quiet no-op"      replace-me     replace-me ok   0 0       no
run "ping set, repository not: fails"      replace-me     'url = "x"' ok  0 1       no
run "backup fails: no ping"                s3:https://x/b 'url = "x"' fail 1 skipped no
run "snapshot made: pinged"                s3:https://x/b 'url = "x"' ok  0 0       yes
exit $fail
