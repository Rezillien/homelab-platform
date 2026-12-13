#!/bin/sh
# Step 3 of the notes backup (templates/backup-cronjob.yaml): tell
# healthchecks.io the day is done, but only with evidence from this run: the
# snapshot ID step 2 wrote. Without one the job fails and nothing is pinged,
# so a half-configured or broken backup alerts instead of reporting success.
set -eu
SECRET_DIR=${SECRET_DIR:-/backup-secret}
STATE_DIR=${STATE_DIR:-/state}

if grep -q replace-me "$SECRET_DIR/healthchecks-curlrc"; then
  echo "healthchecks.io ping not set (runbook backup-restore.md, step 1)"
  exit 0
fi
if [ ! -s "$STATE_DIR/snapshot" ]; then
  echo "no snapshot from this run: not pinging (is the restic repository set?)"
  exit 1
fi
# The ping URL is the credential: from a config file, never argv.
curl -fsS -m 10 --retry 3 -o /dev/null -K "$SECRET_DIR/healthchecks-curlrc"
echo "pinged healthchecks.io for snapshot $(cat "$STATE_DIR/snapshot")"
