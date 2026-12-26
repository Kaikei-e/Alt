#!/usr/bin/env bash
# Chromium drops every request in flight (ERR_NETWORK_CHANGED) when a network interface appears on the host, as each container start makes one do.
set -euo pipefail

if unshare --net --map-root-user ip link set lo up 2>/dev/null; then
	exec unshare --net --map-root-user bash -c 'ip link set lo up && exec "$@"' bash "$@"
fi
echo "[private-network] not available here: a container start during this run can fail it" >&2
exec "$@"
