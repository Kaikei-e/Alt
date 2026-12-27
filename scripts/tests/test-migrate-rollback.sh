#!/usr/bin/env bash
# The Atlas migration runners cannot roll back. `rollback` must say so and
# fail, never report success for a schema it did not touch.

set -euo pipefail

ROOT="$(cd "$(dirname "$0")"/../.. && pwd)"
RUNNERS=(
  migrations-atlas/docker/scripts/migrate.sh
  pre-processor-migration-atlas/docker/scripts/migrate.sh
  acolyte-migration-atlas/docker/scripts/migrate.sh
  knowledge-sovereign/docker/scripts/migrate.sh
  rag-migration-atlas/docker/scripts/migrate.sh
  recap-migration-atlas/docker/scripts/migrate.sh
  db/scripts/migration.sh
)

if ! command -v busybox >/dev/null; then
  echo "FAIL: busybox not installed; the migration runners use its sh" >&2
  exit 1
fi

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
mkdir -p "$work/bin" "$work/migrations"
: >"$work/migrations/atlas.sum"
printf '#!/bin/sh\necho "atlas $*" >>"%s"\n' "$work/atlas.log" >"$work/bin/atlas"
chmod +x "$work/bin/atlas"

fail=0
check() {
  if "${@:2}"; then
    echo "ok: $1"
  else
    echo "FAIL: $1"
    echo "$out" | sed 's/^/    /'
    fail=1
  fi
}
# nc is a function because busybox sh prefers its own applet to one on PATH.
run() {
  : >"$work/atlas.log"
  rc=0
  out="$(env PATH="$work/bin:$PATH" MIGRATION_DIR="$work/migrations" \
    DATABASE_URL="postgres://alt:example@db.example:5432/alt?sslmode=disable" \
    DB_HOST=db.example DB_USER=alt DB_NAME=alt DB_PORT=5432 DB_PASSWORD=example \
    busybox sh -c 'nc() { :; }; . "$0"' "$ROOT/$1" "${@:2}" 2>&1)" || rc=$?
}
failed() { [ "$rc" -ne 0 ]; }
succeeded() { [ "$rc" -eq 0 ]; }
says() { grep -qiF -- "$1" <<<"$out"; }
says_nothing_like() { ! says "$1"; }
atlas_not_called() { [ ! -s "$work/atlas.log" ]; }

for runner in "${RUNNERS[@]}"; do
  for args in "rollback" "rollback 20260101000000"; do
    # shellcheck disable=SC2086 # the version is a separate argument
    run "$runner" $args
    check "$runner $args exits non-zero" failed
    check "$runner $args does not report completion" says_nothing_like "completed"
    check "$runner $args says the database was not changed" says "database was not changed"
    check "$runner $args names the way back" says "docs/runbooks/backup-restore.md"
    check "$runner $args does not call atlas" atlas_not_called
  done

  run "$runner" status
  check "$runner status still succeeds" succeeded
  check "$runner status still reports completion" says "completed: status"
done

exit "$fail"
