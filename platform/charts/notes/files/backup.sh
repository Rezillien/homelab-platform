#!/bin/sh
# Step 2 of the notes backup (templates/backup-cronjob.yaml): restic.
# Writes the ID of the snapshot this run made to $STATE_DIR/snapshot, the
# only evidence step 3 accepts before it pings healthchecks.io.
set -eu
SECRET_DIR=${SECRET_DIR:-/backup-secret}
STATE_DIR=${STATE_DIR:-/state}
DUMP_DIR=${DUMP_DIR:-/dump}
HOST=${BACKUP_HOST:?}
out=${TMPDIR:-/tmp}/backup.json

if grep -q replace-me "$SECRET_DIR/restic-repository"; then
  echo "restic repository not set (runbook backup-restore.md, step 1): no backup"
  exit 0
fi
# First run: create the repository (the password is its key).
restic cat config >/dev/null 2>&1 || restic init
restic backup --json --host "$HOST" --tag notes "$DUMP_DIR" > "$out"
id=$(grep '"message_type":"summary"' "$out" | grep -o '"snapshot_id":"[0-9a-f]*"' | cut -d'"' -f4)
if [ -z "$id" ]; then
  echo "restic backup reported no snapshot"
  exit 1
fi
prune=""
[ "$(date +%u)" = 7 ] && prune=--prune
# shellcheck disable=SC2086 # $prune is one flag or nothing
restic forget --host "$HOST" --keep-daily 7 --keep-weekly 4 --keep-monthly 3 $prune
# The snapshot must still be there after forget.
restic snapshots --host "$HOST" "$id"
echo "$id" > "$STATE_DIR/snapshot"
