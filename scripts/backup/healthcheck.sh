#!/bin/bash
#
# Container healthcheck: is the schedule still producing backups?
# Healthy while the newest restic snapshot, as recorded by backup-metrics.sh,
# is at most MAX_AGE old. A container younger than that has not had its chance.

set -euo pipefail

METRICS_DIR="${METRICS_DIR:-/backups/metrics}"
PROC_DIR="${PROC_DIR:-/proc}"
# The schedule dumps every hour; this leaves room for a long daily run.
MAX_AGE=$((3 * 3600))

# Field 22 of stat is the start time in ticks since boot, 100 per second. The
# command name before it may contain spaces, so count from its closing bracket.
stat="$(<"$PROC_DIR/1/stat")"
read -ra fields <<< "${stat##*) }"
read -r uptime _ < "$PROC_DIR/uptime"
container_age=$((${uptime%.*} - fields[19] / 100))
if ((container_age < MAX_AGE)); then
    echo "container started $((container_age / 60)) minutes ago; not judged yet"
    exit 0
fi

last="$(sed -n 's/^backup_last_success_timestamp{type="restic"} //p' "$METRICS_DIR/backup_metrics.prom" 2>/dev/null || true)"
if ((${last:-0} == 0)); then
    echo "no successful backup is recorded"
    exit 1
fi

age=$(($(date +%s) - last))
echo "last successful backup was $((age / 3600)) hours ago"
((age <= MAX_AGE))
